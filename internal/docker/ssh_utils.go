package docker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/docker/docker/client"
	"github.com/wikczerski/whaletui/internal/config"
	"github.com/wikczerski/whaletui/internal/docker/dockerssh"
	"github.com/wikczerski/whaletui/internal/docker/services"
)

// extractHostFromURL extracts the host from a Docker URL or SSH connection string
func extractHostFromURL(url string) (string, error) {
	if url == "" {
		return "", errors.New("URL cannot be empty")
	}

	if host := extractSSHHost(url); host != "" {
		return host, nil
	}

	if host := extractTCPHost(url); host != "" {
		return host, nil
	}

	if host := extractUnixHost(url); host != "" {
		return host, nil
	}

	// If no prefix, assume it's a host string
	return url, nil
}

// extractSSHHost extracts host from SSH URLs
func extractSSHHost(url string) string {
	if !strings.HasPrefix(url, "ssh://") {
		return ""
	}

	hostPart := strings.TrimPrefix(url, "ssh://")
	// Extract host part (before any path)
	if slashIndex := strings.Index(hostPart, "/"); slashIndex != -1 {
		hostPart = hostPart[:slashIndex]
	}
	return hostPart
}

// extractTCPHost extracts host from TCP URLs
func extractTCPHost(url string) string {
	if !strings.HasPrefix(url, "tcp://") {
		return ""
	}
	return strings.TrimPrefix(url, "tcp://")
}

// extractUnixHost extracts host from Unix socket URLs
func extractUnixHost(url string) string {
	if !strings.HasPrefix(url, "unix://") {
		return ""
	}
	return "localhost"
}

// trySSHConnection attempts to create a Docker client using SSH tunneling
func trySSHConnection(cfg *config.Config, log *slog.Logger, host string) (*Client, error) {
	if host == "" {
		return nil, errors.New("host cannot be empty")
	}

	sshConn, err := createSSHConnection(host, cfg.SSHKeyPath, cfg.SSHPassword, log)
	if err != nil {
		return nil, err
	}

	return tryCreateDockerClient(cfg, log, host, sshConn)
}

// tryCreateDockerClient attempts to create a Docker client with the given SSH connection
func tryCreateDockerClient(
	cfg *config.Config,
	log *slog.Logger,
	host string,
	sshConn *dockerssh.SSHConnection,
) (*Client, error) {
	dockerCli, err := createDockerClientOverSSH(sshConn, cfg.RemoteHost)
	if err != nil {
		cleanupSSHConnection(sshConn, log)
		return nil, err
	}

	if err := testDockerConnection(dockerCli); err != nil {
		cleanupDockerClient(dockerCli, sshConn, log)
		return nil, err
	}

	return createClient(cfg, log, host, sshConn, dockerCli), nil
}

func createSSHConnection(host, keyPath, password string, log *slog.Logger) (*dockerssh.SSHConnection, error) {
	username, hostname, port, err := dockerssh.ParseSSHHost(host)
	if err != nil {
		return nil, fmt.Errorf("failed to parse SSH host: %w", err)
	}
	sshClient := dockerssh.NewSSHClientWithAuth(hostname, port, username, keyPath, password, log)
	return sshClient.Connect()
}

func createDockerClientOverSSH(conn *dockerssh.SSHConnection, host string) (*client.Client, error) {
	socketPath := "/var/run/docker.sock"
	if strings.HasPrefix(host, "ssh://") {
		endpoint, err := url.Parse(host)
		if err != nil {
			return nil, fmt.Errorf("parse SSH endpoint: %w", err)
		}
		if endpoint.Path != "" && endpoint.Path != "/" {
			socketPath = endpoint.Path
		}
	}
	return client.NewClientWithOpts(
		client.WithHost("tcp://localhost:2375"),
		client.WithDialContext(func(ctx context.Context, _, _ string) (net.Conn, error) {
			return conn.DialDocker(ctx, socketPath)
		}),
		client.WithAPIVersionNegotiation(),
		client.WithTimeout(30*time.Second),
	)
}

// testDockerConnection tests the Docker connection
func testDockerConnection(dockerCli *client.Client) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if _, err := dockerCli.Ping(ctx); err != nil {
		return fmt.Errorf("failed to connect to Docker via SSH tunnel: %w", err)
	}

	return nil
}

// cleanupSSHConnection cleans up the SSH connection
func cleanupSSHConnection(sshConn *dockerssh.SSHConnection, log *slog.Logger) {
	if closeErr := sshConn.Close(); closeErr != nil {
		log.Warn("Failed to close SSH connection after Docker client creation failure",
			"error", closeErr)
	}
}

// cleanupDockerClient cleans up the Docker client and SSH connection
func cleanupDockerClient(
	dockerCli *client.Client,
	sshConn *dockerssh.SSHConnection,
	log *slog.Logger,
) {
	if closeErr := dockerCli.Close(); closeErr != nil {
		log.Warn("Failed to close Docker client after ping failure",
			"error", closeErr)
	}
	if closeErr := sshConn.Close(); closeErr != nil {
		log.Warn("Failed to close SSH connection after ping failure",
			"error", closeErr)
	}
}

// createClient creates the final client
func createClient(
	cfg *config.Config,
	log *slog.Logger,
	host string,
	sshConn *dockerssh.SSHConnection,
	dockerCli *client.Client,
) *Client {
	log.Info("Successfully created Docker client via SSH tunnel", "host", host)

	client := &Client{
		cli:       dockerCli,
		cfg:       cfg,
		log:       log,
		sshConn:   sshConn,
		sshCtx:    nil, // Not using direct SSH context
		Container: services.NewContainerService(dockerCli, log),
		Image:     services.NewImageService(dockerCli, log, nil, true),
		Volume:    services.NewVolumeService(dockerCli, log),
		Network:   services.NewNetworkService(dockerCli, log),
		Swarm:     services.NewSwarmService(dockerCli, log),
	}

	return client
}

// trySSHConnectionFromConfig is a simplified version for the client factory
func trySSHConnectionFromConfig(cfg *config.Config, log *slog.Logger) (*Client, error) {
	if cfg.RemoteHost == "" {
		return nil, errors.New("no remote host configured")
	}

	host, err := extractHostFromURL(cfg.RemoteHost)
	if err != nil {
		return nil, fmt.Errorf("failed to extract host: %w", err)
	}

	return trySSHConnection(cfg, log, host)
}
