package handlers

import (
	"fmt"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/wikczerski/whaletui/internal/config"
	"github.com/wikczerski/whaletui/internal/ui/interfaces"
)

// SearchHandler manages search functionality
type SearchHandler struct {
	*BaseInputHandler
	searchInput *tview.InputField
}

// NewSearchHandler creates a new search handler
func NewSearchHandler(ui interfaces.UIInterface) *SearchHandler {
	return &SearchHandler{
		BaseInputHandler: NewBaseInputHandler(ui),
	}
}

// CreateSearchInput creates and configures the search input field
func (sh *SearchHandler) CreateSearchInput() *tview.InputField {
	sh.searchInput = tview.NewInputField()
	sh.configureSearchInput()
	sh.hideSearchInput()
	sh.SetInput(sh.searchInput)
	return sh.searchInput
}

// Enter activates search mode
func (sh *SearchHandler) Enter() {
	term := ""
	if ui, ok := sh.ui.(interface{ GetCurrentView() any }); ok {
		if view, ok := ui.GetCurrentView().(interface{ GetSearchTerm() string }); ok {
			term = view.GetSearchTerm()
		}
	}
	sh.showSearchInput()
	sh.searchInput.SetText(term)
	sh.SetActive(true)
	sh.updateMatchCount()
	sh.ShowInput()
}

// Exit deactivates search mode and clears search
func (sh *SearchHandler) Exit() {
	sh.SetActive(false)
	sh.hideSearchInput()
	sh.HideInput()
	sh.ProcessSearch("")
}

// ExitInputMode hides the field while retaining the current filter.
func (sh *SearchHandler) ExitInputMode() {
	sh.SetActive(false)
	sh.hideSearchInput()
	sh.HideInput()
}

// HandleInput processes keys that finish editing the search.
func (sh *SearchHandler) HandleInput(key tcell.Key) {
	switch key {
	case tcell.KeyEnter:
		sh.ExitInputMode()
	case tcell.KeyEscape:
		sh.Exit()
	}
}

// ProcessSearch applies the filter on the active searchable view.
func (sh *SearchHandler) ProcessSearch(searchTerm string) {
	if ui, ok := sh.ui.(interface{ GetCurrentView() any }); ok {
		if view, ok := ui.GetCurrentView().(interface{ Search(string) }); ok {
			view.Search(searchTerm)
			sh.updateMatchCount()
		}
	}
}

func (sh *SearchHandler) updateMatchCount() {
	if !sh.IsActive() || sh.searchInput == nil {
		return
	}
	if ui, ok := sh.ui.(interface{ GetCurrentView() any }); ok {
		if view, ok := ui.GetCurrentView().(interface{ SearchCounts() (int, int) }); ok {
			visible, total := view.SearchCounts()
			sh.searchInput.SetTitle(fmt.Sprintf(" Filter · %d/%d ", visible, total))
		}
	}
}

// configureSearchInput sets up the search input styling and behavior
func (sh *SearchHandler) configureSearchInput() {
	themeManager := sh.ui.GetThemeManager()
	sh.setupSearchStyling(themeManager)
	sh.setupSearchBehavior()
}

// setupSearchStyling sets up the styling for the search input
func (sh *SearchHandler) setupSearchStyling(themeManager *config.ThemeManager) {
	sh.searchInput.SetLabel("/ ")
	sh.searchInput.SetTitle(" Search ")
	sh.searchInput.SetPlaceholder("Type to search... (ESC to clear)")
	sh.searchInput.SetFieldTextColor(themeManager.GetCommandModeTextColor())
	sh.searchInput.SetLabelColor(themeManager.GetCommandModeLabelColor())
	sh.searchInput.SetTitleColor(themeManager.GetCommandModeTitleColor())
	sh.searchInput.SetBackgroundColor(themeManager.GetCommandModeBackgroundColor())
	sh.searchInput.SetPlaceholderTextColor(themeManager.GetCommandModePlaceholderColor())
	sh.searchInput.SetBorder(true)
	sh.searchInput.SetBorderColor(themeManager.GetCommandModeBorderColor())
}

// setupSearchBehavior sets up the behavior for the search input
func (sh *SearchHandler) setupSearchBehavior() {
	sh.searchInput.SetChangedFunc(func(text string) {
		if sh.IsActive() {
			sh.ProcessSearch(text)
		}
	})
	sh.searchInput.SetDoneFunc(sh.HandleInput)
}

// hideSearchInput makes the search input completely invisible
func (sh *SearchHandler) hideSearchInput() {
	if sh.searchInput == nil {
		return
	}
	sh.searchInput.SetText("")
	sh.searchInput.SetPlaceholder("")
	sh.searchInput.SetLabel("")
	sh.searchInput.SetTitle("")
}

// showSearchInput makes the search input visible
func (sh *SearchHandler) showSearchInput() {
	if sh.searchInput == nil {
		return
	}
	sh.searchInput.SetPlaceholder("Type to search... (ESC to clear)")
	sh.searchInput.SetLabel("/ ")
	sh.searchInput.SetTitle(" Search ")
}
