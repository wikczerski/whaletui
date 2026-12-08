package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/containerd/errdefs"
	"github.com/gdamore/tcell/v2"
	"github.com/moby/moby/api/types/swarm"
	"github.com/moby/moby/client"
	"github.com/rivo/tview"
	"github.com/stretchr/testify/require"
	"github.com/wikczerski/whaletui/internal/config"
)

func TestSwarmRegistryAndPruneWorkflowsIntegration(t *testing.T) {
	host := os.Getenv("WHALETUI_TEST_DISPOSABLE_DOCKER_HOST")
	registry := os.Getenv("WHALETUI_TEST_WORKFLOW_REGISTRY")
	if host == "" || registry == "" {
		t.Skip("set WHALETUI_TEST_DISPOSABLE_DOCKER_HOST and WHALETUI_TEST_WORKFLOW_REGISTRY")
	}

	cfg := config.DefaultConfig()
	cfg.DockerHost = host
	t.Setenv("DOCKER_HOST", host)
	application, err := New(cfg)
	require.NoError(t, err)
	t.Cleanup(application.Shutdown)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	engine, err := client.New(client.FromEnv)
	require.NoError(t, err)
	t.Cleanup(func() { _ = engine.Close() })
	info, err := engine.Info(ctx, client.InfoOptions{})
	require.NoError(t, err)
	require.True(
		t,
		info.Info.Swarm.ControlAvailable,
		"the disposable engine must be a Swarm manager",
	)

	run := startWorkflowTestDashboard(t, application)
	name := fmt.Sprintf("whaletui-verify-%d", time.Now().UnixNano())
	reference := registry + "/" + name + ":fixture"
	t.Run("registry push", func(t *testing.T) {
		base, err := engine.ImageInspect(ctx, "alpine:3.22")
		require.NoError(t, err)
		run(t, ":image tag alpine:3.22 "+reference, false)
		require.Contains(t, run(t, ":image push "+reference, false), "digest: sha256:")
		_, err = engine.ImageRemove(ctx, reference, client.ImageRemoveOptions{})
		require.NoError(t, err)
		pull, err := engine.ImagePull(ctx, reference, client.ImagePullOptions{})
		require.NoError(t, err)
		_, err = io.Copy(io.Discard, pull)
		require.NoError(t, err)
		require.NoError(t, pull.Close())
		published, err := engine.ImageInspect(ctx, reference)
		require.NoError(t, err)
		require.Equal(t, base.ID, published.ID)
	})
	t.Run("Swarm services, stack, secrets and configs", func(t *testing.T) {
		verifySwarmWorkflows(t, ctx, engine, run, name, reference)
	})
	t.Run("prune", func(t *testing.T) {
		verifyPruneWorkflow(t, ctx, engine, run, name)
	})
}

type dashboardWorkflowRunner func(t *testing.T, command string, confirm bool) string

func startWorkflowTestDashboard(t *testing.T, application *App) dashboardWorkflowRunner {
	t.Helper()
	terminal := requireComponent[*tview.Application](t, application.ui.GetApp())
	screen := tcell.NewSimulationScreen("")
	terminal.SetScreen(screen)
	screen.SetSize(180, 45)
	pages := requireComponent[*tview.Pages](t, application.ui.GetPages())
	done := make(chan error, 1)
	go func() { done <- application.Run() }()
	t.Cleanup(func() {
		application.ui.RequestStop()
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(5 * time.Second):
			t.Error("dashboard did not stop")
		}
	})
	press := func(key tcell.Key) { terminal.QueueEvent(tcell.NewEventKey(key, 0, tcell.ModNone)) }
	return func(t *testing.T, command string, confirm bool) string {
		t.Helper()
		typeDashboardCommand(terminal, command)
		if confirm {
			require.Eventually(t, func() bool {
				return dashboardPageName(terminal, pages) == "confirm_modal"
			}, 5*time.Second, 25*time.Millisecond, command)
			press(tcell.KeyEnter)
		}
		var output string
		require.Eventually(t, func() bool {
			output = renderedScreen(terminal, screen)
			return strings.Contains(output, "Latest output")
		}, 25*time.Second, 50*time.Millisecond, command)
		press(tcell.KeyEscape)
		require.Eventually(t, func() bool {
			return dashboardPageName(terminal, pages) == "main"
		}, 5*time.Second, 25*time.Millisecond, command)
		require.NotContains(t, output, "Docker CLI:", command)
		return output
	}
}

func verifySwarmWorkflows(
	t *testing.T,
	ctx context.Context,
	engine *client.Client,
	run dashboardWorkflowRunner,
	name, reference string,
) {
	t.Helper()
	directory := t.TempDir()
	dataFile := filepath.Join(directory, "fixture.txt")
	require.NoError(t, os.WriteFile(dataFile, []byte("whaletui fixture\n"), 0o600))
	secretName, configName := name+"-secret", name+"-config"
	run(t, ":swarm secret create "+secretName+" '"+dataFile+"'", false)
	run(t, ":swarm config create "+configName+" '"+dataFile+"'", false)
	require.Contains(t, run(t, ":swarm secret ls", false), secretName)
	require.Contains(t, run(t, ":swarm config ls", false), configName)

	serviceCommand := "sh -c 'test -s /run/secrets/fixture && test -s /fixture.conf " +
		"&& echo files-mounted && exec sleep 120'"
	run(t, ":swarm service create --detach --name "+name+
		" --label release=initial --secret source="+secretName+",target=fixture"+
		" --config source="+configName+",target=/fixture.conf "+reference+" "+serviceCommand, false)
	service, err := engine.ServiceInspect(ctx, name, client.ServiceInspectOptions{})
	require.NoError(t, err)
	require.Len(t, service.Service.Spec.TaskTemplate.ContainerSpec.Secrets, 1)
	require.Len(t, service.Service.Spec.TaskTemplate.ContainerSpec.Configs, 1)
	waitForSwarmTask(t, ctx, engine, name)
	require.Contains(t, run(t, ":swarm service logs --raw "+name, false), "files-mounted")

	run(t, ":swarm service update --detach --label-add release=next "+name, false)
	service, err = engine.ServiceInspect(ctx, name, client.ServiceInspectOptions{})
	require.NoError(t, err)
	require.Equal(t, "next", service.Service.Spec.Labels["release"])
	run(t, ":swarm service rollback --detach "+name, true)
	service, err = engine.ServiceInspect(ctx, name, client.ServiceInspectOptions{})
	require.NoError(t, err)
	require.Equal(t, "initial", service.Service.Spec.Labels["release"])

	stack, composeFile := name+"-stack", filepath.Join(directory, "compose,fixture.yaml")
	require.NoError(
		t,
		os.WriteFile(composeFile, []byte("version: '3.8'\nservices:\n  web:\n    image: "+reference+
			"\n    command: ['sleep', '120']\n"), 0o600),
	)
	run(t, ":swarm stack deploy -c '"+composeFile+"' "+stack, false)
	require.Contains(t, run(t, ":swarm stack services "+stack, false), stack+"_web")
	waitForSwarmTask(t, ctx, engine, stack+"_web")
	run(t, ":swarm stack rm "+stack, true)
	run(t, ":swarm service rm "+name, true)
	run(t, ":swarm secret rm "+secretName, true)
	run(t, ":swarm config rm "+configName, true)
	_, err = engine.SecretInspect(ctx, secretName, client.SecretInspectOptions{})
	require.True(t, errdefs.IsNotFound(err), "%v", err)
	_, err = engine.ConfigInspect(ctx, configName, client.ConfigInspectOptions{})
	require.True(t, errdefs.IsNotFound(err), "%v", err)
}

func waitForSwarmTask(t *testing.T, ctx context.Context, engine *client.Client, service string) {
	t.Helper()
	options := client.TaskListOptions{Filters: client.Filters{}.Add("service", service)}
	require.Eventually(t, func() bool {
		current, err := engine.TaskList(ctx, options)
		return err == nil && slices.ContainsFunc(current.Items, func(task swarm.Task) bool {
			return task.Status.State == swarm.TaskStateRunning
		})
	}, 25*time.Second, 250*time.Millisecond, "waiting for a running task in %s", service)
}

func verifyPruneWorkflow(
	t *testing.T,
	ctx context.Context,
	engine *client.Client,
	run dashboardWorkflowRunner,
	name string,
) {
	t.Helper()
	label := "com.whaletui.integration"
	discard, err := engine.ContainerCreate(
		ctx,
		client.ContainerCreateOptions{Config: &container.Config{
			Image: "alpine:3.22", Labels: map[string]string{label: name},
		}, Name: name + "-discard"},
	)
	require.NoError(t, err)
	keep, err := engine.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{Image: "alpine:3.22"},
		Name:   name + "-keep",
	})
	require.NoError(t, err)
	networkOptions := client.NetworkCreateOptions{Labels: map[string]string{label: name}}
	unused, err := engine.NetworkCreate(ctx, name+"-network", networkOptions)
	require.NoError(t, err)

	run(t, ":engine prune --filter label="+label+"="+name, true)
	_, err = engine.ContainerInspect(ctx, discard.ID, client.ContainerInspectOptions{})
	require.True(t, errdefs.IsNotFound(err), "%v", err)
	_, err = engine.NetworkInspect(ctx, unused.ID, client.NetworkInspectOptions{})
	require.True(t, errdefs.IsNotFound(err), "%v", err)
	_, err = engine.ContainerInspect(ctx, keep.ID, client.ContainerInspectOptions{})
	require.NoError(t, err)
	_, err = engine.ContainerRemove(ctx, keep.ID, client.ContainerRemoveOptions{})
	require.NoError(t, err)
}
