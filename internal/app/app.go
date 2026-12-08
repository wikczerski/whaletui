// Package app provides the main application logic and coordination for WhaleTUI.
package app

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/wikczerski/whaletui/internal/config"
	"github.com/wikczerski/whaletui/internal/docker"
	"github.com/wikczerski/whaletui/internal/errors"
	"github.com/wikczerski/whaletui/internal/logger"
	"github.com/wikczerski/whaletui/internal/ui/core"
	"github.com/wikczerski/whaletui/internal/ui/core/ui"
	"github.com/wikczerski/whaletui/internal/ui/managers"
)

// App represents the main application instance
type App struct {
	cfg      *config.Config
	docker   *docker.Client
	services *core.ServiceFactory
	ui       *ui.UI
	ctx      context.Context
	cancel   context.CancelFunc
	log      *slog.Logger
	shutdown sync.Once

	sessionMu sync.Mutex
	current   *App
	closed    bool
}

// New creates a new application instance
func New(cfg *config.Config) (*App, error) {
	return newApp(context.Background(), cfg, "")
}

func newApp(ctx context.Context, cfg *config.Config, contextName string) (*App, error) {
	if cfg == nil {
		return nil, errors.NewConfigError("config cannot be nil")
	}

	if cfg.RefreshInterval <= 0 || int64(cfg.RefreshInterval) > math.MaxInt64/int64(time.Second) {
		return nil, errors.NewConfigError(
			"refresh interval must be a positive number of seconds within the supported duration",
		)
	}

	log := logger.GetLogger()
	var client *docker.Client
	var err error
	if contextName == "" {
		client, err = docker.New(cfg)
	} else {
		client, err = docker.OpenContext(ctx, cfg, contextName)
	}
	if err != nil {
		return nil, errors.NewDockerError("docker client creation", err)
	}
	services := core.NewServiceFactory(client)

	ctx, cancel := context.WithCancel(context.Background())

	ui, err := createAndSetupUI(services, cfg, client, cancel)
	if err != nil {
		return nil, err
	}

	log.Info("UI created", "ui", ui != nil)

	return createAppInstance(cfg, client, services, ui, ctx, cancel, log), nil
}

// createAndSetupUI creates and sets up the UI
func createAndSetupUI(
	services *core.ServiceFactory,
	cfg *config.Config,
	client *docker.Client,
	cancel context.CancelFunc,
) (*ui.UI, error) {
	ui, err := createUI(services, cfg)
	if err != nil {
		cleanupOnError(client, cancel)
		return nil, err
	}

	setupManagers(ui)

	if err := ui.CompleteInitialization(); err != nil {
		cleanupOnError(client, cancel)
		return nil, errors.UIError("UI initialization", err)
	}

	return ui, nil
}

// createAppInstance creates the App instance
func createAppInstance(
	cfg *config.Config,
	client *docker.Client,
	services *core.ServiceFactory,
	ui *ui.UI,
	ctx context.Context,
	cancel context.CancelFunc,
	log *slog.Logger,
) *App {
	return &App{
		cfg:      cfg,
		docker:   client,
		services: services,
		ui:       ui,
		ctx:      ctx,
		cancel:   cancel,
		log:      log,
	}
}

func createUI(services *core.ServiceFactory, cfg *config.Config) (*ui.UI, error) {
	uiInstance, err := ui.New(services, cfg.Theme, nil, nil, cfg)
	if err != nil {
		return nil, errors.UIError("UI creation", err)
	}
	return uiInstance, nil
}

func setupManagers(uiInstance *ui.UI) {
	headerManager := managers.NewHeaderManager(uiInstance)
	modalManager := managers.NewModalManager(uiInstance)
	uiInstance.SetHeaderManager(headerManager)
	uiInstance.SetModalManager(modalManager)
}

func cleanupOnError(client *docker.Client, cancel context.CancelFunc) {
	cancel()
	if client != nil {
		if err := client.Close(); err != nil {
			// Log the error but continue since this is cleanup
			fmt.Fprintf(os.Stderr, "Failed to close Docker client: %v\n", err)
		}
	}
}

// Run starts the application
func (a *App) Run() error {
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigChan)

	active := a
	defer func() {
		if active != a {
			active.closeSession()
		}
	}()
	for {
		next, err := active.runSession(sigChan)
		if next == nil {
			return err
		}
		if !a.setCurrentSession(next) {
			next.closeSession()
			return nil
		}
		active.closeSession()
		active = next
	}
}

type contextTransition struct {
	ctx context.Context
	app *App
}

// Shutdown gracefully shuts down the application
func (a *App) Shutdown() {
	a.sessionMu.Lock()
	a.closed = true
	current := a.current
	a.sessionMu.Unlock()
	if current != nil {
		current.closeSession()
	}
	a.closeSession()
}

// GetUI returns the UI instance
func (a *App) GetUI() *ui.UI {
	a.sessionMu.Lock()
	defer a.sessionMu.Unlock()
	if a.current != nil {
		return a.current.ui
	}
	return a.ui
}

func (a *App) setCurrentSession(next *App) bool {
	a.sessionMu.Lock()
	defer a.sessionMu.Unlock()
	if a.closed {
		return false
	}
	a.current = next
	return true
}

func (a *App) runSession(sigChan <-chan os.Signal) (*App, error) {
	ticker := time.NewTicker(time.Duration(a.cfg.RefreshInterval) * time.Second)
	defer ticker.Stop()
	go a.refreshLoop(ticker)

	session, cancel := context.WithCancel(a.ctx)
	defer cancel()
	transitions := make(chan contextTransition)
	a.setContextTransitionHandler(session, transitions)
	uiDone := make(chan error, 1)
	go func() { uiDone <- a.ui.Start() }()
	for {
		select {
		case err := <-uiDone:
			return nil, err
		case <-a.ctx.Done():
			a.ui.RequestStop()
			return nil, <-uiDone
		case <-a.ui.GetShutdownChan():
			a.ui.Stop()
			return nil, <-uiDone
		case sig := <-sigChan:
			a.log.Info("Received signal, shutting down gracefully", "signal", sig)
			a.ui.RequestStop()
			return nil, <-uiDone
		case transition := <-transitions:
			if transition.ctx.Err() != nil {
				transition.app.Shutdown()
				continue
			}
			a.ui.RequestStop()
			if err := <-uiDone; err != nil {
				transition.app.Shutdown()
				return nil, err
			}
			return transition.app, nil
		}
	}
}

func (a *App) closeSession() {
	a.shutdown.Do(func() {
		a.log.Info("Application shutdown started")
		a.cancel()
		a.stopUI()
		a.closeDockerClient()
		a.log.Info("Application shutdown completed")
	})
}

func (a *App) refreshLoop(ticker *time.Ticker) {
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-ticker.C:
			a.ui.QueueRefresh()
		}
	}
}

func (a *App) stopUI() {
	a.log.Info("UI stopping")
	a.ui.Stop()
	a.log.Info("UI stopped")
}

func (a *App) closeDockerClient() {
	if a.docker == nil {
		a.log.Warn("Docker client is nil during shutdown")
		return
	}

	a.log.Info("Closing Docker client")
	if err := a.docker.Close(); err != nil {
		a.log.Error("Failed to close Docker client", "error", err)
		return
	}
	a.log.Info("Docker client closed successfully")
}

func (a *App) setContextTransitionHandler(
	session context.Context,
	transitions chan<- contextTransition,
) {
	a.ui.SetDockerContextSwitcher(func(ctx context.Context, name string, showError func(error)) {
		go func() {
			next, err := newApp(ctx, a.cfg, name)
			if err != nil {
				showError(err)
				return
			}
			select {
			case transitions <- contextTransition{ctx: ctx, app: next}:
			case <-session.Done():
				next.Shutdown()
			case <-ctx.Done():
				next.Shutdown()
			}
		}()
	})
}
