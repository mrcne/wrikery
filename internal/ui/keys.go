package ui

import (
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
)

type KeyMap struct {
	Quit, Help, Search, Timesheet, Changes, Inbox, Settings, Refresh, NextPane, PrevPane, Back, HideSidebar                       key.Binding
	Up, Down, Top, Bottom, HalfDown, HalfUp, Filter, Enter, Left, Right, ToggleDone, Pin, Pinned                                  key.Binding
	Actions, Comment, CommentEditor, LogTime, Status, Assignee, Dates, EditTitle, EditDescription, Importance, Folders, Open, New key.Binding
	CopyLink, CopyBranch, CopyID                                                                                                  key.Binding
	Related                                                                                                                       key.Binding
	Retry, Discard                                                                                                                key.Binding
	DayLeft, DayRight, WeekPrev, WeekNext, ThisWeek, Add, Edit, Delete                                                            key.Binding
	Board, GroupBy, PrevGroup, NextGroup, StatusPrev, StatusNext, ColPrev, ColNext                                                key.Binding
	FilterBox, ClearFilter, FilterHelp                                                                                            key.Binding
	EditRow, Pick, CancelEdit                                                                                                     key.Binding // the settings screen's rows
}

func b(help, desc string, keys ...string) key.Binding {
	return key.NewBinding(key.WithKeys(keys...), key.WithHelp(help, desc))
}

func defaultKeyMap() KeyMap {
	return KeyMap{
		Quit: b("q", "quit", "q", "ctrl+c"), Help: b("?", "help", "?"), Search: b("ctrl+f", "search", "ctrl+f"),
		Timesheet: b("T", "timesheet", "T"), Changes: b("!", "changes", "!"), Inbox: b("@", "inbox", "@"), Settings: b(",", "settings", ","), Refresh: b("R", "refresh", "R"),
		NextPane: b("tab", "next pane", "tab"), PrevPane: b("shift+tab", "previous pane", "shift+tab"), Back: b("esc", "back", "esc"),
		// ctrl+b is the editor binding for this, kept as a second key, inside tmux it is the prefix and never arrives.
		HideSidebar: b("S", "hide sidebar", "S", "ctrl+b"),

		Up: b("k", "up", "k", "up"), Down: b("j", "down", "j", "down"), Top: b("g", "first", "g", "home"), Bottom: b("G", "last", "G", "end"),
		HalfDown: b("ctrl+d", "half page down", "ctrl+d", "pgdown"), HalfUp: b("ctrl+u", "half page up", "ctrl+u", "pgup"),
		Filter: b("/", "filter", "/"), Enter: b("enter", "open", "enter"), Left: b("h", "collapse / left", "h", "left"), Right: b("l", "expand / right", "l", "right"),
		ToggleDone: b("z", "show completed", "z"), Pin: b("space", "pin / unpin", "space"), Pinned: b("P", "pinned only", "P"),
		Board: b("b", "board / list", "b"), GroupBy: b("v", "group by", "v"),
		FilterBox: b("f", "filter box", "f"), ClearFilter: b("F", "clear filter", "F"),
		EditRow: b("enter", "open or edit the row", "enter"), Pick: b("h", "pick a value on an open row", "h", "l", "left", "right"), CancelEdit: b("esc", "cancel an edit", "esc"),
		// The help overlay shows the two on one row, the list column is the tallest and a 24 row terminal has no room for another.
		FilterHelp: b("f F", "filter box, F clears it", "f", "F"),
		PrevGroup:  b("{", "previous group", "{"), NextGroup: b("}", "next group", "}"),
		StatusPrev: b("H", "previous status", "H"), StatusNext: b("L", "next status", "L"),
		ColPrev: b("h", "previous column", "h", "left"), ColNext: b("l", "next column", "l", "right"),

		Actions: b(".", "actions", "."),
		Comment: b("c", "comment", "c"), CommentEditor: b("C", "comment in $EDITOR", "C"), LogTime: b("t", "log time", "t"),
		Status: b("s", "status", "s"), Assignee: b("a", "assignee", "a"), Dates: b("d", "dates", "d"), EditTitle: b("e", "title", "e"), EditDescription: b("E", "description in $EDITOR", "E"), Importance: b("p", "importance", "p"), Folders: b("m", "folders", "m"),
		Related: b("r", "related tasks", "r"), New: b("n", "new task", "n"),
		Open: b("o", "open in browser", "o"), CopyLink: b("y", "copy permalink", "y"), CopyBranch: b("Y", "copy branch name", "Y"), CopyID: b("i", "copy task id", "i"),

		Retry: b("r", "retry", "r"), Discard: b("x", "discard", "x"),

		DayLeft: b("h", "previous day", "h", "left"), DayRight: b("l", "next day", "l", "right"),
		WeekPrev: b("[", "previous week", "["), WeekNext: b("]", "next week", "]"), ThisWeek: b(".", "this week", "."),
		Add: b("n", "add entry", "n"), Edit: b("e", "edit entry", "e"), Delete: b("x", "delete entry", "x"),
	}
}

func (k KeyMap) global() []key.Binding {
	return []key.Binding{k.NextPane, k.HideSidebar, k.Help, k.Search, k.Timesheet, k.Changes, k.Inbox, k.Settings, k.Refresh, k.Back, k.Quit}
}

func (k KeyMap) list() []key.Binding {
	return []key.Binding{k.Down, k.Up, k.Top, k.Bottom, k.HalfDown, k.HalfUp, k.Filter, k.FilterHelp, k.Enter, k.Left, k.Right, k.ToggleDone, k.GroupBy, k.PrevGroup, k.NextGroup, k.Board, k.New, k.Pin, k.Pinned}
}

func (k KeyMap) task() []key.Binding {
	// The key that opens the actions list, then the key of every action in it, in the list's order, an action without a key has no row here.
	out := []key.Binding{k.Actions}
	for _, a := range taskActionTable(k) {
		if a.hasKey() {
			out = append(out, a.key)
		}
	}
	return out
}

func (k KeyMap) board() []key.Binding {
	return []key.Binding{k.ColPrev, k.ColNext, k.Down, k.Up, k.Top, k.Bottom, k.PrevGroup, k.NextGroup, k.Filter, k.FilterHelp, k.ToggleDone, k.GroupBy, k.Board, k.Enter, k.New}
}

func (k KeyMap) timesheet() []key.Binding {
	return []key.Binding{k.DayLeft, k.DayRight, k.Down, k.Up, k.WeekPrev, k.WeekNext, k.ThisWeek, k.Add, k.Edit, k.Delete, k.Enter}
}

func (k KeyMap) settings() []key.Binding {
	return []key.Binding{k.Down, k.Up, k.EditRow, k.Pick, k.CancelEdit}
}

func (k KeyMap) changes() []key.Binding {
	return []key.Binding{k.Down, k.Up, k.Top, k.Bottom, k.HalfDown, k.HalfUp, k.Retry, k.Discard, k.Enter}
}

func (k KeyMap) inbox() []key.Binding {
	return []key.Binding{k.Down, k.Up, k.Top, k.Bottom, k.HalfDown, k.HalfUp, k.Enter}
}

// legacyKey turns a key that only some terminals tell apart into the key every other terminal sends for it.
// bubbletea asks each terminal for the Kitty keyboard protocol and for modifyOtherKeys,
// and with either one ctrl+[ no longer arrives as esc, ctrl+m and shift+enter as enter or ctrl+i as tab.
// See https://sw.kovidgoyal.net/kitty/keyboard-protocol/#disambiguate-escape-codes.
// The bindings and the text fields know only the old keys.
func legacyKey(k tea.KeyPressMsg) tea.KeyPressMsg {
	switch k.String() {
	case "ctrl+[":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "ctrl+m", "shift+enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "ctrl+i":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	}
	return k
}
