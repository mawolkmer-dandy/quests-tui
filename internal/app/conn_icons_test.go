package app

import (
	"strings"
	"testing"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
	"github.com/mawolkmer-dandy/quests-tui/internal/ui"
)

// The Tavern emblem cluster leads with connIconLead after the title and
// separates emblems with connIconGap, so a stack of them doesn't read as one
// solid run of touching glyphs.
func TestConnectionIconsSpacing(t *testing.T) {
	ui.Init(true)
	m := &Model{}
	q := &model.Quest{ID: "q1", Runes: []string{"flag_a", "flag_b", "flag_c"}}

	plain := ansiRE.ReplaceAllString(m.connectionIcons(q), "")
	e := connEmblem(linkRune)
	want := connIconLead + e + connIconGap + e + connIconGap + e
	if plain != want {
		t.Fatalf("cluster spacing = %q, want %q", plain, want)
	}
}

// Camp (wilds) keeps the row calm: one emblem plus a muted "+k" overflow, never
// the full spaced-out cluster.
func TestConnectionIconsCampCollapses(t *testing.T) {
	ui.Init(true)
	m := &Model{wilds: true}
	q := &model.Quest{ID: "q1", Runes: []string{"flag_a", "flag_b", "flag_c"}}

	got := m.connectionIcons(q)
	if !strings.Contains(got, "+2") {
		t.Fatalf("Camp should collapse to a +k overflow, got %q", got)
	}
	if strings.Contains(got, connEmblem(linkRune)+connIconGap+connEmblem(linkRune)) {
		t.Fatalf("Camp must not show the full cluster, got %q", got)
	}
}
