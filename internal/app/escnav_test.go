package app

import (
	"path/filepath"
	"testing"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
	"github.com/mawolkmer-dandy/quests-tui/internal/store"
	"github.com/mawolkmer-dandy/quests-tui/internal/ui"
)

func escNavModel(t *testing.T) *Model {
	ui.Init(true)
	m := &Model{
		store: &store.Store{
			Areas:    []model.Area{{ID: "b1", Name: "Platform"}},
			Projects: []model.Project{{ID: "p1", Name: "Migrate", AreaID: "b1"}},
		},
		path:              filepath.Join(t.TempDir(), "data.json"),
		collapsedProjects: map[string]bool{},
	}
	m.width, m.height = 120, 40
	return m
}

// Esc walks the hierarchy: inside a campaign it steps up to that campaign's
// area view; a second Esc from the area focuses the sidebar.
func TestEscCampaignToAreaToSidebar(t *testing.T) {
	m := escNavModel(t)
	m.directoryCursor = cursorTarget{kind: ui.RowProject, projectID: "p1"}
	m.directoryFocus = false // inside the campaign pane

	m.escFromPane()
	if m.directoryFocus {
		t.Fatal("Esc from a campaign should land in the area view, not the sidebar")
	}
	if m.directoryCursor.kind != ui.RowArea || m.directoryCursor.areaID != "b1" {
		t.Fatalf("Esc from a campaign should select its parent area, got %+v", m.directoryCursor)
	}

	m.escFromPane()
	if !m.directoryFocus {
		t.Fatal("Esc from the area view should focus the sidebar")
	}
}

// Esc from a room (not a campaign) goes straight to the sidebar.
func TestEscRoomToSidebar(t *testing.T) {
	m := escNavModel(t)
	m.directoryCursor = cursorTarget{kind: ui.RowSection, section: "inbox"}
	m.directoryFocus = false

	m.escFromPane()
	if !m.directoryFocus {
		t.Fatal("Esc from a room should go straight to the sidebar")
	}
}
