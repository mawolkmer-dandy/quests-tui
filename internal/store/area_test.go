package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
)

// A store with areas, area-grouped + completed campaigns, and a loose
// under-area quest survives Save → Load → Save → Load with nothing dropped.
func TestRoundTripPreservesAreas(t *testing.T) {
	done := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	orig := &Store{
		Areas: []model.Area{
			{ID: "b1", Name: "Platform", Icon: "⚑"},
			{ID: "b2", Name: "Home"},
		},
		Projects: []model.Project{
			{ID: "p1", Name: "Migrate scan-stream", AreaID: "b1"},
			{ID: "p2", Name: "Old launch", AreaID: "b1", CompletedAt: &done},
			{ID: "p3", Name: "ungrouped campaign"}, // no area
		},
		Quests: []model.Quest{
			{ID: "q1", Title: "Fix the parser", ProjectID: "p1", Status: model.StatusActive},
			{ID: "q2", Title: "Answer the on-call page", AreaID: "b1"}, // loose under area
			{ID: "q3", Title: "Unsorted"},                              // questboard
		},
	}
	path := filepath.Join(t.TempDir(), "data.json")

	if err := Save(path, orig); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(path, loaded); err != nil {
		t.Fatal(err)
	}
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}

	if len(s.Areas) != 2 || s.Areas[0].Name != "Platform" || s.Areas[0].Icon != "⚑" || s.Areas[1].Name != "Home" {
		t.Fatalf("areas dropped/changed: %+v", s.Areas)
	}
	proj := map[string]model.Project{}
	for _, p := range s.Projects {
		proj[p.ID] = p
	}
	if proj["p1"].AreaID != "b1" {
		t.Fatalf("p1 areaID lost: %q", proj["p1"].AreaID)
	}
	if p2 := proj["p2"]; !p2.IsCompleted() || p2.CompletedAt == nil || !p2.CompletedAt.Equal(done) {
		t.Fatalf("p2 completion lost: %+v", p2.CompletedAt)
	}
	if proj["p3"].AreaID != "" {
		t.Fatalf("p3 should stay ungrouped, got %q", proj["p3"].AreaID)
	}
	quest := map[string]model.Quest{}
	for _, q := range s.Quests {
		quest[q.ID] = q
	}
	if quest["q2"].AreaID != "b1" {
		t.Fatalf("q2 areaID lost: %q", quest["q2"].AreaID)
	}
	if q2 := quest["q2"]; q2.InQuestboard() {
		t.Fatal("a loose-under-area quest must not count as Questboard")
	}
	if q3 := quest["q3"]; !q3.InQuestboard() {
		t.Fatal("q3 (no project, no area) should be in the Questboard")
	}
}

// Data written before Areas existed loads cleanly: no areas, campaigns
// ungrouped and not completed, existing quests preserved, no error.
func TestLoadPreAreaData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	old := `{
	  "projects": [{"id":"p1","name":"Homestead","archived":false,"body":[]}],
	  "quests": [{"id":"q1","title":"Repair the phial","type":"main","status":"","projectId":"p1","body":[],"createdAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z"}]
	}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Areas) != 0 {
		t.Fatalf("pre-area data should have no areas, got %d", len(s.Areas))
	}
	if s.Projects[0].AreaID != "" || s.Projects[0].IsCompleted() {
		t.Fatal("pre-area campaign should be ungrouped and not completed")
	}
	if s.Quests[0].AreaID != "" || s.Quests[0].Title != "Repair the phial" {
		t.Fatal("pre-area quest data lost")
	}
}

// Data that ALREADY carries the new area fields (not just our own Save output)
// parses correctly — the migration-against-new-format check.
func TestLoadNewFormatAreaData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	newFmt := `{
	  "banners": [{"id":"b1","name":"Platform","icon":"⚑"}],
	  "projects": [{"id":"p1","name":"Migrate","bannerId":"b1","completedAt":"2026-09-01T10:00:00Z","body":[]}],
	  "quests": [{"id":"q1","title":"Loose","bannerId":"b1","body":[]}]
	}`
	if err := os.WriteFile(path, []byte(newFmt), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Areas) != 1 || s.Areas[0].Name != "Platform" || s.Areas[0].Icon != "⚑" {
		t.Fatalf("area not loaded: %+v", s.Areas)
	}
	if s.Projects[0].AreaID != "b1" || !s.Projects[0].IsCompleted() {
		t.Fatal("campaign area/completion not loaded")
	}
	if s.Quests[0].AreaID != "b1" || s.Quests[0].InQuestboard() {
		t.Fatal("loose under-area quest not loaded correctly")
	}
}

// Areas are still written under their original on-disk keys ("banners",
// "bannerId") — the Go names were renamed, the wire format must not be.
func TestAreaWireKeysUnchanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	s := &Store{
		Areas:    []model.Area{{ID: "b1", Name: "Platform"}},
		Projects: []model.Project{{ID: "p1", Name: "Migrate", AreaID: "b1"}},
		Quests:   []model.Quest{{ID: "q1", Title: "Loose", AreaID: "b1"}},
	}
	if err := Save(path, s); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Banners  []map[string]any `json:"banners"`
		Projects []map[string]any `json:"projects"`
		Quests   []map[string]any `json:"quests"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Banners) != 1 {
		t.Fatalf(`areas not written under "banners": %s`, raw)
	}
	if doc.Projects[0]["bannerId"] != "b1" || doc.Quests[0]["bannerId"] != "b1" {
		t.Fatalf(`area ids not written under "bannerId": %s`, raw)
	}
}
