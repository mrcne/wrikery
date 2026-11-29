package ui

import (
	"slices"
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

// clickAt is the button going down and up on one cell, the click runs on the release.
func clickAt(m Model, x, y int) Model {
	return pump(m, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}, tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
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
	m = pump(demoModel(t), tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseRight}, tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseRight})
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

	// A double click is enter: the task opens beside the grid.
	// A click on that pane hands it the keys as tab does, one on the grid takes them back.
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

// Below 120 columns two panes fit and they follow the focus.
// A click must not slide them, or its second click lands on another pane.
func TestClickKeepsThePanesWhereTheyAre(t *testing.T) {
	m := pump(demoModel(t), tea.WindowSizeMsg{Width: 100, Height: 30})
	node := m.selectedNode.id
	visible := func() []pane { return m.layout().visible }
	m = clickOn(t, m, "o   Bump dependencies")
	m = clickOn(t, m, "o   Bump dependencies")
	if m.focus != paneDetail || !slices.Equal(visible(), []pane{paneList, paneDetail}) {
		t.Fatalf("after a double click the focus is on pane %d with panes %v on screen", m.focus, visible())
	}
	// The list is at the left edge now, and with the focus on it the window would slide back to sidebar and list.
	m = clickOn(t, m, "o   Fix search ranking")
	if m.focus != paneList || !slices.Equal(visible(), []pane{paneList, paneDetail}) || currentTitle(t, m) != "Fix search ranking" {
		t.Fatalf("after the click: focus on pane %d, panes %v, the list on %q", m.focus, visible(), currentTitle(t, m))
	}
	m = clickOn(t, m, "o   Fix search ranking")
	if m.focus != paneDetail || m.detail.task.Title != "Fix search ranking" || m.selectedNode.id != node {
		t.Errorf("the second double click: focus on pane %d, the detail shows %q, the node went from %q to %q", m.focus, m.detail.task.Title, node, m.selectedNode.id)
	}

	// The window is held only until the focus moves on, then it follows the focus as it always did.
	m = clickOn(t, m, "o   Bump dependencies")
	m = pump(m, tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if m.focus != paneSidebar || !slices.Equal(visible(), []pane{paneSidebar, paneList}) {
		t.Fatalf("shift+tab from the held list: focus on pane %d, panes %v", m.focus, visible())
	}
	if m = pump(m, tea.KeyPressMsg{Code: tea.KeyTab}); m.focus != paneList || !slices.Equal(visible(), []pane{paneSidebar, paneList}) {
		t.Errorf("tab back to the list: focus on pane %d, panes %v, want the window the keys give", m.focus, visible())
	}
}

// On the board a side pane is drawn only while it has the focus, so a click on a card used to widen the board under the pointer.
func TestClickOnACardKeepsTheDetailPaneBesideTheBoard(t *testing.T) {
	m := pump(demoModel(t), tea.WindowSizeMsg{Width: 130, Height: 30})
	m = pump(m, typed("b"), tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.focus != paneDetail || !slices.Equal(m.layout().visible, []pane{paneBoard, paneDetail}) {
		t.Fatalf("enter on the board: focus on pane %d, panes %v", m.focus, m.layout().visible)
	}
	// The cell of another card, read off a copy that has the cursor on it.
	target := (m.list.cursor + 1) % len(m.list.rows)
	at := m
	at.list.cursor = target
	title := displayTitle(m.list.all[m.list.rows[target]].task.Title, m.theme.HidePrefixes)
	word, _, _ := strings.Cut(title, " ")
	x, y := cellOf(t, at, "> "+word)
	m = clickAt(m, x+2, y)
	if m.focus != paneBoard || m.list.cursor != target || !slices.Equal(m.layout().visible, []pane{paneBoard, paneDetail}) {
		t.Fatalf("a click on %q: focus on pane %d, cursor on row %d (want %d), panes %v", title, m.focus, m.list.cursor, target, m.layout().visible)
	}
	if m = clickAt(m, x+2, y); m.focus != paneDetail || m.detail.task.Title != m.list.all[m.list.rows[target]].task.Title {
		t.Errorf("the second click: focus on pane %d, the detail shows %q", m.focus, m.detail.task.Title)
	}
}

// A double click is the second click on the row the cursor is still on.
func TestDoubleClickNeedsTheCursorWhereTheFirstClickLeftIt(t *testing.T) {
	m := demoModel(t)
	// A notch of the wheel between the two clicks moves the cursor, so the second one is a first click on its row.
	m = clickOn(t, m, "o   Fix search ranking")
	m = wheelOn(t, m, "o   Fix search ranking", tea.MouseWheelDown)
	if currentTitle(t, m) == "Fix search ranking" {
		t.Fatal("the wheel did not move the cursor")
	}
	m = clickOn(t, m, "o   Fix search ranking")
	if m.focus != paneList || currentTitle(t, m) != "Fix search ranking" {
		t.Fatalf("a click after the wheel: focus on pane %d, the list on %q, want the row selected and nothing opened", m.focus, currentTitle(t, m))
	}

	// The list can scroll a line under the pointer after the first click: the first row of a section brings its divider into view.
	// The second click then sits on another line, and still opens the row the first one chose.
	m = pump(demoModel(t), tea.WindowSizeMsg{Width: 160, Height: 12})
	m = clickOn(t, m, "My tasks")
	for m.list.groupBy != groupFolder {
		m = pump(m, typed("v"))
	}
	m.focus = paneSidebar
	m.list.cursor, m.list.offset = m.list.groupStart[1]+1, m.list.visual(m.list.groupStart[1])
	first := m.list.all[m.list.rows[m.list.groupStart[1]]].task
	lay := m.layout().rects[paneList]
	x, y := lay.x+8, lay.y+1
	if row, ok := m.list.rowAt(0); !ok || row != m.list.groupStart[1] {
		t.Fatalf("the window does not start on the first row of the second section: row %d, %v", row, ok)
	}
	m = clickAt(m, x, y)
	if cur, _ := m.list.current(); cur.task.ID != first.ID || m.list.offset != m.list.visual(m.list.groupStart[1])-1 {
		t.Fatalf("the click put the cursor on %q with the window at line %d, want %q and the divider in view", cur.task.Title, m.list.offset, first.Title)
	}
	if m = clickAt(m, x, y); m.focus != paneDetail || m.detail.task.ID != first.ID {
		t.Errorf("the second click on the same cell: focus on pane %d, the detail shows %q, want %q open", m.focus, m.detail.task.Title, first.Title)
	}
}

func TestClickOnABorderOfAScreenSelectsNothing(t *testing.T) {
	m := pump(demoModel(t), typed("!"))
	_, y := cellOf(t, m, "Bump error codes")
	for _, x := range []int{0, m.width - 1} {
		if got := clickAt(m, x, y); got.changes.cursor != m.changes.cursor {
			t.Errorf("a click on the border at column %d moved the cursor to row %d", x, got.changes.cursor)
		}
	}
}

// The panes are held for the mouse only.
// The next key lays them out for the focus again, so the board is not left narrow behind a click.
func TestTheNextKeyLetsGoOfTheHeldPanes(t *testing.T) {
	m := pump(demoModel(t), tea.WindowSizeMsg{Width: 160, Height: 30})
	m = pump(m, typed("b"), tea.KeyPressMsg{Code: tea.KeyEnter})
	wide := m.width - 2
	x, y := cellOf(t, m, "> ")
	held := clickAt(m, x+2, y)
	if held.focus != paneBoard || !slices.Equal(held.layout().visible, []pane{paneBoard, paneDetail}) || held.board.width == wide {
		t.Fatalf("a click on a card beside the detail: focus on pane %d, panes %v, board %d cells wide", held.focus, held.layout().visible, held.board.width)
	}
	if m = pump(held, typed("j")); !slices.Equal(m.layout().visible, []pane{paneBoard}) || m.board.width != wide {
		t.Errorf("after j the panes are %v and the board is %d cells wide, want the board alone at %d", m.layout().visible, m.board.width, wide)
	}
	// A paste lets go as a key does, and with no field to take it that is all it does.
	if m = pump(held, tea.PasteMsg{Content: "jjj"}); !slices.Equal(m.layout().visible, []pane{paneBoard}) || m.board.width != wide || m.list.cursor != held.list.cursor {
		t.Errorf("after a paste the panes are %v, the board is %d cells wide and the cursor went from %d to %d", m.layout().visible, m.board.width, held.list.cursor, m.list.cursor)
	}
	// Esc gives the board its width back and leaves the board up, the second esc leaves it as it always did.
	m = pump(held, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.shape != shapeBoard || m.focus != paneBoard || !slices.Equal(m.layout().visible, []pane{paneBoard}) || m.board.width != wide {
		t.Fatalf("esc on the held board: shape %d, focus on pane %d, panes %v, board %d cells wide", m.shape, m.focus, m.layout().visible, m.board.width)
	}
	if m = pump(m, tea.KeyPressMsg{Code: tea.KeyEscape}); m.shape != shapeList {
		t.Errorf("the second esc left shape %d, want the list", m.shape)
	}

	// The second click of a double click is no key: the panes stay until the focus has moved, no frame shows them slid.
	m = pump(demoModel(t), tea.WindowSizeMsg{Width: 100, Height: 30})
	m = pump(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m = clickOn(t, m, "o   Fix search ranking")
	x, y = cellOf(t, m, "o   Fix search ranking")
	next, _ := m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	next, _ = next.(Model).Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	if got := next.(Model).layout().visible; !slices.Equal(got, []pane{paneList, paneDetail}) {
		t.Errorf("between the second click and the focus it moves, the panes are %v", got)
	}
	// A key in the list lets the window go back to where the keys put it.
	if m = pump(m, typed("j")); !slices.Equal(m.layout().visible, []pane{paneSidebar, paneList}) {
		t.Errorf("after j on the held list the panes are %v, want sidebar and list", m.layout().visible)
	}
}

// A screen or a box can come up with no key: a request from the command line, a lost scope.
// The hold ends with the main screen, so the first esc there does what esc does there.
func TestAScreenOpenedWithoutAKeyEndsTheHold(t *testing.T) {
	held := func() Model {
		m := pump(demoModel(t), tea.WindowSizeMsg{Width: 100, Height: 30})
		m = pump(m, tea.KeyPressMsg{Code: tea.KeyEnter})
		m = clickOn(t, m, "o   Fix search ranking")
		if !m.held.on || !slices.Equal(m.layout().visible, []pane{paneList, paneDetail}) {
			t.Fatalf("a click on the list beside the detail holds nothing: %+v, panes %v", m.held, m.layout().visible)
		}
		return m
	}
	m, r := control(t, held(), ControlMsg{Op: OpScreen, Screen: "changes"})
	if r.Err != nil || m.screen != screenChanges {
		t.Fatalf("the request answered %v and left screen %d", r.Err, m.screen)
	}
	if m = pump(m, tea.KeyPressMsg{Code: tea.KeyEscape}); m.screen != screenMain {
		t.Errorf("the first esc on the changes screen left screen %d up, want the tasks", m.screen)
	}
	if got := m.layout().visible; !slices.Equal(got, []pane{paneSidebar, paneList}) {
		t.Errorf("back on the tasks the panes are %v, want sidebar and list", got)
	}

	m = pump(held(), ScopesLostMsg{})
	if _, ok := m.dialog.(scopesDialog); !ok || m.screen != screenSettings {
		t.Fatalf("a lost scope opened %T on screen %d, want the follow box on the settings", m.dialog, m.screen)
	}
	if m = pump(m, tea.KeyPressMsg{Code: tea.KeyEscape}); m.dialog != nil {
		t.Errorf("the first esc left the follow box open (%T)", m.dialog)
	}
}
