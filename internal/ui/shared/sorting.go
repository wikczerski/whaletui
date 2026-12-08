package shared

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/docker/go-units"
)

type SortColumn struct {
	Index int
	Label string
}

func (bv *BaseView[T]) SortColumns() []SortColumn {
	columns := make([]SortColumn, 0, len(bv.headers))
	for index, label := range bv.headers {
		if bv.formatter != nil && index < len(bv.columnTypes) {
			columnType := bv.columnTypes[index]
			if !bv.formatter.IsColumnVisibleForView(columnType, bv.viewName) {
				continue
			}
			if title := bv.formatter.GetColumnDisplayNameForView(
				columnType,
				bv.viewName,
			); title != "" {
				label = title
			}
		}
		columns = append(columns, SortColumn{Index: index, Label: label})
	}
	return columns
}

// SortOrder returns -1 when the table uses its default order.
func (bv *BaseView[T]) SortOrder() (column int, descending bool) {
	return bv.sortColumn - 1, bv.sortDescending
}

func (bv *BaseView[T]) SortBy(column int, descending bool) {
	if column < -1 || column >= len(bv.headers) {
		return
	}
	bv.sortColumn = column + 1
	bv.sortDescending = descending
	bv.updateItemsAndTable(bv.filterItems(bv.searchTerm))
}

type tableSortKey struct {
	text    string
	number  int64
	numeric bool
	created time.Time
}

func (bv *BaseView[T]) sortItems(items []T) []T {
	column, descending := bv.SortOrder()
	if column < 0 || len(items) < 2 || bv.FormatRow == nil {
		return items
	}
	type row struct {
		item T
		key  tableSortKey
	}
	rows := make([]row, len(items))
	for index, item := range items {
		cells := bv.FormatRow(item)
		rows[index].item = item
		if column < len(cells) {
			rows[index].key = bv.sortKey(bv.headers[column], cells[column], item)
		}
	}
	slices.SortStableFunc(rows, func(a, b row) int {
		if descending {
			a, b = b, a
		}
		if bv.headers[column] == "Created" && bv.GetCreatedAt != nil {
			return a.key.created.Compare(b.key.created)
		}
		if a.key.numeric != b.key.numeric {
			if a.key.numeric {
				return -1
			}
			return 1
		}
		if a.key.numeric {
			return cmp.Compare(a.key.number, b.key.number)
		}
		return cmp.Compare(a.key.text, b.key.text)
	})
	sorted := make([]T, len(rows))
	for index, row := range rows {
		sorted[index] = row.item
	}
	return sorted
}

func (bv *BaseView[T]) sortKey(header, cell string, item T) tableSortKey {
	switch header {
	case "Created":
		if bv.GetCreatedAt != nil {
			return tableSortKey{created: bv.GetCreatedAt(item)}
		}
	case "Size":
		size, err := units.RAMInBytes(cell)
		if err == nil {
			return tableSortKey{number: size, numeric: true}
		}
	case "Containers":
		count, err := strconv.ParseInt(cell, 10, 64)
		if err == nil {
			return tableSortKey{number: count, numeric: true}
		}
	}
	return tableSortKey{text: strings.ToLower(cell)}
}
