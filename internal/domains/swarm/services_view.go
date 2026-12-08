package swarm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/wikczerski/whaletui/internal/logger"
	"github.com/wikczerski/whaletui/internal/shared"
	"github.com/wikczerski/whaletui/internal/ui/interfaces"
	uishared "github.com/wikczerski/whaletui/internal/ui/shared"
	"github.com/wikczerski/whaletui/internal/ui/utils"
)

// ServicesView represents the swarm services view
type ServicesView struct {
	*uishared.BaseView[shared.SwarmService]
	presenter     *ServicesPresenter
	modalManager  interfaces.ModalManagerInterface
	headerManager interfaces.HeaderManagerInterface
	log           *slog.Logger
	mutation      mutation
}

// NewServicesView creates a new swarm services view
func NewServicesView(
	ui interfaces.SharedUIInterface,
	serviceService *ServiceService,
	modalManager interfaces.ModalManagerInterface,
	headerManager interfaces.HeaderManagerInterface,
) *ServicesView {
	headers := []string{"ID", "Name", "Image", "Mode", "Replicas", "Status", "Created"}
	baseView := uishared.NewBaseView[shared.SwarmService](ui, "swarm services", headers)

	presenter := NewServicesPresenter(serviceService, logger.GetLogger())

	view := &ServicesView{
		BaseView:      baseView,
		presenter:     presenter,
		modalManager:  modalManager,
		headerManager: headerManager,
		log:           logger.GetLogger(),
	}

	view.setupCallbacks()
	view.setupCharacterLimits(ui)

	return view
}

// handleScale loads the configured replica count before opening the scale form.
func (v *ServicesView) handleScale(service *shared.SwarmService) {
	v.ReadDetails(func(ctx context.Context) (func(), error) {
		replicas, err := v.presenter.GetCurrentReplicas(ctx, service.ID)
		if err != nil {
			return nil, fmt.Errorf("failed to get service info for %q: %w", service.Name, err)
		}
		return func() { v.showScaleModal(context.Background(), service, replicas) }, nil
	})
}

// showScaleModal shows the scale modal for the service
func (v *ServicesView) showScaleModal(
	ctx context.Context,
	selectedService *shared.SwarmService,
	currentReplicas uint64,
) {
	v.GetUI().ShowServiceScaleModal(selectedService.Name, currentReplicas, func(newReplicas int) {
		v.handleServiceScaling(ctx, selectedService, newReplicas)
	})
}

// handleServiceScaling handles the actual service scaling
func (v *ServicesView) handleServiceScaling(
	ctx context.Context,
	selectedService *shared.SwarmService,
	newReplicas int,
) {
	if newReplicas < 0 {
		v.GetUI().ShowError(fmt.Errorf("invalid replica count: %d", newReplicas))
		return
	}

	replicas := uint64(newReplicas)
	v.mutation.run(v.GetUI(), func(operationCtx context.Context) error {
		return v.presenter.ScaleService(operationCtx, selectedService.ID, replicas)
	}, func(err error) {
		if err != nil {
			v.handleScaleError(ctx, selectedService, newReplicas, err)
		} else {
			v.Refresh()
		}
	})
}

// handleScaleError handles scaling errors with advanced recovery options
func (v *ServicesView) handleScaleError(
	ctx context.Context,
	service *shared.SwarmService,
	newReplicas int,
	err error,
) {
	if v.presenter.IsRetryableError(err) {
		v.showRetryDialog(ctx, service, newReplicas, err)
	} else {
		v.showFallbackDialog(ctx, service, newReplicas, err)
	}
}

// showRetryDialog shows the retry dialog for retryable errors
func (v *ServicesView) showRetryDialog(
	ctx context.Context,
	service *shared.SwarmService,
	newReplicas int,
	err error,
) {
	v.GetUI().ShowRetryDialog(
		fmt.Sprintf("scale service '%s' to %d replicas", service.Name, newReplicas),
		err,
		func() error {
			if newReplicas < 0 {
				return fmt.Errorf("invalid replica count: %d", newReplicas)
			}
			return v.presenter.ScaleService(ctx, service.ID, uint64(newReplicas))
		},
		func() {
			v.GetUI().ShowInfo(fmt.Sprintf("Service '%s' successfully scaled to %d replicas",
				service.Name, newReplicas))
			v.Refresh()
		},
	)
}

// showFallbackDialog shows the fallback dialog for non-retryable errors
func (v *ServicesView) showFallbackDialog(
	ctx context.Context,
	service *shared.SwarmService,
	newReplicas int,
	err error,
) {
	fallbackOptions := v.presenter.GetScaleFallbackOptions()

	v.GetUI().ShowFallbackDialog(
		fmt.Sprintf("scale service '%s' to %d replicas", service.Name, newReplicas),
		err,
		fallbackOptions,
		func(fallbackOption string) {
			v.executeScaleFallback(ctx, service, fallbackOption, newReplicas)
		},
	)
}

// executeScaleFallback executes fallback operations for scaling failures
func (v *ServicesView) executeScaleFallback(
	ctx context.Context,
	service *shared.SwarmService,
	fallbackOption string,
	newReplicas int,
) {
	if fallbackOption == "Try Different Replica Count" {
		v.handleTryDifferentReplicaCount(ctx, service)
		return
	}

	v.ReadDetails(func(ctx context.Context) (func(), error) {
		result, err := v.presenter.ExecuteScaleFallback(ctx, service, fallbackOption)
		return func() { v.GetUI().ShowInfo(result) }, err
	})
}

// handleTryDifferentReplicaCount handles the "Try Different Replica Count" fallback option
func (v *ServicesView) handleTryDifferentReplicaCount(
	ctx context.Context,
	service *shared.SwarmService,
) {
	v.ReadDetails(func(readCtx context.Context) (func(), error) {
		currentReplicas, err := v.presenter.GetCurrentReplicas(readCtx, service.ID)
		if err != nil {
			return nil, err
		}
		return func() {
			v.GetUI().
				ShowServiceScaleModal(service.Name, currentReplicas, func(differentReplicas int) {
					v.handleDifferentReplicaCount(service, differentReplicas)
				})
		}, nil
	})
}

// handleDifferentReplicaCount handles scaling to a different replica count
func (v *ServicesView) handleDifferentReplicaCount(
	service *shared.SwarmService,
	differentReplicas int,
) {
	if differentReplicas < 0 {
		v.GetUI().ShowError(fmt.Errorf("invalid replica count: %d", differentReplicas))
		return
	}

	replicas := uint64(differentReplicas)
	v.mutation.run(v.GetUI(), func(ctx context.Context) error {
		return v.presenter.ScaleService(ctx, service.ID, replicas)
	}, func(err error) {
		if err != nil {
			v.GetUI().
				ShowError(fmt.Errorf("failed to scale service to %d replicas: %w", differentReplicas, err))
			return
		}
		v.GetUI().ShowInfo(fmt.Sprintf("Service '%s' successfully scaled to %d replicas",
			service.Name, differentReplicas))
		v.Refresh()
	})
}

// showRemoveConfirmation shows the remove confirmation dialog
func (v *ServicesView) showRemoveConfirmation(
	selectedService *shared.SwarmService,
) {
	message := v.presenter.BuildRemoveConfirmationMessage(selectedService)
	v.GetUI().ShowConfirm(message, func(confirmed bool) {
		if confirmed {
			v.executeServiceRemoval(selectedService)
		}
	})
}

// executeServiceRemoval executes the actual service removal
func (v *ServicesView) executeServiceRemoval(
	selectedService *shared.SwarmService,
) {
	v.mutation.run(v.GetUI(), func(ctx context.Context) error {
		return v.presenter.RemoveService(ctx, selectedService.ID)
	}, func(err error) {
		if err != nil {
			errorMsg := v.presenter.FormatRemoveError(selectedService.Name, err)
			v.GetUI().ShowError(fmt.Errorf("%s", errorMsg))
			return
		}
		v.GetUI().ShowInfo(fmt.Sprintf("Service '%s' successfully removed", selectedService.Name))
		v.Refresh()
	})
}

// handleLogs displays logs through the shared log viewer when available.
func (v *ServicesView) handleLogs(service *shared.SwarmService) {
	if dashboard, ok := v.GetUI().(interface{ ShowServiceLogs(string, string) }); ok {
		dashboard.ShowServiceLogs(service.ID, service.Name)
		return
	}
	v.ReadDetails(func(ctx context.Context) (func(), error) {
		logs, err := v.presenter.GetServiceLogs(ctx, service.ID)
		if err != nil {
			return nil, fmt.Errorf("%s", v.presenter.FormatLogsError(service.Name, err))
		}
		return func() { v.GetUI().ShowInfo(v.presenter.FormatServiceLogs(service.Name, logs)) }, nil
	})
}

// setupCallbacks sets up the callbacks for the base view
func (v *ServicesView) setupCallbacks() {
	v.setupBasicCallbacks()
	v.setupActionCallbacks()
}

// setupBasicCallbacks sets up the basic view callbacks
func (v *ServicesView) setupBasicCallbacks() {
	v.ListItems = v.listServices
	v.FormatRow = func(s shared.SwarmService) []string { return v.formatServiceRow(&s) }
	v.GetItemID = func(s shared.SwarmService) string { return v.getServiceID(&s) }
	v.GetItemName = func(s shared.SwarmService) string { return v.getServiceName(&s) }
}

// setupActionCallbacks sets up the action-related callbacks
func (v *ServicesView) setupActionCallbacks() {
	v.HandleKeyPress = func(key rune, s shared.SwarmService) { v.handleAction(key, &s) }
	v.ShowDetailsCallback = func(s shared.SwarmService) { v.InspectItem(s, v.presenter.InspectService) }
	v.GetActions = v.getActions
}

// handleAction handles action key presses for swarm services
func (v *ServicesView) handleAction(key rune, service *shared.SwarmService) {
	if err := v.presenter.ValidateService(service); err != nil {
		v.GetUI().ShowError(err)
		return
	}
	switch key {
	case 'i':
		v.InspectItem(*service, v.presenter.InspectService)
	case 's':
		v.handleScale(service)
	case 'r':
		v.showRemoveConfirmation(service)
	case 'l':
		v.handleLogs(service)
	case 't':
		if dashboard, ok := v.GetUI().(interface{ ShowSwarmServiceTasks(string, string) }); ok {
			dashboard.ShowSwarmServiceTasks(service.ID, service.Name)
		}
	case 'f':
		v.Refresh()
	default:
		v.log.Warn("Unknown action key", "key", string(key))
	}
}

// listServices lists all swarm services
func (v *ServicesView) listServices(ctx context.Context) ([]shared.SwarmService, error) {
	// Access service through presenter's serviceService field
	// Since presenter is internal, we need to expose this through presenter
	// For now, we'll need to add a method to presenter
	serviceService := v.GetUI().GetSwarmServiceService()
	if serviceService == nil {
		return nil, errors.New("swarm service service is not available")
	}

	if swarmService, ok := serviceService.(*ServiceService); ok {
		return swarmService.ListServices(ctx)
	}

	return nil, errors.New("swarm service service is not properly configured")
}

// formatServiceRow formats a service row for display
func (v *ServicesView) formatServiceRow(service *shared.SwarmService) []string {
	return []string{
		shared.TruncName(service.ID, 12),
		service.Name,
		service.Image,
		service.Mode,
		service.Replicas,
		service.Status,
		service.CreatedAt.Format("2006-01-02 15:04:05"),
	}
}

// getServiceID returns the service ID
func (v *ServicesView) getServiceID(service *shared.SwarmService) string {
	return service.ID
}

// getServiceName returns the service name
func (v *ServicesView) getServiceName(service *shared.SwarmService) string {
	return service.Name
}

// getActions returns the available actions for swarm services
func (v *ServicesView) getActions() map[rune]string {
	return map[rune]string{
		'i': "Inspect",
		's': "Scale",
		'r': "Remove",
		'l': "Logs",
		't': "Tasks",
		'f': "Refresh",
	}
}

// setupCharacterLimits sets up character limits for table columns
func (v *ServicesView) setupCharacterLimits(ui interfaces.SharedUIInterface) {
	// Define column types for swarm services table: ID, Name, Image, Mode, Replicas, Status, Created
	columnTypes := []string{"id", "name", "image", "mode", "replicas", "status", "created"}
	v.SetColumnTypes(columnTypes)

	// Create formatter from theme manager
	formatter := utils.NewTableFormatterFromTheme(ui.GetThemeManager())
	v.SetFormatter(formatter)
}
