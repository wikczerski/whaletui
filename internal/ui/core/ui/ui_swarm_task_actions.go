package ui

import (
	"context"
	"errors"
	"fmt"
	"time"

	containerapi "github.com/moby/moby/api/types/container"
	"github.com/wikczerski/whaletui/internal/docker"
	"github.com/wikczerski/whaletui/internal/docker/services"
	dockertypes "github.com/wikczerski/whaletui/internal/docker/types"
	"github.com/wikczerski/whaletui/internal/shared"
	"github.com/wikczerski/whaletui/internal/ui/handlers"
	"github.com/wikczerski/whaletui/internal/ui/views/shell"
)

type swarmContainerResolver interface {
	SwarmContainerEndpointConfigured(string) bool
	ResolveSwarmTaskContainer(context.Context, dockertypes.SwarmTask) (*docker.Client, error)
}

// CanActOnSwarmTask reports whether the task has a container and a possible route to it.
func (ui *UI) CanActOnSwarmTask(task dockertypes.SwarmTask) bool {
	resolver, ok := ui.services.(swarmContainerResolver)
	return ok && task.NodeID != "" && task.ContainerID != "" &&
		(task.OnConnectedEngine || resolver.SwarmContainerEndpointConfigured(task.NodeID))
}

// ActOnSwarmTask routes container actions to the engine that owns the selected task.
func (ui *UI) ActOnSwarmTask(task dockertypes.SwarmTask, key rune, onRefresh func()) {
	resolver, ok := ui.services.(swarmContainerResolver)
	if !ok || !ui.CanActOnSwarmTask(task) {
		ui.showUnavailableSwarmAction(task)
		return
	}
	target := func(ctx context.Context) (*docker.Client, error) {
		client, err := resolver.ResolveSwarmTaskContainer(ctx, task)
		if errors.Is(err, docker.ErrStaleSwarmTask) && onRefresh != nil {
			ui.QueueReadResult(onRefresh)
		}
		return client, err
	}
	name := swarmTaskContainerName(task)
	if action := swarmLifecycleAction(key); action != "" {
		ui.runSwarmTaskLifecycle(task.ContainerID, name, key, action, target, onRefresh)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(ui.ReadContext(), 15*time.Second)
		defer cancel()
		_, err := resolver.ResolveSwarmTaskContainer(ctx, task)
		ui.QueueReadResult(func() {
			if !ui.canActOnCurrentSwarmTask(task) {
				return
			}
			if err != nil {
				ui.ShowError(err)
				if errors.Is(err, docker.ErrStaleSwarmTask) && onRefresh != nil {
					onRefresh()
				}
				return
			}
			ui.openSwarmTaskContainerAction(task.ContainerID, name, key, target)
		})
	}()
}

func swarmTaskContainerName(task dockertypes.SwarmTask) string {
	name := task.ContainerName
	if name == "" {
		name = task.Name
	}
	if name == "" {
		name = shared.TruncName(task.ContainerID, 12)
	}
	return name
}

func (ui *UI) showUnavailableSwarmAction(task dockertypes.SwarmTask) {
	if task.ContainerID == "" {
		ui.ShowError(errors.New("this task has no container"))
		return
	}
	node := task.NodeName
	if node == "" {
		node = task.NodeID
	}
	ui.ShowError(
		fmt.Errorf(
			"container actions require a configured Docker endpoint for node %s (%s)",
			node,
			task.NodeID,
		),
	)
}

func swarmLifecycleAction(key rune) string {
	switch key {
	case 's':
		return "Start"
	case 'S':
		return "Stop"
	case 'r':
		return "Restart"
	case 'd':
		return "Remove"
	default:
		return ""
	}
}

func (ui *UI) runSwarmTaskLifecycle(
	id, name string, key rune, action string,
	target func(context.Context) (*docker.Client, error), onRefresh func(),
) {
	executor := handlers.NewOperationExecutor(ui)
	message := fmt.Sprintf(
		"%s container %s? The service's desired replica count stays the same. Swarm may replace this task.",
		action,
		name,
	)
	executor.ExecuteWithConfirmation(message, func() error {
		ctx, cancel := context.WithTimeout(executor.Context(), 30*time.Second)
		defer cancel()
		engine, err := target(ctx)
		if err != nil {
			return err
		}
		timeout := 10 * time.Second
		switch key {
		case 's':
			return engine.StartContainer(ctx, id)
		case 'S':
			return engine.StopContainer(ctx, id, &timeout)
		case 'r':
			return engine.RestartContainer(ctx, id, &timeout)
		default:
			return engine.RemoveContainer(ctx, id, true)
		}
	}, onRefresh)
}

func (ui *UI) openSwarmTaskContainerAction(
	id, name string,
	key rune,
	target func(context.Context) (*docker.Client, error),
) {
	switch key {
	case 'i':
		handlers.NewActionHandlers(ui).
			HandleInspectAction("container", id, func(ctx context.Context, id string) (map[string]any, error) {
				ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
				defer cancel()
				engine, err := target(ctx)
				if err != nil {
					return nil, err
				}
				return engine.InspectContainer(ctx, id)
			})
	case 'm':
		ui.showContainerStats(name, func(ctx context.Context) (containerapi.StatsResponse, error) {
			engine, err := target(ctx)
			if err != nil {
				return containerapi.StatsResponse{}, err
			}
			return engine.GetContainerStats(ctx, id)
		})
	case 'a':
		ui.attachTerminalWith(name, func(ctx context.Context) (*services.ContainerTerminal, error) {
			engine, err := target(ctx)
			if err != nil {
				return nil, err
			}
			return engine.Container.AttachTerminal(ctx, id)
		})
	case 'A', 'e':
		exec := func(_ context.Context, id string, args []string, tty bool) (string, error) {
			ctx, cancel := context.WithTimeout(ui.ReadContext(), 30*time.Second)
			defer cancel()
			engine, err := target(ctx)
			if err != nil {
				return "", err
			}
			return engine.ExecContainer(ctx, id, args, tty)
		}
		if key == 'A' {
			ui.shellView = shell.NewView(ui, id, name, ui.ShowCurrentView, exec)
			ui.displayShellView(id, name)
		} else {
			handlers.NewActionHandlers(ui).HandleExecAction(id, name, exec)
		}
	}
}
