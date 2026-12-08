package ui

import (
	"context"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/stretchr/testify/require"
	dockertypes "github.com/wikczerski/whaletui/internal/docker/types"
	"github.com/wikczerski/whaletui/internal/domains/swarm"
	uimocks "github.com/wikczerski/whaletui/internal/mocks/ui"
	"github.com/wikczerski/whaletui/internal/shared"
	"github.com/wikczerski/whaletui/internal/ui/constants"
	"github.com/wikczerski/whaletui/internal/ui/core"
)

type taskNavigationFactory struct {
	*core.ServiceFactory
	task dockertypes.SwarmTask
}

func (factory taskNavigationFactory) ListSwarmServiceTasks(
	_ context.Context,
	serviceID string,
) ([]dockertypes.SwarmTask, error) {
	if serviceID == factory.task.ServiceID {
		return []dockertypes.SwarmTask{factory.task}, nil
	}
	return nil, nil
}

func TestSwarmTaskNavigation(t *testing.T) {
	task := dockertypes.SwarmTask{
		ID: "task-id", ServiceID: "service-id", ContainerID: "container-id", NodeID: "node-id",
	}
	factory := taskNavigationFactory{ServiceFactory: core.NewServiceFactory(nil), task: task}
	ui, err := New(factory, "", nil, nil, nil)
	require.NoError(t, err)

	header := uimocks.NewMockHeaderManagerInterface(t)
	header.On("UpdateDockerInfo").Maybe()
	header.On("UpdateNavigation").Maybe()
	header.On("UpdateActions").Maybe()
	ui.headerManager = header
	ui.viewContainer = tview.NewFlex()
	ui.swarmServicesView = swarm.NewServicesView(ui, nil, nil, nil)
	ui.swarmServicesView.ListItems = nil
	ui.swarmServicesView.SetItems([]shared.SwarmService{{ID: task.ServiceID, Name: "web"}})
	ui.swarmServicesView.ClearSearch()
	ui.registerSwarmServicesView(map[string]string{})
	ui.mainFlex = tview.NewFlex().AddItem(ui.viewContainer, 0, 1, true)
	ui.commandInput = ui.commandHandler.CreateCommandInput()
	ui.searchInput = ui.searchHandler.CreateSearchInput()
	ui.setupMainPages(ui.commandInput)
	ui.setupKeyBindings()
	ui.app.SetScreen(tcell.NewSimulationScreen("UTF-8"))
	ui.switchView(constants.ViewSwarmServices)

	done := make(chan error, 1)
	go func() { done <- ui.Start() }()
	t.Cleanup(func() {
		ui.app.Stop()
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(time.Second):
			t.Error("dashboard did not stop")
		}
	})
	await := func(check func() bool) {
		t.Helper()
		require.Eventually(t, func() bool {
			ok := false
			ui.app.QueueUpdate(func() { ok = check() })
			return ok
		}, time.Second, 5*time.Millisecond)
	}
	ui.app.QueueEvent(tcell.NewEventKey(tcell.KeyRune, 't', tcell.ModNone))
	await(func() bool { return ui.canActOnCurrentSwarmTask(task) })

	ui.app.QueueEvent(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone))
	await(func() bool { return ui.inDetailsMode && !ui.canActOnCurrentSwarmTask(task) })
	ui.app.QueueEvent(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone))
	await(func() bool { return ui.canActOnCurrentSwarmTask(task) })

	ui.app.QueueEvent(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone))
	await(func() bool {
		return ui.GetCurrentView() == ui.swarmServicesView &&
			ui.swarmServicesView.GetSelectedItem().ID == task.ServiceID
	})
}
