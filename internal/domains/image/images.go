package image

import (
	"context"
	"errors"
	"time"

	dockerutils "github.com/wikczerski/whaletui/internal/docker/utils"

	"github.com/wikczerski/whaletui/internal/shared"
	"github.com/wikczerski/whaletui/internal/ui/formatters"
	"github.com/wikczerski/whaletui/internal/ui/handlers"
	"github.com/wikczerski/whaletui/internal/ui/interfaces"
	uishared "github.com/wikczerski/whaletui/internal/ui/shared"
	"github.com/wikczerski/whaletui/internal/ui/utils"
)

// ImagesView displays and manages Docker images
type ImagesView struct {
	*uishared.BaseView[shared.Image]
	handlers *handlers.ActionHandlers
}

// NewImagesView creates a new images view
func NewImagesView(ui interfaces.UIInterface) *ImagesView {
	headers := []string{"ID", "Repository", "Tag", "Size", "Created", "Containers"}
	baseView := uishared.NewBaseView[shared.Image](ui, "images", headers)

	iv := &ImagesView{
		BaseView: baseView,
		handlers: handlers.NewActionHandlers(ui),
	}

	iv.setupCallbacks()
	iv.setupCharacterLimits(ui)
	return iv
}

// setupCallbacks sets up all the callback functions for the images view
func (iv *ImagesView) setupCallbacks() {
	iv.setupBasicCallbacks()
	iv.setupActionCallbacks()
}

// setupBasicCallbacks sets up the basic view callbacks
func (iv *ImagesView) setupBasicCallbacks() {
	iv.ListItems = iv.listImages
	iv.FormatRow = func(i shared.Image) []string { return iv.formatImageRow(&i) }
	iv.GetItemID = func(i shared.Image) string { return i.ID }
	iv.GetCreatedAt = func(i shared.Image) time.Time { return i.Created }
	iv.GetItemName = func(i shared.Image) string {
		if len(i.RepoTags) == 0 {
			return i.ID
		}
		return i.RepoTags[0]
	}
}

// setupActionCallbacks sets up the action-related callbacks
func (iv *ImagesView) setupActionCallbacks() {
	iv.HandleKeyPress = func(key rune, i shared.Image) { iv.handleAction(key, &i) }
	iv.ShowDetailsCallback = func(i shared.Image) { iv.showImageDetails(&i) }
	iv.GetActions = iv.getImageActions
}

func (iv *ImagesView) listImages(ctx context.Context) ([]shared.Image, error) {
	services := iv.GetUI().GetServicesAny()
	if services == nil {
		return []shared.Image{}, nil
	}

	imageService := iv.getImageService(services)
	if imageService == nil {
		return []shared.Image{}, nil
	}

	images, err := imageService.ListImages(ctx)
	if err != nil {
		return nil, err
	}
	return images, nil
}

// getImageService extracts the image service from the services interface
func (iv *ImagesView) getImageService(services any) interfaces.ImageService {
	serviceFactory, ok := services.(interfaces.ServiceFactoryInterface)
	if !ok {
		return nil
	}

	imageService := serviceFactory.GetImageService()
	if imageService == nil {
		return nil
	}

	return imageService
}

func (iv *ImagesView) formatImageRow(image *shared.Image) []string {
	repo, tag := dockerutils.ParseImageRepository(image.RepoTags)

	return []string{
		image.ID,
		repo,
		tag,
		image.Size,
		formatters.FormatTime(image.Created),
		"0", // shared.Image doesn't have Containers field
	}
}

func (iv *ImagesView) getImageActions() map[rune]string {
	return map[rune]string{
		'd': "Delete",
		'r': "Remove",
		'i': "Inspect",
	}
}

func (iv *ImagesView) handleAction(key rune, item *shared.Image) {
	service := iv.getImageService(iv.GetUI().GetServicesAny())
	if service == nil {
		return
	}
	switch key {
	case 'd', 'r':
		iv.handlers.HandleDeleteAction(
			"image",
			item.ID,
			iv.GetItemName(*item),
			func(ctx context.Context, id string, _ bool) error {
				return service.RemoveImage(ctx, id, false)
			},
			iv.Refresh,
		)
	case 'i':
		iv.handlers.HandleInspectAction("image", item.ID, service.InspectImage)
	}
}

func (iv *ImagesView) showImageDetails(item *shared.Image) {
	service := iv.getImageService(iv.GetUI().GetServicesAny())
	if service == nil {
		iv.ShowItemDetails(*item, nil, errors.New("image service not available"))
		return
	}
	iv.InspectItem(*item, service.InspectImage)
}

// setupCharacterLimits sets up character limits for table columns
func (iv *ImagesView) setupCharacterLimits(ui interfaces.UIInterface) {
	// Define column types for images table
	columnTypes := []string{"id", "repository", "tag", "size", "created", "containers"}
	iv.SetColumnTypes(columnTypes)

	// Create formatter from theme manager
	formatter := utils.NewTableFormatterFromTheme(ui.GetThemeManager())
	iv.SetFormatter(formatter)
}
