package services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/client"
	"github.com/wikczerski/whaletui/internal/docker/utils"
)

// SwarmService handles swarm-related operations
type SwarmService struct {
	cli *client.Client
	log *slog.Logger
}

// NewSwarmService creates a new SwarmService
func NewSwarmService(cli *client.Client, log *slog.Logger) *SwarmService {
	return &SwarmService{
		cli: cli,
		log: log,
	}
}

// ListSwarmServices lists all swarm services
func (s *SwarmService) ListSwarmServices(ctx context.Context) ([]swarm.Service, error) {
	if err := s.validateClient(); err != nil {
		return nil, err
	}

	services, err := s.cli.ServiceList(ctx, client.ServiceListOptions{Status: true})
	if err != nil {
		return nil, fmt.Errorf("failed to list swarm services: %w", err)
	}

	return services.Items, nil
}

// InspectSwarmService inspects a swarm service
func (s *SwarmService) InspectSwarmService(ctx context.Context, id string) (swarm.Service, error) {
	if err := s.validateClient(); err != nil {
		return swarm.Service{}, err
	}

	if err := utils.ValidateID(id, "service ID"); err != nil {
		return swarm.Service{}, err
	}

	service, err := s.cli.ServiceInspect(ctx, id, client.ServiceInspectOptions{})
	if err != nil {
		return swarm.Service{}, fmt.Errorf("failed to inspect swarm service %s: %w", id, err)
	}

	return service.Service, nil
}

// UpdateSwarmService updates a swarm service
func (s *SwarmService) UpdateSwarmService(
	ctx context.Context,
	id string,
	version swarm.Version,
	spec swarm.ServiceSpec,
) error {
	if err := s.validateClient(); err != nil {
		return err
	}

	if err := utils.ValidateID(id, "service ID"); err != nil {
		return err
	}

	response, err := s.cli.ServiceUpdate(
		ctx,
		id,
		client.ServiceUpdateOptions{Version: version, Spec: spec},
	)
	if err != nil {
		return fmt.Errorf("failed to update swarm service %s: %w", id, err)
	}

	if len(response.Warnings) > 0 {
		s.log.Warn("Service update warnings", "service_id", id, "warnings", response.Warnings)
	}

	return nil
}

// RemoveSwarmService removes a swarm service
func (s *SwarmService) RemoveSwarmService(ctx context.Context, id string) error {
	if err := s.validateClient(); err != nil {
		return err
	}

	if err := utils.ValidateID(id, "service ID"); err != nil {
		return err
	}

	if _, err := s.cli.ServiceRemove(ctx, id, client.ServiceRemoveOptions{}); err != nil {
		return fmt.Errorf("failed to remove swarm service %s: %w", id, err)
	}

	return nil
}

// GetSwarmServiceLogs gets logs for a swarm service
func (s *SwarmService) GetSwarmServiceLogs(ctx context.Context, id string) (string, error) {
	if err := s.validateServiceLogsRequest(id); err != nil {
		return "", err
	}

	service, err := s.InspectSwarmService(ctx, id)
	if err != nil {
		return "", err
	}
	response, err := s.getServiceLogsResponse(ctx, id)
	if err != nil {
		return "", err
	}
	defer s.closeServiceLogsResponse(response)

	spec := service.Spec.TaskTemplate.ContainerSpec
	return readDockerOutput(response, spec != nil && spec.TTY)
}

// ListSwarmNodes lists all swarm nodes
func (s *SwarmService) ListSwarmNodes(ctx context.Context) ([]swarm.Node, error) {
	if err := s.validateClient(); err != nil {
		return nil, err
	}

	nodes, err := s.cli.NodeList(ctx, client.NodeListOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to list swarm nodes: %w", err)
	}

	return nodes.Items, nil
}

// InspectSwarmNode inspects a swarm node
func (s *SwarmService) InspectSwarmNode(ctx context.Context, id string) (swarm.Node, error) {
	if err := s.validateClient(); err != nil {
		return swarm.Node{}, err
	}

	if err := utils.ValidateID(id, "node ID"); err != nil {
		return swarm.Node{}, err
	}

	node, err := s.cli.NodeInspect(ctx, id, client.NodeInspectOptions{})
	if err != nil {
		return swarm.Node{}, fmt.Errorf("failed to inspect swarm node %s: %w", id, err)
	}

	return node.Node, nil
}

// UpdateSwarmNode updates a swarm node
func (s *SwarmService) UpdateSwarmNode(
	ctx context.Context,
	id string,
	version swarm.Version,
	spec swarm.NodeSpec,
) error {
	if err := s.validateClient(); err != nil {
		return err
	}

	if err := utils.ValidateID(id, "node ID"); err != nil {
		return err
	}

	if _, err := s.cli.NodeUpdate(
		ctx,
		id,
		client.NodeUpdateOptions{Version: version, Spec: spec},
	); err != nil {
		return fmt.Errorf("failed to update swarm node %s: %w", id, err)
	}

	return nil
}

// RemoveSwarmNode removes a swarm node
func (s *SwarmService) RemoveSwarmNode(ctx context.Context, id string, force bool) error {
	if err := s.validateClient(); err != nil {
		return err
	}

	if err := utils.ValidateID(id, "node ID"); err != nil {
		return err
	}

	options := client.NodeRemoveOptions{
		Force: force,
	}

	if _, err := s.cli.NodeRemove(ctx, id, options); err != nil {
		return fmt.Errorf("failed to remove swarm node %s: %w", id, err)
	}

	return nil
}

// Helper methods

func (s *SwarmService) validateClient() error {
	if s.cli == nil {
		return errors.New("docker client is not initialized")
	}
	return nil
}

func (s *SwarmService) validateServiceLogsRequest(id string) error {
	if err := s.validateClient(); err != nil {
		return err
	}
	return utils.ValidateID(id, "service ID")
}

func (s *SwarmService) getServiceLogsResponse(
	ctx context.Context,
	id string,
) (io.ReadCloser, error) {
	options := client.ServiceLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Timestamps: true,
		Follow:     false,
		Tail:       "100",
	}

	response, err := s.cli.ServiceLogs(ctx, id, options)
	if err != nil {
		return nil, fmt.Errorf("failed to get logs for swarm service %s: %w", id, err)
	}
	return response, nil
}

func (s *SwarmService) closeServiceLogsResponse(response io.ReadCloser) {
	if err := response.Close(); err != nil {
		s.log.Warn("Failed to close response", "error", err)
	}
}
