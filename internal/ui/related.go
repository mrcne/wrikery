package ui

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/net/html"

	"github.com/mrcne/wrikery/internal/store"
)

// taskLink is a task address found in a description: the number from it, and the address as it was written.
type taskLink struct {
	ref  store.TaskRef
	addr string
}

// taskAddress is a task's address in running text. It ends at the digits, a comma or a full stop after them belongs to the sentence.
var taskAddress = regexp.MustCompile(`https?://[^\s<>"]*?open\.htm\?id=[0-9]+`)

// descriptionTaskLinks lists the tasks a description links to, in the order they appear, each once.
// Wrike makes a link of a pasted address and rewrites the text of a link to one of its tasks to the bare address,
// so the links come from the href of an anchor and, for an address typed without a link, from the text.
func descriptionTaskLinks(descHTML string) []taskLink {
	doc, err := html.Parse(strings.NewReader(descHTML))
	if err != nil {
		return nil
	}
	var out []taskLink
	seen := map[string]bool{}
	add := func(addr string) {
		ref, ok := store.ParseTaskRef(addr)
		if !ok || ref.Kind != store.RefNumber || !strings.Contains(addr, "open.htm?id=") || seen[ref.Value] {
			return
		}
		seen[ref.Value] = true
		out = append(out, taskLink{ref: ref, addr: addr})
	}
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		switch {
		case n.Type == html.ElementNode && n.Data == "a":
			add(strings.TrimSpace(attr(n, "href")))
		case n.Type == html.TextNode:
			for _, addr := range taskAddress.FindAllString(n.Data, -1) {
				add(addr)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return out
}

// The sections of the related box, in the order it lists them.
const (
	sectionSupers = "Subtask of"
	sectionSubs   = "Subtasks"
	sectionDeps   = "Dependencies"
	sectionLinks  = "Linked in the description"
)

// outsideLabel names a related task the cache lacks, the way the detail pane does.
const outsideLabel = "a task outside the followed spaces"

// relatedEntry is one row of the related box: a task the cache has, or a reference to fetch one it lacks.
type relatedEntry struct {
	section string
	task    store.Task    // the cached task, ID empty when the cache lacks it
	ref     store.TaskRef // what a fetch asks for when task.ID is empty
	label   string
	hint    string // predecessor or successor on a dependency row
}

// relatedEntries reads the related tasks of a task from the cache, each once, in the first section that has it.
// The task is read again by id, a list row carries no description.
func relatedEntries(ctx context.Context, st *store.Store, id string) ([]relatedEntry, error) {
	task, err := st.Tasks().Get(ctx, id)
	if err != nil {
		return nil, err
	}
	subtasks, err := st.Tasks().Subtasks(ctx, id)
	if err != nil {
		return nil, err
	}
	deps, err := st.Dependencies().ListForTask(ctx, id)
	if err != nil {
		return nil, err
	}
	ends, err := st.Tasks().ByIDs(ctx, store.RelatedIDs(task, deps))
	if err != nil {
		return nil, err
	}
	cached := make(map[string]store.Task, len(ends))
	for _, t := range ends {
		cached[t.ID] = t
	}

	var out []relatedEntry
	seen := map[string]bool{task.ID: true}
	add := func(section string, t store.Task, hint string) {
		if !seen[t.ID] {
			seen[t.ID] = true
			out = append(out, relatedEntry{section: section, task: t, label: t.Title, hint: hint})
		}
	}
	// An end the cache lacks is known by its id alone.
	end := func(section, otherID, hint string) {
		if t, ok := cached[otherID]; ok {
			add(section, t, hint)
			return
		}
		if !seen[otherID] {
			seen[otherID] = true
			out = append(out, relatedEntry{section: section, ref: store.TaskRef{Kind: store.RefID, Value: otherID}, label: outsideLabel, hint: hint})
		}
	}
	for _, sid := range task.SuperTaskIDs {
		end(sectionSupers, sid, "")
	}
	for _, t := range subtasks {
		add(sectionSubs, t, "")
	}
	for _, dep := range deps {
		if dep.SuccessorID == task.ID {
			end(sectionDeps, dep.PredecessorID, "predecessor")
		} else {
			end(sectionDeps, dep.SuccessorID, "successor")
		}
	}
	self := taskNumber(task.Permalink)
	for _, link := range descriptionTaskLinks(task.Description) {
		if link.ref.Value == self {
			continue
		}
		t, err := st.Tasks().ByRef(ctx, link.ref)
		switch {
		case err == nil:
			add(sectionLinks, t, "")
		case errors.Is(err, store.ErrNotFound):
			out = append(out, relatedEntry{section: sectionLinks, ref: link.ref, label: link.addr})
		default:
			return nil, err
		}
	}
	return out, nil
}

// relatedLoadedMsg carries the rows of the related box, read for the task the key was pressed on.
type relatedLoadedMsg struct {
	taskID  string
	entries []relatedEntry
}

// loadRelated reads the rows of the related box for a task, the box opens when they land, see showRelated.
func (m Model) loadRelated(id string) tea.Cmd {
	st := m.opts.Store
	return func() tea.Msg {
		entries, err := relatedEntries(context.Background(), st, id)
		if err != nil {
			return errMsg{err}
		}
		return relatedLoadedMsg{taskID: id, entries: entries}
	}
}

// showRelated opens the related box on the rows read for it, while the keys are still on that task and nothing else is open.
func (m Model) showRelated(msg relatedLoadedMsg) (tea.Model, tea.Cmd) {
	t, ok := m.selectedTask()
	if m.overlay != overlayNone || !ok || t.ID != msg.taskID {
		return m, nil
	}
	entries := msg.entries
	if m.back.ID != "" && m.back.ID != msg.taskID {
		// The way back comes first, one step like cd -, and the task it names keeps its place in a section as well.
		entries = append([]relatedEntry{{task: m.back, label: "back to " + m.back.Title}}, entries...)
	}
	if len(entries) == 0 {
		return m, intent(toastMsg{text: "nothing related to this task"})
	}
	m.relatedSeq++
	d, cmd := newRelatedDialog(t, entries, m.relatedSeq)
	m.openDialog(d)
	return m, cmd
}

// openRelated is enter in the related box: the highlighted task opens the way a search hit does,
// and a task the cache lacks is fetched first, one at a time, with the box open meanwhile.
func (m Model) openRelated(d relatedDialog) (tea.Model, tea.Cmd) {
	id, e, ok := d.picked()
	if !ok {
		return m, nil
	}
	if e.task.ID != "" {
		return m.jumpFromRelated(d, e.task)
	}
	if d.fetching != "" {
		return m, nil
	}
	d.fetching, d.failed = id, ""
	m.dialog = d
	return m, intent(reachMsg{ref: e.ref, text: id, seq: d.seq, origin: reachFromRelated})
}

// relatedReached lands a fetch the related box asked for: the task opens, or the box says why it did not come.
// An answer for a box closed or opened again since is dropped, the user has moved on.
func (m Model) relatedReached(msg reachedMsg) (tea.Model, tea.Cmd) {
	d, ok := m.dialog.(relatedDialog)
	if m.overlay != overlayDialog || !ok || d.seq != msg.seq || d.fetching != msg.text {
		return m, nil
	}
	d.fetching = ""
	if msg.err != nil {
		d.failed = reachErrorText(msg.ref, msg.err)
		m.dialog = d
		return m, nil
	}
	return m.jumpFromRelated(d, msg.task)
}

// jumpFromRelated closes the box and opens the task, remembering the task the jump leaves for the way back.
func (m Model) jumpFromRelated(d relatedDialog, t store.Task) (tea.Model, tea.Cmd) {
	m.overlay, m.dialog = overlayNone, nil
	m.back = d.from
	return m.jumpToTask(t.ID, t.ParentIDs, m.mine(t.ResponsibleIDs))
}

// relatedDialog lists the tasks related to the one it opened on, narrowed as you type.
// Enter is the root's, see openRelated, a jump changes more than the box.
type relatedDialog struct {
	from     store.Task
	entries  []relatedEntry // the row id is the index here
	list     checklist
	seq      int    // Model.relatedSeq at the open
	fetching string // the row whose fetch runs
	failed   string // why the last fetch failed
}

func newRelatedDialog(from store.Task, entries []relatedEntry, seq int) (relatedDialog, tea.Cmd) {
	rows := make([]checkRow, len(entries))
	for i, e := range entries {
		rows[i] = checkRow{id: strconv.Itoa(i), label: e.label, section: e.section, hint: e.hint}
	}
	list, cmd := newChecklist(rows, nil, "type to narrow down")
	list.single = true
	return relatedDialog{from: from, entries: entries, list: list, seq: seq}, cmd
}

// picked is the highlighted row, its id and its entry, false when the filter left none.
func (d relatedDialog) picked() (string, relatedEntry, bool) {
	r, ok := d.list.current()
	if !ok {
		return "", relatedEntry{}, false
	}
	i, err := strconv.Atoi(r.id)
	if err != nil || i >= len(d.entries) {
		return "", relatedEntry{}, false
	}
	return r.id, d.entries[i], true
}

func (d relatedDialog) Update(msg tea.KeyPressMsg) (dialog, tea.Cmd) {
	cmd := d.list.update(msg)
	return d, cmd
}

func (d relatedDialog) typed(msg tea.Msg) (dialog, tea.Cmd) {
	cmd := d.list.typed(msg)
	return d, cmd
}

func (d relatedDialog) View(th Theme, width, height int) string {
	width = min(width, 60)
	list := d.list
	if i, err := strconv.Atoi(d.fetching); err == nil && i < len(list.rows) {
		// The row says so in its hint, the label is what the filter matches and stays.
		list.rows = slices.Clone(list.rows)
		list.rows[i].hint = "fetching from Wrike..."
	}
	// Border, filter, blank, blank and the hint take six lines, and each section header one, the rest is the list, twelve at most.
	body := list.view(th, width-2, max(min(12, height-6-list.sections()), 3))
	if d.failed != "" {
		// Under the list and not as the hint, where it would cut the title of the row.
		body += lipgloss.NewStyle().Foreground(th.Error).Render(ansi.Truncate(d.failed, width-2, "...")) + "\n"
	}
	body += "\n" + lipgloss.NewStyle().Foreground(th.Muted).Render("enter open   esc close")
	return th.box("Related to "+d.from.Title, body, width, lipgloss.Height(body)+2, true)
}
