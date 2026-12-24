package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
	"github.com/mawolkmer-dandy/quests-tui/internal/store"
)

type ghCall struct {
	query, owner, name string
}

var aliasRE = regexp.MustCompile(`p(\d+):pullRequest\(number:(\d+)\)`)

func (c ghCall) numbers() []string {
	var nums []string
	for _, mm := range aliasRE.FindAllStringSubmatch(c.query, -1) {
		nums = append(nums, mm[2])
	}
	return nums
}

// fakeGH records every call and answers each alias with an open, green PR,
// unless respond overrides the whole response for that call.
type fakeGH struct {
	calls   []ghCall
	respond func(call ghCall) ([]byte, error)
}

func (f *fakeGH) run(query, owner, name string) ([]byte, error) {
	c := ghCall{query: query, owner: owner, name: name}
	f.calls = append(f.calls, c)
	if f.respond != nil {
		return f.respond(c)
	}
	return okBatchResponse(c.numbers(), nil), nil
}

func openPRNode(num string) map[string]any {
	return map[string]any{
		"state": "OPEN", "title": "PR " + num, "headRefName": "h" + num, "baseRefName": "main", "headRefOid": "sha" + num,
		"commits":                  map[string]any{"nodes": []any{}},
		"reviewThreads":            map[string]any{"nodes": []any{}},
		"latestOpinionatedReviews": map[string]any{"nodes": []any{}},
		"reviewRequests":           map[string]any{"totalCount": 0},
	}
}

// okBatchResponse builds a response with an open PR per number; nulls are
// aliases that failed to resolve.
func okBatchResponse(nums []string, nulls map[string]bool) []byte {
	repo := map[string]any{}
	var errs []any
	for _, n := range nums {
		if nulls[n] {
			repo["p"+n] = nil
			errs = append(errs, map[string]any{"type": "NOT_FOUND", "path": []string{"repository", "p" + n},
				"message": "Could not resolve to a PullRequest with the number of " + n + "."})
			continue
		}
		repo["p"+n] = openPRNode(n)
	}
	body := map[string]any{"data": map[string]any{"repository": repo}}
	if len(errs) > 0 {
		body["errors"] = errs
	}
	out, _ := json.Marshal(body)
	return out
}

func targetsFor(repo string, nums ...int) []syncTarget {
	var ts []syncTarget
	for _, n := range nums {
		ts = append(ts, syncTarget{prCode: fmt.Sprintf("#%d", n), prRepo: repo, openQuest: true})
	}
	return ts
}

func codesOf(sts []PRStatus) []string {
	var out []string
	for _, st := range sts {
		out = append(out, st.Code)
	}
	return out
}

func TestFetchPRStatusesOneCallPerRepo(t *testing.T) {
	f := &fakeGH{}
	targets := append(targetsFor("o/a", 1, 2), targetsFor("o/b", 3)...)
	targets = append(targets, targetsFor("o/a", 4)...)

	sts, limited := fetchPRStatuses(targets, f.run)

	if limited {
		t.Fatal("unexpected rate limit")
	}
	if len(f.calls) != 2 {
		t.Fatalf("got %d calls, want 2 (one per repo)", len(f.calls))
	}
	if c := f.calls[0]; c.owner != "o" || c.name != "a" || strings.Join(c.numbers(), ",") != "1,2,4" {
		t.Fatalf("first call = %s/%s %v, want o/a [1 2 4]", c.owner, c.name, c.numbers())
	}
	if c := f.calls[1]; c.name != "b" || strings.Join(c.numbers(), ",") != "3" {
		t.Fatalf("second call = %s %v, want b [3]", c.name, c.numbers())
	}
	if got := strings.Join(codesOf(sts), ","); got != "#1,#2,#4,#3" {
		t.Fatalf("statuses = %s", got)
	}
}

func TestFetchPRStatusesChunks(t *testing.T) {
	f := &fakeGH{}
	var nums []int
	for n := 1; n <= 2*prBatchSize+5; n++ {
		nums = append(nums, n)
	}
	sts, _ := fetchPRStatuses(targetsFor("o/a", nums...), f.run)

	if len(f.calls) != 3 {
		t.Fatalf("got %d calls, want 3", len(f.calls))
	}
	for i, want := range []int{prBatchSize, prBatchSize, 5} {
		if got := len(f.calls[i].numbers()); got != want {
			t.Fatalf("chunk %d has %d PRs, want %d", i, got, want)
		}
	}
	if len(sts) != len(nums) {
		t.Fatalf("got %d statuses, want %d", len(sts), len(nums))
	}
}

func TestFetchPRStatusesAliasErrorIsolated(t *testing.T) {
	f := &fakeGH{respond: func(c ghCall) ([]byte, error) {
		// gh exits 1 when the response carries errors, but still prints the body.
		return okBatchResponse(c.numbers(), map[string]bool{"2": true}), errors.New("exit status 1")
	}}
	sts, limited := fetchPRStatuses(targetsFor("o/a", 1, 2, 3), f.run)

	if limited {
		t.Fatal("a NOT_FOUND alias must not read as a rate limit")
	}
	if got := strings.Join(codesOf(sts), ","); got != "#1,#3" {
		t.Fatalf("statuses = %s, want #1,#3", got)
	}
}

func TestFetchPRStatusesRateLimitStopsPass(t *testing.T) {
	cases := map[string]func(ghCall) ([]byte, error){
		"graphql RATE_LIMITED": func(ghCall) ([]byte, error) {
			return []byte(`{"data":null,"errors":[{"type":"RATE_LIMITED","message":"API rate limit exceeded for user ID 1."}]}`), errors.New("exit status 1")
		},
		"secondary limit on stderr": func(ghCall) ([]byte, error) {
			return nil, errors.New("gh: You have exceeded a secondary rate limit. (HTTP 403)")
		},
	}
	for name, respond := range cases {
		t.Run(name, func(t *testing.T) {
			f := &fakeGH{respond: respond}
			targets := append(targetsFor("o/a", 1), targetsFor("o/b", 2)...)
			sts, limited := fetchPRStatuses(targets, f.run)
			if !limited {
				t.Fatal("want rateLimited")
			}
			if len(f.calls) != 1 {
				t.Fatalf("got %d calls, want the pass to stop after the first", len(f.calls))
			}
			if len(sts) != 0 {
				t.Fatalf("got %d statuses, want none", len(sts))
			}
		})
	}
}

func TestFetchPRStatusesOtherFailureContinues(t *testing.T) {
	f := &fakeGH{respond: func(c ghCall) ([]byte, error) {
		if c.name == "a" {
			return nil, errors.New("exit status 1")
		}
		return okBatchResponse(c.numbers(), nil), nil
	}}
	targets := append(targetsFor("o/a", 1), targetsFor("o/b", 2)...)
	sts, limited := fetchPRStatuses(targets, f.run)
	if limited || len(f.calls) != 2 || strings.Join(codesOf(sts), ",") != "#2" {
		t.Fatalf("limited=%v calls=%d statuses=%v", limited, len(f.calls), codesOf(sts))
	}
}

func TestPRStatusFromNodeMapsFields(t *testing.T) {
	raw := `{"data":{"repository":{
		"p7":{"state":"OPEN","isDraft":true,"title":"T","additions":5,"deletions":2,
			"baseRefName":"main","headRefName":"feat","headRefOid":"abc",
			"commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{"nodes":[
				{"status":"COMPLETED","conclusion":"FAILURE"},
				{"state":"PENDING"}]}}}}]},
			"reviewThreads":{"nodes":[{"isResolved":true},{"isResolved":false},{"isResolved":true}]},
			"latestOpinionatedReviews":{"nodes":[{"state":"APPROVED"},{"state":"CHANGES_REQUESTED"}]},
			"reviewRequests":{"totalCount":1}},
		"p8":{"state":"OPEN","commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{"nodes":[
				{"status":"COMPLETED","conclusion":"SUCCESS"},{"status":"COMPLETED","conclusion":"TIMED_OUT"}]}}}}]}},
		"p9":{"state":"OPEN","commits":{"nodes":[{"commit":{"statusCheckRollup":null}}]}},
		"p10":{"state":"MERGED","mergedAt":"2026-10-01T12:00:00Z","commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{"nodes":[{"status":"IN_PROGRESS"}]}}}}]}},
		"p11":{"state":"CLOSED"}
	}}}`
	sts, _ := parsePRBatch([]byte(raw), nil, []string{"#7", "#8", "#9", "#10", "#11"})
	if len(sts) != 5 {
		t.Fatalf("got %d statuses", len(sts))
	}
	want := PRStatus{
		Code: "#7", Status: "running", CommentsResolved: 2, CommentsTotal: 3, Approvals: 1, ReviewersTotal: 3,
		BaseRef: "main", HeadRef: "feat", HeadSHA: "abc", Title: "T", Additions: 5, Deletions: 2, Draft: true,
	}
	if sts[0] != want {
		t.Fatalf("#7 = %+v\nwant %+v", sts[0], want)
	}
	for i, w := range []string{"error", "success", "merged", "closed"} {
		if got := sts[i+1].Status; got != w {
			t.Fatalf("%s status = %q, want %q", sts[i+1].Code, got, w)
		}
	}
	if !sts[3].MergedAt.Equal(time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("mergedAt = %v", sts[3].MergedAt)
	}
}

func syncModel(quests []model.Quest, sts ...PRStatus) *Model {
	m := recheckModel(quests, sts...)
	m.jiraStatus = map[string]JiraStatus{}
	m.runeStatus = map[string]RuneStatus{}
	return m
}

func dueCodes(m *Model, now time.Time) []string {
	all, _ := m.collectSyncTargets()
	var out []string
	for _, t := range m.duePRTargets(all, now) {
		out = append(out, t.prCode)
	}
	return out
}

func TestDuePRTargets(t *testing.T) {
	pr := func(n int) model.PRLink { return model.PRLink{Code: fmt.Sprintf("#%d", n), Repo: "o/a"} }
	quests := []model.Quest{
		{ID: "open", Status: model.StatusActive, PRs: []model.PRLink{pr(1), pr(2), pr(3), pr(4), pr(7)}},
		{ID: "done", Status: model.StatusDone, PRs: []model.PRLink{pr(5), pr(6), pr(7)}},
		{ID: "canceled", Status: model.StatusCanceled, PRs: []model.PRLink{pr(8)}},
		{ID: "vaulted", Vaulted: true, PRs: []model.PRLink{pr(9)}},
	}
	m := syncModel(quests,
		PRStatus{Code: "#1", Status: "success"}, // open PR, open quest → refresh
		PRStatus{Code: "#2", Status: "merged"},  // terminal → keep cache
		PRStatus{Code: "#3", Status: "closed"},  // terminal → keep cache
		// #4 not fetched yet this run → fetch
		PRStatus{Code: "#5", Status: "running"}, // closed quest, already fetched → keep cache
		// #6 closed quest, never fetched → fetch once
		PRStatus{Code: "#7", Status: "running"}, // on a closed AND an open quest → refresh
		PRStatus{Code: "#8", Status: "error"},   // canceled quest, already fetched → keep cache
	)

	if got := strings.Join(dueCodes(m, time.Now()), ","); got != "#1,#4,#7,#6" {
		t.Fatalf("due = %s, want #1,#4,#7,#6", got)
	}

	m.applySyncResult(syncResultMsg{prs: []PRStatus{{Code: "#4", Status: "merged"}, {Code: "#6", Status: "success"}}})
	if got := strings.Join(dueCodes(m, time.Now()), ","); got != "#1,#7" {
		t.Fatalf("after first pass due = %s, want #1,#7 (merged #4 and closed-quest #6 settle)", got)
	}
}

func TestRateLimitBackoff(t *testing.T) {
	quests := []model.Quest{{ID: "q", Status: model.StatusActive,
		PRs: []model.PRLink{{Code: "#1", Repo: "o/a"}}}}
	m := syncModel(quests, PRStatus{Code: "#1", Status: "running"})
	m.syncing = true

	m.applySyncResult(syncResultMsg{prRateLimited: true})

	if m.syncing {
		t.Fatal("a rate-limited pass must still release the in-flight guard")
	}
	if got := m.prStatus["#1"].Status; got != "running" {
		t.Fatalf("cached status = %q, want it kept", got)
	}
	now := time.Now()
	if due := dueCodes(m, now.Add(time.Minute)); len(due) != 0 {
		t.Fatalf("due during backoff = %v, want none", due)
	}
	if due := dueCodes(m, now.Add(prRateLimitBackoff+time.Second)); strings.Join(due, ",") != "#1" {
		t.Fatalf("due after backoff = %v, want [#1]", due)
	}
	if cmd := m.autoStackExpandAt(now.Add(time.Minute)); cmd != nil {
		t.Fatal("stack re-checks must pause during backoff")
	}

}

func TestSyncNowFetchesGivenCodesEvenIfMerged(t *testing.T) {
	f := &fakeGH{}
	orig := prGraphQL
	prGraphQL = f.run
	t.Cleanup(func() { prGraphQL = orig })

	quests := []model.Quest{
		{ID: "done", Status: model.StatusDone, PRs: []model.PRLink{{Code: "#1", Repo: "o/a"}, {Code: "#2", Repo: "o/a"}}},
	}
	m := syncModel(quests, PRStatus{Code: "#1", Status: "merged"}, PRStatus{Code: "#2", Status: "closed"})

	cmd := m.syncNow([]string{"#1"})
	if cmd == nil {
		t.Fatal("explicit sync must fetch a merged PR")
	}
	msg, ok := cmd().(syncResultMsg)
	if !ok {
		t.Fatal("want a syncResultMsg")
	}
	if len(f.calls) != 1 || strings.Join(f.calls[0].numbers(), ",") != "1" {
		t.Fatalf("calls = %+v, want one query for #1 only", f.calls)
	}
	if got := strings.Join(codesOf(msg.prs), ","); got != "#1" {
		t.Fatalf("result = %s", got)
	}
}

func TestSyncNowSkipsPRsDuringBackoff(t *testing.T) {
	f := &fakeGH{}
	orig := prGraphQL
	prGraphQL = f.run
	t.Cleanup(func() { prGraphQL = orig })

	quests := []model.Quest{{ID: "q", Status: model.StatusActive, PRs: []model.PRLink{{Code: "#1", Repo: "o/a"}}}}
	m := syncModel(quests)
	m.prBackoffUntil = time.Now().Add(time.Minute)

	if cmd := m.syncNow([]string{"#1"}); cmd != nil {
		t.Fatal("explicit PR sync during backoff must wait for the backoff to end")
	}
	if len(f.calls) != 0 {
		t.Fatalf("got %d gh calls during backoff", len(f.calls))
	}
}

func TestAutoStackExpandThrottled(t *testing.T) {
	quests := []model.Quest{
		{ID: "open", Status: model.StatusActive, PRs: []model.PRLink{{Code: "#1", Repo: "o/a"}}},
		{ID: "done", Status: model.StatusDone, PRs: []model.PRLink{{Code: "#2", Repo: "o/a"}}},
	}
	m := syncModel(quests, PRStatus{Code: "#1", Status: "running"}, PRStatus{Code: "#2", Status: "running"})
	m.store = &store.Store{Quests: quests}
	now := time.Now()

	if cmd := m.autoStackExpandAt(now); cmd == nil {
		t.Fatal("first pass must re-check the open quest's stack")
	}
	if _, checked := m.lastStackCheck["done"]; checked {
		t.Fatal("a closed quest's stack must not be re-checked")
	}
	if cmd := m.autoStackExpandAt(now.Add(time.Minute)); cmd != nil {
		t.Fatal("re-check within the interval must be skipped")
	}
	if cmd := m.autoStackExpandAt(now.Add(stackRecheckInterval)); cmd == nil {
		t.Fatal("re-check after the interval must fire")
	}
}
