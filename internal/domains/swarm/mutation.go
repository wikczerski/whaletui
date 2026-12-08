package swarm

import (
	"context"
	"errors"
	"time"

	"github.com/wikczerski/whaletui/internal/ui/interfaces"
	"github.com/wikczerski/whaletui/internal/ui/readtask"
)

// mutation keeps writes alive across view changes and prevents a second write
// from superseding an operation the user already confirmed.
type mutation struct {
	task readtask.Task[struct{}]
}

func (m *mutation) run(
	ui interfaces.SharedUIInterface,
	execute func(context.Context) error,
	complete func(error),
) {
	if m.task.Pending() {
		ui.ShowError(errors.New("a Swarm operation is already in progress"))
		return
	}
	m.task.Start(ui, 30*time.Second, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, execute(ctx)
	}, func(_ struct{}, err error) {
		complete(err)
	})
}
