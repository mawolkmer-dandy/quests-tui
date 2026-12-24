package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/mawolkmer-dandy/quests-tui/internal/app"
	"github.com/mawolkmer-dandy/quests-tui/internal/config"
	"github.com/mawolkmer-dandy/quests-tui/internal/lab"
	"github.com/mawolkmer-dandy/quests-tui/internal/model"
	"github.com/mawolkmer-dandy/quests-tui/internal/quickadd"
	"github.com/mawolkmer-dandy/quests-tui/internal/remote"
	"github.com/mawolkmer-dandy/quests-tui/internal/store"
	"github.com/mawolkmer-dandy/quests-tui/internal/thingsimport"
	"github.com/mawolkmer-dandy/quests-tui/internal/ui"
)

// version is stamped at build time via -ldflags "-X main.version=…" (see the
// Makefile and the Homebrew formula). It stays "dev" for a plain `go build`.
var version = "dev"

func main() {
	// Subcommands are dispatched before flag.Parse so their own flags (e.g.
	// `quests add --to Homestead …`) aren't swallowed as positionals.
	if len(os.Args) >= 2 {
		switch os.Args[1] {
		case "add":
			runAdd(os.Args[2:])
			return
		case "campaigns":
			runCampaigns(os.Args[2:])
			return
		case "remote":
			runRemote(os.Args[2:])
			return
		}
	}

	showVersion := flag.Bool("version", false, "print the version and exit")
	openLab := flag.Bool("lab", false, "open the animation lab — a gallery for designing/tuning interactions")
	initConfig := flag.Bool("init-config", false, "write a fresh ~/.config/quests/config.toml with every setting at its default (commented), then exit")
	force := flag.Bool("force", false, "with --init-config, overwrite an existing config file")
	importThings := flag.Bool("import-things", false, "import a local Things 3 database into Quests, then exit")
	thingsDB := flag.String("things-db", "", "path to a Things main.sqlite (default: auto-locate); use with --import-things")
	dryRun := flag.Bool("dry-run", false, "with --import-things, preview the import without writing anything")
	replace := flag.Bool("replace", false, "with --import-things, replace existing quests instead of appending (previous data is backed up first)")
	quiet := flag.Bool("quiet", false, "silence all sound effects for this run (does not change your config)")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "quests — a keyboard-and-mouse quest journal TUI\n\nUsage:\n  quests                 launch the app\n  quests add <title…>    capture a quest from anywhere (see `quests add -h`)\n  quests campaigns       list campaign names (one per line)\n  quests --version       print the version\n  quests --init-config   write the default config file\n  quests --import-things import a local Things 3 database\n\nFlags:")
		flag.PrintDefaults()
	}
	flag.Parse()

	if *showVersion {
		fmt.Println("quests", version)
		return
	}

	if *openLab {
		ui.Init(lipgloss.HasDarkBackground(os.Stdin, os.Stdout))
		if err := lab.Run(); err != nil {
			fatal(err)
		}
		return
	}

	dir, err := store.DefaultDir()
	if err != nil {
		fatal(err)
	}

	if *initConfig {
		path := config.Path(dir)
		if _, err := os.Stat(path); err == nil && !*force {
			fmt.Fprintf(os.Stderr, "quests: %s already exists — pass --force to overwrite\n", path)
			os.Exit(1)
		}
		if err := config.WriteSample(path); err != nil {
			fatal(err)
		}
		fmt.Println("quests: wrote default config to", path)
		return
	}

	if *importThings {
		res, err := thingsimport.Run(thingsimport.Options{
			DBPath:   *thingsDB,
			DataPath: filepath.Join(dir, "data.json"),
			DryRun:   *dryRun,
			Replace:  *replace,
		})
		if err != nil {
			fatal(err)
		}
		verb := "imported"
		if *dryRun {
			verb = "would import"
		}
		fmt.Printf("quests: %s %d campaigns and %d quests from %s\n", verb, res.Campaigns, res.Quests(), res.DBPath)
		fmt.Printf("        %d under campaigns · %d on the Questboard · %d in the Vault\n", res.CampaignTasks, res.Questboard, res.Vault)
		if *dryRun {
			fmt.Println("        (dry run — nothing written; drop --dry-run to apply)")
		} else if res.BackupPath != "" {
			fmt.Println("        backed up your previous data to", res.BackupPath)
		}
		return
	}

	// Resolve the terminal's background once, here, before Bubble Tea takes
	// over stdin below. This is a live terminal query (write an OSC-11
	// escape sequence, read the reply); done at any other point it races
	// Bubble Tea's own input reader for that reply, which is read as garbage
	// keystrokes and stalls the whole UI. lipgloss caches the result, so
	// every later AdaptiveColor use just reads this cached value.
	darkBg := lipgloss.HasDarkBackground(os.Stdin, os.Stdout)

	dataPath := filepath.Join(dir, "data.json")

	// Resolve every accent color against the terminal's actual background —
	// icons/colors are a fixed, hardcoded look now (no config surface for
	// them), but light/dark adaptation is still real terminal-detected
	// behavior, not a customization knob.
	ui.Init(darkBg)

	cfg, err := config.Load(config.Path(dir))
	if err != nil {
		// A broken config falls back to defaults; say so rather than dying.
		fmt.Fprintln(os.Stderr, "quests: ignoring invalid config:", err)
	}
	ui.DoneToBottom = cfg.Behavior.DoneToBottom
	ui.MoveMainToTop = cfg.Behavior.MainToTop
	ui.MovePriorityToTop = cfg.Behavior.PriorityToTop
	ui.LowPriorityToBottom = cfg.Behavior.LowPriorityToBottom
	app.ApplyKeys(cfg.Keys)

	// --quiet silences sound for this run only — an in-memory override, never
	// written back to config.toml (unlike the in-app mute toggle).
	if *quiet {
		cfg.Sound.Enabled = false
	}

	s, err := store.Load(dataPath)
	if err != nil {
		fatal(err)
	}

	// Ingest anything captured via `quests add` while the app was closed.
	if n := quickadd.Drain(dir, s); n > 0 {
		if err := store.Save(dataPath, s); err != nil {
			fmt.Fprintln(os.Stderr, "quests: failed to save quick-added tasks:", err)
		}
	}
	// Apply objective check-offs other programs queued meanwhile (open requests
	// are moot at launch).
	if res := remote.Drain(dir, s); res.Changed {
		if err := store.Save(dataPath, s); err != nil {
			fmt.Fprintln(os.Stderr, "quests: failed to save remote changes:", err)
		}
	}

	if cfg.Behavior.Backups {
		if err := store.DailyBackup(dataPath, filepath.Join(dir, "backups"), cfg.Behavior.BackupKeep); err != nil {
			fmt.Fprintln(os.Stderr, "quests: backup failed:", err)
		}
	}

	// Enforce a 15s floor on the sync interval so a misconfigured tiny value
	// can't hammer gh/acli.
	syncSecs := cfg.Behavior.SyncIntervalSecs
	if syncSecs < 15 {
		syncSecs = 15
	}

	m := app.New(s, dataPath, darkBg, app.Options{
		ShowHints:           cfg.Behavior.ShowHints,
		Animations:          cfg.Behavior.Animations,
		Greeting:            cfg.Behavior.Greeting,
		IntegrationsEnabled: cfg.Behavior.IntegrationsEnabled,
		SyncInterval:        time.Duration(syncSecs) * time.Second,
		JiraBaseURL:         cfg.Behavior.JiraBaseURL,
		LDProject:           cfg.Behavior.LDProject,
		LDEnv:               cfg.Behavior.LDEnv,
		CfgPath:             config.Path(dir),
		RailWidthRatio:      cfg.Layout.RailWidthRatio,
		RailBoxRatios:       cfg.Layout.RailBoxRatios,
		DetailWidthRatio:    cfg.Layout.DetailWidthRatio,
		CollapsedSections:   cfg.Layout.CollapsedSections,
		Sound:               cfg.Sound,
	})

	if os.Getenv("QUESTS_DEBUG") != "" {
		logFile, err := tea.LogToFile("quests-debug.log", "debug")
		if err != nil {
			fatal(fmt.Errorf("failed to open debug log: %w", err))
		}
		defer logFile.Close()
		m.SetDebug(true)
	}

	// Alt-screen and all-motion mouse reporting (needed for hover tips —
	// "→ open (tab)", the Vault's "read only" — which need to know where the
	// mouse is even when no button is pressed) are declared per-frame on the
	// View itself now (see Model.View), not as ProgramOptions.
	p := tea.NewProgram(m)
	if _, err := p.Run(); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "quests:", err)
	os.Exit(1)
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "quests: "+format+"\n", args...)
	os.Exit(1)
}

// runAdd handles `quests add [flags] <title…>` — the quick-entry backend a
// global hotkey (Shortcuts, Raycast) calls. It never writes data.json; it
// spools the task (see package quickadd) for the running app or the next
// launch to ingest.
func runAdd(args []string) {
	fs := flag.NewFlagSet("add", flag.ExitOnError)
	to := fs.String("to", "", "campaign to file under (name; case-insensitive, prefix/substring match)")
	inbox := fs.Bool("inbox", false, "file on the Questboard (the default when --to is omitted)")
	asMain := fs.Bool("main", false, "mark as a main quest")
	asSide := fs.Bool("side", false, "mark as a side quest (the default)")
	important := fs.Bool("important", false, "flag as priority work")
	note := fs.String("note", "", "optional description; becomes the quest's body (newlines split into lines)")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "quests add — capture a quest from anywhere\n\nUsage:\n  quests add [flags] <title…>\n  echo \"title\" | quests add [flags]\n\nFlags:")
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)

	if *asMain && *asSide {
		fatalf("add: --main and --side are mutually exclusive")
	}
	if *to != "" && *inbox {
		fatalf("add: --to and --inbox are mutually exclusive")
	}

	title := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if title == "" {
		title = readStdinTitle()
	}
	if title == "" {
		fatalf("add: needs a task title (as arguments or piped on stdin)")
	}

	dir, err := store.DefaultDir()
	if err != nil {
		fatal(err)
	}
	s, err := store.Load(filepath.Join(dir, "data.json"))
	if err != nil {
		fatal(err)
	}

	projectID, target := "", "the Questboard"
	if *to != "" {
		p, err := resolveCampaign(s, *to)
		if err != nil {
			fatal(err)
		}
		projectID, target = p.ID, p.Name
	}

	questType := string(model.QuestTypeSide)
	if *asMain {
		questType = string(model.QuestTypeMain)
	}

	if err := quickadd.Enqueue(dir, quickadd.Entry{
		ID:        store.NewID(),
		Title:     title,
		Note:      *note,
		ProjectID: projectID,
		Type:      questType,
		Important: *important,
		CreatedAt: time.Now(),
	}); err != nil {
		fatal(err)
	}
	fmt.Printf("quests: captured %q → %s\n", title, target)
}

// remoteUsage is the `quests remote` synopsis, printed on any usage error.
const remoteUsage = `usage:
  quests remote objective <questId> <lineId> --done|--undone
  quests remote open <questId>
  quests remote prs <questId> <owner/repo#N> [<owner/repo#N>...]
  quests remote add-objective <questId> [--heading <headingLineId|heading text>] <text...>   (prints the new line id)
  quests remote edit-line <questId> <lineId> <text...>
  quests remote remove-line <questId> <lineId>
  quests remote rename <questId> <title...>
  quests remote status <questId> open|active|done|canceled
  quests remote new [--campaign <id|name>] [--main|--side] <title...>   (prints the new quest id)
  quests remote type <questId> main|side
  quests remote campaign <questId> <id|name> | --area <areaId> | --board
  quests remote body <questId> < lines.json   ([{"id"?, "text", "indent"?}], raw text with "- "/"# " markers; a line without an id gets a new one; Jira, PR and dashboard URLs are captured as links)
  quests remote priority <questId> none|low|medium|high
  quests remote vault <questId> --on|--off
  quests remote schedule <questId> today|tomorrow|nextmon|week|daily|weekdays|weekly|biweekly|clear
  quests remote delete <questId>
  quests remote new-campaign [--area <areaId>] <name...>   (prints the new campaign id)
  quests remote rename-campaign <campaignId> <name...>
  quests remote campaign-area <campaignId> <areaId>|--none
  quests remote delete-campaign <campaignId> [--with-quests]   (its quests stay in its area otherwise)
  quests remote new-area <name...>   (prints the new area id)
  quests remote rename-area <areaId> <name...>
  quests remote delete-area <areaId>   (its campaigns and quests stay, ungrouped)
  quests remote move quest|campaign|area <id> [<beforeId>]   (last when no beforeId)
  quests remote flags <questId> <flagKey> [<flagKey>...]
  quests remote unlink <questId> jira|pr|flag|dashboard|event <link>
Put -- before text that starts with "-".`

// runRemote queues a command for the app (see internal/remote): it never
// writes data.json itself, so it's safe while the app is running. Commands that
// create something (add-objective, new) pick the new id here and print it, so
// the caller can address it right away (the spool applies commands in order).
func runRemote(args []string) {
	if len(args) == 0 {
		fatalf("remote: %s", remoteUsage)
	}
	usageErr := func() { fatalf("remote: %s", remoteUsage) }
	c := remote.Command{ID: store.NewID(), Op: args[0], CreatedAt: time.Now()}
	printID := ""
	switch c.Op {
	case remote.OpObjective:
		fs := flag.NewFlagSet("remote objective", flag.ExitOnError)
		done := fs.Bool("done", false, "mark the objective done")
		undone := fs.Bool("undone", false, "mark the objective not done")
		ids := parseInterleaved(fs, args[1:])
		if *done == *undone || len(ids) != 2 {
			usageErr()
		}
		c.QuestID, c.LineID, c.Done = ids[0], ids[1], *done
	case remote.OpOpen:
		if len(args) != 2 {
			usageErr()
		}
		c.QuestID = args[1]
	case remote.OpPRs:
		if len(args) < 3 {
			usageErr()
		}
		for _, ref := range args[2:] {
			if _, ok := model.ParsePRRef(ref); !ok {
				fatalf("remote: invalid pull request %q (want owner/repo#N)\n%s", ref, remoteUsage)
			}
		}
		c.QuestID, c.PRs = args[1], args[2:]
	case remote.OpAddObjective:
		fs := flag.NewFlagSet("remote add-objective", flag.ExitOnError)
		heading := fs.String("heading", "", "add under this heading (its line id, or its text); default: the end of the body")
		pos := parseInterleaved(fs, args[1:])
		if len(pos) < 2 {
			usageErr()
		}
		c.QuestID, c.Text, c.Heading = pos[0], joinText(pos[1:]), strings.TrimSpace(*heading)
		c.LineID, printID = c.ID, c.ID
	case remote.OpEditLine:
		pos := parseInterleaved(flag.NewFlagSet("remote edit-line", flag.ExitOnError), args[1:])
		if len(pos) < 3 {
			usageErr()
		}
		c.QuestID, c.LineID, c.Text = pos[0], pos[1], joinText(pos[2:])
	case remote.OpRemoveLine:
		if len(args) != 3 {
			usageErr()
		}
		c.QuestID, c.LineID = args[1], args[2]
	case remote.OpRename:
		pos := parseInterleaved(flag.NewFlagSet("remote rename", flag.ExitOnError), args[1:])
		if len(pos) < 2 {
			usageErr()
		}
		c.QuestID, c.Title = pos[0], joinText(pos[1:])
	case remote.OpStatus:
		if len(args) != 3 {
			usageErr()
		}
		c.QuestID, c.Status = args[1], strings.ToLower(strings.TrimSpace(args[2]))
	case remote.OpNew:
		fs := flag.NewFlagSet("remote new", flag.ExitOnError)
		campaign := fs.String("campaign", "", "campaign to file under (its id, or its name: case-insensitive, unique substring); default: the Questboard")
		asMain := fs.Bool("main", false, "make it a main quest")
		asSide := fs.Bool("side", false, "make it a side quest (the default)")
		pos := parseInterleaved(fs, args[1:])
		if len(pos) == 0 {
			usageErr()
		}
		if *asMain && *asSide {
			fatalf("remote: --main and --side are mutually exclusive")
		}
		c.Title, c.Type = joinText(pos), string(model.QuestTypeSide)
		if *asMain {
			c.Type = string(model.QuestTypeMain)
		}
		if strings.TrimSpace(*campaign) != "" {
			p, err := resolveCampaignRef(*campaign)
			if err != nil {
				fatalf("remote: %v", err)
			}
			c.ProjectID = p.ID
		}
		c.QuestID, printID = c.ID, c.ID
	case remote.OpType:
		if len(args) != 3 {
			usageErr()
		}
		c.QuestID, c.Type = args[1], strings.ToLower(strings.TrimSpace(args[2]))
	case remote.OpCampaign:
		fs := flag.NewFlagSet("remote campaign", flag.ExitOnError)
		board := fs.Bool("board", false, "file it on the Questboard")
		area := fs.String("area", "", "file it loose under this area")
		pos := parseInterleaved(fs, args[1:])
		if len(pos) < 1 || (len(pos) > 1) == (*board || *area != "") {
			usageErr()
		}
		c.QuestID, c.Board, c.AreaID = pos[0], *board, *area
		if len(pos) > 1 {
			p, err := resolveCampaignRef(joinText(pos[1:]))
			if err != nil {
				fatalf("remote: %v", err)
			}
			c.ProjectID = p.ID
		}
	case remote.OpBody:
		if len(args) != 2 {
			usageErr()
		}
		c.QuestID = args[1]
		if err := json.NewDecoder(os.Stdin).Decode(&c.Lines); err != nil {
			fatalf("remote: body: reading lines from stdin: %v", err)
		}
		for i := range c.Lines {
			if c.Lines[i].ID == "" {
				c.Lines[i].ID = store.NewID()
			}
		}
	case remote.OpPriority:
		if len(args) != 3 {
			usageErr()
		}
		c.QuestID, c.Priority = args[1], strings.ToLower(strings.TrimSpace(args[2]))
	case remote.OpVault:
		fs := flag.NewFlagSet("remote vault", flag.ExitOnError)
		on := fs.Bool("on", false, "move it into the Vault")
		off := fs.Bool("off", false, "bring it back out of the Vault")
		pos := parseInterleaved(fs, args[1:])
		if *on == *off || len(pos) != 1 {
			usageErr()
		}
		c.QuestID, c.Vaulted = pos[0], *on
	case remote.OpSchedule:
		if len(args) != 3 {
			usageErr()
		}
		muster, rec, ok := remote.Schedule(strings.ToLower(strings.TrimSpace(args[2])), time.Now())
		if !ok {
			fatalf("remote: invalid schedule %q (want one of %s)", args[2], strings.Join(remote.ScheduleNames, ", "))
		}
		c.QuestID, c.Muster, c.Recurrence = args[1], muster, rec
	case remote.OpDelete:
		if len(args) != 2 {
			usageErr()
		}
		c.QuestID = args[1]
	case remote.OpNewCampaign:
		fs := flag.NewFlagSet("remote new-campaign", flag.ExitOnError)
		area := fs.String("area", "", "put it in this area")
		pos := parseInterleaved(fs, args[1:])
		if len(pos) == 0 {
			usageErr()
		}
		c.Title, c.AreaID = joinText(pos), *area
		c.ProjectID, printID = c.ID, c.ID
	case remote.OpRenameCampaign, remote.OpRenameArea:
		if len(args) < 3 {
			usageErr()
		}
		c.Title = joinText(afterDashes(args[2:]))
		if c.Op == remote.OpRenameArea {
			c.AreaID = args[1]
		} else {
			c.ProjectID = args[1]
		}
	case remote.OpDeleteCampaign:
		fs := flag.NewFlagSet("remote delete-campaign", flag.ExitOnError)
		withQuests := fs.Bool("with-quests", false, "delete its quests too")
		pos := parseInterleaved(fs, args[1:])
		if len(pos) != 1 {
			usageErr()
		}
		c.ProjectID, c.WithQuests = pos[0], *withQuests
	case remote.OpNewArea:
		if len(args) < 2 {
			usageErr()
		}
		c.Title = joinText(afterDashes(args[1:]))
		c.AreaID, printID = c.ID, c.ID
	case remote.OpCampaignArea:
		if len(args) != 3 {
			usageErr()
		}
		c.ProjectID = args[1]
		if args[2] != "--none" {
			c.AreaID = args[2]
		}
	case remote.OpDeleteArea:
		if len(args) != 2 {
			usageErr()
		}
		c.AreaID = args[1]
	case remote.OpMove:
		if len(args) != 3 && len(args) != 4 {
			usageErr()
		}
		c.Kind, c.ItemID = args[1], args[2]
		if len(args) == 4 {
			c.BeforeID = args[3]
		}
	case remote.OpFlags:
		if len(args) < 3 {
			usageErr()
		}
		c.QuestID, c.Values = args[1], args[2:]
	case remote.OpUnlink:
		if len(args) != 4 {
			usageErr()
		}
		c.QuestID, c.Kind, c.Values = args[1], args[2], args[3:]
	default:
		fatalf("remote: unknown command %q\n%s", c.Op, remoteUsage)
	}
	if err := c.Validate(); err != nil {
		fatalf("remote: %v", err)
	}
	dir, err := store.DefaultDir()
	if err != nil {
		fatal(err)
	}
	if err := remote.Enqueue(dir, c); err != nil {
		fatal(err)
	}
	if printID != "" {
		fmt.Println(printID)
	}
}

// parseInterleaved parses fs's flags wherever they appear among args and
// returns the positionals in order; everything after a "--" is positional.
func parseInterleaved(fs *flag.FlagSet, args []string) []string {
	var tail []string
	for i, a := range args {
		if a == "--" {
			args, tail = args[:i], args[i+1:]
			break
		}
	}
	var pos []string
	for len(args) > 0 {
		_ = fs.Parse(args)
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
	return append(pos, tail...)
}

// joinText joins positional words into one line of text, so both
// `edit-line q l "new text"` and `edit-line q l new text` work.
func afterDashes(words []string) []string {
	if len(words) > 0 && words[0] == "--" {
		return words[1:]
	}
	return words
}

func joinText(words []string) string {
	return strings.TrimSpace(strings.Join(words, " "))
}

// resolveCampaignRef finds a non-archived campaign by exact id, else by name
// (see resolveCampaign), reading data.json without writing it.
func resolveCampaignRef(ref string) (*model.Project, error) {
	dir, err := store.DefaultDir()
	if err != nil {
		return nil, err
	}
	s, err := store.Load(filepath.Join(dir, "data.json"))
	if err != nil {
		return nil, err
	}
	for i := range s.Projects {
		if p := &s.Projects[i]; p.ID == strings.TrimSpace(ref) && !p.Archived {
			return p, nil
		}
	}
	if id := strings.TrimSpace(ref); remote.PendingCampaign(dir, id) {
		return &model.Project{ID: id}, nil
	}
	return resolveCampaign(s, ref)
}

// runCampaigns prints one active campaign name per line — the list a picker
// (Shortcuts' "Choose from List", Raycast) feeds back into `add --to`.
func runCampaigns(_ []string) {
	dir, err := store.DefaultDir()
	if err != nil {
		fatal(err)
	}
	s, err := store.Load(filepath.Join(dir, "data.json"))
	if err != nil {
		fatal(err)
	}
	for _, name := range activeCampaignNames(s) {
		fmt.Println(name)
	}
}

func readStdinTitle() string {
	fi, err := os.Stdin.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice != 0 {
		return "" // a terminal, not a pipe — don't block waiting for input
	}
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// resolveCampaign maps a user-typed name to a single non-archived campaign:
// an exact (case-insensitive) match wins; otherwise a unique substring match.
// Ambiguity or no match is a clear error listing what's available.
func resolveCampaign(s *store.Store, query string) (*model.Project, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	var exact, subs []*model.Project
	for i := range s.Projects {
		p := &s.Projects[i]
		if p.Archived {
			continue
		}
		name := strings.ToLower(p.Name)
		switch {
		case name == q:
			exact = append(exact, p)
		case strings.Contains(name, q):
			subs = append(subs, p)
		}
	}
	if len(exact) == 1 {
		return exact[0], nil
	}
	matches := exact
	if len(matches) == 0 {
		matches = subs
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) == 0 {
		avail := activeCampaignNames(s)
		if len(avail) == 0 {
			return nil, fmt.Errorf("no campaign matching %q (there are no campaigns yet)", query)
		}
		return nil, fmt.Errorf("no campaign matching %q; available: %s", query, strings.Join(avail, ", "))
	}
	names := make([]string, len(matches))
	for i, p := range matches {
		names[i] = p.Name
	}
	return nil, fmt.Errorf("%q is ambiguous — matches: %s", query, strings.Join(names, ", "))
}

func activeCampaignNames(s *store.Store) []string {
	var names []string
	for _, p := range s.Projects {
		if !p.Archived {
			names = append(names, p.Name)
		}
	}
	sort.Strings(names)
	return names
}
