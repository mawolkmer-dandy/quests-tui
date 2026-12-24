package remote

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
	"github.com/mawolkmer-dandy/quests-tui/internal/store"
)

func seed() *store.Store {
	return &store.Store{Quests: []model.Quest{{
		ID:    "q1",
		Title: "Quest",
		Body: []model.BodyLine{
			{ID: "h1", Text: "# Heading"},
			{ID: "o1", Text: "- First"},
			{ID: "o2", Text: "- Second", Done: true},
			{ID: "t1", Text: "plain text"},
		},
	}}}
}

func enqueue(t *testing.T, dir string, c Command) {
	t.Helper()
	c.ID = store.NewID()
	c.CreatedAt = time.Now()
	if err := Enqueue(dir, c); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
}

func spooled(t *testing.T, dir string) int {
	t.Helper()
	entries, err := os.ReadDir(Dir(dir))
	if err != nil {
		t.Fatalf("read spool: %v", err)
	}
	return len(entries)
}

func TestDrainSetsObjectiveAndUndo(t *testing.T) {
	dir := t.TempDir()
	s := seed()

	enqueue(t, dir, Command{Op: OpObjective, QuestID: "q1", LineID: "o1", Done: true})
	res := Drain(dir, s)
	if !res.Changed || res.Completed != 1 || !s.Quests[0].Body[1].Done {
		t.Fatalf("done: got %+v, line done=%v", res, s.Quests[0].Body[1].Done)
	}
	if spooled(t, dir) != 0 {
		t.Fatalf("spool not emptied")
	}

	enqueue(t, dir, Command{Op: OpObjective, QuestID: "q1", LineID: "o1", Done: false})
	res = Drain(dir, s)
	if !res.Changed || res.Completed != 0 || s.Quests[0].Body[1].Done {
		t.Fatalf("undo: got %+v, line done=%v", res, s.Quests[0].Body[1].Done)
	}
}

func TestDrainReplayIsHarmless(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	enqueue(t, dir, Command{Op: OpObjective, QuestID: "q1", LineID: "o2", Done: true})
	if res := Drain(dir, s); res.Changed {
		t.Fatalf("already done line reported a change: %+v", res)
	}
}

func TestDrainIgnoresNonObjectivesAndMissingQuests(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	enqueue(t, dir, Command{Op: OpObjective, QuestID: "q1", LineID: "h1", Done: true})
	enqueue(t, dir, Command{Op: OpObjective, QuestID: "q1", LineID: "t1", Done: true})
	enqueue(t, dir, Command{Op: OpObjective, QuestID: "nope", LineID: "o1", Done: true})
	if res := Drain(dir, s); res.Changed {
		t.Fatalf("expected no change, got %+v", res)
	}
	if s.Quests[0].Body[0].Done || s.Quests[0].Body[3].Done {
		t.Fatalf("non-objective line changed")
	}
	if spooled(t, dir) != 0 {
		t.Fatalf("dropped commands stayed in the spool")
	}
}

func TestDrainRemovesJunk(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(Dir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(Dir(dir), "bad.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	Drain(dir, seed())
	if spooled(t, dir) != 0 {
		t.Fatalf("junk file not removed")
	}
}

func TestDrainOpen(t *testing.T) {
	dir := t.TempDir()
	enqueue(t, dir, Command{Op: OpOpen, QuestID: "q1"})
	res := Drain(dir, seed())
	if res.Changed || len(res.Open) != 1 || res.Open[0] != "q1" {
		t.Fatalf("open: got %+v", res)
	}
}

func TestEnqueueValidates(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []Command{
		{ID: "a", Op: OpObjective, QuestID: "q1"},
		{ID: "b", Op: "toggle", QuestID: "q1"},
		{ID: "c", Op: OpOpen},
	} {
		if err := Enqueue(dir, c); err == nil {
			t.Fatalf("expected %+v to be rejected", c)
		}
	}
}

// A spool file written by hand (temp + rename, no CLI) in this shape applies; a temp file waits.
func TestDrainAcceptsHandWrittenSpoolFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(Dir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	payload := `{"id":"mhcq1x2abc123","op":"objective","questId":"q1","lineId":"o1","done":true,"createdAt":"2026-10-30T18:04:05.123Z"}`
	if err := os.WriteFile(filepath.Join(Dir(dir), "mhcq1x2abc123.json"), []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(Dir(dir), ".mhcq1x2abd.json.tmp"), []byte(`{"op":`), 0o644); err != nil {
		t.Fatal(err)
	}
	s := seed()
	res := Drain(dir, s)
	if !res.Changed || !s.Quests[0].Body[1].Done {
		t.Fatalf("hand-written spool file not applied: %+v", res)
	}
	if spooled(t, dir) != 1 {
		t.Fatalf("expected only the in-progress temp file to remain")
	}
}

func TestDrainLinksPRs(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	s.Quests[0].PRs = []model.PRLink{{Code: "#101", Repo: "owner/webapp"}}

	enqueue(t, dir, Command{Op: OpPRs, QuestID: "q1", PRs: []string{"owner/webapp#101", "owner/webapp#102", "owner/other.repo#9"}})
	res := Drain(dir, s)
	want := []model.PRLink{
		{Code: "#101", Repo: "owner/webapp"},
		{Code: "#102", Repo: "owner/webapp"},
		{Code: "#9", Repo: "owner/other.repo"},
	}
	got := s.Quests[0].PRs
	if !res.Changed || len(got) != len(want) {
		t.Fatalf("link: got %+v, prs %+v", res, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("pr %d: got %+v want %+v", i, got[i], want[i])
		}
	}
	if len(res.NewPRs) != 2 || res.NewPRs[0] != "#102" || res.NewPRs[1] != "#9" {
		t.Fatalf("new PRs: got %v", res.NewPRs)
	}
	if s.Quests[0].UpdatedAt.IsZero() {
		t.Fatalf("UpdatedAt not touched")
	}
	if spooled(t, dir) != 0 {
		t.Fatalf("spool not emptied")
	}
}

func TestDrainPRsReplayIsHarmless(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	c := Command{Op: OpPRs, QuestID: "q1", PRs: []string{"owner/webapp#1", "owner/webapp#1"}}
	enqueue(t, dir, c)
	if res := Drain(dir, s); !res.Changed || len(s.Quests[0].PRs) != 1 {
		t.Fatalf("first drain: got %+v, prs %+v", res, s.Quests[0].PRs)
	}
	stamp := s.Quests[0].UpdatedAt
	enqueue(t, dir, c)
	res := Drain(dir, s)
	if res.Changed || len(res.NewPRs) != 0 || len(s.Quests[0].PRs) != 1 {
		t.Fatalf("replay changed: got %+v, prs %+v", res, s.Quests[0].PRs)
	}
	if !s.Quests[0].UpdatedAt.Equal(stamp) {
		t.Fatalf("replay touched UpdatedAt")
	}
}

func TestDrainPRsMissingQuest(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	enqueue(t, dir, Command{Op: OpPRs, QuestID: "nope", PRs: []string{"owner/webapp#1"}})
	if res := Drain(dir, s); res.Changed || len(res.NewPRs) != 0 || len(s.Quests[0].PRs) != 0 {
		t.Fatalf("missing quest: got %+v", res)
	}
	if spooled(t, dir) != 0 {
		t.Fatalf("dropped command stayed in the spool")
	}
}

func TestEnqueueRejectsBadPRRefs(t *testing.T) {
	dir := t.TempDir()
	for _, prs := range [][]string{
		nil,
		{"#123"},
		{"owner#123"},
		{"owner/webapp"},
		{"owner/webapp#"},
		{"owner/webapp#12a"},
		{"https://github.com/owner/webapp/pull/123"},
		{"owner/webapp#1", "bogus"},
	} {
		c := Command{ID: "p", Op: OpPRs, QuestID: "q1", PRs: prs}
		if err := c.Validate(); err == nil {
			t.Fatalf("expected %v to be invalid", prs)
		}
		if err := Enqueue(dir, c); err == nil {
			t.Fatalf("expected %v to be rejected", prs)
		}
	}
	if _, err := os.Stat(Dir(dir)); err == nil && spooled(t, dir) != 0 {
		t.Fatalf("rejected command was spooled")
	}
}

func bodyTexts(q model.Quest) []string {
	out := make([]string, len(q.Body))
	for i, l := range q.Body {
		out[i] = l.Text
	}
	return out
}

func sameTexts(t *testing.T, got model.Quest, want ...string) {
	t.Helper()
	g := bodyTexts(got)
	if len(g) != len(want) {
		t.Fatalf("body = %q, want %q", g, want)
	}
	for i := range want {
		if g[i] != want[i] {
			t.Fatalf("body = %q, want %q", g, want)
		}
	}
}

func TestValidateNewOps(t *testing.T) {
	valid := []Command{
		{Op: OpAddObjective, QuestID: "q1", LineID: "n1", Text: "Do it"},
		{Op: OpAddObjective, QuestID: "q1", LineID: "n1", Text: "Do it", Heading: "h1"},
		{Op: OpEditLine, QuestID: "q1", LineID: "o1", Text: "New"},
		{Op: OpRemoveLine, QuestID: "q1", LineID: "o1"},
		{Op: OpRename, QuestID: "q1", Title: "New title"},
		{Op: OpStatus, QuestID: "q1", Status: "open"},
		{Op: OpStatus, QuestID: "q1", Status: "active"},
		{Op: OpStatus, QuestID: "q1", Status: "done"},
		{Op: OpStatus, QuestID: "q1", Status: "canceled"},
		{Op: OpNew, QuestID: "nq", Title: "Fresh"},
		{Op: OpNew, QuestID: "nq", Title: "Fresh", Type: "main", ProjectID: "c1"},
	}
	for _, c := range valid {
		if err := c.Validate(); err != nil {
			t.Fatalf("%+v: unexpected error %v", c, err)
		}
	}
	invalid := []Command{
		{Op: OpAddObjective, QuestID: "q1", Text: "no line id"},
		{Op: OpAddObjective, QuestID: "q1", LineID: "n1", Text: "  "},
		{Op: OpAddObjective, QuestID: "q1", LineID: "n1", Text: "two\nlines"},
		{Op: OpEditLine, QuestID: "q1", Text: "no line id"},
		{Op: OpEditLine, QuestID: "q1", LineID: "o1"},
		{Op: OpRemoveLine, QuestID: "q1"},
		{Op: OpRename, QuestID: "q1"},
		{Op: OpRename, QuestID: "q1", Title: "a\rb"},
		{Op: OpStatus, QuestID: "q1"},
		{Op: OpStatus, QuestID: "q1", Status: "paused"},
		{Op: OpStatus, QuestID: "q1", Status: "archived"},
		{Op: OpNew, QuestID: "nq"},
		{Op: OpNew, QuestID: "nq", Title: "x", Type: "epic"},
		{Op: OpNew, Title: "no id"},
		{Op: OpRename, Title: "no quest"},
	}
	dir := t.TempDir()
	for _, c := range invalid {
		if err := c.Validate(); err == nil {
			t.Fatalf("expected %+v to be invalid", c)
		}
		c.ID = "x"
		if err := Enqueue(dir, c); err == nil {
			t.Fatalf("expected %+v to be rejected by Enqueue", c)
		}
	}
}

func TestDrainAddObjectiveAtEnd(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	s.Quests[0].Body = append(s.Quests[0].Body, model.BodyLine{ID: "blank", Text: ""})
	enqueue(t, dir, Command{Op: OpAddObjective, QuestID: "q1", LineID: "n1", Text: "  Ship it "})
	res := Drain(dir, s)
	if !res.Changed || s.Quests[0].UpdatedAt.IsZero() {
		t.Fatalf("add: got %+v", res)
	}
	sameTexts(t, s.Quests[0], "# Heading", "- First", "- Second", "plain text", "- Ship it", "")
	if l := s.Quests[0].Body[4]; l.ID != "n1" || l.Done {
		t.Fatalf("new line = %+v, want pending n1", l)
	}
}

func TestDrainAddObjectiveUnderHeading(t *testing.T) {
	dir := t.TempDir()
	s := &store.Store{Quests: []model.Quest{{ID: "q1", Body: []model.BodyLine{
		{ID: "h1", Text: "# Plan", Indent: 1},
		{ID: "o1", Text: "- a", Indent: 1},
		{ID: "b1", Text: ""},
		{ID: "h2", Text: "# Later"},
		{ID: "o2", Text: "- z"},
	}}}}
	enqueue(t, dir, Command{Op: OpAddObjective, QuestID: "q1", LineID: "n1", Text: "by id", Heading: "h1"})
	enqueue(t, dir, Command{Op: OpAddObjective, QuestID: "q1", LineID: "n2", Text: "by text", Heading: "later"})
	enqueue(t, dir, Command{Op: OpAddObjective, QuestID: "q1", LineID: "n3", Text: "unknown heading", Heading: "nope"})
	enqueue(t, dir, Command{Op: OpAddObjective, QuestID: "q1", LineID: "n4", Text: "not a heading id", Heading: "o1"})
	if res := Drain(dir, s); !res.Changed {
		t.Fatalf("expected a change")
	}
	sameTexts(t, s.Quests[0], "# Plan", "- a", "- by id", "", "# Later", "- z", "- by text", "- unknown heading", "- not a heading id")
	if s.Quests[0].Body[2].Indent != 1 {
		t.Fatalf("objective under an indented heading should share its indent, got %d", s.Quests[0].Body[2].Indent)
	}
}

func TestDrainAddObjectiveReplayIsHarmless(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	c := Command{ID: "n1", Op: OpAddObjective, QuestID: "q1", LineID: "n1", Text: "Once", CreatedAt: time.Now()}
	for i := 0; i < 2; i++ {
		if err := Enqueue(dir, c); err != nil {
			t.Fatal(err)
		}
		res := Drain(dir, s)
		if res.Changed != (i == 0) {
			t.Fatalf("drain %d: changed=%v", i, res.Changed)
		}
	}
	if len(s.Quests[0].Body) != 5 {
		t.Fatalf("replay duplicated the objective: %q", bodyTexts(s.Quests[0]))
	}
}

func TestDrainEditLineKeepsKindAndState(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	s.Quests[0].Body[2].Indent = 2
	enqueue(t, dir, Command{Op: OpEditLine, QuestID: "q1", LineID: "h1", Text: "Renamed heading"})
	enqueue(t, dir, Command{Op: OpEditLine, QuestID: "q1", LineID: "o2", Text: "Second, reworded"})
	enqueue(t, dir, Command{Op: OpEditLine, QuestID: "q1", LineID: "t1", Text: "new note"})
	if res := Drain(dir, s); !res.Changed {
		t.Fatalf("expected a change")
	}
	sameTexts(t, s.Quests[0], "# Renamed heading", "- First", "- Second, reworded", "new note")
	if l := s.Quests[0].Body[2]; l.ID != "o2" || !l.Done || l.Indent != 2 {
		t.Fatalf("edit disturbed the line's id/done/indent: %+v", l)
	}
}

func TestDrainEditLineDropsKindChangesMissingAndReplays(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	enqueue(t, dir, Command{Op: OpEditLine, QuestID: "q1", LineID: "t1", Text: "- sneaky objective"})
	enqueue(t, dir, Command{Op: OpEditLine, QuestID: "q1", LineID: "t1", Text: "# sneaky heading"})
	enqueue(t, dir, Command{Op: OpEditLine, QuestID: "q1", LineID: "gone", Text: "x"})
	enqueue(t, dir, Command{Op: OpEditLine, QuestID: "q1", LineID: "o1", Text: "First"})
	enqueue(t, dir, Command{Op: OpEditLine, QuestID: "nope", LineID: "o1", Text: "x"})
	if res := Drain(dir, s); res.Changed {
		t.Fatalf("expected no change, got %+v", res)
	}
	sameTexts(t, s.Quests[0], "# Heading", "- First", "- Second", "plain text")
	if !s.Quests[0].UpdatedAt.IsZero() {
		t.Fatalf("a no-op touched UpdatedAt")
	}
}

func TestDrainRemoveLine(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	enqueue(t, dir, Command{Op: OpRemoveLine, QuestID: "q1", LineID: "o1"})
	if res := Drain(dir, s); !res.Changed {
		t.Fatalf("expected a change")
	}
	sameTexts(t, s.Quests[0], "# Heading", "- Second", "plain text")

	enqueue(t, dir, Command{Op: OpRemoveLine, QuestID: "q1", LineID: "o1"})
	if res := Drain(dir, s); res.Changed {
		t.Fatalf("removing a removed line reported a change")
	}
	for _, id := range []string{"h1", "o2", "t1"} {
		enqueue(t, dir, Command{Op: OpRemoveLine, QuestID: "q1", LineID: id})
	}
	Drain(dir, s)
	if len(s.Quests[0].Body) != 0 {
		t.Fatalf("body not emptied: %q", bodyTexts(s.Quests[0]))
	}
}

func TestDrainRename(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	enqueue(t, dir, Command{Op: OpRename, QuestID: "q1", Title: "  Better name "})
	if res := Drain(dir, s); !res.Changed || s.Quests[0].Title != "Better name" {
		t.Fatalf("rename: got %+v, title %q", res, s.Quests[0].Title)
	}
	enqueue(t, dir, Command{Op: OpRename, QuestID: "q1", Title: "Better name"})
	if res := Drain(dir, s); res.Changed {
		t.Fatalf("replayed rename reported a change")
	}
}

func TestDrainStatus(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	s.Quests[0].ProjectID = "c1"
	q := &s.Quests[0]

	enqueue(t, dir, Command{Op: OpStatus, QuestID: "q1", Status: "active"})
	if res := Drain(dir, s); !res.Changed || q.Status != model.StatusActive || q.CompletedAt != nil {
		t.Fatalf("active: got %+v, status %q", res, q.Status)
	}
	enqueue(t, dir, Command{Op: OpStatus, QuestID: "q1", Status: "done"})
	if res := Drain(dir, s); !res.Changed || q.Status != model.StatusDone || q.CompletedAt == nil {
		t.Fatalf("done: got %+v, status %q", res, q.Status)
	}
	stamp := *q.CompletedAt
	enqueue(t, dir, Command{Op: OpStatus, QuestID: "q1", Status: "done"})
	if res := Drain(dir, s); res.Changed || !q.CompletedAt.Equal(stamp) {
		t.Fatalf("replayed done changed the quest: %+v", res)
	}
	enqueue(t, dir, Command{Op: OpStatus, QuestID: "q1", Status: "canceled"})
	if res := Drain(dir, s); !res.Changed || q.Status != model.StatusCanceled || q.CompletedAt == nil {
		t.Fatalf("canceled: got %+v, status %q", res, q.Status)
	}
	enqueue(t, dir, Command{Op: OpStatus, QuestID: "q1", Status: "open"})
	if res := Drain(dir, s); !res.Changed || q.Status != model.StatusOpen || q.CompletedAt != nil {
		t.Fatalf("open: got %+v, status %q", res, q.Status)
	}
}

func TestDrainStatusQuestboardOnlyTakesOpen(t *testing.T) {
	dir := t.TempDir()
	s := seed() // no campaign or area: on the Questboard
	for _, st := range []string{"active", "done", "canceled"} {
		enqueue(t, dir, Command{Op: OpStatus, QuestID: "q1", Status: st})
	}
	if res := Drain(dir, s); res.Changed || s.Quests[0].Status != model.StatusOpen {
		t.Fatalf("Questboard quest took a status: %+v, %q", res, s.Quests[0].Status)
	}
}

func TestDrainStatusDoneRecyclesDueRiteOnce(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	q := &s.Quests[0]
	q.ProjectID = "c1"
	today := model.DateOnly(time.Now())
	q.Muster = &today
	q.Recurrence = &model.Recurrence{Every: model.RecurDaily}

	enqueue(t, dir, Command{Op: OpStatus, QuestID: "q1", Status: "done"})
	if res := Drain(dir, s); !res.Changed || q.Status != model.StatusOpen || !q.Muster.After(today) {
		t.Fatalf("due rite: got %+v, status %q, muster %v", res, q.Status, q.Muster)
	}
	next := *q.Muster
	enqueue(t, dir, Command{Op: OpStatus, QuestID: "q1", Status: "done"})
	if res := Drain(dir, s); res.Changed || !q.Muster.Equal(next) {
		t.Fatalf("replay rolled the rite again: %+v, muster %v", res, q.Muster)
	}
}

func TestDrainNewQuest(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	s.Projects = []model.Project{{ID: "c1", Name: "Live"}, {ID: "c2", Name: "Old", Archived: true}}
	enqueue(t, dir, Command{Op: OpNew, QuestID: "n1", Title: " Side one ", ProjectID: "c1"})
	enqueue(t, dir, Command{Op: OpNew, QuestID: "n2", Title: "Main one", Type: "main"})
	enqueue(t, dir, Command{Op: OpNew, QuestID: "n3", Title: "Archived target", ProjectID: "c2"})
	enqueue(t, dir, Command{Op: OpNew, QuestID: "n4", Title: "Missing target", ProjectID: "gone"})
	res := Drain(dir, s)
	if !res.Changed || len(res.Created) != 4 || len(s.Quests) != 5 {
		t.Fatalf("new: got %+v, %d quests", res, len(s.Quests))
	}
	want := []struct {
		id, title, project string
		typ                model.QuestType
	}{
		{"n1", "Side one", "c1", model.QuestTypeSide},
		{"n2", "Main one", "", model.QuestTypeMain},
		{"n3", "Archived target", "", model.QuestTypeSide},
		{"n4", "Missing target", "", model.QuestTypeSide},
	}
	for i, w := range want {
		q := s.Quests[i+1]
		if q.ID != w.id || q.Title != w.title || q.ProjectID != w.project || q.Type != w.typ || q.Status != model.StatusOpen || q.CreatedAt.IsZero() {
			t.Fatalf("quest %d = %+v, want %+v", i, q, w)
		}
	}

	enqueue(t, dir, Command{Op: OpNew, QuestID: "n1", Title: "Side one"})
	if res := Drain(dir, s); res.Changed || len(res.Created) != 0 || len(s.Quests) != 5 {
		t.Fatalf("replayed new duplicated the quest: %+v", res)
	}
}

// A new quest and edits naming it, spooled in order, apply in that order even
// though spool filenames (random ids) sort differently.
func TestDrainAppliesInCreationOrder(t *testing.T) {
	dir := t.TempDir()
	s := &store.Store{}
	base := time.Now()
	for i, c := range []Command{
		{ID: "zzzz", Op: OpNew, QuestID: "zzzz", Title: "Made first"},
		{ID: "mmmm", Op: OpAddObjective, QuestID: "zzzz", LineID: "mmmm", Text: "step"},
		{ID: "aaaa", Op: OpEditLine, QuestID: "zzzz", LineID: "mmmm", Text: "step, edited"},
	} {
		c.CreatedAt = base.Add(time.Duration(i) * time.Millisecond)
		if err := Enqueue(dir, c); err != nil {
			t.Fatal(err)
		}
	}
	res := Drain(dir, s)
	if !res.Changed || len(s.Quests) != 1 {
		t.Fatalf("got %+v, quests %+v", res, s.Quests)
	}
	sameTexts(t, s.Quests[0], "- step, edited")
}

// Remote edits only touch what they name: every other field of the quest
// survives the drain and a Save→Load→Save→Load round trip.
func TestDrainEditsSurviveRoundTrip(t *testing.T) {
	dir := t.TempDir()
	muster := model.DateOnly(time.Now().AddDate(0, 0, 3))
	s := seed()
	q := &s.Quests[0]
	q.ProjectID, q.AreaID, q.Priority = "c1", "b1", model.PriorityHigh
	q.JiraCodes = []string{"ABC-1"}
	q.PRs = []model.PRLink{{Code: "#1", Repo: "o/r"}}
	q.AgentWorkspaces = []string{"term_1"}
	q.Runes = []string{"flag-a"}
	q.BodyLinks = map[string]string{"docs/…": "https://docs.example/x"}
	q.Muster = &muster
	s.Projects = []model.Project{{ID: "c1", Name: "C"}}

	enqueue(t, dir, Command{Op: OpRename, QuestID: "q1", Title: "Renamed"})
	enqueue(t, dir, Command{Op: OpAddObjective, QuestID: "q1", LineID: "n1", Text: "Added", Heading: "h1"})
	enqueue(t, dir, Command{Op: OpEditLine, QuestID: "q1", LineID: "t1", Text: "edited"})
	enqueue(t, dir, Command{Op: OpRemoveLine, QuestID: "q1", LineID: "o1"})
	enqueue(t, dir, Command{Op: OpStatus, QuestID: "q1", Status: "active"})
	enqueue(t, dir, Command{Op: OpNew, QuestID: "nq", Title: "Brand new", ProjectID: "c1", Type: "main"})
	if res := Drain(dir, s); !res.Changed {
		t.Fatalf("expected a change")
	}

	path := filepath.Join(dir, "data.json")
	var got *store.Store
	for i := 0; i < 2; i++ {
		if err := store.Save(path, s); err != nil {
			t.Fatal(err)
		}
		var err error
		if got, err = store.Load(path); err != nil {
			t.Fatal(err)
		}
		s = got
	}
	g := got.Quests[0]
	if g.Title != "Renamed" || g.Status != model.StatusActive || g.Priority != model.PriorityHigh ||
		g.ProjectID != "c1" || g.AreaID != "b1" || len(g.JiraCodes) != 1 || len(g.PRs) != 1 ||
		len(g.AgentWorkspaces) != 1 || len(g.Runes) != 1 || g.BodyLinks["docs/…"] == "" ||
		g.Muster == nil || !g.Muster.Equal(muster) {
		t.Fatalf("round trip lost fields: %+v", g)
	}
	sameTexts(t, g, "# Heading", "- Second", "edited", "- Added")
	if g.Body[1].ID != "o2" || !g.Body[1].Done || g.Body[3].ID != "n1" {
		t.Fatalf("line ids/done lost: %+v", g.Body)
	}
	if len(got.Quests) != 2 || got.Quests[1].ID != "nq" || got.Quests[1].Type != model.QuestTypeMain || got.Quests[1].ProjectID != "c1" {
		t.Fatalf("new quest lost: %+v", got.Quests)
	}
}

func TestValidateEditOps(t *testing.T) {
	bad := []Command{
		{Op: OpType, QuestID: "q1"},
		{Op: OpType, QuestID: "q1", Type: "epic"},
		{Op: OpCampaign, QuestID: "q1"},
		{Op: OpCampaign, QuestID: "q1", ProjectID: "c1", Board: true},
		{Op: OpBody, QuestID: "q1", Lines: []Line{{Text: "- no id"}}},
		{Op: OpBody, QuestID: "q1", Lines: []Line{{ID: "a", Text: "x"}, {ID: "a", Text: "y"}}},
		{Op: OpBody, QuestID: "q1", Lines: []Line{{ID: "a", Text: "two\nlines"}}},
		{Op: OpBody, QuestID: "q1", Lines: []Line{{ID: "a", Text: "x", Indent: -1}}},
	}
	for _, c := range bad {
		if c.Validate() == nil {
			t.Errorf("expected %+v to be invalid", c)
		}
	}
	good := []Command{
		{Op: OpType, QuestID: "q1", Type: "main"},
		{Op: OpCampaign, QuestID: "q1", ProjectID: "c1"},
		{Op: OpCampaign, QuestID: "q1", Board: true},
		{Op: OpBody, QuestID: "q1"},
		{Op: OpBody, QuestID: "q1", Lines: []Line{{ID: "a", Text: ""}, {ID: "b", Text: "- x", Indent: 1}}},
	}
	for _, c := range good {
		if err := c.Validate(); err != nil {
			t.Errorf("expected %+v to be valid: %v", c, err)
		}
	}
}

func TestDrainType(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	s.Quests[0].Type = model.QuestTypeSide
	enqueue(t, dir, Command{Op: OpType, QuestID: "q1", Type: "main"})
	if res := Drain(dir, s); !res.Changed || s.Quests[0].Type != model.QuestTypeMain {
		t.Fatalf("type: got %+v, type %q", res, s.Quests[0].Type)
	}
	enqueue(t, dir, Command{Op: OpType, QuestID: "q1", Type: "main"})
	if res := Drain(dir, s); res.Changed {
		t.Fatalf("replay reported a change")
	}
}

func TestDrainCampaignTakesAreaAndBoardClearsIt(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	s.Projects = []model.Project{{ID: "c1", Name: "C", AreaID: "b1"}, {ID: "c2", Name: "Old", Archived: true}}
	s.Quests[0].Status = model.StatusActive

	enqueue(t, dir, Command{Op: OpCampaign, QuestID: "q1", ProjectID: "c1"})
	if res := Drain(dir, s); !res.Changed || s.Quests[0].ProjectID != "c1" || s.Quests[0].AreaID != "b1" {
		t.Fatalf("file: got %+v, quest %+v", res, s.Quests[0])
	}
	enqueue(t, dir, Command{Op: OpCampaign, QuestID: "q1", ProjectID: "c2"})
	enqueue(t, dir, Command{Op: OpCampaign, QuestID: "q1", ProjectID: "gone"})
	if res := Drain(dir, s); res.Changed || s.Quests[0].ProjectID != "c1" {
		t.Fatalf("archived/missing campaign should be dropped: %+v", s.Quests[0])
	}
	enqueue(t, dir, Command{Op: OpCampaign, QuestID: "q1", Board: true})
	if res := Drain(dir, s); !res.Changed || s.Quests[0].ProjectID != "" || s.Quests[0].AreaID != "" {
		t.Fatalf("board: got %+v, quest %+v", res, s.Quests[0])
	}
	if s.Quests[0].Status != model.StatusActive {
		t.Fatalf("status changed: %q", s.Quests[0].Status)
	}
}

func TestDrainBodyKeepsDoneByIDAndReplays(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	lines := []Line{
		{ID: "n1", Text: "a fresh note"},
		{ID: "t1", Text: "plain text, edited"},
		{ID: "o2", Text: "- Second, reworded", Indent: 1},
		{ID: "o3", Text: "- Third"},
	}
	enqueue(t, dir, Command{Op: OpBody, QuestID: "q1", Lines: lines})
	if res := Drain(dir, s); !res.Changed {
		t.Fatalf("expected a change")
	}
	q := s.Quests[0]
	sameTexts(t, q, "a fresh note", "plain text, edited", "- Second, reworded", "- Third")
	if !q.Body[2].Done || q.Body[2].Indent != 1 || q.Body[3].Done || q.Body[0].ID != "n1" {
		t.Fatalf("done/indent/id wrong: %+v", q.Body)
	}
	enqueue(t, dir, Command{Op: OpBody, QuestID: "q1", Lines: lines})
	if res := Drain(dir, s); res.Changed {
		t.Fatalf("replay reported a change")
	}
}

func TestDrainBodyDropsDoneWhenAnObjectiveBecomesText(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	enqueue(t, dir, Command{Op: OpBody, QuestID: "q1", Lines: []Line{{ID: "o2", Text: "Second, now a note"}, {ID: "o2b", Text: "- back"}}})
	Drain(dir, s)
	if s.Quests[0].Body[0].Done {
		t.Fatalf("a text line kept done: %+v", s.Quests[0].Body)
	}
}

func TestDrainEditOpsSurviveRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	q := &s.Quests[0]
	q.Type, q.Priority, q.JiraCodes = model.QuestTypeSide, model.PriorityHigh, []string{"ABC-1"}
	q.PRs = []model.PRLink{{Code: "#1", Repo: "o/r"}}
	q.BodyLinks = map[string]string{"docs/…": "https://docs.example/x"}
	s.Projects = []model.Project{{ID: "c1", Name: "C", AreaID: "b1"}}

	enqueue(t, dir, Command{Op: OpType, QuestID: "q1", Type: "main"})
	enqueue(t, dir, Command{Op: OpCampaign, QuestID: "q1", ProjectID: "c1"})
	enqueue(t, dir, Command{Op: OpBody, QuestID: "q1", Lines: []Line{{ID: "o2", Text: "- Second"}, {ID: "t1", Text: "see docs/…"}}})
	Drain(dir, s)

	path := filepath.Join(dir, "data.json")
	var got *store.Store
	for i := 0; i < 2; i++ {
		if err := store.Save(path, s); err != nil {
			t.Fatal(err)
		}
		var err error
		if got, err = store.Load(path); err != nil {
			t.Fatal(err)
		}
		s = got
	}
	g := got.Quests[0]
	if g.Type != model.QuestTypeMain || g.ProjectID != "c1" || g.AreaID != "b1" || g.Priority != model.PriorityHigh ||
		len(g.JiraCodes) != 1 || len(g.PRs) != 1 || g.BodyLinks["docs/…"] == "" {
		t.Fatalf("round trip lost fields: %+v", g)
	}
	sameTexts(t, g, "- Second", "see docs/…")
	if !g.Body[0].Done || g.Body[0].ID != "o2" {
		t.Fatalf("line id/done lost: %+v", g.Body)
	}
}

func TestValidateManageOps(t *testing.T) {
	day := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	ok := []Command{
		{Op: OpPriority, QuestID: "q", Priority: "low"},
		{Op: OpPriority, QuestID: "q", Priority: "none"},
		{Op: OpVault, QuestID: "q", Vaulted: true},
		{Op: OpDelete, QuestID: "q"},
		{Op: OpSchedule, QuestID: "q"},
		{Op: OpSchedule, QuestID: "q", Muster: &day, Recurrence: &model.Recurrence{Every: model.RecurWeekly, Interval: 2}},
		{Op: OpNewCampaign, ProjectID: "c", Title: "Docs"},
	}
	for _, c := range ok {
		if err := c.Validate(); err != nil {
			t.Errorf("%+v: %v", c, err)
		}
	}
	bad := []Command{
		{Op: OpPriority, QuestID: "q", Priority: "urgent"},
		{Op: OpSchedule, QuestID: "q", Recurrence: &model.Recurrence{Every: model.RecurDaily}},
		{Op: OpSchedule, QuestID: "q", Muster: &day, Recurrence: &model.Recurrence{Every: "month"}},
		{Op: OpNewCampaign, ProjectID: "c"},
		{Op: OpNewCampaign, Title: "Docs"},
		{Op: OpDelete},
	}
	for _, c := range bad {
		if c.Validate() == nil {
			t.Errorf("%+v: want an error", c)
		}
	}
}

func TestScheduleMatchesThePicker(t *testing.T) {
	sat := time.Date(2026, 12, 19, 15, 0, 0, 0, time.Local) // a Saturday
	date := func(m *time.Time) string { return m.Format("2006-01-02") }
	cases := map[string]string{"today": "2026-12-19", "tomorrow": "2026-12-20", "nextmon": "2026-12-21", "week": "2026-12-26", "weekdays": "2026-12-21", "biweekly": "2026-12-19"}
	for name, want := range cases {
		m, _, ok := Schedule(name, sat)
		if !ok || date(m) != want {
			t.Errorf("%s: got %v, want %s", name, m, want)
		}
	}
	if m, r, ok := Schedule("clear", sat); !ok || m != nil || r != nil {
		t.Fatal("clear should clear both")
	}
	if _, r, _ := Schedule("biweekly", sat); r.Every != model.RecurWeekly || r.Interval != 2 {
		t.Fatalf("biweekly rite: %+v", r)
	}
	if _, _, ok := Schedule("someday", sat); ok {
		t.Fatal("unknown schedule accepted")
	}
}

func TestDrainPriorityVaultSchedule(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	day := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	rite := &model.Recurrence{Every: model.RecurDaily, Interval: 1}
	enqueue(t, dir, Command{Op: OpPriority, QuestID: "q1", Priority: "high"})
	enqueue(t, dir, Command{Op: OpVault, QuestID: "q1", Vaulted: true})
	enqueue(t, dir, Command{Op: OpSchedule, QuestID: "q1", Muster: &day, Recurrence: rite})
	if !Drain(dir, s).Changed {
		t.Fatal("nothing changed")
	}
	q := s.Quests[0]
	if q.Priority != model.PriorityHigh || !q.Vaulted || q.VaultedAt == nil || q.Status != model.StatusDone || q.CompletedAt == nil {
		t.Fatalf("priority/vault: %+v", q)
	}
	if q.Muster == nil || !q.Muster.Equal(day) || q.Recurrence == nil || q.Recurrence.Every != model.RecurDaily {
		t.Fatalf("schedule: %+v %+v", q.Muster, q.Recurrence)
	}

	// Replays change nothing; out of the Vault keeps its status; clear clears.
	enqueue(t, dir, Command{Op: OpPriority, QuestID: "q1", Priority: "high"})
	enqueue(t, dir, Command{Op: OpSchedule, QuestID: "q1", Muster: &day, Recurrence: &model.Recurrence{Every: model.RecurDaily, Interval: 1}})
	if Drain(dir, s).Changed {
		t.Fatal("a replay changed the quest")
	}
	enqueue(t, dir, Command{Op: OpVault, QuestID: "q1"})
	enqueue(t, dir, Command{Op: OpSchedule, QuestID: "q1"})
	Drain(dir, s)
	q = s.Quests[0]
	if q.Vaulted || q.VaultedAt != nil || q.Status != model.StatusDone || q.Muster != nil || q.Recurrence != nil {
		t.Fatalf("unvault/clear: %+v", q)
	}
}

func TestDrainDeleteAndReplay(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	s.Quests = append(s.Quests, model.Quest{ID: "q2", Title: "Other"})
	enqueue(t, dir, Command{Op: OpDelete, QuestID: "q1"})
	if !Drain(dir, s).Changed || len(s.Quests) != 1 || s.Quests[0].ID != "q2" {
		t.Fatalf("delete: %+v", s.Quests)
	}
	enqueue(t, dir, Command{Op: OpDelete, QuestID: "q1"})
	if Drain(dir, s).Changed || len(s.Quests) != 1 {
		t.Fatal("a replayed delete changed something")
	}
}

func TestDrainNewCampaignThenFileAndCreateUnderIt(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	enqueue(t, dir, Command{Op: OpNewCampaign, ProjectID: "c9", Title: " Docs "})
	if !PendingCampaign(dir, "c9") || PendingCampaign(dir, "nope") {
		t.Fatal("PendingCampaign should see the spooled campaign only")
	}
	enqueue(t, dir, Command{Op: OpCampaign, QuestID: "q1", ProjectID: "c9", CreatedAt: time.Now().Add(time.Second)})
	enqueue(t, dir, Command{Op: OpNew, QuestID: "q3", Title: "Fresh", ProjectID: "c9", CreatedAt: time.Now().Add(2 * time.Second)})
	Drain(dir, s)
	if p := findProject(s, "c9"); p == nil || p.Name != "Docs" {
		t.Fatalf("campaign: %+v", s.Projects)
	}
	if s.Quests[0].ProjectID != "c9" || findQuest(s, "q3") == nil || findQuest(s, "q3").ProjectID != "c9" {
		t.Fatalf("filing under the new campaign: %+v", s.Quests)
	}
	enqueue(t, dir, Command{Op: OpNewCampaign, ProjectID: "c9", Title: "Docs"})
	if Drain(dir, s).Changed || len(s.Projects) != 1 {
		t.Fatal("a replayed new-campaign changed something")
	}
}

func TestDrainFilesCampaignsAndQuestsUnderAnArea(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	s.Areas = []model.Area{{ID: "a1", Name: "Chatbot"}}
	at := func(n int) time.Time { return time.Now().Add(time.Duration(n) * time.Second) }
	enqueue(t, dir, Command{Op: OpNewCampaign, ProjectID: "c1", Title: "In area", AreaID: "a1", CreatedAt: at(1)})
	enqueue(t, dir, Command{Op: OpNewCampaign, ProjectID: "c2", Title: "Unknown area", AreaID: "gone", CreatedAt: at(2)})
	enqueue(t, dir, Command{Op: OpCampaign, QuestID: "q1", AreaID: "a1", CreatedAt: at(3)})
	Drain(dir, s)
	if p := findProject(s, "c1"); p == nil || p.AreaID != "a1" {
		t.Fatalf("campaign under its area: %+v", s.Projects)
	}
	if p := findProject(s, "c2"); p == nil || p.AreaID != "" {
		t.Fatalf("an unknown area leaves the campaign ungrouped: %+v", s.Projects)
	}
	if q := findQuest(s, "q1"); q.ProjectID != "" || q.AreaID != "a1" {
		t.Fatalf("quest loose under the area: %+v", q)
	}
	enqueue(t, dir, Command{Op: OpCampaign, QuestID: "q1", AreaID: "gone", CreatedAt: at(4)})
	if Drain(dir, s).Changed || findQuest(s, "q1").AreaID != "a1" {
		t.Fatal("filing under a missing area changed something")
	}
	enqueue(t, dir, Command{Op: OpCampaign, QuestID: "q1", Board: true, CreatedAt: at(5)})
	Drain(dir, s)
	if q := findQuest(s, "q1"); q.ProjectID != "" || q.AreaID != "" {
		t.Fatalf("back on the Questboard: %+v", q)
	}
	if err := (Command{Op: OpCampaign, QuestID: "q1", ProjectID: "c1", AreaID: "a1"}).Validate(); err == nil {
		t.Fatal("a campaign and an area together should be rejected")
	}
}

func TestDrainBodyCapturesLinks(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	enqueue(t, dir, Command{Op: OpBody, QuestID: "q1", Lines: []Line{
		{ID: "a", Text: "- Ship it https://github.com/o/r/pull/12"},
		{ID: "b", Text: "https://x.atlassian.net/browse/ABC-7"},
		{ID: "c", Text: "board https://app.amplitude.com/chart/1 here"},
		{ID: "d", Text: "plain https://example.com/doc"},
	}})
	Drain(dir, s)
	q := s.Quests[0]
	sameTexts(t, q, "- Ship it", "board here", "plain https://example.com/doc")
	if len(q.PRs) != 1 || q.PRs[0].Code != "#12" || len(q.JiraCodes) != 1 || q.JiraCodes[0] != "ABC-7" ||
		len(q.Lookouts) != 1 || q.Lookouts[0].Tool != "amplitude" {
		t.Fatalf("links: prs=%+v jira=%+v lookouts=%+v", q.PRs, q.JiraCodes, q.Lookouts)
	}
	// The same body again: links stay deduped, nothing changes.
	enqueue(t, dir, Command{Op: OpBody, QuestID: "q1", Lines: []Line{{ID: "a", Text: "- Ship it https://github.com/o/r/pull/12"}, {ID: "c", Text: "board here"}, {ID: "d", Text: "plain https://example.com/doc"}}})
	if Drain(dir, s).Changed {
		t.Fatal("a replayed body changed the quest")
	}
}

func TestDrainManageOpsSurviveRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	q := &s.Quests[0]
	q.JiraCodes, q.BodyLinks = []string{"ABC-1"}, map[string]string{"docs/…": "https://docs.example/x"}
	q.Runes = []string{"flag_a"}
	day := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	enqueue(t, dir, Command{Op: OpPriority, QuestID: "q1", Priority: "low"})
	enqueue(t, dir, Command{Op: OpSchedule, QuestID: "q1", Muster: &day, Recurrence: &model.Recurrence{Every: model.RecurWeekly, Interval: 1, Weekdays: []time.Weekday{time.Monday, time.Friday}}})
	enqueue(t, dir, Command{Op: OpNewCampaign, ProjectID: "c9", Title: "Docs"})
	enqueue(t, dir, Command{Op: OpBody, QuestID: "q1", Lines: []Line{{ID: "o1", Text: "- See https://github.com/o/r/pull/3"}}})
	Drain(dir, s)

	path := filepath.Join(dir, "data.json")
	var got *store.Store
	for i := 0; i < 2; i++ {
		if err := store.Save(path, s); err != nil {
			t.Fatal(err)
		}
		var err error
		if got, err = store.Load(path); err != nil {
			t.Fatal(err)
		}
		s = got
	}
	g := got.Quests[0]
	if g.Priority != model.PriorityLow || g.Muster == nil || !g.Muster.Equal(day) || g.Recurrence == nil ||
		len(g.Recurrence.Weekdays) != 2 || len(g.JiraCodes) != 1 || len(g.PRs) != 1 || len(g.Runes) != 1 || g.BodyLinks["docs/…"] == "" {
		t.Fatalf("round trip lost fields: %+v", g)
	}
	if p := findProject(got, "c9"); p == nil || p.Name != "Docs" {
		t.Fatalf("campaign lost: %+v", got.Projects)
	}
}

func TestDrainBodyKeepsUntouchedLinesAndMovesThem(t *testing.T) {
	dir := t.TempDir()
	s := seed()
	q := &s.Quests[0]
	q.Body = []model.BodyLine{
		{ID: "a", Text: "https://x.atlassian.net/browse/ABC-7"},
		{ID: "b", Text: "- Ship https://github.com/o/r/pull/12", Done: true},
		{ID: "c", Text: "- Test"},
	}
	enqueue(t, dir, Command{Op: OpBody, QuestID: "q1", Lines: []Line{
		{ID: "c", Text: "- Test"},
		{ID: "b", Text: "- Ship https://github.com/o/r/pull/12", Indent: 1},
		{ID: "a", Text: "https://x.atlassian.net/browse/ABC-7"},
	}})
	Drain(dir, s)
	sameTexts(t, s.Quests[0], "- Test", "- Ship https://github.com/o/r/pull/12", "https://x.atlassian.net/browse/ABC-7")
	if b := s.Quests[0].Body[1]; !b.Done || b.Indent != 1 {
		t.Fatalf("the moved line lost its check or depth: %+v", b)
	}
}
