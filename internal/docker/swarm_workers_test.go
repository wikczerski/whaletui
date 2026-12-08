package docker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/require"
	"github.com/wikczerski/whaletui/internal/config"
	dockertypes "github.com/wikczerski/whaletui/internal/docker/types"
	"github.com/wikczerski/whaletui/internal/logger"
)

type testWorkerTransport func(*http.Request) (*http.Response, error)

func (transport testWorkerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return transport(req)
}

func TestSwarmWorkerVerifiesEndpointAndContainer(t *testing.T) {
	var wrongNode atomic.Bool
	var inspections atomic.Int32
	transport := testWorkerTransport(func(r *http.Request) (*http.Response, error) {
		var body string
		switch {
		case strings.HasSuffix(r.URL.Path, "/info"):
			nodeID := "expected-worker"
			if wrongNode.Load() {
				nodeID = "different-node"
			}
			data, _ := json.Marshal(map[string]any{"Swarm": map[string]string{"NodeID": nodeID}})
			body = string(data)
		case strings.Contains(r.URL.Path, "/containers/") && strings.HasSuffix(r.URL.Path, "/json"):
			inspections.Add(1)
			body = `{"Id":"complete-container-id","Config":{"Labels":{"com.docker.swarm.task.id"` +
				`:"selected-task","com.docker.swarm.service.id":"selected-service"}}}`
		default:
			return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})
	workerClient, err := client.New(client.WithHost("tcp://worker.example:2376"),
		client.WithScheme("https"), client.WithHTTPClient(&http.Client{Transport: transport}))
	require.NoError(t, err)
	clients := sdkClients{api: workerClient, pull: workerClient}
	worker := createDockerClientInstance(clients, &config.Config{}, logger.GetLogger())

	manager := &Client{
		cfg: &config.Config{SwarmNodes: map[string]config.SwarmNodeEndpoint{
			"expected-worker": {Host: "tcp://worker.example:2376"},
		}},
		log:     logger.GetLogger(),
		workers: swarmWorkerPool{clients: map[string]*Client{"expected-worker": worker}},
	}
	defer func() { _ = manager.Close() }()

	task := dockertypes.SwarmTask{
		ID: "selected-task", ServiceID: "selected-service", NodeID: "expected-worker",
		ContainerID: "complete-container-id",
	}
	ctx := context.Background()
	engine, err := manager.SwarmTaskEngine(ctx, task)
	require.NoError(t, err)
	require.Same(t, worker, engine)
	again, err := manager.SwarmTaskEngine(ctx, task)
	require.NoError(t, err)
	require.Same(t, engine, again)

	replaced := task
	replaced.ContainerID = "different-container"
	_, err = manager.SwarmTaskEngine(ctx, replaced)
	require.ErrorIs(t, err, ErrStaleSwarmTask)

	wrongNode.Store(true)
	wantInspections := inspections.Load()
	_, err = manager.SwarmTaskEngine(ctx, task)
	require.ErrorContains(t, err, "different-node")
	require.Equal(t, wantInspections, inspections.Load())

	require.NoError(t, manager.Close())
	_, err = manager.SwarmTaskEngine(ctx, task)
	require.ErrorContains(t, err, "closed")
}

func TestSwarmNodeContextIsExplicitAndRejectsInsecureTLS(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DOCKER_CONFIG", dir)
	t.Setenv("DOCKER_CONTEXT", "unrelated")
	t.Setenv("DOCKER_HOST", "tcp://unrelated:2375")
	digest := sha256.Sum256([]byte("build-node"))
	key := hex.EncodeToString(digest[:])
	location := filepath.Join(dir, "contexts", "meta", key)
	tlsLocation := filepath.Join(dir, "contexts", "tls", key, "docker")
	require.NoError(t, os.MkdirAll(location, 0o700))
	require.NoError(t, os.MkdirAll(tlsLocation, 0o700))
	contextPath := filepath.Join(location, "meta.json")
	require.NoError(
		t,
		os.WriteFile(
			contextPath,
			[]byte(
				`{"Name":"build-node","Endpoints":`+
					`{"docker":{"Host":"tcp://worker.example:2376","SkipTLSVerify":false}}}`,
			),
			0o600,
		),
	)
	endpoint, err := resolveSwarmEndpoint(config.SwarmNodeEndpoint{Context: "build-node"})
	require.NoError(t, err)
	require.Equal(t, "tcp://worker.example:2376", endpoint.Host)
	require.Equal(t, tlsLocation, endpoint.TLSPath)

	require.NoError(
		t,
		os.WriteFile(
			contextPath,
			[]byte(
				`{"Name":"build-node","Endpoints":`+
					`{"docker":{"Host":"tcp://worker.example:2376","SkipTLSVerify":true}}}`,
			),
			0o600,
		),
	)
	_, err = resolveSwarmEndpoint(config.SwarmNodeEndpoint{Context: "build-node"})
	require.ErrorContains(t, err, "disables TLS verification")
	_, err = resolveSwarmEndpoint(
		config.SwarmNodeEndpoint{Context: "build-node", Host: "unix:///var/run/docker.sock"},
	)
	require.ErrorContains(t, err, "supplies its own host")
}

func TestSwarmWorkerRequiresExplicitTransport(t *testing.T) {
	for _, host := range []string{
		"http://worker.example:2375", "worker.example", "ssh://user:password@worker.example",
		"unix://worker.example/var/run/docker.sock", "npipe:////worker.example/pipe/docker_engine",
		"tcp://worker.example:2376?insecure=true",
	} {
		t.Run(host, func(t *testing.T) {
			_, err := openSwarmWorker(
				context.Background(),
				config.SwarmNodeEndpoint{Host: host},
				logger.GetLogger(),
			)
			require.Error(t, err)
		})
	}
}
