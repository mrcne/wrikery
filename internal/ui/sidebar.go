package ui

import (
	"fmt"
	"image/color"
	"regexp"
	"slices"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mrcne/wrikery/internal/store"
)

type nodeKind int

const (
	// A treeNode nobody has selected yet has to differ from My tasks, or the root would read a zero value as a real selection.
	nodeNone nodeKind = iota
	nodeMe
	nodeSpace
	nodeProject
	nodeFolder
)

type treeNode struct {
	id, title   string
	kind        nodeKind
	depth       int
	children    []int
	expanded    bool
	statusGroup string // projects only
	count       int    // nodeMe only
}

type sidebarModel struct {
	nodes      []treeNode
	visible    []int
	open       []bool // per node, whether its children are drawn, which the chevron follows
	cursor     int
	offset     int
	height     int // set by the root from the computed layout, View cannot remember it on its own
	keys       KeyMap
	hide       []string // title prefixes the rows leave out, the filter matches what is shown
	filter     textinput.Model
	filtering  bool
	anchor     string // the node selected when / opened the input, esc goes back to it when nothing matches
	pinned     map[string]bool
	pinnedOnly bool
	pinsLoaded bool        // the pins came from the store once, later tree loads keep the ones in memory
	changes    []pinChange // pin and toggle changes the root has not written yet
}

// pinState is what the store holds about pins, the ids and the pinned-only toggle.
type pinState struct {
	ids  []string
	only bool
}

// pinChange is one write the root owes the store: a pin for id, or the toggle when id is empty.
type pinChange struct {
	id string
	on bool
}

func (s *sidebarModel) setHidePrefixes(hide []string) { s.hide = hide }

func newSidebar(keys KeyMap, hide []string) sidebarModel {
	in := newInput()
	in.Prompt = "/"
	in.Placeholder = "filter"
	in.CharLimit = 60
	return sidebarModel{keys: keys, hide: hide, filter: in, pinned: map[string]bool{}}
}

// setTree replaces the nodes, and the pins when the load carried them, with one rebuild for both.
// Expansion state and the selection are kept across the reload by the path of ids down to the node,
// a folder with two parents is a node under each and only the one the user opened stays open.
// A folder moved under another parent has a new path, and so has everything under it,
// so a node whose path is new takes the state of its id when the id had one node before.
// The toggle counts only with a pin the tree can show, otherwise the pane would hold My tasks alone.
func (s *sidebarModel) setTree(nodes []treeNode, pins *pinState) {
	chain := s.ancestry()
	expanded := map[string]bool{}
	byID := map[string]bool{}
	count := map[string]int{}
	for i, key := range pathKeys(s.nodes) {
		expanded[key] = s.nodes[i].expanded
		byID[s.nodes[i].id] = s.nodes[i].expanded
		count[s.nodes[i].id]++
	}
	for i, key := range pathKeys(nodes) {
		if was, ok := expanded[key]; ok {
			nodes[i].expanded = was
		} else if count[nodes[i].id] == 1 {
			nodes[i].expanded = byID[nodes[i].id]
		}
	}
	s.nodes = nodes
	if pins != nil {
		s.pinned = map[string]bool{}
		for _, id := range pins.ids {
			s.pinned[id] = true
		}
		s.pinnedOnly, s.pinsLoaded = pins.only, true
	}
	if s.pinCount() == 0 {
		s.pinnedOnly = false
	}
	s.rebuild()
	if !s.reselect(chain) && len(chain) > 0 {
		// The whole branch left with its space, and the row at the old height would be a folder of another space.
		s.selectByID(store.ScopeKindMe)
	}
	s.scroll()
}

// pathKeys names every node by the ids from its root down to it.
// A parent comes before its children in nodes, so one pass forward reaches every child with its parent's key set.
func pathKeys(nodes []treeNode) []string {
	keys := make([]string, len(nodes))
	for i, n := range nodes {
		if keys[i] == "" {
			keys[i] = n.id
		}
		for _, c := range n.children {
			keys[c] = keys[i] + "/" + nodes[c].id
		}
	}
	return keys
}

// setSize hands the pane size down. The input gets the width so it scrolls a long query instead of running out of the pane.
// A shorter pane, after a resize or when the pane comes back from hidden, must not leave the cursor row below it.
func (s *sidebarModel) setSize(width, height int) {
	s.height = height
	s.filter.SetWidth(max(1, width-lipgloss.Width(s.filter.Prompt)-1))
	s.scroll()
}

// takeChanges hands the pending pin writes to the root, once.
func (s *sidebarModel) takeChanges() []pinChange {
	out := s.changes
	s.changes = nil
	return out
}

// pinCount is the number of pins that are nodes of the tree. A pin whose folder left the followed scopes counts for nothing.
func (s sidebarModel) pinCount() int {
	seen := map[string]bool{}
	for _, n := range s.nodes {
		if s.pinned[n.id] && !seen[n.id] {
			seen[n.id] = true
		}
	}
	return len(seen)
}

func (s sidebarModel) indexOf(id string) int {
	for i, n := range s.nodes {
		if n.id == id {
			return i
		}
	}
	return -1
}

// reveal selects a node whatever hides it: collapsed ancestors are expanded, the filter is cleared when the node
// is not among its matches, and pinned-only is left when the node is outside it. False when the id is not in the tree,
// and then nothing changes.
func (s *sidebarModel) reveal(id string) bool {
	idx := s.indexOf(id)
	if idx < 0 {
		return false
	}
	if len(s.openPath(idx)) > 0 {
		s.rebuild()
	}
	if !s.selectByID(id) && s.query() != "" {
		s.clearFilter()
	}
	if !s.selectByID(id) && s.pinnedOnly {
		s.pinnedOnly = false
		s.changes = append(s.changes, pinChange{})
		s.rebuild()
		s.selectByID(id)
	}
	s.scroll()
	return true
}

func (s *sidebarModel) clearFilter() {
	s.filter.SetValue("")
	s.filtering = false
	s.filter.Blur()
	s.rebuild()
}

// rebuildKeeping rebuilds the rows and keeps the selection, see reselect.
func (s *sidebarModel) rebuildKeeping() {
	chain := s.ancestry()
	s.rebuild()
	s.reselect(chain)
	s.scroll()
}

// ancestry is the selected node and its parents, nearest first, as the tree stands now.
// It is taken before a rebuild, the parents of a node that leaves the tree cannot be looked up afterwards.
// It starts from the node under the cursor and not from the id, a folder with two parents is a node under each.
func (s sidebarModel) ancestry() []string {
	n, ok := s.current()
	if !ok {
		return nil
	}
	return append([]string{n.id}, s.parentIDs(s.visible[s.cursor])...)
}

// parentIDs is the ids above a node, nearest first.
func (s sidebarModel) parentIDs(idx int) []string {
	var ids []string
	for p := s.parentOf(idx); p >= 0; p = s.parentOf(p) {
		ids = append(ids, s.nodes[p].id)
	}
	return ids
}

// nodeUnder is the node of id under the parents given, nearest first, else the first node of id, else -1.
// A folder with two parents is two nodes, and the one the cursor was on is the one to go back to.
func (s sidebarModel) nodeUnder(id string, parents []string) int {
	first := -1
	for i, n := range s.nodes {
		if n.id != id {
			continue
		}
		if first < 0 {
			first = i
		}
		if slices.Equal(s.parentIDs(i), parents) {
			return i
		}
	}
	return first
}

// openPath expands the collapsed parents of a node and names the ones it opened, so a caller can close them again.
func (s *sidebarModel) openPath(idx int) []int {
	var opened []int
	for p := s.parentOf(idx); p >= 0; p = s.parentOf(p) {
		if !s.nodes[p].expanded {
			s.nodes[p].expanded = true
			opened = append(opened, p)
		}
	}
	return opened
}

// reselect puts the cursor back on the node selected before a rebuild, else on its nearest ancestor still in the tree, and reports which.
// A node still in the tree but behind a collapsed parent gets the way to it opened,
// a reload must not move the cursor off a folder the user is in, the list and the detail pane would follow.
// One hidden by the pinned view or the filter is left alone, the view hides it on purpose, and the parents opened for it are closed again.
// The cursor then goes to another row of the same folder when the view draws one, a folder with two parents is a row under each,
// else to the parent.
// With none of them left it keeps the cursor at the same height clamped to the rows that are left,
// so a vanished row does not throw the selection to the top.
func (s *sidebarModel) reselect(chain []string) bool {
	for k, id := range chain {
		idx := s.nodeUnder(id, chain[k+1:])
		if idx < 0 {
			continue
		}
		if s.selectNode(idx) {
			return true
		}
		if opened := s.openPath(idx); len(opened) > 0 {
			s.rebuild()
			if s.selectNode(idx) {
				return true
			}
			for _, p := range opened {
				s.nodes[p].expanded = false
			}
			s.rebuild()
		}
		if s.selectByID(id) {
			return true
		}
	}
	s.cursor = min(s.cursor, max(0, len(s.visible)-1))
	return false
}

// The titles are matched as drawn, stripped, so the typed text is stripped the same way, an emoji from a picker carries its selector.
func (s sidebarModel) query() string {
	return stableWidth(strings.ToLower(strings.TrimSpace(s.filter.Value())))
}

func (s sidebarModel) matches(n treeNode, q string) bool {
	return strings.Contains(strings.ToLower(displayTitle(n.title, s.hide)), q)
}

// halfPage is half of the rows on screen, so the move reads the same on a short and on a tall terminal.
func (s sidebarModel) halfPage() int { return max(1, s.rows(s.height)/2) }

// rows is the line count left for the tree once the filter takes the last line.
func (s sidebarModel) rows(height int) int {
	if s.filtering || s.filter.Value() != "" {
		return height - 1
	}
	return height
}

// scroll keeps the cursor row inside the pane and the window inside the rows.
// View has a value receiver, so it cannot persist the offset it would otherwise compute itself, this is done here instead.
func (s *sidebarModel) scroll() {
	rows := s.rows(s.height)
	if rows <= 0 {
		return
	}
	if s.cursor < s.offset {
		s.offset = s.cursor
	}
	if s.cursor >= s.offset+rows {
		s.offset = s.cursor - rows + 1
	}
	// A query can shorten the tree under a window that was scrolled down, which would hide the ancestors above it.
	if top := max(0, len(s.visible)-rows); s.offset > top {
		s.offset = top
	}
}

// rebuild flattens the tree into draw order.
// Without a query it skips the children of collapsed nodes, and in pinned-only mode everything but My tasks,
// the pinned nodes, their ancestors and what hangs under a pinned node.
// A query opens the path to every match and keeps the matches with their ancestors, nothing else.
// The pinned view opens the path to every pin the same way, since expansion lives in memory and a restart collapses it.
func (s *sidebarModel) rebuild() {
	s.visible = s.visible[:0]
	q := s.query()
	n := len(s.nodes)
	s.open = make([]bool, n)
	under := make([]bool, n)  // an ancestor is pinned
	hasPin := make([]bool, n) // the node or a descendant is pinned
	keep := make([]bool, n)   // the node is drawn, once its parents are open
	// A child always comes after its parent in nodes, so one pass forward settles under and one pass back the rest.
	for i, node := range s.nodes {
		for _, c := range node.children {
			under[c] = under[c] || under[i] || s.pinned[node.id]
		}
	}
	for i := n - 1; i >= 0; i-- {
		node := s.nodes[i]
		hasPin[i] = s.pinned[node.id]
		for _, c := range node.children {
			hasPin[i] = hasPin[i] || hasPin[c]
		}
		inScope := !s.pinnedOnly || node.kind == nodeMe || under[i] || hasPin[i]
		keep[i] = inScope && (q == "" || s.matches(node, q))
		for _, c := range node.children {
			keep[i] = keep[i] || keep[c]
		}
	}
	var walk func(i int)
	walk = func(i int) {
		if !keep[i] {
			return
		}
		s.visible = append(s.visible, i)
		all := s.nodes[i].expanded || q != ""
		for _, c := range s.nodes[i].children {
			if all || (s.pinnedOnly && hasPin[c]) {
				s.open[i] = true
				walk(c)
			}
		}
	}
	for i, node := range s.nodes {
		if node.depth == 0 {
			walk(i)
		}
	}
	if s.cursor >= len(s.visible) {
		s.cursor = max(0, len(s.visible)-1)
	}
}

func (s sidebarModel) current() (treeNode, bool) {
	if s.cursor < 0 || s.cursor >= len(s.visible) {
		return treeNode{}, false
	}
	return s.nodes[s.visible[s.cursor]], true
}

func (s *sidebarModel) selectByID(id string) bool {
	for vi, ni := range s.visible {
		if s.nodes[ni].id == id {
			s.cursor = vi
			return true
		}
	}
	return false
}

func (s *sidebarModel) selectNode(idx int) bool {
	if vi := slices.Index(s.visible, idx); vi >= 0 {
		s.cursor = vi
		return true
	}
	return false
}

func (s sidebarModel) parentOf(idx int) int {
	for i, n := range s.nodes {
		for _, c := range n.children {
			if c == idx {
				return i
			}
		}
	}
	return -1
}

// The list pane title shows the path from the space down to the selected node.
func (s sidebarModel) crumb(n treeNode) string {
	titles := []string{n.title}
	for idx := s.indexOf(n.id); idx >= 0; {
		p := s.parentOf(idx)
		if p < 0 {
			break
		}
		titles = append([]string{s.nodes[p].title}, titles...)
		idx = p
	}
	return strings.Join(titles, " / ")
}

// typed feeds the filter field with a key or a paste and narrows the tree to the new text.
func (s sidebarModel) typed(msg tea.Msg) (sidebarModel, tea.Cmd) {
	before, _ := s.current()
	var cmd tea.Cmd
	s.filter, cmd = s.filter.Update(msg)
	s.rebuild()
	s.cursorToFirstMatch(before.id)
	s.scroll()
	return s.afterMove(before, cmd)
}

func (s sidebarModel) Update(msg tea.KeyPressMsg) (sidebarModel, tea.Cmd) {
	before, _ := s.current()
	if s.filtering {
		switch msg.String() {
		case "esc":
			// The match under the cursor stays selected, which may mean opening its parents.
			// With no match the cursor goes back to where / was pressed.
			id := s.anchor
			if cur, ok := s.current(); ok {
				id = cur.id
			}
			s.clearFilter()
			s.reveal(id)
		case "enter":
			s.filtering = false
			s.filter.Blur()
		default:
			return s.typed(msg)
		}
		s.scroll()
		return s.afterMove(before, nil)
	}
	switch {
	case key.Matches(msg, s.keys.Filter):
		s.filtering = true
		s.anchor = before.id
		s.scroll()
		return s, s.filter.Focus()
	case key.Matches(msg, s.keys.Pinned):
		if s.pinCount() == 0 {
			return s, intent(toastMsg{text: "Nothing pinned, space pins the row under the cursor"})
		}
		s.pinnedOnly = !s.pinnedOnly
		s.changes = append(s.changes, pinChange{on: s.pinnedOnly})
		s.rebuildKeeping()
		return s.afterMove(before, nil)
	}
	n, ok := s.current()
	if !ok {
		return s, nil
	}
	idx := s.visible[s.cursor]
	q := s.query()
	switch {
	case key.Matches(msg, s.keys.Down):
		if s.cursor < len(s.visible)-1 {
			s.cursor++
		}
	case key.Matches(msg, s.keys.Up):
		if s.cursor > 0 {
			s.cursor--
		}
	case key.Matches(msg, s.keys.Top):
		s.cursor = 0
	case key.Matches(msg, s.keys.Bottom):
		s.cursor = len(s.visible) - 1
	case key.Matches(msg, s.keys.HalfDown):
		s.cursor = min(len(s.visible)-1, s.cursor+s.halfPage())
	case key.Matches(msg, s.keys.HalfUp):
		s.cursor = max(0, s.cursor-s.halfPage())
	case key.Matches(msg, s.keys.Right):
		// Under a query every path is open already, so the key goes on to the list.
		if q == "" && len(n.children) > 0 && !n.expanded {
			s.nodes[idx].expanded = true
			s.rebuild()
			s.scroll()
			return s, nil
		}
		return s, intent(focusMsg{pane: paneList})
	case key.Matches(msg, s.keys.Left):
		if q == "" && n.expanded {
			s.nodes[idx].expanded = false
			s.rebuild()
			s.scroll()
			return s, nil
		}
		if p := s.parentOf(idx); p >= 0 {
			s.selectByID(s.nodes[p].id)
		}
	case key.Matches(msg, s.keys.Enter):
		return s, tea.Batch(intent(nodeSelectedMsg{node: n}), intent(focusMsg{pane: paneList}))
	case key.Matches(msg, s.keys.Pin):
		if n.kind == nodeMe {
			return s, nil
		}
		on := !s.pinned[n.id]
		if on {
			s.pinned[n.id] = true
		} else {
			delete(s.pinned, n.id)
		}
		s.changes = append(s.changes, pinChange{id: n.id, on: on})
		// The last pin going would leave My tasks alone in the pane, so the toggle goes with it.
		if s.pinnedOnly && s.pinCount() == 0 {
			s.pinnedOnly = false
			s.changes = append(s.changes, pinChange{})
		}
		s.rebuildKeeping()
		return s.afterMove(before, nil)
	default:
		return s, nil
	}
	s.scroll()
	return s.afterMove(before, nil)
}

// rowAt is the row of the tree drawn on body line y, none on the filter line and under the last row.
func (s sidebarModel) rowAt(y int) (int, bool) {
	i := s.offset + y
	return i, y >= 0 && y < s.rows(s.height) && i < len(s.visible)
}

// moveTo puts the cursor on a row as a key would have: the window follows and the list is told.
func (s sidebarModel) moveTo(i int) (sidebarModel, tea.Cmd) {
	before, _ := s.current()
	s.cursor = max(0, min(i, len(s.visible)-1))
	s.scroll()
	return s.afterMove(before, nil)
}

// afterMove previews the node now under the cursor in the list, the same way lazygit follows the cursor.
func (s sidebarModel) afterMove(before treeNode, cmd tea.Cmd) (sidebarModel, tea.Cmd) {
	if cur, ok := s.current(); ok && cur.id != before.id {
		return s, tea.Batch(cmd, intent(nodeSelectedMsg{node: cur}))
	}
	return s, cmd
}

// cursorToFirstMatch parks the cursor on the first row that matches the query itself, not through a descendant.
// With the query gone the row selected before stays, if it is still drawn.
func (s *sidebarModel) cursorToFirstMatch(prev string) {
	q := s.query()
	if q == "" {
		if !s.selectByID(prev) {
			s.cursor = 0
		}
		return
	}
	for vi, ni := range s.visible {
		if s.matches(s.nodes[ni], q) {
			s.cursor = vi
			return
		}
	}
	s.cursor = 0
}

// width sizes the pane from the whole tree, not from the rows on screen, so a filter or an expand does not lay the panes out again.
func (s sidebarModel) width() int {
	longest := 0
	for _, n := range s.nodes {
		if w := lipgloss.Width(displayTitle(n.title, s.hide)) + 2*n.depth + 8; w > longest {
			longest = w
		}
	}
	return min(32, max(24, longest))
}

func (s sidebarModel) View(th Theme, width, height int, focused bool) string {
	if height <= 0 {
		return ""
	}
	// offset lives on the model and is advanced by scroll().
	// This only guards against it landing past the end, for example right after the node list shrinks.
	offset := s.offset
	if last := len(s.visible) - 1; offset > last {
		offset = max(0, last)
	}
	rows := s.rows(height)
	muted := lipgloss.NewStyle().Foreground(th.Muted)
	lines := make([]string, 0, height)
	for row := 0; row < rows; row++ {
		vi := offset + row
		if vi >= len(s.visible) {
			lines = append(lines, "")
			continue
		}
		ni := s.visible[vi]
		n := s.nodes[ni]
		// My tasks carries no chevron. A project shows its status glyph instead of expand state.
		// A space or folder shows the expand/collapse chevron only when it actually has children,
		// everything else gets a blank space so titles still line up.
		var label string
		switch n.kind {
		case nodeMe:
			label = strings.Repeat("  ", n.depth) + n.title
		default:
			var marker string
			switch {
			case n.kind == nodeProject:
				marker = lipgloss.NewStyle().Foreground(th.StatusColor(store.CustomStatus{Group: n.statusGroup})).Render(th.StatusGlyph(n.statusGroup))
			case len(n.children) > 0:
				marker = th.Glyphs.Collapsed
				if s.open[ni] {
					marker = th.Glyphs.Expanded
				}
			default:
				marker = " "
			}
			lead := strings.Repeat("  ", n.depth) + marker + " "
			mark := ""
			if s.pinned[n.id] {
				mark = " " + muted.Render("*")
			}
			// The cursor prefix takes two cells in front of the label.
			label = lead + fitName(displayTitle(n.title, s.hide), width-2-lipgloss.Width(lead)-lipgloss.Width(mark)) + mark
		}
		if n.kind == nodeMe {
			count := fmt.Sprintf("%d", n.count)
			pad := width - lipgloss.Width(label) - lipgloss.Width(count) - 3
			if pad > 0 {
				label += strings.Repeat(" ", pad) + muted.Render(count)
			}
		}
		lines = append(lines, rowLine(th, label, width, vi == s.cursor, focused))
	}
	if rows < height {
		lines = append(lines, s.filter.View())
	}
	return strings.Join(lines, "\n")
}

// rowLine renders one list row and is shared by every list in the package.
// The row is cut to the width here, because Width() word wraps a longer label onto a second line,
// and every list scrolls by counting one line per row.
// A part the caller styled on its own ends in a reset, which would end the selection style with it,
// so the row style is opened again behind every reset: the part keeps its color and the highlight runs to the end.
func rowLine(th Theme, label string, width int, selected, focused bool) string {
	prefix := "  "
	if selected {
		prefix = th.Glyphs.Cursor + " "
	}
	// The label is padded to the width below, so it is stripped first, see stableWidth.
	line := ansi.Truncate(prefix+stableWidth(label), width, "...")
	style := lipgloss.NewStyle()
	if selected && focused {
		style = style.Background(th.Accent).Foreground(th.Text)
		// A part in the accent color, a Blue status or an active one without a color, would vanish on that background.
		line = swapForeground(line, fgParams(th.Accent), fgParams(th.Text))
	} else if selected {
		style = style.Foreground(th.Accent)
	}
	var b strings.Builder
	// lipgloss ends a style with the short reset, a part styled by other hands may end with the long one.
	line = strings.ReplaceAll(line, "\x1b[0m", "\x1b[m")
	for _, piece := range strings.SplitAfter(line, "\x1b[m") {
		if piece != "" {
			b.WriteString(style.Render(piece))
		}
	}
	if pad := width - ansi.StringWidth(line); pad > 0 {
		b.WriteString(style.Render(strings.Repeat(" ", pad)))
	}
	return b.String()
}

var sgrSequence = regexp.MustCompile(`\x1b\[([0-9;]*)m`)

// fgParams are the SGR parameters lipgloss writes for c as a foreground, 38;2;r;g;b, or 34 for an ANSI color.
func fgParams(c color.Color) []string {
	m := sgrSequence.FindStringSubmatch(lipgloss.NewStyle().Foreground(c).Render(" "))
	if m == nil {
		return nil
	}
	return strings.Split(m[1], ";")
}

// swapForeground writes the foreground from as to in every SGR sequence of s.
// The parameters are read color by color, the number of an ANSI color can also be a channel of an RGB one.
func swapForeground(s string, from, to []string) string {
	if from == nil || to == nil {
		return s
	}
	return sgrSequence.ReplaceAllStringFunc(s, func(seq string) string {
		params := strings.Split(seq[2:len(seq)-1], ";")
		out := make([]string, 0, len(params))
		for i := 0; i < len(params); {
			n := 1
			if p := params[i]; (p == "38" || p == "48" || p == "58") && i+1 < len(params) {
				switch params[i+1] {
				case "2":
					n = 5
				case "5":
					n = 3
				}
			}
			n = min(n, len(params)-i)
			if slices.Equal(params[i:i+n], from) {
				out = append(out, to...)
			} else {
				out = append(out, params[i:i+n]...)
			}
			i += n
		}
		return "\x1b[" + strings.Join(out, ";") + "m"
	})
}

// fitName cuts a name that does not fit to its start, three dots and its end.
// The end gets a third of the room and the start the rest, so the dots sit in one column for every cut row of a depth,
// and siblings that differ only at the end still tell apart.
// Both pieces are cut by cell, a wide character is dropped rather than split.
func fitName(name string, width int) string {
	total := ansi.StringWidth(name)
	if total <= width {
		return name
	}
	if width < 7 {
		return ansi.Truncate(name, width, "...")
	}
	room := width - 3
	tail := room / 3
	return ansi.Truncate(name, room-tail, "") + "..." + ansi.Cut(name, total-tail, total)
}
