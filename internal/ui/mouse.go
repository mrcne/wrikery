package ui

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// A second click on the same row within this time is a double click.
const doubleClickTime = 400 * time.Millisecond

// wheelRows is how far one notch of the wheel moves a list or the detail pane.
const wheelRows = 3

// click is what a click landed on: a row of a pane on a screen, row -1 for a click beside the rows.
type click struct {
	screen screen
	pane   pane
	row    int
	at     time.Time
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

// doubled notes the click and says whether it is the second one on the same row in time.
// A click beside the rows never counts, and a third click starts over.
func (m *Model) doubled(c click) bool {
	c.at = m.opts.Now()
	last := m.lastClick
	m.lastClick = c
	if c.row < 0 || last.row != c.row || last.pane != c.pane || last.screen != c.screen || c.at.Sub(last.at) > doubleClickTime {
		return false
	}
	m.lastClick = click{}
	return true
}

// handleClick gives the pane under the pointer the focus and puts its cursor on the row under it, through what the keys call for the same move.
// A double click is the enter key on that row and nothing more.
func (m Model) handleClick(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	if msg.Button != tea.MouseLeft || m.mouseOff() {
		return m, nil
	}
	if m.screen == screenMain {
		return m.clickMain(msg.X, msg.Y)
	}
	return m.clickScreen(msg.X, msg.Y)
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
	if y >= m.height-1 {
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
	if m.doubled(click{screen: m.screen, row: row}) {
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
	// A cell is a row and a day, a click beside the days is the row alone.
	if m.doubled(click{screen: screenTimesheet, row: row*8 + day + 1}) {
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
	if m.doubled(click{screen: screenMain, pane: p, row: row}) {
		// The first click left the focus and the cursor here.
		return m.handleKey(m.doubleClickKey(p))
	}
	prev := m.focus
	m.focus = p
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
