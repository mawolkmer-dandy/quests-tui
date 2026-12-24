package app

import (
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
	"github.com/mawolkmer-dandy/quests-tui/internal/store"
	"github.com/mawolkmer-dandy/quests-tui/internal/ui"
)

func areaModel(t *testing.T) *Model {
	ui.Init(true)
	return &Model{
		store: &store.Store{
			Areas:    []model.Area{{ID: "b1", Name: "Platform"}},
			Projects: []model.Project{{ID: "p1", Name: "Migrate"}},
		},
		path:              filepath.Join(t.TempDir(), "data.json"),
		collapsedProjects: map[string]bool{},
		collapsedSections: map[string]bool{},
		sectionScroll:     map[string]int{},
		sectionMaxScroll:  map[string]int{},
	}
}

// The area picker (a ModalProjectPicker with TargetProjectID) assigns the
// chosen area to the campaign, and can clear it back to ungrouped.
func TestAreaPickerAssignsCampaign(t *testing.T) {
	m := areaModel(t)
	m.width, m.height = 100, 30

	m.modal = areaPickerModal(m.store, "p1", "") // items: [— no area —, Platform]
	m.modal.PickerIndex = 1                      // Platform
	m.updateModal(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := m.findProject("p1").AreaID; got != "b1" {
		t.Fatalf("campaign should fly under area b1, got %q", got)
	}

	m.modal = areaPickerModal(m.store, "p1", "b1")
	m.modal.PickerIndex = 0 // — no area —
	m.updateModal(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := m.findProject("p1").AreaID; got != "" {
		t.Fatalf("campaign should be ungrouped again, got %q", got)
	}
}

// Activating "+ New Area" in the directory creates an area and dives into the
// pane with its name open for inline editing (mirrors "+ New Campaign").
func TestCreateArea(t *testing.T) {
	m := areaModel(t)
	m.width, m.height = 100, 30
	before := len(m.store.Areas)
	m.directoryCursor = cursorTarget{kind: ui.RowNewArea}
	m.activateDirectoryEntry()
	if len(m.store.Areas) != before+1 {
		t.Fatalf("+ New Area should add an area: %d → %d", before, len(m.store.Areas))
	}
	if m.directoryFocus {
		t.Fatal("creating an area should dive into its pane to name it")
	}
	if m.cursor.kind != ui.RowArea {
		t.Fatalf("pane cursor should land on the new area header, got %v", m.cursor.kind)
	}
	if m.editor == nil {
		t.Fatal("the new area should open in inline-edit mode")
	}
}

// A loose quest (area, no campaign) renders under its area in the directory and,
// when active, is eligible for Camp/Wilds — but never counts as Questboard.
func TestLooseQuestUnderArea(t *testing.T) {
	m := areaModel(t) // area b1, campaign p1
	m.store.Quests = append(m.store.Quests, model.Quest{ID: "lq", Title: "On-call", AreaID: "b1", Status: model.StatusActive})

	rows := ui.SectionContent(m.store, "campaigns", m.collapsedProjects)
	bIdx, qIdx := -1, -1
	for i, r := range rows {
		if r.Kind == ui.RowArea && r.AreaID == "b1" {
			bIdx = i
		}
		if r.Kind == ui.RowQuest && r.QuestID == "lq" {
			qIdx = i
		}
	}
	if bIdx < 0 || qIdx <= bIdx {
		t.Fatalf("loose quest should render under its area (area=%d, quest=%d)", bIdx, qIdx)
	}
	if _, ok := m.wildsEligible()["lq"]; !ok {
		t.Fatal("an active loose quest should be eligible for Camp")
	}
	if m.findQuest("lq").InQuestboard() {
		t.Fatal("a loose quest must not count as Questboard")
	}
}

func directoryHasProject(m *Model, id string) bool {
	for _, r := range ui.SectionContent(m.store, "campaigns", m.collapsedProjects) {
		if r.Kind == ui.RowProject && r.ProjectID == id {
			return true
		}
	}
	return false
}

func vaultHasCampaign(m *Model, id string) bool {
	for _, r := range ui.SectionContent(m.store, "someday", m.collapsedProjects) {
		if r.Kind == ui.RowVaultCampaign && r.ProjectID == id {
			return true
		}
	}
	return false
}

// Ctrl+D marks a campaign done but it STAYS in the directory (nothing auto-vaults);
// Ctrl+V is what sends it to the Vault, manually.
func TestCompleteCampaignStaysUntilVaulted(t *testing.T) {
	m := areaModel(t) // p1 "Migrate", ungrouped
	m.width, m.height = 100, 30

	m.setCursor(ui.Row{Kind: ui.RowProject, ProjectID: "p1"})
	m.toggleDone()
	if !m.findProject("p1").IsCompleted() {
		t.Fatal("Ctrl+D should mark the campaign done")
	}
	if !directoryHasProject(m, "p1") {
		t.Fatal("a done campaign should stay in the directory until vaulted")
	}
	if vaultHasCampaign(m, "p1") {
		t.Fatal("a done campaign must not auto-move to the Vault")
	}

	m.setCursor(ui.Row{Kind: ui.RowProject, ProjectID: "p1"})
	m.toggleVault()
	if directoryHasProject(m, "p1") {
		t.Fatal("Ctrl+V should move the campaign out of the directory")
	}
	if !vaultHasCampaign(m, "p1") {
		t.Fatal("Ctrl+V should move the campaign into the Vault")
	}
}
