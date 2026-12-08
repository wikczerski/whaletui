package swarm

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/rivo/tview"
	dockertypes "github.com/wikczerski/whaletui/internal/docker/types"
	"github.com/wikczerski/whaletui/internal/shared"
	"github.com/wikczerski/whaletui/internal/ui/constants"
	"github.com/wikczerski/whaletui/internal/ui/interfaces"
	uishared "github.com/wikczerski/whaletui/internal/ui/shared"
	"github.com/wikczerski/whaletui/internal/ui/utils"
)

// TasksView displays the tasks that belong to one Swarm service.
type TasksView struct {
	*uishared.BaseView[dockertypes.SwarmTask]
	serviceName string
}

// NewTasksView creates a service-scoped table with per-task container actions.
func NewTasksView(
	ui interfaces.SharedUIInterface,
	serviceID, serviceName string,
	list func(context.Context, string) ([]dockertypes.SwarmTask, error),
) *TasksView {
	headers := []string{
		"Task",
		"Slot",
		"Node",
		"State",
		"Desired",
		"Container",
		"Access",
		"Message",
	}
	base := uishared.NewBaseView[dockertypes.SwarmTask](ui, constants.ViewSwarmTasks, headers)
	view := &TasksView{BaseView: base, serviceName: serviceName}
	base.SetFormatter(utils.NewTableFormatterFromTheme(ui.GetThemeManager()))
	base.ListItems = func(ctx context.Context) ([]dockertypes.SwarmTask, error) {
		return list(ctx, serviceID)
	}
	base.GetItemID = func(task dockertypes.SwarmTask) string { return task.ID }
	base.GetItemName = view.taskName
	base.FormatRow = view.formatRow
	base.GetActions = view.actions
	base.ShowDetailsCallback = view.showTaskDetails
	base.HandleKeyPress = view.handleAction
	view.addTaskStatus()
	return view
}

// ActionText is the task table's keyboard legend.
func (v *TasksView) ActionText() string {
	return "<l> Task logs\n<i> Inspect container\n<m> Stats\n<a> Attach\n<A> Command shell\n" +
		"<e> Exec\n<s> Start\n<S> Stop\n<r> Restart\n<d> Remove"
}

func (v *TasksView) addTaskStatus() {
	status := tview.NewTextView().
		SetText("Loading tasks…").
		SetTextColor(v.GetUI().GetThemeManager().GetTextColor())
	v.GetView().(*tview.Flex).AddItem(status, 1, 0, false)
	v.GetTable().SetSelectionChangedFunc(func(_, _ int) {
		if task := v.GetSelectedItem(); task != nil {
			status.SetText(fmt.Sprintf("%s · %s", v.taskName(*task), v.taskAccess(*task)))
		} else if v.IsSearchActive() {
			status.SetText("No tasks match the filter")
		} else {
			status.SetText("No tasks for this service")
		}
	})
}

func (v *TasksView) actions() map[rune]string {
	return map[rune]string{
		'l': "Task logs",
		'i': "Inspect container",
		'm': "Stats",
		'a': "Attach",
		'A': "Command shell",
		'e': "Exec",
		's': "Start",
		'S': "Stop",
		'r': "Restart",
		'd': "Remove",
	}
}

func (v *TasksView) formatRow(task dockertypes.SwarmTask) []string {
	slot := "—"
	if task.Slot > 0 {
		slot = strconv.Itoa(task.Slot)
	}
	message := task.Error
	if message == "" {
		message = task.Message
	}
	message = strings.Join(strings.Fields(message), " ")
	messageRunes := []rune(message)
	if len(messageRunes) > 45 {
		message = string(messageRunes[:44]) + "…"
	}
	container := shared.TruncName(task.ContainerID, 12)
	if container == "" {
		container = "—"
	}
	return []string{
		shared.TruncName(task.ID, 12),
		slot,
		tview.Escape(taskNode(task)),
		task.State,
		task.DesiredState,
		container,
		v.taskAccess(task),
		tview.Escape(message),
	}
}

func (v *TasksView) taskName(task dockertypes.SwarmTask) string {
	if task.ContainerName != "" {
		return task.ContainerName
	}
	if task.Name != "" {
		return task.Name
	}
	if task.Slot > 0 {
		return fmt.Sprintf("%s.%d", v.serviceName, task.Slot)
	}
	return fmt.Sprintf("%s.%s", v.serviceName, shared.TruncName(task.ID, 12))
}

func taskNode(task dockertypes.SwarmTask) string {
	if task.NodeName != "" {
		return task.NodeName
	}
	if task.NodeID != "" {
		return task.NodeID
	}
	return "Unassigned"
}

func (v *TasksView) taskAccess(task dockertypes.SwarmTask) string {
	switch {
	case task.ContainerID == "":
		return "No container"
	case task.OnConnectedEngine:
		return "Connected engine"
	case task.OnConnectedNode:
		return "Container unavailable"
	case v.canAct(task):
		return "Worker configured"
	default:
		return "Worker not configured"
	}
}

func (v *TasksView) canAct(task dockertypes.SwarmTask) bool {
	dashboard, ok := v.GetUI().(interface {
		CanActOnSwarmTask(dockertypes.SwarmTask) bool
	})
	return ok && dashboard.CanActOnSwarmTask(task)
}

func (v *TasksView) showTaskDetails(task dockertypes.SwarmTask) {
	v.ShowItemDetails(task, map[string]any{
		"Task ID": task.ID, "Service ID": task.ServiceID, "Slot": task.Slot,
		"Node": taskNode(task), "Node ID": task.NodeID, "Node address": task.NodeAddress,
		"State": task.State, "Desired state": task.DesiredState, "Created": task.Created,
		"Container ID": task.ContainerID, "Image": task.Image, "Access": v.taskAccess(task),
		"Message": task.Message, "Error": task.Error, "Exit code": task.ExitCode,
	}, nil)
}

func (v *TasksView) handleAction(key rune, task dockertypes.SwarmTask) {
	if key == 'l' {
		if dashboard, ok := v.GetUI().(interface{ ShowSwarmTaskLogs(string, string) }); ok {
			dashboard.ShowSwarmTaskLogs(task.ID, v.taskName(task))
		}
		return
	}
	if task.ContainerID == "" {
		v.GetUI().ShowError(errors.New("this task has no container to act on"))
		return
	}
	if !v.canAct(task) {
		if task.OnConnectedNode {
			v.GetUI().
				ShowError(errors.New("this task's container is unavailable on the connected engine"))
		} else {
			v.GetUI().
				ShowError(fmt.Errorf(
					"container actions require a configured Docker engine for node %s (%s)",
					taskNode(task), task.NodeID,
				))
		}
		return
	}
	if dashboard, ok := v.GetUI().(interface {
		ActOnSwarmTask(dockertypes.SwarmTask, rune, func())
	}); ok {
		dashboard.ActOnSwarmTask(task, key, v.refreshWhenVisible)
	}
}

func (v *TasksView) refreshWhenVisible() {
	if dashboard, ok := v.GetUI().(interface{ GetCurrentView() any }); ok &&
		dashboard.GetCurrentView() == v {
		v.Refresh()
	}
}
