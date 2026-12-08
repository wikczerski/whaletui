package network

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

// NetworksView displays and manages Docker networks
type NetworksView struct {
	*uishared.BaseView[shared.Network]
	handlers *handlers.ActionHandlers
}

// NewNetworksView creates a new networks view
func NewNetworksView(ui interfaces.UIInterface) *NetworksView {
	headers := []string{"ID", "Name", "Driver", "Scope", "Created"}
	baseView := uishared.NewBaseView[shared.Network](ui, "networks", headers)

	nv := &NetworksView{
		BaseView: baseView,
		handlers: handlers.NewActionHandlers(ui),
	}

	setupNetworkViewCallbacks(nv)
	setupNetworkCharacterLimits(nv, ui)
	return nv
}

// setupNetworkViewCallbacks sets up the callbacks for the networks view
func setupNetworkViewCallbacks(nv *NetworksView) {
	nv.setupBasicCallbacks()
	nv.setupActionCallbacks()
}

// setupBasicCallbacks sets up the basic view callbacks
func (nv *NetworksView) setupBasicCallbacks() {
	nv.ListItems = nv.listNetworks
	nv.FormatRow = func(n shared.Network) []string { return nv.formatNetworkRow(&n) }
	nv.GetItemID = func(n shared.Network) string { return n.ID }
	nv.GetCreatedAt = func(n shared.Network) time.Time { return n.Created }
	nv.GetItemName = func(n shared.Network) string { return n.Name }
}

// setupActionCallbacks sets up the action-related callbacks
func (nv *NetworksView) setupActionCallbacks() {
	nv.HandleKeyPress = func(key rune, n shared.Network) { nv.handleAction(key, &n) }
	nv.ShowDetailsCallback = func(n shared.Network) { nv.showNetworkDetails(&n) }
	nv.GetActions = nv.getNetworkActions
}

func (nv *NetworksView) listNetworks(ctx context.Context) ([]shared.Network, error) {
	services := nv.GetUI().GetServicesAny()
	if services == nil {
		return []shared.Network{}, nil
	}

	networkService := nv.getNetworkService(services)
	if networkService == nil {
		return []shared.Network{}, nil
	}

	networks, err := networkService.ListNetworks(ctx)
	if err != nil {
		return nil, err
	}

	return networks, nil
}

// getNetworkService extracts the network service from the services interface
func (nv *NetworksView) getNetworkService(services any) interfaces.NetworkService {
	serviceFactory, ok := services.(interfaces.ServiceFactoryInterface)
	if !ok {
		return nil
	}

	networkService := serviceFactory.GetNetworkService()
	if networkService == nil {
		return nil
	}

	return networkService
}

func (nv *NetworksView) formatNetworkRow(network *shared.Network) []string {
	return []string{
		network.ID,
		network.Name,
		network.Driver,
		network.Scope,
		formatters.FormatTime(network.Created),
	}
}

func (nv *NetworksView) getNetworkActions() map[rune]string {
	return map[rune]string{
		'd': "Delete",
		'r': "Remove",
		'i': "Inspect",
	}
}

func (nv *NetworksView) handleAction(key rune, item *shared.Network) {
	service := nv.getNetworkService(nv.GetUI().GetServicesAny())
	if service == nil {
		return
	}
	switch key {
	case 'd', 'r':
		nv.handlers.HandleDeleteAction(
			"network",
			item.ID,
			item.Name,
			func(ctx context.Context, id string, _ bool) error {
				return service.RemoveNetwork(ctx, id)
			},
			nv.Refresh,
		)
	case 'i':
		nv.handlers.HandleInspectAction("network", item.ID, service.InspectNetwork)
	}
}

func (nv *NetworksView) showNetworkDetails(item *shared.Network) {
	service := nv.getNetworkService(nv.GetUI().GetServicesAny())
	if service == nil {
		nv.ShowItemDetails(*item, nil, errors.New("network service not available"))
		return
	}
	nv.InspectItem(*item, service.InspectNetwork)
}

// setupNetworkCharacterLimits sets up character limits for table columns
func setupNetworkCharacterLimits(nv *NetworksView, ui interfaces.UIInterface) {
	// Define column types for networks table
	columnTypes := []string{"id", "name", "driver", "scope", "created"}
	nv.SetColumnTypes(columnTypes)

	// Create formatter from theme manager
	formatter := utils.NewTableFormatterFromTheme(ui.GetThemeManager())
	nv.SetFormatter(formatter)
}
