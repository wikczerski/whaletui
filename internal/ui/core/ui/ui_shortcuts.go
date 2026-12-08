package ui

import (
	"context"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/wikczerski/whaletui/internal/ui/constants"
	"github.com/wikczerski/whaletui/internal/ui/shared"
)

func (ui *UI) handleResourceShortcut(key rune) bool {
	if ui.inDetailsMode || ui.inLogsMode || ui.statsView != nil || ui.viewRegistry == nil {
		return false
	}
	view := ui.viewRegistry.GetCurrent()
	if view == nil {
		return false
	}
	kind := resourceKind(view.Name)
	if kind == "" || key == 'n' && kind == "image" {
		return false
	}
	table := ui.focusedResourceTable()
	if table == nil {
		return false
	}

	switch key {
	case 'f':
		ui.searchHandler.Enter()
	case 'n':
		ui.commandHandler.EnterWithText("create " + kind + " ")
	case 't':
		ui.showSortOptions(table)
	case 'h':
		ui.showResourceHistory(kind, table)
	case '?':
		ui.showShortcutText("shortcut_help", view.Title+" keyboard shortcuts",
			view.Actions+"\n<f2> Docker workflows\n<q> Quit")
	default:
		return false
	}
	return true
}

type resourceTable interface {
	sortableTable
	historyTable
	GetTable() *tview.Table
}

func (ui *UI) focusedResourceTable() resourceTable {
	table, ok := ui.currentTable().(resourceTable)
	if !ok || ui.app.GetFocus() != table.GetTable() {
		return nil
	}
	return table
}

func resourceKind(view string) string {
	switch view {
	case constants.ViewContainers:
		return "container"
	case constants.ViewImages:
		return "image"
	case constants.ViewNetworks:
		return "network"
	case constants.ViewVolumes:
		return "volume"
	default:
		return ""
	}
}

type sortableTable interface {
	SortColumns() []shared.SortColumn
	SortOrder() (int, bool)
	SortBy(int, bool)
}

func (ui *UI) showSortOptions(table sortableTable) {
	columns := table.SortColumns()
	column, descending := table.SortOrder()
	options := make([]string, 1, len(columns)+1)
	options[0] = "Default order"
	selected := 0
	for index, option := range columns {
		options = append(options, option.Label)
		if option.Index == column {
			selected = index + 1
		}
	}
	direction := 0
	if descending {
		direction = 1
	}
	form := tview.NewForm()
	form.SetBorder(true).SetTitle(" Sort table ")
	form.AddDropDown("Column", options, selected, nil)
	form.AddDropDown("Direction", []string{"Ascending", "Descending"}, direction, nil)
	closePage := ui.openShortcutPage("shortcut_sort", form)
	form.AddButton("Apply", func() {
		index, _ := form.GetFormItem(0).(*tview.DropDown).GetCurrentOption()
		order, _ := form.GetFormItem(1).(*tview.DropDown).GetCurrentOption()
		column := -1
		if index > 0 {
			column = columns[index-1].Index
		}
		table.SortBy(column, order == 1)
		closePage()
	})
	form.AddButton("Cancel", closePage).SetCancelFunc(closePage)
}

type historyTable interface {
	SelectedResource() (id, name string)
	ReadDetails(func(context.Context) (func(), error))
}

func (ui *UI) showResourceHistory(kind string, table historyTable) {
	id, name := table.SelectedResource()
	if id == "" {
		ui.ShowInfo("Select a " + kind + " first.")
		return
	}
	source, ok := ui.services.(interface {
		ResourceHistory(context.Context, string, string) (string, error)
	})
	if !ok {
		ui.ShowInfo("History is unavailable for this connection.")
		return
	}
	table.ReadDetails(func(ctx context.Context) (func(), error) {
		body, err := source.ResourceHistory(ctx, kind, id)
		return func() {
			ui.showShortcutText("shortcut_history", "History for "+name, body)
		}, err
	})
}

func (ui *UI) showShortcutText(page, title, body string) {
	content := tview.NewTextView().SetText(body).SetWrap(true).SetWordWrap(true).SetScrollable(true)
	content.SetBorder(true).SetTitle(" " + tview.Escape(title) + " (Esc to close) ").
		SetTitleAlign(tview.AlignLeft)
	closePage := ui.openShortcutPage(page, content)
	content.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape || event.Key() == tcell.KeyEnter {
			closePage()
			return nil
		}
		return event
	})
}

func (ui *UI) openShortcutPage(name string, content tview.Primitive) func() {
	previousFocus := ui.app.GetFocus()
	ui.pages.AddPage(name, content, true, true)
	ui.app.SetFocus(content)
	return func() {
		ui.pages.RemovePage(name)
		ui.app.SetFocus(previousFocus)
	}
}
