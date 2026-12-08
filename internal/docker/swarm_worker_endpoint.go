package docker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	dockerclient "github.com/docker/docker/client"
	"github.com/wikczerski/whaletui/internal/config"
	"github.com/wikczerski/whaletui/internal/docker/dockerssh"
)

func resolveSwarmEndpoint(endpoint config.SwarmNodeEndpoint) (config.SwarmNodeEndpoint, error) {
	if endpoint.Context == "" {
		if endpoint.Host == "" {
			return endpoint, errors.New("set a Docker host or context for the Swarm node")
		}
		return endpoint, nil
	}
	if endpoint.Host != "" || endpoint.TLSPath != "" {
		return endpoint, errors.New("a Docker context supplies its own host and TLS settings")
	}
	if endpoint.Context == "default" {
		endpoint.Host = dockerclient.DefaultDockerHost
		return endpoint, nil
	}

	dir := os.Getenv("DOCKER_CONFIG")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return endpoint, err
		}
		dir = filepath.Join(home, ".docker")
	}
	digest := sha256.Sum256([]byte(endpoint.Context))
	key := hex.EncodeToString(digest[:])
	data, err := os.ReadFile(filepath.Join(dir, "contexts", "meta", key, "meta.json"))
	if err != nil {
		return endpoint, fmt.Errorf("read Docker context %q: %w", endpoint.Context, err)
	}
	var metadata struct {
		Name      string
		Endpoints map[string]struct {
			Host          string
			SkipTLSVerify bool
		}
	}
	if err := json.Unmarshal(data, &metadata); err != nil {
		return endpoint, fmt.Errorf("parse Docker context %q: %w", endpoint.Context, err)
	}
	docker := metadata.Endpoints["docker"]
	if metadata.Name != endpoint.Context || docker.Host == "" {
		return endpoint, fmt.Errorf("Docker context %q has no matching Docker endpoint", endpoint.Context)
	}
	if docker.SkipTLSVerify {
		return endpoint, fmt.Errorf("Docker context %q disables TLS verification", endpoint.Context)
	}
	endpoint.Host = docker.Host
	if strings.HasPrefix(docker.Host, "tcp://") || strings.HasPrefix(docker.Host, "https://") {
		location := filepath.Join(dir, "contexts", "tls", key, "docker")
		if _, err := os.Stat(location); err == nil {
			endpoint.TLSPath = location
		} else if !os.IsNotExist(err) {
			return endpoint, fmt.Errorf("read Docker context %q TLS directory: %w", endpoint.Context, err)
		}
	}
	return endpoint, nil
}

func openSwarmWorker(ctx context.Context, endpoint config.SwarmNodeEndpoint, log *slog.Logger) (*Client, error) {
	endpoint, err := resolveSwarmEndpoint(endpoint)
	if err != nil {
		return nil, err
	}
	address, err := url.Parse(endpoint.Host)
	if err != nil || address.RawQuery != "" || address.Fragment != "" || address.ForceQuery {
		return nil, errors.New("invalid Swarm node endpoint URL")
	}
	cfg := &config.Config{RemoteHost: endpoint.Host}
	if address.Scheme == "ssh" {
		if _, hasPassword := address.User.Password(); hasPassword || endpoint.TLSPath != "" {
			return nil, errors.New("a Swarm SSH endpoint requires a key and accepts no URL password or TLS path")
		}
		return openSwarmWorkerSSH(ctx, address, cfg, endpoint.SSHKeyPath, log)
	}
	if address.User != nil || endpoint.SSHKeyPath != "" {
		return nil, errors.New("credentials in Swarm node URLs are unsupported; SSH key paths require ssh://")
	}

	opts := []dockerclient.Opt{
		dockerclient.WithAPIVersionNegotiation(), dockerclient.WithTimeout(10 * time.Second),
	}
	switch address.Scheme {
	case "unix":
		if address.Host != "" || !strings.HasPrefix(address.Path, "/") || endpoint.TLSPath != "" {
			return nil, errors.New("use an absolute local Unix socket path for the Swarm node")
		}
	case "npipe":
		if address.Host != "" || !strings.HasPrefix(address.Path, "//./pipe/") || endpoint.TLSPath != "" {
			return nil, errors.New("use a local Windows named pipe for the Swarm node")
		}
	case "tcp", "https":
		if address.Hostname() == "" || address.Port() == "" || address.Path != "" {
			return nil, errors.New("a TLS endpoint requires an explicit host and port")
		}
		tlsOption, err := swarmWorkerTLSOption(endpoint.TLSPath)
		if err != nil {
			return nil, err
		}
		address.Scheme = "tcp"
		endpoint.Host = address.String()
		opts = append(opts, tlsOption, dockerclient.WithScheme("https"))
	default:
		return nil, errors.New("use SSH, verified TLS, or a local Docker socket for the Swarm node endpoint")
	}
	opts = append([]dockerclient.Opt{dockerclient.WithHost(endpoint.Host)}, opts...)
	cli, err := dockerclient.NewClientWithOpts(opts...)
	if err != nil {
		return nil, fmt.Errorf("create Swarm node client: %w", err)
	}
	return createDockerClientInstance(cli, cfg, log, nil), nil
}

func openSwarmWorkerSSH(
	ctx context.Context,
	address *url.URL,
	cfg *config.Config,
	keyPath string,
	log *slog.Logger,
) (*Client, error) {
	if address.Hostname() == "" {
		return nil, errors.New("an SSH endpoint requires a host")
	}
	username := address.User.Username()
	if username == "" {
		account, err := user.Current()
		if err != nil {
			return nil, fmt.Errorf("determine the SSH username: %w", err)
		}
		username = account.Username
		if _, name, ok := strings.Cut(username, "\\"); ok {
			username = name
		}
	}
	port := address.Port()
	if port == "" {
		port = "22"
	}
	conn, err := dockerssh.ConnectWithKey(ctx, address.Hostname(), port, username, keyPath, log)
	if err != nil {
		return nil, err
	}
	cli, err := createDockerClientOverSSH(conn, cfg.RemoteHost)
	if err != nil {
		cleanupSSHConnection(conn, log)
		return nil, err
	}
	return createClient(cfg, log, address.Host, conn, cli), nil
}

func swarmWorkerTLSOption(path string) (dockerclient.Opt, error) {
	if path == "" {
		return dockerclient.WithTLSClientConfig("", "", ""), nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("read Swarm node TLS directory: %w", err)
	}
	if !info.IsDir() {
		return nil, errors.New("Swarm node TLS path must be a directory")
	}
	var files [3]string
	for index, name := range []string{"ca.pem", "cert.pem", "key.pem"} {
		candidate := filepath.Join(path, name)
		if _, err := os.Stat(candidate); err == nil {
			files[index] = candidate
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("read Swarm node TLS material: %w", err)
		}
	}
	if (files[1] == "") != (files[2] == "") {
		return nil, errors.New("Swarm node TLS client certificate and key must be provided together")
	}
	return dockerclient.WithTLSClientConfig(files[0], files[1], files[2]), nil
}
