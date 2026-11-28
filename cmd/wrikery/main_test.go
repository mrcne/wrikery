package main

import (
	"bytes"
	"context"
	"flag"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/mrcne/wrikery/internal/cli"
	"github.com/mrcne/wrikery/internal/config"
	"github.com/mrcne/wrikery/internal/demo"
	"github.com/mrcne/wrikery/internal/store"
)

func TestVersionLine(t *testing.T) {
	tests := []struct {
		name    string
		version string
		commit  string
		goVer   string
		want    string
	}{
		{
			name:    "full commit is shortened to seven characters",
			version: "v0.1.0",
			commit:  "abc1234def",
			goVer:   "go1.26",
			want:    "wrikery v0.1.0 (abc1234) go1.26",
		},
		{
			name:    "empty commit drops the parentheses",
			version: "v0.1.0",
			commit:  "",
			goVer:   "go1.26",
			want:    "wrikery v0.1.0 go1.26",
		},
		{
			name:    "a commit shorter than seven characters is printed whole",
			version: "v0.1.0",
			commit:  "abc12",
			goVer:   "go1.26",
			want:    "wrikery v0.1.0 (abc12) go1.26",
		},
		{
			name:    "a git describe version that already holds the short hash drops the parentheses",
			version: "v0.1.0-3-gabc1234-dirty",
			commit:  "abc1234def",
			goVer:   "go1.26",
			want:    "wrikery v0.1.0-3-gabc1234-dirty go1.26",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := versionLine(tt.version, tt.commit, tt.goVer); got != tt.want {
				t.Errorf("versionLine(%q, %q, %q) = %q, want %q",
					tt.version, tt.commit, tt.goVer, got, tt.want)
			}
		})
	}
}

func TestRunCommandRefusesDemoMode(t *testing.T) {
	fs, o := rootFlags()
	o.demo, o.noColor = true, true
	if code := runCommand([]string{"help"}, fs, o); code != 2 {
		t.Errorf("code = %d, want 2", code)
	}
}

func TestRunCommandRefusesVersionAndLogout(t *testing.T) {
	for name, c := range map[string][2]bool{"version": {true, false}, "logout": {false, true}} {
		fs, o := rootFlags()
		o.noColor, o.version, o.logout = true, c[0], c[1]
		if code := runCommand([]string{"help"}, fs, o); code != 2 {
			t.Errorf("--%s: code = %d, want 2", name, code)
		}
	}
}

// isolate points every directory the app resolves at a temp dir and keeps the keychain out of the test.
func isolate(t *testing.T) string {
	t.Helper()
	keyring.MockInit()
	dir := t.TempDir()
	t.Setenv("WRIKERY_TOKEN", "")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("HOME", dir)
	// runCommand points the default logger at a file that is closed when it returns.
	logger := slog.Default()
	t.Cleanup(func() { slog.SetDefault(logger) })
	return dir
}

func TestRunCommandHelpNeedsNoTokenAndNoTerminal(t *testing.T) {
	dir := isolate(t)
	fs, o := rootFlags()
	o.noColor = true
	for _, args := range [][]string{{"help"}, {"-h"}, {"--help"}, {"help", "task", "status"}} {
		if code := runCommand(args, fs, o); code != 0 {
			t.Errorf("%v: code = %d, want 0", args, code)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Errorf("help created %v under the temp dir, err %v", entries, err)
	}
}

// A bad WRIKERY_SOURCE stops the command before it touches the store, a word lets it run.
func TestRunCommandChecksTheSourceWord(t *testing.T) {
	isolate(t)
	fs, o := rootFlags()
	o.noColor = true
	t.Setenv(cli.EnvSource, "my agent")
	if code := runCommand([]string{"changes"}, fs, o); code != 2 {
		t.Errorf("bad word: code = %d, want 2", code)
	}
	t.Setenv(cli.EnvSource, "codex")
	if code := runCommand([]string{"changes"}, fs, o); code != 0 {
		t.Errorf("good word: code = %d, want 0", code)
	}
}

func TestRunCommandUsageErrorStillExitsWithTwo(t *testing.T) {
	isolate(t)
	fs, o := rootFlags()
	o.noColor = true
	if code := runCommand([]string{"task"}, fs, o); code != 2 {
		t.Errorf("code = %d, want 2", code)
	}
}

func TestResolveThemeGivesDarkInAPipeAndKeepsAnExplicitTheme(t *testing.T) {
	if got := resolveTheme(config.UIConfig{Theme: "auto", ASCII: true}, false); got.Theme != "dark" || !got.ASCII {
		t.Errorf("auto in a pipe = %+v, want dark with the other fields kept", got)
	}
	// The background answer is pinned, or the test would send the query to the real terminal and accept either answer.
	asked := darkBackground
	darkBackground = func() bool { return false }
	t.Cleanup(func() { darkBackground = asked })
	if got := resolveTheme(config.UIConfig{Theme: "auto", ASCII: true}, true); got.Theme != "light" || !got.ASCII {
		t.Errorf("auto on a light terminal = %+v, want light with the other fields kept", got)
	}
	for _, theme := range []string{"light", "dark", "mono"} {
		for _, terminal := range []bool{false, true} {
			if got := resolveTheme(config.UIConfig{Theme: theme}, terminal); got.Theme != theme {
				t.Errorf("theme %q, terminal %v resolved to %q", theme, terminal, got.Theme)
			}
		}
	}
}

// The flag on the command line wins over the config key in both directions, the key alone decides when the flag is absent.
func TestOfflineModeFlagWinsOverTheConfigKey(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		key  bool
		flag *bool
		want bool
	}{
		{false, nil, false},
		{true, nil, true},
		{false, &yes, true},
		{true, &no, false},
	}
	for _, c := range cases {
		if got := offlineMode(config.Config{Offline: c.key}, c.flag); got != c.want {
			t.Errorf("key %v, flag %v: offline = %v, want %v", c.key, c.flag, got, c.want)
		}
	}
}

func TestOfflineArgSeesAnExplicitFalse(t *testing.T) {
	parse := func(args ...string) *bool {
		fs := flag.NewFlagSet("wrikery", flag.ContinueOnError)
		offline := fs.Bool("offline", false, "")
		if err := fs.Parse(args); err != nil {
			t.Fatal(err)
		}
		return offlineArg(fs, offline)
	}
	if got := parse("--offline=false"); got == nil || *got {
		t.Errorf("--offline=false = %v, want an explicit false", got)
	}
	if got := parse("--offline"); got == nil || !*got {
		t.Errorf("--offline = %v, want true", got)
	}
	if got := parse(); got != nil {
		t.Errorf("no flag = %v, want nil, the config decides", *got)
	}
}

// The first start needs Wrike, and the way out has to work whether the mode came from the flag or from the file.
func TestOfflineFirstRunNamesAWayOutThatWorks(t *testing.T) {
	dir := isolate(t)
	cfgDir := filepath.Join(dir, "config", "wrikery")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte("offline = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := run(false, false, "", true, nil)
	if err == nil || !strings.Contains(err.Error(), "--offline=false") {
		t.Errorf("run = %v, want the refusal naming --offline=false", err)
	}
}

func TestParseRootPrintsTheHelpPageOnStdout(t *testing.T) {
	for _, word := range []string{"--help", "-h"} {
		fs, _ := rootFlags()
		var out, errOut bytes.Buffer
		code, done := parseRoot(fs, []string{word}, &out, &errOut)
		if code != 0 || !done || errOut.Len() != 0 || out.String() != cli.HelpPage(fs) {
			t.Errorf("%s: code %d, done %v, stderr %q, stdout:\n%s", word, code, done, errOut.String(), out.String())
		}
	}
	fs, _ := rootFlags()
	var out, errOut bytes.Buffer
	code, done := parseRoot(fs, []string{"--demmo"}, &out, &errOut)
	if code != 2 || !done || out.Len() != 0 || !strings.Contains(errOut.String(), "wrikery: flag provided but not defined: --demmo\n") || !strings.Contains(errOut.String(), "usage: wrikery [flags]") {
		t.Errorf("--demmo: code %d, done %v, stdout %q, stderr:\n%s", code, done, out.String(), errOut.String())
	}
	fs, o := rootFlags()
	out.Reset()
	errOut.Reset()
	if code, done := parseRoot(fs, []string{"--demo"}, &out, &errOut); done || code != 0 || !o.demo || out.Len()+errOut.Len() != 0 {
		t.Errorf("--demo: code %d, done %v, demo %v, output %q %q", code, done, o.demo, out.String(), errOut.String())
	}
}

func TestHelpPageListsTheGlobalFlags(t *testing.T) {
	fs, _ := rootFlags()
	_, flags, ok := strings.Cut(cli.HelpPage(fs), "Flags:")
	if !ok {
		t.Fatalf("the page has no Flags section:\n%s", cli.HelpPage(fs))
	}
	for _, name := range []string{"config", "demo", "logout", "no-color", "offline", "version"} {
		if !strings.Contains(flags, name) {
			t.Errorf("the flags lack %q:\n%s", name, flags)
		}
	}
}

// A help request must not need the config or the store, a typo in the config file would turn it into exit 1,
// and on a fresh machine it would create the data directory and an empty database.
func TestCommandHelpSkipsTheConfigAndTheStore(t *testing.T) {
	dir := isolate(t)
	confDir := filepath.Join(dir, "config", "wrikery")
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(confDir, "config.toml"), []byte("poll_interval = [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fs, o := rootFlags()
	o.noColor = true
	for _, args := range [][]string{{"task", "--help"}, {"ui", "-h"}, {"sync", "--help"}, {"task", "list", "--help"}, {"help", "task", "create"}} {
		if code := runCommand(args, fs, o); code != 0 {
			t.Errorf("%v: code = %d, want 0 with a broken config file", args, code)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "data")); !os.IsNotExist(err) {
		t.Errorf("help created the data directory, stat err %v", err)
	}
}

// The skill prints from the binary alone, so a broken config file, a missing data directory or a bad source word must not stop it.
func TestSkillSkipsTheConfigAndTheStore(t *testing.T) {
	dir := isolate(t)
	confDir := filepath.Join(dir, "config", "wrikery")
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(confDir, "config.toml"), []byte("poll_interval = [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(cli.EnvSource, "my agent")
	fs, o := rootFlags()
	o.noColor = true
	for _, args := range [][]string{{"skill"}, {"skill", "install", "--dir", filepath.Join(dir, "skills")}, {"skill", "--help"}} {
		if code := runCommand(args, fs, o); code != 0 {
			t.Errorf("%v: code = %d, want 0", args, code)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "data")); !os.IsNotExist(err) {
		t.Errorf("skill created the data directory, stat err %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "skills", "wrikery", "SKILL.md")); err != nil {
		t.Error(err)
	}
}

func TestDemoSizeReadsTheEnvironment(t *testing.T) {
	for _, tc := range []struct {
		tasks, comments         string
		wantTasks, wantComments int
	}{
		{"", "", 0, 0},
		{"200", "", 200, 0},
		{"200", "15", 200, 15},
	} {
		t.Setenv(envDemoTasks, tc.tasks)
		t.Setenv(envDemoComments, tc.comments)
		if tasks, comments, err := demoSize(); err != nil || tasks != tc.wantTasks || comments != tc.wantComments {
			t.Errorf("%q tasks, %q comments: size = %d, %d, %v, want %d, %d", tc.tasks, tc.comments, tasks, comments, err, tc.wantTasks, tc.wantComments)
		}
	}
	for _, tc := range []struct{ tasks, comments, names string }{
		{"x", "", envDemoTasks},
		{"-1", "", envDemoTasks},
		{"1.5", "", envDemoTasks},
		{"200", "x", envDemoComments},
		{"200", "-3", envDemoComments},
		// The comments go on the generated tasks, without them there is nothing to put them on.
		{"", "15", envDemoTasks},
	} {
		t.Setenv(envDemoTasks, tc.tasks)
		t.Setenv(envDemoComments, tc.comments)
		if _, _, err := demoSize(); err == nil || !strings.Contains(err.Error(), tc.names) {
			t.Errorf("%q tasks, %q comments: err = %v, want one naming %s", tc.tasks, tc.comments, err, tc.names)
		}
	}
}

func TestWithoutColorTakesAnyValueOfNoColor(t *testing.T) {
	for _, c := range []struct {
		flag bool
		env  map[string]string
		want bool
	}{
		{env: nil, want: false},
		{flag: true, want: true},
		{env: map[string]string{"NO_COLOR": "1"}, want: true},
		{env: map[string]string{"NO_COLOR": "yes"}, want: true},
		{env: map[string]string{"NO_COLOR": "0"}, want: true}, // set and not empty, the value is not read
		{env: map[string]string{"CLICOLOR": "0"}, want: true},
		{env: map[string]string{"CLICOLOR": "0", "CLICOLOR_FORCE": "0"}, want: true},
		{env: map[string]string{"CLICOLOR": "0", "CLICOLOR_FORCE": "1"}, want: false},
		{env: map[string]string{"CLICOLOR": "1"}, want: false},
	} {
		if got := withoutColor(c.flag, func(key string) string { return c.env[key] }); got != c.want {
			t.Errorf("flag %v, env %v: without color %v, want %v", c.flag, c.env, got, c.want)
		}
	}
}

// The styles are written at full color whatever stdout is, so a command in a pipe is plain only through the writer runCommand puts in front of it.
func TestRunCommandWritesNoStyleCodesIntoAPipe(t *testing.T) {
	isolate(t)
	// These two force color into a pipe, which is what they are for, and one of them set outside would fail the test.
	t.Setenv("CLICOLOR_FORCE", "")
	t.Setenv("TTY_FORCE", "")
	paths, _, err := setup("")
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(paths.DBFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := demo.Seed(context.Background(), st, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	t.Cleanup(func() { os.Stdout = stdout })
	// Read while the command writes, a list longer than the pipe's buffer would block it otherwise.
	read := make(chan []byte, 1)
	go func() {
		out, _ := io.ReadAll(r)
		read <- out
	}()
	fs, o := rootFlags()
	code := runCommand([]string{"task", "list", "--folder", "API", "--all"}, fs, o)
	_ = w.Close()
	out := <-read
	if code != 0 {
		t.Fatalf("task list: code %d, output %q", code, out)
	}
	if !strings.Contains(string(out), "Fix auth retry loop") || strings.Contains(string(out), "\x1b") {
		t.Errorf("the list in a pipe lacks its rows or carries style codes:\n%q", out)
	}
}
