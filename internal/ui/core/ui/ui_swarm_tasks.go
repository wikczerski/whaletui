package ui

import (
	"context"
	"errors"

	dockertypes "github.com/wikczerski/whaletui/internal/docker/types"
	"github.com/wikczerski/whaletui/internal/domains/swarm"
	"github.com/wikczerski/whaletui/internal/ui/constants"
)

// ShowSwarmServiceTasks opens a searchable task table scoped to the selected service.
func (ui *UI) ShowSwarmServiceTasks(serviceID, serviceName string) {
	factory, ok := ui.services.(interface {
		ListSwarmServiceTasks(context.Context, string) ([]dockertypes.SwarmTask, error)
	})
	if !ok {
		ui.ShowError(errors.New("the Swarm task listing is unavailable"))
		return
	}
	if ui.swarmTasksView != nil {
		ui.swarmTasksView.CancelReads()
	}
	view := swarm.NewTasksView(ui, serviceID, serviceName, factory.ListSwarmServiceTasks)
	ui.swarmTasksView = view
	ui.viewRegistry.Register(
		constants.ViewSwarmTasks, "Tasks: "+serviceName, 0,
		view.GetView(), view.Refresh, view.ActionText(),
		"<Esc> Back to services\n<Enter> Task details\n</> Filter\n<F5> Refresh",
	)
	ui.switchView(constants.ViewSwarmTasks)
}

// ShowSwarmTaskLogs reads task logs through the manager connection.
func (ui *UI) ShowSwarmTaskLogs(taskID, taskName string) {
	ui.showLogs("task", taskID, taskName)
}

func (ui *UI) isSwarmTaskTable() bool {
	return ui.swarmTasksView != nil && ui.currentTable() == ui.swarmTasksView &&
		!ui.inDetailsMode && !ui.inLogsMode && ui.shellView == nil
}

func (ui *UI) canActOnCurrentSwarmTask(task dockertypes.SwarmTask) bool {
	if !ui.isSwarmTaskTable() || ui.IsModalActive() ||
		ui.app.GetFocus() != ui.swarmTasksView.GetTable() {
		return false
	}
	selected := ui.swarmTasksView.GetSelectedItem()
	return selected != nil && selected.ID == task.ID && selected.ServiceID == task.ServiceID &&
		selected.ContainerID == task.ContainerID && selected.NodeID == task.NodeID
}
