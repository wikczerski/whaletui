package services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"
)

// ContainerTerminal is an attached connection to an existing container process.
type ContainerTerminal struct {
	client    *client.Client
	container string
	response  client.HijackedResponse
	tty       bool
	stdin     bool
}

// AttachTerminal opens both output streams and enables input when the container accepts it.
func (s *ContainerService) AttachTerminal(
	ctx context.Context,
	id string,
) (*ContainerTerminal, error) {
	result, err := s.cli.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return nil, fmt.Errorf("inspect container for attach: %w", err)
	}
	info := result.Container
	if info.State == nil || !info.State.Running || info.State.Paused {
		return nil, errors.New("the container must be running and unpaused to attach")
	}
	if info.Config == nil {
		return nil, errors.New("the container has no terminal configuration")
	}
	response, err := s.attachTerminalStream(ctx, id, info.Config.OpenStdin)
	if err != nil {
		return nil, err
	}
	return &ContainerTerminal{
		client:    s.cli,
		container: id,
		response:  response,
		tty:       info.Config.Tty,
		stdin:     info.Config.OpenStdin,
	}, nil
}

func (s *ContainerService) attachTerminalStream(
	ctx context.Context,
	id string,
	stdin bool,
) (client.HijackedResponse, error) {
	// Tie the upgrade request lifetime to its connection. The SDK's hijack
	// transport passes the context to the dialer but does not cancel the HTTP
	// read after dialing, so a stalled daemon could otherwise block shutdown.
	var stopHandshake func() bool
	dial := s.cli.Dialer()
	attachClient, err := client.New(
		client.WithHost(s.cli.DaemonHost()),
		client.WithAPIVersion(s.cli.ClientVersion()),
		client.WithDialContext(func(upgradeCtx context.Context, _, _ string) (net.Conn, error) {
			conn, err := dial(upgradeCtx)
			if err == nil {
				stopHandshake = context.AfterFunc(upgradeCtx, func() { _ = conn.Close() })
			}
			return conn, err
		}),
	)
	if err != nil {
		return client.HijackedResponse{}, fmt.Errorf("prepare attach connection: %w", err)
	}
	defer func() { _ = attachClient.Close() }()

	response, err := attachClient.ContainerAttach(ctx, id, client.ContainerAttachOptions{
		Stream: true, Stdin: stdin, Stdout: true, Stderr: true,
	})
	if stopHandshake != nil {
		stopHandshake()
	}
	if ctx.Err() != nil {
		if err == nil {
			response.Close()
		}
		return client.HijackedResponse{}, ctx.Err()
	}
	if err != nil {
		return client.HijackedResponse{}, fmt.Errorf("attach to container: %w", err)
	}
	return response.HijackedResponse, nil
}

// AcceptsInput reports whether the container was created with open stdin.
func (s *ContainerTerminal) AcceptsInput() bool { return s.stdin }

// Write sends input to the container when stdin is open.
func (s *ContainerTerminal) Write(p []byte) (int, error) {
	if !s.stdin {
		return len(p), nil
	}
	return s.response.Conn.Write(p)
}

// CopyOutput sends TTY output to stdout and separates stdout and stderr for non-TTY sessions.
func (s *ContainerTerminal) CopyOutput(stdout, stderr io.Writer) error {
	if s.tty {
		_, err := io.Copy(stdout, s.response.Reader)
		return err
	}
	_, err := stdcopy.StdCopy(stdout, stderr, s.response.Reader)
	return err
}

// Resize updates the attached container's terminal dimensions.
func (s *ContainerTerminal) Resize(ctx context.Context, columns, rows uint) error {
	if !s.tty || columns == 0 || rows == 0 {
		return nil
	}
	_, err := s.client.ContainerResize(
		ctx,
		s.container,
		client.ContainerResizeOptions{Width: columns, Height: rows},
	)
	return err
}

// Close disconnects the stream without sending signals to the running container.
func (s *ContainerTerminal) Close() error { return s.response.Conn.Close() }
