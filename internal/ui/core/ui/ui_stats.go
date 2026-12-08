package ui

import (
	"context"
	"errors"
	"fmt"

	dockertypes "github.com/moby/moby/api/types/container"
	"github.com/wikczerski/whaletui/internal/domains/container"
)

// ShowContainerStats opens the live resource usage view for a container.
func (ui *UI) ShowContainerStats(id, name string) {
	service, ok := ui.GetContainerService().(interface {
		GetContainerStats(context.Context, string) (dockertypes.StatsResponse, error)
	})
	if !ok {
		ui.ShowError(errors.New("container stats service not available"))
		return
	}

	ui.showContainerStats(name, func(ctx context.Context) (dockertypes.StatsResponse, error) {
		return service.GetContainerStats(ctx, id)
	})
}

func (ui *UI) showContainerStats(
	name string,
	fetch func(context.Context) (dockertypes.StatsResponse, error),
) {
	ui.clearSpecialModes()
	ui.inDetailsMode = true
	ui.statsView = container.NewStatsView(fetch, ui.ShowCurrentView)
	ui.statsView.SetTextColor(ui.themeManager.GetTextColor())
	ui.viewContainer.Clear()
	ui.viewContainer.SetTitle(fmt.Sprintf(" Stats · %s ", name))
	ui.viewContainer.AddItem(ui.statsView, 0, 1, true)
	ui.app.SetFocus(ui.statsView)
	ui.headerManager.UpdateActions()
	ui.statsView.Refresh()
}
