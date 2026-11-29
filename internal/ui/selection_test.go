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

// A press moves no cursor: on the changes screen the cursor's row has a line of its own under it,
// and a cursor that jumped to the pressed row would push that line under the pointer before the drag began.
func TestADragSelectsTheRowThatWasUnderThePress(t *testing.T) {
	m, copied := copying(t)
	m = pump(m, typed("!"))
	if m.screen != screenChanges {
		t.Fatalf("! opened screen %d", m.screen)
	}
	cursor := m.changes.cursor
	x, y := cellOf(t, m, "Fix auth retry loop  comment")
	m = drag(m, x, y, x+len("Fix auth retry loop")-1, y)
	if len(*copied) != 1 || (*copied)[0] != "Fix auth retry loop" {
		t.Errorf("copied %q, want the title that was under the press", *copied)
	}
	if m.changes.cursor != cursor {
		t.Errorf("the drag moved the cursor from row %d to row %d", cursor, m.changes.cursor)
	}

	// The same on the main screen: a drag in the list is no click, the cursor and the focus stay.
	m, copied = copying(t)
	m.focus = paneSidebar
	before := currentTitle(t, m)
	x, y = cellOf(t, m, "o   Refactor dark theme")
	m = drag(m, x+4, y, x+11, y)
	if len(*copied) != 1 || (*copied)[0] != "Refactor" || currentTitle(t, m) != before || m.focus != paneSidebar {
		t.Errorf("copied %q with the list on %q and the focus on pane %d, want the word alone and nothing moved", *copied, currentTitle(t, m), m.focus)
	}
}

// One cell to the side between the press and the release is a hand that slipped, and still a click.
func TestAPressThatSlipsOneCellIsAClick(t *testing.T) {
	m, copied := copying(t)
	x, y := cellOf(t, m, "o   Refactor dark theme")
	m = pump(m,
		tea.MouseClickMsg{X: x + 4, Y: y, Button: tea.MouseLeft},
		tea.MouseMotionMsg{X: x + 5, Y: y, Button: tea.MouseLeft},
		tea.MouseReleaseMsg{X: x + 5, Y: y, Button: tea.MouseLeft})
	if len(*copied) != 0 || strings.Contains(m.frame(), "\x1b[7m") || currentTitle(t, m) != "Refactor dark theme" {
		t.Errorf("a slip of one cell: copied %q, the list on %q, want the row clicked and no selection", *copied, currentTitle(t, m))
	}
}

// Esc on the panes a click held only lets them go, and is a key all the same: the selection was made on the panes as they were.
func TestEscOnHeldPanesDropsTheSelection(t *testing.T) {
	m, copied := copying(t)
	m = pump(m, tea.WindowSizeMsg{Width: 160, Height: 30})
	m = pump(m, typed("b"), tea.KeyPressMsg{Code: tea.KeyEnter})
	x, y := cellOf(t, m, "> ")
	held := clickAt(m, x+2, y)
	if !held.held.on || !slices.Equal(held.layout().visible, []pane{paneBoard, paneDetail}) {
		t.Fatalf("a click on a card beside the detail holds nothing: %+v, panes %v", held.held, held.layout().visible)
	}
	// A drag in the detail moves no focus, so the panes are still held when esc comes.
	x, y = cellOf(t, held, "Assignees  ")
	m = drag(held, x, y, x+len("Assignees")-1, y)
	if len(*copied) != 1 || !m.held.on || !strings.Contains(m.frame(), "\x1b[7mAssignees") {
		t.Fatalf("the drag copied %q, the hold is %+v", *copied, m.held)
	}
	m = pump(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if !slices.Equal(m.layout().visible, []pane{paneBoard}) || m.shape != shapeBoard {
		t.Fatalf("esc left the panes %v and shape %d, want the board alone", m.layout().visible, m.shape)
	}
	if strings.Contains(m.frame(), "\x1b[7m") {
		t.Error("the selection is still drawn over the board after esc")
	}

	// A button that is down across that esc clicks nothing: its cell has another card under it now.
	x, y = cellOf(t, held, "Refactor dark")
	before := currentTitle(t, held)
	m = pump(held,
		tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft},
		tea.KeyPressMsg{Code: tea.KeyEscape},
		tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	if currentTitle(t, m) != before {
		t.Errorf("the release after esc moved the cursor from %q to %q", before, currentTitle(t, m))
	}
}

// A request from the command line can put another screen up under a press or a selection.
// Both go with the screen they were made on.
func TestAScreenOpenedWithoutAKeyDropsThePressAndTheSelection(t *testing.T) {
	m, _ := copying(t)
	x, y := cellOf(t, m, "o   Refactor dark theme")
	m = pump(m, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}, ControlMsg{Op: OpScreen, Screen: "changes"})
	if m.screen != screenChanges || len(m.changes.rows) < 4 {
		t.Fatalf("the request left screen %d with %d changes", m.screen, len(m.changes.rows))
	}
	cursor := m.changes.cursor
	if m = pump(m, tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft}); m.changes.cursor != cursor {
		t.Errorf("the release of a press on the tasks moved the cursor of the changes from row %d to row %d", cursor, m.changes.cursor)
	}

	m, _ = copying(t)
	x, y = cellOf(t, m, "Assignees  ")
	m = drag(m, x, y, x+len("Assignees")-1, y)
	if !strings.Contains(m.frame(), "\x1b[7mAssignees") {
		t.Fatal("the drag drew no selection")
	}
	// The frame right after the request, before any other message.
	next, _ := m.Update(ControlMsg{Op: OpScreen, Screen: "changes"})
	if strings.Contains(next.(Model).frame(), "\x1b[7m") {
		t.Error("the selection of the tasks is drawn on the changes screen")
	}
}
