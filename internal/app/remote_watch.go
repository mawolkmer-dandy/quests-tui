package app

import (
	"path/filepath"

	tea "charm.land/bubbletea/v2"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
	"github.com/mawolkmer-dandy/quests-tui/internal/remote"
	"github.com/mawolkmer-dandy/quests-tui/internal/store"
)

// drainRemote applies the commands other programs spooled (see internal/remote,
// e.g. Herdr's quest list): objective check-offs are saved and chime like a
// check-off here, newly linked PRs are fetched at once like pasted ones, created
// quests get the quick-add "new" marker, and an open request opens that quest's
// page unless it's already the one showing. Remote outline edits can land on the
// quest whose body is open for editing, so the line being edited is committed
// first and the editor re-anchored on it (by id) afterwards.
func (m *Model) drainRemote() tea.Cmd {
	anchor, committed := m.holdBodyLine()
	res := remote.Drain(filepath.Dir(m.path), m.store)
	m.reanchorBodyLine(anchor)
	var cmds []tea.Cmd
	if res.Changed || committed {
		m.save()
		m.invalidateRender()
	}
	for _, id := range res.Created {
		m.newQuestIDs[id] = true
	}
	if len(res.NewPRs) > 0 {
		cmds = append(cmds, m.syncNow(res.NewPRs))
	}
	if res.Completed > 0 {
		cmds = append(cmds, m.playSound(sndObjectiveDone))
	}
	for _, id := range res.Open {
		q := m.findQuest(id)
		if q == nil {
			continue
		}
		if m.modal != nil && m.modal.Kind == ModalQuestDetail && m.modal.QuestID == id {
			continue
		}
		m.openQuestDetail(q)
		m.invalidateRender()
	}
	return tea.Batch(cmds...)
}

// bodyAnchor is the line a quest body editor was on before a remote drain: its
// id and index, and its text as it stood.
type bodyAnchor struct {
	lineID string
	index  int
	text   string
}

// holdBodyLine writes the open quest body editor's line back into the store (in
// memory) when it differs, so a remote edit of that line applies on top of it
// instead of being clobbered by the next commit, and returns where the editor
// was (nil when no quest body is being edited); committed reports a write.
func (m *Model) holdBodyLine() (anchor *bodyAnchor, committed bool) {
	if m.bodyOwnerKind != ownerQuest {
		return nil, false
	}
	body := m.currentBody()
	if body == nil || m.bodyCursor < 0 || m.bodyCursor >= len(*body) {
		return nil, false
	}
	line := &(*body)[m.bodyCursor]
	if v := m.bodyEditor.Value(); v != line.Text {
		line.Text = v
		committed = true
	}
	return &bodyAnchor{lineID: line.ID, index: m.bodyCursor, text: line.Text}, committed
}

// reanchorBodyLine puts the body editor back on the anchored line after a drain:
// at its new index, re-seeded only when a remote edit changed its text (so the
// caret stays put otherwise); if the line was removed, on the line now at its
// old place (clamped). An emptied body gets one blank line, as on open.
func (m *Model) reanchorBodyLine(a *bodyAnchor) {
	if a == nil || m.bodyOwnerKind != ownerQuest {
		return
	}
	body := m.currentBody()
	if body == nil {
		return
	}
	if len(*body) == 0 {
		*body = []model.BodyLine{{ID: store.NewID(), Text: ""}}
	}
	for i := range *body {
		if (*body)[i].ID != a.lineID {
			continue
		}
		if i != a.index {
			m.clearSelection()
		}
		m.bodyCursor = i
		if (*body)[i].Text != a.text {
			m.seedBodyEditor(i, len([]rune((*body)[i].Text)))
		}
		return
	}
	idx := a.index
	if idx >= len(*body) {
		idx = len(*body) - 1
	}
	m.seedBodyEditor(idx, len([]rune((*body)[idx].Text)))
}
