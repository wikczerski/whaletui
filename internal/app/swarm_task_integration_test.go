package app

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/client"
	"github.com/rivo/tview"
	"github.com/stretchr/testify/require"
	"github.com/wikczerski/whaletui/internal/config"
	dockertypes "github.com/wikczerski/whaletui/internal/docker/types"
	"github.com/wikczerski/whaletui/internal/ui/constants"
	"github.com/wikczerski/whaletui/internal/ui/core"
)

func TestSwarmTaskContainerActionsIntegration(t *testing.T) {
	host := os.Getenv("WHALETUI_TEST_SWARM_HOST")
	workerHost := os.Getenv("WHALETUI_TEST_SWARM_TASK_WORKER_HOST")
	if host == "" || workerHost == "" {
		t.Skip(
			"set WHALETUI_TEST_SWARM_HOST and WHALETUI_TEST_SWARM_TASK_WORKER_HOST " +
				"to a disposable two-node Swarm with alpine:3.22",
		)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	manager := newTaskTestEngine(t, host)
	worker := newTaskTestEngine(t, workerHost)
	managerInfo, err := manager.Info(ctx, client.InfoOptions{})
	require.NoError(t, err)
	workerInfo, err := worker.Info(ctx, client.InfoOptions{})
	require.NoError(t, err)
	require.True(t, managerInfo.Info.Swarm.ControlAvailable)
	require.NotEmpty(t, workerInfo.Info.Swarm.NodeID)
	require.NotEqual(t, managerInfo.Info.Swarm.NodeID, workerInfo.Info.Swarm.NodeID)
	workerID := workerInfo.Info.Swarm.NodeID

	cfg := config.DefaultConfig()
	cfg.DockerHost = host
	cfg.RefreshInterval = 1
	cfg.SwarmNodes = map[string]config.SwarmNodeEndpoint{workerID: {Host: workerHost}}
	dashboardApp, err := New(cfg)
	require.NoError(t, err)
	defer dashboardApp.Shutdown()

	name := fmt.Sprintf("whaletui-task-%x", time.Now().UnixNano())
	service, err := manager.ServiceCreate(ctx, client.ServiceCreateOptions{Spec: swarm.ServiceSpec{
		Annotations: swarm.Annotations{Name: name},
		Mode:        swarm.ServiceMode{Global: &swarm.GlobalService{}},
		TaskTemplate: swarm.TaskSpec{ContainerSpec: &swarm.ContainerSpec{
			Image:   "alpine:3.22",
			Command: []string{"/bin/sh", "-c"},
			Args: []string{
				`echo whaletui-task-log; while IFS= read -r line; do ` +
					`printf 'whaletui-response:%s\n' "$line"; stty size; done`,
			},
			TTY:       true,
			OpenStdin: true,
		}},
	}})
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if _, err := manager.ServiceRemove(
			cleanup,
			service.ID,
			client.ServiceRemoveOptions{},
		); err != nil {
			t.Errorf("remove fixture service: %v", err)
		}
	})
	managerTask := waitForRunningTask(
		t,
		ctx,
		manager,
		service.ID,
		managerInfo.Info.Swarm.NodeID,
		"",
	)
	workerTask := waitForRunningTask(t, ctx, manager, service.ID, workerID, "")
	managerContainerID := managerTask.Status.ContainerStatus.ContainerID
	managerContainer, err := manager.ContainerInspect(
		ctx,
		managerContainerID,
		client.ContainerInspectOptions{},
	)
	require.NoError(t, err)
	workerContainerID := workerTask.Status.ContainerStatus.ContainerID
	workerContainer, err := worker.ContainerInspect(
		ctx,
		workerContainerID,
		client.ContainerInspectOptions{},
	)
	require.NoError(t, err)

	dashboard := dashboardApp.GetUI()
	terminal := requireComponent[*tview.Application](t, dashboard.GetApp())
	pages := requireComponent[*tview.Pages](t, dashboard.GetPages())
	screen := tcell.NewSimulationScreen("")
	terminal.SetScreen(screen)
	screen.SetSize(180, 46)
	done := make(chan error, 1)
	go func() { done <- dashboardApp.Run() }()
	t.Cleanup(terminal.Stop)

	terminal.QueueUpdateDraw(func() { dashboard.SwitchView(constants.ViewSwarmServices) })
	require.Eventually(t, func() bool {
		return strings.Contains(renderedScreen(terminal, screen), name)
	}, 8*time.Second, 40*time.Millisecond)
	sendTaskKey(terminal, tcell.KeyDown, 0)
	sendTaskKey(terminal, tcell.KeyRune, 't')
	require.Eventually(t, func() bool {
		return strings.Contains(renderedScreen(terminal, screen), "Tasks: "+name)
	}, 6*time.Second, 40*time.Millisecond)

	selectTask := func(id string) dockertypes.SwarmTask {
		var selected dockertypes.SwarmTask
		require.Eventually(t, func() bool {
			terminal.QueueUpdateDraw(func() {
				view, ok := dashboard.GetCurrentView().(interface {
					GetTable() *tview.Table
					GetSelectedItem() *dockertypes.SwarmTask
				})
				if !ok {
					return
				}
				table := view.GetTable()
				for row := 1; row < table.GetRowCount(); row++ {
					table.Select(row, 0)
					if item := view.GetSelectedItem(); item != nil && item.ID == id {
						selected = *item
						return
					}
				}
			})
			return selected.ID == id
		}, 8*time.Second, 40*time.Millisecond)
		return selected
	}

	selectTask(managerTask.ID)
	verifyTaskExec(t, terminal, pages, screen, managerContainer.Container.Config.Hostname)
	originalWorkerTask := selectTask(workerTask.ID)
	sendTaskKey(terminal, tcell.KeyRune, 'l')
	require.Eventually(t, func() bool {
		return strings.Contains(renderedScreen(terminal, screen), "whaletui-task-log")
	}, 6*time.Second, 40*time.Millisecond)
	sendTaskKey(terminal, tcell.KeyEscape, 0)
	selectTask(workerTask.ID)

	sendTaskKey(terminal, tcell.KeyRune, 'm')
	require.Eventually(t, func() bool {
		return strings.Contains(renderedScreen(terminal, screen), "Network I/O")
	}, 8*time.Second, 40*time.Millisecond)
	sendTaskKey(terminal, tcell.KeyEscape, 0)
	selectTask(workerTask.ID)
	verifyTaskExec(t, terminal, pages, screen, workerContainer.Container.Config.Hostname)
	selectTask(workerTask.ID)
	verifyWorkerTaskAttach(t, ctx, dashboardApp.services, originalWorkerTask)

	sendTaskKey(terminal, tcell.KeyRune, 'S')
	require.Eventually(t, func() bool {
		return dashboardPageName(terminal, pages) == "confirm_modal"
	}, 6*time.Second, 40*time.Millisecond)
	sendTaskKey(terminal, tcell.KeyEnter, 0)
	replacement := waitForRunningTask(t, ctx, manager, service.ID, workerID, workerTask.ID)
	require.NotEqual(
		t,
		workerContainer.Container.ID,
		replacement.Status.ContainerStatus.ContainerID,
	)

	terminal.QueueUpdateDraw(
		func() { dashboard.ActOnSwarmTask(originalWorkerTask, 'm', func() {}) },
	)
	require.Eventually(t, func() bool {
		return dashboardPageName(terminal, pages) == "error_modal"
	}, 6*time.Second, 40*time.Millisecond, "a stale task must not open the replacement's stats")
	sendTaskKey(terminal, tcell.KeyEnter, 0)
	selectTask(replacement.ID)
	sendTaskKey(terminal, tcell.KeyEscape, 0)
	require.Eventually(t, func() bool {
		visible := renderedScreen(terminal, screen)
		return strings.Contains(visible, "Swarm Services") &&
			!strings.Contains(visible, "Tasks: "+name)
	}, 6*time.Second, 40*time.Millisecond)
	sendTaskKey(terminal, tcell.KeyRune, 'q')
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("dashboard did not exit after q")
	}
}

func newTaskTestEngine(t *testing.T, host string) *client.Client {
	t.Helper()
	engine, err := client.New(client.WithHost(host))
	require.NoError(t, err)
	t.Cleanup(func() { _ = engine.Close() })
	return engine
}

func waitForRunningTask(
	t *testing.T, ctx context.Context, manager *client.Client, serviceID, nodeID, previousID string,
) swarm.Task {
	t.Helper()
	var running swarm.Task
	require.Eventually(t, func() bool {
		tasks, err := manager.TaskList(ctx, client.TaskListOptions{
			Filters: client.Filters{}.Add("service", serviceID).Add("node", nodeID),
		})
		if err != nil {
			return false
		}
		for _, task := range tasks.Items {
			if task.ID != previousID && task.DesiredState == swarm.TaskStateRunning &&
				task.Status.State == swarm.TaskStateRunning {
				if status := task.Status.ContainerStatus; status != nil &&
					status.ContainerID != "" {
					running = task
					return true
				}
			}
		}
		return false
	}, 25*time.Second, 250*time.Millisecond)
	return running
}

func verifyTaskExec(
	t *testing.T,
	terminal *tview.Application,
	pages *tview.Pages,
	screen tcell.SimulationScreen,
	hostname string,
) {
	t.Helper()
	sendTaskKey(terminal, tcell.KeyRune, 'e')
	require.Eventually(t, func() bool {
		var active bool
		terminal.QueueUpdate(func() {
			input, ok := terminal.GetFocus().(*tview.InputField)
			active = ok && strings.Contains(input.GetLabel(), "Exec Command")
		})
		return active
	}, 6*time.Second, 40*time.Millisecond)
	typeDashboardCommand(terminal, "hostname")
	require.Eventually(t, func() bool {
		return dashboardPageName(terminal, pages) == "exec_output_modal" &&
			strings.Contains(renderedScreen(terminal, screen), hostname)
	}, 6*time.Second, 40*time.Millisecond)
	sendTaskKey(terminal, tcell.KeyEnter, 0)
}

func verifyWorkerTaskAttach(
	t *testing.T,
	parent context.Context,
	services *core.ServiceFactory,
	task dockertypes.SwarmTask,
) {
	t.Helper()
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	engine, err := services.ResolveSwarmTaskContainer(ctx, task)
	require.NoError(t, err)
	terminal, err := engine.Container.AttachTerminal(ctx, task.ContainerID)
	require.NoError(t, err)
	defer func() { _ = terminal.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = terminal.Close() })
	defer stop()
	require.True(t, terminal.AcceptsInput())
	require.NoError(t, terminal.Resize(ctx, 93, 37))

	output, writer := io.Pipe()
	defer func() { _ = output.Close() }()
	go func() { _ = writer.CloseWithError(terminal.CopyOutput(writer, io.Discard)) }()
	_, err = io.WriteString(terminal, "worker-attach\n")
	require.NoError(t, err)
	scanner := bufio.NewScanner(output)
	var receivedInput, receivedSize bool
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		receivedInput = receivedInput || line == "whaletui-response:worker-attach"
		receivedSize = receivedSize || line == "37 93"
		if receivedInput && receivedSize {
			break
		}
	}
	require.NoError(t, scanner.Err())
	require.True(t, receivedInput, "worker task did not receive attach input")
	require.True(t, receivedSize, "worker task did not receive terminal resize")
}

func sendTaskKey(terminal *tview.Application, key tcell.Key, character rune) {
	terminal.QueueEvent(tcell.NewEventKey(key, character, tcell.ModNone))
}
