package services

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/api/types/system"
	"github.com/moby/moby/client"
	"github.com/stretchr/testify/require"
)

func TestListSwarmServiceTasksResolvesExactContainer(t *testing.T) {
	const serviceID = "web-service"
	created := time.Now()
	makeTask := func(id, containerID, nodeID string, slot int, timestamp time.Time) swarm.Task {
		item := swarm.Task{
			ID: id, ServiceID: serviceID, NodeID: nodeID, Slot: slot,
			Meta: swarm.Meta{CreatedAt: timestamp},
			Spec: swarm.TaskSpec{ContainerSpec: &swarm.ContainerSpec{Image: "alpine:3.22"}},
		}
		if containerID != "" {
			item.Status.ContainerStatus = &swarm.ContainerStatus{ContainerID: containerID}
		}
		return item
	}
	managerTask := makeTask("manager-task", "manager-container-full-id", "manager", 1, created)
	workerTask := makeTask("worker-task", "worker-container-full-id", "worker", 2, created)
	oldTask := makeTask("old-task", "missing-container", "manager", 1, created.Add(-time.Hour))
	oldTask.Status.State = swarm.TaskStateFailed
	oldTask.Status.ContainerStatus.ExitCode = 17
	pending := makeTask("pending-task", "", "", 3, created)
	otherServiceTask := makeTask("other-service-task", "", "", 4, created)
	otherServiceTask.ServiceID = "other-service"
	makeSummary := func(task swarm.Task, id, name string) container.Summary {
		return container.Summary{
			ID: id, Names: []string{name},
			Labels: map[string]string{swarmTaskLabel: task.ID, swarmServiceLabel: task.ServiceID},
		}
	}
	service := newSwarmTasksTestService(t, func(request *http.Request) (*http.Response, error) {
		require.Equal(t, http.MethodGet, request.Method)
		switch request.URL.Path {
		case "/v1.51/tasks":
			require.Equal(t, []string{serviceID}, swarmRequestFilter(t, request, "service"))
			return swarmJSONResponse(
				t,
				[]swarm.Task{pending, oldTask, workerTask, managerTask, otherServiceTask},
			), nil
		case "/v1.51/nodes":
			require.ElementsMatch(
				t,
				[]string{"manager", "worker"},
				swarmRequestFilter(t, request, "id"),
			)
			return swarmJSONResponse(t, []swarm.Node{
				{ID: "manager", Description: swarm.NodeDescription{Hostname: "manager-host"}},
				{
					ID: "worker", Description: swarm.NodeDescription{Hostname: "worker-host"},
					Status: swarm.NodeStatus{Addr: "192.0.2.10"},
				},
			}), nil
		case "/v1.51/info":
			return swarmJSONResponse(t, system.Info{Swarm: swarm.Info{NodeID: "manager"}}), nil
		case "/v1.51/containers/json":
			require.Equal(
				t,
				[]string{swarmServiceLabel + "=" + serviceID},
				swarmRequestFilter(t, request, "label"),
			)
			require.Equal(t, "1", request.URL.Query().Get("all"))
			return swarmJSONResponse(t, []container.Summary{
				makeSummary(managerTask, "manager-container-full-id", "/web.1"),
				makeSummary(oldTask, "different-container", "/web.1.replacement"),
				makeSummary(workerTask, "worker-container-full-id", "/web.2"),
			}), nil
		default:
			return nil, fmt.Errorf("unexpected request %s", request.URL)
		}
	})

	tasks, err := service.ListSwarmServiceTasks(context.Background(), serviceID)
	require.NoError(t, err)
	require.Len(t, tasks, 4)
	require.Equal(t, managerTask.ID, tasks[0].ID)
	require.Equal(t, "manager-container-full-id", tasks[0].ContainerID)
	require.Equal(t, "web.1", tasks[0].ContainerName)
	require.True(t, tasks[0].OnConnectedEngine)
	require.True(t, tasks[0].OnConnectedNode)
	require.Nil(t, tasks[0].ExitCode)
	require.Equal(t, oldTask.ID, tasks[1].ID)
	require.False(t, tasks[1].OnConnectedEngine)
	require.True(t, tasks[1].OnConnectedNode)
	require.Equal(t, "failed", tasks[1].State)
	require.NotNil(t, tasks[1].ExitCode)
	require.Equal(t, 17, *tasks[1].ExitCode)
	require.Equal(t, workerTask.ID, tasks[2].ID)
	require.Equal(t, "worker-host", tasks[2].NodeName)
	require.Equal(t, "192.0.2.10", tasks[2].NodeAddress)
	require.False(t, tasks[2].OnConnectedEngine)
	require.False(t, tasks[2].OnConnectedNode)
	require.Equal(t, pending.ID, tasks[3].ID)
	require.Empty(t, tasks[3].ContainerID)
}

func TestInspectSwarmTaskDoesNotResolveReplacement(t *testing.T) {
	service := newSwarmTasksTestService(t, func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/v1.51/tasks/selected-task":
			return swarmJSONResponse(t, swarm.Task{
				ID:        "selected-task",
				ServiceID: "service",
				NodeID:    "manager",
				Status: swarm.TaskStatus{
					ContainerStatus: &swarm.ContainerStatus{ContainerID: "old-container"},
				},
			}), nil
		case "/v1.51/nodes/manager":
			return swarmJSONResponse(t, swarm.Node{ID: "manager"}), nil
		case "/v1.51/info":
			return swarmJSONResponse(t, system.Info{Swarm: swarm.Info{NodeID: "manager"}}), nil
		case "/v1.51/containers/old-container/json":
			return swarmJSONResponse(t, map[string]any{
				"Id": "replacement-container", "Name": "/replacement",
				"Config": map[string]any{"Labels": map[string]string{
					swarmTaskLabel: "selected-task", swarmServiceLabel: "service",
				}},
			}), nil
		default:
			return nil, fmt.Errorf("unexpected request %s", request.URL)
		}
	})

	task, err := service.InspectSwarmTask(context.Background(), "selected-task")
	require.NoError(t, err)
	require.Equal(t, "old-container", task.ContainerID)
	require.True(t, task.OnConnectedNode)
	require.False(t, task.OnConnectedEngine)
	require.Empty(t, task.ContainerName)
}

func TestGetSwarmTaskLogsDecodesTerminalModes(t *testing.T) {
	for _, tty := range []bool{false, true} {
		t.Run(fmt.Sprint(tty), func(t *testing.T) {
			const expected = "worker output\nworker error\n"
			service := newSwarmTasksTestService(
				t,
				func(request *http.Request) (*http.Response, error) {
					switch request.URL.Path {
					case "/v1.51/tasks/worker-task":
						return swarmJSONResponse(t, swarm.Task{
							ID:   "worker-task",
							Spec: swarm.TaskSpec{ContainerSpec: &swarm.ContainerSpec{TTY: tty}},
						}), nil
					case "/v1.51/tasks/worker-task/logs":
						require.Equal(t, "100", request.URL.Query().Get("tail"))
						require.Equal(t, "1", request.URL.Query().Get("stdout"))
						require.Equal(t, "1", request.URL.Query().Get("stderr"))
						require.Equal(t, "1", request.URL.Query().Get("timestamps"))
						if tty {
							return swarmTestResponse(strings.NewReader(expected)), nil
						}
						var wire bytes.Buffer
						writeDockerStreamFrame(&wire, stdcopy.Stdout, "worker output\n")
						writeDockerStreamFrame(&wire, stdcopy.Stderr, "worker error\n")
						return swarmTestResponse(&wire), nil
					default:
						return nil, fmt.Errorf("unexpected request %s", request.URL)
					}
				},
			)

			output, err := service.GetSwarmTaskLogs(context.Background(), "worker-task")
			require.NoError(t, err)
			require.Equal(t, expected, output)
		})
	}
}

type swarmTasksTransport func(*http.Request) (*http.Response, error)

func (transport swarmTasksTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func newSwarmTasksTestService(t *testing.T, transport swarmTasksTransport) *SwarmService {
	t.Helper()
	engine, err := client.New(
		client.WithHost("tcp://fixture:2375"),
		client.WithAPIVersion("1.51"),
		client.WithHTTPClient(&http.Client{Transport: transport}),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = engine.Close() })
	return NewSwarmService(engine, slog.Default())
}

func swarmRequestFilter(t *testing.T, request *http.Request, name string) []string {
	t.Helper()
	var filters client.Filters
	require.NoError(t, json.Unmarshal([]byte(request.URL.Query().Get("filters")), &filters))
	return slices.Collect(maps.Keys(filters[name]))
}

func swarmJSONResponse(t *testing.T, data any) *http.Response {
	t.Helper()
	payload, err := json.Marshal(data)
	require.NoError(t, err)
	response := swarmTestResponse(bytes.NewReader(payload))
	response.Header.Set("Content-Type", "application/json")
	return response
}

func swarmTestResponse(data io.Reader) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(data),
	}
}
