package ui

import (
	"context"
	"sync"

	"github.com/gdamore/tcell/v2"
)

type readDispatcher struct {
	ctx    context.Context
	cancel context.CancelFunc
	event  *tcell.EventKey

	mu      sync.Mutex
	results []func()
}

func newReadDispatcher() *readDispatcher {
	ctx, cancel := context.WithCancel(context.Background())
	return &readDispatcher{
		ctx:    ctx,
		cancel: cancel,
		event:  tcell.NewEventKey(tcell.KeyNUL, 0, tcell.ModNone),
	}
}

// ReadContext ends when the UI is requested to stop or its event loop exits.
func (ui *UI) ReadContext() context.Context { return ui.reads.ctx }

// CanDisplayReadResult reports whether a read may open a details or error view.
func (ui *UI) CanDisplayReadResult() bool {
	return !ui.IsModalActive() && ui.shellView == nil
}

// QueueReadResult schedules work on the event loop without waiting for it.
func (ui *UI) QueueReadResult(apply func()) {
	dispatcher := ui.reads
	dispatcher.mu.Lock()
	if dispatcher.ctx.Err() != nil {
		dispatcher.mu.Unlock()
		return
	}
	needsWakeup := len(dispatcher.results) == 0
	dispatcher.results = append(dispatcher.results, apply)
	dispatcher.mu.Unlock()
	if needsWakeup {
		ui.app.QueueEvent(dispatcher.event)
	}
}

func (ui *UI) applyReadResults() {
	dispatcher := ui.reads
	dispatcher.mu.Lock()
	results := dispatcher.results
	dispatcher.results = nil
	dispatcher.mu.Unlock()
	for _, apply := range results {
		if dispatcher.ctx.Err() != nil {
			return
		}
		apply()
	}
}

func (ui *UI) stopReads() {
	if ui.reads == nil {
		return
	}
	ui.reads.cancel()
	ui.reads.mu.Lock()
	defer ui.reads.mu.Unlock()
	ui.reads.results = nil
}
