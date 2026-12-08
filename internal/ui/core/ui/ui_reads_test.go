package ui

import (
	"context"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/stretchr/testify/require"
	uishared "github.com/wikczerski/whaletui/internal/ui/shared"
)

func TestSlowResourceReadLeavesInputResponsive(t *testing.T) {
	ui, err := New(nil, "", nil, nil, nil)
	require.NoError(t, err)
	table := uishared.NewBaseView[string](ui, "resources", []string{"Name"})
	table.FormatRow = func(item string) []string { return []string{item} }
	started := make(chan struct{})
	release := make(chan struct{})
	table.ListItems = func(ctx context.Context) ([]string, error) {
		close(started)
		select {
		case <-release:
			return []string{"alpha", "beta"}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	ui.app.SetScreen(tcell.NewSimulationScreen("UTF-8"))
	ui.app.SetRoot(table.GetView(), true)
	input := make(chan struct{}, 1)
	ui.app.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Rune() == 'k' {
			table.Search("beta")
			input <- struct{}{}
			return nil
		}
		return ui.handleGlobalKeyBindings(event)
	})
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
	go ui.app.QueueUpdateDraw(table.Refresh)

	waitSignal(t, started, "resource read did not start")
	ui.app.QueueEvent(tcell.NewEventKey(tcell.KeyRune, 'k', tcell.ModNone))
	waitSignal(t, input, "keyboard event blocked behind the running Docker read")
	close(release)

	require.Eventually(t, func() bool {
		applied := false
		ui.app.QueueUpdate(func() {
			applied = len(table.GetItems()) == 1 && table.GetItems()[0] == "beta"
		})
		return applied
	}, time.Second, 5*time.Millisecond)
}

func waitSignal(t *testing.T, signal <-chan struct{}, failure string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(time.Second):
		t.Fatal(failure)
	}
}
