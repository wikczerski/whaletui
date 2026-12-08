package services

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/containerd/errdefs"
)

// CreateContainer creates a stopped container using a local image.
func (s *ContainerService) CreateContainer(
	ctx context.Context,
	name, image string,
	command []string,
) error {
	return s.createContainer(ctx, name, image, command, false)
}

// CreateInteractiveContainer creates a stopped container with stdin and a TTY.
func (s *ContainerService) CreateInteractiveContainer(
	ctx context.Context,
	name, image string,
	command []string,
) error {
	return s.createContainer(ctx, name, image, command, true)
}

func (s *ContainerService) createContainer(
	ctx context.Context,
	name, image string,
	command []string,
	interactive bool,
) error {
	if strings.TrimSpace(name) == "" || strings.TrimSpace(image) == "" {
		return errors.New("container name and image are required")
	}
	config := &container.Config{
		Image:       image,
		Cmd:         command,
		AttachStdin: interactive,
		OpenStdin:   interactive,
		Tty:         interactive,
	}
	_, err := s.cli.ContainerCreate(ctx, client.ContainerCreateOptions{Config: config, Name: name})
	if errdefs.IsNotFound(err) {
		return fmt.Errorf(
			"create container %s: %w (use :pull to download the image first)",
			name,
			err,
		)
	}
	if err != nil {
		return fmt.Errorf("create container %s: %w", name, err)
	}
	return nil
}

// CreateVolume creates a named Docker volume.
func (s *VolumeService) CreateVolume(ctx context.Context, name, driver string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("volume name is required")
	}
	if _, err := s.cli.VolumeCreate(
		ctx,
		client.VolumeCreateOptions{Name: name, Driver: driver},
	); err != nil {
		return fmt.Errorf("create volume %s: %w", name, err)
	}
	return nil
}

// CreateNetwork creates a named Docker network.
func (s *NetworkService) CreateNetwork(ctx context.Context, name, driver string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("network name is required")
	}
	if _, err := s.cli.NetworkCreate(
		ctx,
		name,
		client.NetworkCreateOptions{Driver: driver},
	); err != nil {
		return fmt.Errorf("create network %s: %w", name, err)
	}
	return nil
}
