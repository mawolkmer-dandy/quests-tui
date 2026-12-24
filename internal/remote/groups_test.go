package remote

import (
	"reflect"
	"testing"
	"time"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
	"github.com/mawolkmer-dandy/quests-tui/internal/store"
)

func groupSeed() *store.Store {
	return &store.Store{
		Areas:    []model.Area{{ID: "a1", Name: "One"}, {ID: "a2", Name: "Two"}},
		Projects: []model.Project{{ID: "c1", Name: "First", AreaID: "a1"}, {ID: "c2", Name: "Second", AreaID: "a1"}, {ID: "c3", Name: "Third"}},
		Quests: []model.Quest{
			{ID: "q1", Title: "In c1", ProjectID: "c1", AreaID: "a1", Body: []model.BodyLine{{ID: "l", Text: "- keep me", Done: true}}, JiraCodes: []string{"ABC-1"}, Runes: []string{"f1", "f2"},
				PRs: []model.PRLink{{Repo: "o/r", Code: "#7"}}, Lookouts: []model.Lookout{{URL: "https://hex.tech/x"}}, Tracks: []model.Track{{Event: "Opened"}, {Event: "Closed"}}},
			{ID: "q2", Title: "Loose in a1", AreaID: "a1"},
			{ID: "q3", Title: "In c3", ProjectID: "c3"},
			{ID: "q4", Title: "Board"},
		},
	}
}

func apply(t *testing.T, s *store.Store, c Command) bool {
	t.Helper()
	dir := t.TempDir()
	c.CreatedAt = time.Now()
	enqueue(t, dir, c)
	return Drain(dir, s).Changed
}

func ids[T any](list []T, id func(T) string) (out []string) {
	for _, x := range list {
		out = append(out, id(x))
	}
	return out
}

func TestMove(t *testing.T) {
	order := func(s *store.Store) []string { return ids(s.Quests, func(q model.Quest) string { return q.ID }) }
	for _, tc := range []struct {
		item, before string
		want         []string
		changed      bool
	}{
		{"q3", "q1", []string{"q3", "q1", "q2", "q4"}, true},
		{"q1", "q4", []string{"q2", "q3", "q1", "q4"}, true},
		{"q1", "", []string{"q2", "q3", "q4", "q1"}, true},
		{"q1", "q2", []string{"q1", "q2", "q3", "q4"}, false},
		{"q4", "", []string{"q1", "q2", "q3", "q4"}, false},
		{"nope", "q1", []string{"q1", "q2", "q3", "q4"}, false},
		{"q1", "nope", []string{"q1", "q2", "q3", "q4"}, false},
	} {
		s := groupSeed()
		before := groupSeed().Quests[0]
		if got := apply(t, s, Command{Op: OpMove, Kind: "quest", ItemID: tc.item, BeforeID: tc.before}); got != tc.changed || !reflect.DeepEqual(order(s), tc.want) {
			t.Errorf("move %s before %q: changed=%v %v, want %v %v", tc.item, tc.before, got, order(s), tc.changed, tc.want)
		}
		if q := findQuest(s, "q1"); !reflect.DeepEqual(*q, before) {
			t.Errorf("moving changed the quest itself: %+v", q)
		}
	}
	s := groupSeed()
	apply(t, s, Command{Op: OpMove, Kind: "campaign", ItemID: "c2", BeforeID: "c1"})
	apply(t, s, Command{Op: OpMove, Kind: "area", ItemID: "a1"})
	if s.Projects[0].ID != "c2" || s.Areas[1].ID != "a1" {
		t.Fatalf("campaigns and areas: %+v %+v", s.Projects, s.Areas)
	}
}

func TestDeleteCampaignKeepsItsQuestsUnlessAsked(t *testing.T) {
	s := groupSeed()
	was := s.Quests[0]
	if !apply(t, s, Command{Op: OpDeleteCampaign, ProjectID: "c1"}) || findProject(s, "c1") != nil || len(s.Quests) != 4 {
		t.Fatalf("campaign gone, quests kept: %+v", s)
	}
	was.ProjectID = ""
	if q := findQuest(s, "q1"); !reflect.DeepEqual(*q, was) {
		t.Fatalf("only the campaign should change: %+v", q)
	}
	s = groupSeed()
	apply(t, s, Command{Op: OpDeleteCampaign, ProjectID: "c1", WithQuests: true})
	if findQuest(s, "q1") != nil || len(s.Quests) != 3 {
		t.Fatalf("with its quests: %+v", s.Quests)
	}
	if apply(t, s, Command{Op: OpDeleteCampaign, ProjectID: "c1", WithQuests: true}) {
		t.Fatal("a replay changed something")
	}
}

func TestAreas(t *testing.T) {
	s := groupSeed()
	apply(t, s, Command{Op: OpNewArea, AreaID: "a3", Title: " Three "})
	apply(t, s, Command{Op: OpRenameArea, AreaID: "a2", Title: "Deux"})
	apply(t, s, Command{Op: OpRenameCampaign, ProjectID: "c3", Title: "Troisieme"})
	if len(s.Areas) != 3 || s.Areas[2].Name != "Three" || s.Areas[1].Name != "Deux" || s.Projects[2].Name != "Troisieme" {
		t.Fatalf("%+v %+v", s.Areas, s.Projects)
	}
	apply(t, s, Command{Op: OpDeleteArea, AreaID: "a1"})
	if hasArea(s, "a1") || len(s.Projects) != 3 || len(s.Quests) != 4 || s.Projects[0].AreaID != "" || findQuest(s, "q2").AreaID != "" || findQuest(s, "q1").ProjectID != "c1" {
		t.Fatalf("deleting an area must not delete work: %+v", s)
	}
}

func TestCampaignArea(t *testing.T) {
	s := groupSeed()
	apply(t, s, Command{Op: OpCampaignArea, ProjectID: "c1", AreaID: "a2"})
	if s.Projects[0].AreaID != "a2" || findQuest(s, "q1").AreaID != "a2" || findQuest(s, "q2").AreaID != "a1" {
		t.Fatalf("campaign and its quests move: %+v %+v", s.Projects, s.Quests)
	}
	if apply(t, s, Command{Op: OpCampaignArea, ProjectID: "c1", AreaID: "gone"}) || s.Projects[0].AreaID != "a2" {
		t.Fatal("a missing area changed something")
	}
	apply(t, s, Command{Op: OpCampaignArea, ProjectID: "c1"})
	if s.Projects[0].AreaID != "" {
		t.Fatal("ungrouping failed")
	}
}

func TestFlagsAndUnlink(t *testing.T) {
	s := groupSeed()
	apply(t, s, Command{Op: OpFlags, QuestID: "q1", Values: []string{"f2", "f3"}})
	if q := findQuest(s, "q1"); !reflect.DeepEqual(q.Runes, []string{"f1", "f2", "f3"}) {
		t.Fatalf("flags: %v", q.Runes)
	}
	for kind, v := range map[string]string{"flag": "f1", "jira": "ABC-1", "pr": "o/r#7", "dashboard": "https://hex.tech/x", "event": "Opened"} {
		if !apply(t, s, Command{Op: OpUnlink, QuestID: "q1", Kind: kind, Values: []string{v}}) {
			t.Errorf("unlink %s %s changed nothing", kind, v)
		}
	}
	q := findQuest(s, "q1")
	if !reflect.DeepEqual(q.Runes, []string{"f2", "f3"}) || q.JiraCodes != nil || q.PRs != nil || q.Lookouts != nil || len(q.Tracks) != 1 || !reflect.DeepEqual(q.DismissedTracks, []string{"Opened"}) || len(q.Body) != 1 {
		t.Fatalf("after unlinking: %+v", q)
	}
}

func TestGroupCommandsValidate(t *testing.T) {
	for _, c := range []Command{
		{Op: OpMove, Kind: "banner", ItemID: "x"}, {Op: OpMove, Kind: "quest"}, {Op: OpMove, Kind: "quest", ItemID: "x", BeforeID: "x"},
		{Op: OpNewArea, AreaID: "a"}, {Op: OpRenameArea, Title: "x"}, {Op: OpDeleteArea}, {Op: OpDeleteCampaign}, {Op: OpRenameCampaign, ProjectID: "c"},
		{Op: OpFlags, QuestID: "q"}, {Op: OpFlags, QuestID: "q", Values: []string{"has space"}}, {Op: OpUnlink, QuestID: "q", Kind: "flags", Values: []string{"x"}}, {Op: OpUnlink, Kind: "flag", Values: []string{"x"}},
	} {
		if c.Validate() == nil {
			t.Errorf("accepted %+v", c)
		}
	}
}
