package remote

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
	"github.com/mawolkmer-dandy/quests-tui/internal/store"
)

// Ops on the containers quests live in, on their order, and on a quest's links.
const (
	OpMove           = "move"            // put item ItemID of Kind right before BeforeID, or last when that's empty
	OpNewArea        = "new-area"        // create area AreaID named Title
	OpRenameArea     = "rename-area"     // set area AreaID's name to Title
	OpDeleteArea     = "delete-area"     // delete area AreaID; its campaigns and loose quests survive, ungrouped
	OpRenameCampaign = "rename-campaign" // set campaign ProjectID's name to Title
	OpCampaignArea   = "campaign-area"   // put campaign ProjectID, and its quests with it, in area AreaID ("" = none)
	OpDeleteCampaign = "delete-campaign" // delete campaign ProjectID; its quests stay in its area unless WithQuests
	OpFlags          = "flags"           // link LaunchDarkly flag keys Values to a quest
	OpUnlink         = "unlink"          // remove link Values[0] of Kind from a quest
)

// Kinds a move and an unlink accept.
var (
	MoveKinds   = []string{"quest", "campaign", "area"}
	UnlinkKinds = []string{"jira", "pr", "flag", "dashboard", "event"}
)

// validateGroup checks the ops of this file. ok is false for any other op.
func (c Command) validateGroup() (err error, ok bool) {
	need := func(name, v string) error {
		if v == "" {
			return errors.New(name + " is required")
		}
		return nil
	}
	switch c.Op {
	case OpMove:
		if !contains(MoveKinds, c.Kind) {
			return errors.New("invalid kind " + strconv.Quote(c.Kind) + " (want one of " + strings.Join(MoveKinds, ", ") + ")"), true
		}
		if c.ItemID != "" && c.ItemID == c.BeforeID {
			return errors.New("an item can't go before itself"), true
		}
		return need("an item id", c.ItemID), true
	case OpNewArea, OpRenameArea:
		if err := need("an area id", c.AreaID); err != nil {
			return err, true
		}
		return oneLine("area name", c.Title), true
	case OpDeleteArea:
		return need("an area id", c.AreaID), true
	case OpRenameCampaign:
		if err := need("a campaign id", c.ProjectID); err != nil {
			return err, true
		}
		return oneLine("campaign name", c.Title), true
	case OpDeleteCampaign, OpCampaignArea:
		return need("a campaign id", c.ProjectID), true
	case OpFlags, OpUnlink:
		if err := need("a quest id", c.QuestID); err != nil {
			return err, true
		}
		if c.Op == OpUnlink && !contains(UnlinkKinds, c.Kind) {
			return errors.New("invalid kind " + strconv.Quote(c.Kind) + " (want one of " + strings.Join(UnlinkKinds, ", ") + ")"), true
		}
		if len(c.Values) == 0 || (c.Op == OpUnlink && len(c.Values) != 1) {
			return errors.New("a link is required"), true
		}
		for _, v := range c.Values {
			if strings.TrimSpace(v) == "" || (c.Op == OpFlags && strings.ContainsAny(v, " \t\r\n/")) {
				return errors.New("invalid flag key or link " + strconv.Quote(v)), true
			}
		}
		return nil, true
	}
	return nil, false
}

// drainGroup applies one of this file's ops. ok is false for any other op.
func drainGroup(s *store.Store, c Command) (changed, ok bool) {
	switch c.Op {
	case OpMove:
		switch c.Kind {
		case "quest":
			return moveBefore(&s.Quests, func(q model.Quest) string { return q.ID }, c.ItemID, c.BeforeID), true
		case "campaign":
			return moveBefore(&s.Projects, func(p model.Project) string { return p.ID }, c.ItemID, c.BeforeID), true
		}
		return moveBefore(&s.Areas, func(a model.Area) string { return a.ID }, c.ItemID, c.BeforeID), true
	case OpNewArea:
		if hasArea(s, c.AreaID) {
			return false, true
		}
		s.Areas = append(s.Areas, model.Area{ID: c.AreaID, Name: strings.TrimSpace(c.Title)})
		return true, true
	case OpRenameArea:
		for i := range s.Areas {
			if name := strings.TrimSpace(c.Title); s.Areas[i].ID == c.AreaID && s.Areas[i].Name != name {
				s.Areas[i].Name = name
				return true, true
			}
		}
		return false, true
	case OpDeleteArea:
		return deleteArea(s, c.AreaID), true
	case OpRenameCampaign:
		p, name := findProject(s, c.ProjectID), strings.TrimSpace(c.Title)
		if p == nil || p.Name == name {
			return false, true
		}
		p.Name = name
		return true, true
	case OpCampaignArea:
		return campaignArea(s, c.ProjectID, c.AreaID), true
	case OpDeleteCampaign:
		return deleteCampaign(s, c.ProjectID, c.WithQuests), true
	case OpFlags, OpUnlink:
		q := findQuest(s, c.QuestID)
		if q == nil {
			return false, true
		}
		if c.Op == OpFlags {
			for _, key := range c.Values {
				if !contains(q.Runes, key) {
					q.Runes = append(q.Runes, key)
					changed = true
				}
			}
		} else {
			changed = unlink(q, c.Kind, c.Values[0])
		}
		if changed {
			q.UpdatedAt = time.Now()
		}
		return changed, true
	}
	return false, false
}

// moveBefore puts the item with id right before the one with beforeID ("" = last).
// An unknown id, or a missing target, leaves the list alone.
func moveBefore[T any](list *[]T, id func(T) string, item, before string) bool {
	from, to := -1, -1
	for i, x := range *list {
		switch id(x) {
		case item:
			from = i
		case before:
			to = i
		}
	}
	if from < 0 || (before != "" && to < 0) {
		return false
	}
	if before == "" {
		to = len(*list)
	}
	if to == from+1 || (before == "" && from == len(*list)-1) {
		return false
	}
	moved := (*list)[from]
	out := make([]T, 0, len(*list))
	for i, x := range *list {
		if i == to {
			out = append(out, moved)
		}
		if i != from {
			out = append(out, x)
		}
	}
	if to == len(*list) {
		out = append(out, moved)
	}
	*list = out
	return true
}

// deleteArea removes an area the way the app does: campaigns become ungrouped and
// loose quests go back to the Questboard.
func deleteArea(s *store.Store, id string) bool {
	if !hasArea(s, id) {
		return false
	}
	areas := make([]model.Area, 0, len(s.Areas))
	for _, a := range s.Areas {
		if a.ID != id {
			areas = append(areas, a)
		}
	}
	s.Areas = areas
	for i := range s.Projects {
		if s.Projects[i].AreaID == id {
			s.Projects[i].AreaID = ""
		}
	}
	for i := range s.Quests {
		if s.Quests[i].AreaID == id {
			s.Quests[i].AreaID = ""
		}
	}
	return true
}

// deleteCampaign removes a campaign. Its quests stay, loose in the campaign's area
// (the Questboard when it had none), unless withQuests.
func deleteCampaign(s *store.Store, id string, withQuests bool) bool {
	p := findProject(s, id)
	if p == nil {
		return false
	}
	areaID := p.AreaID
	projects := make([]model.Project, 0, len(s.Projects))
	for _, x := range s.Projects {
		if x.ID != id {
			projects = append(projects, x)
		}
	}
	s.Projects = projects
	quests := make([]model.Quest, 0, len(s.Quests))
	for _, q := range s.Quests {
		if q.ProjectID == id {
			if withQuests {
				continue
			}
			q.ProjectID, q.AreaID = "", areaID
		}
		quests = append(quests, q)
	}
	s.Quests = quests
	return true
}

// unlink removes one link from a quest. A removed event is remembered, so finding
// events in the quest's PRs again doesn't bring it back.
func unlink(q *model.Quest, kind, v string) bool {
	switch kind {
	case "jira":
		return drop(&q.JiraCodes, func(x string) bool { return x == v })
	case "flag":
		return drop(&q.Runes, func(x string) bool { return x == v })
	case "pr":
		ref, ok := model.ParsePRRef(v)
		return ok && drop(&q.PRs, func(x model.PRLink) bool { return x.Repo == ref.Repo && x.Code == ref.Code })
	case "dashboard":
		return drop(&q.Lookouts, func(x model.Lookout) bool { return x.URL == v })
	case "event":
		if !drop(&q.Tracks, func(x model.Track) bool { return x.Event == v }) {
			return false
		}
		if !contains(q.DismissedTracks, v) {
			q.DismissedTracks = append(q.DismissedTracks, v)
		}
		return true
	}
	return false
}

func drop[T any](list *[]T, gone func(T) bool) bool {
	out := make([]T, 0, len(*list))
	for _, x := range *list {
		if !gone(x) {
			out = append(out, x)
		}
	}
	if len(out) == len(*list) {
		return false
	}
	if len(out) == 0 {
		out = nil
	}
	*list = out
	return true
}

// campaignArea moves a campaign to another area ("" = ungrouped), its quests along
// with it. An area that's gone leaves it where it was.
func campaignArea(s *store.Store, id, areaID string) bool {
	p := findProject(s, id)
	if p == nil || p.AreaID == areaID || (areaID != "" && !hasArea(s, areaID)) {
		return false
	}
	p.AreaID = areaID
	for i := range s.Quests {
		if s.Quests[i].ProjectID == id {
			s.Quests[i].AreaID = areaID
		}
	}
	return true
}
