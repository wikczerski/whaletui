// Package readtask runs Docker reads without blocking the dashboard event loop.
package readtask

import (
	"context"
	"time"
)

// Dispatcher publishes read results on the dashboard's event loop.
type Dispatcher interface {
	ReadContext() context.Context
	QueueReadResult(func())
}

// Task tracks a single read and suppresses superseded results. Its methods
// and result callbacks run on the dispatcher's event loop.
type Task[T any] struct {
	current *request
}

type request struct {
	cancel context.CancelFunc
}

// Start cancels the previous read and fetches fresh data. UI implementations
// without a dispatcher perform the read inline.
func (t *Task[T]) Start(
	ui any,
	timeout time.Duration,
	read func(context.Context) (T, error),
	apply func(T, error),
) {
	t.Cancel()
	dispatcher, ok := ui.(Dispatcher)
	if !ok {
		value, err := read(context.Background())
		apply(value, err)
		return
	}

	ctx, cancel := context.WithCancel(dispatcher.ReadContext())
	if ctx.Err() != nil {
		cancel()
		return
	}
	active := &request{cancel: cancel}
	t.current = active
	go func() {
		readCtx, stopRead := context.WithTimeout(ctx, timeout)
		value, err := read(readCtx)
		stopRead()
		if ctx.Err() != nil {
			return
		}
		dispatcher.QueueReadResult(func() {
			if t.current != active || ctx.Err() != nil {
				return
			}
			t.Cancel()
			apply(value, err)
		})
	}()
}

// Pending reports whether a result is still outstanding.
func (t *Task[T]) Pending() bool { return t.current != nil }

// Cancel prevents an outstanding result from changing the dashboard.
func (t *Task[T]) Cancel() {
	if t.current != nil {
		t.current.cancel()
		t.current = nil
	}
}
