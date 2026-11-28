package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mrcne/wrikery/internal/store"
)

// Change is one write as the changes screen and the changes command show it.
type Change struct {
	Row     store.OutboxRow
	Task    store.Task // the task as the cache has it, zero when the cache does not hold it
	Title   string     // the task's title, the one the row took at enqueue once the task left the cache, else its id in parentheses
	Summary string     // the field with its old and new value, one line
	Detail  string     // the values in full, the second line under the cursor
}

// Problem is the error of a row the engine still works on, the second line shows it in place of the values.
// A row that went out or was dropped may carry an error too, history by then.
func (c Change) Problem() string {
	if inQueue(c.Row) {
		return c.Row.LastError
	}
	return ""
}

// ChangeNames is what a description resolves ids with, an id nothing knows stays an id.
type ChangeNames struct {
	Statuses     map[string]store.CustomStatus
	Contacts     map[string]store.Contact
	CustomFields []store.CustomField // the account's definitions, a budget write names one of them
}

// LoadChanges reads the queue and the history, the screen's list and the command's, and describes every row.
// It resolves the task of a row for its current title and the folder a jump needs, and the folder ids a summary shows by title.
// A task gone from the cache keeps the title the row took at enqueue and gets no task, enter has nowhere to go,
// a time entry whose task was never cached shows the entry id.
// The same task and folder come up many times in a month of writes, each is read once,
// and a title already in folders is not read at all, the screen seeds it with the ones the tree holds.
// The map is filled with every title resolved, nil is taken as an empty one.
func LoadChanges(ctx context.Context, st *store.Store, names ChangeNames, folders map[string]string) ([]Change, error) {
	if folders == nil {
		folders = map[string]string{}
	}
	all, err := st.Outbox().ListChanges(ctx)
	if err != nil {
		return nil, err
	}
	type known struct {
		task store.Task
		ok   bool
	}
	tasks := map[string]known{}
	var rows []Change
	for _, r := range all {
		c := Change{Row: r, Title: r.TaskTitle}
		if r.TaskID == "" {
			c.Title = "(time entry " + r.EntityID + ")"
		} else {
			k, seen := tasks[r.TaskID]
			if !seen {
				if t, err := st.Tasks().Get(ctx, r.TaskID); err == nil {
					k = known{task: t, ok: true}
				}
				tasks[r.TaskID] = k
			}
			if k.ok {
				c.Task, c.Title = k.task, k.task.Title
			} else if c.Title == "" {
				c.Title = "(task " + r.TaskID + ")"
			}
		}
		if r.Kind == store.KindTaskUpdate {
			var p store.TaskUpdatePayload
			_ = json.Unmarshal(r.Payload, &p)
			for _, ids := range [][]string{p.AddParents, p.RemoveParents} {
				for _, id := range ids {
					if _, seen := folders[id]; seen {
						continue
					}
					// A folder the store has no row for keeps its id as the title, and is not asked for again.
					folders[id] = id
					if f, err := st.Folders().Get(ctx, id); err == nil {
						folders[id] = f.Title
					}
				}
			}
		}
		c.Summary, c.Detail = describe(r, names, folders)
		rows = append(rows, c)
	}
	return rows, nil
}

type changesModel struct {
	rows   []Change
	cursor int
	offset int
	height int // set by the root from the computed layout, View cannot remember it on its own
	keys   KeyMap
}

type changesLoadedMsg struct{ rows []Change }
type retryWriteMsg struct{ id int64 }
type discardWriteMsg struct{ id int64 }

// inQueue tells a row the engine still works on from one that went out or was dropped.
func inQueue(r store.OutboxRow) bool {
	return r.State == store.StatePending || r.State == store.StateInflight || r.State == store.StateFailed
}

// refusal is the status line for a key that cannot act on the row, empty when it can:
// a row being sent belongs to the engine, and a finished row is history.
func refusal(r store.OutboxRow, verb string) string {
	switch r.State {
	case store.StateInflight:
		return "being sent right now"
	case store.StateSent, store.StateDiscarded:
		return "already " + string(r.State) + ", nothing to " + verb
	}
	return ""
}

// StateText is the muted text after a row: where a queued write stands, or when a finished one went out.
// In offline mode nothing retries, a write a send failed on in an earlier session reads queued.
func StateText(r store.OutboxRow, now time.Time, offline bool) string {
	switch r.State {
	case store.StateInflight:
		return "sending"
	case store.StatePending:
		if r.LastError != "" && !offline {
			return "retrying " + RelTime(r.CreatedAt, now)
		}
		return "queued"
	case store.StateFailed:
		return "failed " + RelTime(r.CreatedAt, now)
	case store.StateDiscarded:
		return "discarded " + RelTime(r.DoneAt, now)
	}
	return RelTime(r.DoneAt, now)
}

// arrow joins an old and a new value, with nothing before the arrow when the row has no old value,
// a task the cache did not have at enqueue.
func arrow(old, now string) string {
	if old == "" {
		return "-> " + now
	}
	return old + " -> " + now
}

func plusMinus(add, remove []string, name func(string) string) string {
	var parts []string
	for _, id := range add {
		parts = append(parts, "+ "+name(id))
	}
	for _, id := range remove {
		parts = append(parts, "- "+name(id))
	}
	return strings.Join(parts, "  ")
}

func datesText(d *store.TaskDates) string {
	switch {
	case d == nil:
		return ""
	case d.Type == store.DatesBacklog:
		return "Backlog"
	case d.Type == store.DatesMilestone:
		return "milestone " + shortDate(d.Due)
	case d.Start != "" && d.Due != "":
		return shortDate(d.Start) + " to " + shortDate(d.Due)
	case d.Due != "":
		return "due " + shortDate(d.Due)
	case d.Start != "":
		return "from " + shortDate(d.Start)
	}
	return d.Type
}

// budgetText is a budget write as hours, none for no value, the raw value when the field is unknown or its value cannot be read.
func budgetText(p store.TaskUpdatePayload, fields []store.CustomField) string {
	if p.Effort != nil {
		return store.MinutesWords(p.Effort.TotalMinutes)
	}
	if len(p.CustomFields) == 0 {
		return "none"
	}
	cf := p.CustomFields[0]
	def := store.CustomField{ID: cf.ID}
	for _, f := range fields {
		if f.ID == cf.ID {
			def = f
		}
	}
	return store.BudgetWords(def, cf.Value)
}

func timelogText(hours float64, date, note string) string {
	s := hoursText(hours) + " on " + shortDate(date)
	if note != "" {
		s += ", " + note
	}
	return s
}

// describe writes the one line summary of a write and the longer line the cursor shows under it.
// The old side comes from the row's before, the new side from its payload.
// Names come from the reference data and the folder titles the loader looked up, an id nothing knows stays an id.
func describe(row store.OutboxRow, names ChangeNames, folders map[string]string) (summary, detail string) {
	statusName := func(id string) string {
		if id == "" {
			return ""
		}
		if cs, ok := names.Statuses[id]; ok {
			return cs.Name
		}
		return id
	}
	folderName := func(id string) string {
		if title, ok := folders[id]; ok {
			return title
		}
		return id
	}
	contact := func(id string) string {
		if c, ok := names.Contacts[id]; ok {
			return c.Name()
		}
		return id
	}
	switch row.Kind {
	case store.KindCommentCreate:
		var p store.CommentCreatePayload
		_ = json.Unmarshal(row.Payload, &p)
		text := strings.Join(strings.Fields(p.Text), " ")
		return "comment: " + ansi.Truncate(text, 42, "..."), text
	case store.KindTaskCreate:
		var p store.TaskCreatePayload
		_ = json.Unmarshal(row.Payload, &p)
		return "new task: " + ansi.Truncate(p.Title, 42, "..."), p.Title
	case store.KindTaskUpdate:
		var p, b store.TaskUpdatePayload
		_ = json.Unmarshal(row.Payload, &p)
		_ = json.Unmarshal(row.Before, &b)
		// A box writes one field at a time, a command's task edit can send several in one row, so every field present is listed.
		var short, long []string
		both := func(s string) { short, long = append(short, s), append(long, s) }
		if p.CustomStatusID != "" {
			both("status  " + arrow(statusName(b.CustomStatusID), statusName(p.CustomStatusID)))
		}
		if len(p.AddResponsibles)+len(p.RemoveResponsibles) > 0 {
			both("assignee  " + plusMinus(p.AddResponsibles, p.RemoveResponsibles, contact))
		}
		if len(p.AddParents)+len(p.RemoveParents) > 0 {
			both("folder  " + plusMinus(p.AddParents, p.RemoveParents, folderName))
		}
		if p.Title != "" {
			short = append(short, "title  "+arrow(ansi.Truncate(b.Title, 24, "..."), ansi.Truncate(p.Title, 24, "...")))
			long = append(long, "title  "+arrow(b.Title, p.Title))
		}
		if p.Importance != "" {
			both("importance  " + arrow(b.Importance, p.Importance))
		}
		if p.Dates != nil {
			both("dates  " + arrow(datesText(b.Dates), datesText(p.Dates)))
		}
		if len(p.CustomFields) > 0 || p.Effort != nil {
			// The only custom field the client writes is the budget, in the field's format or as the Effort field's minutes.
			both("budget  " + arrow(budgetText(b, names.CustomFields), budgetText(p, names.CustomFields)))
		}
		// The description is the long one, it comes last so the short fields stay on screen in a cut summary.
		if p.Description != "" {
			short = append(short, "description changed")
			long = append(long, "description  "+arrow(ansi.Truncate(store.StripHTML(b.Description), 60, "..."), ansi.Truncate(store.StripHTML(p.Description), 60, "...")))
		}
		if len(short) == 0 {
			return "task change", ""
		}
		return strings.Join(short, ", "), strings.Join(long, ", ")
	case store.KindTimelogCreate:
		var p store.TimelogCreatePayload
		_ = json.Unmarshal(row.Payload, &p)
		return "time entry " + hoursText(p.Hours) + " on " + shortDate(p.TrackedDate), "time entry " + timelogText(p.Hours, p.TrackedDate, p.Comment)
	case store.KindTimelogUpdate:
		var p, b store.TimelogUpdatePayload
		_ = json.Unmarshal(row.Payload, &p)
		_ = json.Unmarshal(row.Before, &b)
		oldHours, oldDate, old := "", "", ""
		if b.TrackedDate != "" {
			oldHours, oldDate, old = hoursText(b.Hours), shortDate(b.TrackedDate), timelogText(b.Hours, b.TrackedDate, b.Comment)
		}
		detail = "time entry " + arrow(old, timelogText(p.Hours, p.TrackedDate, p.Comment))
		switch {
		case p.Hours > 0 && p.Hours != b.Hours:
			return "time entry " + arrow(oldHours, hoursText(p.Hours)), detail
		case p.TrackedDate != "" && p.TrackedDate != b.TrackedDate:
			return "time entry " + arrow(oldDate, shortDate(p.TrackedDate)), detail
		}
		return "time entry note changed", detail
	case store.KindTimelogDelete:
		var b store.TimelogCreatePayload
		_ = json.Unmarshal(row.Before, &b)
		if b.TrackedDate == "" {
			return "deleted time entry", ""
		}
		return "deleted time entry " + hoursText(b.Hours) + " on " + shortDate(b.TrackedDate), "deleted time entry " + timelogText(b.Hours, b.TrackedDate, b.Comment)
	}
	return string(row.Kind), ""
}

func (s *changesModel) set(rows []Change) {
	s.rows = rows
	if s.cursor >= len(rows) {
		s.cursor = max(0, len(rows)-1)
	}
	s.scroll()
}

// scroll clamps offset so the cursor row stays inside the pane, the same pattern as the task
// list. The cursor's own row always costs an extra line for its second line, so the usable
// capacity is one row less than the pane height, or the row scrolled to last would still overflow.
func (s *changesModel) scroll() {
	capacity := s.height - 1
	if capacity <= 0 {
		return
	}
	if s.cursor < s.offset {
		s.offset = s.cursor
	}
	if s.cursor >= s.offset+capacity {
		s.offset = s.cursor - capacity + 1
	}
}

// rowUnder is the row on body line y of a list whose cursor row draws extra lines of its own under itself.
// Those lines belong to the cursor's row.
func rowUnder(y, offset, cursor, extra int) int {
	at := cursor - offset
	switch {
	case y <= at:
		return offset + y
	case y <= at+extra:
		return cursor
	}
	return offset + y - extra
}

// rowAt is the row drawn on body line y, none under the last one.
func (s changesModel) rowAt(y int) (int, bool) {
	i := rowUnder(y, s.offset, s.cursor, 1)
	return i, y >= 0 && i < len(s.rows) && i-s.offset < max(1, s.height-1)
}

// move puts the cursor n rows down, or up for a negative n, clamped to the list, and keeps it on screen.
func (s *changesModel) move(n int) {
	s.cursor = min(max(s.cursor+n, 0), max(len(s.rows)-1, 0))
	s.scroll()
}

func (s changesModel) Update(msg tea.KeyPressMsg) (changesModel, tea.Cmd) {
	page := max(1, (s.height-1)/2)
	switch {
	case key.Matches(msg, s.keys.Down):
		s.move(1)
	case key.Matches(msg, s.keys.Up):
		s.move(-1)
	case key.Matches(msg, s.keys.HalfDown):
		s.move(page)
	case key.Matches(msg, s.keys.HalfUp):
		s.move(-page)
	case key.Matches(msg, s.keys.Top):
		s.move(-len(s.rows))
	case key.Matches(msg, s.keys.Bottom):
		s.move(len(s.rows))
	case key.Matches(msg, s.keys.Retry):
		if s.cursor < len(s.rows) {
			r := s.rows[s.cursor]
			if text := refusal(r.Row, "retry"); text != "" {
				return s, intent(toastMsg{text: text})
			}
			return s, intent(retryWriteMsg{id: r.Row.ID})
		}
	case key.Matches(msg, s.keys.Discard):
		if s.cursor < len(s.rows) {
			r := s.rows[s.cursor]
			if text := refusal(r.Row, "discard"); text != "" {
				return s, intent(toastMsg{text: text})
			}
			// store.Outbox().Discard only rolls back the optimistic row for a create,
			// a task update leaves the cache ahead of the server until the next pull corrects it.
			// A new task has no server state to come back to, and the comments and time entries queued on it exist nowhere else.
			prompt := "Discard this write? The next refresh brings back the server state."
			if r.Row.Kind == store.KindTaskCreate {
				prompt = "Discard this new task? Its queued comments and time entries go with it."
			}
			prompt += "\n" + r.Summary
			return s, intent(openConfirmMsg{prompt: prompt, onYes: discardWriteMsg{id: r.Row.ID}})
		}
	case key.Matches(msg, s.keys.Enter):
		if s.cursor < len(s.rows) {
			r := s.rows[s.cursor]
			if r.Task.ID == "" {
				// A discarded new task, or a task the pull sweep removed since, has no detail to open.
				return s, intent(toastMsg{text: "the task is not in the cache"})
			}
			return s, intent(openTaskMsg{task: r.Task})
		}
	}
	return s, nil
}

func (s changesModel) View(th Theme, now time.Time, width, height int, offline bool) string {
	if len(s.rows) == 0 {
		return lipgloss.NewStyle().Foreground(th.Muted).Render(fmt.Sprintf("No changes in the last %d days.", store.HistoryDays))
	}
	// The cursor's row always prints a second line, so only height-1 rows are drawn here,
	// the same capacity scroll() clamps offset against, or that second line would be the one
	// the surrounding box trims off the end.
	capacity := max(1, height-1)
	muted := lipgloss.NewStyle().Foreground(th.Muted)
	var b strings.Builder
	for i := s.offset; i < len(s.rows) && i-s.offset < capacity; i++ {
		r := s.rows[i]
		when := StateText(r.Row, now, offline)
		// A command's write names its source, cli or the word an agent set, the interface's own rows carry nothing.
		if src := r.Row.Source; src != "" && src != store.SourceTUI {
			when += "  " + src
		}
		label := fmt.Sprintf("%s  %s  %s", ansi.Truncate(displayTitle(r.Title, th.HidePrefixes), 30, "..."), r.Summary, muted.Render(when))
		b.WriteString(rowLine(th, label, width, i == s.cursor, true) + "\n")
		if i == s.cursor {
			second, style := r.Detail, muted
			if p := r.Problem(); p != "" {
				second, style = p, lipgloss.NewStyle().Foreground(th.Error)
			}
			b.WriteString("    " + style.Render(ansi.Truncate(second, width-6, "...")) + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
