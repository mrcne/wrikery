package ui

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mrcne/wrikery/internal/config"
	"github.com/mrcne/wrikery/internal/store"
)

type openScopesMsg struct{}    // intent: open the box that picks the followed spaces and projects
type toggleSidebarMsg struct{} // intent: hide the sidebar pane or show it again, what ctrl+b does
type toggleMoveAskMsg struct{} // intent: ask again before H and L move a task, or stop asking

type rowKind int

const (
	rowReadOnly rowKind = iota // enter sends msg, or names the key and the file
	rowText                    // enter opens a text field with edit in it
	rowChoice                  // enter opens choices, left and right pick, edit is the current one
	rowBool                    // a choice row whose value is a bool in the file
)

type settingRow struct {
	group, label, value string
	key                 string  // the key in the config file, empty for a row the app owns
	msg                 tea.Msg // what enter on a row the app owns sends
	kind                rowKind
	edit                string   // what the edit starts from: the field's text, or the current choice
	choices             []string // the values a choice row offers
}

// settingsModel is the settings screen: what the app owns and can change, the followed scopes and the sidebar pane, next to what the config file owns.
// With a hook that writes the file the file rows are edited in place: enter opens the value, enter saves it, esc puts the old one back.
// Without the hook, the demo, enter on a file row names the key to set by hand.
// Two file rows stay read only either way: the data center is set once, at the sign in, and the budget is two keys with a sync behind them.
type settingsModel struct {
	cfg           config.Config
	theme         string // ui.theme as the file has it, cfg.UI.Theme is what auto resolved to
	host          string // the host the token probe found, empty until the meta row is read or when there is none
	file          string
	keys          KeyMap
	scopes        []store.Scope
	sidebarHidden bool
	moveConfirmed bool   // the saved yes to the question before the first H or L
	signedIn      string // SignedInWithToken or SignedInWithBrowser, empty in the demo and before the first sign in
	signedInApp   string // the client id of a browser session, from the session itself, the config may have lost its table since
	budget        string // the Budget row's value, the config read against the cache, see budgetRowText
	cursor        int

	editable bool // a hook writes the file, see Hooks.SetConfig
	editing  bool // the row under the cursor is open, the list keys go to the edit until enter or esc
	saving   bool // enter was pressed and the hook has not answered, a second enter must not start a second write
	editKey  string
	editKind rowKind
	editFrom string // what the open row started from, enter on it unchanged saves nothing
	input    textinput.Model
	choices  []string // the open choice row's values, nil while a text row is open
	choice   int
}

func newSettings(cfg config.Config, theme, file string, keys KeyMap) settingsModel {
	in := newInput()
	in.Prompt = ""
	in.SetWidth(40)
	return settingsModel{cfg: cfg, theme: theme, file: file, keys: keys, budget: budgetRowText(cfg.Budget, nil, false), input: in}
}

// budgetRowText is the Budget row: the source the config names, read against the account's fields and the Effort flag.
func budgetRowText(cfg config.BudgetConfig, fields []store.CustomField, effortUnavailable bool) string {
	switch cfg.Source {
	case "effort":
		if effortUnavailable {
			return "Effort field, not available on this account"
		}
		return "Effort field"
	case "field":
		typed, firstType, found := budgetCandidates(cfg, fields)
		switch {
		case !found:
			return fmt.Sprintf("custom field %q, not found on this account", cfg.Field)
		case len(typed) == 0:
			return fmt.Sprintf("custom field %q is a %s field, a Duration or Numeric field is needed", cfg.Field, firstType)
		}
		return fmt.Sprintf("custom field %q (%s)", cfg.Field, typed[0].Type)
	}
	return "not set"
}

func (s *settingsModel) setScopes(scopes []store.Scope) { s.scopes = scopes }

func (s *settingsModel) setSidebarHidden(hidden bool) { s.sidebarHidden = hidden }

func (s *settingsModel) setMoveConfirmed(confirmed bool) { s.moveConfirmed = confirmed }

func (s *settingsModel) setSignedIn(with, app string) { s.signedIn, s.signedInApp = with, app }

// setConfig is the config after a save, theme is ui.theme as the file has it.
func (s *settingsModel) setConfig(cfg config.Config, theme string) { s.cfg, s.theme = cfg, theme }

func (s settingsModel) rows() []settingRow {
	var names []string
	for _, sc := range s.scopes {
		if sc.Kind != store.ScopeKindMe {
			names = append(names, sc.Title)
		}
	}
	ui := s.cfg.UI
	// The rows show the file's values next to their keys, so a user can read a row and know what to write.
	theme, fileTheme := ui.Theme, orText(s.theme, ui.Theme)
	if s.theme != "" && s.theme != ui.Theme {
		theme = s.theme + ", " + ui.Theme + " now"
	}
	host := s.cfg.Host
	if host == "" {
		host = orText(s.host, "not detected yet")
		if s.host != "" {
			host += " (detected)"
		}
	}
	sidebar := "shown"
	if s.sidebarHidden {
		sidebar = "hidden"
	}
	ask := "yes"
	if s.moveConfirmed {
		ask = "no"
	}
	hostNote := "the data center is set at the sign in, wrikery --logout and sign in again to change it, or set host in " + s.file
	if s.cfg.Host != "" {
		// A sign in checks the config host alone, so a new one would not change it.
		hostNote = "host is set in " + s.file + ", change it there and start the app again"
	}
	poll := fmt.Sprintf("%ds", int(s.cfg.PollInterval.Seconds()))
	// A prefix may hold a space, so the list is shown and typed with commas between the prefixes.
	prefixes := strings.Join(ui.HidePrefixes, ", ")
	yesNo := []string{"false", "true"}
	var rows []settingRow
	if s.signedIn != "" {
		with := "a permanent token"
		if s.signedIn == SignedInWithBrowser {
			with = "the browser, app " + s.signedInApp
		}
		// No config key changes a stored sign in, only a sign out and a new one do.
		rows = append(rows, settingRow{group: "Account", label: "Signed in with", value: with,
			msg: toastMsg{text: "wrikery --logout signs out, the next start asks for a new sign in"}})
	}
	return append(rows, []settingRow{
		{group: "Sync", label: "Followed spaces and projects", value: orText(strings.Join(names, ", "), "none"), msg: openScopesMsg{}},
		{group: "Sync", label: "Check Wrike every", value: poll, key: "poll_interval", kind: rowText, edit: poll},
		{group: "Sync", label: "Wrike host", value: host, key: "host", msg: toastMsg{text: hostNote}},
		{group: "Sync", label: "Start offline", value: fmt.Sprint(s.cfg.Offline), key: "offline", kind: rowBool, edit: fmt.Sprint(s.cfg.Offline), choices: yesNo},
		{group: "Sync", label: "Budget", value: s.budget, key: "budget.source"},
		{group: "Interface", label: "Sidebar", value: sidebar, msg: toggleSidebarMsg{}},
		{group: "Interface", label: "Ask before H and L", value: ask, msg: toggleMoveAskMsg{}},
		{group: "Interface", label: "Theme", value: theme, key: "ui.theme", kind: rowChoice, edit: fileTheme, choices: []string{"auto", "dark", "light"}},
		{group: "Interface", label: "Accent", value: orText(ui.Accent, "default"), key: "ui.accent", kind: rowText, edit: ui.Accent},
		{group: "Interface", label: "ASCII glyphs", value: fmt.Sprint(ui.ASCII), key: "ui.ascii", kind: rowBool, edit: fmt.Sprint(ui.ASCII), choices: yesNo},
		{group: "Interface", label: "Mouse", value: fmt.Sprint(ui.Mouse), key: "ui.mouse", kind: rowBool, edit: fmt.Sprint(ui.Mouse), choices: yesNo},
		{group: "Interface", label: "Hidden title prefixes", value: orText(prefixes, "none"), key: "ui.hide_prefixes", kind: rowText, edit: prefixes},
		{group: "Interface", label: "Branch name template", value: ui.BranchTemplate, key: "ui.branch_template", kind: rowText, edit: ui.BranchTemplate},
		{group: "Logging", label: "Log level", value: s.cfg.LogLevel, key: "log_level", kind: rowChoice, edit: s.cfg.LogLevel, choices: []string{"debug", "info", "warn", "error"}},
	}...)
}

func orText(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func (s settingsModel) Update(msg tea.KeyPressMsg) (settingsModel, tea.Cmd) {
	if s.editing {
		return s.updateEdit(msg)
	}
	rows := s.rows()
	switch {
	case key.Matches(msg, s.keys.Down):
		s.cursor = min(s.cursor+1, len(rows)-1)
	case key.Matches(msg, s.keys.Up):
		s.cursor = max(s.cursor-1, 0)
	case key.Matches(msg, s.keys.Top):
		s.cursor = 0
	case key.Matches(msg, s.keys.Bottom):
		s.cursor = len(rows) - 1
	case key.Matches(msg, s.keys.Enter):
		row := rows[s.cursor]
		switch {
		case row.msg != nil:
			return s, intent(row.msg)
		case s.editable && row.kind != rowReadOnly:
			return s.startEdit(row)
		}
		return s, intent(toastMsg{text: fmt.Sprintf("set %s in %s and start the app again", row.key, s.file)})
	}
	return s, nil
}

func (s settingsModel) startEdit(row settingRow) (settingsModel, tea.Cmd) {
	s.editing, s.editKey, s.editKind, s.editFrom, s.choices = true, row.key, row.kind, row.edit, nil
	if row.kind != rowText {
		s.choices, s.choice = row.choices, max(slices.Index(row.choices, row.edit), 0)
		return s, nil
	}
	s.input.SetValue(row.edit)
	s.input.CursorEnd()
	return s, s.input.Focus()
}

// editBindings are the bar's keys while a row is open.
func (s settingsModel) editBindings() []key.Binding {
	save := key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "save"))
	if s.choices != nil {
		return []key.Binding{s.keys.Pick, save, s.keys.CancelEdit}
	}
	return []key.Binding{save, s.keys.CancelEdit}
}

func (s settingsModel) endEdit() settingsModel {
	s.editing, s.saving, s.choices = false, false, nil
	s.input.Blur()
	return s
}

// saveFailed frees the open row for the next try after the hook refused the value.
func (s settingsModel) saveFailed() settingsModel {
	s.saving = false
	return s
}

// updateEdit has the keys while a row is open: enter saves, esc cancels, left and right pick on a choice row, everything else types into the field.
func (s settingsModel) updateEdit(msg tea.KeyPressMsg) (settingsModel, tea.Cmd) {
	switch {
	case s.saving:
		// The hook answers within the moment, the row holds its value and its keys until it does.
		return s, nil
	case key.Matches(msg, s.keys.Back):
		return s.endEdit(), nil
	case key.Matches(msg, s.keys.Enter):
		if s.unchanged() {
			return s.endEdit(), nil
		}
		value, err := s.editedValue()
		if err != nil {
			return s, intent(toastMsg{text: err.Error(), isErr: true})
		}
		s.saving = true
		return s, intent(setConfigMsg{key: s.editKey, value: value})
	case s.choices != nil:
		switch {
		case key.Matches(msg, s.keys.Right), msg.String() == "space":
			s.choice = (s.choice + 1) % len(s.choices)
		case key.Matches(msg, s.keys.Left):
			s.choice = (s.choice + len(s.choices) - 1) % len(s.choices)
		}
		return s, nil
	}
	return s.typed(msg)
}

// typed feeds the field of an open text row, a row of choices has no field.
func (s settingsModel) typed(msg tea.Msg) (settingsModel, tea.Cmd) {
	if !s.editing || s.saving || s.choices != nil {
		return s, nil
	}
	var cmd tea.Cmd
	s.input, cmd = s.input.Update(msg)
	return s, cmd
}

// unchanged says whether the open row still holds what it started from, a save would rewrite the file for nothing.
func (s settingsModel) unchanged() bool {
	if s.choices != nil {
		return s.choices[s.choice] == s.editFrom
	}
	return strings.TrimSpace(s.input.Value()) == s.editFrom
}

// editedValue is what the hook gets for the open row, typed the way the config package takes it.
// The poll interval travels as the text typed, with the unit added to bare digits, so the file reads as the user wrote it.
func (s settingsModel) editedValue() (any, error) {
	if s.choices != nil {
		picked := s.choices[s.choice]
		if s.editKind == rowBool {
			return picked == "true", nil
		}
		return picked, nil
	}
	text := strings.TrimSpace(s.input.Value())
	switch s.editKey {
	case "poll_interval":
		if _, err := strconv.Atoi(text); err == nil {
			text += "s"
		}
		if _, err := time.ParseDuration(text); err != nil {
			return nil, errors.New("poll_interval needs a duration such as 60s or 2m")
		}
		return text, nil
	case "ui.hide_prefixes":
		prefixes := []string{}
		for _, p := range strings.Split(text, ",") {
			if p = strings.TrimSpace(p); p != "" {
				prefixes = append(prefixes, p)
			}
		}
		return prefixes, nil
	}
	return text, nil
}

// rowAt is the row drawn on body line y, none on the name of a group and on the blank line above it.
func (s settingsModel) rowAt(y int) (int, bool) {
	line, group := 0, ""
	for i, row := range s.rows() {
		if row.group != group {
			if group != "" {
				line++
			}
			group = row.group
			line++
		}
		if line == y {
			return i, true
		}
		line++
	}
	return 0, false
}

func (s settingsModel) View(th Theme, width, height int) string {
	accent := lipgloss.NewStyle().Foreground(th.Accent).Bold(true)
	muted := lipgloss.NewStyle().Foreground(th.Muted)
	// On a wide terminal the key names would otherwise sit far to the right of the values they belong to.
	full := width
	width = min(width, 100)
	var lines []string
	group := ""
	for i, row := range s.rows() {
		if row.group != group {
			if group != "" {
				lines = append(lines, "")
			}
			group = row.group
			lines = append(lines, accent.Render(group))
		}
		hint, value := row.key, row.value
		switch {
		case hint == "":
			hint = "enter to change"
		case s.editing && i == s.cursor && s.choices != nil:
			// Short, the bar lists the keys in full and an 80 column row has no room for more next to the value.
			hint, value = "h and l pick, enter saves", s.choices[s.choice]
		case s.editing && i == s.cursor:
			hint = "enter saves, esc cancels"
			// The field takes the room the row has after the label, so the cursor stays on screen on a narrow terminal.
			// The cursor is set again because the field scrolls only when the cursor moves, not when its width changes.
			in := s.input
			in.SetWidth(max(width-2-len(hint)-2-31-1, 10)) // the label column, a space, and the cursor cell after the text
			in.SetCursor(in.Position())
			value = in.View()
		}
		line := fmt.Sprintf("%-30s %s", row.label, value)
		line = ansi.Truncate(line, max(width-2-len(hint)-2, 10), "...")
		line += strings.Repeat(" ", max(width-2-ansi.StringWidth(line)-len(hint), 1)) + muted.Render(hint)
		if i == s.cursor {
			line = accent.Render(th.Glyphs.Cursor+" ") + line
		} else {
			line = "  " + line
		}
		lines = append(lines, line)
	}
	footer := "Config file: " + s.file + ", read when the app starts."
	if s.editable {
		footer = "Config file: " + s.file + ", enter on a row edits it."
	}
	lines = append(lines, "", muted.Render(ansi.Truncate(footer, full, "...")))
	if len(lines) > height {
		lines = lines[:max(height, 0)]
	}
	return strings.Join(lines, "\n")
}
