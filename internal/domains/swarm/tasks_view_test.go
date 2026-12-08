package swarm

import (
	"context"
	"errors"
	"testing"

	"github.com/rivo/tview"
	"github.com/stretchr/testify/require"
	"github.com/wikczerski/whaletui/internal/config"
	dockertypes "github.com/wikczerski/whaletui/internal/docker/types"
	uimocks "github.com/wikczerski/whaletui/internal/mocks/ui"
)

type taskViewUI struct {
	*uimocks.MockUIInterface
	currentView any
	loggedTask  string
	actionTask  dockertypes.SwarmTask
	actionKey   rune
}

func (ui *taskViewUI) CanActOnSwarmTask(task dockertypes.SwarmTask) bool {
	return task.OnConnectedEngine || task.NodeID == "configured-worker"
}

func (ui *taskViewUI) ShowSwarmTaskLogs(id, _ string) {
	ui.loggedTask = id
}

func (ui *taskViewUI) ActOnSwarmTask(task dockertypes.SwarmTask, key rune, _ func()) {
	ui.actionTask, ui.actionKey = task, key
}

func (ui *taskViewUI) GetCurrentView() any {
	return ui.currentView
}

func TestTasksViewSelectionAndActions(t *testing.T) {
	ui := &taskViewUI{MockUIInterface: uimocks.NewMockUIInterface(t)}
	ui.EXPECT().GetThemeManager().Return(config.NewThemeManager(""))
	view := NewTasksView(
		ui,
		"svc",
		"web",
		func(_ context.Context, id string) ([]dockertypes.SwarmTask, error) {
			require.Equal(t, "svc", id)
			return nil, nil
		},
	)
	ui.currentView = view

	worker := dockertypes.SwarmTask{
		ID: "task-id", ServiceID: "svc", ContainerID: "worker-container",
		NodeID: "configured-worker", NodeName: "worker", Slot: 2, State: "running",
	}
	pending := dockertypes.SwarmTask{ID: "pending", ServiceID: "svc", Slot: 1, State: "pending"}
	local := dockertypes.SwarmTask{
		ID: "old-task", ServiceID: "svc", ContainerID: "removed-container",
		OnConnectedNode: true, Error: "container exited\nwith status 1",
	}
	view.SetItems([]dockertypes.SwarmTask{worker, pending, local})
	view.ClearSearch()
	view.GetTable().Select(2, 0)
	view.Search("pending")
	require.Equal(t, pending.ID, view.GetSelectedItem().ID)

	view.handleAction('l', pending)
	require.Equal(t, pending.ID, ui.loggedTask)
	ui.EXPECT().ShowError(errors.New("this task has no container to act on"))
	view.handleAction('e', pending)
	require.Zero(t, ui.actionKey)

	view.ClearSearch()
	require.Equal(t, pending.ID, view.GetSelectedItem().ID)
	view.handleAction('m', worker)
	require.Equal(t, worker, ui.actionTask)
	require.Equal(t, 'm', ui.actionKey)
	require.Equal(t, "Connected engine", view.taskAccess(dockertypes.SwarmTask{
		ContainerID: "available", OnConnectedNode: true, OnConnectedEngine: true,
	}))
	require.Equal(t, "Container unavailable", view.taskAccess(local))
	require.Equal(t, "Worker configured", view.taskAccess(worker))
	require.Equal(t, "container exited with status 1", view.formatRow(local)[7])

	view.Search("absent")
	require.Nil(t, view.GetSelectedItem())
	flex, ok := view.GetView().(*tview.Flex)
	require.True(t, ok)
	status, ok := flex.GetItem(1).(*tview.TextView)
	require.True(t, ok)
	require.Equal(t, "No tasks match the filter", status.GetText(false))
}
