package ui

import (
	"strings"
	"testing"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
)

func TestDefaultKeyMapGroupsCoverExpectedActions(t *testing.T) {
	k := defaultKeyMap()
	if len(k.global()) == 0 || len(k.list()) == 0 || len(k.task()) == 0 || len(k.timesheet()) == 0 || len(k.changes()) == 0 {
		t.Fatal("a key map group came back empty")
	}
	if h := k.Quit.Help(); h.Key != "q" || h.Desc != "quit" {
		t.Errorf("quit help = %+v, want q/quit", h)
	}
	if !k.Down.Enabled() {
		t.Error("down binding should be enabled by default")
	}
}

func TestDefaultKeyMapMatchesTheKeysItAdvertises(t *testing.T) {
	k := defaultKeyMap()
	for _, tc := range []struct {
		name string
		msg  tea.KeyPressMsg
		want key.Binding
	}{
		{"q quits", keyRunes("q"), k.Quit},
		{"ctrl+c quits", tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}, k.Quit},
		{"? opens help", keyRunes("?"), k.Help},
	} {
		if !key.Matches(tc.msg, tc.want) {
			t.Errorf("%s: %v did not match", tc.name, tc.msg)
		}
	}
}

func TestKeyGroupsFollowTheOverlay(t *testing.T) {
	groups := KeyGroups()
	want := []string{"Everywhere", "The list", "The task", "The board", "The timesheet", "The changes screen", "The inbox", "The settings screen"}
	if len(groups) != len(want) {
		t.Fatalf("%d groups, want %d", len(groups), len(want))
	}
	has := func(g KeyGroup, key string) bool {
		for _, b := range g.Keys {
			if b.Help().Key == key {
				return true
			}
		}
		return false
	}
	for i, g := range groups {
		if g.Title != want[i] {
			t.Errorf("group %d is %q, want %q", i, g.Title, want[i])
		}
		if len(g.Keys) == 0 {
			t.Errorf("%s has no keys", g.Title)
		}
		for _, b := range g.Keys {
			if h := b.Help(); strings.TrimSpace(h.Key) == "" || strings.TrimSpace(h.Desc) == "" {
				t.Errorf("%s has a binding without help text: %+v", g.Title, h)
			}
		}
	}
	if !has(groups[0], "?") || !has(groups[0], "q") {
		t.Errorf("Everywhere lacks ? or q: %+v", groups[0])
	}
	if !has(groups[2], ".") {
		t.Errorf("The task lacks .: %+v", groups[2])
	}
	if !has(groups[5], "r") || !has(groups[5], "x") {
		t.Errorf("the changes screen lacks r or x: %+v", groups[5])
	}
	if !has(groups[0], "@") || !has(groups[6], "enter") {
		t.Errorf("the inbox key is missing from Everywhere or enter from the inbox: %+v, %+v", groups[0], groups[6])
	}
}

// bubbletea asks every terminal for the Kitty keyboard protocol and for modifyOtherKeys.
// kitty, ghostty, wezterm and xterm then report ctrl+i, ctrl+m, shift+enter and ctrl+[ as keys of their own.
// Other terminals send tab, enter and esc for them, and the keys must keep doing what those do.
func TestKeysANewerTerminalTellsApartWorkAsBefore(t *testing.T) {
	ctrl := func(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Mod: tea.ModCtrl} }
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}

	m := demoModel(t)
	tab := pump(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if tab.focus == m.focus {
		t.Fatal("tab did not move the focus, the test starts in the wrong place")
	}
	if got := pump(m, ctrl('i')); got.focus != tab.focus {
		t.Errorf("ctrl+i put the focus on %v, tab on %v", got.focus, tab.focus)
	}

	list := pump(m, focusMsg{pane: paneList})
	opened := pump(list, enter)
	if opened.focus == list.focus {
		t.Fatal("enter on the list did not move the focus, the test starts in the wrong place")
	}
	for _, k := range []tea.KeyPressMsg{ctrl('m'), {Code: tea.KeyEnter, Mod: tea.ModShift}} {
		if got := pump(list, k); got.focus != opened.focus {
			t.Errorf("%s put the focus on %v, enter on %v", k, got.focus, opened.focus)
		}
	}

	boxed := pump(list, keyRunes("c"))
	if _, ok := boxed.dialog.(commentDialog); !ok {
		t.Fatalf("c opened %T, want the comment box", boxed.dialog)
	}
	if got := pump(boxed, ctrl('[')); got.dialog != nil {
		t.Errorf("ctrl+[ left %T open, esc closes it", got.dialog)
	}
}
