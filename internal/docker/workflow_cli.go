package docker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/moby/moby/client"
	"github.com/wikczerski/whaletui/internal/config"
)

// RunWorkflow runs an argument-vector Docker command against the dashboard's engine.
func (c *Client) RunWorkflow(
	ctx context.Context,
	args []string,
	stdin io.Reader,
	stdout, stderr io.Writer,
) error {
	endpoint, err := c.workflowEndpoint()
	if err != nil {
		return err
	}
	if endpoint[0] == "--context" || strings.HasPrefix(endpoint[1], "ssh://") {
		if err := c.verifyWorkflowEngine(ctx, endpoint); err != nil {
			return err
		}
	}
	return runDockerCLI(ctx, append(endpoint, args...), stdin, stdout, stderr)
}

func (c *Client) workflowEndpoint() ([]string, error) {
	switch {
	case c.contextName != "":
		if host := c.cli.DaemonHost(); strings.HasPrefix(host, "unix://") ||
			strings.HasPrefix(host, "npipe://") {
			return []string{"--host", host}, nil
		}
		return []string{"--context", c.contextName}, nil
	case c.sshConn != nil || c.sshCtx != nil:
		host := c.cfg.RemoteHost
		if !strings.HasPrefix(host, "ssh://") || c.cfg.SSHKeyPath != "" || c.cfg.SSHPassword != "" {
			return nil, errors.New("this workflow needs a Docker CLI context for the SSH engine")
		}
		return []string{"--host", host}, nil
	default:
		return []string{"--host", c.cli.DaemonHost()}, nil
	}
}

func (c *Client) verifyWorkflowEngine(ctx context.Context, endpoint []string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	info, err := c.cli.Info(ctx, client.InfoOptions{})
	if err != nil {
		return fmt.Errorf("check dashboard engine identity: %w", err)
	}
	if endpoint[0] == "--context" {
		if _, err := resolveSwarmEndpoint(
			config.SwarmNodeEndpoint{Context: endpoint[1]},
		); err != nil {
			return err
		}
	}
	var actual, stderr bytes.Buffer
	if err := runDockerCLI(
		ctx,
		append(append([]string(nil), endpoint...), "info", "--format", "{{.ID}}"),
		nil,
		&actual,
		&stderr,
	); err != nil {
		return fmt.Errorf(
			"check Docker CLI engine identity: %w %s",
			err,
			strings.TrimSpace(stderr.String()),
		)
	}
	if info.Info.ID == "" || strings.TrimSpace(actual.String()) != info.Info.ID {
		return errors.New("the Docker CLI resolved a different engine from the dashboard")
	}
	return nil
}

// ListContexts lists contexts independently of the active engine connection.
func (c *Client) ListContexts(ctx context.Context, out io.Writer) error {
	var stderr strings.Builder
	err := runDockerCLI(ctx, []string{"context", "ls", "--format", "{{.Name}}"}, nil, out, &stderr)
	if err != nil && stderr.Len() != 0 {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return err
}

func runDockerCLI(
	ctx context.Context,
	args []string,
	stdin io.Reader,
	stdout, stderr io.Writer,
) error {
	// #nosec G204 -- The executable is fixed and its arguments are passed without a shell.
	cmd := exec.CommandContext(ctx, "docker", args...)
	configureWorkflowProcess(cmd)
	cmd.WaitDelay = 4 * time.Second
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	// Each engine command has an explicit target. Ignore environment overrides
	// that can redirect a context or enable TLS on a different socket.
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(name) {
		case "DOCKER_CONTEXT", "DOCKER_HOST":
			continue
		case "DOCKER_TLS", "DOCKER_TLS_VERIFY", "DOCKER_CERT_PATH":
			if len(args) < 2 || args[0] != "--host" || !strings.HasPrefix(args[1], "tcp://") {
				continue
			}
		}
		cmd.Env = append(cmd.Env, entry)
	}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("the Docker CLI: %w", err)
	}
	return nil
}
