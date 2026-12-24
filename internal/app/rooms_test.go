package app

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
	"github.com/mawolkmer-dandy/quests-tui/internal/store"
	"github.com/mawolkmer-dandy/quests-tui/internal/ui"
)

func roomsModel() *Model {
	ui.Init(true)
	m := flickerModel(28)
	m.width = 110
	m.store = &store.Store{
		Projects: []model.Project{{ID: "p1", Name: "Homestead"}},
		Quests: []model.Quest{
			{ID: "q1", Title: "Clear the cellar", ProjectID: "p1", Status: model.StatusActive},
			{ID: "s1", Title: "A stranger has a job"}, // Questboard (no project)
		},
	}
	if rows := m.visibleRows(); len(rows) > 0 {
		if r, ok := nearestSelectableRow(rows, 0); ok {
			m.setCursor(r)
		}
	}
	return m
}

func rowsHaveQuest(rows []ui.Row, id string) bool {
	for _, r := range rows {
		if r.Kind == ui.RowQuest && r.QuestID == id {
			return true
		}
	}
	return false
}

// The directory selection drives the pane: pick the Questboard room and the pane
// shows its notice; pick the campaign and the pane shows the campaign's quest.
func TestDirectorySelectionDrivesPane(t *testing.T) {
	m := roomsModel()
	_ = frame(m) // establish the directory + pane geometry

	m.selectDirectoryTarget(cursorTarget{kind: ui.RowSection, section: "inbox"})
	if !rowsHaveQuest(m.paneRows(), "s1") {
		t.Fatal("the Questboard pane should show the questboard quest s1")
	}
	if rowsHaveQuest(m.paneRows(), "q1") {
		t.Fatal("the Questboard pane should not show the campaign quest q1")
	}

	m.selectDirectoryTarget(cursorTarget{kind: ui.RowProject, projectID: "p1"})
	if !rowsHaveQuest(m.paneRows(), "q1") {
		t.Fatal("the campaign pane should show its quest q1")
	}
}

// Tab dives from the directory into the pane (landing on the first content row); Esc
// returns focus to the directory.
func TestDirectoryDiveAndReturn(t *testing.T) {
	m := roomsModel()
	_ = frame(m)
	m.selectDirectoryTarget(cursorTarget{kind: ui.RowProject, projectID: "p1"})
	if !m.directoryFocus {
		t.Fatal("selecting an entry keeps focus in the directory")
	}
	m.diveIntoPane()
	if m.directoryFocus {
		t.Fatal("diving should move focus into the pane")
	}
	// The campaign header leads the pane, so a dive lands on it (its name is
	// editable here); pressing Down from there reaches the quests.
	if m.cursor.kind != ui.RowProject || m.cursor.projectID != "p1" {
		t.Fatalf("dive should land on the campaign header, got %+v", m.cursor)
	}
	m.returnToDirectory()
	if !m.directoryFocus {
		t.Fatal("Esc should return focus to the directory")
	}
}

// A directory taller than the viewport scrolls to follow the cursor as it walks
// down past the fold.
func TestDirectoryBodyScrolls(t *testing.T) {
	m := roomsModel()
	m.height = 16 // a short screen so the directory overflows
	for i := 0; i < 20; i++ {
		m.store.Areas = append(m.store.Areas, model.Area{ID: "b" + string(rune('a'+i)), Name: "Area " + string(rune('a'+i))})
	}
	if r, ok := nearestSelectableRow(m.directoryRows(), 0); ok {
		m.directoryCursor = targetFromRow(r)
	}
	m.directoryFocus = true
	_ = frame(m)
	for i := 0; i < 30; i++ { // walk to the bottom of the directory
		m.moveDirectoryCursor(1)
		_ = frame(m)
	}
	if m.directoryScroll <= 0 {
		t.Fatalf("the directory should have scrolled walking to the bottom, got directoryScroll=%d", m.directoryScroll)
	}
}

// The Ctrl+P fuzzy jump navigates the directory straight to a chosen campaign.
func TestJumpNavigatesDirectory(t *testing.T) {
	m := roomsModel()
	_ = frame(m)
	m.modal = searchModal(m.store)
	idx := -1
	for i, it := range m.modal.PickerItems {
		if it.ID == "project:p1" {
			idx = i
		}
	}
	if idx < 0 {
		t.Fatal("the jump list should include the campaign")
	}
	m.modal.PickerIndex = idx
	m.updateModal(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.directoryCursor.kind != ui.RowProject || m.directoryCursor.projectID != "p1" {
		t.Fatalf("jump should select the campaign in the directory, got %+v", m.directoryCursor)
	}
	if m.modal != nil {
		t.Fatal("confirming the jump should close the picker")
	}
}
