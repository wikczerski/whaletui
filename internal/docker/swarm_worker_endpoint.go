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

	dockerclient "github.com/moby/moby/client"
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

	return readSwarmContext(endpoint)
}

func dockerContextDirectory() (string, error) {
	dir := os.Getenv("DOCKER_CONFIG")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".docker")
	}
	return dir, nil
}

func readSwarmContext(endpoint config.SwarmNodeEndpoint) (config.SwarmNodeEndpoint, error) {
	dir, err := dockerContextDirectory()
	if err != nil {
		return endpoint, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return endpoint, fmt.Errorf("open Docker config: %w", err)
	}
	defer func() { _ = root.Close() }()
	digest := sha256.Sum256([]byte(endpoint.Context))
	key := hex.EncodeToString(digest[:])
	host, err := readDockerContextHost(root, key, endpoint.Context)
	if err != nil {
		return endpoint, err
	}
	endpoint.Host = host
	if !strings.HasPrefix(host, "tcp://") && !strings.HasPrefix(host, "https://") {
		return endpoint, nil
	}
	return setContextTLSPath(root, endpoint, key)
}

func readDockerContextHost(root *os.Root, key, name string) (string, error) {
	data, err := root.ReadFile(filepath.Join("contexts", "meta", key, "meta.json"))
	if err != nil {
		return "", fmt.Errorf("read Docker context %q: %w", name, err)
	}
	var metadata struct {
		Name      string
		Endpoints map[string]struct {
			Host          string
			SkipTLSVerify bool
		}
	}
	if err := json.Unmarshal(data, &metadata); err != nil {
		return "", fmt.Errorf("parse Docker context %q: %w", name, err)
	}
	docker := metadata.Endpoints["docker"]
	if metadata.Name != name || docker.Host == "" {
		return "", fmt.Errorf(
			"the Docker context %q has no matching Docker endpoint",
			name,
		)
	}
	if docker.SkipTLSVerify {
		return "", fmt.Errorf(
			"the Docker context %q disables TLS verification",
			name,
		)
	}
	return docker.Host, nil
}

func setContextTLSPath(
	root *os.Root,
	endpoint config.SwarmNodeEndpoint,
	key string,
) (config.SwarmNodeEndpoint, error) {
	location := filepath.Join("contexts", "tls", key, "docker")
	if _, err := root.Stat(location); err == nil {
		endpoint.TLSPath = filepath.Join(root.Name(), location)
	} else if !os.IsNotExist(err) {
		return endpoint, fmt.Errorf(
			"read Docker context %q TLS directory: %w",
			endpoint.Context,
			err,
		)
	}
	return endpoint, nil
}

func openSwarmWorker(
	ctx context.Context,
	endpoint config.SwarmNodeEndpoint,
	log *slog.Logger,
) (*Client, error) {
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
			return nil, errors.New(
				"a Swarm SSH endpoint requires a key and accepts no URL password or TLS path",
			)
		}
		return openSwarmWorkerSSH(ctx, address, cfg, endpoint.SSHKeyPath, log)
	}
	if address.User != nil || endpoint.SSHKeyPath != "" {
		return nil, errors.New(
			"credentials in Swarm node URLs are unsupported; SSH key paths require ssh://",
		)
	}

	opts, err := swarmWorkerOptions(address, endpoint.TLSPath)
	if err != nil {
		return nil, err
	}
	clients, err := newSDKClients(opts, false)
	if err != nil {
		return nil, fmt.Errorf("create Swarm node client: %w", err)
	}
	return createDockerClientInstance(clients, cfg, log), nil
}

func swarmWorkerOptions(address *url.URL, tlsPath string) ([]dockerclient.Opt, error) {
	opts := []dockerclient.Opt{dockerclient.WithTimeout(10 * time.Second)}
	switch address.Scheme {
	case "unix":
		if address.Host != "" || !strings.HasPrefix(address.Path, "/") || tlsPath != "" {
			return nil, errors.New("use an absolute local Unix socket path for the Swarm node")
		}
	case "npipe":
		if address.Host != "" || !strings.HasPrefix(address.Path, "//./pipe/") ||
			tlsPath != "" {
			return nil, errors.New("use a local Windows named pipe for the Swarm node")
		}
	case "tcp", "https":
		if address.Hostname() == "" || address.Port() == "" || address.Path != "" {
			return nil, errors.New("a TLS endpoint requires an explicit host and port")
		}
		tlsOption, err := swarmWorkerTLSOption(tlsPath)
		if err != nil {
			return nil, err
		}
		address.Scheme = "tcp"

		opts = append(opts, tlsOption, dockerclient.WithScheme("https"))
	default:
		return nil, errors.New(
			"use SSH, verified TLS, or a local Docker socket for the Swarm node endpoint",
		)
	}
	return append([]dockerclient.Opt{dockerclient.WithHost(address.String())}, opts...), nil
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
	username, err := swarmSSHUsername(address.User.Username())
	if err != nil {
		return nil, err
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
		return nil, errors.New("the Swarm node TLS path must be a directory")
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
		return nil, errors.New(
			"the Swarm node TLS client certificate and key must be provided together",
		)
	}
	return dockerclient.WithTLSClientConfig(files[0], files[1], files[2]), nil
}

func swarmSSHUsername(username string) (string, error) {
	if username != "" {
		return username, nil
	}
	account, err := user.Current()
	if err != nil {
		return "", fmt.Errorf("determine the SSH username: %w", err)
	}
	if _, name, ok := strings.Cut(account.Username, "\\"); ok {
		return name, nil
	}
	return account.Username, nil
}
