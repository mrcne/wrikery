package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"golang.org/x/term"

	"github.com/charmbracelet/colorprofile"
	"github.com/mrcne/wrikery/internal/auth"
	"github.com/mrcne/wrikery/internal/cli"
	"github.com/mrcne/wrikery/internal/config"
	"github.com/mrcne/wrikery/internal/demo"
	"github.com/mrcne/wrikery/internal/store"
	"github.com/mrcne/wrikery/internal/ui"
	"github.com/mrcne/wrikery/pkg/wrike"
)

// version and commit are set through ldflags by the release build.
// A go install build has no ldflags,
// so buildVersion and buildCommit fall back to the build info the toolchain recorded.
var (
	version = "dev"
	commit  = ""
)

func buildVersion() string {
	if version != "dev" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return version
}

func buildCommit() string {
	if commit != "" {
		return commit
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				return s.Value
			}
		}
	}
	return ""
}

// versionLine formats the --version output:
// it shortens a full commit hash to seven characters and drops the parentheses when no commit is known.
// A version from git describe on an untagged build already contains the short hash, so the parentheses go too.
func versionLine(version, commit, goVersion string) string {
	if len(commit) > 7 {
		commit = commit[:7]
	}
	if commit == "" || strings.Contains(version, commit) {
		return fmt.Sprintf("wrikery %s %s", version, goVersion)
	}
	return fmt.Sprintf("wrikery %s (%s) %s", version, commit, goVersion)
}

// rootOpts holds the global flags.
// offline is read through offlineArg, the line may not have named it.
type rootOpts struct {
	version, demo, logout, noColor, offline bool
	config                                  string
}

// rootFlags defines the global flags on a fresh set, the one the help page and the manual list.
// The set prints nothing on its own, parseRoot prints the page or the error, so its Usage is a no-op and its output is discarded.
func rootFlags() (*flag.FlagSet, *rootOpts) {
	o := &rootOpts{}
	fs := flag.NewFlagSet("wrikery", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	fs.BoolVar(&o.version, "version", false, "print the version and exit")
	fs.BoolVar(&o.demo, "demo", false, "run on built in sample data, no token and no network")
	fs.BoolVar(&o.logout, "logout", false, "sign out, remove the stored token or session, and exit")
	fs.StringVar(&o.config, "config", "", "read the config file at `PATH` instead of the default")
	fs.BoolVar(&o.noColor, "no-color", false, "plain output without colors, NO_COLOR in the environment does the same")
	fs.BoolVar(&o.offline, "offline", false, "start without syncing, nothing is pulled or sent, R in the interface goes online, wins over offline in the config")
	return fs, o
}

// parseRoot parses the command line.
// done means the run is over: the help page went to stdout (0), or a flag was wrong and the error and the page went to stderr (2).
func parseRoot(fs *flag.FlagSet, args []string, stdout, stderr io.Writer) (code int, done bool) {
	switch err := fs.Parse(args); {
	case errors.Is(err, flag.ErrHelp):
		_, _ = fmt.Fprint(stdout, cli.HelpPage(fs))
		return 0, true
	case err != nil:
		_, _ = fmt.Fprintln(stderr, "wrikery: "+cli.FlagError(err))
		_, _ = fmt.Fprint(stderr, cli.HelpPage(fs))
		return 2, true
	}
	return 0, false
}

func main() {
	fs, o := rootFlags()
	if code, done := parseRoot(fs, os.Args[1:], os.Stdout, os.Stderr); done {
		os.Exit(code)
	}
	if fs.NArg() > 0 {
		os.Exit(runCommand(fs.Args(), fs, o))
	}
	if o.version {
		fmt.Println(versionLine(buildVersion(), buildCommit(), runtime.Version()))
		return
	}
	if err := run(o.demo, o.logout, o.config, o.noColor, offlineArg(fs, &o.offline)); err != nil {
		fmt.Fprintln(os.Stderr, "wrikery: "+err.Error())
		os.Exit(1)
	}
}

// offlineArg is --offline as the command line gave it, nil when the line did not name it and the config decides.
// A plain bool cannot tell --offline=false from no flag, and the false must win over offline = true in the file.
func offlineArg(fs *flag.FlagSet, value *bool) *bool {
	var given *bool
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "offline" {
			given = value
		}
	})
	return given
}

// offlineMode is the flag when the command line gave it, the config key otherwise.
func offlineMode(cfg config.Config, arg *bool) bool {
	if arg != nil {
		return *arg
	}
	return cfg.Offline
}

// setup resolves the paths and loads the config file, the part of a start every mode shares.
func setup(configPath string) (config.Paths, config.Config, error) {
	paths, err := config.DefaultPaths()
	if err != nil {
		return config.Paths{}, config.Config{}, err
	}
	if configPath != "" {
		// The default path may be missing and then the defaults apply, a path given by hand is a typo when it is missing.
		if _, err := os.Stat(configPath); err != nil {
			return config.Paths{}, config.Config{}, fmt.Errorf("reading the config file: %w", err)
		}
		paths.ConfigFile = configPath
	}
	if err := paths.EnsureDirs(); err != nil {
		return config.Paths{}, config.Config{}, err
	}
	cfg, err := config.Load(paths.ConfigFile)
	if err != nil {
		return config.Paths{}, config.Config{}, err
	}
	return paths, cfg, nil
}

func run(demoMode, logout bool, configPath string, noColor bool, offlineFlag *bool) (err error) {
	// The profile starts first, so it covers the store's open with its migrations and a demo's seeding.
	stopProfile, err := startProfile(os.Getenv(envProfile))
	if err != nil {
		return err
	}
	// The final model stays reachable until the heap profile is written, so the profile shows what the last screen held.
	var final tea.Model
	defer func() {
		err = errors.Join(err, stopProfile())
		runtime.KeepAlive(final)
	}()
	var progOpts []tea.ProgramOption
	if p := colorProfile(noColor); p == colorprofile.NoTTY {
		// Any other profile is left to bubbletea, which also asks the terminal what the environment does not say.
		progOpts = append(progOpts, tea.WithColorProfile(p))
	}
	paths, cfg, err := setup(configPath)
	if err != nil {
		return err
	}
	tokens := auth.Tokens{TokenFile: paths.TokenFile, SessionFile: paths.SessionFile, LockFile: paths.AuthLockFile}
	if logout {
		if err := tokens.Delete(); err != nil {
			return err
		}
		fmt.Println("signed out")
		return nil
	}

	logFile, err := openLog(paths.LogFile, demoMode)
	if err != nil {
		return err
	}
	defer func() { _ = logFile.Close() }()
	level := new(slog.LevelVar) // the settings screen changes it while the app runs
	level.Set(cfg.SlogLevel())
	slog.SetDefault(slog.New(slog.NewTextHandler(logFile, &slog.HandlerOptions{Level: level})))

	// The terminal is asked for its background once, and only when the file leaves the theme to it.
	// The interface resolves auto itself, so the config travels as the file has it and a save hands the same shape back.
	autoTheme := ""
	if cfg.UI.Theme == "auto" {
		autoTheme = resolveTheme(cfg.UI, true).Theme
	}

	if demoMode {
		tasks, comments, err := demoSize()
		if err != nil {
			return err
		}
		// ctrl+c before the interface draws stops the seeding of a large demo, and its directory goes with it.
		seeding, stopSeeding := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		st, _, cleanup, err := openDemoStore(seeding, time.Now(), tasks, comments)
		stopSeeding()
		if err != nil {
			return err
		}
		defer cleanup()
		if cfg.Budget.Source == "" {
			// The demo's own field shows the time line without a config file, a configured source stays so a user sees their setting against the demo.
			cfg.Budget = config.BudgetConfig{Source: "field", Field: demo.BudgetField}
		}
		p := tea.NewProgram(ui.New(ui.Options{
			Version: buildVersion(), Store: st, Config: cfg, AutoTheme: autoTheme, ConfigFile: paths.ConfigFile, Demo: true,
			Hooks: ui.Hooks{Refresh: func() {}, WakeOutbox: func() {}, OpenURL: openURL, Copy: copyText},
		}), progOpts...)
		if l := startControl(demoSocketPath(paths), controlHandler(p.Send, outboxCounts(st))); l != nil {
			defer func() { _ = l.Close() }()
		}
		final, err = p.Run()
		return err
	}

	st, err := store.Open(paths.DBFile)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	st.Source = store.SourceTUI
	slog.Info("started", "version", buildVersion(), "db", paths.DBFile)

	session, err := tokens.Load()
	firstRun := errors.Is(err, auth.ErrNoToken)
	if err != nil && !firstRun {
		return err
	}
	offline := offlineMode(cfg, offlineFlag)
	if offline && firstRun {
		// --offline=false is the way out in both cases, the flag on the line or offline = true in the file.
		return errors.New("no sign in stored yet, the first run needs Wrike, start with --offline=false")
	}
	a := &app{cfg: cfg, st: st, tokens: tokens, lock: lockPath(paths), session: session, dbFile: paths.DBFile, tokenFromEnv: tokenFromEnv(),
		configFile: paths.ConfigFile, logLevel: level}
	a.prog = tea.NewProgram(ui.New(ui.Options{
		Version: buildVersion(), Store: st, Config: cfg, AutoTheme: autoTheme, ConfigFile: paths.ConfigFile, Offline: offline,
		FirstRun: firstRun, DataCenters: apiHosts, SignedInWith: signedInWith(session, firstRun), SignedInApp: session.ClientID, Hooks: a.hooks(),
	}), progOpts...)
	if l := startControl(socketPath(paths), controlHandler(a.prog.Send, outboxCounts(st))); l != nil {
		defer func() { _ = l.Close() }()
	}
	if offline {
		a.startOffline()
	} else if !firstRun {
		// The host may need the network, a probe of up to five seconds, so the engine starts beside the program
		// and the interface draws at once. startEngine does nothing once the program has returned.
		go a.goOnline()
	}
	final, err = a.prog.Run()
	a.shutdown()
	return err
}

// runCommand prepares what a command needs, the first half of run without the program, and hands over to internal/cli.
// global is the root flag set, parsed, the help page lists it and o holds its values.
func runCommand(args []string, global *flag.FlagSet, o *rootOpts) int {
	offlineFlag := offlineArg(global, &o.offline)
	if o.demo {
		if args[0] != "ui" {
			fmt.Fprintln(os.Stderr, "wrikery: --demo runs the interface on sample data, it cannot run a command, only ui drives a demo")
			return 2
		}
		// The demo's cache is a throwaway in the running process's temp dir, so a ui command talks to its socket and resolves nothing.
		paths, _, err := setup(o.config)
		if err != nil {
			fmt.Fprintln(os.Stderr, "wrikery: "+err.Error())
			return 1
		}
		return cli.Run(context.Background(), cli.Env{Socket: demoSocketPath(paths), GlobalFlags: global, Stdout: os.Stdout, Stderr: os.Stderr}, args)
	}
	if o.version || o.logout {
		fmt.Fprintln(os.Stderr, "wrikery: --version and --logout take no command")
		return 2
	}
	if cli.Standalone(args) {
		// Help at any level and the skill print from the binary alone, so they must not create the data directory,
		// open the store or read the token, and a broken config file or a bad WRIKERY_SOURCE must not stop them.
		return cli.Run(context.Background(), cli.Env{GlobalFlags: global, Stdout: os.Stdout, Stderr: os.Stderr}, args)
	}
	// The profile starts before the store opens, so it covers the migrations a large cache may run.
	stopProfile, err := startProfile(os.Getenv(envProfile))
	if err != nil {
		fmt.Fprintln(os.Stderr, "wrikery: "+err.Error())
		return 1
	}
	defer func() {
		// A profile that could not be written is reported and leaves the code alone, the code says what happened to the command's work.
		if err := stopProfile(); err != nil {
			fmt.Fprintln(os.Stderr, "wrikery: "+err.Error())
		}
	}()
	paths, cfg, err := setup(o.config)
	if err != nil {
		fmt.Fprintln(os.Stderr, "wrikery: "+err.Error())
		return 1
	}
	logFile, err := openCommandLog(paths.LogFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "wrikery: "+err.Error())
		return 1
	}
	defer func() { _ = logFile.Close() }()
	slog.SetDefault(slog.New(slog.NewTextHandler(logFile, &slog.HandlerOptions{Level: cfg.SlogLevel()})))

	width := 0
	fd := int(os.Stdout.Fd())
	terminal := term.IsTerminal(fd)
	if terminal {
		if w, _, err := term.GetSize(fd); err == nil {
			width = w
		}
	}
	cfg.UI = resolveTheme(cfg.UI, terminal)

	source, err := cli.SourceWord(os.Getenv(cli.EnvSource))
	if err != nil {
		fmt.Fprintln(os.Stderr, "wrikery: "+err.Error())
		return 2
	}
	st, err := store.Open(paths.DBFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "wrikery: "+err.Error())
		return 1
	}
	defer func() { _ = st.Close() }()
	st.Source = source
	tokens := auth.Tokens{TokenFile: paths.TokenFile, SessionFile: paths.SessionFile, LockFile: paths.AuthLockFile}
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	// signal.Notify un-ignores an ignored SIGHUP, which would undo nohup, see https://pkg.go.dev/os/signal.
	if !signal.Ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(context.Background(), signals...)
	defer stop()
	// NotifyContext keeps catching signals until stop runs, so without this a second Ctrl-C would not end the process while a sent create is waited for.
	go func() { <-ctx.Done(); stop() }()
	creds := &cmdAuth{tokens: tokens, cfg: cfg, st: st, fromEnv: tokenFromEnv()}
	return cli.Run(ctx, cli.Env{
		Config:       cfg,
		Store:        st,
		SignedIn:     creds.signedIn,
		Client:       creds.client,
		Host:         creds.host,
		LockFile:     lockPath(paths),
		Socket:       socketPath(paths),
		Theme:        ui.NewTheme(cfg.UI),
		Width:        width,
		Deadline:     15 * time.Second,
		Offline:      offlineMode(cfg, offlineFlag),
		TokenFromEnv: creds.fromEnv,
		Stdin:        os.Stdin,
		// lipgloss styles at full color, this writer brings the output down to what stdout takes, nothing at all in a pipe.
		Stdout:      &colorprofile.Writer{Forward: os.Stdout, Profile: colorProfile(o.noColor)},
		Stderr:      os.Stderr,
		GlobalFlags: global,
	}, args)
}

// signedInWith names the stored sign in for the settings screen and the re-auth notice.
func signedInWith(s auth.Session, firstRun bool) string {
	switch {
	case firstRun:
		return ""
	case s.OAuth():
		return ui.SignedInWithBrowser
	}
	return ui.SignedInWithToken
}

// cmdAuth is the sign in of a command. It reads the credentials once, on the first command that talks to Wrike:
// a write, the fetch of a task the cache lacks or the read of a thread it never had.
// A list, or a show of a task whose thread the cache has, never touches the keychain.
type cmdAuth struct {
	tokens  auth.Tokens
	cfg     config.Config
	st      *store.Store
	fromEnv bool // the credential is WRIKERY_TOKEN, its host is probed
	loaded  bool
	session auth.Session
	err     error
}

func (c *cmdAuth) load() (auth.Session, error) {
	if !c.loaded {
		c.loaded = true
		c.session, c.err = c.tokens.Load()
	}
	return c.session, c.err
}

func (c *cmdAuth) signedIn() (bool, error) {
	_, err := c.load()
	if errors.Is(err, auth.ErrNoToken) {
		return false, nil
	}
	return err == nil, err
}

func (c *cmdAuth) client(host string) *wrike.Client {
	s, _ := c.load()
	return newClient(auth.NewSource(c.tokens, s, nil, userAgent()), host)
}

func (c *cmdAuth) host(ctx context.Context) (string, error) {
	s, _ := c.load()
	return hostFor(ctx, c.cfg, c.st, s, c.fromEnv, nil)
}

// tokenFromEnv says whether WRIKERY_TOKEN overrides the stored sign in, the way Tokens.Load reads it.
func tokenFromEnv() bool {
	return strings.TrimSpace(os.Getenv(auth.EnvToken)) != ""
}

// envDemoTasks asks the demo for that many generated tasks on top of its sample data, to see the interface at the size of a large account.
const envDemoTasks = "WRIKERY_DEMO_TASKS"

// envDemoComments gives each generated task that many comments over three years, and every thousandth one a hundred times as many.
const envDemoComments = "WRIKERY_DEMO_COMMENTS"

// demoSize is the number of generated tasks and of comments per task the environment asks the demo for, zero when it asks for none.
// A value that is not a count is an error, a measurement run on a silent zero measures the wrong thing,
// and so are comments without tasks, they go on the generated tasks.
func demoSize() (tasks, comments int, err error) {
	count := func(name string) (int, error) {
		value := strings.TrimSpace(os.Getenv(name))
		if value == "" {
			return 0, nil
		}
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("%s: %q is not a number", name, value)
		}
		return n, nil
	}
	if tasks, err = count(envDemoTasks); err != nil {
		return 0, 0, err
	}
	if comments, err = count(envDemoComments); err != nil {
		return 0, 0, err
	}
	if comments > 0 && tasks == 0 {
		return 0, 0, fmt.Errorf("%s puts comments on the generated tasks, set %s as well", envDemoComments, envDemoTasks)
	}
	return tasks, comments, nil
}

// resolveTheme turns the auto theme into dark or light.
// It queries the terminal, which is too slow for the render path, so it happens once and only when there is a terminal to ask.
// A pipe gets no color anyway, dark is the default there.
func resolveTheme(cfg config.UIConfig, terminal bool) config.UIConfig {
	if cfg.Theme != "auto" {
		return cfg
	}
	cfg.Theme = "dark"
	if terminal && !darkBackground() {
		cfg.Theme = "light"
	}
	return cfg
}

// A variable so that a test can answer for the terminal.
// Stdout is asked and stdout answers: a command can get its text through a pipe on stdin and still print to a terminal.
var darkBackground = func() bool { return lipgloss.HasDarkBackground(os.Stdout, os.Stdout) }

// colorProfile is what stdout can show.
// Without color means plain text here, as it always did: the Ascii profile would keep bold and underline, NoTTY keeps nothing.
func colorProfile(noColor bool) colorprofile.Profile {
	p := colorprofile.Detect(os.Stdout, os.Environ())
	if withoutColor(noColor, os.Getenv) || p == colorprofile.ASCII {
		return colorprofile.NoTTY
	}
	return p
}

// withoutColor says whether the flag or the environment asks for plain output:
// NO_COLOR with any value that is not empty (https://no-color.org/), and CLICOLOR=0 unless CLICOLOR_FORCE overrules it (https://bixense.com/clicolors/).
// colorprofile reads NO_COLOR as a boolean, so with NO_COLOR=yes it would leave the colors on.
func withoutColor(noColor bool, getenv func(string) string) bool {
	if noColor || getenv("NO_COLOR") != "" {
		return true
	}
	forced := getenv("CLICOLOR_FORCE")
	return getenv("CLICOLOR") == "0" && (forced == "" || forced == "0")
}

// outboxCounts reads the queue counts for a reload asked for on the control socket.
func outboxCounts(st *store.Store) func() (int, int, error) {
	return func() (int, int, error) { return st.Outbox().Counts(context.Background()) }
}
