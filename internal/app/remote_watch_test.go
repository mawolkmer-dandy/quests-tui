package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
	"github.com/mawolkmer-dandy/quests-tui/internal/remote"
	"github.com/mawolkmer-dandy/quests-tui/internal/store"
	"github.com/mawolkmer-dandy/quests-tui/internal/ui"
)

// remoteModel has quest q1 open in its detail with the body editor on line o2,
// holding an uncommitted edit.
func remoteModel(t *testing.T) *Model {
	t.Helper()
	ui.Init(true)
	m := &Model{
		store: &store.Store{Quests: []model.Quest{{ID: "q1", Title: "Q", ProjectID: "c1", Body: []model.BodyLine{
			{ID: "h1", Text: "# Plan"},
			{ID: "o1", Text: "- a"},
			{ID: "o2", Text: "- b"},
		}}}},
		path:              filepath.Join(t.TempDir(), "data.json"),
		newQuestIDs:       map[string]bool{},
		collapsedProjects: map[string]bool{},
		collapsedSections: map[string]bool{},
		sectionScroll:     map[string]int{},
		sectionMaxScroll:  map[string]int{},
	}
	m.openQuestDetailForTest(&m.store.Quests[0])
	m.seedBodyEditor(2, 3)
	m.bodyEditor.SetValue("- b typed")
	return m
}

func spool(t *testing.T, m *Model, cmds ...remote.Command) {
	t.Helper()
	for i, c := range cmds {
		c.ID = store.NewID()
		c.CreatedAt = time.Now().Add(time.Duration(i) * time.Millisecond)
		if err := remote.Enqueue(filepath.Dir(m.path), c); err != nil {
			t.Fatal(err)
		}
	}
}

// A remote removal above the line being edited keeps the editor on that line
// (by id) with the user's typing, which is committed rather than lost.
func TestDrainRemoteKeepsBodyEditorOnItsLine(t *testing.T) {
	m := remoteModel(t)
	spool(t, m, remote.Command{Op: remote.OpRemoveLine, QuestID: "q1", LineID: "o1"})
	m.drainRemote()
	body := m.store.Quests[0].Body
	if m.bodyCursor != 1 || body[1].ID != "o2" {
		t.Fatalf("cursor = %d on %+v, want 1 on o2", m.bodyCursor, body)
	}
	if body[1].Text != "- b typed" || m.bodyEditor.Value() != "- b typed" {
		t.Fatalf("typing lost: line %q, editor %q", body[1].Text, m.bodyEditor.Value())
	}
}

// A remote edit of the line being edited wins and shows in the editor.
func TestDrainRemoteEditReseedsBodyEditor(t *testing.T) {
	m := remoteModel(t)
	spool(t, m, remote.Command{Op: remote.OpEditLine, QuestID: "q1", LineID: "o2", Text: "from the panel"})
	m.drainRemote()
	if got := m.bodyEditor.Value(); got != "- from the panel" || m.bodyCursor != 2 {
		t.Fatalf("editor = %q at %d, want the remote text at 2", got, m.bodyCursor)
	}
}

// Removing the line being edited moves the editor to the line now in its place
// (clamped); emptying the body leaves one blank line to edit.
func TestDrainRemoteRemovedBodyLineClamps(t *testing.T) {
	m := remoteModel(t)
	spool(t, m, remote.Command{Op: remote.OpRemoveLine, QuestID: "q1", LineID: "o2"})
	m.drainRemote()
	if m.bodyCursor != 1 || m.bodyEditor.Value() != "- a" {
		t.Fatalf("cursor = %d, editor %q; want 1 on \"- a\"", m.bodyCursor, m.bodyEditor.Value())
	}
	m.seedBodyEditor(0, 0)
	spool(t, m,
		remote.Command{Op: remote.OpRemoveLine, QuestID: "q1", LineID: "h1"},
		remote.Command{Op: remote.OpRemoveLine, QuestID: "q1", LineID: "o1"},
	)
	m.drainRemote()
	if body := m.store.Quests[0].Body; len(body) != 1 || body[0].Text != "" || m.bodyCursor != 0 {
		t.Fatalf("emptied body = %+v, cursor %d", body, m.bodyCursor)
	}
}

func TestDrainRemoteFlagsCreatedQuests(t *testing.T) {
	m := remoteModel(t)
	spool(t, m, remote.Command{Op: remote.OpNew, QuestID: "nq", Title: "From the panel"})
	m.drainRemote()
	if !m.newQuestIDs["nq"] || m.findQuest("nq") == nil {
		t.Fatalf("created quest not added/flagged: %v", m.newQuestIDs)
	}
}
