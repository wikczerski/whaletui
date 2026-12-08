package ui

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/wikczerski/whaletui/internal/docker/services"
	"github.com/wikczerski/whaletui/internal/ui/views/shell"
)

func (ui *UI) attachTerminal(containerID, containerName string) {
	service, ok := ui.GetContainerService().(interface {
		AttachTerminal(context.Context, string) (*services.ContainerTerminal, error)
	})
	if !ok {
		ui.ShowError(errors.New("container terminal service not available"))
		return
	}

	ui.attachTerminalWith(
		containerName,
		func(ctx context.Context) (*services.ContainerTerminal, error) {
			return service.AttachTerminal(ctx, containerID)
		},
	)
}

func (ui *UI) attachTerminalWith(
	containerName string,
	attach func(context.Context) (*services.ContainerTerminal, error),
) {
	ctx := ui.ReadContext()
	var err error
	if !ui.app.Suspend(func() {
		connectCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		session, attachErr := attach(connectCtx)
		cancel()
		if attachErr != nil {
			err = attachErr
			return
		}
		err = shell.RunAttachedTerminal(ctx, session)
	}) {
		err = errors.New("could not suspend the dashboard for terminal attach")
	}
	if err != nil && ctx.Err() == nil {
		ui.ShowError(fmt.Errorf("attach to %s: %w", containerName, err))
	}
}
