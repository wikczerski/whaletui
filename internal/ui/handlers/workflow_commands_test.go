package handlers

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAdvancedContainerWorkflowPreservesRuntimeAndCommandArguments(t *testing.T) {
	args, err := splitResourceArgs(`-it --publish 127.0.0.1::80 --env 'MESSAGE=a b' --mount "type=bind,source=C:\Work Files,target=/data" --network frontend --restart on-failure:3 --cpus 0.5 --memory 256m demo alpine sh -c 'echo "a b"'`)
	require.NoError(t, err)
	workflow, err := advancedContainerWorkflow(args)
	require.NoError(t, err)
	require.Equal(t, []string{
		"container", "create", "-it", "--publish", "127.0.0.1::80", "--env", "MESSAGE=a b",
		"--mount", `type=bind,source=C:\Work Files,target=/data`, "--network", "frontend",
		"--restart", "on-failure:3", "--cpus", "0.5", "--memory", "256m",
		"--name=demo", "--", "alpine", "sh", "-c", `echo "a b"`,
	}, workflow.Args)
}

func TestComposeWorkflowSeparatesProjectOptionsAndActionArguments(t *testing.T) {
	args, err := splitResourceArgs(`-f 'C:\Docker Files\compose.yml' -f overrides.yml -p sandbox rebuild --scale web=3`)
	require.NoError(t, err)
	workflow, err := ParseWorkflow("compose", args)
	require.NoError(t, err)
	require.Equal(t, []string{
		"compose", `-f=C:\Docker Files\compose.yml`, "-f=overrides.yml", "-p=sandbox",
		"up", "--detach", "--build", "--scale", "web=3",
	}, workflow.Args)
	_, err = ParseWorkflow("compose", []string{"-f", "--", "down"})
	require.Error(t, err)

	workflow, err = ParseWorkflow("compose", []string{"-p", "sandbox", "down"})
	require.NoError(t, err)
	require.True(t, workflow.Confirm)
}

func TestComposeProjectCommandAndAutocomplete(t *testing.T) {
	for _, args := range [][]string{nil, {"projects"}, {"ls"}} {
		workflow, err := ParseWorkflow("compose", args)
		require.NoError(t, err)
		require.Equal(t, "compose-projects", workflow.View)
		require.Equal(t, []string{"compose", "ls", "--all", "--format", "json"}, workflow.Args)
	}
	handler := &CommandHandler{}
	require.Contains(t, handler.getAutocomplete("compose p"), "compose projects")
	require.Contains(t, handler.getAutocomplete("compose se"), "compose services")
	_, err := ParseWorkflow("compose", []string{"unknown"})
	require.ErrorContains(t, err, "unknown Compose action")
}

func TestSwarmStackWorkflowPreservesComposePathsWithCommas(t *testing.T) {
	args, err := splitResourceArgs(`stack deploy -c 'C:\Docker Files\one,two.yaml' --compose-file=override.yaml my-stack`)
	require.NoError(t, err)
	workflow, err := ParseWorkflow("swarm", args)
	require.NoError(t, err)
	require.Equal(t, []string{
		"stack", "deploy", "-c", `"C:\Docker Files\one,two.yaml"`, "--compose-file=override.yaml", "my-stack",
	}, workflow.Args)
}
