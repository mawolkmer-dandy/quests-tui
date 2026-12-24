package store

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
)

// TestSavePreservesHCPins guards Herdr app pins ("hc:<address>") stored beside
// TUI pins: Save→Load→Save→Load keeps every pin, in order.
func TestSavePreservesHCPins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	pins := []string{"hc:t8", "1b9d6bcd-bbfd-4b2d-9b5d-ab8dfbbd4bed", "term_6579824d674f05", "w0", "hc:vps/t7"}
	orig := &Store{Quests: []model.Quest{{
		ID:              "q1",
		Title:           "Mixed pins",
		Type:            model.QuestTypeMain,
		Status:          model.StatusCanceled,
		Priority:        model.PriorityHigh,
		JiraCodes:       []string{"EPDCHAIR-1"},
		PRs:             []model.PRLink{{Code: "#1", Repo: "x/y"}},
		AgentWorkspaces: pins,
		Runes:           []string{"flag"},
		Body:            []model.BodyLine{{ID: "b1", Text: "note"}},
	}}}
	if err := Save(path, orig); err != nil {
		t.Fatal(err)
	}
	s1, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(path, s1); err != nil {
		t.Fatal(err)
	}
	s2, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	q := s2.Quests[0]
	if !reflect.DeepEqual(q.AgentWorkspaces, pins) {
		t.Errorf("AgentWorkspaces lost/changed: %v", q.AgentWorkspaces)
	}
	if len(q.JiraCodes) != 1 || len(q.PRs) != 1 || len(q.Runes) != 1 || len(q.Body) != 1 || q.Priority != model.PriorityHigh {
		t.Errorf("other fields lost alongside hc pins: %+v", q)
	}
}
