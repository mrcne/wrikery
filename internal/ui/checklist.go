package ui

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type checkRow struct {
	id, label string
	section   string // drawn as a muted header above the first row of a run, the filter box groups its rows with it
	hint      string // drawn muted at the right edge of the row, the key of an action, the filter ignores it
}

// checklist is the filterable list of rows the assignee, the folders, the Follow and the filter boxes share, with a check box each,
// and the create box as a single pick without boxes.
// The cursor is a position in visible and goes back to the top whenever the query changes,
// so after typing the highlighted row is the first match and never the row that slid under the old position.
// That matters in the folders box, where enter writes for the highlighted row.
type checklist struct {
	rows     []checkRow
	visible  []int
	checked  map[string]bool
	original map[string]bool
	cursor   int
	query    string
	filter   textinput.Model
	single   bool // a pick, not a set: the rows are drawn without check boxes
}

func newChecklist(rows []checkRow, checkedIDs []string, placeholder string) (checklist, tea.Cmd) {
	c := checklist{rows: rows, checked: map[string]bool{}, original: map[string]bool{}}
	for _, id := range checkedIDs {
		c.checked[id], c.original[id] = true, true
	}
	c.filter = newInput()
	c.filter.Prompt = "> "
	c.filter.Placeholder = placeholder
	c.applyFilter()
	return c, c.filter.Focus()
}

func (c *checklist) applyFilter() {
	// The labels are drawn stripped, see stableWidth, so both sides of the match are stripped the same way.
	q := stableWidth(strings.ToLower(strings.TrimSpace(c.filter.Value())))
	if q != c.query {
		c.query, c.cursor = q, 0
	}
	c.visible = c.visible[:0]
	for i, r := range c.rows {
		if matchesEveryWord(stableWidth(strings.ToLower(r.label)), q) {
			c.visible = append(c.visible, i)
		}
	}
	if c.cursor >= len(c.visible) {
		c.cursor = max(0, len(c.visible)-1)
	}
}

// matchesEveryWord says whether each word of the query is a prefix of a word of the label, so "sys" finds "Design system",
// "now ada" finds "Ada Nowak" as "ada now" does, and an empty query matches everything.
// A label word is also tried without the symbols in front of it: the word a person types for "$EDITOR" is editor
// and a title behind a project code answers to its own first letter, while "$" and "(mx" still find them as they are.
func matchesEveryWord(label, q string) bool {
	words := strings.Fields(label)
	for _, w := range strings.Fields(q) {
		if !slices.ContainsFunc(words, func(lw string) bool {
			return strings.HasPrefix(lw, w) || strings.HasPrefix(strings.TrimLeftFunc(lw, isSymbol), w)
		}) {
			return false
		}
	}
	return true
}

func isSymbol(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }

func (c checklist) current() (checkRow, bool) {
	if c.cursor < 0 || c.cursor >= len(c.visible) {
		return checkRow{}, false
	}
	return c.rows[c.visible[c.cursor]], true
}

func (c *checklist) selectID(id string) {
	for i, ri := range c.visible {
		if c.rows[ri].id == id {
			c.cursor = i
			return
		}
	}
}

func (c *checklist) toggle() {
	if r, ok := c.current(); ok {
		c.checked[r.id] = !c.checked[r.id]
	}
}

func (c checklist) checkedCount() int {
	n := 0
	for _, on := range c.checked {
		if on {
			n++
		}
	}
	return n
}

// diff is the change since the box opened, sorted so messages compare in tests.
func (c checklist) diff() (add, remove []string) {
	for id := range c.checked {
		if c.checked[id] && !c.original[id] {
			add = append(add, id)
		}
	}
	for id := range c.original {
		if !c.checked[id] {
			remove = append(remove, id)
		}
	}
	sort.Strings(add)
	sort.Strings(remove)
	return add, remove
}

// update moves the cursor or feeds the filter. Enter and space are left to the box, they mean different things in each.
func (c *checklist) update(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "down", "ctrl+n":
		if c.cursor < len(c.visible)-1 {
			c.cursor++
		}
		return nil
	case "up", "ctrl+p":
		if c.cursor > 0 {
			c.cursor--
		}
		return nil
	}
	return c.typed(msg)
}

// typed feeds the filter with a key the list has no use for, or with a paste.
func (c *checklist) typed(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	c.filter, cmd = c.filter.Update(msg)
	c.applyFilter()
	return cmd
}

// sections counts the header lines the list draws when nothing is typed, a box takes them off its row budget.
func (c checklist) sections() int {
	n, last := 0, ""
	for _, r := range c.rows {
		if r.section != last {
			n, last = n+1, r.section
		}
	}
	return n
}

// view draws the filter, a blank line and at most rows lines of the list, plus a header line where a section starts.
// A list longer than that shows a window kept around the cursor and one marker line counting what sits outside it.
func (c checklist) view(th Theme, width, rows int) string {
	muted := lipgloss.NewStyle().Foreground(th.Muted)
	var b strings.Builder
	b.WriteString(c.filter.View() + "\n\n")
	window := len(c.visible)
	marker := window > rows
	if marker {
		window = max(rows-1, 1)
	}
	first := min(max(c.cursor-window/2, 0), len(c.visible)-window)
	section := ""
	for i := first; i < first+window; i++ {
		r := c.rows[c.visible[i]]
		if r.section != section {
			section = r.section
			b.WriteString(muted.Render(section) + "\n")
		}
		indent, title := splitIndent(r.label)
		line := indent + title
		if !c.single {
			mark := "[ ]"
			if c.checked[r.id] {
				mark = "[x]"
			}
			line = indent + mark + " " + title
		}
		if r.hint != "" {
			// The label is cut before the hint instead of pushing it off the row, and keeps a column of air on each side of it.
			room := width - 2 - ansi.StringWidth(r.hint) - 1
			line = ansi.Truncate(line, room-1, "...")
			line += strings.Repeat(" ", max(room-ansi.StringWidth(line), 1)) + muted.Render(r.hint)
		}
		b.WriteString(rowLine(th, line, width, i == c.cursor, true) + "\n")
	}
	if marker {
		above, below := first, len(c.visible)-first-window
		var parts []string
		if above > 0 {
			parts = append(parts, fmt.Sprintf("%d above", above))
		}
		if below > 0 {
			parts = append(parts, fmt.Sprintf("%d below", below))
		}
		b.WriteString(muted.Render("... "+strings.Join(parts, ", ")+", type to narrow down") + "\n")
	}
	return b.String()
}

// splitIndent keeps a label's leading spaces in front of the checkbox, which is how the folders box draws its tree.
func splitIndent(label string) (indent, rest string) {
	rest = strings.TrimLeft(label, " ")
	return label[:len(label)-len(rest)], rest
}

// treeRows lists the sidebar tree for a box, indented by depth and once per folder, with the pinned folders first.
// The tree draws a folder under every parent, a list offers it where it first appears.
// A pinned folder is offered twice, flat under a Pinned header at the top and again in its place in the tree,
// so it is one keystroke away and its children keep their parent row.
// The flat row names its parent at the right edge, two pinned folders with one name are told apart by it,
// as a hint and not as part of the name, so the filter still matches what the sidebar shows.
func treeRows(nodes []treeNode, pinned map[string]bool) ([]checkRow, map[string]string) {
	var top, rows []checkRow
	var path []string // the titles down to the node, by depth, a parent comes before its children
	titles := map[string]string{}
	for _, n := range nodes {
		path = append(path[:n.depth], n.title)
		if n.kind == nodeMe || titles[n.id] != "" {
			continue
		}
		if pinned[n.id] {
			parent := ""
			if n.depth > 0 {
				parent = path[n.depth-1]
			}
			top = append(top, checkRow{id: n.id, label: n.title, section: "Pinned", hint: parent})
		}
		rows = append(rows, checkRow{id: n.id, label: strings.Repeat("  ", n.depth) + n.title})
		titles[n.id] = n.title
	}
	if len(top) == 0 {
		return rows, titles
	}
	for i := range rows {
		rows[i].section = "All"
	}
	return append(top, rows...), titles
}
