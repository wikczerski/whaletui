package services

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/distribution/reference"
	"github.com/moby/moby/api/types/registry"
)

const dockerHubAuthServer = "https://index.docker.io/v1/"

var credentialHelperName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

type dockerCredentials struct {
	Auths       map[string]registry.AuthConfig
	CredsStore  string
	CredHelpers map[string]string
}

func imageRegistryCredentials(ctx context.Context, image string) (registry.AuthConfig, error) {
	named, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return registry.AuthConfig{}, fmt.Errorf("invalid image reference: %w", err)
	}

	dir := os.Getenv("DOCKER_CONFIG")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return registry.AuthConfig{}, errors.New(
				"cannot locate the Docker configuration directory",
			)
		}
		dir = filepath.Join(home, ".docker")
	}
	// Use the same user-specified configuration directory as Docker's CLI.
	contents, err := readDockerCredentialConfig(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return registry.AuthConfig{}, nil
	}
	if err != nil {
		return registry.AuthConfig{}, fmt.Errorf("read Docker credential configuration: %w", err)
	}
	var config dockerCredentials
	if err := json.Unmarshal(contents, &config); err != nil {
		return registry.AuthConfig{}, errors.New("invalid Docker credential configuration")
	}
	return config.authForRegistry(ctx, reference.Domain(named))
}

func readDockerCredentialConfig(dir string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return root.ReadFile("config.json")
}

func (config dockerCredentials) authForRegistry(
	ctx context.Context,
	domain string,
) (registry.AuthConfig, error) {
	server := domain
	keys := []string{domain, "https://" + domain, "http://" + domain, "https://" + domain + "/v1/"}
	if domain == "docker.io" {
		server = dockerHubAuthServer
		keys = append([]string{server, strings.TrimSuffix(server, "/"), "index.docker.io"}, keys...)
	}
	for _, key := range keys {
		if helper := config.CredHelpers[key]; helper != "" {
			return readCredentialHelper(ctx, helper, server)
		}
	}
	if config.CredsStore != "" {
		return readCredentialHelper(ctx, config.CredsStore, server)
	}

	for _, key := range keys {
		if auth, ok := config.Auths[key]; ok {
			return decodeStoredAuth(auth, server)
		}
	}
	return registry.AuthConfig{}, nil
}

func decodeStoredAuth(auth registry.AuthConfig, server string) (registry.AuthConfig, error) {
	if auth.Auth != "" {
		decoded, err := base64.StdEncoding.DecodeString(auth.Auth)
		if err != nil {
			return registry.AuthConfig{}, errors.New("invalid Docker registry credentials")
		}
		username, password, ok := strings.Cut(string(decoded), ":")
		if !ok {
			return registry.AuthConfig{}, errors.New("invalid Docker registry credentials")
		}
		auth.Username, auth.Password, auth.Auth = username, password, ""
	}
	if auth.Username == "" && auth.Password == "" && auth.IdentityToken == "" &&
		auth.RegistryToken == "" {
		return registry.AuthConfig{}, nil
	}
	auth.ServerAddress = server
	return auth, nil
}

func readCredentialHelper(ctx context.Context, helper, server string) (registry.AuthConfig, error) {
	if !credentialHelperName.MatchString(helper) {
		return registry.AuthConfig{}, errors.New("invalid Docker credential helper name")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// The suffix is validated above. Use Docker's get protocol without a shell.
	// #nosec G204 -- The helper suffix is validated and Docker invokes it directly on PATH.
	command := exec.CommandContext(ctx, "docker-credential-"+helper, "get")
	command.Stdin = strings.NewReader(server + "\n")
	var stderr strings.Builder
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		const notFound = "credentials not found in native keychain"
		if strings.TrimSpace(string(output)) == notFound ||
			strings.TrimSpace(stderr.String()) == notFound {
			return registry.AuthConfig{}, nil
		}
		return registry.AuthConfig{}, fmt.Errorf(
			"the Docker credential helper %s could not read registry credentials",
			helper,
		)
	}
	var result struct{ Username, Secret string }
	if err := json.Unmarshal(output, &result); err != nil || result.Username == "" {
		return registry.AuthConfig{}, errors.New(
			"the Docker credential helper returned invalid credentials",
		)
	}
	if result.Username == "<token>" {
		return registry.AuthConfig{ServerAddress: server, IdentityToken: result.Secret}, nil
	}
	return registry.AuthConfig{
		ServerAddress: server,
		Username:      result.Username,
		Password:      result.Secret,
	}, nil
}
