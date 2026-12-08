package services

import (
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/moby/moby/api/pkg/authconfig"
	"github.com/moby/moby/api/types/registry"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type testRegistryTransport func(*http.Request) (*http.Response, error)

func (transport testRegistryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return transport(req)
}

func TestPullImageUsesOnlyMatchingRegistryCredentials(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DOCKER_CONFIG", dir)
	hubAuth := base64.StdEncoding.EncodeToString([]byte("hub-user:hub-test-secret"))
	privateAuth := base64.StdEncoding.EncodeToString([]byte("dev-user:test-secret:with-colon"))
	config := `{"auths":{
		"https://index.docker.io/v1/":{"auth":"` + hubAuth + `"},
		"registry.example:5000":{"auth":"` + privateAuth + `"},
		"tokens.example":{"identitytoken":"test-token"}
	}}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.json"), []byte(config), 0o600))

	auth, err := imageRegistryCredentials(context.Background(), "alpine:3.22")
	require.NoError(t, err)
	assert.Equal(t, "hub-user", auth.Username)
	assert.Equal(t, dockerHubAuthServer, auth.ServerAddress)
	auth, err = imageRegistryCredentials(
		context.Background(),
		"tokens.example/project/image:latest",
	)
	require.NoError(t, err)
	assert.Equal(t, "test-token", auth.IdentityToken)
	auth, err = imageRegistryCredentials(context.Background(), "other.example/project/image:latest")
	require.NoError(t, err)
	assert.Empty(t, auth)

	var received atomic.Int32
	transport := testRegistryTransport(func(r *http.Request) (*http.Response, error) {
		assert.Equal(t, "https", r.URL.Scheme)
		if r.URL.Path == "/_ping" {
			headers := http.Header{}
			headers.Set("Api-Version", "1.51")
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     headers,
				Body:       http.NoBody,
			}, nil
		}
		assert.True(t, strings.HasSuffix(r.URL.Path, "/images/create"))
		token := r.Header.Get(registry.AuthHeader)
		auth, err := authconfig.Decode(token)
		if !assert.NoError(t, err) {
			return &http.Response{StatusCode: http.StatusBadRequest, Body: http.NoBody}, nil
		}
		body := `{"status":"downloaded"}`
		if received.Add(1) == 1 {
			assert.Equal(t, "dev-user", auth.Username)
			assert.Equal(t, "test-secret:with-colon", auth.Password)
			assert.Equal(t, "registry.example:5000", auth.ServerAddress)
			// A daemon error can include the supplied credentials.
			body = `{"error":"rejected test-secret:with-colon"}`
		} else {
			assert.Empty(t, *auth)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})
	dockerClient, err := client.New(
		client.WithHost("tcp://daemon.example:2376"),
		client.WithScheme("https"),
		client.WithHTTPClient(&http.Client{Transport: transport}),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = dockerClient.Close() })

	service := NewImageService(dockerClient, dockerClient, slog.Default(), true)
	err = service.PullImage(context.Background(), "registry.example:5000/project/image:v1")
	require.ErrorContains(t, err, "rejected [redacted]")
	assert.NotContains(t, err.Error(), "test-secret")
	require.NoError(
		t,
		service.PullImageAnonymous(context.Background(), "registry.example:5000/project/image:v1"),
	)
	assert.Equal(t, int32(2), received.Load())
}

func TestPullRefusesCredentialsOverPlainTCP(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DOCKER_CONFIG", dir)
	content := `{"auths":{"https://index.docker.io/v1/":{"identitytoken":"test-token"}}}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.json"), []byte(content), 0o600))
	dockerClient, err := client.New(client.WithHost("tcp://127.0.0.1:1"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = dockerClient.Close() })

	service := NewImageService(dockerClient, dockerClient, slog.Default(), false)
	require.ErrorContains(
		t,
		service.PullImage(context.Background(), "alpine"),
		"registry credentials require",
	)
}

func TestDockerCredentialHelperPrecedenceAndToken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a temporary POSIX credential helper")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("DOCKER_CONFIG", dir)
	content := `{"credsStore":"default","credHelpers":{"registry.example":"specific","broken.example":"broken"}}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.json"), []byte(content), 0o600))

	specific := `#!/bin/sh
read -r registry
if [ "$1" = get ] && [ "$registry" = registry.example ]; then
    printf '%s\n' '{"Username":"<token>","Secret":"specific-test-token"}'
else
    exit 1
fi
`
	defaultHelper := `#!/bin/sh
read -r registry
if [ "$1" = get ] && [ "$registry" = default.example ]; then
    printf '%s\n' '{"Username":"test-user","Secret":"default-test-password"}'
else
    printf '%s\n' 'credentials not found in native keychain' >&2
    exit 1
fi
`
	broken := "#!/bin/sh\nprintf '%s\\n' 'test-secret-in-stderr' >&2\nexit 1\n"
	for name, body := range map[string]string{"specific": specific, "default": defaultHelper, "broken": broken} {
		require.NoError(
			t,
			os.WriteFile(filepath.Join(dir, "docker-credential-"+name), []byte(body), 0o700),
		)
	}

	auth, err := imageRegistryCredentials(context.Background(), "registry.example/project/image")
	require.NoError(t, err)
	assert.Equal(t, "specific-test-token", auth.IdentityToken)
	assert.Empty(t, auth.Password)

	auth, err = imageRegistryCredentials(context.Background(), "default.example/project/image")
	require.NoError(t, err)
	assert.Equal(t, "test-user", auth.Username)
	assert.Equal(t, "default-test-password", auth.Password)

	auth, err = imageRegistryCredentials(context.Background(), "any.example/project/image")
	require.NoError(t, err)
	assert.Empty(t, auth)

	_, err = imageRegistryCredentials(context.Background(), "broken.example/project/image")
	require.ErrorContains(t, err, "Docker credential helper broken")
	assert.NotContains(t, err.Error(), "test-secret-in-stderr")
}
