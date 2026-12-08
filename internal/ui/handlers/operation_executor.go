package handlers

import (
	"context"
	"time"

	"github.com/rivo/tview"
	"github.com/wikczerski/whaletui/internal/ui/interfaces"
)

// OperationExecutor handles common async operations with error handling and refresh
type OperationExecutor struct {
	ui           interfaces.UIInterface
	refreshDelay time.Duration
}

// NewOperationExecutor creates a new operation executor
func NewOperationExecutor(ui interfaces.UIInterface) *OperationExecutor {
	return &OperationExecutor{
		ui:           ui,
		refreshDelay: 500 * time.Millisecond,
	}
}

// Context is canceled when the dashboard stops.
func (oe *OperationExecutor) Context() context.Context {
	if dashboard, ok := oe.ui.(interface{ ReadContext() context.Context }); ok {
		return dashboard.ReadContext()
	}
	return context.Background()
}

// Execute runs an operation asynchronously with error handling and refresh
func (oe *OperationExecutor) Execute(operation func() error, onRefresh func()) {
	go func() {
		if err := operation(); err != nil {
			oe.handleOperationError(err)
			return
		}

		timer := time.NewTimer(oe.refreshDelay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-oe.Context().Done():
			return
		}
		oe.handleOperationSuccess(onRefresh)
	}()
}

// ExecuteWithConfirmation shows a confirmation dialog before executing an operation
func (oe *OperationExecutor) ExecuteWithConfirmation(
	message string,
	operation func() error,
	onRefresh func(),
) {
	oe.ui.ShowConfirm(message, func(confirmed bool) {
		if !confirmed {
			return
		}
		oe.Execute(operation, onRefresh)
	})
}

// DeleteOperation handles resource deletion with confirmation
func (oe *OperationExecutor) DeleteOperation(
	resourceType, resourceID, resourceName string,
	deleteFunc func(context.Context, string, bool) error,
	onRefresh func(),
) {
	message := "Delete " + resourceType + " " + resourceName + "?"
	operation := func() error {
		return deleteFunc(oe.Context(), resourceID, true)
	}
	oe.ExecuteWithConfirmation(message, operation, onRefresh)
}

// StartOperation handles resource startup
func (oe *OperationExecutor) StartOperation(
	_, resourceID string,
	startFunc func(context.Context, string) error,
	onRefresh func(),
) {
	operation := func() error {
		return startFunc(oe.Context(), resourceID)
	}
	oe.Execute(operation, onRefresh)
}

// StopOperation handles resource shutdown
func (oe *OperationExecutor) StopOperation(
	_, resourceID string,
	stopFunc func(context.Context, string, *time.Duration) error,
	onRefresh func(),
) {
	operation := func() error {
		timeout := 10 * time.Second
		return stopFunc(oe.Context(), resourceID, &timeout)
	}
	oe.Execute(operation, onRefresh)
}

// RestartOperation handles resource restart
func (oe *OperationExecutor) RestartOperation(
	_, resourceID string,
	restartFunc func(context.Context, string, *time.Duration) error,
	onRefresh func(),
) {
	operation := func() error {
		timeout := 10 * time.Second
		return restartFunc(oe.Context(), resourceID, &timeout)
	}
	oe.Execute(operation, onRefresh)
}

// handleOperationError handles operation errors by showing them in the UI
func (oe *OperationExecutor) handleOperationError(err error) {
	oe.queueResult(func() {
		oe.ui.ShowError(err)
	})
}

// handleOperationSuccess handles successful operations by refreshing the UI
func (oe *OperationExecutor) handleOperationSuccess(onRefresh func()) {
	if onRefresh != nil {
		oe.queueResult(onRefresh)
	}
}

func (oe *OperationExecutor) queueResult(result func()) {
	if dashboard, ok := oe.ui.(interface{ QueueReadResult(func()) }); ok {
		dashboard.QueueReadResult(result)
		return
	}
	if app, ok := oe.ui.GetApp().(*tview.Application); ok {
		app.QueueUpdateDraw(result)
	}
}
