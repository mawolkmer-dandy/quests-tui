package app

import (
	"path/filepath"
	"testing"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
	"github.com/mawolkmer-dandy/quests-tui/internal/store"
	"github.com/mawolkmer-dandy/quests-tui/internal/ui"
)

// Shift+↑/↓ on a directory area swaps it with its neighbor in the sidebar order,
// keeping the selection on it; it's a no-op at the ends and on the synthetic
// "Unassigned" area.
func TestMoveAreaReorders(t *testing.T) {
	ui.Init(true)
	m := &Model{
		store: &store.Store{Areas: []model.Area{
			{ID: "b1", Name: "A"}, {ID: "b2", Name: "B"}, {ID: "b3", Name: "C"},
		}},
		path: filepath.Join(t.TempDir(), "data.json"),
	}
	order := func() []string {
		out := make([]string, len(m.store.Areas))
		for i, b := range m.store.Areas {
			out[i] = b.Name
		}
		return out
	}
	eq := func(got, want []string) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range got {
			if got[i] != want[i] {
				return false
			}
		}
		return true
	}

	m.directoryCursor = cursorTarget{kind: ui.RowArea, areaID: "b1"}
	m.moveArea(1) // A down past B
	if !eq(order(), []string{"B", "A", "C"}) {
		t.Fatalf("after move-down: %v", order())
	}
	if m.directoryCursor.areaID != "b1" {
		t.Fatal("selection should stay on the moved area")
	}

	m.moveArea(-1) // A back up
	if !eq(order(), []string{"A", "B", "C"}) {
		t.Fatalf("after move-up: %v", order())
	}

	m.moveArea(-1) // already at the top — no-op
	if !eq(order(), []string{"A", "B", "C"}) {
		t.Fatalf("move-up at the top should be a no-op: %v", order())
	}

	m.directoryCursor.areaID = "" // the synthetic "Unassigned" area
	m.moveArea(1)
	if !eq(order(), []string{"A", "B", "C"}) {
		t.Fatalf("Unassigned isn't reorderable: %v", order())
	}
}
