package ui

import (
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
)

// A second click on the same row within this time is a double click.
const doubleClickTime = 400 * time.Millisecond

// wheelRows is how far one notch of the wheel moves a list or the detail pane.
const wheelRows = 3

// click is what a click landed on: a cell, and under it a row of a pane on a screen, row -1 for a click beside the rows.
type click struct {
	screen screen
	pane   pane
	row    int
	x, y   int
	at     time.Time
}

// held keeps the panes where they are after a click.
// Below 120 columns not every pane fits and the ones that do follow the focus, on the board a side pane is drawn only while it has it.
// A click gives the focus to a pane that is on screen, and laid out for that pane the window could slide and take the row away from under the pointer,
// so the panes stay laid out for window until the focus moves on from focus, or until the next key.
// The second click of a double click and a drag need the row where it was, a key does not, and the keys lay the panes out as they always did.
type held struct {
	on            bool
	focus, window pane
}

// release lets go of the panes a click held, and says whether that moved a pane.
func (m *Model) release() bool {
	if !m.held.on {
		return false
	}
	before := m.layout().visible
	m.held = held{}
	m.syncPaneSizes()
	return !slices.Equal(before, m.layout().visible)
}

var (
	enterKey = tea.KeyPressMsg{Code: tea.KeyEnter}
	upKey    = tea.KeyPressMsg{Code: tea.KeyUp}
	downKey  = tea.KeyPressMsg{Code: tea.KeyDown}
)

// mouseOff says whether something has the keys that the mouse must not reach around: a box, the help, the search, the first run or a field being typed in.
func (m Model) mouseOff() bool {
	return m.busy() || m.settings.editing
}

// paneAt is the pane drawn at a screen cell of the main screen, and the cell inside its box, where the first row is line 0.
// On the border of a box the pane is still the answer and the line is outside the rows.
func (m Model) paneAt(x, y int) (p pane, bx, by int, ok bool) {
	lay := m.layout()
	for _, p := range lay.visible {
		r := lay.rects[p]
		if x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h {
			return p, x - r.x - 1, y - r.y - 1, true
		}
	}
	return 0, 0, 0, false
}

// doubled notes the click and says whether it is the second one of a double click: in time, on the cell of the first one or the one next to it,
// and with the cursor, whose row the caller passes, still on the row the first click put it on.
// The row under the pointer is not asked again: a list can scroll a line under it after the first click,
// and a wheel notch or a key in between moves the cursor, which makes the second click a first one.
// A click beside the rows never counts, and a third click starts over.
func (m *Model) doubled(c click, cursor int) bool {
	c.at = m.opts.Now()
	last := m.lastClick
	m.lastClick = c
	near := last.y == c.y && last.x-c.x <= 1 && c.x-last.x <= 1
	if last.at.IsZero() || last.row < 0 || last.row != cursor || last.pane != c.pane || last.screen != c.screen || !near || c.at.Sub(last.at) > doubleClickTime {
		return false
	}
	m.lastClick = click{}
	return true
}

// handleClick notes where the left button went down.
// A click gives the pane under the pointer the focus and puts its cursor on the row under it, through what the keys call for the same move,
// and a double click is the enter key on that row and nothing more.
func (m Model) handleClick(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	if msg.Button != tea.MouseLeft || m.mouseOff() {
		return m, nil
	}
	// A press moves nothing yet, it may be the start of a drag.
	// A cursor that moved now could move the rows under the pointer, the second line of a change or the divider of a section,
	// and the drag would start on a line that was not there at the press.
	// The click runs on the release, see handleRelease.
	at := point{x: msg.X, y: msg.Y}
	b, ok := m.textBox(msg.X, msg.Y)
	m.selection = selection{screen: m.screen, bounds: b, box: ok, from: at, to: at, pressed: true}
	return m, nil
}

// click is a press and a release on one spot: the pane under the pointer gets the focus and its cursor goes to the row under it.
func (m Model) click(x, y int) (tea.Model, tea.Cmd) {
	if m.screen == screenMain {
		return m.clickMain(x, y)
	}
	return m.clickScreen(x, y)
}

// gridWidth is the width of the timesheet's box, the detail pane beside it takes the rest.
// It is 0 while the pane covers the grid on a narrow terminal.
func (m Model) gridWidth() int {
	if !m.timesheet.detailOpen {
		return m.width
	}
	dw := timesheetDetailWidth(m.width)
	if dw == 0 && m.timesheet.detailFocus {
		return 0
	}
	return m.width - dw
}

// clickScreen is a click on one of the screens that fill the body with one box: the changes, the inbox, the settings and the timesheet.
func (m Model) clickScreen(x, y int) (tea.Model, tea.Cmd) {
	bx, by := x-1, y-1
	if y >= m.height-1 || bx < 0 || bx >= m.width-2 {
		return m, nil
	}
	row, onRow := -1, false
	switch m.screen {
	case screenChanges:
		row, onRow = m.changes.rowAt(by)
	case screenInbox:
		row, onRow = m.inbox.rowAt(m.width-2, by)
	case screenSettings:
		row, onRow = m.settings.rowAt(by)
	case screenTimesheet:
		return m.clickTimesheet(x, bx, by)
	}
	if !onRow {
		return m, nil
	}
	cursor := m.settings.cursor
	switch m.screen {
	case screenChanges:
		cursor = m.changes.cursor
	case screenInbox:
		cursor = m.inbox.cursor
	}
	if m.doubled(click{screen: m.screen, row: row, x: x, y: y}, cursor) {
		return m.handleKey(enterKey)
	}
	switch m.screen {
	case screenChanges:
		m.changes.move(row - m.changes.cursor)
	case screenInbox:
		m.inbox.move(row - m.inbox.cursor)
	case screenSettings:
		m.settings.cursor = row
	}
	return m, nil
}

// clickTimesheet puts the cursor on a cell of the grid, or hands the keys to the detail pane beside it, as tab does.
func (m Model) clickTimesheet(x, bx, by int) (tea.Model, tea.Cmd) {
	grid := m.gridWidth()
	if x >= grid {
		if m.timesheet.detailOpen {
			m.timesheet.detailFocus = true
		}
		return m, nil
	}
	m.timesheet.detailFocus = false
	row, day, ok := m.timesheet.cellAt(grid-2, bx, by)
	if !ok {
		follow := m.followTimesheetRow()
		return m, follow
	}
	// Enter opens the row whatever the day, so the row is what the two clicks have to share.
	if m.doubled(click{screen: screenTimesheet, row: row, x: x, y: by + 1}, m.timesheet.cursorRow) {
		return m.handleKey(enterKey)
	}
	m.timesheet = m.timesheet.moveTo(row, day)
	follow := m.followTimesheetRow()
	return m, follow
}

func (m Model) clickMain(x, y int) (tea.Model, tea.Cmd) {
	p, bx, by, ok := m.paneAt(x, y)
	if !ok {
		return m, nil
	}
	row, onRow := -1, false
	switch p {
	case paneSidebar:
		row, onRow = m.sidebar.rowAt(by)
	case paneList:
		row, onRow = m.list.rowAt(by)
	case paneBoard:
		row, onRow = m.board.cardAt(&m.list, m.theme.HidePrefixes, bx, by)
	}
	if !onRow {
		row = -1
	}
	cursor := m.list.cursor
	if p == paneSidebar {
		cursor = m.sidebar.cursor
	}
	if m.doubled(click{screen: screenMain, pane: p, row: row, x: x, y: y}, cursor) && m.focus == p {
		return m.handleKey(m.doubleClickKey(p))
	}
	prev, window := m.focus, m.layoutFocus()
	m.focus = p
	if p != prev {
		m.held = held{on: true, focus: p, window: window}
	}
	var moved tea.Cmd
	if onRow {
		switch p {
		case paneSidebar:
			m.sidebar, moved = m.sidebar.moveTo(row)
		case paneList:
			m.list, moved = m.list.moveTo(row)
			m.clearIfListEmpty()
		case paneBoard:
			m.board, moved = m.board.moveTo(&m.list, m.theme.HidePrefixes, row)
			m.clearIfListEmpty()
		}
	}
	m.syncPaneSizes()
	if moved != nil {
		// The move tells the root about the new row itself, the focus has nothing to add.
		return m, moved
	}
	return m, m.afterFocus(prev)
}

// doubleClickKey is the key a double click on the current row of a pane stands for.
// In the sidebar a folder with folders in it opens and closes, as the arrow keys do it, every other row is enter.
func (m Model) doubleClickKey(p pane) tea.KeyPressMsg {
	if n, ok := m.sidebar.current(); ok && p == paneSidebar && len(n.children) > 0 && m.sidebar.query() == "" {
		if n.expanded {
			return tea.KeyPressMsg{Code: tea.KeyLeft}
		}
		return tea.KeyPressMsg{Code: tea.KeyRight}
	}
	return enterKey
}

// handleWheel scrolls the pane under the pointer, wherever the focus is.
// The lists scroll by their cursor, so the wheel moves it, the detail pane scrolls its text.
func (m Model) handleWheel(msg tea.MouseWheelMsg) (tea.Model, tea.Cmd) {
	if m.mouseOff() || msg.Y >= m.height-1 {
		return m, nil
	}
	m.selection = selection{}
	rows, step := wheelRows, downKey
	switch msg.Button {
	case tea.MouseWheelUp:
		rows, step = -wheelRows, upKey
	case tea.MouseWheelDown:
	default:
		return m, nil
	}
	var cmd tea.Cmd
	switch m.screen {
	case screenChanges:
		m.changes.move(rows)
		return m, nil
	case screenInbox:
		m.inbox.move(rows)
		return m, nil
	case screenSettings:
		for range wheelRows {
			m.settings, _ = m.settings.Update(step)
		}
		return m, nil
	case screenTimesheet:
		if msg.X >= m.gridWidth() {
			for range wheelRows {
				m.detail, _ = m.detail.Update(step)
			}
			m.syncPaneSizes()
			return m, nil
		}
		m.timesheet = m.timesheet.moveTo(m.timesheet.cursorRow+rows, -1)
		follow := m.followTimesheetRow()
		return m, follow
	}
	p, _, _, ok := m.paneAt(msg.X, msg.Y)
	if !ok {
		return m, nil
	}
	switch p {
	case paneSidebar:
		// One move for the whole notch: every move tells the root, and three messages could land out of order.
		m.sidebar, cmd = m.sidebar.moveTo(m.sidebar.cursor + rows)
	case paneList:
		m.list, cmd = m.list.moveTo(m.list.cursor + rows)
		m.clearIfListEmpty()
	case paneBoard:
		// A card is three or four lines, so a notch is one card.
		m.board, cmd = m.board.Update(step, &m.list, m.theme.HidePrefixes)
		m.clearIfListEmpty()
	case paneDetail:
		for range wheelRows {
			m.detail, _ = m.detail.Update(step)
		}
	}
	m.syncPaneSizes()
	return m, cmd
}
