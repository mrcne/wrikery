package ui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// drag is a press, the pointer moved to another cell and the button let go.
func drag(m Model, x0, y0, x1, y1 int) Model {
	return pump(m,
		tea.MouseClickMsg{X: x0, Y: y0, Button: tea.MouseLeft},
		tea.MouseMotionMsg{X: x1, Y: y1, Button: tea.MouseLeft},
		tea.MouseReleaseMsg{X: x1, Y: y1, Button: tea.MouseLeft})
}

// copying is a demo model whose clipboard is a slice the test reads.
func copying(t *testing.T) (Model, *[]string) {
	t.Helper()
	var copied []string
	m := demoModel(t)
	m.opts.Hooks.Copy = func(text string) error {
		copied = append(copied, text)
		return nil
	}
	return m, &copied
}

func TestDragSelectsTextAndCopiesItOnRelease(t *testing.T) {
	m, copied := copying(t)
	x, y := cellOf(t, m, "Assignees  ")
	m = drag(m, x, y, x+len("Assignees")-1, y)
	if len(*copied) != 1 || (*copied)[0] != "Assignees" {
		t.Fatalf("copied %q, want the word under the drag", *copied)
	}
	if !strings.Contains(m.frame(), "\x1b[7mAssignees") || !strings.Contains(ansi.Strip(m.frame()), "Copied the selected text") {
		t.Errorf("the selection is not drawn reversed or the toast is missing:\n%q", m.frame())
	}
	// A key moves what is on screen, so the selection goes with it.
	if m = pump(m, typed("j")); strings.Contains(m.frame(), "\x1b[7m") {
		t.Error("the selection is still drawn after a key")
	}

	// Over two lines it reads like text: the first line from the press, the last one up to the pointer, backwards the same.
	lines := strings.Split(ansi.Strip(m.frame()), "\n")
	x, y = cellOf(t, m, "Status  ")
	in, _ := m.textBox(x, y)
	want := strings.TrimRight(ansi.Cut(lines[y], x, in.x+in.w), " ") + "\n" + ansi.Cut(lines[y+1], in.x, x+len("Assignees"))
	m = drag(m, x, y, x+len("Assignees")-1, y+1)
	drag(m, x+len("Assignees")-1, y+1, x, y)
	if len(*copied) != 3 || (*copied)[1] != want || (*copied)[2] != want {
		t.Errorf("copied %q, want %q both ways", (*copied)[1:], want)
	}
}

func TestSelectionStaysInTheBoxItStartedIn(t *testing.T) {
	m, copied := copying(t)
	// From a title in the list far past the right edge of the screen and down onto the status line.
	x, y := cellOf(t, m, "Bump dependencies")
	m = drag(m, x, y, m.width+20, m.height-1)
	if len(*copied) != 1 {
		t.Fatalf("copied %d texts, want one", len(*copied))
	}
	got := (*copied)[0]
	if !strings.HasPrefix(got, "Bump dependencies") || !strings.Contains(got, "Fix auth retry loop") {
		t.Errorf("the selection lacks the rows of the list under the press:\n%s", got)
	}
	// The detail pane names the task's number and the box has a border, neither is in the list.
	if strings.Contains(got, "#12000") || strings.Contains(got, "|") {
		t.Errorf("the selection left the list:\n%s", got)
	}
}

func TestAPressWithoutADragCopiesNothing(t *testing.T) {
	m, copied := copying(t)
	x, y := cellOf(t, m, "Bump dependencies")
	m = pump(m, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}, tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	if len(*copied) != 0 || strings.Contains(m.frame(), "\x1b[7m") {
		t.Errorf("a click copied %q or drew a selection", *copied)
	}
	if got := currentTitle(t, m); got != "Bump dependencies" {
		t.Errorf("the click did not select its row, the list is on %q", got)
	}
	// A drag on a border starts nowhere, and under a box the mouse is off.
	bx, _ := cellOf(t, m, "+- Tasks")
	m = drag(m, bx, 0, bx+10, 0)
	m = pump(m, typed("s"))
	drag(m, x, y, x+5, y)
	if len(*copied) != 0 {
		t.Errorf("a drag on a border or under a box copied %q", *copied)
	}
}

// Below 120 columns the panes follow the focus, and a drag starts with a click that moves it.
// The panes stay where they were for that click, so the selection is still inside the pane under the press.
func TestSelectionStaysInItsPaneWhenThePressMovesTheFocus(t *testing.T) {
	m, copied := copying(t)
	m = pump(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m = pump(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.focus != paneDetail || !slices.Equal(m.layout().visible, []pane{paneList, paneDetail}) {
		t.Fatalf("enter on the list: focus on pane %d, panes %v", m.focus, m.layout().visible)
	}
	x, y := cellOf(t, m, "Fix search ranking")
	m = drag(m, x, y, x+38, y+1)
	if len(*copied) != 1 {
		t.Fatalf("copied %d texts, want one", len(*copied))
	}
	got := (*copied)[0]
	if !strings.HasPrefix(got, "Fix search ranking") || strings.Contains(got, "|") || strings.Contains(got, "Wishlist") || strings.Contains(got, "Platform") {
		t.Errorf("the selection holds a border or the sidebar:\n%s", got)
	}
	if !slices.Equal(m.layout().visible, []pane{paneList, paneDetail}) {
		t.Errorf("the drag moved the panes to %v", m.layout().visible)
	}
}

// The press of a drag is not the first click of a double click.
func TestAPressAfterADragIsNotADoubleClick(t *testing.T) {
	m, _ := copying(t)
	x, y := cellOf(t, m, "o   Fix search ranking")
	m = drag(m, x+4, y, x+10, y)
	m = pump(m, tea.MouseClickMsg{X: x + 4, Y: y, Button: tea.MouseLeft}, tea.MouseReleaseMsg{X: x + 4, Y: y, Button: tea.MouseLeft})
	if m.focus != paneList {
		t.Errorf("a press after a drag on the same cell opened the row, the focus is on pane %d", m.focus)
	}
}

// A selection edge inside a wide character takes the whole character, and the line keeps its width.
func TestSelectionTakesWholeWideCharacters(t *testing.T) {
	frame := "|ab日本cd  |"
	for _, c := range []struct {
		from, to int
		want     string
	}{
		{4, 5, "日本"}, // from the right half of the first to the left half of the second
		{3, 3, "日"},
		{6, 7, "本c"},
		{1, 2, "ab"},
	} {
		s := selection{bounds: rect{x: 1, y: 0, w: 10, h: 1}, from: point{x: c.from}, to: point{x: c.to}, active: true}
		if got := s.text(frame); got != c.want {
			t.Errorf("cells %d to %d: copied %q, want %q", c.from, c.to, got, c.want)
		}
		if got := ansi.Strip(s.highlight(frame)); got != frame {
			t.Errorf("cells %d to %d: the highlight changed the line to %q", c.from, c.to, got)
		}
	}
}
