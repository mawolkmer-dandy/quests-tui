package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
)

// TestSavePreservesUserData is a data-loss guard: user content that is NOT a
// deprecated/migrated field — jira links, PR links, pinned agents, body,
// priority — must survive a full Load → Save → Load round-trip untouched. A
// regression that drops any of these (a bad migration, a renamed json tag, a
// stray clear) fails here instead of silently wiping a real store.
func TestSavePreservesUserData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data.json")

	orig := &Store{
		Projects: []model.Project{{ID: "p1", Name: "Proj"}},
		Runes:    []string{"watched_flag_a", "watched_flag_b"},
		Quests: []model.Quest{{
			ID:              "q1",
			Title:           "Has everything",
			Type:            model.QuestTypeMain,
			Status:          model.StatusCanceled,
			ProjectID:       "p1",
			Priority:        model.PriorityHigh,
			JiraCodes:       []string{"EPDCHAIR-5711", "ES-8858"},
			PRs:             []model.PRLink{{Code: "#46098", Repo: "orthly/orthlyweb"}, {Code: "#46099", Repo: "orthly/orthlyweb"}},
			AgentWorkspaces: []string{"wC", "w8"},
			Runes:           []string{"scanneros_scan_stream_sync"},
			Body:            []model.BodyLine{{ID: "b1", Text: "note"}},
		}},
	}
	if err := Save(path, orig); err != nil {
		t.Fatal(err)
	}

	// Round-trip: load (runs migrations), save, load again.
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
	if got := q.JiraCodes; len(got) != 2 || got[0] != "EPDCHAIR-5711" || got[1] != "ES-8858" {
		t.Errorf("JiraCodes lost/changed: %+v", got)
	}
	if got := q.PRs; len(got) != 2 || got[0].Code != "#46098" || got[1].Code != "#46099" {
		t.Errorf("PRs lost/changed: %+v", got)
	}
	if got := q.AgentWorkspaces; len(got) != 2 || got[0] != "wC" || got[1] != "w8" {
		t.Errorf("AgentWorkspaces lost/changed: %+v", got)
	}
	if q.Priority != model.PriorityHigh {
		t.Errorf("Priority lost: %q", q.Priority)
	}
	if q.Status != model.StatusCanceled {
		t.Errorf("Status lost/changed: %q", q.Status)
	}
	if len(q.Body) != 1 || q.Body[0].Text != "note" {
		t.Errorf("Body lost/changed: %+v", q.Body)
	}
	if got := q.Runes; len(got) != 1 || got[0] != "scanneros_scan_stream_sync" {
		t.Errorf("quest Runes lost/changed: %+v", got)
	}
	if got := s2.Runes; len(got) != 2 || got[0] != "watched_flag_a" || got[1] != "watched_flag_b" {
		t.Errorf("store Runes lost/changed: %+v", got)
	}
}

// TestLoadMigratesLegacyPR verifies the pre-PRs single-PR fields migrate into
// the PRs slice on load, and the vestigial fields are cleared so they drop out
// on the next save.
func TestLoadMigratesLegacyPR(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data.json")

	legacy := Store{
		Quests: []model.Quest{
			{ID: "a", PRCode: "#47477", PRRepo: "orthly/orthlyweb"},
			{ID: "b"}, // no PR
			{ID: "c", PRs: []model.PRLink{{Code: "#1", Repo: "x/y"}}, PRCode: "#99", PRRepo: "x/y"}, // already migrated: keep PRs, drop legacy
		},
	}
	data, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	qa := s.Quests[0]
	if len(qa.PRs) != 1 || qa.PRs[0].Code != "#47477" || qa.PRs[0].Repo != "orthly/orthlyweb" {
		t.Errorf("quest a PRs = %+v, want single #47477", qa.PRs)
	}
	if qa.PRCode != "" || qa.PRRepo != "" {
		t.Errorf("quest a legacy fields not cleared: %q %q", qa.PRCode, qa.PRRepo)
	}

	if len(s.Quests[1].PRs) != 0 {
		t.Errorf("quest b PRs = %+v, want none", s.Quests[1].PRs)
	}

	qc := s.Quests[2]
	if len(qc.PRs) != 1 || qc.PRs[0].Code != "#1" {
		t.Errorf("quest c PRs = %+v, want the pre-existing #1 (no clobber)", qc.PRs)
	}
	if qc.PRCode != "" || qc.PRRepo != "" {
		t.Errorf("quest c legacy fields not cleared: %q %q", qc.PRCode, qc.PRRepo)
	}
}

// TestLoadMigratesLegacyJira verifies the pre-slice single-Jira field migrates
// into JiraCodes on load and is cleared, without clobbering existing JiraCodes.
func TestLoadMigratesLegacyJira(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data.json")

	legacy := Store{
		Quests: []model.Quest{
			{ID: "a", JiraCode: "EPDCHAIR-1"},
			{ID: "b"}, // no Jira
			{ID: "c", JiraCodes: []string{"ES-2"}, JiraCode: "ES-9"}, // already migrated: keep, drop legacy
		},
	}
	data, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	if qa := s.Quests[0]; len(qa.JiraCodes) != 1 || qa.JiraCodes[0] != "EPDCHAIR-1" || qa.JiraCode != "" {
		t.Errorf("quest a = %+v, want JiraCodes [EPDCHAIR-1], legacy cleared", qa)
	}
	if len(s.Quests[1].JiraCodes) != 0 {
		t.Errorf("quest b JiraCodes = %+v, want none", s.Quests[1].JiraCodes)
	}
	if qc := s.Quests[2]; len(qc.JiraCodes) != 1 || qc.JiraCodes[0] != "ES-2" || qc.JiraCode != "" {
		t.Errorf("quest c = %+v, want pre-existing [ES-2] kept, legacy cleared", qc)
	}
}
