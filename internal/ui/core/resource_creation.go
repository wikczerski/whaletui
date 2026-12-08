package core

import (
	"context"
	"errors"
)

// ResourceHistory reads history on the dashboard's connected Docker engine.
func (sf *ServiceFactory) ResourceHistory(ctx context.Context, kind, id string) (string, error) {
	if sf.dockerClient == nil {
		return "", errors.New("the Docker client unavailable")
	}
	return sf.dockerClient.ResourceHistory(ctx, kind, id)
}

// CreateContainer creates a stopped container on the connected daemon.
func (sf *ServiceFactory) CreateContainer(
	ctx context.Context,
	name, image string,
	command []string,
) error {
	if sf.dockerClient == nil || sf.dockerClient.Container == nil {
		return errors.New("container creation is unavailable")
	}
	return sf.dockerClient.Container.CreateContainer(ctx, name, image, command)
}

// CreateInteractiveContainer prepares a stopped container for a TTY attach.
func (sf *ServiceFactory) CreateInteractiveContainer(
	ctx context.Context,
	name, image string,
	command []string,
) error {
	if sf.dockerClient == nil || sf.dockerClient.Container == nil {
		return errors.New("container creation is unavailable")
	}
	return sf.dockerClient.Container.CreateInteractiveContainer(ctx, name, image, command)
}

// CreateVolume creates a named volume on the connected daemon.
func (sf *ServiceFactory) CreateVolume(ctx context.Context, name, driver string) error {
	if sf.dockerClient == nil || sf.dockerClient.Volume == nil {
		return errors.New("volume creation is unavailable")
	}
	return sf.dockerClient.Volume.CreateVolume(ctx, name, driver)
}

// CreateNetwork creates a named network on the connected daemon.
func (sf *ServiceFactory) CreateNetwork(ctx context.Context, name, driver string) error {
	if sf.dockerClient == nil || sf.dockerClient.Network == nil {
		return errors.New("network creation is unavailable")
	}
	return sf.dockerClient.Network.CreateNetwork(ctx, name, driver)
}
