package ui

import (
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
