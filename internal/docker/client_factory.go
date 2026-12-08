package docker

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/moby/moby/client"
	"github.com/wikczerski/whaletui/internal/config"
	"github.com/wikczerski/whaletui/internal/docker/services"
	"github.com/wikczerski/whaletui/internal/docker/utils"
)

// createDockerClient creates a Docker client with the given configuration
func createDockerClient(cfg *config.Config, log *slog.Logger) (*Client, error) {
	// For SSH connections, try direct connection first
	if cfg.RemoteHost != "" && strings.HasPrefix(cfg.RemoteHost, "ssh://") {
		return createSSHDockerClient(cfg, log)
	}

	opts, verifiedTLS, err := buildClientOptions(cfg)
	if err != nil {
		return nil, err
	}

	clients, err := newSDKClients(opts, verifiedTLS)
	if err != nil {
		return handleClientCreationError(cfg, log, err)
	}

	return testAndCreateClient(cfg, log, clients)
}

type sdkClients struct {
	api          *client.Client
	pull         *client.Client
	registryAuth bool
}

func newSDKClients(opts []client.Opt, registryAuth bool) (sdkClients, error) {
	cli, err := client.New(opts...)
	if err != nil {
		return sdkClients{}, err
	}
	// Pulls use the same endpoint and transport settings with a caller-provided deadline.
	pull, err := client.New(append(opts, client.WithTimeout(0))...)
	if err != nil {
		_ = cli.Close()
		return sdkClients{}, err
	}
	return sdkClients{api: cli, pull: pull, registryAuth: registryAuth}, nil
}

// buildClientOptions builds the client options based on configuration
func buildClientOptions(cfg *config.Config) ([]client.Opt, bool, error) {
	var opts []client.Opt
	var tlsFromEnv bool

	if cfg.RemoteHost != "" {
		// Check if this is an SSH connection
		if strings.HasPrefix(cfg.RemoteHost, "ssh://") {
			// For SSH connections, we'll handle this specially
			// The Docker client will handle ssh:// URLs natively
			opts = append(opts, client.WithHost(cfg.RemoteHost), client.WithTimeout(30*time.Second))
		} else {
			dockerHost, err := formatRemoteHost(cfg.RemoteHost)
			if err != nil {
				return nil, false, fmt.Errorf("invalid remote host format: %w", err)
			}
			if strings.HasPrefix(dockerHost, "tcp://") {
				opts = append(opts, client.WithTLSClientConfigFromEnv())
				tlsFromEnv = true
			}
			opts = append(opts, client.WithHost(dockerHost), client.WithTimeout(30*time.Second))
		}
	} else if os.Getenv("DOCKER_HOST") != "" {
		opts = append(opts, client.FromEnv)
		tlsFromEnv = true
	} else if cfg.DockerHost != "" {
		if strings.HasPrefix(cfg.DockerHost, "tcp://") {
			opts = append(opts, client.WithTLSClientConfigFromEnv())
			tlsFromEnv = true
		}
		opts = append(opts, client.WithHost(cfg.DockerHost))
	}

	opts = append(opts, client.WithTimeout(10*time.Second))

	verifiedTLS := tlsFromEnv &&
		os.Getenv(client.EnvOverrideCertPath) != "" &&
		os.Getenv(client.EnvTLSVerify) != ""
	return opts, verifiedTLS, nil
}

// handleClientCreationError handles errors during client creation, including Windows auto-detection
func handleClientCreationError(cfg *config.Config, log *slog.Logger, err error) (*Client, error) {
	if runtime.GOOS == "windows" && cfg.RemoteHost == "" {
		return tryWindowsAutoDetection(cfg, log)
	}
	return nil, fmt.Errorf("failed to create Docker client: %w", err)
}

// tryWindowsAutoDetection attempts to auto-detect the correct Docker host on Windows
func tryWindowsAutoDetection(cfg *config.Config, log *slog.Logger) (*Client, error) {
	log.Warn("Docker client creation failed, attempting to auto-detect correct host...")

	detectedHost, detectErr := utils.DetectWindowsDockerHost(log)
	if detectErr != nil {
		return nil, fmt.Errorf("failed to create Docker client: %w", detectErr)
	}

	log.Info("Detected working Docker host", "host", detectedHost)
	return createClientWithHost(cfg, log, detectedHost)
}

// createClientWithHost creates a client with a specific host
func createClientWithHost(cfg *config.Config, log *slog.Logger, host string) (*Client, error) {
	detectedOpts := []client.Opt{
		client.WithHost(host),
		client.WithTimeout(10 * time.Second),
	}

	detected, detectedErr := newSDKClients(detectedOpts, false)
	if detectedErr != nil {
		return nil, fmt.Errorf("failed to create Docker client with detected host: %w", detectedErr)
	}

	return testAndCreateClient(cfg, log, detected)
}

// testAndCreateClient tests the connection and creates the client
func testAndCreateClient(
	cfg *config.Config,
	log *slog.Logger,
	clients sdkClients,
) (*Client, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if _, err := clients.api.Ping(ctx, client.PingOptions{}); err != nil {
		_ = clients.pull.Close()
		return handleConnectionFailure(cfg, log, clients.api, err)
	}

	client := createDockerClientInstance(clients, cfg, log)
	logConnectionSuccess(cfg, log)
	return client, nil
}

// handleConnectionFailure handles connection failure and attempts SSH connection
func handleConnectionFailure(
	cfg *config.Config,
	log *slog.Logger,
	cli *client.Client,
	err error,
) (*Client, error) {
	if closeErr := cli.Close(); closeErr != nil {
		log.Warn("Failed to close Docker client", "error", closeErr)
	}

	// If this is a remote host and direct connection failed, try SSH connection
	// Only try SSH connection if it's not already an SSH connection
	if cfg.RemoteHost != "" && !strings.Contains(cfg.RemoteHost, "://") {
		return trySSHConnectionFromConfig(cfg, log)
	}

	return nil, fmt.Errorf("failed to connect to Docker: %w", err)
}

// createDockerClientInstance creates a new client instance
func createDockerClientInstance(
	clients sdkClients,
	cfg *config.Config,
	log *slog.Logger,
) *Client {
	cli := clients.api
	return &Client{
		cli:       cli,
		cfg:       cfg,
		log:       log,
		Container: services.NewContainerService(cli, log),
		Image:     services.NewImageService(cli, clients.pull, log, clients.registryAuth),
		Volume:    services.NewVolumeService(cli, log),
		Network:   services.NewNetworkService(cli, log),
		Swarm:     services.NewSwarmService(cli, log),
	}
}

// logConnectionSuccess logs the successful connection
func logConnectionSuccess(cfg *config.Config, log *slog.Logger) {
	if cfg.RemoteHost != "" {
		log.Info("Successfully connected to remote Docker host", "host", cfg.RemoteHost)
	} else {
		log.Info("Successfully connected to local Docker instance")
	}
}
