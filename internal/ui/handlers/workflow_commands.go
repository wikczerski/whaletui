package handlers

import (
	"fmt"
	"strings"
)

// Workflow describes an action launched from command mode or a Docker table.
type Workflow struct {
	Title        string
	Args         []string
	View         string
	Confirm      bool
	Compose      []string
	VolumeAction string
	Volume       string
	File         string
	Context      string
}

type workflowDashboard interface {
	OpenWorkflow(Workflow)
}

func (ch *CommandHandler) runWorkflow(workflow Workflow) bool {
	dashboard, ok := ch.ui.(workflowDashboard)
	if !ok {
		ch.showCommandError("Docker workflows are unavailable")
		return false
	}
	// Close command mode before opening a page that owns keyboard focus.
	ch.Exit()
	dashboard.OpenWorkflow(workflow)
	return true
}

func (ch *CommandHandler) workflowCommand(group, input string) bool {
	args, err := splitResourceArgs(input)
	if err != nil {
		ch.showCommandError(err.Error())
		return false
	}
	workflow, err := ParseWorkflow(group, args)
	if err != nil {
		ch.showCommandError(err.Error())
		return false
	}
	return ch.runWorkflow(workflow)
}

// ParseWorkflow maps dashboard action names to Docker subcommands.
func ParseWorkflow(group string, args []string) (Workflow, error) {
	switch group {
	case "docker":
		if len(args) == 0 {
			return Workflow{Title: "Docker workflows", View: "help"}, nil
		}
	case "context":
		switch {
		case len(args) == 0 || len(args) == 1 && (args[0] == "list" || args[0] == "ls"):
			return Workflow{Title: "Docker contexts", View: "contexts"}, nil
		case len(args) == 2 && args[0] == "use" && args[1] != "":
			return Workflow{Title: "Switching Docker context", Context: args[1]}, nil
		}
	case "compose":
		return parseComposeWorkflow(args)
	case "container":
		if len(args) > 0 && (args[0] == "create" || args[0] == "logs") {
			return cliWorkflow("container", args, false), nil
		}
	case "network":
		if len(args) > 0 {
			switch args[0] {
			case "create", "connect", "disconnect":
				return cliWorkflow("network", args, args[0] == "disconnect"), nil
			}
		}
	default:
		return parseEngineWorkflow(group, args)
	}
	return Workflow{}, fmt.Errorf("unknown or incomplete %s action (see :docker)", group)
}

func parseEngineWorkflow(group string, args []string) (Workflow, error) {
	switch group {
	case "volume":
		if len(args) == 2 && args[0] == "browse" && args[1] != "" {
			return Workflow{Title: "Volume files", VolumeAction: args[0], Volume: args[1]}, nil
		}
		if len(args) == 3 && (args[0] == "backup" || args[0] == "restore") && args[1] != "" &&
			args[2] != "" {
			return Workflow{
				Title: "Volume " + args[0], VolumeAction: args[0],
				Volume: args[1], File: args[2], Confirm: args[0] == "restore",
			}, nil
		}
	case "image":
		if len(args) > 0 {
			switch args[0] {
			case "build", "tag", "push", "history", "save", "load":
				return cliWorkflow("image", args, false), nil
			}
		}
	case "engine":
		if len(args) > 0 {
			switch args[0] {
			case "events":
				return Workflow{Title: "Docker events", Args: args}, nil
			case "df":
				return cliWorkflow("system", args, false), nil
			case "prune":
				return cliWorkflow(
					"system",
					append([]string{"prune", "--force"}, args[1:]...),
					true,
				), nil
			}
		}
	case "swarm":
		if len(args) >= 2 && isSwarmWorkflow(args[0], args[1]) {
			if args[0] == "stack" && args[1] == "deploy" {
				args = encodeStackFiles(args)
			}
			return cliWorkflow(args[0], args[1:], args[1] == "rm" || args[1] == "rollback"), nil
		}
	}
	return Workflow{}, fmt.Errorf("unknown or incomplete %s action (see :docker)", group)
}

// Docker stack deploy treats each compose-file value as a CSV record. Preserve
// the filename the user supplied and let repeated flags specify multiple files.
func encodeStackFiles(args []string) []string {
	encoded := append([]string(nil), args...)
	for index := 2; index < len(encoded); index++ {
		arg := encoded[index]
		if arg == "--" {
			break
		}
		flag, value, inline := strings.Cut(arg, "=")
		switch {
		case (flag == "-c" || flag == "--compose-file") && inline:
			encoded[index] = flag + "=" + quoteStackFile(value)
		case (flag == "-c" || flag == "--compose-file") && index+1 < len(encoded):
			index++
			encoded[index] = quoteStackFile(encoded[index])
		case strings.HasPrefix(arg, "-c"):
			encoded[index] = "-c" + quoteStackFile(strings.TrimPrefix(arg, "-c"))
		}
	}
	return encoded
}

func quoteStackFile(path string) string {
	if strings.ContainsAny(path, ",\"\r\n") || strings.TrimSpace(path) != path {
		return "\"" + strings.ReplaceAll(path, "\"", "\"\"") + "\""
	}
	return path
}

func cliWorkflow(group string, args []string, confirm bool) Workflow {
	return Workflow{
		Title:   group + " " + args[0],
		Args:    append([]string{group}, args...),
		Confirm: confirm,
	}
}

func isSwarmWorkflow(resource, action string) bool {
	switch resource {
	case "service":
		switch action {
		case "ls", "inspect", "create", "update", "rollback", "logs", "rm":
			return true
		}
	case "stack":
		switch action {
		case "ls", "services", "ps", "deploy", "rm":
			return true
		}
	case "secret", "config":
		switch action {
		case "ls", "inspect", "create", "rm":
			return true
		}
	}
	return false
}

func parseComposeWorkflow(args []string) (Workflow, error) {
	prefix, rest, err := composeOptions(args)
	if err != nil {
		return Workflow{}, err
	}
	if len(rest) == 0 || len(rest) == 1 && (rest[0] == "projects" || rest[0] == "ls") {
		return Workflow{
			Title: "Compose projects", View: "compose-projects",
			Args: []string{"compose", "ls", "--all", "--format", "json"},
		}, nil
	}
	return composeAction(prefix, rest[0], rest[1:])
}

func composeAction(prefix []string, action string, options []string) (Workflow, error) {
	command := append([]string{"compose"}, prefix...)
	workflow := Workflow{Title: "Compose " + action, Compose: prefix}
	switch action {
	case "services", "ps":
		if len(options) != 0 {
			return Workflow{}, fmt.Errorf("place Compose project options before %s", action)
		}
		workflow.View = "compose-services"
		workflow.Args = append(command, "ps", "--all", "--format", "json")
	case "up", "rebuild":
		command = append(command, "up", "--detach")
		if action == "rebuild" {
			command = append(command, "--build")
		}
		workflow.Args = append(command, options...)
	case "down", "build", "scale", "logs":
		workflow.Args = append(append(command, action), options...)
		workflow.Confirm = action == "down"
	default:
		return Workflow{}, fmt.Errorf("unknown Compose action %q (see :docker)", action)
	}
	return workflow, nil
}

func composeOptions(args []string) (prefix, rest []string, err error) {
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		key, value, inline := strings.Cut(args[0], "=")
		switch key {
		case "-p",
			"--project-name",
			"-f",
			"--file",
			"--project-directory",
			"--env-file",
			"--profile":
		default:
			return nil, nil, fmt.Errorf("unknown Compose project option %q", key)
		}
		args = args[1:]
		if !inline {
			if len(args) == 0 || strings.HasPrefix(args[0], "-") {
				return nil, nil, fmt.Errorf("%s requires a value", key)
			}
			value, args = args[0], args[1:]
		}
		if value == "" || value == "-" {
			return nil, nil, fmt.Errorf("%s requires a named project or file", key)
		}
		prefix = append(prefix, key+"="+value)
	}
	return prefix, args, nil
}

func advancedContainerWorkflow(args []string) (Workflow, error) {
	options := make([]string, 0, len(args))
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		flag, _, inline := strings.Cut(args[0], "=")
		if flag == "--" {
			args = args[1:]
			break
		}
		options, args = append(options, args[0]), args[1:]
		needsValue, err := containerCreateFlag(flag)
		if err != nil {
			return Workflow{}, err
		}
		if needsValue && !inline {
			if len(args) == 0 || strings.HasPrefix(args[0], "--") {
				return Workflow{}, fmt.Errorf("%s requires a value", flag)
			}
			options, args = append(options, args[0]), args[1:]
		}
	}
	if len(args) < 2 || args[0] == "" || args[1] == "" {
		return Workflow{}, fmt.Errorf(
			"usage: create container [options] <name> <image> [command ...]",
		)
	}
	command := append([]string{"container", "create"}, options...)
	command = append(command, "--name="+args[0], "--")
	return Workflow{Title: "Create container", Args: append(command, args[1:]...)}, nil
}

func containerCreateFlag(flag string) (bool, error) {
	switch flag {
	case "-it",
		"-i",
		"-t",
		"--interactive",
		"--tty",
		"-P",
		"--publish-all",
		"--init",
		"--read-only":
		return false, nil
	case "-p", "--publish", "-e", "--env", "--env-file", "-v", "--volume", "--mount",
		"--network", "--restart", "--memory", "-m", "--memory-swap", "--memory-reservation",
		"--cpus", "--cpu-shares", "--cpuset-cpus", "--pids-limit", "--entrypoint", "--user",
		"--workdir", "-w", "--label", "-l", "--platform", "--pull":
		return true, nil
	default:
		return false, fmt.Errorf(
			"unknown create option %q (see :container create --help)",
			flag,
		)
	}
}
