package services

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	domaintypes "github.com/wikczerski/whaletui/internal/docker/types"
	"github.com/wikczerski/whaletui/internal/docker/utils"
)

// ContainerService handles container-related operations
type ContainerService struct {
	cli *client.Client
	log *slog.Logger
}

// NewContainerService creates a new ContainerService
func NewContainerService(cli *client.Client, log *slog.Logger) *ContainerService {
	return &ContainerService{
		cli: cli,
		log: log,
	}
}

// ListContainers lists all containers
func (s *ContainerService) ListContainers(
	ctx context.Context,
	all bool,
) ([]domaintypes.Container, error) {
	containers, err := s.getContainerList(ctx, all)
	if err != nil {
		return nil, err
	}

	result := s.convertToContainers(containers)
	utils.SortContainersByCreationTime(result)
	return result, nil
}

// InspectContainer inspects a container
func (s *ContainerService) InspectContainer(
	ctx context.Context,
	id string,
) (map[string]any, error) {
	result, err := s.cli.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return nil, fmt.Errorf("container inspect failed %s: %w", id, err)
	}

	return utils.MarshalToMap(result.Container)
}

// GetContainerLogs retrieves container logs
func (s *ContainerService) GetContainerLogs(ctx context.Context, id string) (string, error) {
	info, err := s.cli.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return "", fmt.Errorf("inspect container log format %s: %w", id, err)
	}
	logs, err := s.cli.ContainerLogs(ctx, id, client.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Timestamps: true,
		Follow:     false,
		Tail:       "100",
	})
	if err != nil {
		return "", fmt.Errorf("container logs failed %s: %w", id, err)
	}
	defer func() {
		if err := logs.Close(); err != nil {
			s.log.Warn("Failed to close logs", "error", err)
		}
	}()

	return readDockerOutput(logs, info.Container.Config != nil && info.Container.Config.Tty)
}

// GetContainerStats gets container stats
func (s *ContainerService) GetContainerStats(
	ctx context.Context,
	id string,
) (container.StatsResponse, error) {
	options := client.ContainerStatsOptions{IncludePreviousSample: true}
	stats, err := s.cli.ContainerStats(ctx, id, options)
	if err != nil {
		return container.StatsResponse{}, fmt.Errorf("failed to get container stats: %w", err)
	}
	defer func() {
		if err := stats.Body.Close(); err != nil {
			s.log.Warn("Failed to close stats body", "error", err)
		}
	}()

	var result container.StatsResponse
	if err := json.NewDecoder(stats.Body).Decode(&result); err != nil {
		return container.StatsResponse{}, fmt.Errorf("decode container stats: %w", err)
	}
	return result, nil
}

// StartContainer starts a container
func (s *ContainerService) StartContainer(ctx context.Context, id string) error {
	_, err := s.cli.ContainerStart(ctx, id, client.ContainerStartOptions{})
	return err
}

// StopContainer stops a container
func (s *ContainerService) StopContainer(
	ctx context.Context,
	id string,
	timeout *time.Duration,
) error {
	opts := utils.BuildStopOptions(timeout)
	_, err := s.cli.ContainerStop(ctx, id, opts)
	return err
}

// RestartContainer restarts a container
func (s *ContainerService) RestartContainer(
	ctx context.Context,
	id string,
	timeout *time.Duration,
) error {
	opts := utils.BuildStopOptions(timeout)
	_, err := s.cli.ContainerRestart(ctx, id, client.ContainerRestartOptions(opts))
	return err
}

// RemoveContainer removes a container
func (s *ContainerService) RemoveContainer(ctx context.Context, id string, force bool) error {
	opts := client.ContainerRemoveOptions{
		Force: force,
	}

	if err := utils.ValidateID(id, "container ID"); err != nil {
		return err
	}

	_, err := s.cli.ContainerRemove(ctx, id, opts)
	return err
}

// ExecContainer executes a command in a running container and returns the output
func (s *ContainerService) ExecContainer(
	ctx context.Context,
	id string,
	command []string,
	_ bool,
) (string, error) {
	execResp, err := s.createExecInstance(ctx, id, command)
	if err != nil {
		return "", err
	}

	return s.executeAndCollectOutput(ctx, execResp.ID)
}

// AttachContainer attaches to a running container
func (s *ContainerService) AttachContainer(
	ctx context.Context,
	id string,
) (client.HijackedResponse, error) {
	attachConfig := client.ContainerAttachOptions{
		Stream: true,
		Stdin:  true,
		Stdout: true,
		Stderr: true,
		Logs:   false,
	}

	if err := utils.ValidateID(id, "container ID"); err != nil {
		return client.HijackedResponse{}, err
	}

	response, err := s.cli.ContainerAttach(ctx, id, attachConfig)
	if err != nil {
		return client.HijackedResponse{}, fmt.Errorf("failed to attach to container: %w", err)
	}

	return response.HijackedResponse, nil
}

// Helper methods

func (s *ContainerService) getContainerList(
	ctx context.Context,
	all bool,
) ([]container.Summary, error) {
	result, err := s.cli.ContainerList(ctx, client.ContainerListOptions{All: all})
	return result.Items, err
}

func (s *ContainerService) convertToContainers(
	containers []container.Summary,
) []domaintypes.Container {
	result := make([]domaintypes.Container, 0, len(containers))
	for i := range containers {
		cont := &containers[i]
		result = append(result, s.convertContainer(cont))
	}
	return result
}

func (s *ContainerService) convertContainer(cont *container.Summary) domaintypes.Container {
	ports := utils.FormatContainerPorts(cont.Ports)
	return domaintypes.Container{
		ID:      cont.ID[:12],
		Name:    cont.Names[0][1:], // Remove leading slash
		Image:   cont.Image,
		Status:  cont.Status,
		State:   string(cont.State),
		Created: time.Unix(cont.Created, 0),
		Ports:   ports,
		Size:    "", // Size is not available in ContainerList
	}
}

func (s *ContainerService) createExecInstance(
	ctx context.Context,
	id string,
	command []string,
) (client.ExecCreateResult, error) {
	execConfig := client.ExecCreateOptions{
		Cmd:          command,
		AttachStdout: true,
		AttachStderr: true,
	}

	execResp, err := s.cli.ExecCreate(ctx, id, execConfig)
	if err != nil {
		return client.ExecCreateResult{}, fmt.Errorf("failed to create exec instance: %w", err)
	}

	return execResp, nil
}

func (s *ContainerService) executeAndCollectOutput(
	ctx context.Context,
	execID string,
) (string, error) {
	hijackedResp, err := s.cli.ExecAttach(ctx, execID, client.ExecAttachOptions{})
	if err != nil {
		return "", fmt.Errorf("failed to attach to exec instance: %w", err)
	}
	defer hijackedResp.Close()

	stop := context.AfterFunc(ctx, hijackedResp.Close)
	defer stop()

	output, err := readDockerOutput(hijackedResp.Reader, false)
	if err != nil {
		return output, err
	}
	result, err := s.cli.ExecInspect(ctx, execID, client.ExecInspectOptions{})
	if err != nil {
		return output, fmt.Errorf("inspect exec result: %w", err)
	}
	if result.ExitCode != 0 {
		return output, fmt.Errorf("command exited with status %d", result.ExitCode)
	}
	return output, nil
}
