package docker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/moby/moby/client"
	"github.com/wikczerski/whaletui/internal/config"
	"github.com/wikczerski/whaletui/internal/logger"
)

// OpenContext opens and validates a named Docker context for a dashboard session.
func OpenContext(ctx context.Context, cfg *config.Config, name string) (*Client, error) {
	if name == "" {
		return nil, errors.New("the Docker context name is required")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	contextConfig := *cfg
	contextConfig.RemoteHost, contextConfig.DockerHost = "", ""
	contextConfig.SSHKeyPath, contextConfig.SSHPassword = "", ""
	endpoint, err := resolveSwarmEndpoint(config.SwarmNodeEndpoint{Context: name})
	if err != nil {
		return nil, err
	}
	result, err := openContextClient(ctx, &contextConfig, endpoint)
	if err != nil {
		return nil, fmt.Errorf("open Docker context %q: %w", name, err)
	}
	if _, err := result.cli.Ping(ctx, client.PingOptions{}); err != nil {
		_ = result.Close()
		return nil, fmt.Errorf("connect to Docker context %q: %w", name, err)
	}
	result.contextName = name
	return result, nil
}

func openContextClient(
	ctx context.Context,
	cfg *config.Config,
	endpoint config.SwarmNodeEndpoint,
) (*Client, error) {
	log := logger.GetLogger()
	host := endpoint.Host
	if strings.HasPrefix(host, "ssh://") {
		result, err := openSwarmWorker(
			ctx,
			config.SwarmNodeEndpoint{Host: host, SSHKeyPath: endpoint.SSHKeyPath},
			log,
		)
		if err != nil {
			return nil, err
		}
		result.cfg = cfg
		return result, nil
	}

	opts, verifiedTLS, err := contextClientOptions(endpoint)
	if err != nil {
		return nil, err
	}
	clients, err := newSDKClients(opts, verifiedTLS)
	if err != nil {
		return nil, err
	}
	return createDockerClientInstance(clients, cfg, log), nil
}

func contextClientOptions(endpoint config.SwarmNodeEndpoint) ([]client.Opt, bool, error) {
	host := endpoint.Host
	https := strings.HasPrefix(host, "https://")
	if https {
		host = "tcp://" + strings.TrimPrefix(host, "https://")
	}
	opts := []client.Opt{
		client.WithHost(host), client.WithTimeout(10 * time.Second),
	}
	verifiedTLS := endpoint.TLSPath != "" || https
	if verifiedTLS {
		tlsOption, err := swarmWorkerTLSOption(endpoint.TLSPath)
		if err != nil {
			return nil, false, err
		}
		opts = append(opts, tlsOption, client.WithScheme("https"))
	}
	return opts, verifiedTLS, nil
}
