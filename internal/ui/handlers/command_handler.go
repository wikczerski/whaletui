package handlers

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/wikczerski/whaletui/internal/config"
	"github.com/wikczerski/whaletui/internal/ui/constants"
	"github.com/wikczerski/whaletui/internal/ui/interfaces"
	"github.com/wikczerski/whaletui/internal/ui/readtask"
)

// CommandHandler manages command mode functionality
type CommandHandler struct {
	*BaseInputHandler
	errorTimer   *time.Timer
	messageIndex uint64
}

// NewCommandHandler creates a new command handler
func NewCommandHandler(ui interfaces.UIInterface) *CommandHandler {
	return &CommandHandler{
		BaseInputHandler: NewBaseInputHandler(ui),
	}
}

// CreateCommandInput creates and configures the command input field
func (ch *CommandHandler) CreateCommandInput() *tview.InputField {
	ch.commandInput = tview.NewInputField()
	ch.configureCommandInput()
	ch.hideCommandInput()
	ch.SetInput(ch.commandInput)
	return ch.commandInput
}

// Enter activates command mode
func (ch *CommandHandler) Enter() {
	ch.SetActive(true)
	ch.showCommandInput()
	ch.ShowInput()
}

// EnterWithText opens command mode with the cursor after the supplied text.
func (ch *CommandHandler) EnterWithText(text string) {
	ch.Enter()
	ch.commandInput.SetText(text)
}

// Exit deactivates command mode
func (ch *CommandHandler) Exit() {
	ch.SetActive(false)
	ch.clearError()
	ch.cleanupCommandInput()
	ch.restoreFocus()
}

// HandleInput processes command input
func (ch *CommandHandler) HandleInput(key tcell.Key) {
	switch key {
	case tcell.KeyEnter:
		command := ch.commandInput.GetText()
		if ch.processCommand(command) && ch.IsActive() {
			ch.Exit()
		}
		// If processCommand returns false, don't exit - let the error message show
	case tcell.KeyEscape:
		// In command mode, Escape exits
		ch.Exit()
	case tcell.KeyRune:
		// User is typing - clear any error message
		if ch.errorTimer != nil {
			ch.clearError()
		}
	}
}

// configureCommandInput sets up the command input styling and behavior
func (ch *CommandHandler) configureCommandInput() {
	themeManager := ch.ui.GetThemeManager()
	ch.setupBasicStyling(themeManager)
	ch.setupAdvancedStyling(themeManager)
	ch.setupBehavior()
}

// setupBasicStyling sets up the basic styling for the command input
func (ch *CommandHandler) setupBasicStyling(themeManager *config.ThemeManager) {
	ch.commandInput.SetLabel(": ")
	ch.commandInput.SetTitle(" Command Mode ")
	ch.commandInput.SetLabelColor(themeManager.GetCommandModeLabelColor())
	ch.commandInput.SetFieldTextColor(themeManager.GetCommandModeTextColor())
	ch.commandInput.SetBorder(true)
	ch.commandInput.SetBorderColor(themeManager.GetCommandModeBorderColor())
}

// setupAdvancedStyling sets up the advanced styling for the command input
func (ch *CommandHandler) setupAdvancedStyling(themeManager *config.ThemeManager) {
	ch.commandInput.SetTitle(" Command Mode ")
	placeholder := "Type a view name, compose for projects, or docker for workflows"
	ch.commandInput.SetPlaceholder(placeholder)
	ch.commandInput.SetTitleColor(themeManager.GetCommandModeTitleColor())
	ch.commandInput.SetBackgroundColor(themeManager.GetCommandModeBackgroundColor())
	ch.commandInput.SetPlaceholderTextColor(themeManager.GetCommandModePlaceholderColor())
}

// setupBehavior sets up the behavior for the command input
func (ch *CommandHandler) setupBehavior() {
	ch.commandInput.SetDoneFunc(ch.HandleInput)
	ch.commandInput.SetAutocompleteFunc(ch.getAutocomplete)
	ch.commandInput.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if ch.errorTimer != nil {
			switch event.Key() {
			case tcell.KeyRune, tcell.KeyBackspace, tcell.KeyBackspace2, tcell.KeyDelete:
				ch.clearError()
			}
		}
		return event
	})
}

// hideCommandInput makes the command input completely invisible
func (ch *CommandHandler) hideCommandInput() {
	if ch.commandInput == nil {
		return
	}

	ch.commandInput.SetBorder(false)
	ch.commandInput.SetBackgroundColor(constants.UIInvisibleColor)
	ch.commandInput.SetFieldTextColor(constants.UIInvisibleColor)
	ch.commandInput.SetLabelColor(constants.UIInvisibleColor)
	ch.commandInput.SetPlaceholderTextColor(constants.UIInvisibleColor)
}

// showCommandInput makes the command input visible with proper styling
func (ch *CommandHandler) showCommandInput() {
	if ch.commandInput == nil {
		return
	}

	// Get theme manager for styling
	themeManager := ch.ui.GetThemeManager()

	ch.commandInput.SetBorder(true)
	ch.commandInput.SetLabelColor(themeManager.GetCommandModeLabelColor())
	ch.commandInput.SetFieldTextColor(themeManager.GetCommandModeTextColor())
	ch.commandInput.SetPlaceholderTextColor(themeManager.GetCommandModePlaceholderColor())
}

// processCommand executes the given command
// Returns true if the command was successfully processed and the input should close
func (ch *CommandHandler) processCommand(command string) bool {
	if ch.isEmptyCommand(command) {
		return false
	}

	return ch.processCommandTypes(command)
}

// isEmptyCommand checks if the command is empty
func (ch *CommandHandler) isEmptyCommand(command string) bool {
	if strings.TrimSpace(command) == "" {
		ch.commandInput.SetText("")
		return true
	}
	return false
}

// processCommandTypes processes different types of commands
func (ch *CommandHandler) processCommandTypes(command string) bool {
	command = strings.TrimSpace(command)
	name, arguments, _ := strings.Cut(command, " ")
	switch name {
	case "pull":
		return ch.pullImage(strings.TrimSpace(arguments))
	case "create":
		return ch.createResource(arguments)
	case "swarm":
		if strings.TrimSpace(arguments) == "" {
			return ch.handleViewSwitchCommand("services")
		}
		return ch.workflowCommand(name, arguments)
	case "docker", "container", "compose", "network", "volume", "image", "engine", "context":
		return ch.workflowCommand(name, arguments)
	}
	if ch.handleViewSwitchCommand(command) {
		return true
	}

	if ch.handleSystemCommand(command) {
		return true
	}

	ch.handleUnknownCommand(command)
	return false
}

func (ch *CommandHandler) pullImage(input string) bool {
	args := strings.Fields(input)
	anonymous := len(args) > 0 && args[0] == "--anonymous"
	if anonymous {
		args = args[1:]
	}
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		ch.showCommandError("Usage: pull [--anonymous] <image[:tag]>")
		return false
	}
	services := ch.ui.GetServices()
	if services == nil {
		ch.ui.ShowError(errors.New("image pull service not available"))
		return true
	}
	pull := imagePullFunc(services.GetImageService(), anonymous)
	if pull == nil {
		ch.ui.ShowError(errors.New("image pull service not available"))
		return true
	}
	reference := args[0]
	executor := NewOperationExecutor(ch.ui)
	executor.Execute(func() error {
		ctx, cancel := context.WithTimeout(executor.Context(), 30*time.Minute)
		defer cancel()
		return pull(ctx, reference)
	}, func() { ch.showResourceResult("Pulled " + reference) })
	return true
}

func imagePullFunc(service interfaces.ImageService, anonymous bool) func(context.Context, string) error {
	if anonymous {
		if puller, ok := service.(interface {
			PullImageAnonymous(context.Context, string) error
		}); ok {
			return puller.PullImageAnonymous
		}
		return nil
	}
	if puller, ok := service.(interface {
		PullImage(context.Context, string) error
	}); ok {
		return puller.PullImage
	}
	return nil
}

// handleViewSwitchCommand handles view switching commands
func (ch *CommandHandler) handleViewSwitchCommand(command string) bool {
	viewMappings := ch.getViewMappings()

	if viewName, exists := viewMappings[command]; exists {
		ch.ui.SwitchView(viewName)
		ch.Exit()
		return true
	}
	return false
}

// getViewMappings returns the mapping of command aliases to view names
func (ch *CommandHandler) getViewMappings() map[string]string {
	return map[string]string{
		"containers": constants.ViewContainers,
		"images":     constants.ViewImages,
		"volumes":    constants.ViewVolumes,
		"networks":   constants.ViewNetworks,
		"services":   constants.ViewSwarmServices,
		"nodes":      constants.ViewSwarmNodes,
	}
}

// handleSystemCommand handles system-level commands
func (ch *CommandHandler) handleSystemCommand(command string) bool {
	switch command {
	case "quit", "q", "exit":
		ch.handleQuitCommand()
		return true
	case "reload", "r":
		ch.handleReloadThemeCommand()
		return true
	}
	return false
}

// handleQuitCommand handles the quit command by sending shutdown signal
func (ch *CommandHandler) handleQuitCommand() {
	shutdownChan := ch.ui.GetShutdownChan()
	select {
	case shutdownChan <- struct{}{}:
	default:
	}
	ch.Exit()
}

// handleReloadThemeCommand handles the reload theme command
func (ch *CommandHandler) handleReloadThemeCommand() {
	err := ch.ui.ReloadTheme()
	if err != nil {
		ch.showCommandError("Failed to reload theme: " + err.Error())
		return
	}

	ch.showCommandSuccess("Theme reloaded successfully")
	ch.Exit()
}

// handleUnknownCommand handles unknown commands by showing an error message in the command input
func (ch *CommandHandler) handleUnknownCommand(_ string) {
	ch.showCommandError("Wrong command")
	// Don't exit automatically - let the user see the error and continue typing
	// The error message will disappear after 3 seconds
}

// showCommandError displays an error message in the command input with red text
func (ch *CommandHandler) showCommandError(message string) {
	ch.showCommandMessage(message, tcell.ColorRed, 3*time.Second)
}

// showCommandSuccess displays a success message in the command input with green text
func (ch *CommandHandler) showCommandSuccess(message string) {
	ch.showCommandMessage(message, tcell.ColorGreen, 2*time.Second)
}

func (ch *CommandHandler) showCommandMessage(message string, color tcell.Color, duration time.Duration) {
	if ch.commandInput == nil {
		return
	}
	if ch.errorTimer != nil {
		ch.errorTimer.Stop()
	}
	originalTextColor := ch.ui.GetThemeManager().GetCommandModeTextColor()
	ch.messageIndex++
	index := ch.messageIndex
	ch.commandInput.SetText(message)
	ch.commandInput.SetFieldTextColor(color)
	ch.errorTimer = time.AfterFunc(duration, func() {
		if dispatcher, ok := ch.ui.(readtask.Dispatcher); ok {
			dispatcher.QueueReadResult(func() {
				if ch.isActive && ch.messageIndex == index {
					ch.commandInput.SetText("")
					ch.commandInput.SetFieldTextColor(originalTextColor)
					ch.errorTimer = nil
				}
			})
		}
	})
}

// clearError clears any displayed error message immediately
func (ch *CommandHandler) clearError() {
	ch.messageIndex++
	if ch.errorTimer != nil {
		ch.errorTimer.Stop()
		ch.errorTimer = nil
	}

	if ch.commandInput != nil && ch.isActive {
		themeManager := ch.ui.GetThemeManager()
		ch.commandInput.SetText("")
		ch.commandInput.SetFieldTextColor(themeManager.GetCommandModeTextColor())
	}
}

// getAutocomplete provides command autocomplete suggestions
func (ch *CommandHandler) getAutocomplete(currentText string) []string {
	suggestions := []string{
		"containers", "images", "volumes", "networks",
		"services", "nodes",
		"quit", "q", "exit", "reload", "r",
		"create", "create container", "create volume", "create network", "pull",
		"docker", "container", "compose", "swarm", "network", "volume", "image", "engine", "context",
	}

	if strings.HasPrefix(strings.ToLower(currentText), "compose ") {
		suggestions = []string{
			"compose projects", "compose services", "compose up", "compose down",
			"compose rebuild", "compose scale", "compose logs",
		}
	}

	var matches []string
	for _, suggestion := range suggestions {
		if strings.HasPrefix(strings.ToLower(suggestion), strings.ToLower(currentText)) {
			matches = append(matches, suggestion)
		}
	}
	if len(matches) == 1 && strings.EqualFold(matches[0], currentText) {
		return nil
	}
	return matches
}

// cleanupCommandInput cleans up the command input widget
func (ch *CommandHandler) cleanupCommandInput() {
	if ch.commandInput == nil {
		return
	}

	ch.hideCommandInput()
	mainFlex, ok := ch.ui.GetMainFlex().(*tview.Flex)
	if !ok {
		return
	}
	mainFlex.RemoveItem(ch.commandInput)
	ch.commandInput.SetText("")
}

// restoreFocus restores focus to the main view
func (ch *CommandHandler) restoreFocus() {
	if viewContainer := ch.ui.GetViewContainer(); viewContainer != nil {
		if vc, ok := viewContainer.(*tview.Flex); ok {
			app, ok := ch.ui.GetApp().(*tview.Application)
			if !ok {
				return
			}
			app.SetFocus(vc)
		}
	}
}
