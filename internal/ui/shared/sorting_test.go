package shared

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSortRetainsSelectionAndFilterAcrossRefresh(t *testing.T) {
	type resource struct {
		name, size string
		created    time.Time
	}
	view := NewBaseView[resource](nil, "test", []string{"Name", "Size", "Created"})
	view.FormatRow = func(item resource) []string { return []string{item.name, item.size, "now"} }
	view.GetItemID = func(item resource) string { return item.name }
	view.GetCreatedAt = func(item resource) time.Time { return item.created }

	a := resource{"match-a", "999 KB", time.Unix(10, 0)}
	b := resource{"match-b", "2 MB", time.Unix(20, 0)}
	c := resource{"other", "20 B", time.Unix(30, 0)}
	view.applyList([]resource{b, a, c}, nil)
	view.GetTable().Select(2, 0)
	view.SortBy(1, false)
	require.Equal(t, []resource{c, a, b}, view.GetItems())
	require.Equal(t, &a, view.GetSelectedItem())
	require.Equal(t, "Size ↑", view.GetTable().GetCell(0, 1).Text)

	view.Search("MATCH")
	visible, total := view.SearchCounts()
	require.Equal(t, 2, visible)
	require.Equal(t, 3, total)
	view.SortBy(2, true)
	require.Equal(t, "Created ↓", view.GetTable().GetCell(0, 2).Text)
	require.Equal(t, []resource{b, a}, view.GetItems())
	d := resource{"match-d", "1 GB", time.Unix(15, 0)}
	view.applyList([]resource{d, a, c, b}, nil)
	require.Equal(t, []resource{b, d, a}, view.GetItems())
	require.Equal(t, &a, view.GetSelectedItem())

	view.SortBy(-1, false)
	require.Equal(t, []resource{d, a, b}, view.GetItems())
	require.Equal(t, "Created", view.GetTable().GetCell(0, 2).Text)
}
