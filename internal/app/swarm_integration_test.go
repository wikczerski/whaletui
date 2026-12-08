package app

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	dockerswarm "github.com/docker/docker/api/types/swarm"
	"github.com/docker/docker/client"
	"github.com/docker/docker/errdefs"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/stretchr/testify/require"
	"github.com/wikczerski/whaletui/internal/config"
	"github.com/wikczerski/whaletui/internal/ui/constants"
)

func TestSwarmIntegration(t *testing.T) {
	host := os.Getenv("WHALETUI_TEST_SWARM_HOST")
	if host == "" {
		t.Skip("set WHALETUI_TEST_SWARM_HOST to a disposable Swarm manager with alpine:3.22")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	engine, err := client.NewClientWithOpts(client.WithHost(host), client.WithAPIVersionNegotiation())
	require.NoError(t, err)
	t.Cleanup(func() { _ = engine.Close() })
	info, err := engine.Info(ctx)
	require.NoError(t, err)
	require.True(t, info.Swarm.ControlAvailable, "a Swarm manager is required")

	cfg := config.DefaultConfig()
	cfg.DockerHost = host
	cfg.RefreshInterval = 1
	application, err := New(cfg)
	require.NoError(t, err)
	defer application.Shutdown()
	services := application.services.SwarmServiceService
	nodes := application.services.SwarmNodeService

	listed, err := nodes.ListNodes(ctx)
	require.NoError(t, err)
	require.NotEmpty(t, listed)
	managerID := info.Swarm.NodeID
	node, err := nodes.InspectNode(ctx, managerID)
	require.NoError(t, err)
	require.Equal(t, "manager", node["Role"])
	require.Equal(t, "active", node["Availability"], "the disposable manager must start active")
	require.NoError(t, nodes.UpdateNodeAvailability(ctx, managerID, "pause"))
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		current, _, err := engine.NodeInspectWithRaw(cleanup, managerID)
		if err == nil && current.Spec.Availability != dockerswarm.NodeAvailabilityActive {
			current.Spec.Availability = dockerswarm.NodeAvailabilityActive
			err = engine.NodeUpdate(cleanup, managerID, current.Version, current.Spec)
		}
		if err != nil {
			t.Errorf("restore manager availability: %v", err)
		}
	})
	node, err = nodes.InspectNode(ctx, managerID)
	require.NoError(t, err)
	require.Equal(t, "pause", node["Availability"])
	require.NoError(t, nodes.UpdateNodeAvailability(ctx, managerID, "active"))

	name := fmt.Sprintf("whaletui-swarm-test-%d", time.Now().UnixNano())
	var replicas uint64 = 1
	fixture, err := engine.ServiceCreate(ctx, dockerswarm.ServiceSpec{
		Annotations: dockerswarm.Annotations{Name: name},
		Mode:        dockerswarm.ServiceMode{Replicated: &dockerswarm.ReplicatedService{Replicas: &replicas}},
		TaskTemplate: dockerswarm.TaskSpec{
			ContainerSpec: &dockerswarm.ContainerSpec{
				Image:   "alpine:3.22",
				Command: []string{"/bin/sh", "-c"},
				Args:    []string{"echo swarm-fixture-stdout; echo swarm-fixture-stderr >&2; exec sleep 120"},
			},
			Placement: &dockerswarm.Placement{Constraints: []string{"node.id == " + managerID}},
		},
	}, dockerswarm.ServiceCreateOptions{})
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		_ = engine.ServiceRemove(cleanup, fixture.ID)
	})
	service, err := services.InspectService(ctx, fixture.ID)
	require.NoError(t, err)
	require.Equal(t, "replicated", service["Mode"])
	require.NoError(t, services.ScaleService(ctx, fixture.ID, 2))
	require.Eventually(t, func() bool {
		items, err := services.ListServices(ctx)
		if err != nil {
			return false
		}
		for _, item := range items {
			if item.ID == fixture.ID && item.Replicas == "2/2" {
				return true
			}
		}
		return false
	}, 35*time.Second, 250*time.Millisecond)
	require.Eventually(t, func() bool {
		output, err := services.GetServiceLogs(ctx, fixture.ID)
		return err == nil && strings.Contains(output, "swarm-fixture-stdout") && strings.Contains(output, "swarm-fixture-stderr")
	}, 15*time.Second, 250*time.Millisecond)

	current, _, err := engine.ServiceInspectWithRaw(ctx, fixture.ID, dockerswarm.ServiceInspectOptions{})
	require.NoError(t, err)
	current.Spec.Labels = map[string]string{"whaletui.integration": "updated"}
	require.NoError(t, services.UpdateService(ctx, fixture.ID, current.Spec))
	service, err = services.InspectService(ctx, fixture.ID)
	require.NoError(t, err)
	require.Equal(t, current.Spec.Labels, service["Labels"])

	t.Run("dashboard service logs and scaling", func(t *testing.T) {
		dashboard := application.GetUI()
		terminal := dashboard.GetApp().(*tview.Application)
		screen := tcell.NewSimulationScreen("")
		terminal.SetScreen(screen)
		screen.SetSize(160, 42)
		done := make(chan error, 1)
		go func() { done <- application.Run() }()
		t.Cleanup(terminal.Stop)
		terminal.QueueUpdateDraw(func() { dashboard.SwitchView(constants.ViewSwarmServices) })
		require.Eventually(t, func() bool {
			return strings.Contains(renderedScreen(terminal, screen), "2/2")
		}, 5*time.Second, 30*time.Millisecond)
		terminal.QueueEvent(tcell.NewEventKey(tcell.KeyDown, 0, tcell.ModNone))
		terminal.QueueEvent(tcell.NewEventKey(tcell.KeyRune, 'l', tcell.ModNone))
		require.Eventually(t, func() bool {
			return strings.Contains(renderedScreen(terminal, screen), "swarm-fixture-stdout")
		}, 5*time.Second, 30*time.Millisecond)
		terminal.QueueEvent(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone))
		terminal.QueueEvent(tcell.NewEventKey(tcell.KeyRune, 's', tcell.ModNone))
		require.Eventually(t, func() bool {
			return strings.Contains(renderedScreen(terminal, screen), "Current Replicas: 2")
		}, 5*time.Second, 30*time.Millisecond)
		terminal.QueueEvent(tcell.NewEventKey(tcell.KeyBackspace2, 0, tcell.ModNone))
		terminal.QueueEvent(tcell.NewEventKey(tcell.KeyRune, '1', tcell.ModNone))
		terminal.QueueEvent(tcell.NewEventKey(tcell.KeyTab, 0, tcell.ModNone))
		terminal.QueueEvent(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone))
		require.Eventually(t, func() bool {
			service, _, err := engine.ServiceInspectWithRaw(ctx, fixture.ID, dockerswarm.ServiceInspectOptions{})
			return err == nil && service.Spec.Mode.Replicated != nil &&
				service.Spec.Mode.Replicated.Replicas != nil && *service.Spec.Mode.Replicated.Replicas == 1
		}, 8*time.Second, 30*time.Millisecond)
		pages := dashboard.GetPages().(*tview.Pages)
		require.Eventually(t, func() bool {
			return dashboardPageName(terminal, pages) == "main"
		}, 5*time.Second, 30*time.Millisecond)
		terminal.QueueEvent(tcell.NewEventKey(tcell.KeyRune, 'q', tcell.ModNone))
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(5 * time.Second):
			t.Fatal("dashboard did not exit after q")
		}
	})

	require.NoError(t, services.RemoveService(ctx, fixture.ID))
	_, _, err = engine.ServiceInspectWithRaw(ctx, fixture.ID, dockerswarm.ServiceInspectOptions{})
	require.True(t, errdefs.IsNotFound(err), "expected the fixture service to be gone, got %v", err)

	t.Run("remove fixture worker", func(t *testing.T) {
		workerID := os.Getenv("WHALETUI_TEST_SWARM_WORKER_ID")
		if workerID == "" {
			t.Skip("set WHALETUI_TEST_SWARM_WORKER_ID to the ID of a departed fixture worker")
		}
		worker, err := nodes.InspectNode(ctx, workerID)
		require.NoError(t, err)
		require.Equal(t, "worker", worker["Role"])
		require.Eventually(t, func() bool {
			worker, err := nodes.InspectNode(ctx, workerID)
			return err == nil && worker["Status"] == "down"
		}, 20*time.Second, 500*time.Millisecond)
		require.NoError(t, nodes.RemoveNode(ctx, workerID, false))
		_, _, err = engine.NodeInspectWithRaw(ctx, workerID)
		require.True(t, errdefs.IsNotFound(err), "expected the fixture worker to be gone, got %v", err)
	})
}
