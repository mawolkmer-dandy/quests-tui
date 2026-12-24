package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Herdr desktop app agents. The app's terminals run in herdr-core (`hc`), next
// to the older herdr TUI's agents (agents.go). An hc terminal is an agent when
// its program reports a status (OSC 7501). A quest pins one as "hc:<address>"
// in AgentWorkspaces and labels the terminal quest=<questId>; the label is the
// ownership truth, so a terminal labeled from elsewhere (Herdr's sidebar) is
// adopted by its quest, and a pin whose terminal now carries another quest's
// label is dropped.

const (
	agentSourceHC = "hc"
	hcPinPrefix   = "hc:"
	hcQuestLabel  = "quest"

	// agentExecTimeout bounds every agent-source call so a wedged server never
	// stalls the poll; both CLIs answer over a local socket in milliseconds.
	agentExecTimeout = 1500 * time.Millisecond

	// hcPendingTTL is how long a label write we issued masks contrary reads
	// (a poll that raced the write) before the live label wins again.
	hcPendingTTL = 10 * time.Second
)

// hcListRequest is the herdr-core JSON-RPC call that returns full terminals
// (labels and status object included); `hc ls --json` omits labels.
const hcListRequest = `{"jsonrpc":"2.0","id":1,"method":"terminal.list","params":{}}` + "\n"

// hcRunner runs `hc` with optional stdin; swapped out in tests.
var hcRunner = func(stdin string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), agentExecTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "hc", args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	return cmd.Output()
}

// herdrAppRunner runs `herdr-app`; swapped out in tests.
var herdrAppRunner = func(args ...string) ([]byte, error) {
	return runCmdTimeout(agentExecTimeout, "herdr-app", args...)
}

// hcInstalled reports whether `hc` is on PATH (checked once).
var hcInstalled = sync.OnceValue(func() bool {
	_, err := exec.LookPath("hc")
	return err == nil
})

// hcPendingLabel is a quest label write we issued and haven't seen land yet.
type hcPendingLabel struct {
	quest string
	until time.Time
}

// hcTerminal is one herdr-core terminal, from the API list or `hc ls --json`.
type hcTerminal struct {
	Address string            `json:"address"`
	State   string            `json:"state"`
	Where   string            `json:"where"`
	Title   string            `json:"title"`
	Labels  map[string]string `json:"labels"`
	Status  json.RawMessage   `json:"status"`
	Cwd     string            `json:"cwd"`
	// Foreground is what runs in the terminal now (API list only).
	Foreground *struct {
		Argv []string `json:"argv"`
		Cwd  string   `json:"cwd"`
	} `json:"foreground"`
}

// agentCommands are coding agents recognized by their command, for agents too
// old to report a status (an older Claude names its process after its version,
// so the command line is what's reliable).
var agentCommands = map[string]bool{
	"claude": true, "codex": true, "opencode": true, "pi": true, "omp": true, "gemini": true,
	"copilot": true, "droid": true, "kimi": true, "kilo": true, "aider": true, "amp": true,
	"cursor-agent": true, "devin": true,
}

// runsAgent reports whether the terminal's foreground command is a known agent,
// directly or through an interpreter (`node …/claude`).
func (t hcTerminal) runsAgent() bool {
	if t.Foreground == nil {
		return false
	}
	for i, arg := range t.Foreground.Argv {
		if i > 1 {
			break
		}
		name := filepath.Base(arg)
		if agentCommands[strings.TrimSuffix(name, filepath.Ext(name))] {
			return true
		}
	}
	return false
}

// cwd is where the terminal's program runs now, else where the terminal started.
func (t hcTerminal) cwd() string {
	if t.Foreground != nil && t.Foreground.Cwd != "" {
		return t.Foreground.Cwd
	}
	return t.Cwd
}

// status reads the terminal's reported state: an object {state, app} from the
// API, or a bare string from `hc ls --json`. Empty when nothing is reported.
func (t hcTerminal) status() string {
	raw := bytes.TrimSpace(t.Status)
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var obj struct {
		State string `json:"state"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return obj.State
	}
	return ""
}

func (t hcTerminal) where() string {
	if t.Where != "" {
		return t.Where
	}
	return t.Labels["where"]
}

// hcStatusWord maps a herdr-core state onto the shared status words.
func hcStatusWord(state string) string {
	switch state {
	case "working", "blocked", "done", "idle":
		return state
	case "error":
		return "blocked"
	default:
		return "unknown"
	}
}

// parseHCRPCList decodes `hc connect`'s answer to hcListRequest.
func parseHCRPCList(out []byte) ([]hcTerminal, error) {
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		var resp struct {
			ID     json.RawMessage `json:"id"`
			Result *struct {
				Terminals []hcTerminal `json:"terminals"`
			} `json:"result"`
		}
		if json.Unmarshal(sc.Bytes(), &resp) != nil || string(resp.ID) != "1" {
			continue
		}
		if resp.Result == nil {
			return nil, errors.New("hc: terminal.list failed")
		}
		return resp.Result.Terminals, nil
	}
	return nil, errors.New("hc: no terminal.list response")
}

// parseHCLs decodes `hc ls --json` (no labels: pins still match by address).
func parseHCLs(out []byte) ([]hcTerminal, error) {
	var resp struct {
		Terminals []hcTerminal `json:"terminals"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return nil, err
	}
	return resp.Terminals, nil
}

// hcAgentFromTerminal converts a live terminal into an agent; ok is false for
// a plain shell (no reported status, no quest label, no known agent running).
func hcAgentFromTerminal(t hcTerminal) (HerdrAgent, bool) {
	if t.Address == "" || (t.State != "" && t.State != "live") {
		return HerdrAgent{}, false
	}
	state := t.status()
	quest := t.Labels[hcQuestLabel]
	if state == "" && quest == "" && !t.runsAgent() {
		return HerdrAgent{}, false
	}
	ws, tab, _ := strings.Cut(t.where(), " / ")
	if ws == "" && tab == "" {
		ws = t.Title
		if ws == "" {
			ws = t.Address
		}
	}
	return HerdrAgent{
		Source:    agentSourceHC,
		Address:   t.Address,
		Quest:     quest,
		Workspace: strings.TrimSpace(ws),
		Tab:       strings.TrimSpace(tab),
		Status:    hcStatusWord(state),
		Cwd:       t.cwd(),
	}, true
}

// fetchHCAgents lists herdr-core agents with one call. ok is false when hc
// isn't installed or its server can't answer.
func fetchHCAgents() (agents []HerdrAgent, ok bool) {
	if !hcInstalled() {
		return nil, false
	}
	var terms []hcTerminal
	out, err := hcRunner(hcListRequest, "connect")
	if err == nil {
		terms, err = parseHCRPCList(out)
	}
	if err != nil {
		out, err = hcRunner("", "ls", "--json")
		if err != nil {
			return nil, false
		}
		if terms, err = parseHCLs(out); err != nil {
			return nil, false
		}
	}
	for _, t := range terms {
		if a, ok := hcAgentFromTerminal(t); ok {
			agents = append(agents, a)
		}
	}
	return agents, true
}

// fetchAgents queries each source; a source skipped or failed is flagged so
// mergeAgents keeps its previous entries instead of blanking them.
func fetchAgents(withTUI bool) (agentsMsg, bool) {
	msg := agentsMsg{keepTUI: true, keepHC: true}
	if withTUI {
		if tui, ok := fetchHerdrAgents(); ok {
			msg.agents = append(msg.agents, tui...)
			msg.keepTUI = false
		}
	}
	if hc, ok := fetchHCAgents(); ok {
		msg.agents = append(msg.agents, hc...)
		msg.keepHC = false
	}
	return msg, !msg.keepTUI || !msg.keepHC
}

// fetchAgentsCmd runs fetchAgents off the UI goroutine.
func fetchAgentsCmd(withTUI bool) tea.Cmd {
	return func() tea.Msg {
		msg, ok := fetchAgents(withTUI)
		if !ok {
			return nil
		}
		return msg
	}
}

// pollAgentsCmd is the poll's refresh: hc always (one call), the TUI's three
// calls only while a quest pins a TUI agent.
func (m *Model) pollAgentsCmd() tea.Cmd {
	return fetchAgentsCmd(m.hasTUIPins())
}

func (m *Model) hasTUIPins() bool {
	if m.store == nil {
		return false
	}
	for i := range m.store.Quests {
		for _, pin := range m.store.Quests[i].AgentWorkspaces {
			if !isHCPin(pin) {
				return true
			}
		}
	}
	return false
}

// wantsAgentPoll keeps the poll running while anything is pinned, or while hc
// is installed so terminals labeled from elsewhere are adopted.
func (m *Model) wantsAgentPoll() bool {
	return m.hasAgentLinks() || hcInstalled()
}

// mergeAgents applies a refresh, carrying over the previous entries of any
// source that wasn't (successfully) fetched.
func (m *Model) mergeAgents(msg agentsMsg) []HerdrAgent {
	out := append([]HerdrAgent(nil), msg.agents...)
	for _, a := range m.agents {
		isHC := a.Source == agentSourceHC
		if (isHC && msg.keepHC) || (!isHC && msg.keepTUI) {
			out = append(out, a)
		}
	}
	return out
}

func isHCPin(pin string) bool { return strings.HasPrefix(pin, hcPinPrefix) }

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func samePlace(a, b string) bool {
	return a != "" && b != "" && filepath.Clean(a) == filepath.Clean(b)
}

// appTwin is the Herdr app agent running in the same folder as herdr TUI agent a.
func appTwin(agents []HerdrAgent, a HerdrAgent) (HerdrAgent, bool) {
	if a.Source == agentSourceHC {
		return HerdrAgent{}, false
	}
	for _, b := range agents {
		if b.Source == agentSourceHC && samePlace(a.Cwd, b.Cwd) {
			return b, true
		}
	}
	return HerdrAgent{}, false
}

// preferApp drops herdr TUI agents whose folder is also open in the Herdr app:
// the app's agent is the one to pick.
func preferApp(agents []HerdrAgent) []HerdrAgent {
	out := make([]HerdrAgent, 0, len(agents))
	for _, a := range agents {
		if _, ok := appTwin(agents, a); !ok {
			out = append(out, a)
		}
	}
	return out
}

// matchHCAgent resolves an "hc:<address>" pin to its live terminal.
func (m *Model) matchHCAgent(pin string) (HerdrAgent, bool) {
	addr := strings.TrimPrefix(pin, hcPinPrefix)
	for _, a := range m.agents {
		if a.Source == agentSourceHC && a.Address == addr {
			return a, true
		}
	}
	return HerdrAgent{}, false
}

// agentSourceTag names where an agent runs: the Herdr app or the herdr TUI.
func agentSourceTag(a HerdrAgent) string {
	if a.Source == agentSourceHC {
		return "App"
	}
	return "TUI"
}

// hcLabelPending reports whether a label write we issued for a's terminal is
// still in flight (the live label disagrees and the write is recent).
func (m *Model) hcLabelPending(a HerdrAgent, now time.Time) bool {
	p, ok := m.hcPending[a.Address]
	if !ok {
		return false
	}
	if a.Quest == p.quest || now.After(p.until) {
		delete(m.hcPending, a.Address)
		return false
	}
	return true
}

// setHCQuestLabel records a label write locally (pending + the cached agent)
// and returns the command that performs it; value "" removes the label.
func (m *Model) setHCQuestLabel(addr, value string) tea.Cmd {
	if m.hcPending == nil {
		m.hcPending = map[string]hcPendingLabel{}
	}
	m.hcPending[addr] = hcPendingLabel{quest: value, until: time.Now().Add(hcPendingTTL)}
	for i := range m.agents {
		if m.agents[i].Source == agentSourceHC && m.agents[i].Address == addr {
			m.agents[i].Quest = value
		}
	}
	return func() tea.Msg {
		_, _ = hcRunner("", "label", addr, hcQuestLabel+"="+value)
		return nil
	}
}

// hcLabelPin labels a newly pinned hc terminal quest=<questID>; nil for a TUI pin.
func (m *Model) hcLabelPin(pin, questID string) tea.Cmd {
	if !isHCPin(pin) {
		return nil
	}
	return m.setHCQuestLabel(strings.TrimPrefix(pin, hcPinPrefix), questID)
}

// hcUnlabelPin removes the quest label from an unpinned live hc terminal,
// unless the label names another quest (that quest owns it now).
func (m *Model) hcUnlabelPin(questID, pin string) tea.Cmd {
	if !isHCPin(pin) {
		return nil
	}
	a, ok := m.matchHCAgent(pin)
	if !ok || (a.Quest != "" && a.Quest != questID) {
		return nil
	}
	return m.setHCQuestLabel(a.Address, "")
}

// syncHCQuestLabels makes AgentWorkspaces follow the quest labels: a live
// terminal labeled quest=<id> is pinned to that quest, and an hc pin whose
// terminal is labeled for a different quest is dropped. Reports a change.
func (m *Model) syncHCQuestLabels() bool {
	if m.store == nil {
		return false
	}
	now := time.Now()
	settled := map[string]bool{}
	for _, a := range m.agents {
		if a.Source == agentSourceHC && !m.hcLabelPending(a, now) {
			settled[a.Address] = true
		}
	}
	changed := false
	for i := range m.store.Quests {
		q := &m.store.Quests[i]
		var kept []string
		dropped := false
		for _, pin := range q.AgentWorkspaces {
			a, ok := m.matchHCAgent(pin)
			if isHCPin(pin) && ok && settled[a.Address] && a.Quest != "" && a.Quest != q.ID {
				dropped = true
				continue
			}
			kept = append(kept, pin)
		}
		if dropped {
			q.AgentWorkspaces = kept
			changed = true
		}
	}
	for _, a := range m.agents {
		if a.Source != agentSourceHC || a.Quest == "" || !settled[a.Address] {
			continue
		}
		q := m.findQuest(a.Quest)
		if q == nil || indexOfStr(q.AgentWorkspaces, a.pinKey()) >= 0 {
			continue
		}
		q.AgentWorkspaces = append(q.AgentWorkspaces, a.pinKey())
		changed = true
	}
	return changed
}

// openHCAgent shows an hc agent in the Herdr app; nil when pin isn't one.
func (m *Model) openHCAgent(pin string) tea.Cmd {
	if !isHCPin(pin) {
		return nil
	}
	addr := strings.TrimPrefix(pin, hcPinPrefix)
	args, err := json.Marshal(map[string]string{"terminal": addr})
	if err != nil {
		return nil
	}
	return func() tea.Msg {
		_, _ = herdrAppRunner("do", "agent.focus", string(args))
		return nil
	}
}
