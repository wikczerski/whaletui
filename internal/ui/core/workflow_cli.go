package core

import (
	"context"
	"errors"
	"io"
)

func (sf *ServiceFactory) RunWorkflow(
	ctx context.Context,
	args []string,
	stdin io.Reader,
	stdout, stderr io.Writer,
) error {
	if sf == nil || sf.dockerClient == nil {
		return errors.New("the Docker workflow is unavailable")
	}
	return sf.dockerClient.RunWorkflow(ctx, args, stdin, stdout, stderr)
}

func (sf *ServiceFactory) ListContexts(ctx context.Context, out io.Writer) error {
	if sf == nil || sf.dockerClient == nil {
		return errors.New("the Docker contexts are unavailable")
	}
	return sf.dockerClient.ListContexts(ctx, out)
}

func (sf *ServiceFactory) RunVolumeWorkflow(
	ctx context.Context,
	action, name, path string,
	out io.Writer,
) error {
	if sf == nil || sf.dockerClient == nil {
		return errors.New("volume workflow is unavailable")
	}
	return sf.dockerClient.RunVolumeWorkflow(ctx, action, name, path, out)
}
