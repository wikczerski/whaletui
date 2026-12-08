package handlers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

type resourceCreator interface {
	CreateContainer(context.Context, string, string, []string) error
	CreateInteractiveContainer(context.Context, string, string, []string) error
	CreateNetwork(context.Context, string, string) error
	CreateVolume(context.Context, string, string) error
}

func (ch *CommandHandler) createResource(input string) bool {
	args, err := splitResourceArgs(input)
	if err != nil {
		ch.showCommandError(err.Error())
		return false
	}
	if len(args) > 1 && args[0] == "container" && strings.HasPrefix(args[1], "-") &&
		(args[1] != "-it" || len(args) > 2 && strings.HasPrefix(args[2], "-")) {
		workflow, err := advancedContainerWorkflow(args[1:])
		if err != nil {
			ch.showCommandError(err.Error())
			return false
		}
		return ch.runWorkflow(workflow)
	}
	if len(args) > 1 && args[0] == "network" && strings.HasPrefix(args[1], "-") {
		return ch.runWorkflow(
			cliWorkflow("network", append([]string{"create"}, args[1:]...), false),
		)
	}
	args, interactive, err := validateResourceArgs(args)
	if err != nil {
		ch.showCommandError(err.Error())
		return false
	}
	return ch.createBasicResource(args, interactive)
}

func validateResourceArgs(args []string) ([]string, bool, error) {
	interactive := len(args) >= 2 && args[0] == "container" && args[1] == "-it"
	if interactive {
		args = append(args[:1], args[2:]...)
	}
	if len(args) < 2 || args[1] == "" {
		return nil, false, errors.New("usage: create <container|volume|network> <name> [options]")
	}

	kind := args[0]
	switch kind {
	case "container":
		if len(args) < 3 || args[2] == "" {
			return nil, false, errors.New(
				"usage: create container [-it] <name> <image> [command ...]",
			)
		}
	case "volume", "network":
		if len(args) > 3 {
			return nil, false, errors.New("usage: create " + kind + " <name> [driver]")
		}
	default:
		return nil, false, errors.New("choose container, volume, or network")
	}

	return args, interactive, nil
}

func (ch *CommandHandler) createBasicResource(args []string, interactive bool) bool {
	kind, name := args[0], args[1]
	creator, ok := ch.ui.GetServices().(resourceCreator)
	if !ok {
		ch.ui.ShowError(errors.New("resource creation is unavailable"))
		return true
	}
	executor := NewOperationExecutor(ch.ui)
	executor.Execute(func() error {
		ctx, cancel := context.WithTimeout(executor.Context(), 30*time.Second)
		defer cancel()
		return createDockerResource(ctx, creator, args, interactive)
	}, func() { ch.showResourceResult(fmt.Sprintf("Created %s %s", kind, name)) })
	return true
}

func createDockerResource(
	ctx context.Context,
	creator resourceCreator,
	args []string,
	interactive bool,
) error {
	kind, name := args[0], args[1]
	if kind == "container" {
		if interactive {
			return creator.CreateInteractiveContainer(ctx, name, args[2], args[3:])
		}
		return creator.CreateContainer(ctx, name, args[2], args[3:])
	}
	driver := ""
	if len(args) == 3 {
		driver = args[2]
	}
	if kind == "volume" {
		return creator.CreateVolume(ctx, name, driver)
	}
	return creator.CreateNetwork(ctx, name, driver)
}

func (ch *CommandHandler) showResourceResult(message string) {
	if dashboard, ok := ch.ui.(interface{ RefreshCurrentTable() }); ok {
		dashboard.RefreshCurrentTable()
	}
	ch.ui.ShowInfo(message)
}

// splitResourceArgs handles quotes and escapes without invoking a shell or interpolating text.
func splitResourceArgs(input string) ([]string, error) {
	var (
		args             []string
		word             strings.Builder
		quote            rune
		escaped, started bool
	)
	characters := []rune(input)
	for index, character := range characters {
		switch {
		case escaped:
			word.WriteRune(character)
			escaped = false
		case character == '\\' && quote != '\'' && index+1 < len(characters) &&
			(strings.ContainsRune("\\'\"", characters[index+1]) || quote == 0 && unicode.IsSpace(characters[index+1])):
			escaped, started = true, true
		case quote != 0:
			if character == quote {
				quote = 0
			} else {
				word.WriteRune(character)
			}
		case character == '\'' || character == '"':
			quote, started = character, true
		case unicode.IsSpace(character):
			if started {
				args = append(args, word.String())
				word.Reset()
				started = false
			}
		default:
			word.WriteRune(character)
			started = true
		}
	}
	return finishResourceArgs(args, word.String(), quote, started)
}

func finishResourceArgs(args []string, word string, quote rune, started bool) ([]string, error) {
	if quote != 0 {
		return nil, errors.New("unfinished quote in command")
	}
	if started {
		args = append(args, word)
	}
	return args, nil
}
