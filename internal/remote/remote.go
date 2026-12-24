// Package remote is the spool other programs use to act on quests (mark an
// objective done, open a quest, edit a quest's outline, create a quest) without
// writing data.json themselves. Like the quick-add spool, each command is one
// small JSON file created atomically, and whoever owns data.json drains it: the
// running app (via its watcher) or the next `quests` launch. Commands carry the
// exact state they want (done or not, this text, this status), never a toggle,
// and commands that create something carry the new thing's id, so replaying one
// is harmless and undo is just the opposite command.
package remote

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
	"github.com/mawolkmer-dandy/quests-tui/internal/quickadd"
	"github.com/mawolkmer-dandy/quests-tui/internal/store"
)

// Ops a Command can carry.
const (
	OpObjective = "objective" // set an objective's done state
	OpOpen      = "open"      // open a quest's detail page in the running app
	OpPRs       = "prs"       // link pull requests ("owner/repo#123") to a quest

	OpAddObjective = "add-objective" // add pending objective LineID with Text (under Heading, else at the end)
	OpEditLine     = "edit-line"     // set line LineID's text to Text, keeping its kind
	OpRemoveLine   = "remove-line"   // remove line LineID
	OpRename       = "rename"        // set the quest's title to Title
	OpStatus       = "status"        // set the quest's status to Status
	OpNew          = "new"           // create quest QuestID titled Title (quick-add semantics)
	OpType         = "type"          // set the quest's type to Type (main or side)
	OpCampaign     = "campaign"      // file the quest under ProjectID, loose under AreaID, or on the Questboard when Board
	OpBody         = "body"          // replace the quest's body with Lines, keeping done states by line id
	OpPriority     = "priority"      // set the quest's priority to Priority
	OpVault        = "vault"         // move the quest into the Vault (Vaulted) or back out
	OpDelete       = "delete"        // delete the quest
	OpSchedule     = "schedule"      // set the quest's muster and rite (both nil clears them)
	OpNewCampaign  = "new-campaign"  // create campaign ProjectID named Title, under AreaID when set
)

// Priority values a priority command accepts, mapped to the model's.
var priorities = map[string]model.Priority{
	"none":   model.PriorityNone,
	"low":    model.PriorityLow,
	"medium": model.PriorityMedium,
	"high":   model.PriorityHigh,
}

// PriorityNames lists the values a priority command accepts.
var PriorityNames = []string{"none", "low", "medium", "high"}

// ScheduleNames lists the schedules a schedule command can be built from, the
// same choices as the app's scheduling picker.
var ScheduleNames = []string{"today", "tomorrow", "nextmon", "week", "daily", "weekdays", "weekly", "biweekly", "clear"}

// Schedule turns one of ScheduleNames into the muster and rite the app's
// scheduling picker sets for it, as of now. ok is false for an unknown name.
func Schedule(name string, now time.Time) (muster *time.Time, rec *model.Recurrence, ok bool) {
	today := model.DateOnly(now)
	at := func(d time.Time) *time.Time { dd := model.DateOnly(d); return &dd }
	switch name {
	case "clear":
		return nil, nil, true
	case "today":
		return at(today), nil, true
	case "tomorrow":
		return at(today.AddDate(0, 0, 1)), nil, true
	case "nextmon":
		d := today.AddDate(0, 0, 1)
		for d.Weekday() != time.Monday {
			d = d.AddDate(0, 0, 1)
		}
		return at(d), nil, true
	case "week":
		return at(today.AddDate(0, 0, 7)), nil, true
	case "daily":
		return at(today), &model.Recurrence{Every: model.RecurDaily, Interval: 1}, true
	case "weekdays":
		r := &model.Recurrence{Every: model.RecurWeekly, Interval: 1, Weekdays: []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday}}
		first := today
		if w := first.Weekday(); w == time.Saturday || w == time.Sunday {
			first = r.Next(today)
		}
		return at(first), r, true
	case "weekly":
		return at(today), &model.Recurrence{Every: model.RecurWeekly, Interval: 1}, true
	case "biweekly":
		return at(today), &model.Recurrence{Every: model.RecurWeekly, Interval: 2}, true
	}
	return nil, nil, false
}

// Line is one body line a body command sets: raw text with its kind's marker
// ("- " objective, "# " heading, else plain text), its id, and its indent. A
// line whose id the quest already has keeps that line's done state while it
// stays an objective; any other line starts not done.
type Line struct {
	ID     string `json:"id"`
	Text   string `json:"text"`
	Indent int    `json:"indent,omitempty"`
}

// Status values a status command accepts, mapped to the model's.
var statuses = map[string]model.QuestStatus{
	"open":     model.StatusOpen,
	"active":   model.StatusActive,
	"done":     model.StatusDone,
	"canceled": model.StatusCanceled,
}

// StatusNames lists the status values a status command accepts.
var StatusNames = []string{"open", "active", "done", "canceled"}

// Command is one queued action from outside the app.
type Command struct {
	ID        string   `json:"id"`
	Op        string   `json:"op"`
	QuestID   string   `json:"questId"`
	LineID    string   `json:"lineId,omitempty"`
	Done      bool     `json:"done,omitempty"`
	PRs       []string `json:"prs,omitempty"`
	Text      string   `json:"text,omitempty"`      // add-objective, edit-line: the line's display text (no "- "/"# " marker)
	Heading   string   `json:"heading,omitempty"`   // add-objective: a heading line id, or a heading's text
	Title     string   `json:"title,omitempty"`     // rename, new
	Status    string   `json:"status,omitempty"`    // status: one of StatusNames
	ProjectID string   `json:"projectId,omitempty"` // new: campaign id ("" = the Questboard)
	Type      string   `json:"type,omitempty"`      // new, type: "main" or "side" ("" = side, new only)
	Board     bool     `json:"board,omitempty"`     // campaign: file on the Questboard (ProjectID and AreaID must be empty)
	AreaID    string   `json:"areaId,omitempty"`    // campaign: file loose under this area; new-campaign: the area it goes in
	Lines     []Line   `json:"lines,omitempty"`     // body: the whole body, in order
	Priority  string   `json:"priority,omitempty"`  // priority: one of PriorityNames
	Vaulted   bool     `json:"vaulted,omitempty"`   // vault: into the Vault (true) or out of it
	// Muster and Recurrence: schedule's exact result (see Schedule); both nil clears it.
	Muster     *time.Time        `json:"muster,omitempty"`
	Recurrence *model.Recurrence `json:"recurrence,omitempty"`
	CreatedAt  time.Time         `json:"createdAt"`

	Kind       string   `json:"kind,omitempty"`       // move: one of MoveKinds; unlink: one of UnlinkKinds
	ItemID     string   `json:"itemId,omitempty"`     // move: the item
	BeforeID   string   `json:"beforeId,omitempty"`   // move: the item it goes before ("" = last)
	Values     []string `json:"values,omitempty"`     // flags: flag keys; unlink: the one link
	WithQuests bool     `json:"withQuests,omitempty"` // delete-campaign: its quests too
}

// Validate reports whether c names an op and everything that op needs.
func (c Command) Validate() error {
	if err, ok := c.validateGroup(); ok {
		return err
	}
	if c.Op == OpNewCampaign {
		if c.ProjectID == "" {
			return errors.New("a campaign id is required")
		}
		return oneLine("campaign name", c.Title)
	}
	if c.QuestID == "" {
		return errors.New("a quest id is required")
	}
	switch c.Op {
	case OpObjective:
		if c.LineID == "" {
			return errors.New("an objective line id is required")
		}
	case OpOpen:
	case OpRemoveLine:
		if c.LineID == "" {
			return errors.New("a line id is required")
		}
	case OpAddObjective, OpEditLine:
		if c.LineID == "" {
			return errors.New("a line id is required")
		}
		if err := oneLine("text", c.Text); err != nil {
			return err
		}
	case OpRename:
		if err := oneLine("title", c.Title); err != nil {
			return err
		}
	case OpStatus:
		if _, ok := statuses[c.Status]; !ok {
			return errors.New("invalid status " + strconv.Quote(c.Status) + " (want one of " + strings.Join(StatusNames, ", ") + ")")
		}
	case OpNew:
		if err := oneLine("title", c.Title); err != nil {
			return err
		}
		if c.Type != "" && c.Type != string(model.QuestTypeMain) && c.Type != string(model.QuestTypeSide) {
			return errors.New("invalid quest type " + strconv.Quote(c.Type) + " (want main or side)")
		}
	case OpType:
		if c.Type != string(model.QuestTypeMain) && c.Type != string(model.QuestTypeSide) {
			return errors.New("invalid quest type " + strconv.Quote(c.Type) + " (want main or side)")
		}
	case OpCampaign:
		places := 0
		for _, set := range []bool{c.Board, c.ProjectID != "", c.AreaID != ""} {
			if set {
				places++
			}
		}
		if places != 1 {
			return errors.New("exactly one of a campaign id, an area id or the Questboard is required")
		}
	case OpBody:
		seen := map[string]bool{}
		for _, l := range c.Lines {
			if l.ID == "" {
				return errors.New("every body line needs an id")
			}
			if seen[l.ID] {
				return errors.New("body line id " + strconv.Quote(l.ID) + " appears twice")
			}
			seen[l.ID] = true
			if strings.ContainsAny(l.Text, "\r\n") {
				return errors.New("a body line must be a single line")
			}
			if l.Indent < 0 {
				return errors.New("a body line's indent can't be negative")
			}
		}
	case OpPriority:
		if _, ok := priorities[c.Priority]; !ok {
			return errors.New("invalid priority " + strconv.Quote(c.Priority) + " (want one of " + strings.Join(PriorityNames, ", ") + ")")
		}
	case OpVault, OpDelete:
	case OpSchedule:
		if r := c.Recurrence; r != nil {
			if c.Muster == nil {
				return errors.New("a rite needs a muster date")
			}
			if r.Every != model.RecurDaily && r.Every != model.RecurWeekly {
				return errors.New("invalid rite cadence " + strconv.Quote(string(r.Every)) + " (want day or week)")
			}
			if r.Interval < 0 {
				return errors.New("a rite's interval can't be negative")
			}
			for _, w := range r.Weekdays {
				if w < time.Sunday || w > time.Saturday {
					return errors.New("invalid weekday in rite")
				}
			}
		}
	case OpPRs:
		if len(c.PRs) == 0 {
			return errors.New("at least one pull request (owner/repo#123) is required")
		}
		for _, ref := range c.PRs {
			if _, ok := model.ParsePRRef(ref); !ok {
				return errors.New("invalid pull request " + strconv.Quote(ref) + " (want owner/repo#123)")
			}
		}
	default:
		return errors.New("unknown op " + c.Op)
	}
	return nil
}

// oneLine rejects an empty (or blank) value and one spanning several lines.
func oneLine(name, v string) error {
	if strings.TrimSpace(v) == "" {
		return errors.New("a " + name + " is required")
	}
	if strings.ContainsAny(v, "\r\n") {
		return errors.New("the " + name + " must be a single line")
	}
	return nil
}

// Dir is the spool directory inside the app's config dir.
func Dir(baseDir string) string {
	return filepath.Join(baseDir, "remote")
}

// Enqueue validates c and writes it to the spool as its own file, created
// atomically (temp + rename) so a watcher never sees a half-written command.
func Enqueue(baseDir string, c Command) error {
	if err := c.Validate(); err != nil {
		return err
	}
	dir := Dir(baseDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".cmd-*.json.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, filepath.Join(dir, c.ID+".json"))
}

// pending reads every spooled command, oldest first by CreatedAt (IDs are
// random, so filenames alone don't order them; the filename breaks ties), each
// with its path. Order matters: a "new" must land before an edit naming the new
// quest. Unreadable or invalid files are returned as paths only, so the drain
// removes them instead of retrying forever.
func pending(baseDir string) (cmds []Command, paths []string, junk []string) {
	dir := Dir(baseDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, nil
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".json" {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, n := range names {
		p := filepath.Join(dir, n)
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var c Command
		if err := json.Unmarshal(data, &c); err != nil || c.Validate() != nil {
			junk = append(junk, p)
			continue
		}
		cmds = append(cmds, c)
		paths = append(paths, p)
	}
	order := make([]int, len(cmds))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		return cmds[order[a]].CreatedAt.Before(cmds[order[b]].CreatedAt)
	})
	sortedCmds := make([]Command, len(cmds))
	sortedPaths := make([]string, len(paths))
	for i, j := range order {
		sortedCmds[i], sortedPaths[i] = cmds[j], paths[j]
	}
	return sortedCmds, sortedPaths, junk
}

// Result is what a drain did: whether the store changed (the caller saves),
// the quests to open, how many objectives became done, the codes ("#123") of
// newly linked PRs (the caller fetches their status), and the ids of quests it
// created.
type Result struct {
	Changed   bool
	Open      []string
	Completed int
	NewPRs    []string
	Created   []string
}

// Drain applies every pending command to s in memory, then removes the
// spooled files. Commands that no longer fit are dropped: a missing quest or
// line, an objective command on a line that isn't one, an edit that would change
// a line's kind, an active/done/canceled status on a Questboard quest (listing
// only until triaged), done on a rite that isn't due yet. The caller must save s when Result.Changed; a crash
// before that save only means the same commands apply again next time, which is
// harmless because each sets an exact state.
func Drain(baseDir string, s *store.Store) Result {
	cmds, paths, junk := pending(baseDir)
	var res Result
	for _, c := range cmds {
		if c.Op == OpNew {
			if createQuest(s, c) {
				res.Changed = true
				res.Created = append(res.Created, c.QuestID)
			}
			continue
		}
		if changed, ok := drainGroup(s, c); ok {
			res.Changed = res.Changed || changed
			continue
		}
		if c.Op == OpNewCampaign {
			if createCampaign(s, c) {
				res.Changed = true
			}
			continue
		}
		q := findQuest(s, c.QuestID)
		if q == nil {
			continue
		}
		changed := false
		switch c.Op {
		case OpOpen:
			res.Open = append(res.Open, q.ID)
		case OpObjective:
			if setObjective(q, c.LineID, c.Done) {
				res.Changed = true
				if c.Done {
					res.Completed++
				}
			}
		case OpPRs:
			if added := linkPRs(q, c.PRs); len(added) > 0 {
				res.Changed = true
				res.NewPRs = append(res.NewPRs, added...)
			}
		case OpAddObjective:
			changed = addObjective(q, c.LineID, c.Text, c.Heading)
		case OpEditLine:
			changed = editLine(q, c.LineID, c.Text)
		case OpRemoveLine:
			changed = removeLine(q, c.LineID)
		case OpRename:
			changed = rename(q, c.Title)
		case OpStatus:
			changed = setStatus(q, statuses[c.Status], time.Now())
		case OpType:
			changed = setType(q, model.QuestType(c.Type))
		case OpCampaign:
			changed = file(s, q, c.ProjectID, c.AreaID)
		case OpBody:
			changed = setBody(q, c.Lines)
		case OpPriority:
			changed = setPriority(q, priorities[c.Priority])
		case OpVault:
			changed = setVault(q, c.Vaulted, time.Now())
		case OpSchedule:
			changed = setSchedule(q, c.Muster, c.Recurrence)
		case OpDelete:
			deleteQuest(s, q.ID)
			res.Changed = true
			continue
		}
		if changed {
			q.UpdatedAt = time.Now()
			res.Changed = true
		}
	}
	for _, p := range append(paths, junk...) {
		os.Remove(p)
	}
	return res
}

func findQuest(s *store.Store, id string) *model.Quest {
	for i := range s.Quests {
		if s.Quests[i].ID == id {
			return &s.Quests[i]
		}
	}
	return nil
}

// setObjective sets line lineID's done state when it's an objective and differs,
// touching the quest's UpdatedAt. It reports whether anything changed.
func setObjective(q *model.Quest, lineID string, done bool) bool {
	for i := range q.Body {
		line := &q.Body[i]
		if line.ID != lineID {
			continue
		}
		if kind, _ := model.ClassifyBodyLine(line.Text); kind != model.BodyObjective || line.Done == done {
			return false
		}
		line.Done = done
		q.UpdatedAt = time.Now()
		return true
	}
	return false
}

// linkPRs appends each "owner/repo#123" ref not already linked to q (deduped
// like a pasted PR URL), touching UpdatedAt when any was added. It returns the
// codes it added.
func linkPRs(q *model.Quest, refs []string) []string {
	var added []string
	for _, r := range refs {
		ref, ok := model.ParsePRRef(r)
		if !ok {
			continue
		}
		if model.AppendPRLink(q, ref) {
			added = append(added, ref.Code)
		}
	}
	if len(added) > 0 {
		q.UpdatedAt = time.Now()
	}
	return added
}

// createQuest appends the quest a new command describes, built like a quick-add
// capture, unless a quest with its id already exists (a replay). A campaign that
// no longer exists, or was archived, files it on the Questboard instead.
func createQuest(s *store.Store, c Command) bool {
	if findQuest(s, c.QuestID) != nil {
		return false
	}
	projectID := c.ProjectID
	if p := findProject(s, projectID); p == nil || p.Archived {
		projectID = ""
	}
	created := c.CreatedAt
	if created.IsZero() {
		created = time.Now()
	}
	s.Quests = append(s.Quests, quickadd.Entry{
		Title:     strings.TrimSpace(c.Title),
		ProjectID: projectID,
		Type:      c.Type,
		CreatedAt: created,
	}.Quest(c.QuestID))
	return true
}

func findProject(s *store.Store, id string) *model.Project {
	if id == "" {
		return nil
	}
	for i := range s.Projects {
		if s.Projects[i].ID == id {
			return &s.Projects[i]
		}
	}
	return nil
}

func lineIndex(q *model.Quest, lineID string) int {
	for i := range q.Body {
		if q.Body[i].ID == lineID {
			return i
		}
	}
	return -1
}

func isHeading(l model.BodyLine) bool {
	kind, _ := model.ClassifyBodyLine(l.Text)
	return kind == model.BodyHeading
}

// headingIndex finds the heading ref names: a heading line with that id, else
// the first heading whose text matches (case-insensitive). -1 when none does.
func headingIndex(q *model.Quest, ref string) int {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return -1
	}
	for i, l := range q.Body {
		if l.ID == ref && isHeading(l) {
			return i
		}
	}
	for i, l := range q.Body {
		if _, display := model.ClassifyBodyLine(l.Text); isHeading(l) && strings.EqualFold(strings.TrimSpace(display), ref) {
			return i
		}
	}
	return -1
}

// addObjective inserts pending objective lineID ("- text") at the end of the
// heading's section (before the next heading) when heading names one, else at
// the end of the body; either way before any trailing blank lines, so it joins
// the list rather than trailing an empty line. An unknown heading falls back to
// the end of the body so the text is never lost. A line with lineID already
// present means the command was applied before: nothing changes.
func addObjective(q *model.Quest, lineID, text, heading string) bool {
	if lineIndex(q, lineID) >= 0 {
		return false
	}
	start, end, indent := 0, len(q.Body), 0
	if h := headingIndex(q, heading); h >= 0 {
		start, indent = h+1, q.Body[h].Indent
		for end = start; end < len(q.Body) && !isHeading(q.Body[end]); end++ {
		}
	}
	for end > start && strings.TrimSpace(q.Body[end-1].Text) == "" {
		end--
	}
	line := model.BodyLine{ID: lineID, Text: "- " + strings.TrimSpace(text), Indent: indent}
	body := make([]model.BodyLine, 0, len(q.Body)+1)
	body = append(body, q.Body[:end]...)
	body = append(body, line)
	q.Body = append(body, q.Body[end:]...)
	return true
}

// editLine sets line lineID's display text, re-adding its kind's marker ("- "
// or "# ") and leaving its id, done state and indent alone. An edit that would
// change the line's kind (a text line given "- …") is dropped.
func editLine(q *model.Quest, lineID, text string) bool {
	i := lineIndex(q, lineID)
	if i < 0 {
		return false
	}
	kind, _ := model.ClassifyBodyLine(q.Body[i].Text)
	raw := strings.TrimSpace(text)
	switch kind {
	case model.BodyObjective:
		raw = "- " + raw
	case model.BodyHeading:
		raw = "# " + raw
	}
	if newKind, _ := model.ClassifyBodyLine(raw); newKind != kind || raw == q.Body[i].Text {
		return false
	}
	q.Body[i].Text = raw
	return true
}

// removeLine deletes line lineID; a missing line (already removed) is a no-op.
func removeLine(q *model.Quest, lineID string) bool {
	i := lineIndex(q, lineID)
	if i < 0 {
		return false
	}
	q.Body = append(q.Body[:i:i], q.Body[i+1:]...)
	return true
}

func rename(q *model.Quest, title string) bool {
	title = strings.TrimSpace(title)
	if title == q.Title {
		return false
	}
	q.Title = title
	return true
}

// setStatus moves q to st the way the app does: done and canceled stamp
// CompletedAt, open and active clear it. A Questboard quest only takes open
// (no status applies until it's triaged). Done on a rite rolls it to its next
// muster instead of finishing it, and only while it's due, so a replay after the
// roll is a no-op.
func setStatus(q *model.Quest, st model.QuestStatus, now time.Time) bool {
	if q.Status == st {
		return false
	}
	if q.InQuestboard() && st != model.StatusOpen {
		return false
	}
	if st == model.StatusDone && q.IsRite() {
		return q.Called(now) && q.RecycleRite(now)
	}
	q.Status = st
	switch st {
	case model.StatusDone, model.StatusCanceled:
		q.CompletedAt = &now
	default:
		q.CompletedAt = nil
	}
	return true
}

func setType(q *model.Quest, t model.QuestType) bool {
	if q.Type == t {
		return false
	}
	q.Type = t
	return true
}

// file moves q under campaign projectID, else loose under area areaID, else (both
// "") to the Questboard, the way the app's move does: a campaign brings its own
// area, and the Questboard clears it. Its status is left alone. A campaign that's
// gone or archived, or an area that's gone, is dropped.
func file(s *store.Store, q *model.Quest, projectID, areaID string) bool {
	if projectID == "" && areaID != "" && !hasArea(s, areaID) {
		return false
	}
	if projectID != "" {
		p := findProject(s, projectID)
		if p == nil || p.Archived {
			return false
		}
		areaID = p.AreaID
	}
	if q.ProjectID == projectID && q.AreaID == areaID {
		return false
	}
	q.ProjectID, q.AreaID = projectID, areaID
	return true
}

// setBody replaces q's body with lines. A line keeps its old done state when its
// id was an objective and still is; every other line starts not done. Lines whose
// text didn't change are kept exactly, links included. Lines the command leaves out
// are removed.
func setBody(q *model.Quest, lines []Line) bool {
	was := make(map[string]model.BodyLine, len(q.Body))
	for _, l := range q.Body {
		was[l.ID] = l
	}
	links := len(q.JiraCodes) + len(q.PRs) + len(q.Lookouts)
	body := make([]model.BodyLine, 0, len(lines))
	for _, l := range lines {
		if prev, ok := was[l.ID]; ok && prev.Text == l.Text {
			prev.Indent = l.Indent
			body = append(body, prev)
			continue
		}
		text, ok := captureLinks(q, strings.TrimRight(l.Text, " \t"))
		if !ok {
			continue
		}
		line := model.BodyLine{ID: l.ID, Text: text, Indent: l.Indent}
		if prev, ok := was[l.ID]; ok {
			oldKind, _ := model.ClassifyBodyLine(prev.Text)
			newKind, _ := model.ClassifyBodyLine(line.Text)
			if oldKind == model.BodyObjective && newKind == model.BodyObjective {
				line.Done = prev.Done
			}
		}
		body = append(body, line)
	}
	captured := len(q.JiraCodes)+len(q.PRs)+len(q.Lookouts) != links
	if sameBody(q.Body, body) {
		return captured
	}
	q.Body = body
	return true
}

func sameBody(a, b []model.BodyLine) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// captureLinks pulls the Jira, pull request and dashboard URLs in a body line
// onto q (JiraCodes, PRs, Lookouts, each deduped), the way pasting them in the
// app does, and returns the line without them. ok is false when the line held
// only links, so it goes.
func captureLinks(q *model.Quest, raw string) (string, bool) {
	jiras, prs, boards := model.DetectJiras(raw), model.DetectPRs(raw), model.DetectDashboards(raw)
	if len(jiras)+len(prs)+len(boards) == 0 {
		return raw, true
	}
	for _, code := range jiras {
		if !contains(q.JiraCodes, code) {
			q.JiraCodes = append(q.JiraCodes, code)
		}
	}
	for _, ref := range prs {
		model.AppendPRLink(q, ref)
	}
	for _, url := range boards {
		if !hasLookout(q.Lookouts, url) {
			q.Lookouts = append(q.Lookouts, model.Lookout{URL: url, Tool: dashboardTool(url), AddedAt: time.Now()})
		}
	}
	kind, display := model.ClassifyBodyLine(raw)
	display = model.StripLinks(display)
	if display == "" {
		return "", false
	}
	switch kind {
	case model.BodyObjective:
		return "- " + display, true
	case model.BodyHeading:
		return "# " + display, true
	}
	return display, true
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func hasLookout(ls []model.Lookout, url string) bool {
	for _, l := range ls {
		if l.URL == url {
			return true
		}
	}
	return false
}

// dashboardTool names the analytics tool a dashboard URL is on, as the app does.
func dashboardTool(url string) string {
	u := strings.ToLower(url)
	switch {
	case strings.Contains(u, "amplitude"):
		return "amplitude"
	case strings.Contains(u, "fullstory"):
		return "fullstory"
	case strings.Contains(u, "hex.tech"), strings.Contains(u, "app.hex"):
		return "hex"
	}
	return ""
}

func setPriority(q *model.Quest, p model.Priority) bool {
	if q.Priority == p {
		return false
	}
	q.Priority = p
	return true
}

// setVault moves q into the Vault the way the app does (finished with: done,
// stamped) or back out (its status stays as it is).
func setVault(q *model.Quest, on bool, now time.Time) bool {
	if q.Vaulted == on {
		return false
	}
	q.Vaulted = on
	if on {
		q.Status = model.StatusDone
		q.CompletedAt = &now
		q.VaultedAt = &now
	} else {
		q.VaultedAt = nil
	}
	return true
}

func setSchedule(q *model.Quest, muster *time.Time, rec *model.Recurrence) bool {
	if muster != nil {
		d := model.DateOnly(*muster)
		muster = &d
	}
	if sameTime(q.Muster, muster) && sameRite(q.Recurrence, rec) {
		return false
	}
	q.Muster, q.Recurrence = muster, rec
	return true
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func sameRite(a, b *model.Recurrence) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Every != b.Every || a.EffectiveInterval() != b.EffectiveInterval() || len(a.Weekdays) != len(b.Weekdays) {
		return false
	}
	for i := range a.Weekdays {
		if a.Weekdays[i] != b.Weekdays[i] {
			return false
		}
	}
	return true
}

func deleteQuest(s *store.Store, id string) {
	out := s.Quests[:0]
	for _, q := range s.Quests {
		if q.ID != id {
			out = append(out, q)
		}
	}
	s.Quests = out
}

// createCampaign adds campaign ProjectID named Title, unless it exists (a replay).
func createCampaign(s *store.Store, c Command) bool {
	if findProject(s, c.ProjectID) != nil {
		return false
	}
	areaID := c.AreaID
	if !hasArea(s, areaID) {
		areaID = ""
	}
	s.Projects = append(s.Projects, model.Project{ID: c.ProjectID, Name: strings.TrimSpace(c.Title), AreaID: areaID})
	return true
}

func hasArea(s *store.Store, id string) bool {
	for i := range s.Areas {
		if s.Areas[i].ID == id {
			return true
		}
	}
	return false
}

// PendingCampaign reports whether a spooled new-campaign command creates
// campaign id, so a command queued right after it can name the campaign
// before the app has applied it.
func PendingCampaign(baseDir, id string) bool {
	cmds, _, _ := pending(baseDir)
	for _, c := range cmds {
		if c.Op == OpNewCampaign && c.ProjectID == id {
			return true
		}
	}
	return false
}
