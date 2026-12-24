package app

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
	"github.com/mawolkmer-dandy/quests-tui/internal/ui"
)

// A quest delete offers a third "Cancel quest" button (keep-instead); other
// targets keep the plain Cancel / Delete pair.
func TestDeleteDialogOffersCancelOnlyForQuests(t *testing.T) {
	m := delModel(t)

	m.openDeleteModal(cursorTarget{kind: ui.RowQuest, questID: "q1"})
	if !m.modal.OfferCancel {
		t.Fatal("a quest delete should offer Cancel quest")
	}
	btns := m.modal.confirmBtns()
	if len(btns) != 3 || btns[1].act != actCancelQuest || btns[2].act != actDelete {
		t.Fatalf("quest dialog buttons = %+v, want Keep / Cancel quest / Delete", btns)
	}
	if m.modal.DeleteFocus != 2 {
		t.Fatalf("quest dialog should keep Delete (last button) focused, got %d", m.modal.DeleteFocus)
	}
	m.closeModal()

	m.openDeleteModal(cursorTarget{kind: ui.RowProject, projectID: "c1"})
	if m.modal.OfferCancel {
		t.Fatal("a campaign delete must not offer Cancel quest")
	}
	if len(m.modal.confirmBtns()) != 2 {
		t.Fatalf("non-quest dialog should have two buttons, got %+v", m.modal.confirmBtns())
	}
}

// Canceling from the dialog keeps the quest and its notes, moves it to the
// canceled terminal state, stamps a closed time, and closes the dialog —
// whether triggered by the 'c' key or Enter on the default focus.
func TestCancelQuestKeepsQuestAndNotes(t *testing.T) {
	for _, tc := range []struct {
		name string
		keys []tea.KeyPressMsg
	}{
		{"c key", []tea.KeyPressMsg{{Text: "c"}}},
		// Delete is focused by default, so reach Cancel quest (←) then Enter.
		{"enter after focusing cancel", []tea.KeyPressMsg{{Code: tea.KeyLeft}, {Code: tea.KeyEnter}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := delModel(t)
			m.store.Quests[0].Body = []model.BodyLine{{ID: "b1", Text: "why it mattered"}}
			m.cursor = cursorTarget{kind: ui.RowQuest, questID: "q1"}
			m.openDeleteModal(m.cursor)
			for _, k := range tc.keys {
				m.updateModal(k)
			}

			if m.modal != nil {
				t.Fatal("canceling should close the dialog")
			}
			q := m.findQuest("q1")
			if q == nil {
				t.Fatal("the quest must NOT be deleted when canceled")
			}
			if q.Status != model.StatusCanceled {
				t.Fatalf("status = %q, want canceled", q.Status)
			}
			if q.CompletedAt == nil {
				t.Fatal("canceling should stamp a closed time")
			}
			if len(q.Body) != 1 || q.Body[0].Text != "why it mattered" {
				t.Fatalf("notes lost on cancel: %+v", q.Body)
			}
		})
	}
}

// Delete still works from a quest dialog (the 'd' key / the Delete button).
func TestQuestDialogStillDeletes(t *testing.T) {
	m := delModel(t)
	m.cursor = cursorTarget{kind: ui.RowQuest, questID: "q1"}
	m.openDeleteModal(m.cursor)
	m.updateModal(tea.KeyPressMsg{Text: "d"})
	if m.findQuest("q1") != nil {
		t.Fatal("'d' should delete the quest outright")
	}
}

// Closed() reports both terminal states and nothing else.
func TestClosedCoversDoneAndCanceled(t *testing.T) {
	cases := map[model.QuestStatus]bool{
		model.StatusOpen:     false,
		model.StatusActive:   false,
		model.StatusDone:     true,
		model.StatusCanceled: true,
	}
	for status, want := range cases {
		q := model.Quest{Status: status}
		if got := q.Closed(); got != want {
			t.Errorf("Closed() for %q = %v, want %v", status, got, want)
		}
	}
}

// A canceled quest sinks to the bottom tier like a done one, and renders with
// its own withdrawn glyph (not the done glyph).
func TestCanceledSinksAndHasOwnGlyph(t *testing.T) {
	ui.Init(true)
	ui.DoneToBottom = true
	// Give them a campaign so they're filed quests (not listing-only Questboard
	// notices, which show an alert glyph regardless of status).
	done := model.Quest{Status: model.StatusDone, ProjectID: "c1"}
	canceled := model.Quest{Status: model.StatusCanceled, ProjectID: "c1"}
	if ui.SortBucket(canceled) != ui.SortBucket(done) {
		t.Fatalf("canceled should share the done sink tier: %d vs %d", ui.SortBucket(canceled), ui.SortBucket(done))
	}
	cg, _ := ui.QuestGlyph(&canceled)
	dg, _ := ui.QuestGlyph(&done)
	if cg == dg {
		t.Fatal("canceled must render a distinct glyph from done")
	}
	if cg != ui.GlyphQuestCanceled {
		t.Fatalf("canceled glyph = %q, want GlyphQuestCanceled", cg)
	}
}
