package core

import (
	"context"
	"errors"

	dockertypes "github.com/wikczerski/whaletui/internal/docker/types"
)

// ListSwarmServiceTasks lists all tasks for a service on the connected manager.
func (sf *ServiceFactory) ListSwarmServiceTasks(
	ctx context.Context,
	serviceID string,
) ([]dockertypes.SwarmTask, error) {
	if sf == nil || sf.dockerClient == nil || sf.dockerClient.Swarm == nil {
		return nil, errors.New("the Swarm task service not available")
	}
	return sf.dockerClient.Swarm.ListSwarmServiceTasks(ctx, serviceID)
}

// InspectSwarmTask reads a task's current identity and container assignment.
func (sf *ServiceFactory) InspectSwarmTask(
	ctx context.Context,
	taskID string,
) (dockertypes.SwarmTask, error) {
	if sf == nil || sf.dockerClient == nil || sf.dockerClient.Swarm == nil {
		return dockertypes.SwarmTask{}, errors.New("the Swarm task service not available")
	}
	return sf.dockerClient.Swarm.InspectSwarmTask(ctx, taskID)
}
