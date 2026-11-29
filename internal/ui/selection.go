package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type point struct{ x, y int }

// selection is text picked with a drag: from the cell the button went down on to the cell under the pointer, in reading order.
// It never leaves the box the drag started in, so a border and the pane next door stay out of what is copied.
type selection struct {
	screen   screen // the screen the press was on
	bounds   rect
	box      bool // the press was inside a box, on a border there is nothing to select
	from, to point
	pressed  bool // the button is down
	active   bool // the pointer has moved away from the press, until then the press is the first half of a click
}

// spans calls fn for every line of the selection with the cells it covers on it, x1 not included.
func (s selection) spans(fn func(y, x0, x1 int)) {
	a, b := s.from, s.to
	if b.y < a.y || b.y == a.y && b.x < a.x {
		a, b = b, a
	}
	for y := a.y; y <= b.y; y++ {
		x0, x1 := s.bounds.x, s.bounds.x+s.bounds.w
		if y == a.y {
			x0 = a.x
		}
		if y == b.y {
			x1 = b.x + 1
		}
		fn(y, x0, x1)
	}
}

// whole widens a span of cells on a line to whole characters.
// A cut through a wide character drops it on one side and keeps it on the other, which shifts the rest of the line by a cell.
func whole(line string, x0, x1 int) (int, int) {
	rest := ansi.Strip(line)
	for x := 0; rest != "" && x < x1; {
		cluster, w := ansi.FirstGraphemeCluster(rest, ansi.GraphemeWidth)
		if cluster == "" {
			break
		}
		if x < x0 && x0 < x+w {
			x0 = x
		}
		if x < x1 && x1 < x+w {
			x1 = x + w
		}
		x, rest = x+w, rest[len(cluster):]
	}
	return x0, x1
}

// text is the selected text of a frame: the lines as they are on screen, without the padding at their ends and the empty lines around them.
func (s selection) text(frame string) string {
	lines := strings.Split(frame, "\n")
	var out []string
	s.spans(func(y, x0, x1 int) {
		if y < len(lines) {
			x0, x1 = whole(lines[y], x0, x1)
			out = append(out, strings.TrimRight(ansi.Strip(ansi.Cut(lines[y], x0, x1)), " "))
		}
	})
	return strings.Trim(strings.Join(out, "\n"), "\n")
}

// highlight draws the selection over a frame, reversed and without the colors the text had.
func (s selection) highlight(frame string) string {
	lines := strings.Split(frame, "\n")
	style := lipgloss.NewStyle().Reverse(true)
	s.spans(func(y, x0, x1 int) {
		if y < len(lines) {
			x0, x1 = whole(lines[y], x0, x1)
			frame = composite(frame, style.Render(ansi.Strip(ansi.Cut(lines[y], x0, x1))), x0, y)
		}
	})
	return frame
}

// textBox is the inside of the box at a screen cell, what a drag from there may select in: a pane, the one box of a screen or the status line.
// On a border there is nothing to select.
func (m Model) textBox(x, y int) (rect, bool) {
	var r rect
	switch {
	case y == m.height-1:
		return rect{x: 0, y: y, w: m.width, h: 1}, x >= 0 && x < m.width
	case m.screen == screenMain:
		p, _, _, ok := m.paneAt(x, y)
		if !ok {
			return rect{}, false
		}
		r = m.layout().rects[p]
	case m.screen == screenTimesheet:
		grid := m.gridWidth()
		r = rect{x: 0, y: 0, w: grid, h: m.height - 1}
		if x >= grid {
			r = rect{x: grid, y: 0, w: m.width - grid, h: m.height - 1}
		}
	default:
		r = rect{x: 0, y: 0, w: m.width, h: m.height - 1}
	}
	in := rect{x: r.x + 1, y: r.y + 1, w: r.w - 2, h: r.h - 2}
	return in, x >= in.x && x < in.x+in.w && y >= in.y && y < in.y+in.h
}

// handleMotion grows the selection while the button is down, the pointer is held inside the box of the press.
func (m Model) handleMotion(msg tea.MouseMotionMsg) (tea.Model, tea.Cmd) {
	s := &m.selection
	if !s.pressed || !s.box {
		return m, nil
	}
	b := s.bounds
	p := point{x: min(max(msg.X, b.x), b.x+b.w-1), y: min(max(msg.Y, b.y), b.y+b.h-1)}
	// One cell to the side is a hand that slipped during a click, a drag is another line or two cells along.
	if !s.active && (p.y != s.from.y || p.x-s.from.x > 1 || s.from.x-p.x > 1) {
		s.active = true
		// The first half of a double click would be a click, and this press is none.
		m.lastClick = click{}
	}
	if s.active {
		s.to = p
	}
	return m, nil
}

// handleRelease ends what the press began.
// Without a drag that is a click, run now and at the cell of the press.
// After a drag the selected text goes to the clipboard the way the copy keys send theirs,
// and the selection stays drawn until the next key or click, so what was copied can be seen.
func (m Model) handleRelease(tea.MouseReleaseMsg) (tea.Model, tea.Cmd) {
	if !m.selection.pressed {
		return m, nil
	}
	m.selection.pressed = false
	if !m.selection.active {
		at := m.selection.from
		m.selection = selection{}
		if m.mouseOff() {
			return m, nil
		}
		return m.click(at.x, at.y)
	}
	text := m.selection.text(m.frame())
	if text == "" {
		m.selection = selection{}
		return m, nil
	}
	return m, m.copyText(text, "Copied the selected text")
}
