package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
	"github.com/mawolkmer-dandy/quests-tui/internal/store"
	"github.com/mawolkmer-dandy/quests-tui/internal/ui"
)

func stackedDetailModel() *Model {
	ui.Init(true)
	st := &store.Store{Quests: []model.Quest{{ID: "q1", Title: "One"}, {ID: "q2", Title: "Two"}}}
	m := &Model{store: st, sectionScroll: map[string]int{}, sectionMaxScroll: map[string]int{}}
	m.width, m.height = 100, 40
	m.detailWidthRatio = 0.42
	m.pushModal(&Modal{Kind: ModalQuestDetail, QuestID: "q1"})
	m.seedBody(ownerQuest, "q1")
	m.pushModal(&Modal{Kind: ModalQuestDetail, QuestID: "q2"})
	m.seedBody(ownerQuest, "q2")
	return m
}

func TestCtrlGClosesEveryDetailPage(t *testing.T) {
	m := stackedDetailModel()
	m.beginTitleEdit()
	typeText(m, " renamed")
	m.Update(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	if m.modal != nil || len(m.modalStack) != 0 {
		t.Fatalf("Ctrl+G left pages open: modal=%v stack=%d", m.modal, len(m.modalStack))
	}
	if got := m.findQuest("q2").Title; got != "Two renamed" {
		t.Fatalf("title = %q, want the rename saved", got)
	}
}

func TestEscStillGoesBackOnePage(t *testing.T) {
	m := stackedDetailModel()
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.modal == nil || m.modal.QuestID != "q1" {
		t.Fatalf("Esc should return to the previous page, modal=%v", m.modal)
	}
}

func TestHomeClickClosesEveryDetailPage(t *testing.T) {
	m := stackedDetailModel()
	_ = m.renderContent()
	m.handleFocusClick(tea.MouseClickMsg{Button: tea.MouseLeft, X: m.focusHomeX + 1, Y: m.focusHeaderRow})
	if m.modal != nil || len(m.modalStack) != 0 {
		t.Fatalf("clicking home left pages open: modal=%v stack=%d", m.modal, len(m.modalStack))
	}
}

func TestHomeButtonNamesBaseView(t *testing.T) {
	cases := []struct {
		name       string
		wilds      bool
		venturedID string
		want       string
	}{
		{"tavern", false, "", "⌂ tavern"},
		{"camp", true, "", "⌂ camp"},
		{"wilds", true, "q1", "⌂ wilds"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := stackedDetailModel()
			m.wilds, m.venturedID = c.wilds, c.venturedID
			if out := m.renderContent(); !strings.Contains(out, c.want) {
				t.Fatalf("header missing %q", c.want)
			}
		})
	}
}
