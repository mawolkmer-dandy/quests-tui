package app

import (
	"testing"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
	"github.com/mawolkmer-dandy/quests-tui/internal/store"
	"github.com/mawolkmer-dandy/quests-tui/internal/ui"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

func typeText(m *Model, s string) {
	for _, r := range s {
		m.updateModal(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func TestTitleEditQuest(t *testing.T) {
	q := model.Quest{ID: "q1", Title: "Old title"}
	st := &store.Store{Quests: []model.Quest{q}}
	m := &Model{store: st, modal: &Modal{Kind: ModalQuestDetail, QuestID: "q1"}}

	m.beginTitleEdit()
	if m.titleEditor == nil {
		t.Fatal("beginTitleEdit did not open an editor")
	}
	if got := m.titleEditor.Value(); got != "Old title" {
		t.Fatalf("editor seeded with %q, want %q", got, "Old title")
	}
	// Select-all-ish: clear then type. Simplest: append text and commit.
	typeText(m, " EDITED")
	m.commitTitleEdit()

	if m.titleEditor != nil {
		t.Fatal("commit did not close the editor")
	}
	if got := m.findQuest("q1").Title; got != "Old title EDITED" {
		t.Fatalf("title = %q, want %q", got, "Old title EDITED")
	}
}

func TestTitleEditEscSavesAndGoesBack(t *testing.T) {
	st := &store.Store{Quests: []model.Quest{{ID: "q1", Title: "Old"}}}
	m := &Model{store: st, modal: &Modal{Kind: ModalQuestDetail, QuestID: "q1"}}
	m.beginTitleEdit()
	typeText(m, " renamed")
	m.updateModal(tea.KeyPressMsg{Code: tea.KeyEsc})
	if got := m.findQuest("q1").Title; got != "Old renamed" {
		t.Fatalf("title = %q, want %q", got, "Old renamed")
	}
	if m.titleEditor != nil {
		t.Fatal("Esc left the title editor open")
	}
	if m.modal != nil {
		t.Fatal("Esc did not return to the list")
	}
}

func TestDetailRenameSurvivesListNavigation(t *testing.T) {
	st := &store.Store{Quests: []model.Quest{{ID: "q1", Title: "Old"}}}
	m := &Model{store: st}
	m.setCursor(ui.Row{Kind: ui.RowQuest, QuestID: "q1"})
	m.modal = &Modal{Kind: ModalQuestDetail, QuestID: "q1"}
	m.beginTitleEdit()
	typeText(m, " renamed")
	m.updateModal(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.editor == nil || m.editor.Value() != "Old renamed" {
		t.Fatalf("list row editor not refreshed: %+v", m.editor)
	}
	m.commitEdit()
	if got := m.findQuest("q1").Title; got != "Old renamed" {
		t.Fatalf("moving in the list reverted the rename: %q", got)
	}
}

func TestCloseModalSavesOpenTitleEdit(t *testing.T) {
	st := &store.Store{Quests: []model.Quest{{ID: "q1", Title: "Old"}}}
	m := &Model{store: st, modal: &Modal{Kind: ModalQuestDetail, QuestID: "q1"}}
	m.beginTitleEdit()
	typeText(m, " renamed")
	m.closeModal()
	if got := m.findQuest("q1").Title; got != "Old renamed" {
		t.Fatalf("title = %q, want %q", got, "Old renamed")
	}
}

func TestTitleEditBlankIgnored(t *testing.T) {
	st := &store.Store{Quests: []model.Quest{{ID: "q1", Title: "Not blank"}}}
	m := &Model{store: st, modal: &Modal{Kind: ModalQuestDetail, QuestID: "q1"}}
	m.beginTitleEdit()
	m.titleEditor.SetValue("   ")
	m.commitTitleEdit()
	if got := m.findQuest("q1").Title; got != "Not blank" {
		t.Fatalf("blank title accepted: %q", got)
	}
}

func TestUpAtBodyTopEntersTitleEdit(t *testing.T) {
	st := &store.Store{Quests: []model.Quest{{ID: "q1", Title: "T", Body: []model.BodyLine{{Text: "only line"}}}}}
	m := &Model{store: st, modal: &Modal{Kind: ModalQuestDetail, QuestID: "q1"}}
	m.bodyOwnerKind, m.bodyOwnerID = ownerQuest, "q1"
	m.bodyCursor = 0
	m.bodyEditor = m.newBodyEditor("only line")
	m.bodyEditor.SetCursor(0)

	m.updateModal(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.titleEditor == nil {
		t.Fatal("Up at body top did not enter title edit")
	}
}

func TestDownFromTitleReturnsToBody(t *testing.T) {
	st := &store.Store{Quests: []model.Quest{{ID: "q1", Title: "T", Body: []model.BodyLine{{Text: "line a"}, {Text: "line b"}}}}}
	m := &Model{store: st, modal: &Modal{Kind: ModalQuestDetail, QuestID: "q1"}}
	m.bodyOwnerKind, m.bodyOwnerID = ownerQuest, "q1"
	m.bodyCursor = 0
	m.bodyEditor = m.newBodyEditor("line a")
	m.bodyEditor.SetCursor(0)

	m.updateModal(tea.KeyPressMsg{Code: tea.KeyUp}) // into title
	if m.titleEditor == nil {
		t.Fatal("Up did not enter title edit")
	}
	m.updateModal(tea.KeyPressMsg{Code: tea.KeyDown}) // back to body top
	if m.titleEditor != nil {
		t.Fatal("Down did not leave title edit")
	}
	if m.bodyCursor != 0 {
		t.Fatalf("body cursor = %d, want 0 (top)", m.bodyCursor)
	}
	if m.onFocusLink() {
		t.Fatal("returned to Sigils, want body")
	}
}

func TestDownFromTitleReturnsToSigils(t *testing.T) {
	m := &Model{integrationsEnabled: true, titleEditFromSigils: true, focusLinkIdx: 3}
	m.returnFromTitleEdit()
	if m.focusLinkIdx != 0 {
		t.Fatalf("focusLinkIdx = %d, want 0 (top of Sigils)", m.focusLinkIdx)
	}
}

func TestBodyCaretActivePredicate(t *testing.T) {
	base := func() *Model {
		return &Model{integrationsEnabled: true, focusLinkIdx: noSelection, modal: &Modal{Kind: ModalQuestDetail}, bodyOwnerKind: ownerQuest}
	}
	if !base().bodyCaretActive() {
		t.Fatal("plain body should own the caret")
	}
	m := base()
	m.titleEditor = &textinput.Model{}
	if m.bodyCaretActive() {
		t.Fatal("title editor active: body must NOT draw a caret")
	}
	m = base()
	m.focusLinkIdx = 0 // on a Sigils link
	if m.bodyCaretActive() {
		t.Fatal("Sigils focused: body must NOT draw a caret")
	}
}

func TestTitleEditCampaign(t *testing.T) {
	st := &store.Store{Projects: []model.Project{{ID: "p1", Name: "Old camp"}}}
	m := &Model{store: st, collapsedProjects: map[string]bool{}}
	// Campaign titles are renamed inline in the Tavern pane now (the header row),
	// not via a detail modal: selecting the row opens its name editor and
	// commitEdit writes it back.
	m.setCursor(ui.Row{Kind: ui.RowProject, ProjectID: "p1"})
	if m.editor == nil {
		t.Fatal("selecting a campaign row did not open its name editor")
	}
	m.editor.SetValue("Old campX")
	m.commitEdit()
	if got := m.findProject("p1").Name; got != "Old campX" {
		t.Fatalf("campaign name = %q", got)
	}
}
