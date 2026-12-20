package ui

import (
	"context"
	"errors"
	"net/url"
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
// About a minute after a write Wrike makes a link of a task address in the text and rewrites the words of a link to one of its tasks
// to the bare address (checked on the live account), so the links come from the href of an anchor,
// and from the text for a description read before Wrike did that.
func descriptionTaskLinks(descHTML string) []taskLink {
	doc, err := html.Parse(strings.NewReader(descHTML))
	if err != nil {
		return nil
	}
	var out []taskLink
	seen := map[string]bool{}
	add := func(addr string) {
		ref, ok := store.ParseTaskRef(addr)
		if !ok || ref.Kind != store.RefNumber || !strings.Contains(addr, "open.htm?id=") || !onWrike(addr) || seen[ref.Value] {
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

// onWrike tells an address on a Wrike host, any data center, from the same path in another tool.
// The search takes any host for what the user typed, a description holds text from other people and other tools.
func onWrike(addr string) bool {
	u, err := url.Parse(addr)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "wrike.com" || strings.HasSuffix(host, ".wrike.com")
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
	if errors.Is(err, store.ErrNotFound) && store.IsLocalID(id) {
		// The create landed between the selection and the read, the box follows the swap the way the detail does.
		if real, rerr := st.Outbox().RealID(ctx, id); rerr == nil {
			id = real
			task, err = st.Tasks().Get(ctx, id)
		}
	}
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
	links := descriptionTaskLinks(task.Description)
	numbers := make([]string, 0, len(links))
	for _, link := range links {
		numbers = append(numbers, link.ref.Value)
	}
	linked, err := st.Tasks().ByPermalinkIDs(ctx, numbers)
	if err != nil {
		return nil, err
	}
	byNumber := make(map[string]store.Task, len(linked))
	for _, t := range linked {
		byNumber[taskNumber(t.Permalink)] = t
	}
	for _, link := range links {
		if link.ref.Value == self {
			continue
		}
		if t, ok := byNumber[link.ref.Value]; ok {
			add(sectionLinks, t, "")
			continue
		}
		out = append(out, relatedEntry{section: sectionLinks, ref: link.ref, label: link.addr})
	}
	return out, nil
}

// relatedLoadedMsg carries the rows read for the related box numbered seq.
type relatedLoadedMsg struct {
	seq     int
	entries []relatedEntry
	err     error
}

// openRelatedBox opens the related box on a task at once and reads its rows, which fill the box when they land.
// The read scans the cache for the description links and takes a while on a large one,
// letters typed meanwhile belong to the box's filter, on the main screen they would run task keys.
func (m *Model) openRelatedBox(t store.Task) tea.Cmd {
	m.relatedSeq++
	var back relatedEntry
	if m.back.ID != "" && m.backOn == t.ID {
		// The way back is known without the read and comes first, one step like cd -,
		// the task it names keeps its place in a section as well.
		back = relatedEntry{task: m.back, label: "back to " + displayTitle(m.back.Title, m.theme.HidePrefixes)}
	}
	d, cmd := newRelatedDialog(t, back, m.relatedSeq)
	m.openDialog(d)
	return tea.Batch(cmd, m.loadRelated(t.ID, m.relatedSeq))
}

func (m Model) loadRelated(id string, seq int) tea.Cmd {
	st := m.opts.Store
	return func() tea.Msg {
		entries, err := relatedEntries(context.Background(), st, id)
		return relatedLoadedMsg{seq: seq, entries: entries, err: err}
	}
}

// fillRelated puts the rows into the box they were read for, a box closed or opened again since drops them.
// A task with nothing to list closes the box again with a toast instead of leaving it empty,
// and an enter pressed while the rows were read runs now on the row it finds.
func (m Model) fillRelated(msg relatedLoadedMsg) (tea.Model, tea.Cmd) {
	d, ok := m.dialog.(relatedDialog)
	if m.overlay != overlayDialog || !ok || d.seq != msg.seq {
		return m, nil
	}
	if msg.err != nil {
		m.overlay, m.dialog = overlayNone, nil
		if errors.Is(msg.err, store.ErrNotFound) {
			return m, intent(toastMsg{text: "that task is no longer in the cache", isErr: true})
		}
		return m, intent(errMsg{msg.err})
	}
	// A row names a cached task the way the list does, without the prefixes the config hides.
	entries := make([]relatedEntry, 0, len(msg.entries))
	for _, e := range msg.entries {
		if e.task.ID != "" {
			e.label = displayTitle(e.task.Title, m.theme.HidePrefixes)
		}
		entries = append(entries, e)
	}
	d.reading = false
	d.show(entries)
	if len(d.entries) == 0 {
		m.overlay, m.dialog = overlayNone, nil
		return m, intent(toastMsg{text: "nothing related to this task"})
	}
	m.dialog = d
	if d.enterQueued {
		d.enterQueued = false
		return m.openRelated(d)
	}
	return m, nil
}

// openRelated is enter in the related box: the highlighted task opens the way a search hit does,
// and a task the cache lacks is fetched first, one at a time, with the box open meanwhile.
func (m Model) openRelated(d relatedDialog) (tea.Model, tea.Cmd) {
	id, e, ok := d.picked()
	if !ok {
		if d.reading {
			d.enterQueued = true
			m.dialog = d
		}
		return m, nil
	}
	if e.task.ID != "" {
		return m.jumpFromRelated(d, e.task)
	}
	if d.fetching != "" {
		return m, nil
	}
	d.fetching, d.failed, d.failedRow = id, "", ""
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
		d.failed, d.failedRow = relatedErrorText(msg.ref, msg.err), msg.text
		m.dialog = d
		return m, nil
	}
	return m.jumpFromRelated(d, msg.task)
}

// relatedErrorText words a failed fetch for the note under the list, two answers of reachErrorText would mislead there:
// a folder and a project have a link of the same shape as a task, which the box cannot tell apart before it asks Wrike,
// and R is a letter for the filter while the box is open.
func relatedErrorText(ref store.TaskRef, err error) string {
	switch {
	case errors.Is(err, ErrNoSuchTask) && ref.Kind == store.RefNumber:
		return "no task on Wrike: a folder, a project or no access"
	case errors.Is(err, ErrOffline):
		return "offline mode, esc and R go online"
	}
	return reachErrorText(ref, err)
}

// jumpFromRelated closes the box and opens the task, remembering the task the jump leaves for the way back.
func (m Model) jumpFromRelated(d relatedDialog, t store.Task) (tea.Model, tea.Cmd) {
	m.overlay, m.dialog = overlayNone, nil
	m.back, m.backOn = d.from, t.ID
	return m.jumpToTask(t.ID, t.ParentIDs, m.mine(t.ResponsibleIDs))
}

// relatedDialog lists the tasks related to the one it opened on, narrowed as you type.
// Enter is the root's, see openRelated, a jump changes more than the box.
type relatedDialog struct {
	from        store.Task
	entries     []relatedEntry // the row id is the index here
	list        checklist
	back        relatedEntry // the back row, task.ID empty when there is no way back
	seq         int          // Model.relatedSeq at the open
	reading     bool         // the rows are not read yet
	enterQueued bool         // enter came while the rows were read and found no row
	fetching    string       // the row whose fetch runs
	failed      string       // why the last fetch failed
	failedRow   string       // the row the failure is about, the note shows while it is highlighted
}

func newRelatedDialog(from store.Task, back relatedEntry, seq int) (relatedDialog, tea.Cmd) {
	list, cmd := newChecklist(nil, nil, "type to narrow down")
	list.single = true
	d := relatedDialog{from: from, back: back, list: list, seq: seq, reading: true}
	d.show(nil)
	return d, cmd
}

// show puts the back row and the rows read in, under whatever was typed meanwhile.
func (d *relatedDialog) show(read []relatedEntry) {
	entries := read
	if d.back.task.ID != "" {
		entries = append([]relatedEntry{d.back}, read...)
	}
	rows := make([]checkRow, len(entries))
	for i, e := range entries {
		rows[i] = checkRow{id: strconv.Itoa(i), label: e.label, section: e.section, hint: e.hint}
	}
	d.entries = entries
	d.list.rows = rows
	d.list.applyFilter()
}

func (d relatedDialog) highlighted(rowID string) bool {
	id, _, ok := d.picked()
	return ok && id == rowID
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
	// Border, filter, blank, blank and the hint take six lines, each section header one and a line under the list one more,
	// the rest is the list, twelve at most.
	note := ""
	switch {
	case d.reading:
		note = lipgloss.NewStyle().Foreground(th.Muted).Render("reading...")
	case d.failed != "" && d.highlighted(d.failedRow):
		// Under the list and not as the hint, where it would cut the title of the row.
		note = lipgloss.NewStyle().Foreground(th.Error).Render(ansi.Truncate(d.failed, width-2, "..."))
	}
	rows := height - 6 - list.sections()
	if note != "" {
		rows--
	}
	body := list.view(th, width-2, max(min(12, rows), 3))
	if note != "" {
		body += note + "\n"
	}
	body += "\n" + lipgloss.NewStyle().Foreground(th.Muted).Render("enter open   esc close")
	return th.box("Related to "+d.from.Title, body, width, lipgloss.Height(body)+2, true)
}
