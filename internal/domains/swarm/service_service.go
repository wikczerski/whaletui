package swarm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/moby/moby/api/types/swarm"
	"github.com/wikczerski/whaletui/internal/docker"
	"github.com/wikczerski/whaletui/internal/logger"
	"github.com/wikczerski/whaletui/internal/shared"
	"github.com/wikczerski/whaletui/internal/shared/interfaces"
)

// ServiceService implements the SwarmServiceService interface
type ServiceService struct {
	client *docker.Client
	log    *slog.Logger
}

// NewServiceService creates a new swarm service service
func NewServiceService(client *docker.Client) interfaces.SwarmServiceService {
	return &ServiceService{
		client: client,
		log:    logger.GetLogger(),
	}
}

// ListServices lists all swarm services
func (s *ServiceService) ListServices(ctx context.Context) ([]shared.SwarmService, error) {
	dockerServices, err := s.client.ListSwarmServices(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list swarm services: %w", err)
	}

	services := make([]shared.SwarmService, len(dockerServices))
	for i := range dockerServices {
		services[i] = s.convertToSharedService(dockerServices[i])
	}

	return services, nil
}

// InspectService inspects a swarm service
func (s *ServiceService) InspectService(ctx context.Context, id string) (map[string]any, error) {
	service, err := s.client.InspectSwarmService(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect swarm service: %w", err)
	}

	task := service.Spec.TaskTemplate
	var container swarm.ContainerSpec
	if task.ContainerSpec != nil {
		container = *task.ContainerSpec
	}
	var constraints []string
	if task.Placement != nil {
		constraints = task.Placement.Constraints
	}
	result := map[string]any{
		"ID":          service.ID,
		"Name":        service.Spec.Name,
		"Image":       container.Image,
		"Mode":        getServiceMode(service.Spec.Mode),
		"Replicas":    getServiceReplicas(service),
		"Ports":       getServicePorts(service.Spec.EndpointSpec),
		"CreatedAt":   service.CreatedAt,
		"UpdatedAt":   service.UpdatedAt,
		"Status":      getServiceStatus(service.UpdateStatus),
		"Labels":      service.Spec.Labels,
		"Env":         container.Env,
		"Command":     container.Command,
		"Args":        container.Args,
		"Constraints": constraints,
	}
	if replicated := service.Spec.Mode.Replicated; replicated != nil {
		replicas := uint64(1)
		if replicated.Replicas != nil {
			replicas = *replicated.Replicas
		}
		result["DesiredReplicas"] = replicas
	}

	return result, nil
}

// ScaleService scales a swarm service
func (s *ServiceService) ScaleService(ctx context.Context, id string, replicas uint64) error {
	service, err := s.client.InspectSwarmService(ctx, id)
	if err != nil {
		return fmt.Errorf("failed to inspect service for scaling: %w", err)
	}

	if err := s.validateServiceForScaling(service); err != nil {
		return err
	}

	s.updateServiceReplicas(service, replicas)

	if err := s.client.UpdateSwarmService(ctx, id, service.Version, service.Spec); err != nil {
		return fmt.Errorf("failed to scale service: %w", err)
	}

	s.log.Info("Service scaled successfully", "service_id", id, "replicas", replicas)
	return nil
}

// UpdateService updates a swarm service
func (s *ServiceService) UpdateService(ctx context.Context, id string, spec any) error {
	serviceSpec, ok := spec.(swarm.ServiceSpec)
	if !ok {
		return fmt.Errorf("invalid swarm service specification: %T", spec)
	}
	current, err := s.client.InspectSwarmService(ctx, id)
	if err != nil {
		return fmt.Errorf("inspect service for update: %w", err)
	}
	return s.client.UpdateSwarmService(ctx, id, current.Version, serviceSpec)
}

// RemoveService removes a swarm service
func (s *ServiceService) RemoveService(ctx context.Context, id string) error {
	err := s.client.RemoveSwarmService(ctx, id)
	if err != nil {
		return fmt.Errorf("failed to remove swarm service: %w", err)
	}

	s.log.Info("Service removed successfully", "service_id", id)
	return nil
}

// GetServiceLogs gets logs for a swarm service
func (s *ServiceService) GetServiceLogs(ctx context.Context, id string) (string, error) {
	logs, err := s.client.GetSwarmServiceLogs(ctx, id)
	if err != nil {
		return "", fmt.Errorf("failed to get service logs: %w", err)
	}

	return logs, nil
}

// GetTaskLogs reads an individual task's logs through the Swarm manager.
func (s *ServiceService) GetTaskLogs(ctx context.Context, id string) (string, error) {
	if s.client == nil || s.client.Swarm == nil {
		return "", errors.New("the Swarm task logs service not available")
	}
	return s.client.Swarm.GetSwarmTaskLogs(ctx, id)
}

// GetActions returns the available actions for swarm services
func (s *ServiceService) GetActions() map[rune]string {
	return map[rune]string{
		'i': "Inspect",
		's': "Scale",
		'r': "Remove",
		'l': "Logs",
		't': "Tasks",
	}
}

// GetActionsString returns the available actions as a string
func (s *ServiceService) GetActionsString() string {
	return "<t>: Tasks\n<i>: Inspect\n<s>: Scale\n<r>: Remove\n<l>: Logs"
}

// GetNavigation returns the available navigation options for swarm services as a map
func (s *ServiceService) GetNavigation() map[rune]string {
	return map[rune]string{
		'↑': "Up",
		'↓': "Down",
		':': "Command",
		'/': "Filter",
	}
}

// GetNavigationString returns the available navigation options for swarm services as a formatted string
func (s *ServiceService) GetNavigationString() string {
	return "↑/↓: Navigate\n<:> Command mode\n/: Filter"
}

// convertToSharedService converts a Docker swarm service to shared service
func (s *ServiceService) convertToSharedService(service swarm.Service) shared.SwarmService {
	var image string
	if spec := service.Spec.TaskTemplate.ContainerSpec; spec != nil {
		image = spec.Image
	}
	return shared.SwarmService{
		ID:        service.ID,
		Name:      service.Spec.Name,
		Image:     image,
		Mode:      getServiceMode(service.Spec.Mode),
		Replicas:  getServiceReplicas(service),
		Ports:     getServicePorts(service.Spec.EndpointSpec),
		CreatedAt: service.CreatedAt,
		UpdatedAt: service.UpdatedAt,
		Status:    getServiceStatus(service.UpdateStatus),
	}
}

// validateServiceForScaling validates that the service can be scaled
func (s *ServiceService) validateServiceForScaling(service swarm.Service) error {
	if service.Spec.Mode.Replicated == nil {
		return errors.New("only replicated services can be scaled")
	}
	return nil
}

// updateServiceReplicas updates the service replicas count
func (s *ServiceService) updateServiceReplicas(service swarm.Service, replicas uint64) {
	service.Spec.Mode.Replicated.Replicas = &replicas
}

// Helper functions for service inspection
func getServiceMode(mode swarm.ServiceMode) string {
	switch {
	case mode.Replicated != nil:
		return "replicated"
	case mode.Global != nil:
		return "global"
	case mode.ReplicatedJob != nil:
		return "replicated-job"
	case mode.GlobalJob != nil:
		return "global-job"
	default:
		return "unknown"
	}
}

func getServiceReplicas(service swarm.Service) string {
	if status := service.ServiceStatus; status != nil {
		return fmt.Sprintf("%d/%d", status.RunningTasks, status.DesiredTasks)
	}
	if replicated := service.Spec.Mode.Replicated; replicated != nil && replicated.Replicas != nil {
		return fmt.Sprintf("%d", *replicated.Replicas)
	}
	if service.Spec.Mode.Global != nil {
		return "global"
	}
	return "—"
}

func getServicePorts(endpointSpec *swarm.EndpointSpec) []string {
	if endpointSpec == nil || endpointSpec.Ports == nil {
		return []string{}
	}

	ports := make([]string, len(endpointSpec.Ports))
	for i, port := range endpointSpec.Ports {
		if port.PublishedPort != 0 {
			ports[i] = fmt.Sprintf("%d:%d/%s", port.PublishedPort, port.TargetPort, port.Protocol)
		} else {
			ports[i] = fmt.Sprintf("%d/%s", port.TargetPort, port.Protocol)
		}
	}

	return ports
}

func getServiceStatus(updateStatus *swarm.UpdateStatus) string {
	if updateStatus == nil {
		return "running"
	}

	// Only transform states that need it (most states map to themselves)
	if updateStatus.State == swarm.UpdateStateUpdating {
		return "updating"
	}

	// For all other states, return the state as-is (they're already strings)
	return string(updateStatus.State)
}
