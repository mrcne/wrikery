package ui

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mrcne/wrikery/internal/config"
)

func sampleNodes() []treeNode {
	return []treeNode{
		{id: "me", title: "My tasks", kind: nodeMe, count: 12},
		{id: "S1", title: "Platform", kind: nodeSpace, children: []int{2, 3}, expanded: true},
		{id: "P1", title: "API", kind: nodeProject, depth: 1, statusGroup: "Active"},
		{id: "F1", title: "Infra", kind: nodeFolder, depth: 1, children: []int{4}},
		{id: "F2", title: "On-call", kind: nodeFolder, depth: 2},
		{id: "S2", title: "Mobile", kind: nodeSpace, children: []int{6}},
		{id: "P2", title: "Android app", kind: nodeProject, depth: 1, statusGroup: "Active"},
		{id: "F9", title: "Archive", kind: nodeFolder},
	}
}

func TestSidebarVisibleFollowsExpansion(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(sampleNodes(), nil)
	ids := func() []string {
		var out []string
		for _, i := range s.visible {
			out = append(out, s.nodes[i].id)
		}
		return out
	}
	if got := ids(); !reflect.DeepEqual(got, []string{"me", "S1", "P1", "F1", "S2", "F9"}) {
		t.Fatalf("visible = %v", got)
	}
	s.cursor = 3 // Infra
	s, _ = s.Update(keyRunes("l"))
	if got := ids(); !reflect.DeepEqual(got, []string{"me", "S1", "P1", "F1", "F2", "S2", "F9"}) {
		t.Errorf("after expand = %v", got)
	}
	s.cursor = 4 // On-call, a leaf
	s, _ = s.Update(keyRunes("h"))
	if n, _ := s.current(); n.id != "F1" {
		t.Errorf("h on a leaf should jump to the parent, cursor on %s", n.id)
	}
}

func TestSidebarSetNodesKeepsSelectionByID(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(sampleNodes(), nil)
	s.cursor = 2 // API
	nodes := sampleNodes()
	nodes = append(nodes[:1], append([]treeNode{{id: "S0", title: "Aaa", kind: nodeSpace}}, nodes[1:]...)...)
	// indexes shifted by one for every child reference
	for i := range nodes {
		for j := range nodes[i].children {
			nodes[i].children[j]++
		}
	}
	s.setTree(nodes, nil)
	if n, _ := s.current(); n.id != "P1" {
		t.Errorf("selection moved to %s", n.id)
	}
}

func TestSidebarCrumbJoinsAncestorTitles(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(sampleNodes(), nil)
	if got := s.crumb(s.nodes[4]); got != "Platform / Infra / On-call" {
		t.Errorf("crumb = %q, want %q", got, "Platform / Infra / On-call")
	}
	if got := s.crumb(s.nodes[1]); got != "Platform" {
		t.Errorf("crumb of a root = %q, want %q", got, "Platform")
	}
}

func flatNodes(n int) []treeNode {
	nodes := make([]treeNode, n)
	for i := range nodes {
		nodes[i] = treeNode{id: fmt.Sprintf("n%d", i), title: fmt.Sprintf("Node %d", i), kind: nodeFolder}
	}
	return nodes
}

func TestSidebarScrollsToKeepTheCursorVisible(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.height = 5
	s.setTree(flatNodes(12), nil)
	for range 8 {
		s, _ = s.Update(keyRunes("j"))
	}
	if s.offset != 4 {
		t.Fatalf("offset after 8 down = %d, want 4", s.offset)
	}
	cur, _ := s.current()
	if out := s.View(NewTheme(config.UIConfig{Theme: "dark", ASCII: true}), 28, 5, true); !strings.Contains(out, cur.title) {
		t.Errorf("view lacks the cursor row %q:\n%s", cur.title, out)
	}
	for range 6 {
		s, _ = s.Update(keyRunes("k"))
	}
	if s.offset != 2 {
		t.Errorf("offset after 6 up = %d, want 2", s.offset)
	}
}

func TestSidebarViewMarksCursorAndGlyphs(t *testing.T) {
	th := NewTheme(config.UIConfig{Theme: "dark", ASCII: true})
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(sampleNodes(), nil)
	out := ansi.Strip(s.View(th, 28, 10, true))
	for _, want := range []string{"> My tasks", "12", "v Platform", "  o API", "> Infra", "> Mobile", "    Archive"} {
		if !strings.Contains(out, want) {
			t.Errorf("view lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "> Archive") {
		t.Errorf("Archive has no children, it should not draw a chevron:\n%s", out)
	}
}

// Twelve folders in a pane of eight rows, two names wider than the pane and one of them in view.
// A wrapped name used to take two lines, so the pane overflowed and the box cut the cursor row off the bottom.
func TestSidebarDrawsOneLinePerNodeWhenNamesAreLong(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.height = 8
	nodes := flatNodes(12)
	nodes[3].title = "A folder with a name far too long for the sidebar pane"
	nodes[10].title = "Another folder with a name far too long for the pane"
	s.setTree(nodes, nil)
	for range 11 {
		s, _ = s.Update(keyRunes("j"))
	}
	out := s.View(NewTheme(config.UIConfig{Theme: "dark", ASCII: true}), 28, 8, true)
	if got := strings.Count(out, "\n") + 1; got != 8 {
		t.Errorf("view has %d lines, want 8:\n%s", got, out)
	}
	if !strings.Contains(out, "Node 11") {
		t.Errorf("view lacks the cursor row:\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if w := lipgloss.Width(line); w > 28 {
			t.Errorf("line is %d cells wide, want at most 28: %q", w, line)
		}
	}
}

func TestSidebarCutsLongNamesInTheMiddle(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	nodes := flatNodes(2)
	nodes[1].title = "Backend: Kafka processing pipeline"
	s.setTree(nodes, nil)
	out := s.View(NewTheme(config.UIConfig{Theme: "dark", ASCII: true}), 24, 2, true)
	// prefix 2, marker 2, 20 cells for the name: 17 of text, 12 at the start and 5 at the end.
	if !strings.Contains(out, "Backend: Kaf...eline") {
		t.Errorf("view lacks the middle cut name:\n%s", out)
	}
}

func TestSidebarHidesConfiguredPrefixes(t *testing.T) {
	s := newSidebar(defaultKeyMap(), []string{"(MX)"})
	nodes := flatNodes(2)
	nodes[1].title = "(MX) Backend"
	s.setTree(nodes, nil)
	out := s.View(NewTheme(config.UIConfig{Theme: "dark", ASCII: true}), 24, 2, true)
	if strings.Contains(out, "(MX)") || !strings.Contains(out, " Backend") {
		t.Errorf("view should drop the configured prefix:\n%s", out)
	}
	// The filter matches what the row shows, so the hidden prefix finds nothing.
	s = typeKeys(s, "/mx")
	if got := visibleIDs(s); len(got) != 0 {
		t.Errorf("mx matched %v through a hidden prefix", got)
	}
}

func TestFitName(t *testing.T) {
	cases := []struct {
		name  string
		width int
		want  string
	}{
		{"Platform", 22, "Platform"},
		{"Exactly twenty-two ch.", 22, "Exactly twenty-two ch."},
		{"Backend: Kafka processing pipeline", 22, "Backend: Kafk...peline"},
		{"Backend: Kafka processing pipeline", 6, "Bac..."},
		// Wide characters are cut by cell, never through the middle of one.
		{"\u65e5\u672c\u8a9e\u306e\u9577\u3044\u30d5\u30a9\u30eb\u30c0\u540d", 11, "\u65e5\u672c\u8a9e...\u540d"},
	}
	for _, c := range cases {
		if got := fitName(c.name, c.width); got != c.want {
			t.Errorf("fitName(%q, %d) = %q, want %q", c.name, c.width, got, c.want)
		}
		if w := lipgloss.Width(fitName(c.name, c.width)); w > c.width {
			t.Errorf("fitName(%q, %d) is %d cells wide", c.name, c.width, w)
		}
	}
}

func TestRowLineKeepsOneLineAndOneStyle(t *testing.T) {
	th := NewTheme(config.UIConfig{Theme: "dark", ASCII: true})
	long := strings.Repeat("word ", 12)
	if out := rowLine(th, long, 20, false, false); strings.Contains(out, "\n") || lipgloss.Width(out) != 20 {
		t.Errorf("a long label should be cut to one line of 20 cells, got %d cells:\n%s", lipgloss.Width(out), out)
	}
	// A part the caller styled on its own ends in a reset, which would end the selection background mid row.
	// The row style is opened again behind it, so the part keeps its color and the background runs to the end.
	// The long reset and the short one, which is what lipgloss writes.
	for _, reset := range []string{"\x1b[0m", "\x1b[m"} {
		styled := "\x1b[31mo" + reset + " API"
		if out := rowLine(th, styled, 20, false, true); !strings.Contains(out, "\x1b[31m") {
			t.Errorf("an unselected row keeps the styling of its parts:\n%q", out)
		}
		out := rowLine(th, styled, 20, true, true)
		if !strings.Contains(out, "\x1b[31m") {
			t.Errorf("a selected row keeps the styling of its parts:\n%q", out)
		}
		_, after, _ := strings.Cut(out, "\x1b[31mo\x1b[m")
		if !strings.Contains(after, "48;2;") {
			t.Errorf("the background should be set again after the part's reset:\n%q", out)
		}
	}
}

// A Blue status and an active one without a color are drawn in the accent color, which the selection has as background.
func TestRowLineDrawsAnAccentPartInTheTextColorOnTheSelection(t *testing.T) {
	const text = "38;2;230;230;230" // the dark theme's text color
	th := NewTheme(config.UIConfig{Theme: "dark", ASCII: true})
	accent := lipgloss.NewStyle().Foreground(th.Accent)
	label := accent.Render("o") + " " + accent.Bold(true).Render("B") + " \x1b[38;2;247;118;142mr\x1b[m end"

	out := rowLine(th, label, 30, true, true)
	for _, want := range []string{"\x1b[" + text + "mo", "\x1b[1;" + text + "mB", "\x1b[38;2;247;118;142mr"} {
		if !strings.Contains(out, want) {
			t.Errorf("the selected row lacks %q:\n%q", want, out)
		}
	}
	// Without the background the accent is readable, so the part keeps it.
	for _, focused := range []bool{false, true} {
		if out := rowLine(th, label, 30, !focused, focused); !strings.Contains(out, "\x1b[38;2;122;162;247mo") {
			t.Errorf("selected %v focused %v lost the accent of the part:\n%q", !focused, focused, out)
		}
	}

	// An accent named in the config is an ANSI color, written as one number, and the same number in an RGB color is no color of its own.
	th = NewTheme(config.UIConfig{Theme: "dark", ASCII: true, Accent: "blue"})
	label = lipgloss.NewStyle().Foreground(th.Accent).Render("o") + " " + lipgloss.NewStyle().Foreground(lipgloss.Color("#223344")).Render("d")
	out = rowLine(th, label, 30, true, true)
	for _, want := range []string{"\x1b[" + text + "mo", "\x1b[38;2;34;51;68md"} {
		if !strings.Contains(out, want) {
			t.Errorf("with the accent blue the selected row lacks %q:\n%q", want, out)
		}
	}
}

func typeKeys(s sidebarModel, keys string) sidebarModel {
	for _, r := range keys {
		s, _ = s.Update(keyRunes(string(r)))
	}
	return s
}

func visibleIDs(s sidebarModel) []string {
	var out []string
	for _, i := range s.visible {
		out = append(out, s.nodes[i].id)
	}
	return out
}

// Infra is collapsed and hides On-call. The query opens the path to the match, parks the cursor on the match
// and not on its ancestors, and esc puts the tree back with the match still selected.
func TestSidebarFilterShowsMatchesWithTheirAncestors(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(sampleNodes(), nil)
	s = typeKeys(s, "/on")
	if got := visibleIDs(s); !reflect.DeepEqual(got, []string{"S1", "F1", "F2"}) {
		t.Fatalf("visible under the query = %v", got)
	}
	if n, _ := s.current(); n.id != "F2" {
		t.Errorf("cursor on %s, want the match F2", n.id)
	}
	s, _ = s.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if got := visibleIDs(s); !reflect.DeepEqual(got, []string{"me", "S1", "P1", "F1", "F2", "S2", "F9"}) {
		t.Errorf("visible after esc = %v, want the whole tree with Infra opened", got)
	}
	if n, _ := s.current(); n.id != "F2" || s.filtering || s.filter.Value() != "" {
		t.Errorf("after esc the cursor is on %s with filtering=%v value=%q", n.id, s.filtering, s.filter.Value())
	}
}

func TestSidebarFilterEnterKeepsTheQuery(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(sampleNodes(), nil)
	s = typeKeys(s, "/ap")
	s, _ = s.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	// API and Android app, each under its space, Mobile opened by the query.
	if got := visibleIDs(s); !reflect.DeepEqual(got, []string{"S1", "P1", "S2", "P2"}) {
		t.Fatalf("visible after enter = %v", got)
	}
	if s.filtering {
		t.Fatal("enter should leave the input")
	}
	s = typeKeys(s, "G")
	if n, _ := s.current(); n.id != "P2" {
		t.Errorf("G after enter lands on %s, want P2: the keys move again", n.id)
	}
	out := ansi.Strip(s.View(NewTheme(config.UIConfig{Theme: "dark", ASCII: true}), 28, 4, true))
	if lines := strings.Split(out, "\n"); len(lines) != 4 || !strings.Contains(lines[3], "/ap") {
		t.Errorf("the query should stay on the last line:\n%s", out)
	}
}

func TestSidebarRevealExpandsCollapsedAncestors(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(sampleNodes(), nil)
	if !s.reveal("F2") {
		t.Fatal("reveal returned false for a node in the tree")
	}
	if n, _ := s.current(); n.id != "F2" || !s.nodes[3].expanded {
		t.Errorf("after reveal the cursor is on %s and Infra expanded=%v", n.id, s.nodes[3].expanded)
	}
	if s.reveal("nope") {
		t.Error("reveal returned true for an unknown id")
	}
}

func TestSidebarPinsNarrowTheTree(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(sampleNodes(), nil)
	s.cursor = 2 // API
	s, _ = s.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if got := s.takeChanges(); !reflect.DeepEqual(got, []pinChange{{id: "P1", on: true}}) {
		t.Fatalf("changes after pinning API = %+v", got)
	}
	s.cursor = 3 // Infra, collapsed
	s, _ = s.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	s, _ = s.Update(keyRunes("P"))
	if got := visibleIDs(s); !reflect.DeepEqual(got, []string{"me", "S1", "P1", "F1"}) {
		t.Fatalf("pinned only = %v", got)
	}
	if got := s.takeChanges(); !reflect.DeepEqual(got, []pinChange{{id: "F1", on: true}, {on: true}}) {
		t.Errorf("changes after pinning Infra and the toggle = %+v", got)
	}
	if got := s.takeChanges(); len(got) != 0 {
		t.Errorf("changes are handed over once, got %+v again", got)
	}
	// What sits under a pinned node follows the expand state as usual.
	s = typeKeys(s, "l")
	if got := visibleIDs(s); !reflect.DeepEqual(got, []string{"me", "S1", "P1", "F1", "F2"}) {
		t.Errorf("pinned only with Infra expanded = %v", got)
	}
	// The filter narrows the pinned tree, Mobile is outside it.
	s = typeKeys(s, "/mob")
	if got := visibleIDs(s); len(got) != 0 {
		t.Errorf("mob in pinned only = %v, want nothing", got)
	}
	s, _ = s.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	out := ansi.Strip(s.View(NewTheme(config.UIConfig{Theme: "dark", ASCII: true}), 28, 6, true))
	if !strings.Contains(out, "API *") || !strings.Contains(out, "Infra *") || strings.Contains(out, "Platform *") {
		t.Errorf("pinned rows carry the mark:\n%s", out)
	}
	// Space on a pinned row unpins it, the row leaves the pinned tree and the cursor goes to its parent, not to the top.
	s.selectByID("P1")
	s, _ = s.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if got := visibleIDs(s); !reflect.DeepEqual(got, []string{"me", "S1", "F1", "F2"}) {
		t.Errorf("after unpinning API = %v", got)
	}
	if n, _ := s.current(); n.id != "S1" {
		t.Errorf("after unpinning API the cursor is on %s, want its parent S1", n.id)
	}
	// Unpinning the last pin turns the toggle off, or My tasks would sit alone in the pane.
	s.selectByID("F1")
	s, _ = s.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if s.pinnedOnly || len(visibleIDs(s)) != 7 {
		t.Errorf("after the last unpin pinnedOnly=%v visible=%v", s.pinnedOnly, visibleIDs(s))
	}
	if got := s.takeChanges(); !reflect.DeepEqual(got, []pinChange{{id: "P1"}, {id: "F1"}, {}}) {
		t.Errorf("changes after the two unpins = %+v", got)
	}
}

func TestSidebarPinnedOnlyWithNothingPinnedSaysSo(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(sampleNodes(), nil)
	s, cmd := s.Update(keyRunes("P"))
	if s.pinnedOnly || cmd == nil {
		t.Fatalf("pinnedOnly=%v cmd=%v, want the toggle refused with a toast", s.pinnedOnly, cmd)
	}
	if _, ok := cmd().(toastMsg); !ok {
		t.Errorf("message = %#v, want a toast", cmd())
	}
	// My tasks cannot be pinned, it is not a folder.
	s, cmd = s.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if cmd != nil || len(s.pinned) != 0 || len(s.takeChanges()) != 0 {
		t.Errorf("space on My tasks pinned %v", s.pinned)
	}
}

// A pin whose folder left the followed tree is not a pin the pane can show, so it counts for nothing:
// the toggle stays off and P says there is nothing pinned, instead of a Pinned pane holding My tasks alone.
func TestSidebarIgnoresPinsOutsideTheTree(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(sampleNodes(), &pinState{ids: []string{"GONE"}, only: true})
	if s.pinnedOnly || len(visibleIDs(s)) != 6 {
		t.Fatalf("pinnedOnly=%v visible=%v with a pin outside the tree", s.pinnedOnly, visibleIDs(s))
	}
	s, cmd := s.Update(keyRunes("P"))
	if s.pinnedOnly || cmd == nil {
		t.Errorf("P with only a stale pin: pinnedOnly=%v cmd=%v, want the toast", s.pinnedOnly, cmd)
	}
}

// Expansion lives in memory, so after a restart every pin below the first level sits behind a collapsed parent.
// The pinned view opens the way to its pins the way a query opens the way to its matches.
func TestSidebarPinnedOnlyOpensTheWayToAPin(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(sampleNodes(), &pinState{ids: []string{"F2"}, only: true})
	if got := visibleIDs(s); !reflect.DeepEqual(got, []string{"me", "S1", "F1", "F2"}) {
		t.Fatalf("pinned only with On-call pinned = %v", got)
	}
	out := s.View(NewTheme(config.UIConfig{Theme: "dark", ASCII: true}), 28, 6, true)
	if !strings.Contains(out, "v Infra") {
		t.Errorf("Infra draws its children, so it should show the expanded chevron:\n%s", out)
	}
}

// The tree was scrolled down, the query leaves three rows for the three lines above the input,
// and the window has to come back up or the ancestors are above it.
func TestSidebarFilterKeepsTheAncestorsInView(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setSize(28, 4)
	s.setTree(sampleNodes(), nil)
	s = typeKeys(s, "G/on")
	if s.offset != 0 {
		t.Errorf("offset = %d, want 0 so Platform stays in view", s.offset)
	}
	out := ansi.Strip(s.View(NewTheme(config.UIConfig{Theme: "dark", ASCII: true}), 28, 4, true))
	if !strings.Contains(out, "Platform") || !strings.Contains(out, "v Infra") {
		t.Errorf("view under the query:\n%s", out)
	}
	if lines := strings.Split(out, "\n"); !strings.HasPrefix(lines[len(lines)-1], "/on") {
		t.Errorf("the input uses the / prompt of the task list, got %q", lines[len(lines)-1])
	}
}

func TestSidebarRevealOfAnUnknownIDChangesNothing(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(sampleNodes(), nil)
	s = typeKeys(s, "/ap")
	s, _ = s.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	s.selectByID("P1")
	if s.reveal("ZZZ") {
		t.Fatal("reveal of an unknown id returned true")
	}
	if n, _ := s.current(); n.id != "P1" || s.filter.Value() != "ap" {
		t.Errorf("after a failed reveal the cursor is on %s with query %q, want P1 and ap", n.id, s.filter.Value())
	}
}

func TestSidebarEscWithNoMatchGoesBackToTheNodeBefore(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(sampleNodes(), nil)
	s.selectByID("P1")
	s = typeKeys(s, "/zzz")
	if _, ok := s.current(); ok {
		t.Fatal("zzz should match nothing")
	}
	s, _ = s.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if n, _ := s.current(); n.id != "P1" {
		t.Errorf("after esc the cursor is on %s, want P1", n.id)
	}
}

func TestSidebarFilterInputScrollsALongQuery(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setSize(16, 4)
	s.setTree(sampleNodes(), nil)
	s = typeKeys(s, "/abcdefghijklmnopqrstuvwxyz")
	out := s.View(NewTheme(config.UIConfig{Theme: "dark", ASCII: true}), 16, 4, true)
	lines := strings.Split(out, "\n")
	last := lines[len(lines)-1]
	if lipgloss.Width(last) > 16 || !strings.Contains(last, "xyz") {
		t.Errorf("the input line is %d cells and reads %q, want at most 16 with the end of the query", lipgloss.Width(last), last)
	}
}

// P on a row outside the pins keeps the cursor near where it was, on a drawn ancestor or at the same height, not on My tasks.
func TestSidebarPinnedOnlyKeepsTheCursorNearby(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(sampleNodes(), &pinState{ids: []string{"P1"}})
	s.selectByID("F1") // Infra, under Platform which leads to the pin
	s, _ = s.Update(keyRunes("P"))
	if n, _ := s.current(); n.id != "S1" {
		t.Errorf("P with the cursor on Infra lands on %s, want its parent S1", n.id)
	}
	s, _ = s.Update(keyRunes("P"))
	s.selectByID("F9") // Archive, a root with no pinned relative
	s, _ = s.Update(keyRunes("P"))
	if n, _ := s.current(); n.id != "P1" {
		t.Errorf("P with the cursor on Archive lands on %s, want the last row P1", n.id)
	}
}

func TestSidebarRevealKeepsAFilterTheNodeMatches(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(sampleNodes(), nil)
	s = typeKeys(s, "/ap")
	s, _ = s.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !s.reveal("P2") || s.filter.Value() != "ap" {
		t.Errorf("reveal of a match should keep the query, got %q", s.filter.Value())
	}
	if n, _ := s.current(); n.id != "P2" {
		t.Errorf("cursor on %s, want P2", n.id)
	}
	if !s.reveal("F2") || s.filter.Value() != "" {
		t.Errorf("reveal of a node the query hides should clear it, got %q", s.filter.Value())
	}
	if n, _ := s.current(); n.id != "F2" {
		t.Errorf("cursor on %s, want F2", n.id)
	}
}

func TestSidebarWidthIgnoresTheFilterAndHiddenPrefixes(t *testing.T) {
	s := newSidebar(defaultKeyMap(), []string{"(MX)"})
	nodes := sampleNodes()
	nodes[4].title = "(MX) On-call rota for the platform team" // under collapsed Infra
	s.setTree(nodes, nil)
	// Without the prefix the name is 35 cells, with depth 2 and the chrome that is over the cap, so the cap applies.
	if w := s.width(); w != 32 {
		t.Fatalf("width = %d, want the cap of 32 from the collapsed long name", w)
	}
	s = typeKeys(s, "/zzz")
	if w := s.width(); w != 32 {
		t.Errorf("width under a query matching nothing = %d, want 32 still", w)
	}
	nodes[4].title = "(MX) On-call"
	s.setTree(nodes, nil)
	if w := s.width(); w != 24 {
		t.Errorf("width = %d, want 24: the hidden prefix does not count", w)
	}
}

func TestSidebarRevealLeavesPinnedOnlyForANodeOutsideIt(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(sampleNodes(), nil)
	s.setTree(s.nodes, &pinState{ids: []string{"P1"}, only: true})
	if got := visibleIDs(s); !reflect.DeepEqual(got, []string{"me", "S1", "P1"}) {
		t.Fatalf("pinned only from the store = %v", got)
	}
	if !s.reveal("P2") || s.pinnedOnly {
		t.Errorf("reveal of Android app: pinnedOnly=%v", s.pinnedOnly)
	}
	if n, _ := s.current(); n.id != "P2" {
		t.Errorf("cursor on %s, want P2", n.id)
	}
}

func TestSidebarHalfPageMovesHalfTheVisibleRows(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setSize(28, 8)
	s.setTree(flatNodes(20), nil)
	s, _ = s.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	if s.cursor != 4 {
		t.Fatalf("ctrl+d from the top lands on %d, want 4 with eight rows in view", s.cursor)
	}
	s, _ = s.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	s, _ = s.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	if s.cursor != 4 {
		t.Errorf("pgdown then ctrl+u lands on %d, want 4", s.cursor)
	}
	s = typeKeys(s, "G")
	s, _ = s.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	if s.cursor != 19 {
		t.Errorf("ctrl+d on the last row stays at 19, got %d", s.cursor)
	}
}

// A typed emoji usually carries its variation selector, which the drawn title no longer has.
func TestSidebarFilterMatchesATypedEmojiWithItsSelector(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	nodes := sampleNodes()
	nodes[7].title = "\u26a0\ufe0f Risks"
	s.setTree(nodes, nil)
	s = typeKeys(s, "/\u26a0\ufe0f")
	if got := visibleIDs(s); !reflect.DeepEqual(got, []string{"F9"}) {
		t.Errorf("visible under the query = %v, want F9", got)
	}
}

// When the selected node leaves with its space, the cursor must not keep its index and land on a folder of another space.
func TestTreeReplacementFallsBackToMyTasksWhenTheSpaceIsGone(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(sampleNodes(), nil)
	if !s.selectByID("P1") {
		t.Fatal("API should be visible under the expanded Platform")
	}
	s.setTree([]treeNode{
		{id: "me", title: "My tasks", kind: nodeMe, count: 12},
		{id: "S2", title: "Mobile", kind: nodeSpace, children: []int{2}, expanded: true},
		{id: "P2", title: "Android app", kind: nodeProject, depth: 1, statusGroup: "Active"},
		{id: "F9", title: "Archive", kind: nodeFolder},
	}, nil)
	if n, _ := s.current(); n.id != "me" {
		t.Errorf("cursor on %s after Platform left, want My tasks", n.id)
	}
}

// A pane that comes back shorter than it left, or a terminal that shrank, keeps the cursor row on screen.
func TestSidebarSetSizeKeepsTheCursorOnScreen(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(sampleNodes(), nil)
	s.setSize(20, 40)
	ids := visibleIDs(s)
	s.selectByID(ids[len(ids)-1])
	s.setSize(20, 3)
	if rows := s.rows(s.height); s.cursor < s.offset || s.cursor >= s.offset+rows {
		t.Errorf("cursor %d is outside the window at offset %d with %d rows", s.cursor, s.offset, rows)
	}
}

// A folder can be moved under another parent on Wrike between two syncs.
// The reload finds the selected folder under a collapsed parent and opens the way to it,
// a fallback to the parent would reload the list and the pane under the user.
func TestTreeReplacementOpensTheWayToTheSelectedNode(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(sampleNodes(), nil)
	if !s.selectByID("P1") {
		t.Fatal("API should be visible under the expanded Platform")
	}
	// API moved under Infra, which is collapsed.
	s.setTree([]treeNode{
		{id: "me", title: "My tasks", kind: nodeMe, count: 12},
		{id: "S1", title: "Platform", kind: nodeSpace, children: []int{2}, expanded: true},
		{id: "F1", title: "Infra", kind: nodeFolder, depth: 1, children: []int{3, 4}},
		{id: "P1", title: "API", kind: nodeProject, depth: 2, statusGroup: "Active"},
		{id: "F2", title: "On-call", kind: nodeFolder, depth: 2},
		{id: "S2", title: "Mobile", kind: nodeSpace, children: []int{6}},
		{id: "P2", title: "Android app", kind: nodeProject, depth: 1, statusGroup: "Active"},
		{id: "F9", title: "Archive", kind: nodeFolder},
	}, nil)
	if n, _ := s.current(); n.id != "P1" {
		t.Errorf("cursor on %s after API moved under the collapsed Infra, want API", n.id)
	}
	if got := visibleIDs(s); !reflect.DeepEqual(got, []string{"me", "S1", "F1", "P1", "F2", "S2", "F9"}) {
		t.Errorf("visible = %v, want Infra opened", got)
	}
}

// A folder with two parents is a node under each. The one opened before a reload is the one open after it,
// not whichever node of the id comes last in the tree.
func TestTreeReplacementKeepsTheOpenedRowOfAFolderWithTwoParents(t *testing.T) {
	twoParents := func() []treeNode {
		return []treeNode{
			{id: "me", title: "My tasks", kind: nodeMe},
			{id: "S1", title: "Platform", kind: nodeSpace, children: []int{2, 4}, expanded: true},
			{id: "F1", title: "Infra", kind: nodeFolder, depth: 1, children: []int{3}},
			{id: "F2", title: "On-call", kind: nodeFolder, depth: 2},
			{id: "F3", title: "Shared", kind: nodeFolder, depth: 1, children: []int{5}},
			{id: "F1", title: "Infra", kind: nodeFolder, depth: 2, children: []int{6}},
			{id: "F2", title: "On-call", kind: nodeFolder, depth: 3},
		}
	}
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(twoParents(), nil)
	s.selectByID("F1")
	s, _ = s.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	if got := visibleIDs(s); !reflect.DeepEqual(got, []string{"me", "S1", "F1", "F2", "F3"}) {
		t.Fatalf("visible after opening Infra under Platform = %v", got)
	}
	s.setTree(twoParents(), nil)
	if got := visibleIDs(s); !reflect.DeepEqual(got, []string{"me", "S1", "F1", "F2", "F3"}) {
		t.Errorf("visible after the reload = %v, want the same rows", got)
	}
	if n, _ := s.current(); n.id != "F1" || s.visible[s.cursor] != 2 {
		t.Errorf("cursor on %s at node %d, want Infra under Platform", n.id, s.visible[s.cursor])
	}
}

// twoOnCallNodes is Platform with On-call under both Infra and Shared, Platform open and the two folders collapsed.
func twoOnCallNodes() []treeNode {
	return []treeNode{
		{id: "me", title: "My tasks", kind: nodeMe},
		{id: "S1", title: "Platform", kind: nodeSpace, children: []int{2, 4}, expanded: true},
		{id: "F1", title: "Infra", kind: nodeFolder, depth: 1, children: []int{3}},
		{id: "F2", title: "On-call", kind: nodeFolder, depth: 2},
		{id: "F3", title: "Shared", kind: nodeFolder, depth: 1, children: []int{5}},
		{id: "F2", title: "On-call", kind: nodeFolder, depth: 2},
	}
}

// The pinned view hides the row the cursor was on, under Infra, but still draws On-call under the pinned Shared.
// The cursor goes to that row, the same folder, and not to Platform, whose list is the whole space.
func TestPinnedViewKeepsTheCursorOnTheOtherRowOfAFolder(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(twoOnCallNodes(), &pinState{ids: []string{"F3"}})
	s.selectByID("F3")
	s, _ = s.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	s.selectByID("F1")
	s, _ = s.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	s.selectByID("F2")
	if s.visible[s.cursor] != 3 {
		t.Fatalf("cursor on node %d, want On-call under Infra", s.visible[s.cursor])
	}
	s, _ = s.Update(typed("P"))
	if n, _ := s.current(); n.id != "F2" || s.visible[s.cursor] != 5 {
		t.Errorf("cursor on %s at node %d, want On-call under Shared", n.id, s.visible[s.cursor])
	}
}

// A reload opens the parents of the selected node only when that puts the node back on screen.
// A node the pinned view hides stays hidden, and its parents stay as they were, the user never opened them.
func TestReselectLeavesTheParentsOfAHiddenNodeClosed(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree([]treeNode{
		{id: "me", title: "My tasks", kind: nodeMe},
		{id: "S1", title: "Platform", kind: nodeSpace, children: []int{2, 4}},
		{id: "F1", title: "Infra", kind: nodeFolder, depth: 1, children: []int{3}},
		{id: "F2", title: "On-call", kind: nodeFolder, depth: 2},
		{id: "F3", title: "Shared", kind: nodeFolder, depth: 1, children: []int{5}},
		{id: "F2", title: "On-call", kind: nodeFolder, depth: 2},
		{id: "S2", title: "Mobile", kind: nodeSpace},
	}, &pinState{ids: []string{"F2", "S2"}, only: true})
	s.selectByID("F2")
	// Unpinning On-call takes Platform and everything under it out of the view, Mobile stays as the one pin.
	s, _ = s.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if got := visibleIDs(s); !reflect.DeepEqual(got, []string{"me", "S2"}) {
		t.Fatalf("visible after the unpin = %v, want My tasks and Mobile", got)
	}
	s, _ = s.Update(typed("P"))
	if got := visibleIDs(s); !reflect.DeepEqual(got, []string{"me", "S1", "S2"}) {
		t.Errorf("visible with the pinned view off = %v, want Platform still collapsed", got)
	}
}

// A folder moved under another parent on Wrike has a new path of ids, so do the folders under it.
// It stays open when it was open before, there is only one folder of that id to take the state from.
func TestTreeReplacementKeepsAMovedFolderOpen(t *testing.T) {
	s := newSidebar(defaultKeyMap(), nil)
	s.setTree(twoOnCallNodes(), nil)
	s.selectByID("F3")
	s, _ = s.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	s.selectByID("F1")
	s, _ = s.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	// Infra moved under Shared, with On-call still under it.
	s.setTree([]treeNode{
		{id: "me", title: "My tasks", kind: nodeMe},
		{id: "S1", title: "Platform", kind: nodeSpace, children: []int{2}, expanded: true},
		{id: "F3", title: "Shared", kind: nodeFolder, depth: 1, children: []int{3, 5}},
		{id: "F1", title: "Infra", kind: nodeFolder, depth: 2, children: []int{4}},
		{id: "F2", title: "On-call", kind: nodeFolder, depth: 3},
		{id: "F2", title: "On-call", kind: nodeFolder, depth: 2},
	}, nil)
	if got := visibleIDs(s); !reflect.DeepEqual(got, []string{"me", "S1", "F3", "F1", "F2", "F2"}) {
		t.Errorf("visible after the move = %v, want Infra open under Shared", got)
	}
	if n, _ := s.current(); n.id != "F1" {
		t.Errorf("cursor on %s, want Infra", n.id)
	}
}
