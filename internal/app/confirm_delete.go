package app

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
	"github.com/mawolkmer-dandy/quests-tui/internal/ui"
)

// The confirm-delete dialog (ModalConfirmDelete) is the single, consistent
// "are you sure?" for every destructive action, replacing the old inline y/n
// prompt. openDeleteModal computes entity-specific copy (with live counts of
// what else is affected); executeDelete performs the deletion on confirm.

// confirmBtnGap is the spacing between the Cancel and delete buttons.
const confirmBtnGap = 3

// openDeleteModal pushes the confirmation dialog for deleting whatever target
// points at — an area, campaign, quest, rune, lookout, or track. Returns false
// (no dialog) when the target isn't a deletable thing.
func (m *Model) openDeleteModal(target cursorTarget) bool {
	m.commitEdit() // persist any in-flight rename before the dialog takes over
	title, body, verb := "", "", "Delete"
	offerCancel := false
	switch target.kind {
	case ui.RowArea:
		b := m.findArea(target.areaID)
		if b == nil { // synthetic "Unassigned" isn't real
			return false
		}
		title = deleteTitle("Delete", "area", b.Name)
		if n := m.areaContentCount(target.areaID); n > 0 {
			body = fmt.Sprintf("Its %s will move to Unassigned — not deleted.", plural(n, "item"))
		} else {
			body = "This area is empty."
		}
	case ui.RowProject:
		p := m.findProject(target.projectID)
		if p == nil {
			return false
		}
		title = deleteTitle("Delete", "campaign", p.Name)
		if n := m.projectQuestCount(target.projectID); n > 0 {
			body = fmt.Sprintf("It contains %s that will be deleted too.", plural(n, "quest"))
		}
	case ui.RowQuest:
		q := m.findQuest(target.questID)
		if q == nil {
			return false
		}
		title = deleteTitle("Delete", "quest", q.Title)
		if questHasDetails(q) {
			body = "Its notes will be deleted too."
		}
		offerCancel = true // keep-instead: mark it canceled, notes and all
	case ui.RowRune:
		title, verb = deleteTitle("Stop watching", "rune", target.runeKey), "Stop watching"
	case ui.RowLookout:
		title, verb = "Remove this lookout?", "Remove"
	case ui.RowTrack:
		title, verb = deleteTitle("Dismiss", "track", target.trackEvent), "Dismiss"
	default:
		return false
	}
	// Delete is always the focused (last) button, so Enter confirms the delete —
	// consistent whether or not "Cancel quest" is also offered.
	focus := 1
	if offerCancel {
		focus = 2 // Keep / Cancel quest / Delete
	}
	m.pushModal(&Modal{
		Kind:         ModalConfirmDelete,
		DeleteTarget: target,
		Title:        title,
		Body:         body,
		DeleteVerb:   verb,
		OfferCancel:  offerCancel,
		DeleteFocus:  focus,
	})
	return true
}

// deleteTitle builds the dialog title, naming the thing being deleted — e.g.
// `Delete quest "Fix the parser"?` — or falling back to "Delete this quest?"
// when it has no name yet. Long names are clipped.
func deleteTitle(verb, noun, name string) string {
	if name = strings.TrimSpace(name); name != "" {
		return fmt.Sprintf("%s %s %q?", verb, noun, clipLabel(name, 40))
	}
	return fmt.Sprintf("%s this %s?", verb, noun)
}

// areaContentCount is how many top-level things an area groups — its
// campaigns plus its loose quests (quests filed directly under it, not inside a
// campaign). Quests inside a campaign follow their campaign, so they aren't
// counted separately.
func (m *Model) areaContentCount(id string) int {
	n := 0
	for i := range m.store.Projects {
		if m.store.Projects[i].AreaID == id {
			n++
		}
	}
	for i := range m.store.Quests {
		if q := &m.store.Quests[i]; q.AreaID == id && q.ProjectID == "" {
			n++
		}
	}
	return n
}

// executeDelete performs the confirmed deletion, closes the dialog, and flashes
// a status-line toast naming what went. Every path stays undoable (Ctrl+Z) via
// the store's snapshot on save.
func (m *Model) executeDelete() tea.Cmd {
	mod := m.modal
	if mod == nil || mod.Kind != ModalConfirmDelete {
		return nil
	}
	t := mod.DeleteTarget
	toast := m.deletedToast(t) // capture the name before the entity is gone
	m.closeModal()
	switch t.kind {
	case ui.RowArea:
		// Areas live in the directory (not a pane row); ensureDirectoryCursor relocates
		// the now-stale selection on the next render.
		m.deleteAreaByID(t.areaID)
	case ui.RowProject:
		m.removeCurrentRow(func() { m.deleteProjectByID(t.projectID) })
	case ui.RowQuest:
		m.removeCurrentRow(func() { m.deleteQuestByID(t.questID) })
	case ui.RowRune:
		m.removeCurrentRow(func() { m.detachRuneFromQuest(t.questID, t.runeKey) })
	case ui.RowLookout:
		m.removeCurrentRow(func() { m.removeLookout(t.questID, t.lookoutURL) })
	case ui.RowTrack:
		m.removeCurrentRow(func() { m.dismissTrack(t.questID, t.trackEvent) })
	}
	return m.showClipboardToastText(toast)
}

// deletedToast is the past-tense status-line message for a just-deleted thing,
// naming it — e.g. `Deleted campaign "Migrate"`. Read before the deletion, while
// the entity is still resolvable.
func (m *Model) deletedToast(t cursorTarget) string {
	switch t.kind {
	case ui.RowArea:
		if b := m.findArea(t.areaID); b != nil {
			return "Deleted area" + toastName(b.Name)
		}
	case ui.RowProject:
		if p := m.findProject(t.projectID); p != nil {
			return "Deleted campaign" + toastName(p.Name)
		}
	case ui.RowQuest:
		if q := m.findQuest(t.questID); q != nil {
			return "Deleted quest" + toastName(q.Title)
		}
	case ui.RowRune:
		return "Stopped watching" + toastName(t.runeKey)
	case ui.RowLookout:
		return "Removed lookout"
	case ui.RowTrack:
		return "Dismissed track" + toastName(t.trackEvent)
	}
	return "Deleted"
}

// toastName renders a clipped, quoted name to append after the verb — or ""
// (nothing) when the thing has no name yet.
func toastName(name string) string {
	if name = strings.TrimSpace(name); name != "" {
		return fmt.Sprintf(" %q", clipLabel(name, 30))
	}
	return ""
}

// updateConfirmDelete handles the dialog's keys: Esc/n dismiss, d (and y)
// delete, c cancel the quest (when offered), ←/→/Tab move focus, Enter
// activates the focused button.
func (m *Model) updateConfirmDelete(msg tea.KeyPressMsg) tea.Cmd {
	mod := m.modal
	btns := mod.confirmBtns()
	switch {
	case msg.Code == tea.KeyEsc, msg.String() == "n":
		m.closeModal()
	case msg.String() == "d", msg.String() == "y":
		return m.executeDelete()
	case mod.OfferCancel && msg.String() == "c":
		return m.executeCancelQuest()
	case msg.Code == tea.KeyLeft:
		if mod.DeleteFocus > 0 {
			mod.DeleteFocus--
		}
	case msg.Code == tea.KeyRight:
		if mod.DeleteFocus < len(btns)-1 {
			mod.DeleteFocus++
		}
	case msg.Code == tea.KeyTab:
		mod.DeleteFocus = (mod.DeleteFocus + 1) % len(btns)
	case msg.Code == tea.KeyEnter:
		return m.activateConfirmBtn(btns[mod.DeleteFocus].act)
	}
	return nil
}

// activateConfirmBtn runs the action a confirm-dialog button triggers.
func (m *Model) activateConfirmBtn(act confirmAct) tea.Cmd {
	switch act {
	case actDelete:
		return m.executeDelete()
	case actCancelQuest:
		return m.executeCancelQuest()
	default:
		m.closeModal()
		return nil
	}
}

// handleConfirmDeleteClick resolves a left-click in the dialog: a click on a
// button runs that button's action; a click on the backdrop or anywhere else
// dismisses — so a stray click can never delete.
func (m *Model) handleConfirmDeleteClick(msg tea.MouseClickMsg) tea.Cmd {
	mouse := msg.Mouse()
	if mouse.Button == tea.MouseLeft && mouse.Y == m.confirmBtnRow {
		btns := m.modal.confirmBtns()
		for i, ext := range m.confirmBtnX {
			if i < len(btns) && mouse.X >= ext[0] && mouse.X < ext[1] {
				return m.activateConfirmBtn(btns[i].act)
			}
		}
	}
	m.closeModal()
	return nil
}

// confirmButtonsRender renders the dialog's pill row in order, the focused one
// filled; Delete carries the important/red hue, the keep/cancel pills a neutral
// selected tone. Returns the row (no outer padding — the caller right-aligns it)
// plus each pill's display width, in order, for click mapping.
func confirmButtonsRender(btns []confirmBtn, focus int) (core string, widths []int) {
	parts := make([]string, len(btns))
	widths = make([]int, len(btns))
	for i, btn := range btns {
		label := "  " + btn.label + "  "
		widths[i] = lipgloss.Width(label)
		focused := i == focus
		var st lipgloss.Style
		switch {
		case btn.act == actDelete && focused:
			st = lipgloss.NewStyle().Bold(true).Reverse(true).Foreground(ui.ColorImportant)
		case btn.act == actDelete:
			st = lipgloss.NewStyle().Foreground(ui.ColorImportant)
		case focused:
			st = lipgloss.NewStyle().Bold(true).Reverse(true)
		case btn.act == actDismiss:
			st = lipgloss.NewStyle().Foreground(ui.ColorSelected).Reverse(true)
		default: // unfocused "Cancel quest"
			st = lipgloss.NewStyle().Foreground(ui.ColorSelected)
		}
		parts[i] = st.Render(label)
	}
	return strings.Join(parts, strings.Repeat(" ", confirmBtnGap)), widths
}

// executeCancelQuest withdraws the quest the dialog targets: it stays, keeping
// its notes (the "why"), but moves to the terminal canceled state — closing the
// dialog and sinking the quest to the bottom of its list like a done one.
func (m *Model) executeCancelQuest() tea.Cmd {
	mod := m.modal
	if mod == nil || mod.Kind != ModalConfirmDelete {
		return nil
	}
	q := m.findQuest(mod.DeleteTarget.questID)
	m.closeModal()
	if q == nil {
		return nil
	}
	before := ui.SortBucket(*q)
	now := time.Now()
	q.Status = model.StatusCanceled
	q.CompletedAt = &now
	q.UpdatedAt = now
	m.reslotIfTierChanged(q.ID, before)
	m.save()
	return m.showClipboardToastText("Canceled quest" + toastName(q.Title))
}

// plural renders "1 quest" / "3 quests" — a small count with a pluralized noun.
func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}
