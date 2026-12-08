package app

import (
	"bufio"
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/require"
	"github.com/wikczerski/whaletui/internal/config"
	"github.com/wikczerski/whaletui/internal/docker"
)

func TestContainerTerminalIntegration(t *testing.T) {
	host := os.Getenv("WHALETUI_TEST_DOCKER_HOST")
	if host == "" {
		t.Skip("set WHALETUI_TEST_DOCKER_HOST to a test Docker engine with alpine:3.22")
	}

	engine, err := client.New(client.WithHost(host))
	require.NoError(t, err)
	t.Cleanup(func() { _ = engine.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	fixtureConfig := &container.Config{
		Image: "alpine:3.22",
		Cmd: []string{
			"sh",
			"-c",
			`while IFS= read -r input; do printf 'response:%s\n' "$input"; stty size; done`,
		},
		OpenStdin: true,
		Tty:       true,
	}
	createOptions := client.ContainerCreateOptions{Config: fixtureConfig}
	fixture, err := engine.ContainerCreate(ctx, createOptions)
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		_, err := engine.ContainerRemove(
			cleanupCtx,
			fixture.ID,
			client.ContainerRemoveOptions{Force: true},
		)
		if err != nil {
			t.Errorf("remove attach test container: %v", err)
		}
	})
	_, err = engine.ContainerStart(ctx, fixture.ID, client.ContainerStartOptions{})
	require.NoError(t, err)

	cfg := config.DefaultConfig()
	cfg.DockerHost = host
	dockerClient, err := docker.New(cfg)
	require.NoError(t, err)
	defer func() { _ = dockerClient.Close() }()

	terminal, err := dockerClient.Container.AttachTerminal(ctx, fixture.ID)
	require.NoError(t, err)
	defer func() { _ = terminal.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = terminal.Close() })
	defer stop()
	require.True(t, terminal.AcceptsInput())
	require.NoError(t, terminal.Resize(ctx, 93, 37))

	output, writer := io.Pipe()
	defer func() { _ = output.Close() }()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = writer.CloseWithError(terminal.CopyOutput(writer, io.Discard))
	}()
	_, err = io.WriteString(terminal, "fixture-probe\n")
	require.NoError(t, err)

	scanner := bufio.NewScanner(output)
	var response, dimensions bool
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		response = response || line == "response:fixture-probe"
		dimensions = dimensions || line == "37 93"
		if response && dimensions {
			break
		}
	}
	require.NoError(t, scanner.Err())
	require.True(t, response, "attached process did not receive stdin")
	require.True(t, dimensions, "attached process did not receive terminal dimensions")
	require.NoError(t, terminal.Close())
	_ = output.Close()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("terminal output did not close on detach")
	}
	info, err := engine.ContainerInspect(ctx, fixture.ID, client.ContainerInspectOptions{})
	require.NoError(t, err)
	require.True(t, info.Container.State.Running, "detaching stopped the container")
}
