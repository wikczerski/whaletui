package ui

import (
	"context"
	"fmt"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/stretchr/testify/require"
	"github.com/wikczerski/whaletui/internal/ui/core"
)

type composeTestFactory struct {
	*core.ServiceFactory
}

func (factory composeTestFactory) RunWorkflow(_ context.Context, args []string, _ io.Reader, stdout, _ io.Writer) error {
	if len(args) < 2 {
		return fmt.Errorf("unexpected workflow command: %v", args)
	}
	var result string
	switch {
	case slices.Equal(args[:2], []string{"compose", "ls"}):
		result = `[{"Name":"sample","Status":"running(1)","ConfigFiles":"compose.yaml"}]`
	case slices.Equal(args[:2], []string{"container", "ls"}):
		result = "sample\nsample\nother\n"
	case slices.Contains(args, "ps"):
		result = `{"ID":"123","Service":"web","Name":"sample-web-1","Image":"alpine","State":"running","Status":"Up 2 minutes"}
{"ID":"456","Service":"db","Name":"sample-db-1","Image":"redis","State":"exited","Status":"Exited (0)"}`
	case slices.Contains(args, "config"):
		result = "web\ndb\nworker\n"
	default:
		return fmt.Errorf("unexpected workflow command: %v", args)
	}
	_, err := io.WriteString(stdout, result)
	return err
}

func TestComposeProjectsToServicesAndBack(t *testing.T) {
	factory := composeTestFactory{ServiceFactory: core.NewServiceFactory(nil)}
	ui, err := New(factory, "", nil, nil, nil)
	require.NoError(t, err)
	ui.viewContainer = tview.NewFlex()
	ui.mainFlex = tview.NewFlex().AddItem(ui.viewContainer, 0, 1, true)
	ui.commandInput = ui.commandHandler.CreateCommandInput()
	ui.searchInput = ui.searchHandler.CreateSearchInput()
	ui.setupMainPages(ui.commandInput)
	ui.setupKeyBindings()
	ui.app.SetScreen(tcell.NewSimulationScreen("UTF-8"))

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
	awaitTable := func(check func(*tview.Table) bool) {
		t.Helper()
		require.Eventually(t, func() bool {
			ok := false
			ui.app.QueueUpdate(func() {
				if table, focused := ui.app.GetFocus().(*tview.Table); focused {
					ok = check(table)
				}
			})
			return ok
		}, 2*time.Second, 5*time.Millisecond)
	}
	projects := func(table *tview.Table) bool {
		return table.GetCell(0, 0).Text == "Project" &&
			table.GetCell(1, 0).Text == "sample" && table.GetCell(1, 2).Text == "2"
	}
	ui.app.QueueUpdate(func() {
		ui.commandHandler.EnterWithText("compose")
		ui.commandHandler.HandleInput(tcell.KeyEnter)
	})
	awaitTable(projects)

	ui.app.QueueEvent(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone))
	awaitTable(func(table *tview.Table) bool {
		return table.GetCell(0, 0).Text == "Service" &&
			table.GetCell(1, 1).Text == "sample-web-1" &&
			table.GetCell(2, 3).Text == "exited" && table.GetCell(3, 3).Text == "Not created"
	})
	ui.app.QueueEvent(tcell.NewEventKey(tcell.KeyBackspace2, 0, tcell.ModNone))
	var beforeRefresh *tview.Table
	awaitTable(func(table *tview.Table) bool {
		if !projects(table) {
			return false
		}
		beforeRefresh = table
		return true
	})

	ui.app.QueueEvent(tcell.NewEventKey(tcell.KeyF5, 0, tcell.ModNone))
	awaitTable(func(table *tview.Table) bool { return table != beforeRefresh && projects(table) })
}
