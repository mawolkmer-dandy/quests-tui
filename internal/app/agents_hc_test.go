package app

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mawolkmer-dandy/quests-tui/internal/model"
	"github.com/mawolkmer-dandy/quests-tui/internal/store"
)

const hcRPCSample = `{"id":1,"jsonrpc":"2.0","result":{"hidden_finished":0,"terminals":[` +
	`{"address":"t1","argv":["/bin/zsh"],"labels":{"herdr.space":"sp1","where":"quests / quests"},"state":"live","status":null,"title":"zsh"},` +
	`{"address":"t8","labels":{"where":"herdr manager / 1"},"state":"live","status":{"app":"claude-code","state":"working"},"title":"t"},` +
	`{"address":"t9","labels":{"where":"webapp / fix login","quest":"q1"},"state":"live","status":{"app":"claude-code","state":"error"}},` +
	`{"address":"t5","labels":{"quest":"q2"},"state":"live","status":null,"title":"labeled shell"}` +
	`]}}` + "\n"

const hcLsSample = `{"hidden_finished":0,"terminals":[` +
	`{"address":"t1","agent":"zsh","state":"live","where":"quests / quests"},` +
	`{"address":"t8","agent":"claude-code","state":"live","status":"idle","where":"herdr manager / 1"}]}`

type hcCall struct {
	stdin string
	args  []string
}

// fakeHC swaps hcRunner/hcInstalled/herdrAppRunner for the test and records calls.
func fakeHC(t *testing.T, installed bool, respond func(args []string) ([]byte, error)) *[]hcCall {
	t.Helper()
	calls := &[]hcCall{}
	prevRun, prevInstalled, prevApp := hcRunner, hcInstalled, herdrAppRunner
	hcRunner = func(stdin string, args ...string) ([]byte, error) {
		*calls = append(*calls, hcCall{stdin: stdin, args: args})
		return respond(args)
	}
	hcInstalled = func() bool { return installed }
	herdrAppRunner = func(args ...string) ([]byte, error) {
		*calls = append(*calls, hcCall{args: append([]string{"herdr-app"}, args...)})
		return nil, nil
	}
	t.Cleanup(func() { hcRunner, hcInstalled, herdrAppRunner = prevRun, prevInstalled, prevApp })
	return calls
}

func TestFetchHCAgentsFromRPC(t *testing.T) {
	calls := fakeHC(t, true, func(args []string) ([]byte, error) { return []byte(hcRPCSample), nil })
	agents, ok := fetchHCAgents()
	if !ok {
		t.Fatal("fetch failed")
	}
	if len(*calls) != 1 || (*calls)[0].args[0] != "connect" || !strings.Contains((*calls)[0].stdin, "terminal.list") {
		t.Fatalf("want exactly one hc connect terminal.list call, got %+v", *calls)
	}
	want := []HerdrAgent{
		{Source: agentSourceHC, Address: "t8", Workspace: "herdr manager", Tab: "1", Status: "working"},
		{Source: agentSourceHC, Address: "t9", Quest: "q1", Workspace: "webapp", Tab: "fix login", Status: "blocked"},
		{Source: agentSourceHC, Address: "t5", Quest: "q2", Workspace: "labeled shell", Status: "unknown"},
	}
	if !reflect.DeepEqual(agents, want) {
		t.Fatalf("agents =\n%+v\nwant\n%+v", agents, want)
	}
}

func TestFetchHCAgentsFallsBackToLs(t *testing.T) {
	fakeHC(t, true, func(args []string) ([]byte, error) {
		if args[0] == "connect" {
			return nil, errors.New("no connect")
		}
		return []byte(hcLsSample), nil
	})
	agents, ok := fetchHCAgents()
	if !ok || len(agents) != 1 || agents[0].Address != "t8" || agents[0].Status != "idle" || agents[0].Name() != "herdr manager · 1" {
		t.Fatalf("ls fallback: ok=%v agents=%+v", ok, agents)
	}
}

func TestFetchHCAgentsDegradesSilently(t *testing.T) {
	calls := fakeHC(t, false, func([]string) ([]byte, error) { return nil, errors.New("boom") })
	if _, ok := fetchHCAgents(); ok {
		t.Fatal("not installed should report !ok")
	}
	if len(*calls) != 0 {
		t.Fatalf("not installed must not exec hc, got %+v", *calls)
	}
	hcInstalled = func() bool { return true }
	if _, ok := fetchHCAgents(); ok {
		t.Fatal("server down should report !ok")
	}
}

func mixedAgentModel() *Model {
	m := agentModel()
	m.agents = append(m.agents,
		HerdrAgent{Source: agentSourceHC, Address: "t8", Workspace: "herdr manager", Tab: "1", Status: "working"},
		HerdrAgent{Source: agentSourceHC, Address: "t9", Quest: "q1", Workspace: "webapp", Tab: "fix", Status: "blocked"},
	)
	return m
}

func TestMatchAgentHCPinAndLegacyPins(t *testing.T) {
	m := mixedAgentModel()
	if a, ok := m.matchAgent("hc:t8"); !ok || a.Address != "t8" || m.agentState("hc:t8") != "working" {
		t.Fatalf("hc pin didn't resolve: %+v ok=%v", a, ok)
	}
	if m.agentLabel("hc:t8") != "herdr manager · 1" {
		t.Fatalf("hc label = %q", m.agentLabel("hc:t8"))
	}
	if m.agentState("hc:t77") != "none" {
		t.Fatal("dead hc pin should read none")
	}
	if a, ok := m.matchAgent("sess-uuid-2"); !ok || a.ID != "term_bbb" {
		t.Fatal("session pin broke with hc agents present")
	}
	if a, ok := m.matchAgent("w0"); !ok || a.ID != "term_ccc" {
		t.Fatal("legacy workspace pin broke with hc agents present")
	}
}

func TestPickerListsBothSources(t *testing.T) {
	m := mixedAgentModel()
	items := m.agentPickerItems()
	ids := map[string]string{}
	for _, it := range items {
		ids[it.ID] = it.Label
	}
	if ids["hc:t8"] != "herdr manager · 1" || ids["sess-uuid-1"] != "main · task a" {
		t.Fatalf("picker items = %+v", items)
	}
	tui, _ := m.matchAgent("sess-uuid-1")
	app, _ := m.matchAgent("hc:t8")
	if agentSourceTag(tui) != "TUI" || agentSourceTag(app) != "App" {
		t.Fatal("source tags wrong")
	}
}

func TestSyncHCQuestLabels(t *testing.T) {
	m := mixedAgentModel()
	m.store = &store.Store{Quests: []model.Quest{
		{ID: "q1"},
		{ID: "q2", AgentWorkspaces: []string{"hc:t9", "sess-uuid-1", "hc:t8"}},
	}}
	if !m.healAgentPins() {
		t.Fatal("heal should adopt/drop by label")
	}
	if got := m.store.Quests[0].AgentWorkspaces; !reflect.DeepEqual(got, []string{"hc:t9"}) {
		t.Fatalf("q1 should adopt its labeled terminal, got %v", got)
	}
	if got := m.store.Quests[1].AgentWorkspaces; !reflect.DeepEqual(got, []string{"sess-uuid-1", "hc:t8"}) {
		t.Fatalf("q2 should drop t9 (labeled for q1) and keep the rest, got %v", got)
	}
	if m.healAgentPins() {
		t.Fatal("second heal should be a no-op")
	}
}

func TestSyncHCIgnoresUnknownQuestLabel(t *testing.T) {
	m := &Model{agents: []HerdrAgent{{Source: agentSourceHC, Address: "t3", Quest: "deleted"}}}
	m.store = &store.Store{Quests: []model.Quest{{ID: "q1"}}}
	if m.healAgentPins() {
		t.Fatal("a label naming no quest must not change data")
	}
}

func TestPinAndUnpinLabelTerminal(t *testing.T) {
	calls := fakeHC(t, true, func([]string) ([]byte, error) { return nil, nil })
	m := mixedAgentModel()
	m.store = &store.Store{Quests: []model.Quest{{ID: "q1"}, {ID: "q2"}}}

	if m.hcLabelPin("sess-uuid-1", "q2") != nil {
		t.Fatal("TUI pin must not label anything")
	}
	cmd := m.hcLabelPin("hc:t8", "q2")
	if cmd == nil {
		t.Fatal("hc pin should label")
	}
	cmd()
	if got := (*calls)[0].args; !reflect.DeepEqual(got, []string{"label", "t8", "quest=q2"}) {
		t.Fatalf("label args = %v", got)
	}
	m.store.Quests[1].AgentWorkspaces = []string{"hc:t8"}

	// A stale poll (label not landed yet) must not undo the pin.
	stale := agentsMsg{agents: []HerdrAgent{{Source: agentSourceHC, Address: "t8", Quest: "q1", Status: "idle"}}, keepTUI: true}
	m.agents = m.mergeAgents(stale)
	m.healAgentPins()
	if got := m.store.Quests[1].AgentWorkspaces; !reflect.DeepEqual(got, []string{"hc:t8"}) {
		t.Fatalf("pending label write lost the pin: %v", got)
	}
	if got := m.store.Quests[0].AgentWorkspaces; len(got) != 0 {
		t.Fatalf("pending label write adopted into the old quest: %v", got)
	}

	// Once it lands, unpin removes the label; a stale read can't re-adopt it.
	m.agents = m.mergeAgents(agentsMsg{agents: []HerdrAgent{{Source: agentSourceHC, Address: "t8", Quest: "q2"}}, keepTUI: true})
	m.healAgentPins()
	m.store.Quests[1].AgentWorkspaces = nil
	if c := m.hcUnlabelPin("q2", "hc:t8"); c == nil {
		t.Fatal("unpin should unlabel")
	} else {
		c()
	}
	if got := (*calls)[len(*calls)-1].args; !reflect.DeepEqual(got, []string{"label", "t8", "quest="}) {
		t.Fatalf("unlabel args = %v", got)
	}
	m.agents = m.mergeAgents(agentsMsg{agents: []HerdrAgent{{Source: agentSourceHC, Address: "t8", Quest: "q2"}}, keepTUI: true})
	if m.healAgentPins() {
		t.Fatal("stale read re-adopted an unpinned terminal")
	}

	// After the pending window, the live label wins again.
	m.hcPending["t8"] = hcPendingLabel{quest: "", until: time.Now().Add(-time.Second)}
	if !m.healAgentPins() || !reflect.DeepEqual(m.store.Quests[1].AgentWorkspaces, []string{"hc:t8"}) {
		t.Fatal("expired pending should let the live label adopt")
	}
}

func TestUnpinKeepsOtherQuestsLabel(t *testing.T) {
	fakeHC(t, true, func([]string) ([]byte, error) { return nil, nil })
	m := mixedAgentModel()
	if m.hcUnlabelPin("q2", "hc:t9") != nil {
		t.Fatal("must not strip a label owned by another quest")
	}
	if m.hcUnlabelPin("q1", "sess-uuid-1") != nil {
		t.Fatal("TUI unpin must not touch hc")
	}
}

func TestOpenHCAgentFocusesInHerdrApp(t *testing.T) {
	calls := fakeHC(t, true, func([]string) ([]byte, error) { return nil, nil })
	m := mixedAgentModel()
	m.openAgent("hc:t8")()
	want := []string{"herdr-app", "do", "agent.focus", `{"terminal":"t8"}`}
	if len(*calls) != 1 || !reflect.DeepEqual((*calls)[0].args, want) {
		t.Fatalf("focus calls = %+v", *calls)
	}
	if m.openHCAgent("sess-uuid-1") != nil {
		t.Fatal("TUI pins keep `herdr agent focus`")
	}
}

func TestMergeAgentsKeepsUnfetchedSource(t *testing.T) {
	m := mixedAgentModel()
	got := m.mergeAgents(agentsMsg{agents: []HerdrAgent{{Source: agentSourceHC, Address: "t2"}}, keepTUI: true})
	var tui, hc int
	for _, a := range got {
		if a.Source == agentSourceHC {
			hc++
		} else {
			tui++
		}
	}
	if tui != 3 || hc != 1 {
		t.Fatalf("merge: tui=%d hc=%d", tui, hc)
	}
}

func TestHasTUIPins(t *testing.T) {
	m := &Model{store: &store.Store{Quests: []model.Quest{{ID: "a", AgentWorkspaces: []string{"hc:t8"}}}}}
	if m.hasTUIPins() {
		t.Fatal("hc-only pins shouldn't poll the TUI")
	}
	m.store.Quests[0].AgentWorkspaces = append(m.store.Quests[0].AgentWorkspaces, "sess-uuid-1")
	if !m.hasTUIPins() {
		t.Fatal("a session pin needs the TUI poll")
	}
}

// An older Claude reports no status and names its process after its version;
// its command line still marks it as an agent. A plain shell stays out.
func TestHCAgentFromForegroundCommand(t *testing.T) {
	const sample = `{"id":1,"jsonrpc":"2.0","result":{"terminals":[` +
		`{"address":"t4","labels":{"where":"chatbot-floating-docked / 1"},"state":"live","status":null,"cwd":"/w/chatbot","foreground":{"argv":["claude","--continue"],"cwd":"/w/chatbot","name":"2.1.289"}},` +
		`{"address":"t6","labels":{"where":"webapp / 1"},"state":"live","status":null,"foreground":{"argv":["/bin/zsh"],"cwd":"/w/webapp","name":"zsh"}},` +
		`{"address":"t7","labels":{"where":"x / 1"},"state":"live","status":null,"foreground":{"argv":["node","/usr/lib/codex.js"],"cwd":"/w/x"}}` +
		`]}}` + "\n"
	fakeHC(t, true, func(args []string) ([]byte, error) { return []byte(sample), nil })
	agents, ok := fetchHCAgents()
	if !ok {
		t.Fatal("fetch failed")
	}
	want := []HerdrAgent{
		{Source: agentSourceHC, Address: "t4", Workspace: "chatbot-floating-docked", Tab: "1", Status: "unknown", Cwd: "/w/chatbot"},
		{Source: agentSourceHC, Address: "t7", Workspace: "x", Tab: "1", Status: "unknown", Cwd: "/w/x"},
	}
	if !reflect.DeepEqual(agents, want) {
		t.Fatalf("agents:\n got %+v\nwant %+v", agents, want)
	}
}

func TestPreferAppOverTUIInSameFolder(t *testing.T) {
	agents := []HerdrAgent{
		{ID: "term_a", Session: "s-a", Workspace: "chatbot-floating-docked", Tab: "1", Cwd: "/w/chatbot/"},
		{ID: "term_b", Session: "s-b", Workspace: "csr", Tab: "1", Cwd: "/w/csr"},
		{ID: "term_c", Session: "s-c", Workspace: "nowhere", Tab: "1"},
		{Source: agentSourceHC, Address: "t4", Workspace: "chatbot-floating-docked", Tab: "1", Cwd: "/w/chatbot"},
	}
	got := preferApp(agents)
	var keys []string
	for _, a := range got {
		keys = append(keys, a.pinKey())
	}
	if want := []string{"s-b", "s-c", "hc:t4"}; !reflect.DeepEqual(keys, want) {
		t.Fatalf("preferApp: got %v want %v", keys, want)
	}
}

func TestOpenTUIPinGoesToAppTwin(t *testing.T) {
	calls := fakeHC(t, true, func(args []string) ([]byte, error) { return nil, nil })
	m := &Model{agents: []HerdrAgent{
		{ID: "term_a", Session: "s-a", Workspace: "chatbot-floating-docked", Cwd: "/w/chatbot"},
		{Source: agentSourceHC, Address: "t4", Workspace: "chatbot-floating-docked", Cwd: "/w/chatbot"},
	}}
	cmd := m.openAgent("s-a")
	if cmd == nil {
		t.Fatal("no command")
	}
	cmd()
	if len(*calls) != 1 || !reflect.DeepEqual((*calls)[0].args, []string{"herdr-app", "do", "agent.focus", `{"terminal":"t4"}`}) {
		t.Fatalf("want focus of t4 in the app, got %+v", *calls)
	}
}
