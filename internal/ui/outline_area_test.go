package ui

import (
	"testing"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
	"github.com/mawolkmer-dandy/quests-tui/internal/store"
)

// The campaigns directory groups campaigns under their Area, renders an area
// header + a "+ New Area" affordance, and lists ungrouped campaigns too.
func TestCampaignRowsGroupByArea(t *testing.T) {
	s := &store.Store{
		Areas: []model.Area{{ID: "b1", Name: "Platform"}},
		Projects: []model.Project{
			{ID: "p1", Name: "Migrate", AreaID: "b1"},
			{ID: "p2", Name: "Loose campaign"},
		},
	}
	rows := SectionContent(s, "campaigns", map[string]bool{})

	areaIdx, p1Idx, p2Idx := -1, -1, -1
	sawNewArea := false
	for i, r := range rows {
		switch {
		case r.Kind == RowArea && r.AreaID == "b1":
			areaIdx = i
		case r.Kind == RowNewArea:
			sawNewArea = true
		case r.Kind == RowProject && r.ProjectID == "p1":
			p1Idx = i
		case r.Kind == RowProject && r.ProjectID == "p2":
			p2Idx = i
		}
	}
	if areaIdx < 0 || p1Idx < 0 || p2Idx < 0 || !sawNewArea {
		t.Fatalf("missing rows: area=%d p1=%d p2=%d newArea=%v", areaIdx, p1Idx, p2Idx, sawNewArea)
	}
	if p1Idx < areaIdx {
		t.Fatalf("the area's campaign should render below its header (area=%d, p1=%d)", areaIdx, p1Idx)
	}
}

// A collapsed area hides its campaigns (keyed by area ID in collapsedProjects).
func TestCampaignRowsCollapsedAreaHidesCampaigns(t *testing.T) {
	s := &store.Store{
		Areas:    []model.Area{{ID: "b1", Name: "Platform"}},
		Projects: []model.Project{{ID: "p1", Name: "Migrate", AreaID: "b1"}},
	}
	rows := SectionContent(s, "campaigns", map[string]bool{"b1": true})
	for _, r := range rows {
		if r.Kind == RowProject && r.ProjectID == "p1" {
			t.Fatal("a collapsed area must not show its campaigns")
		}
	}
}
