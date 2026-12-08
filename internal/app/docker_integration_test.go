package app

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/api/types/volume"
	"github.com/docker/docker/client"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/stretchr/testify/require"
	"github.com/wikczerski/whaletui/internal/config"
	"github.com/wikczerski/whaletui/internal/docker"
	"github.com/wikczerski/whaletui/internal/ui/constants"
)

func TestDockerIntegration(t *testing.T) {
	host := os.Getenv("WHALETUI_TEST_DOCKER_HOST")
	if host == "" {
		t.Skip("set WHALETUI_TEST_DOCKER_HOST to a test Docker engine with alpine:3.22")
	}
	cfg := config.DefaultConfig()
	cfg.DockerHost = host
	cfg.RefreshInterval = 1

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	engine, err := client.NewClientWithOpts(client.WithHost(host), client.WithAPIVersionNegotiation())
	require.NoError(t, err)
	t.Cleanup(func() { _ = engine.Close() })

	name := fmt.Sprintf("whaletui-test-%d", time.Now().UnixNano())
	fixture, err := engine.ContainerCreate(ctx, &container.Config{
		Image: "alpine:3.22",
		Cmd:   []string{"sh", "-c", "echo whale-log-fixture; echo hidden-marker; exec sleep 120"},
	}, nil, nil, nil, name)
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		_ = engine.ContainerRemove(cleanupCtx, fixture.ID, container.RemoveOptions{Force: true})
	})

	application, err := New(cfg)
	require.NoError(t, err)
	defer application.Shutdown()
	require.NoError(t, application.docker.StartContainer(ctx, fixture.ID))
	_, err = application.docker.InspectContainer(ctx, fixture.ID)
	require.NoError(t, err)
	stats, err := application.docker.GetContainerStats(ctx, fixture.ID)
	require.NoError(t, err)
	require.Positive(t, stats.MemoryStats.Limit)

	output, err := application.docker.ExecContainer(ctx, fixture.ID, []string{"echo", "exec-works"}, false)
	require.NoError(t, err)
	require.Equal(t, "exec-works\n", output)
	output, err = application.docker.ExecContainer(ctx, fixture.ID, []string{"sh", "-c", "echo exec-stderr >&2; exit 7"}, false)
	require.ErrorContains(t, err, "status 7")
	require.Equal(t, "exec-stderr\n", output)

	t.Run("network and volume", func(t *testing.T) {
		netResult, err := engine.NetworkCreate(ctx, name, network.CreateOptions{Driver: "bridge"})
		require.NoError(t, err)
		t.Cleanup(func() { _ = engine.NetworkRemove(ctx, netResult.ID) })
		_, err = application.docker.InspectNetwork(ctx, netResult.ID)
		require.NoError(t, err)
		history, err := application.docker.ResourceHistory(ctx, "network", netResult.ID)
		require.NoError(t, err)
		require.Contains(t, history, "  create")
		require.NoError(t, application.docker.RemoveNetwork(ctx, netResult.ID))

		_, err = engine.VolumeCreate(ctx, volume.CreateOptions{Name: name})
		require.NoError(t, err)
		t.Cleanup(func() { _ = engine.VolumeRemove(ctx, name, false) })
		_, err = application.docker.InspectVolume(ctx, name)
		require.NoError(t, err)
		history, err = application.docker.ResourceHistory(ctx, "volume", name)
		require.NoError(t, err)
		require.Contains(t, history, "  create")
		require.NoError(t, application.docker.RemoveVolume(ctx, name, false))
	})

	t.Run("image inspection", func(t *testing.T) {
		require.NoError(t, application.docker.Image.PullImageAnonymous(ctx, "alpine:3.22"))
		_, err = application.docker.InspectImage(ctx, "alpine:3.22")
		require.NoError(t, err)
		history, err := application.docker.ResourceHistory(ctx, "image", "alpine:3.22")
		require.NoError(t, err)
		require.Contains(t, history, "sha256:")
		require.NoError(t, engine.ImageTag(ctx, "alpine:3.22", name+":fixture"))
		t.Cleanup(func() { _, _ = engine.ImageRemove(ctx, name+":fixture", image.RemoveOptions{}) })
		require.NoError(t, application.docker.RemoveImage(ctx, name+":fixture", false))
	})

	t.Run("dashboard rendering and shutdown", func(t *testing.T) {
		dashboard := application.GetUI()
		terminal := dashboard.GetApp().(*tview.Application)
		screen := tcell.NewSimulationScreen("")
		terminal.SetScreen(screen)
		screen.SetSize(160, 42)
		done := make(chan error, 1)
		go func() { done <- application.Run() }()
		t.Cleanup(terminal.Stop)

		terminal.QueueUpdateDraw(func() {
			dashboard.SwitchView(constants.ViewContainers)
			dashboard.ShowContainerStats(fixture.ID, name)
		})
		require.Eventually(t, func() bool {
			return strings.Contains(renderedScreen(terminal, screen), "Network I/O")
		}, 5*time.Second, 25*time.Millisecond)
		terminal.QueueUpdateDraw(func() {
			dashboard.ShowCurrentView()
			dashboard.ShowLogs(fixture.ID, name)
		})
		require.Eventually(t, func() bool {
			return strings.Contains(renderedScreen(terminal, screen), "hidden-marker")
		}, 5*time.Second, 25*time.Millisecond)
		terminal.QueueEvent(tcell.NewEventKey(tcell.KeyRune, '/', tcell.ModNone))
		for _, character := range "whale-log" {
			terminal.QueueEvent(tcell.NewEventKey(tcell.KeyRune, character, tcell.ModNone))
		}
		terminal.QueueEvent(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone))
		require.Eventually(t, func() bool {
			output := renderedScreen(terminal, screen)
			return strings.Contains(output, "whale-log-fixture") && !strings.Contains(output, "hidden-marker")
		}, 3*time.Second, 25*time.Millisecond)
		terminal.QueueEvent(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone))
		pages := dashboard.GetPages().(*tview.Pages)
		verifyDashboardShortcuts(t, dashboard.GetCurrentView, terminal, screen, pages, name)
		verifyDashboardCreation(t, ctx, engine, terminal, pages, name+"-created")
		if reference := os.Getenv("WHALETUI_TEST_REGISTRY_REF"); reference != "" {
			verifyAuthenticatedPull(t, ctx, application, engine, terminal, pages, reference)
		}
		terminal.QueueEvent(tcell.NewEventKey(tcell.KeyRune, 'q', tcell.ModNone))
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(5 * time.Second):
			t.Fatal("dashboard did not exit after q")
		}
	})
}

func verifyDashboardShortcuts(
	t *testing.T, currentView func() any, terminal *tview.Application, screen tcell.SimulationScreen,
	pages *tview.Pages, name string,
) {
	t.Helper()
	typeDashboardCommand(terminal, ":containers")
	typeDashboardCommand(terminal, "f"+name)
	require.Eventually(t, func() bool {
		found := false
		terminal.QueueUpdate(func() {
			table, ok := currentView().(interface {
				GetSearchTerm() string
				SelectedResource() (string, string)
			})
			if ok {
				_, selected := table.SelectedResource()
				found = selected == name && table.GetSearchTerm() == name
			}
		})
		return found
	}, 5*time.Second, 25*time.Millisecond)
	terminal.QueueEvent(tcell.NewEventKey(tcell.KeyRune, 'h', tcell.ModNone))
	require.Eventually(t, func() bool {
		return dashboardPageName(terminal, pages) == "shortcut_history" &&
			strings.Contains(renderedScreen(terminal, screen), "  start")
	}, 5*time.Second, 25*time.Millisecond)
	terminal.QueueEvent(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone))
	terminal.QueueEvent(tcell.NewEventKey(tcell.KeyRune, '?', tcell.ModNone))
	require.Eventually(t, func() bool {
		return dashboardPageName(terminal, pages) == "shortcut_help" &&
			strings.Contains(renderedScreen(terminal, screen), "<h> History")
	}, 5*time.Second, 25*time.Millisecond)
	terminal.QueueEvent(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone))
	terminal.QueueEvent(tcell.NewEventKey(tcell.KeyRune, 't', tcell.ModNone))
	require.Eventually(t, func() bool {
		return dashboardPageName(terminal, pages) == "shortcut_sort"
	}, 5*time.Second, 25*time.Millisecond)
	for _, key := range []tcell.Key{tcell.KeyDown, tcell.KeyEnter, tcell.KeyTab, tcell.KeyTab, tcell.KeyEnter} {
		terminal.QueueEvent(tcell.NewEventKey(key, 0, tcell.ModNone))
	}
	require.Eventually(t, func() bool {
		return dashboardPageName(terminal, pages) == "main"
	}, 5*time.Second, 25*time.Millisecond)
}

func verifyDashboardCreation(
	t *testing.T,
	ctx context.Context,
	engine *client.Client,
	terminal *tview.Application,
	pages *tview.Pages,
	name string,
) {
	t.Helper()
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = engine.ContainerRemove(cleanup, name, container.RemoveOptions{Force: true})
		_ = engine.NetworkRemove(cleanup, name)
		_ = engine.VolumeRemove(cleanup, name, false)
	})
	for _, step := range []struct {
		kind    string
		view    string
		command string
		verify  func() bool
	}{
		{"container", "containers", "n-it " + name + " alpine:3.22 echo 'quoted argument'", func() bool {
			item, err := engine.ContainerInspect(ctx, name)
			return err == nil && item.Config != nil && item.Config.OpenStdin && item.Config.Tty &&
				len(item.Config.Cmd) == 2 && item.Config.Cmd[1] == "quoted argument"
		}},
		{"network", "networks", "n" + name + " bridge", func() bool {
			item, err := engine.NetworkInspect(ctx, name, network.InspectOptions{})
			return err == nil && item.Driver == "bridge"
		}},
		{"volume", "volumes", "n" + name + " local", func() bool {
			item, err := engine.VolumeInspect(ctx, name)
			return err == nil && item.Driver == "local"
		}},
	} {
		typeDashboardCommand(terminal, ":"+step.view)
		typeDashboardCommand(terminal, step.command)
		require.Eventually(t, step.verify, 8*time.Second, 40*time.Millisecond, step.command)
		require.Eventually(t, func() bool {
			return dashboardPageName(terminal, pages) == "info_modal"
		}, 5*time.Second, 40*time.Millisecond, "waiting for creation confirmation for %s", step.kind)
		terminal.QueueEvent(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone))
		require.Eventually(t, func() bool {
			return dashboardPageName(terminal, pages) == "main"
		}, 3*time.Second, 40*time.Millisecond)
	}
}

func verifyAuthenticatedPull(
	t *testing.T,
	ctx context.Context,
	application *App,
	engine *client.Client,
	terminal *tview.Application,
	pages *tview.Pages,
	reference string,
) {
	t.Helper()
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = engine.ImageRemove(cleanup, reference, image.RemoveOptions{})
	})
	require.ErrorContains(t, application.docker.Image.PullImageAnonymous(ctx, reference), "auth")
	typeDashboardCommand(terminal, ":pull "+reference)
	require.Eventually(t, func() bool {
		_, err := engine.ImageInspect(ctx, reference)
		return err == nil
	}, 15*time.Second, 40*time.Millisecond)
	require.Eventually(t, func() bool {
		return dashboardPageName(terminal, pages) == "info_modal"
	}, 5*time.Second, 40*time.Millisecond)
	terminal.QueueEvent(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone))
	require.Eventually(t, func() bool {
		return dashboardPageName(terminal, pages) == "main"
	}, 3*time.Second, 40*time.Millisecond)
}

func dashboardPageName(terminal *tview.Application, pages *tview.Pages) string {
	var name string
	terminal.QueueUpdate(func() { name, _ = pages.GetFrontPage() })
	return name
}

func typeDashboardCommand(terminal *tview.Application, command string) {
	for _, character := range command {
		terminal.QueueEvent(tcell.NewEventKey(tcell.KeyRune, character, tcell.ModNone))
	}
	terminal.QueueEvent(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone))
}

func renderedScreen(terminal *tview.Application, screen tcell.SimulationScreen) string {
	var text strings.Builder
	terminal.QueueUpdate(func() {
		cells, _, _ := screen.GetContents()
		for _, cell := range cells {
			text.WriteString(string(cell.Runes))
		}
	})
	return text.String()
}

func TestRemoteDockerSSHIntegration(t *testing.T) {
	host := os.Getenv("WHALETUI_TEST_SSH_HOST")
	if host == "" {
		t.Skip("set WHALETUI_TEST_SSH_HOST to a Docker SSH URL")
	}
	cfg := config.DefaultConfig()
	cfg.RemoteHost = host
	cfg.SSHKeyPath = os.Getenv("WHALETUI_TEST_SSH_KEY")
	dockerClient, err := docker.New(cfg)
	require.NoError(t, err)
	defer dockerClient.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err = dockerClient.ListContainers(ctx, true)
	require.NoError(t, err)
	_, err = dockerClient.ListImages(ctx)
	require.NoError(t, err)
}
