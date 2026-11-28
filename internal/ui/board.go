package ui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mrcne/wrikery/internal/store"
)

const (
	cardWidth     = 21 // the least a column with cards gets while the board fits, enough for a readable title and the meta line
	cardWidthMin  = 16 // the floor when the board does not fit, the meta line with a six cell date just fits in it
	emptyWidthMin = 10 // the floor of an empty column, four letters of the name, the dots and the count
	cardWidthMax  = 40 // spare width past this only pads titles
	columnGap     = 2
)

type boardCell struct{ lane, col int }

// boardGrid is the list's groups and columns laid out as lanes and cells.
// The cells hold row positions, the indices the list cursor uses, so a task in two lanes is two cards.
type boardGrid struct {
	cells [][][]int   // [lane][col] row positions, in row order
	pos   []boardCell // per row position, its cell
	idx   []int       // per row position, its index within the cell
}

func buildGrid(l *taskListModel) boardGrid {
	g := boardGrid{cells: make([][][]int, len(l.groups)), pos: make([]boardCell, len(l.rows)), idx: make([]int, len(l.rows))}
	for lane := range l.groups {
		g.cells[lane] = make([][]int, len(l.columns))
	}
	lane := -1
	for p := range l.rows {
		for lane+1 < len(l.groupStart) && l.groupStart[lane+1] <= p {
			lane++
		}
		c := l.rowCol[p]
		g.pos[p] = boardCell{lane: lane, col: c}
		g.idx[p] = len(g.cells[lane][c])
		g.cells[lane][c] = append(g.cells[lane][c], p)
	}
	return g
}

// laneRows is the body lines the cards of a lane take, the tallest of its drawn columns with the heights of its cards summed.
// A column outside the window is measured at its floor, where titles wrap that fit on screen,
// and its cards are not on screen, so it does not count: a lane with cards only there is its divider alone.
func laneRows(g boardGrid, heights []int, lane int, w boardWindow) int {
	rows := 0
	for c := w.first; c <= w.last; c++ {
		h := 0
		for _, p := range g.cells[lane][c] {
			h += heights[p]
		}
		rows = max(rows, h)
	}
	return rows
}

// cardHeight is the title lines and the meta line.
// The blank line between two cards of a column belongs to the lower card, see cardHeights.
func cardHeight(shown string, width int) int {
	return len(wrapTitle(shown, max(width-2, 1))) + 1
}

// step walks the column across lanes: the next card in the cell, else the nearest card in the same column of a lane further on.
func (g boardGrid) step(cell boardCell, idx, dir int) int {
	col := cell.col
	if next := idx + dir; next >= 0 && next < len(g.cells[cell.lane][col]) {
		return g.cells[cell.lane][col][next]
	}
	for lane := cell.lane + dir; lane >= 0 && lane < len(g.cells); lane += dir {
		if c := g.cells[lane][col]; len(c) > 0 {
			if dir > 0 {
				return c[0]
			}
			return c[len(c)-1]
		}
	}
	return -1
}

// sideways goes to the next column with a card in this lane, at the nearest index.
// When the lane has none further on, it goes to the nearest lane with a card in the columns further on, the closest column first.
func (g boardGrid) sideways(cell boardCell, idx, dir int) int {
	ncols := len(g.cells[cell.lane])
	for col := cell.col + dir; col >= 0 && col < ncols; col += dir {
		if c := g.cells[cell.lane][col]; len(c) > 0 {
			return c[min(idx, len(c)-1)]
		}
	}
	for col := cell.col + dir; col >= 0 && col < ncols; col += dir {
		for d := 1; d < len(g.cells); d++ {
			for _, lane := range []int{cell.lane - d, cell.lane + d} {
				if lane >= 0 && lane < len(g.cells) && len(g.cells[lane][col]) > 0 {
					return g.cells[lane][col][0]
				}
			}
		}
	}
	return -1
}

func (g boardGrid) lane(cell boardCell, dir int) int {
	lane := cell.lane + dir
	if lane < 0 || lane >= len(g.cells) {
		return -1
	}
	if c := g.cells[lane][cell.col]; len(c) > 0 {
		return c[0]
	}
	for _, c := range g.cells[lane] {
		if len(c) > 0 {
			return c[0]
		}
	}
	return -1
}

func (g boardGrid) end(col int, last bool) int {
	if last {
		for lane := len(g.cells) - 1; lane >= 0; lane-- {
			if c := g.cells[lane][col]; len(c) > 0 {
				return c[len(c)-1]
			}
		}
		return -1
	}
	for lane := range g.cells {
		if c := g.cells[lane][col]; len(c) > 0 {
			return c[0]
		}
	}
	return -1
}

type boardWindow struct {
	first, last int   // columns drawn, inclusive, last is -1 without columns
	widths      []int // per column, meaningful for the drawn ones
	left, right int   // columns off screen on each side
}

// The header is padded to the column width, so the name is stripped first, see stableWidth.
func columnHeader(c boardColumn) string {
	return stableWidth(c.title) + columnCount(c)
}

func columnCount(c boardColumn) string {
	return fmt.Sprintf(" (%d)", len(c.rows))
}

// fitHeader is the header for a column narrower than its name: the name cut short and the count kept, "Canc.. (0)".
// A plain cut of the whole header would take the count off the end, and the count is what says the column is empty.
func fitHeader(c boardColumn, width int) string {
	full := columnHeader(c)
	if ansi.StringWidth(full) <= width {
		return full
	}
	count := columnCount(c)
	if keep := width - ansi.StringWidth(count); keep >= 3 {
		return ansi.Truncate(stableWidth(c.title), keep, "..") + count
	}
	// A pane narrower than one card, see fitColumns.
	return ansi.Truncate(full, width, "..")
}

// fitColumns picks the columns drawn from firstCol on and their widths for the inner width.
// A column with cards is at least cardWidth wide and an empty one only as wide as its header, so an unused status costs little.
// When they do not all fit, every column gives up width evenly down to its floor, cardWidthMin or emptyWidthMin,
// so a workflow of ten statuses still fits a wide terminal whole with the names of the empty ones cut short.
// Only when the floors do not fit either is a window of whole columns drawn and moved so that cursorCol is inside it,
// with 4 cells on the left and 5 on the right kept for the "< n" and "+n >" markers.
func fitColumns(cols []boardColumn, width, firstCol, cursorCol int) boardWindow {
	n := len(cols)
	w := boardWindow{widths: make([]int, n), last: -1}
	if n == 0 {
		return w
	}
	natural, floors := make([]int, n), make([]int, n)
	total := columnGap * (n - 1)
	for i, c := range cols {
		natural[i] = ansi.StringWidth(columnHeader(c))
		floors[i] = min(natural[i], emptyWidthMin)
		if len(c.rows) > 0 {
			natural[i] = max(natural[i], cardWidth)
			floors[i] = cardWidthMin
		}
		w.widths[i] = natural[i]
		total += natural[i]
	}
	if total <= width {
		w.last = n - 1
		spread(cols, w.widths, 0, n-1, width-total)
		return w
	}
	if evenly(w.widths, floors, 0, n-1, total-width, -1) == total-width {
		w.last = n - 1
		return w
	}
	// Nothing more to give, every column stands at its floor.
	avail := width - 4 - 5
	cursorCol = min(max(cursorCol, 0), n-1)
	first := min(max(firstCol, 0), cursorCol)
	last := lastFitting(w.widths, first, avail)
	for last < cursorCol {
		first++
		last = lastFitting(w.widths, first, avail)
	}
	// The window follows the cursor and never moves left on its own to fill free room,
	// so a firstCol kept from a wider board, or from a folder with more columns, can leave room unused at the end.
	// At the last column it is pulled back left as far as the floors fit.
	for last == n-1 && first > 0 && span(w.widths, first-1, last) <= avail {
		first--
	}
	w.first, w.last, w.left, w.right = first, last, first, n-1-last
	spare := avail - span(w.widths, first, last)
	spare -= evenly(w.widths, natural, first, last, spare, +1)
	spread(cols, w.widths, first, last, spare)
	// A pane narrower than one card still draws that card, clipped, instead of pushing the marker past the border.
	for i := first; i <= last; i++ {
		w.widths[i] = min(w.widths[i], max(avail, 1))
	}
	return w
}

// evenly moves amount cells into the columns first to last with dir +1, or out of them with dir -1,
// one cell per column in turn so that no column pays for the others, each stopping at its bound.
// It returns the cells moved, fewer than amount when every column reached its bound.
func evenly(widths, bounds []int, first, last, amount, dir int) int {
	moved := 0
	for moved < amount {
		before := moved
		for i := first; i <= last && moved < amount; i++ {
			if dir*(bounds[i]-widths[i]) > 0 {
				widths[i] += dir
				moved++
			}
		}
		if moved == before {
			break
		}
	}
	return moved
}

func lastFitting(widths []int, first, avail int) int {
	used, last := widths[first], first
	for last+1 < len(widths) && used+columnGap+widths[last+1] <= avail {
		last++
		used += columnGap + widths[last]
	}
	return last
}

// span is the cells the columns first to last take with the gaps between them.
func span(widths []int, first, last int) int {
	total := columnGap * (last - first)
	for i := first; i <= last; i++ {
		total += widths[i]
	}
	return total
}

// spread hands spare cells to the card columns between first and last, equally, up to cardWidthMax each.
// A header wider than that keeps its width, spare only ever grows a column.
func spread(cols []boardColumn, widths []int, first, last, spare int) {
	var card []int
	for i := first; i <= last; i++ {
		if len(cols[i].rows) > 0 {
			card = append(card, i)
		}
	}
	if len(card) == 0 || spare <= 0 {
		return
	}
	each := spare / len(card)
	for _, i := range card {
		widths[i] = max(widths[i], min(cardWidthMax, widths[i]+each))
	}
}

// boardModel draws the list's rows as cards in status columns and moves the list's own cursor.
// It keeps no rows of its own: Update and View read the list, so the two shapes can never disagree on what is selected.
type boardModel struct {
	firstCol int       // first column drawn, moved by fit so the cursor column stays in the window
	offset   int       // first body line drawn, the header row is pinned above it
	col      int       // column the cursor was in last, drawn as current when the list is empty
	last     boardCell // cell of the selected card as of the last fit, where the cursor goes when the card leaves the board
	lastIdx  int
	width    int
	height   int // inner box height, set by the root from the computed layout
	keys     KeyMap
}

// cardHeights is the body lines every card takes, with the blank line that separates it from the card above.
func cardHeights(l *taskListModel, g boardGrid, w boardWindow, hide []string) []int {
	out := make([]int, len(l.rows))
	for p := range l.rows {
		out[p] = cardHeight(displayTitle(l.all[l.rows[p]].task.Title, hide), w.widths[g.pos[p].col])
		if g.idx[p] > 0 {
			out[p]++
		}
	}
	return out
}

// bodyHeight is what is left for the lanes under the pinned header row, and under the list's footer line when it shows.
func (b boardModel) bodyHeight(l *taskListModel) int {
	h := b.height - 1
	if l.hasFooter() {
		h--
	}
	return max(1, h)
}

func cardTop(l *taskListModel, g boardGrid, heights []int, w boardWindow, p int) int {
	c := g.pos[p]
	y := 0
	for lane := 0; lane < c.lane; lane++ {
		y += laneRows(g, heights, lane, w)
		if l.sectioned() {
			y++
		}
	}
	if l.sectioned() {
		y++
	}
	for _, q := range g.cells[c.lane][c.col][:g.idx[p]] {
		y += heights[q]
	}
	return y
}

// fit moves the column window and the vertical offset so the selected card is drawn, and remembers its cell.
// It runs after every move and every resize, View has a value receiver and cannot keep what it computes.
// hide is the config's title prefixes, the card heights depend on how long a title is once they are off.
func (b *boardModel) fit(l *taskListModel, hide []string) {
	if l.cursor < 0 || l.cursor >= len(l.rows) {
		b.firstCol, b.offset = 0, 0
		return
	}
	g := buildGrid(l)
	cell := g.pos[l.cursor]
	b.col, b.last, b.lastIdx = cell.col, cell, g.idx[l.cursor]
	w := fitColumns(l.columns, b.width, b.firstCol, cell.col)
	b.firstCol = w.first
	heights := cardHeights(l, g, w, hide)
	top := cardTop(l, g, heights, w, l.cursor)
	switch {
	case l.sectioned() && g.idx[l.cursor] == 0:
		// The first card of a lane brings the lane's divider along.
		top--
	case g.idx[l.cursor] > 0:
		// A later card leaves the blank line above it off screen, so its title is the first line, like the first card's.
		top++
	}
	if top < b.offset {
		b.offset = top
	}
	if bottom := cardTop(l, g, heights, w, l.cursor) + heights[l.cursor]; bottom > b.offset+b.bodyHeight(l) {
		b.offset = bottom - b.bodyHeight(l)
	}
	b.offset = max(0, b.offset)
}

// fallback is the row position to select once the selected card is gone, after a move onto a status the board hides:
// the card at the same index in the cell it had, or the last one there, or the nearest column of that lane with a card.
// The list's own fallback, the row at the old position, could land anywhere in the lane,
// since the rows are ordered by group and then by the list order.
func (b boardModel) fallback(l *taskListModel) int {
	if len(l.rows) == 0 {
		return 0
	}
	g := buildGrid(l)
	lane := min(b.last.lane, len(g.cells)-1)
	col := min(b.last.col, len(l.columns)-1)
	if lane < 0 || col < 0 {
		return 0
	}
	if cell := g.cells[lane][col]; len(cell) > 0 {
		return cell[min(b.lastIdx, len(cell)-1)]
	}
	for d := 1; d < len(l.columns); d++ {
		for _, c := range []int{col - d, col + d} {
			if c >= 0 && c < len(l.columns) && len(g.cells[lane][c]) > 0 {
				return g.cells[lane][c][0]
			}
		}
	}
	return 0
}

// cardAt is the card drawn at a cell of the board's body: none on the header row, between two columns, on the blank line between two cards and under the last card of a column.
func (b boardModel) cardAt(l *taskListModel, hide []string, x, y int) (int, bool) {
	if len(l.rows) == 0 || y < 1 || y > b.bodyHeight(l) {
		return 0, false
	}
	g := buildGrid(l)
	w := fitColumns(l.columns, b.width, b.firstCol, g.pos[min(max(l.cursor, 0), len(l.rows)-1)].col)
	left := 0
	if w.left > 0 || w.right > 0 {
		left = 4
	}
	col := -1
	for c := w.first; c <= w.last; c++ {
		if x >= left && x < left+w.widths[c] {
			col = c
			break
		}
		left += w.widths[c] + columnGap
	}
	if col < 0 {
		return 0, false
	}
	heights := cardHeights(l, g, w, hide)
	line := b.offset + y - 1
	for lane := range g.cells {
		for _, p := range g.cells[lane][col] {
			top, h := cardTop(l, g, heights, w, p), heights[p]
			if g.idx[p] > 0 {
				// The blank line above a card is counted to it and belongs to neither card.
				top, h = top+1, h-1
			}
			if line >= top && line < top+h {
				return p, true
			}
		}
	}
	return 0, false
}

// moveTo puts the cursor on a card as a key would have: the window follows and the root is told.
func (b boardModel) moveTo(l *taskListModel, hide []string, p int) (boardModel, tea.Cmd) {
	before, _ := l.current()
	l.cursor = p
	b.fit(l, hide)
	_, cmd := l.afterMove(before, nil)
	return b, cmd
}

func (b boardModel) Update(msg tea.KeyPressMsg, l *taskListModel, hide []string) (boardModel, tea.Cmd) {
	switch {
	case key.Matches(msg, b.keys.Filter), key.Matches(msg, b.keys.ToggleDone):
		// The filter input and the done toggle live on the list, the board only draws their result.
		var cmd tea.Cmd
		*l, cmd = l.Update(msg)
		b.fit(l, hide)
		return b, cmd
	case key.Matches(msg, b.keys.Enter):
		return b, intent(focusMsg{pane: paneDetail})
	}
	if len(l.rows) == 0 {
		return b, nil
	}
	g := buildGrid(l)
	before, _ := l.current()
	cell, idx := g.pos[l.cursor], g.idx[l.cursor]
	target := -1
	switch {
	case key.Matches(msg, b.keys.Down):
		target = g.step(cell, idx, +1)
	case key.Matches(msg, b.keys.Up):
		target = g.step(cell, idx, -1)
	case key.Matches(msg, b.keys.ColNext):
		target = g.sideways(cell, idx, +1)
	case key.Matches(msg, b.keys.ColPrev):
		target = g.sideways(cell, idx, -1)
	case key.Matches(msg, b.keys.NextGroup):
		target = g.lane(cell, +1)
	case key.Matches(msg, b.keys.PrevGroup):
		target = g.lane(cell, -1)
	case key.Matches(msg, b.keys.Top):
		target = g.end(cell.col, false)
	case key.Matches(msg, b.keys.Bottom):
		target = g.end(cell.col, true)
	}
	if target < 0 {
		return b, nil
	}
	l.cursor = target
	b.fit(l, hide)
	_, cmd := l.afterMove(before, nil)
	return b, cmd
}

// cardLines draws a card: the title on one or two lines, see wrapTitle, then a muted meta line with the initials,
// the pending or failed mark and the due date right aligned, through the same helpers as a list row.
func cardLines(th Theme, ref refData, now time.Time, r taskRow, width int, selected, focused bool, hide []string) []string {
	inner := max(width-2, 1) // rowLine puts the cursor prefix in front
	shown := displayTitle(r.task.Title, hide)
	code, prefix := titleSpans(shown)
	var out []string
	for _, line := range wrapTitle(shown, inner) {
		out = append(out, rowLine(th, th.styleTitle(line, code, prefix), width, selected, focused))
	}
	muted := lipgloss.NewStyle().Foreground(th.Muted)
	who := fmt.Sprintf("%-4s", initials(r.task.ResponsibleIDs, ref.contacts, ref.meID))
	mark := " "
	switch r.state {
	case store.StatePending:
		mark = lipgloss.NewStyle().Foreground(th.Warn).Render(th.Glyphs.Pending)
	case store.StateFailed:
		mark = lipgloss.NewStyle().Foreground(th.Error).Render(th.Glyphs.Failed)
	}
	due, overdue := dueLabel(r.task, now)
	dueStyle := muted
	if overdue {
		dueStyle = lipgloss.NewStyle().Foreground(th.Error)
	}
	// The importance flag leads the line, as it does in list rows, and keeps clear of the sending mark that shares its glyph in ascii mode.
	pad := max(0, inner-7-ansi.StringWidth(due))
	return append(out, rowLine(th, th.ImportanceMark(r.task.Importance)+" "+muted.Render(who)+mark+strings.Repeat(" ", pad)+dueStyle.Render(due), width, selected, focused))
}

func (b boardModel) View(th Theme, ref refData, now time.Time, l *taskListModel, focused bool) string {
	if b.width <= 0 || b.height <= 0 {
		return ""
	}
	muted := lipgloss.NewStyle().Foreground(th.Muted)
	g := buildGrid(l)
	cursorCol := b.col
	if l.cursor >= 0 && l.cursor < len(l.rows) {
		cursorCol = g.pos[l.cursor].col
	}
	w := fitColumns(l.columns, b.width, b.firstCol, cursorCol)
	// The markers take their cells only when the window is in effect, so a board that fits uses the full width.
	prefix := ""
	if w.left > 0 || w.right > 0 {
		prefix = strings.Repeat(" ", 4)
	}
	gap := strings.Repeat(" ", columnGap)
	pad := func(s string, width int) string { return s + strings.Repeat(" ", max(0, width-ansi.StringWidth(s))) }

	var header []string
	for c := w.first; c <= w.last; c++ {
		col := l.columns[c]
		style := lipgloss.NewStyle().Foreground(th.StatusColor(col.status))
		if col.bucket {
			style = muted
		}
		if c == cursorCol && focused {
			style = lipgloss.NewStyle().Foreground(th.Accent).Bold(true)
		}
		header = append(header, style.Render(pad(fitHeader(col, w.widths[c]), w.widths[c])))
	}
	head := prefix + strings.Join(header, gap)
	if w.left > 0 {
		// prefix is four plain spaces and nothing styled comes before them, so the cut splits no escape sequence.
		head = muted.Render(fmt.Sprintf("%-4s", fmt.Sprintf("< %d", w.left))) + head[4:]
	}
	if w.right > 0 {
		marker := fmt.Sprintf("%5s", fmt.Sprintf("+%d >", w.right))
		head = pad(head, b.width-ansi.StringWidth(marker)) + muted.Render(marker)
	}

	heights := cardHeights(l, g, w, th.HidePrefixes)
	var body []string
	for lane := range g.cells {
		if l.sectioned() {
			grp := l.groups[lane]
			body = append(body, divider(th, fmt.Sprintf("%s (%d)", grp.title, len(grp.rows)), b.width))
		}
		// Every drawn column is stacked on its own first, cards of two and three lines mixed with a blank line between them,
		// then the stacks are joined line by line.
		rows := laneRows(g, heights, lane, w)
		stacks := make([][]string, 0, w.last-w.first+1)
		for c := w.first; c <= w.last; c++ {
			var stack []string
			for i, p := range g.cells[lane][c] {
				if i > 0 {
					stack = append(stack, strings.Repeat(" ", w.widths[c]))
				}
				stack = append(stack, cardLines(th, ref, now, l.all[l.rows[p]], w.widths[c], p == l.cursor, focused, th.HidePrefixes)...)
			}
			for len(stack) < rows {
				stack = append(stack, strings.Repeat(" ", w.widths[c]))
			}
			stacks = append(stacks, stack)
		}
		for y := 0; y < rows; y++ {
			cells := make([]string, 0, len(stacks))
			for _, stack := range stacks {
				cells = append(cells, stack[y])
			}
			body = append(body, prefix+strings.Join(cells, gap))
		}
	}
	if len(l.rows) == 0 {
		text := "no tasks here"
		switch {
		case l.narrow.active():
			text = "nothing matches the filter, F clears it"
		case !l.showDone && len(l.all) > 0:
			text = "nothing open, z shows completed"
		}
		body = []string{"", muted.Render(text)}
	}

	bodyH := b.bodyHeight(l)
	offset := min(b.offset, max(0, len(body)-1))
	lines := make([]string, 0, b.height)
	lines = append(lines, head)
	for y := 0; y < bodyH; y++ {
		if offset+y < len(body) {
			lines = append(lines, body[offset+y])
		} else {
			lines = append(lines, "")
		}
	}
	if l.hasFooter() {
		lines = append(lines, l.footer(th, b.width))
	}
	return strings.Join(lines, "\n")
}
