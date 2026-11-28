package ui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// cellOf is the screen cell where text starts in the frame, its first match.
// The tests click what is drawn, so a row lookup that is off by a line or a column fails them.
func cellOf(t *testing.T, m Model, text string) (int, int) {
	t.Helper()
	frame := ansi.Strip(m.frame())
	for y, line := range strings.Split(frame, "\n") {
		if i := strings.Index(line, text); i >= 0 {
			return ansi.StringWidth(line[:i]), y
		}
	}
	t.Fatalf("%q is not on screen:\n%s", text, frame)
	return 0, 0
}

func clickAt(m Model, x, y int) Model {
	return pump(m, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
}

func clickOn(t *testing.T, m Model, text string) Model {
	t.Helper()
	x, y := cellOf(t, m, text)
	return clickAt(m, x, y)
}

func wheelOn(t *testing.T, m Model, text string, button tea.MouseButton) Model {
	t.Helper()
	x, y := cellOf(t, m, text)
	return pump(m, tea.MouseWheelMsg{X: x, Y: y, Button: button})
}

func currentTitle(t *testing.T, m Model) string {
	t.Helper()
	cur, ok := m.list.current()
	if !ok {
		t.Fatal("the list has no current row")
	}
	return cur.task.Title
}

func TestClickSelectsTheRowUnderThePointer(t *testing.T) {
	m := demoModel(t)
	m = clickOn(t, m, "Refactor dark theme")
	if got := currentTitle(t, m); got != "Refactor dark theme" || m.focus != paneList {
		t.Fatalf("after the click the list is on %q with the focus on pane %d", got, m.focus)
	}
	// The detail pane follows as it does behind the keys.
	if cur, _ := m.list.current(); m.selectedTaskID != cur.task.ID || m.detail.task.ID != cur.task.ID {
		t.Errorf("the detail pane shows %q, the list is on %q", m.detail.task.ID, cur.task.ID)
	}

	// A row of the sidebar takes the focus there, and the list follows the node.
	m = clickOn(t, m, "Design system")
	n, _ := m.sidebar.current()
	if n.title != "Design system" || m.focus != paneSidebar || m.selectedNode.id != n.id {
		t.Errorf("after the click the sidebar is on %q, the list on node %q, the focus on pane %d", n.title, m.selectedNode.id, m.focus)
	}

	// The detail pane has no rows, a click there is the focus alone.
	m = clickOn(t, m, "Status  ")
	if m.focus != paneDetail {
		t.Errorf("a click on the detail pane left the focus on pane %d", m.focus)
	}
}

func TestClickBesideTheRowsOnlyMovesTheFocus(t *testing.T) {
	m := demoModel(t)
	m.focus = paneSidebar
	before := currentTitle(t, m)
	// The last line of the list's box is its border, the line above it is empty with seven rows in forty lines.
	x, _ := cellOf(t, m, "Rotate signing keys")
	m = clickAt(m, x, m.height-3)
	if m.focus != paneList || currentTitle(t, m) != before {
		t.Errorf("a click under the rows: focus on pane %d, the list on %q, want the list with %q", m.focus, currentTitle(t, m), before)
	}
	// The status line belongs to no pane.
	m.focus = paneSidebar
	if m = clickAt(m, x, m.height-1); m.focus != paneSidebar {
		t.Errorf("a click on the status line moved the focus to pane %d", m.focus)
	}
}

func TestDoubleClickIsEnterOnTheRow(t *testing.T) {
	m := demoModel(t)
	now := m.opts.Now()
	m.opts.Now = func() time.Time { return now }
	m = clickOn(t, m, "o   Fix search ranking")
	if m.focus != paneList {
		t.Fatalf("the first click left the focus on pane %d", m.focus)
	}
	m = clickOn(t, m, "o   Fix search ranking")
	if m.focus != paneDetail || currentTitle(t, m) != "Fix search ranking" {
		t.Errorf("the second click: focus on pane %d, the list on %q, want the detail pane as after enter", m.focus, currentTitle(t, m))
	}

	// Two clicks too far apart are two clicks.
	m = demoModel(t)
	m.opts.Now = func() time.Time { return now }
	m = clickOn(t, m, "o   Fix search ranking")
	now = now.Add(doubleClickTime + time.Millisecond)
	m = clickOn(t, m, "o   Fix search ranking")
	if m.focus != paneList {
		t.Errorf("a slow second click moved the focus to pane %d", m.focus)
	}
	// A click on another row in between starts over.
	m = clickOn(t, m, "o   Bump dependencies")
	m = clickOn(t, m, "o   Fix search ranking")
	if m.focus != paneList {
		t.Errorf("two clicks on two rows count as a double click, the focus is on pane %d", m.focus)
	}
}

// A folder with folders in it opens and closes on a double click, the way the arrow keys do it, and keeps the focus.
func TestDoubleClickOpensAndClosesAFolderOfTheSidebar(t *testing.T) {
	m := demoModel(t)
	shown := func() bool { return strings.Contains(ansi.Strip(m.frame()), "On-call") }
	if shown() {
		t.Fatal("Infra starts open, the test needs it closed")
	}
	m = clickOn(t, m, "> Infra")
	m = clickOn(t, m, "> Infra")
	if !shown() || m.focus != paneSidebar {
		t.Fatalf("a double click on Infra: On-call shown %v, focus on pane %d", shown(), m.focus)
	}
	m = clickOn(t, m, "v Infra")
	m = clickOn(t, m, "v Infra")
	if shown() {
		t.Error("a second double click did not close Infra")
	}
}

func TestWheelScrollsThePaneUnderThePointer(t *testing.T) {
	m := demoModel(t)
	m.focus = paneSidebar
	first := currentTitle(t, m)
	m = wheelOn(t, m, "Bump dependencies", tea.MouseWheelDown)
	if got := m.list.cursor; got != wheelRows || m.focus != paneSidebar {
		t.Errorf("a notch down over the list: cursor on row %d, focus on pane %d, want row %d and the focus where it was", got, m.focus, wheelRows)
	}
	if cur, _ := m.list.current(); m.selectedTaskID != cur.task.ID {
		t.Errorf("the detail pane did not follow the wheel: %q selected, the list on %q", m.selectedTaskID, cur.task.ID)
	}
	m = wheelOn(t, m, "Bump dependencies", tea.MouseWheelUp)
	m = wheelOn(t, m, "Bump dependencies", tea.MouseWheelUp)
	if got := currentTitle(t, m); got != first {
		t.Errorf("two notches up stop at the first row, the list is on %q", got)
	}

	// The detail pane scrolls its text, on a terminal too short to show all of it.
	m = pump(m, tea.WindowSizeMsg{Width: 160, Height: 12})
	m = wheelOn(t, m, "Status  ", tea.MouseWheelDown)
	if got := m.detail.vp.YOffset(); got != wheelRows || m.focus != paneSidebar {
		t.Errorf("a notch over the detail pane: scrolled to line %d, focus on pane %d, want line %d", got, m.focus, wheelRows)
	}

	// The sidebar moves its own cursor, and the list follows the node.
	n, _ := m.sidebar.current()
	m = wheelOn(t, m, "My tasks", tea.MouseWheelDown)
	if after, _ := m.sidebar.current(); after.id == n.id || m.selectedNode.id != after.id {
		t.Errorf("a notch over the sidebar: on %q, the list on node %q", after.title, m.selectedNode.id)
	}
}

func TestMouseDoesNothingWhileSomethingElseHasTheKeys(t *testing.T) {
	m := demoModel(t)
	x, y := cellOf(t, m, "Refactor dark theme")
	before := currentTitle(t, m)
	m = pump(m, typed("s"))
	if _, ok := m.dialog.(statusDialog); !ok {
		t.Fatalf("s opened %T, want the status box", m.dialog)
	}
	m = clickAt(m, x, y)
	m = pump(m, tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
	if _, ok := m.dialog.(statusDialog); !ok || currentTitle(t, m) != before {
		t.Errorf("under the status box the mouse moved the list to %q or closed the box (%T)", currentTitle(t, m), m.dialog)
	}
	m = pump(m, tea.KeyPressMsg{Code: tea.KeyEscape}, typed("/"))
	if !m.list.filtering {
		t.Fatal("/ did not open the filter field")
	}
	if m = clickAt(m, x, y); currentTitle(t, m) != before {
		t.Errorf("with the filter field open a click moved the list to %q", currentTitle(t, m))
	}
	// The right button and the middle one are not the left one.
	m = pump(demoModel(t), tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseRight})
	if currentTitle(t, m) != before {
		t.Errorf("a right click moved the list to %q", currentTitle(t, m))
	}
}

func TestMouseReportingFollowsTheConfig(t *testing.T) {
	m := demoModel(t)
	if got := m.View().MouseMode; got != tea.MouseModeNone {
		t.Errorf("with ui.mouse off the view asks for mouse mode %d", got)
	}
	cfg := m.opts.Config
	cfg.UI.Mouse = true
	m.applyConfig(cfg)
	if got := m.View().MouseMode; got != tea.MouseModeCellMotion {
		t.Errorf("with ui.mouse on the view asks for mouse mode %d, want cell motion", got)
	}
}

// Every card is found where it is drawn: the cursor marker of a card shows its cell, a click there from another card has to land on it.
func TestClickSelectsTheCardUnderThePointer(t *testing.T) {
	m := demoModel(t)
	m = pump(m, typed("b"))
	if m.shape != shapeBoard || m.focus != paneBoard {
		t.Fatalf("b left shape %d with the focus on pane %d", m.shape, m.focus)
	}
	start := m.list.cursor
	for p := range m.list.rows {
		at := m
		at.list.cursor = p
		at.board.fit(&at.list, at.theme.HidePrefixes)
		title := displayTitle(at.list.all[at.list.rows[p]].task.Title, at.theme.HidePrefixes)
		word, _, _ := strings.Cut(title, " ")
		x, y := cellOf(t, at, "> "+word)
		if at.board.firstCol != m.board.firstCol || at.board.offset != m.board.offset {
			t.Fatalf("card %d is outside the window the test starts with", p)
		}
		clicked := clickAt(m, x+2, y)
		if clicked.list.cursor != p {
			t.Errorf("a click on %q at (%d, %d) put the cursor on row %d, want %d", title, x+2, y, clicked.list.cursor, p)
		}
		// The line under the title is the card as well, the blank one above it is not.
		if clicked = clickAt(m, x+2, y+1); clicked.list.cursor != p {
			t.Errorf("a click on the second line of %q put the cursor on row %d, want %d", title, clicked.list.cursor, p)
		}
		if clicked = clickAt(m, x+2, y-1); clicked.list.cursor == p && p != start {
			t.Errorf("a click on the line above %q selected it", title)
		}
	}
	// The header row names columns, not cards.
	x, y := cellOf(t, m, "Backlog (")
	if clicked := clickAt(m, x, y); clicked.list.cursor != start {
		t.Errorf("a click on a column header moved the cursor to row %d", clicked.list.cursor)
	}
}

func TestClickOnTheChangesAndTheInboxFindsTheRowPastTheCursorsOwnLines(t *testing.T) {
	m := pump(demoModel(t), typed("!"))
	if m.screen != screenChanges {
		t.Fatalf("! opened screen %d", m.screen)
	}
	// The test clock stands still, so it is moved on where two clicks on one row are meant as two clicks.
	now := m.opts.Now()
	m.opts.Now = func() time.Time { return now }
	changed := func() string { return m.changes.rows[m.changes.cursor].Title }
	// The cursor's row has a second line under it, the rows below are one line further down.
	for _, title := range []string{"Bump error codes", "Fix auth retry loop", "Bump rate limit test  importance", "Add signing keys"} {
		m = clickOn(t, m, title)
		if want, _, _ := strings.Cut(title, "  "); changed() != want {
			t.Fatalf("a click on %q put the cursor on %q", title, changed())
		}
	}
	// The second line belongs to the row above it.
	x, y := cellOf(t, m, "Add signing keys")
	now = now.Add(time.Second)
	if m = clickAt(m, x, y+1); changed() != "Add signing keys" {
		t.Errorf("a click on the cursor's second line moved it to %q", changed())
	}
	m = pump(m, tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
	if m.changes.cursor != wheelRows {
		t.Errorf("a notch down put the cursor on row %d, want %d", m.changes.cursor, wheelRows)
	}
	// A double click is enter: the task of the row on the main screen.
	m = clickOn(t, m, "Design dependencies  status")
	m = clickOn(t, m, "Design dependencies  status")
	if m.screen != screenMain || currentTitle(t, m) != "Design dependencies" {
		t.Errorf("a double click on a change left screen %d with the list on %q", m.screen, currentTitle(t, m))
	}

	m = pump(demoModel(t), typed("@"))
	if m.screen != screenInbox {
		t.Fatalf("@ opened screen %d", m.screen)
	}
	for _, title := range []string{"Bump dependencies", "Refactor sync cursor", "Document rate limit test", "Rotate rate limit test"} {
		m = clickOn(t, m, title+"  ")
		if got := m.inbox.rows[m.inbox.cursor].row.TaskTitle; got != title {
			t.Fatalf("a click on %q put the cursor on %q", title, got)
		}
	}
}

func TestClickOnTheSettingsSkipsTheGroupNames(t *testing.T) {
	m := pump(demoModel(t), typed(","))
	if m.screen != screenSettings {
		t.Fatalf(", opened screen %d", m.screen)
	}
	label := func() string { return m.settings.rows()[m.settings.cursor].label }
	for _, want := range []string{"Theme", "Log level", "Check Wrike every", "Mouse"} {
		if m = clickOn(t, m, want+"  "); label() != want {
			t.Fatalf("a click on %q put the cursor on %q", want, label())
		}
	}
	if m = clickOn(t, m, "Interface"); label() != "Mouse" {
		t.Errorf("a click on a group name moved the cursor to %q", label())
	}
	// A double click is enter, on this row the switch itself.
	hidden := m.sidebarHidden
	m = clickOn(t, m, "Sidebar  ")
	m = clickOn(t, m, "Sidebar  ")
	if m.sidebarHidden == hidden {
		t.Error("a double click on the sidebar row did not switch it")
	}
}

func TestClickOnTheTimesheetSelectsTheCell(t *testing.T) {
	m := pump(demoModel(t), typed("T"))
	if m.screen != screenTimesheet || !m.timesheet.loaded {
		t.Fatalf("T opened screen %d, loaded %v", m.screen, m.timesheet.loaded)
	}
	row := func(title string) int {
		for i, r := range m.timesheet.rows {
			if r.title == title {
				return i
			}
		}
		t.Fatalf("no timesheet row %q", title)
		return -1
	}
	// A day label is right aligned in its column, so its last character is inside it.
	wed, _ := cellOf(t, m, "Wed 2")
	_, y := cellOf(t, m, "Fix auth retry loop")
	m = clickAt(m, wed+4, y)
	if m.timesheet.cursorRow != row("Fix auth retry loop") || m.timesheet.cursorDay != 2 {
		t.Fatalf("the click landed on row %d, day %d, want row %d and Wednesday", m.timesheet.cursorRow, m.timesheet.cursorDay, row("Fix auth retry loop"))
	}
	// A click on a title is the row alone, the day stays.
	m = clickOn(t, m, "Document error codes")
	if m.timesheet.cursorRow != row("Document error codes") || m.timesheet.cursorDay != 2 {
		t.Errorf("a click on a title: row %d, day %d", m.timesheet.cursorRow, m.timesheet.cursorDay)
	}
	m = clickOn(t, m, "+ new task")
	if m.timesheet.cursorRow != len(m.timesheet.rows) {
		t.Errorf("a click on the new task row put the cursor on row %d of %d", m.timesheet.cursorRow, len(m.timesheet.rows))
	}
	if m = clickOn(t, m, "Total  "); m.timesheet.cursorRow != len(m.timesheet.rows) {
		t.Errorf("a click on the totals moved the cursor to row %d", m.timesheet.cursorRow)
	}
	m = wheelOn(t, m, "Document error codes", tea.MouseWheelUp)
	if want := len(m.timesheet.rows) - wheelRows; m.timesheet.cursorRow != want {
		t.Errorf("a notch up put the cursor on row %d, want %d", m.timesheet.cursorRow, want)
	}

	// A double click is enter: the task opens beside the grid. A click on that pane hands it the keys as tab does, one on the grid takes them back.
	m = clickOn(t, m, "Fix auth retry loop")
	m = clickOn(t, m, "Fix auth retry loop")
	if !m.timesheet.detailOpen || m.detail.task.Title != "Fix auth retry loop" {
		t.Fatalf("a double click on a row: pane open %v with %q", m.timesheet.detailOpen, m.detail.task.Title)
	}
	m = clickOn(t, m, "Status  ")
	if !m.timesheet.detailFocus {
		t.Error("a click on the pane beside the grid left the keys with the grid")
	}
	m = clickOn(t, m, "Document error codes")
	if m.timesheet.detailFocus || m.timesheet.cursorRow != row("Document error codes") || m.detail.task.Title != "Document error codes" {
		t.Errorf("a click back on the grid: pane has the keys %v, row %d, pane shows %q", m.timesheet.detailFocus, m.timesheet.cursorRow, m.detail.task.Title)
	}
}
