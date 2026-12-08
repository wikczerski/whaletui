package volume

import (
	"context"
	"errors"
	"time"

	"github.com/wikczerski/whaletui/internal/shared"
	"github.com/wikczerski/whaletui/internal/ui/formatters"
	"github.com/wikczerski/whaletui/internal/ui/handlers"
	"github.com/wikczerski/whaletui/internal/ui/interfaces"
	uishared "github.com/wikczerski/whaletui/internal/ui/shared"
	"github.com/wikczerski/whaletui/internal/ui/utils"
)

// VolumesView displays and manages Docker volumes
type VolumesView struct {
	*uishared.BaseView[shared.Volume]
	handlers *handlers.ActionHandlers
}

// NewVolumesView creates a new volumes view
func NewVolumesView(ui interfaces.UIInterface) *VolumesView {
	headers := []string{"Name", "Driver", "Mountpoint", "Created", "Size"}
	baseView := uishared.NewBaseView[shared.Volume](ui, "volumes", headers)

	vv := &VolumesView{
		BaseView: baseView,
		handlers: handlers.NewActionHandlers(ui),
	}

	setupVolumeViewCallbacks(vv)
	setupVolumeCharacterLimits(vv, ui)
	return vv
}

// setupVolumeViewCallbacks sets up the callbacks for the volumes view
func setupVolumeViewCallbacks(vv *VolumesView) {
	vv.setupBasicCallbacks()
	vv.setupActionCallbacks()
}

// setupBasicCallbacks sets up the basic view callbacks
func (vv *VolumesView) setupBasicCallbacks() {
	vv.ListItems = vv.listVolumes
	vv.FormatRow = func(v shared.Volume) []string { return vv.formatVolumeRow(&v) }
	vv.GetItemID = func(v shared.Volume) string { return v.Name }
	vv.GetCreatedAt = func(v shared.Volume) time.Time { return v.CreatedAt }
	vv.GetItemName = func(v shared.Volume) string { return v.Name }
}

// setupActionCallbacks sets up the action-related callbacks
func (vv *VolumesView) setupActionCallbacks() {
	vv.HandleKeyPress = func(key rune, v shared.Volume) { vv.handleAction(key, &v) }
	vv.ShowDetailsCallback = func(v shared.Volume) { vv.showVolumeDetails(&v) }
	vv.GetActions = vv.getVolumeActions
}

func (vv *VolumesView) listVolumes(ctx context.Context) ([]shared.Volume, error) {
	service := vv.getVolumeService(vv.GetUI().GetServicesAny())
	if service == nil {
		return []shared.Volume{}, nil
	}
	return service.ListVolumes(ctx)
}

func (vv *VolumesView) getVolumeService(services any) interfaces.VolumeService {
	if factory, ok := services.(interfaces.ServiceFactoryInterface); ok {
		return factory.GetVolumeService()
	}
	return nil
}

func (vv *VolumesView) formatVolumeRow(volume *shared.Volume) []string {
	return []string{
		volume.Name,
		volume.Driver,
		volume.Mountpoint,
		formatters.FormatTime(volume.CreatedAt),
		volume.Size,
	}
}

func (vv *VolumesView) getVolumeActions() map[rune]string {
	return map[rune]string{
		'd': "Delete",
		'r': "Remove",
		'i': "Inspect",
	}
}

func (vv *VolumesView) handleAction(key rune, item *shared.Volume) {
	service := vv.getVolumeService(vv.GetUI().GetServicesAny())
	if service == nil {
		return
	}
	switch key {
	case 'd', 'r':
		vv.handlers.HandleDeleteAction(
			"volume",
			item.Name,
			item.Name,
			func(ctx context.Context, id string, _ bool) error {
				return service.RemoveVolume(ctx, id, false)
			},
			vv.Refresh,
		)
	case 'i':
		vv.handlers.HandleInspectAction("volume", item.Name, service.InspectVolume)
	}
}

func (vv *VolumesView) showVolumeDetails(item *shared.Volume) {
	service := vv.getVolumeService(vv.GetUI().GetServicesAny())
	if service == nil {
		vv.ShowItemDetails(*item, nil, errors.New("volume service not available"))
		return
	}
	vv.InspectItem(*item, service.InspectVolume)
}

// setupVolumeCharacterLimits sets up character limits for table columns
func setupVolumeCharacterLimits(vv *VolumesView, ui interfaces.UIInterface) {
	// Define column types for volumes table
	columnTypes := []string{"name", "driver", "mountpoint", "created", "size"}
	vv.SetColumnTypes(columnTypes)

	// Create formatter from theme manager
	formatter := utils.NewTableFormatterFromTheme(ui.GetThemeManager())
	vv.SetFormatter(formatter)
}
