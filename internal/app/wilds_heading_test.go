package app

import (
	"testing"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
	"github.com/mawolkmer-dandy/quests-tui/internal/ui"
)

// rowSig is a compact (kind, bodyLineID) signature for asserting objective/
// heading row order out of wildsObjectiveRows.
type rowSig struct {
	kind   ui.RowKind
	lineID string
}

func sigs(rows []ui.Row) []rowSig {
	out := make([]rowSig, len(rows))
	for i, r := range rows {
		out[i] = rowSig{r.Kind, r.BodyLineID}
	}
	return out
}

func heading(id, text string) model.BodyLine { return model.BodyLine{ID: id, Text: "# " + text} }
func objective(id, text string, done bool) model.BodyLine {
	return model.BodyLine{ID: id, Text: "- " + text, Done: done}
}

// A heading is shown, once, right before its first pending objective.
func TestWildsHeadingShownForPendingObjective(t *testing.T) {
	q := model.Quest{ID: "q1", ProjectID: "p1", Status: model.StatusActive, Body: []model.BodyLine{
		heading("h1", "Blocked"),
		objective("o1", "Wait for Mike", false),
		heading("h2", "Picker"),
		objective("o2", "strings", false),
		objective("o3", "yrs suffix", false),
	}}
	got := sigs(wildsObjectiveRows(q))
	want := []rowSig{
		{ui.RowWildsHeading, "h1"},
		{ui.RowWildsObjective, "o1"},
		{ui.RowWildsHeading, "h2"},
		{ui.RowWildsObjective, "o2"},
		{ui.RowWildsObjective, "o3"},
	}
	if !equalSigs(got, want) {
		t.Fatalf("rows = %+v, want %+v", got, want)
	}
}

// A heading whose objectives are all done is dropped entirely — along with its
// (hidden) objectives.
func TestWildsHeadingHiddenWhenAllDone(t *testing.T) {
	q := model.Quest{ID: "q1", ProjectID: "p1", Status: model.StatusActive, Body: []model.BodyLine{
		heading("h1", "Done group"),
		objective("o1", "a", true),
		objective("o2", "b", true),
		heading("h2", "Live group"),
		objective("o3", "c", false),
	}}
	got := sigs(wildsObjectiveRows(q))
	want := []rowSig{
		{ui.RowWildsHeading, "h2"},
		{ui.RowWildsObjective, "o3"},
	}
	if !equalSigs(got, want) {
		t.Fatalf("rows = %+v, want %+v", got, want)
	}
}

// Objectives before any heading show bare (no heading row); a later heading
// still introduces its own.
func TestWildsObjectivesBeforeFirstHeading(t *testing.T) {
	q := model.Quest{ID: "q1", ProjectID: "p1", Status: model.StatusActive, Body: []model.BodyLine{
		objective("o1", "loose", false),
		heading("h1", "Group"),
		objective("o2", "grouped", false),
	}}
	got := sigs(wildsObjectiveRows(q))
	want := []rowSig{
		{ui.RowWildsObjective, "o1"},
		{ui.RowWildsHeading, "h1"},
		{ui.RowWildsObjective, "o2"},
	}
	if !equalSigs(got, want) {
		t.Fatalf("rows = %+v, want %+v", got, want)
	}
}

// A heading with no objectives below it (just a label) never shows.
func TestWildsHeadingWithNoObjectivesHidden(t *testing.T) {
	q := model.Quest{ID: "q1", ProjectID: "p1", Status: model.StatusActive, Body: []model.BodyLine{
		heading("h1", "Empty section"),
		heading("h2", "Real section"),
		objective("o1", "do it", false),
	}}
	got := sigs(wildsObjectiveRows(q))
	want := []rowSig{
		{ui.RowWildsHeading, "h2"},
		{ui.RowWildsObjective, "o1"},
	}
	if !equalSigs(got, want) {
		t.Fatalf("rows = %+v, want %+v", got, want)
	}
}

func equalSigs(a, b []rowSig) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
