package core

import (
	"context"
	"errors"

	"github.com/containerd/errdefs"
	"github.com/wikczerski/whaletui/internal/docker"
	dockertypes "github.com/wikczerski/whaletui/internal/docker/types"
)

// SwarmContainerEndpointConfigured reports whether the node can be dialed on request.
func (sf *ServiceFactory) SwarmContainerEndpointConfigured(nodeID string) bool {
	return sf != nil && sf.dockerClient != nil && sf.dockerClient.HasSwarmNodeEndpoint(nodeID)
}

// ResolveSwarmTaskContainer validates the selected task before connecting to its engine.
func (sf *ServiceFactory) ResolveSwarmTaskContainer(
	ctx context.Context,
	selected dockertypes.SwarmTask,
) (*docker.Client, error) {
	if sf == nil || sf.dockerClient == nil {
		return nil, errors.New("the Swarm connection is unavailable")
	}
	if selected.ID == "" || selected.ServiceID == "" || selected.NodeID == "" ||
		selected.ContainerID == "" {
		return nil, docker.ErrStaleSwarmTask
	}
	current, err := sf.InspectSwarmTask(ctx, selected.ID)
	if errdefs.IsNotFound(err) {
		return nil, docker.ErrStaleSwarmTask
	}
	if err != nil {
		return nil, err
	}
	if selected.ID != current.ID || selected.ServiceID != current.ServiceID ||
		selected.NodeID != current.NodeID || selected.ContainerID != current.ContainerID {
		return nil, docker.ErrStaleSwarmTask
	}
	if terminalSwarmTaskState(current.State) || terminalSwarmTaskState(current.DesiredState) {
		return nil, docker.ErrStaleSwarmTask
	}
	return sf.dockerClient.SwarmTaskEngine(ctx, current)
}

func terminalSwarmTaskState(state string) bool {
	switch state {
	case "complete", "shutdown", "failed", "rejected", "remove", "orphaned":
		return true
	default:
		return false
	}
}
