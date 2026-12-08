// Package logs provides log viewing and management functionality for WhaleTUI.
package logs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/wikczerski/whaletui/internal/config"
	"github.com/wikczerski/whaletui/internal/ui/builders"
	"github.com/wikczerski/whaletui/internal/ui/constants"
	"github.com/wikczerski/whaletui/internal/ui/interfaces"
	"github.com/wikczerski/whaletui/internal/ui/readtask"
)

// View represents a view for displaying logs from any Docker resource
type View struct {
	ui           interfaces.UIInterface
	view         *tview.Flex
	logsText     *tview.TextView
	themeManager *config.ThemeManager
	ResourceType string
	ResourceID   string
	ResourceName string
	output       string
	query        string
	following    bool
	wrapped      bool
	logRead      readtask.Task[string]
}

// NewView creates a new logs view for any resource type
func NewView(ui interfaces.UIInterface, resourceType, resourceID, resourceName string) *View {
	lv := &View{
		ResourceType: resourceType,
		ResourceID:   resourceID,
		ResourceName: resourceName,
		ui:           ui,
		themeManager: ui.GetThemeManager(),
	}
	lv.createView()
	return lv
}

// GetView returns the logs view primitive
func (lv *View) GetView() tview.Primitive {
	return lv.view
}

// LoadLogs loads logs from the specified Docker resource
func (lv *View) LoadLogs() {
	lv.logRead.Start(lv.ui, 5*time.Second, lv.getResourceLogs, lv.applyLogs)
}

func (lv *View) applyLogs(logs string, err error) {
	if err != nil {
		lv.logsText.SetText(fmt.Sprintf("Error loading logs: %v", err))
		return
	}

	if lv.output != logs {
		lv.output = logs
		lv.renderLogs()
	} else if lv.logsText.GetText(false) == "Loading logs..." || strings.HasPrefix(lv.logsText.GetText(false), "Error loading logs:") {
		lv.renderLogs()
	}
}

// Refresh reloads the log tail when following is enabled.
func (lv *View) Refresh() {
	if lv.following && !lv.logRead.Pending() {
		lv.LoadLogs()
	}
}

// CancelRead stops work when a log view is closed or cleared.
func (lv *View) CancelRead() { lv.logRead.Cancel() }

// Search filters the displayed log tail by a case-insensitive substring.
func (lv *View) Search(query string) {
	lv.query = query
	lv.renderLogs()
}

// GetSearchTerm returns the active filter for this log view.
func (lv *View) GetSearchTerm() string { return lv.query }

func (lv *View) renderLogs() {
	text := lv.output
	if query := strings.ToLower(lv.query); query != "" {
		var lines []string
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(strings.ToLower(line), query) {
				lines = append(lines, line)
			}
		}
		text = strings.Join(lines, "\n")
	}
	lv.logsText.SetText(text)
	if lv.following {
		lv.logsText.ScrollToEnd()
	}
}

func (lv *View) saveLogs() {
	file, err := os.CreateTemp(".", "whaletui-*.log")
	if err != nil {
		lv.ui.ShowError(fmt.Errorf("create log file: %w", err))
		return
	}
	_, writeErr := file.WriteString(lv.output)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		lv.ui.ShowError(fmt.Errorf("save logs to %s: %w", file.Name(), err))
		return
	}
	lv.ui.ShowInfo("Saved logs to " + file.Name())
}

// GetActions returns the available actions for the logs view
func (lv *View) GetActions() map[rune]string {
	services := lv.ui.GetServices()
	if !services.IsServiceAvailable("logs") {
		return map[rune]string{}
	}

	logsService := services.GetLogsService()
	if logsService == nil {
		return map[rune]string{}
	}

	return logsService.GetActions()
}

// createView creates the logs view UI components
func (lv *View) createView() {
	componentBuilder := builders.NewComponentBuilderWithTheme(lv.themeManager)
	viewBuilder := builders.NewViewBuilder()

	logsFlex := viewBuilder.CreateView()

	lv.createTitleView(componentBuilder, logsFlex)
	lv.createLogsTextView(componentBuilder, logsFlex)
	lv.createBackButton(componentBuilder, logsFlex)
	lv.setupKeyBindings(logsFlex)

	lv.view = logsFlex
}

// createTitleView creates the title view for the logs
func (lv *View) createTitleView(componentBuilder *builders.ComponentBuilder, logsFlex *tview.Flex) {
	displayName := lv.ResourceName
	if displayName == "" {
		displayName = lv.ResourceID
	}

	shortID := lv.ResourceID
	if len(shortID) > 12 {
		shortID = shortID[:12]
	}

	bottomTitleView := componentBuilder.CreateBorderedTextView(
		fmt.Sprintf(" %s<%s> (%s) ", displayName, shortID, lv.ResourceType),
		"",
		lv.themeManager.GetHeaderColor(),
	)
	bottomTitleView.SetTextAlign(tview.AlignCenter)

	logsFlex.AddItem(bottomTitleView, constants.TitleViewHeight, 0, false)
}

// createLogsTextView creates the logs text view
func (lv *View) createLogsTextView(
	componentBuilder *builders.ComponentBuilder,
	logsFlex *tview.Flex,
) {
	lv.logsText = componentBuilder.CreateTextView(
		"Loading logs...",
		tview.AlignLeft,
		lv.themeManager.GetTextColor(),
	)
	lv.logsText.SetDynamicColors(false)
	lv.logsText.SetWrap(false)
	lv.logsText.SetScrollable(true)
	lv.logsText.SetBorder(true)
	lv.logsText.SetBorderColor(lv.themeManager.GetBorderColor())

	logsFlex.AddItem(lv.logsText, 0, 1, true)
}

// createBackButton creates the back button
func (lv *View) createBackButton(
	componentBuilder *builders.ComponentBuilder,
	logsFlex *tview.Flex,
) {
	backButton := componentBuilder.CreateButton("Back to Table", func() {
		lv.ui.ShowCurrentView()
	})

	logsFlex.AddItem(backButton, constants.BackButtonHeight, 0, false)
}

// handleNavigationKeys handles navigation key events
func (lv *View) handleNavigationKeys(event *tcell.EventKey) bool {
	switch event.Key() {
	case tcell.KeyEscape, tcell.KeyEnter, tcell.KeyBackspace:
		lv.ui.ShowCurrentView()
		return true
	}
	return false
}

// setupKeyBindings connects log actions and leaves scrolling to the text view.
func (lv *View) setupKeyBindings(logsFlex *tview.Flex) {
	logsFlex.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if lv.handleNavigationKeys(event) {
			return nil
		}
		if event.Key() != tcell.KeyRune {
			return event
		}
		switch event.Rune() {
		case 'f':
			lv.following = !lv.following
			lv.Refresh()
			lv.logsText.ScrollToEnd()
		case 't':
			lv.LoadLogs()
			lv.logsText.ScrollToEnd()
		case 's':
			lv.saveLogs()
		case 'c':
			lv.following = false
			lv.CancelRead()
			lv.output = ""
			lv.renderLogs()
		case 'w':
			lv.wrapped = !lv.wrapped
			lv.logsText.SetWrap(lv.wrapped)
		default:
			return event
		}
		return nil
	})
}

func (lv *View) getResourceLogs(ctx context.Context) (string, error) {
	services := lv.ui.GetServices()
	if services == nil {
		return "", errors.New("logs service not available")
	}
	logsService := services.GetLogsService()
	if logsService == nil {
		return "", errors.New("logs service not available")
	}

	return logsService.GetLogs(ctx, lv.ResourceType, lv.ResourceID)
}
