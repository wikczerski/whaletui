package shared

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/wikczerski/whaletui/internal/logger"
	"github.com/wikczerski/whaletui/internal/ui/builders"
	"github.com/wikczerski/whaletui/internal/ui/constants"
	"github.com/wikczerski/whaletui/internal/ui/interfaces"
	"github.com/wikczerski/whaletui/internal/ui/readtask"
	"github.com/wikczerski/whaletui/internal/ui/utils"
)

const resourceReadTimeout = 10 * time.Second

// BaseView provides common functionality for all Docker resource views
type BaseView[T any] struct {
	ui                  interfaces.SharedUIInterface
	log                 *slog.Logger
	table               *tview.Table
	formatter           *utils.TableFormatter
	GetActions          func() map[rune]string
	view                *tview.Flex
	GetRowColor         func(item T) tcell.Color
	ShowDetailsCallback func(item T)
	HandleKeyPress      func(key rune, item T)
	GetItemName         func(item T) string
	GetItemID           func(item T) string
	GetCreatedAt        func(item T) time.Time
	ListItems           func(ctx context.Context) ([]T, error)
	FormatRow           func(item T) []string
	viewName            string
	searchTerm          string
	originalItems       []T
	headers             []string
	columnTypes         []string
	items               []T
	isSearchActive      bool
	sortColumn          int
	sortDescending      bool
	listRead            readtask.Task[[]T]
	detailsRead         readtask.Task[func()]
}

// NewBaseView creates a new base view with common functionality
func NewBaseView[T any](ui interfaces.SharedUIInterface, viewName string, headers []string) *BaseView[T] {
	view := builders.NewViewBuilder().CreateView()
	table := builders.NewTableBuilder().CreateTable()
	builders.NewTableBuilder().SetupHeaders(table, headers)

	bv := &BaseView[T]{
		ui:       ui,
		view:     view,
		table:    table,
		headers:  headers,
		viewName: viewName,
		log:      logger.GetLogger(),
	}

	bv.setupKeyBindings()
	view.AddItem(table, 0, 1, true)

	return bv
}

// GetView returns the underlying tview.Primitive view component
func (bv *BaseView[T]) GetView() tview.Primitive {
	return bv.view
}

// GetUI returns the UI interface for this view
func (bv *BaseView[T]) GetUI() interfaces.SharedUIInterface {
	return bv.ui
}

// GetTable returns the table for testing purposes
func (bv *BaseView[T]) GetTable() *tview.Table {
	return bv.table
}

// GetItems returns the items for testing purposes
func (bv *BaseView[T]) GetItems() []T {
	return bv.items
}

// SetItems sets the items for testing purposes
func (bv *BaseView[T]) SetItems(items []T) {
	bv.items = items
	bv.originalItems = slices.Clone(items)
}

// GetTitle returns the view title for testing purposes
func (bv *BaseView[T]) GetTitle() string {
	return bv.viewName
}

// GetHeaders returns the table headers for testing purposes
func (bv *BaseView[T]) GetHeaders() []string {
	return bv.headers
}

// SetColumnTypes sets the column types for character limit formatting
func (bv *BaseView[T]) SetColumnTypes(columnTypes []string) {
	bv.columnTypes = columnTypes
}

// SetFormatter sets the table formatter for character limits
func (bv *BaseView[T]) SetFormatter(formatter *utils.TableFormatter) {
	bv.formatter = formatter
}

// RefreshFormatter updates the formatter with the latest theme configuration
func (bv *BaseView[T]) RefreshFormatter(ui interfaces.SharedUIInterface) {
	if ui != nil {
		themeManager := ui.GetThemeManager()
		if themeManager != nil {
			// Create a new formatter with the updated limits
			bv.formatter = utils.NewTableFormatterFromTheme(themeManager)
		}
	}
}

// GetSelectedItem returns the currently selected item from the table
func (bv *BaseView[T]) GetSelectedItem() *T {
	row, _ := bv.table.GetSelection()
	if row <= 0 || row > len(bv.items) {
		return nil
	}
	item := bv.items[row-1]
	return &item
}

// SelectedResource returns the identity of the selected row.
func (bv *BaseView[T]) SelectedResource() (id, name string) {
	if item := bv.GetSelectedItem(); item != nil {
		return bv.GetItemID(*item), bv.GetItemName(*item)
	}
	return "", ""
}

// Refresh updates the view by fetching and displaying the latest items
func (bv *BaseView[T]) Refresh() {
	if bv.ListItems != nil {
		bv.listRead.Start(bv.ui, resourceReadTimeout, bv.ListItems, bv.applyList)
	}
}

// RefreshIfIdle coalesces periodic reads while a refresh is outstanding.
func (bv *BaseView[T]) RefreshIfIdle() {
	if !bv.listRead.Pending() {
		bv.Refresh()
	}
}

// CancelReads discards results for a table the user has left.
func (bv *BaseView[T]) CancelReads() {
	bv.listRead.Cancel()
	bv.detailsRead.Cancel()
}

func (bv *BaseView[T]) applyList(items []T, err error) {
	if err != nil {
		if bv.canDisplayReadResult() {
			bv.ui.ShowError(err)
		}
		return
	}
	bv.RefreshFormatter(bv.ui)
	bv.originalItems = slices.Clone(items)
	bv.updateItemsAndTable(bv.filterItems(bv.searchTerm))
}

// InspectItem displays details for the item selected when the read started.
func (bv *BaseView[T]) InspectItem(
	item T,
	inspect func(context.Context, string) (map[string]any, error),
) {
	id := bv.GetItemID(item)
	bv.ReadDetails(func(ctx context.Context) (func(), error) {
		data, err := inspect(ctx, id)
		return func() { bv.ShowItemDetails(item, data, err) }, nil
	})
}

// ReadDetails fetches data in the background, then displays the result on the
// event loop if the user remains on this table.
func (bv *BaseView[T]) ReadDetails(read func(context.Context) (func(), error)) {
	bv.detailsRead.Start(bv.ui, resourceReadTimeout, read, func(display func(), err error) {
		if !bv.canDisplayReadResult() {
			return
		}
		if err != nil {
			bv.ui.ShowError(err)
		} else {
			display()
		}
	})
}

func (bv *BaseView[T]) canDisplayReadResult() bool {
	if guard, ok := bv.ui.(interface{ CanDisplayReadResult() bool }); ok {
		return guard.CanDisplayReadResult()
	}
	return true
}

func (bv *BaseView[T]) detailAction(item T) func(rune) {
	return func(key rune) {
		if bv.HandleKeyPress != nil {
			bv.showTable()
			bv.HandleKeyPress(key, item)
		}
	}
}

// ShowItemDetails displays detailed information about a selected item
func (bv *BaseView[T]) ShowItemDetails(item T, inspectData map[string]any, err error) {
	actions := bv.getActionsForItem()

	if bv.shouldShowErrorDetails(err) {
		bv.showErrorDetails(item, err, actions)
		return
	}

	bv.showSuccessDetails(item, inspectData, actions)
}

// ShowConfirmDialog displays a confirmation dialog with the given message and callback
func (bv *BaseView[T]) ShowConfirmDialog(message string, onConfirm func()) {
	if ui, ok := bv.ui.(interface{ ShowConfirm(string, func(bool)) }); ok {
		ui.ShowConfirm(message, func(confirmed bool) {
			if confirmed {
				onConfirm()
			}
		})
	}
}

func (bv *BaseView[T]) setupKeyBindings() {
	// Set up key bindings on the table
	bv.table.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		bv.log.Info(
			"Table InputCapture called",
			"key",
			string(event.Rune()),
			"keyType",
			event.Key(),
		)

		row, _ := bv.table.GetSelection()
		if row <= 0 || row > len(bv.items) {
			bv.log.Info("No valid selection", "row", row, "itemCount", len(bv.items))
			return event
		}

		item := bv.items[row-1]

		if event.Key() == tcell.KeyEnter {
			bv.log.Info("Enter key pressed")
			if bv.ShowDetailsCallback != nil {
				bv.ShowDetailsCallback(item)
			}
			return nil
		}

		// Handle action keys
		if event.Key() == tcell.KeyRune && bv.HandleKeyPress != nil {
			return bv.handleActionKey(event, item)
		}

		return event
	})
}

// handleActionKey handles action key presses
func (bv *BaseView[T]) handleActionKey(event *tcell.EventKey, item T) *tcell.EventKey {
	// Get available actions for this view
	actions := bv.getActionsForItem()

	bv.log.Info("Checking action key", "key", string(event.Rune()),
		"actions", actions, "GetActions_nil", bv.GetActions == nil)

	// If this key is a valid action, handle it and consume the event
	if _, isValidAction := actions[event.Rune()]; isValidAction {
		bv.log.Info("Valid action key, handling", "key", string(event.Rune()))
		bv.HandleKeyPress(event.Rune(), item)
		return nil // Consume the event so it doesn't propagate to global handlers
	}
	bv.log.Info("Key is not a valid action", "key", string(event.Rune()))
	return event
}

// updateItemsAndTable updates the items and refreshes the table display
func (bv *BaseView[T]) updateItemsAndTable(items []T) {
	// Capture current selection before updating items
	selectedID := bv.saveSelection()
	items = bv.sortItems(items)

	// Store items first to ensure they're available for selection
	bv.items = items

	// Completely clear the table to prevent leftover content
	bv.table.Clear()

	// Reset table selection to prevent display issues
	bv.table.Select(0, 0)

	// Ensure the table is properly initialized
	bv.table.SetFixed(1, 0)

	// Ensure headers are always visible
	bv.setupTableHeaders()

	// Only populate rows if we have items and a formatter
	if bv.FormatRow != nil && len(items) > 0 {
		bv.populateTableRows(items)
	}

	// Restore selection
	bv.restoreSelection(selectedID, items)

	// Note: Don't call table.Draw(nil) manually - tview handles drawing automatically
	// This prevents the panic and ensures proper UI updates
}

// saveSelection saves the current selection ID
func (bv *BaseView[T]) saveSelection() string {
	if bv.GetItemID != nil {
		row, _ := bv.table.GetSelection()
		// Check against OLD items
		if row > 0 && row <= len(bv.items) {
			return bv.GetItemID(bv.items[row-1])
		}
	}
	return ""
}

// restoreSelection restores the selection based on saved ID
func (bv *BaseView[T]) restoreSelection(selectedID string, items []T) {
	restored := false
	if selectedID != "" {
		for i, item := range items {
			if bv.GetItemID != nil && bv.GetItemID(item) == selectedID {
				// i+1 because of header
				bv.table.Select(i+1, 0)
				restored = true
				break
			}
		}
	}

	// Ensure proper selection state if not restored
	if !restored {
		bv.selectFirstRowIfAvailable(items)
	}
}

// setupTableHeaders sets up the table headers
func (bv *BaseView[T]) setupTableHeaders() {
	if bv.formatter != nil && len(bv.columnTypes) > 0 {
		builders.NewTableBuilder().SetupHeadersWithConfigForView(
			bv.table, bv.headers, bv.columnTypes, bv.formatter, bv.viewName)
	} else {
		builders.NewTableBuilder().SetupHeaders(bv.table, bv.headers)
	}
	column, descending := bv.SortOrder()
	if column < 0 {
		return
	}
	for visibleIndex, option := range bv.SortColumns() {
		if option.Index == column {
			indicator := " ↑"
			if descending {
				indicator = " ↓"
			}
			cell := bv.table.GetCell(0, visibleIndex)
			cell.SetText(option.Label + indicator)
			break
		}
	}
}

// populateTableRows populates the table with formatted row data
func (bv *BaseView[T]) populateTableRows(items []T) {
	for i, item := range items {
		cells := bv.FormatRow(item)
		rowColor := bv.getRowColor(item)

		// Use character limits if formatter and column types are available
		if bv.formatter != nil && len(bv.columnTypes) > 0 {
			builders.NewTableBuilder().SetupRowWithLimitsForView(
				bv.table, i+1, cells, bv.columnTypes, rowColor, bv.formatter, bv.viewName)
		} else {
			builders.NewTableBuilder().SetupRow(bv.table, i+1, cells, rowColor)
		}
	}
}

// getRowColor gets the color for a table row, with fallback to default
func (bv *BaseView[T]) getRowColor(item T) tcell.Color {
	if bv.GetRowColor != nil {
		return bv.GetRowColor(item)
	}
	return constants.TableDefaultRowColor
}

// selectFirstRowIfAvailable selects the first row if items are available
func (bv *BaseView[T]) selectFirstRowIfAvailable(items []T) {
	if len(items) > 0 {
		// Ensure we're selecting a valid row and column
		bv.table.Select(1, 0)
	} else {
		// If no items, clear selection to prevent display issues
		bv.table.Select(0, 0)
	}
}

// shouldShowErrorDetails determines if error details should be shown
func (bv *BaseView[T]) shouldShowErrorDetails(err error) bool {
	return err != nil
}

// getActionsForItem gets the actions for the item, with fallback to defaults
func (bv *BaseView[T]) getActionsForItem() map[rune]string {
	if bv.GetActions != nil {
		if actions := bv.GetActions(); actions != nil {
			return actions
		}
	}
	return map[rune]string{'d': "Delete", 'i': "Inspect"}
}

// showErrorDetails shows error details when inspection fails
func (bv *BaseView[T]) showErrorDetails(item T, err error, actions map[rune]string) {
	itemName := bv.GetItemName(item)
	details := fmt.Sprintf("Item: %s\nInspect error: %v", itemName, err)
	detailsView := builders.CreateDetailsView(
		itemName,
		details,
		actions,
		bv.detailAction(item),
		bv.showTable,
	)
	bv.ui.ShowDetails(detailsView)
}

// showSuccessDetails shows successful inspection details
func (bv *BaseView[T]) showSuccessDetails(
	item T,
	inspectData map[string]any,
	actions map[rune]string,
) {
	itemName := bv.GetItemName(item)
	detailsView := builders.CreateInspectDetailsView(
		itemName,
		inspectData,
		actions,
		bv.detailAction(item),
		bv.showTable,
	)
	bv.ui.ShowDetails(detailsView)
}

func (bv *BaseView[T]) showTable() {
	bv.ui.ShowCurrentView()
}

// ShowDetails shows details for the selected item
func (bv *BaseView[T]) ShowDetails(item T) {
	if bv.ShowDetailsCallback != nil {
		bv.ShowDetailsCallback(item)
	} else {
		// Default implementation
		detailsView := bv.createDetailsView(item)
		bv.ui.ShowDetails(detailsView)
	}
}

// createDetailsView creates a default details view for the item
func (bv *BaseView[T]) createDetailsView(item T) tview.Primitive {
	details := tview.NewTextView().
		SetDynamicColors(true).
		SetRegions(true).
		SetWordWrap(true)

	details.SetTitle(fmt.Sprintf("Details: %s", bv.GetItemName(item)))
	details.SetBorder(true)

	// Format the item details
	details.SetText(fmt.Sprintf("ID: %s\nName: %s", bv.GetItemID(item), bv.GetItemName(item)))

	return details
}

// Search filters the items based on the search term
func (bv *BaseView[T]) Search(searchTerm string) {
	bv.searchTerm = searchTerm
	bv.isSearchActive = searchTerm != ""
	bv.updateItemsAndTable(bv.filterItems(searchTerm))
}

// ClearSearch clears the search and shows all items.
func (bv *BaseView[T]) ClearSearch() {
	bv.Search("")
}

// IsSearchActive returns whether search is currently active
func (bv *BaseView[T]) IsSearchActive() bool {
	return bv.isSearchActive
}

// GetSearchTerm returns the current search term
func (bv *BaseView[T]) GetSearchTerm() string {
	return bv.searchTerm
}

// SearchCounts returns the number of visible and available rows.
func (bv *BaseView[T]) SearchCounts() (visible, total int) {
	return len(bv.items), len(bv.originalItems)
}

// filterItems filters items based on the search term
func (bv *BaseView[T]) filterItems(searchTerm string) []T {
	if searchTerm == "" {
		return bv.originalItems
	}

	searchLower := strings.ToLower(searchTerm)
	var filtered []T

	for _, item := range bv.originalItems {
		if bv.matchesSearch(item, searchLower) {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

// matchesSearch checks if an item matches the search term
func (bv *BaseView[T]) matchesSearch(item T, searchLower string) bool {
	// Search in all visible columns by formatting the row and checking each cell
	if bv.FormatRow != nil {
		cells := bv.FormatRow(item)
		for _, cell := range cells {
			if strings.Contains(strings.ToLower(cell), searchLower) {
				return true
			}
		}
	}

	// Also search in item ID and name if available
	if bv.GetItemID != nil {
		if strings.Contains(strings.ToLower(bv.GetItemID(item)), searchLower) {
			return true
		}
	}

	if bv.GetItemName != nil {
		if strings.Contains(strings.ToLower(bv.GetItemName(item)), searchLower) {
			return true
		}
	}

	return false
}
