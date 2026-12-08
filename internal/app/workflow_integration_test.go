package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/moby/moby/client"
	"github.com/rivo/tview"
	"github.com/stretchr/testify/require"
	"github.com/wikczerski/whaletui/internal/config"
)

func TestDashboardWorkflowsIntegration(t *testing.T) {
	host := os.Getenv("WHALETUI_TEST_DOCKER_HOST")
	if host == "" {
		t.Skip("set WHALETUI_TEST_DOCKER_HOST to a Linux engine with alpine:3.22")
	}
	cfg := config.DefaultConfig()
	cfg.DockerHost = host
	application, err := New(cfg)
	require.NoError(t, err)
	t.Cleanup(application.Shutdown)

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	engine, err := client.New(client.WithHost(host))
	require.NoError(t, err)
	t.Cleanup(func() { _ = engine.Close() })

	run := func(ctx context.Context, args ...string) (string, error) {
		var output bytes.Buffer
		err := application.docker.RunWorkflow(ctx, args, nil, &output, &output)
		return output.String(), err
	}
	cleanup := func(args ...string) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if output, err := run(ctx, args...); err != nil {
			t.Logf("clean up %v: %s (%v)", args, output, err)
		}
	}

	name := fmt.Sprintf("whaletui-workflow-%d", time.Now().UnixNano())
	project, networkName, volumeName := name, name+"-net", name+"-data"
	directory := t.TempDir()
	composeFile := filepath.Join(directory, "compose.yaml")
	require.NoError(t, os.WriteFile(composeFile, []byte(`services:
  app:
    image: alpine:3.22
    command: ["sh", "-c", "echo compose-fixture; exec sleep 120"]
  worker:
    image: alpine:3.22
    command: ["sh", "-c", "echo worker-fixture; exec sleep 120"]
  dormant:
    image: alpine:3.22
    scale: 0
`), 0o600))
	composeArgs := []string{"compose", "-p", project, "-f", composeFile}
	defer cleanup("network", "rm", networkName)
	defer cleanup("volume", "rm", volumeName)
	defer cleanup("container", "rm", "--force", name)
	defer cleanup(append(append([]string(nil), composeArgs...), "down")...)

	output, err := run(ctx, "network", "create", networkName)
	require.NoError(t, err, output)
	output, err = run(ctx, "volume", "create", volumeName)
	require.NoError(t, err, output)

	terminal := requireComponent[*tview.Application](t, application.ui.GetApp())
	screen := tcell.NewSimulationScreen("")
	terminal.SetScreen(screen)
	screen.SetSize(160, 42)
	pages := requireComponent[*tview.Pages](t, application.ui.GetPages())
	type result struct {
		next *App
		err  error
	}
	done := make(chan result, 1)
	go func() {
		next, err := application.runSession(make(chan os.Signal))
		done <- result{next: next, err: err}
	}()
	defer terminal.Stop()
	waitForText := func(want string) {
		t.Helper()
		require.Eventually(t, func() bool {
			return strings.Contains(renderedScreen(terminal, screen), want)
		}, 12*time.Second, 30*time.Millisecond, "waiting for %q", want)
	}
	press := func(key tcell.Key) { terminal.QueueEvent(tcell.NewEventKey(key, 0, tcell.ModNone)) }
	closePage := func() {
		press(tcell.KeyEscape)
		require.Eventually(t, func() bool {
			return dashboardPageName(terminal, pages) == "main"
		}, 3*time.Second, 30*time.Millisecond)
	}

	press(tcell.KeyF2)
	waitForText("Docker workflows")
	closePage()

	typeDashboardCommand(
		terminal,
		fmt.Sprintf(
			`:create container --publish 127.0.0.1::80 --env 'MESSAGE=a b' --mount `+
				`type=volume,source=%s,target=/data --network %s --restart on-failure:2 `+
				`--memory 32m --cpus 0.5 %s alpine:3.22 sh -c 'echo log-fixture; echo `+
				`archive-fixture >/data/data.txt; exec sleep 120'`,
			volumeName,
			networkName,
			name,
		),
	)
	waitForText("Latest output")
	fixture, err := engine.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
	require.NoError(t, err)
	require.Equal(t, "created", string(fixture.Container.State.Status))
	require.Contains(t, fixture.Container.Config.Env, "MESSAGE=a b")
	require.Len(t, fixture.Container.HostConfig.PortBindings, 1)
	require.Equal(t, networkName, string(fixture.Container.HostConfig.NetworkMode))
	require.Equal(t, volumeName, fixture.Container.Mounts[0].Name)
	require.Equal(t, 2, fixture.Container.HostConfig.RestartPolicy.MaximumRetryCount)
	require.EqualValues(t, 32<<20, fixture.Container.HostConfig.Memory)
	require.EqualValues(t, 500000000, fixture.Container.HostConfig.NanoCPUs)
	closePage()

	_, err = engine.ContainerStart(ctx, fixture.Container.ID, client.ContainerStartOptions{})
	require.NoError(t, err)
	typeDashboardCommand(terminal, ":container logs --follow --since 5m "+name)
	waitForText("log-fixture")
	closePage()

	output, err = run(ctx, "network", "connect", "bridge", name)
	require.NoError(t, err, output)
	output, err = run(ctx, "network", "disconnect", "bridge", name)
	require.NoError(t, err, output)

	if os.Getenv("WHALETUI_TEST_VOLUME_ARCHIVE") != "" {
		testDashboardVolumeArchive(t, ctx, application, volumeName, directory)
	}

	typeDashboardCommand(terminal, ":compose -p "+project+" -f '"+composeFile+"' up")
	waitForText("Latest output")
	closePage()
	output, err = run(ctx, append(append([]string(nil), composeArgs...), "scale", "app=2")...)
	require.NoError(t, err, output)
	typeDashboardCommand(terminal, ":compose -p "+project+" -f '"+composeFile+"' services")
	waitForText(project + "-app-2")
	waitForText("Not created")
	press(tcell.KeyEnter)
	waitForText("compose-fixture")
	closePage()
	typeDashboardCommand(
		terminal,
		":compose -p "+project+" -f '"+composeFile+"' logs --follow --since 5m",
	)
	waitForText("compose-fixture")
	waitForText("worker-fixture")
	closePage()
	typeDashboardCommand(terminal, ":compose")
	waitForText(project)
	closePage()
	if os.Getenv("WHALETUI_TEST_IMAGE_WORKFLOW") != "" {
		testDashboardImageWorkflow(t, ctx, run, name, directory)
	}
	typeDashboardCommand(terminal, ":engine df")
	waitForText("RECLAIMABLE")
	closePage()
	typeDashboardCommand(terminal, ":engine events --since 5m")
	waitForText(name)
	closePage()
	typeDashboardCommand(terminal, ":engine prune")
	waitForText("Run system prune")
	closePage()

	if selectedContext := os.Getenv("WHALETUI_TEST_DOCKER_CONTEXT"); selectedContext != "" {
		typeDashboardCommand(terminal, ":context use "+name)
		waitForText("docker client creation failed")
		closePage()
		typeDashboardCommand(terminal, ":context")
		waitForText(selectedContext)
		closePage()
		typeDashboardCommand(terminal, ":context use "+selectedContext)
	} else {
		typeDashboardCommand(terminal, "q")
	}
	select {
	case result := <-done:
		require.NoError(t, result.err)
		if selectedContext := os.Getenv("WHALETUI_TEST_DOCKER_CONTEXT"); selectedContext != "" {
			require.NotNil(t, result.next)
			defer result.next.Shutdown()
			require.Equal(t, "Context "+selectedContext, result.next.docker.GetConnectionMethod())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("dashboard session did not finish")
	}
}

func testDashboardImageWorkflow(
	t *testing.T,
	ctx context.Context,
	run func(context.Context, ...string) (string, error),
	name, directory string,
) {
	t.Helper()
	source, tagged := name+":source", name+":tagged"
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if output, err := run(cleanup, "image", "rm", source, tagged); err != nil {
			t.Logf("clean up image fixtures: %s (%v)", output, err)
		}
	}()
	dockerfile := filepath.Join(directory, "Dockerfile")
	require.NoError(
		t,
		os.WriteFile(dockerfile, []byte("FROM scratch\nCOPY fixture.txt /fixture.txt\n"), 0o600),
	)
	require.NoError(
		t,
		os.WriteFile(filepath.Join(directory, "fixture.txt"), []byte("whaletui"), 0o600),
	)
	output, err := run(ctx, "image", "build", "--no-cache", "-t", source, directory)
	require.NoError(t, err, output)
	output, err = run(ctx, "image", "history", "--no-trunc", source)
	require.NoError(t, err, output)
	require.Contains(t, output, "fixture.txt")
	output, err = run(ctx, "image", "tag", source, tagged)
	require.NoError(t, err, output)
	archive := filepath.Join(directory, "image.tar")
	output, err = run(ctx, "image", "save", "--output", archive, tagged)
	require.NoError(t, err, output)
	output, err = run(ctx, "image", "rm", tagged)
	require.NoError(t, err, output)
	output, err = run(ctx, "image", "load", "--input", archive)
	require.NoError(t, err, output)
	require.Contains(t, output, tagged)
}

func testDashboardVolumeArchive(
	t *testing.T,
	ctx context.Context,
	app *App,
	volumeName, directory string,
) {
	t.Helper()
	archive := filepath.Join(directory, "volume.tar")
	var output bytes.Buffer
	require.NoError(
		t,
		app.docker.RunVolumeWorkflow(ctx, "browse", volumeName, "", &output),
		output.String(),
	)
	require.Contains(t, output.String(), "data.txt")
	require.NoError(
		t,
		app.docker.RunVolumeWorkflow(ctx, "backup", volumeName, archive, &output),
		output.String(),
	)
	require.FileExists(t, archive)
	require.ErrorContains(
		t,
		app.docker.RunVolumeWorkflow(ctx, "backup", volumeName, archive, io.Discard),
		"already exists",
	)
	work := []string{
		"run",
		"--rm",
		"--mount",
		"type=volume,source=" + volumeName + ",target=/data",
		"alpine:3.22",
	}
	require.NoError(
		t,
		app.docker.RunWorkflow(ctx, append(work, "rm", "/data/data.txt"), nil, &output, &output),
		output.String(),
	)
	require.NoError(
		t,
		app.docker.RunVolumeWorkflow(ctx, "restore", volumeName, archive, &output),
		output.String(),
	)
	output.Reset()
	require.NoError(
		t,
		app.docker.RunWorkflow(ctx, append(work, "cat", "/data/data.txt"), nil, &output, &output),
		output.String(),
	)
	require.Equal(t, "archive-fixture\n", output.String())
}
