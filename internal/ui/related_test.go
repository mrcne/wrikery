package ui

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mrcne/wrikery/internal/config"
	"github.com/mrcne/wrikery/internal/demo"
	"github.com/mrcne/wrikery/internal/store"
)

func TestDescriptionTaskLinks(t *testing.T) {
	num := func(n, addr string) taskLink {
		return taskLink{ref: store.TaskRef{Kind: store.RefNumber, Value: n}, addr: addr}
	}
	for _, tc := range []struct {
		name, html string
		want       []taskLink
	}{
		{"a pasted link", `<p><a href="https://www.wrike.com/open.htm?id=1200005">https://www.wrike.com/open.htm?id=1200005</a></p>`,
			[]taskLink{num("1200005", "https://www.wrike.com/open.htm?id=1200005")}},
		{"a link with words", `<a href="https://app-eu.wrike.com/open.htm?id=42">the spec</a>`,
			[]taskLink{num("42", "https://app-eu.wrike.com/open.htm?id=42")}},
		{"an address in the text", `<p>see https://www.wrike.com/open.htm?id=7, then</p>`,
			[]taskLink{num("7", "https://www.wrike.com/open.htm?id=7")}},
		{"the same task twice", `<p><a href="https://www.wrike.com/open.htm?id=9">first</a> and https://app-eu.wrike.com/open.htm?id=9 again</p>`,
			[]taskLink{num("9", "https://www.wrike.com/open.htm?id=9")}},
		{"two tasks in order", `<p>https://www.wrike.com/open.htm?id=2 <a href="https://www.wrike.com/open.htm?id=1">one</a></p>`,
			[]taskLink{num("2", "https://www.wrike.com/open.htm?id=2"), num("1", "https://www.wrike.com/open.htm?id=1")}},
		{"other links", `<p><a href="https://developers.wrike.com/">API</a> https://www.wrike.com/open.htm?id=abc</p>`, nil},
		{"the same path on another host", `<p><a href="https://tracker.example.com/open.htm?id=4521">bug</a> https://wrike.com.example.org/open.htm?id=4522</p>`, nil},
		{"a data center host and an encoded equals sign", `<p><a href="https://app-us2.wrike.com/open.htm?id&#61;77">x</a></p>`,
			[]taskLink{num("77", "https://app-us2.wrike.com/open.htm?id=77")}},
		{"nothing", ``, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := descriptionTaskLinks(tc.html); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("descriptionTaskLinks(%q)\n got %+v\nwant %+v", tc.html, got, tc.want)
			}
		})
	}
}

// relTask is a cached task with the number of its link, the other fields as a sync would fill them.
func relTask(id, title, number string) store.Task {
	return store.Task{ID: id, Title: title, Status: "Active", Importance: "Normal",
		Permalink: "https://www.wrike.com/open.htm?id=" + number, CreatedDate: "2026-09-01T09:00:00Z", UpdatedDate: "2026-09-01T09:00:00Z"}
}

func TestRelatedEntriesOrderAndDeduplicate(t *testing.T) {
	st := rootTestOptions(t).Store
	ctx := context.Background()
	task := relTask("T", "The task", "500")
	task.SuperTaskIDs = []string{"P", "PX"}
	task.Description = `<p>See https://www.wrike.com/open.htm?id=501 and <a href="https://www.wrike.com/open.htm?id=502">this</a>,` +
		` this task https://www.wrike.com/open.htm?id=500 and the subtask https://www.wrike.com/open.htm?id=503.</p>`
	sub := relTask("S1", "The subtask", "503")
	sub.SuperTaskIDs = []string{"T"}
	if err := st.Tasks().Upsert(ctx, []store.Task{task, relTask("P", "The parent", "504"), sub, relTask("D1", "The predecessor", "505"), relTask("L1", "The linked one", "501")}); err != nil {
		t.Fatal(err)
	}
	if err := st.Dependencies().ReplaceForTask(ctx, "T", []store.Dependency{
		{ID: "E1", PredecessorID: "D1", SuccessorID: "T", RelationType: "FinishToStart"},
		{ID: "E2", PredecessorID: "T", SuccessorID: "DX", RelationType: "FinishToStart"},
	}); err != nil {
		t.Fatal(err)
	}
	entries, err := relatedEntries(ctx, st, "T")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	missing := map[string]store.TaskRef{}
	for _, e := range entries {
		got = append(got, e.section+"|"+e.label+"|"+e.hint)
		if e.task.ID == "" {
			missing[e.label+"|"+e.hint] = e.ref
		}
	}
	want := []string{
		"Subtask of|The parent|",
		"Subtask of|a task outside the followed spaces|",
		"Subtasks|The subtask|",
		"Dependencies|The predecessor|predecessor",
		"Dependencies|a task outside the followed spaces|successor",
		"Linked in the description|The linked one|",
		"Linked in the description|https://www.wrike.com/open.htm?id=502|",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("entries\n got %q\nwant %q", got, want)
	}
	wantRefs := map[string]store.TaskRef{
		"a task outside the followed spaces|":          {Kind: store.RefID, Value: "PX"},
		"a task outside the followed spaces|successor": {Kind: store.RefID, Value: "DX"},
		"https://www.wrike.com/open.htm?id=502|":       {Kind: store.RefNumber, Value: "502"},
	}
	if !reflect.DeepEqual(missing, wantRefs) {
		t.Errorf("the refs of the missing rows\n got %+v\nwant %+v", missing, wantRefs)
	}
}

// onListRow puts the list cursor on a task of the folder on screen and the keys on the list, the detail follows the row.
func onListRow(t *testing.T, m Model, id string) Model {
	t.Helper()
	if !m.list.selectByID(id) {
		t.Fatalf("the list has no row %q", id)
	}
	// The focus arrives at the list from elsewhere, which is what puts the row under the cursor in the pane.
	m = pump(m, focusMsg{pane: paneSidebar}, focusMsg{pane: paneList})
	if m.selectedTaskID != id {
		t.Fatalf("the selection is %q, want %q", m.selectedTaskID, id)
	}
	return m
}

// relatedBox is the related box the root has open, failing the test when another box or none is up.
func relatedBox(t *testing.T, m Model) relatedDialog {
	t.Helper()
	d, ok := m.dialog.(relatedDialog)
	if m.overlay != overlayDialog || !ok {
		t.Fatalf("no related box is open, overlay %v, dialog %T", m.overlay, m.dialog)
	}
	return d
}

func relatedView(m Model) string {
	return ansi.Strip(m.dialog.View(m.theme, 160, 40))
}

var enterPress = tea.KeyPressMsg{Code: tea.KeyEnter}

// typeInto types text into the open box one key at a time, the way a person types it.
// The commands a key starts are dropped, they are the blink of the cursor, which pump would sleep through.
func typeInto(m Model, s string) Model {
	for _, r := range s {
		next, _ := m.Update(keyRunes(string(r)))
		m = next.(Model)
	}
	return m
}

// The demo's "Fix auth retry loop" has two subtasks, a predecessor and a successor.
const retryLoop = "IEAATASK00"

func TestRelatedKeyListsTheRelations(t *testing.T) {
	m := onListRow(t, demoModel(t), retryLoop)
	m = pump(m, keyRunes("r"))
	relatedBox(t, m)
	view := relatedView(m)
	for _, want := range []string{"Related to Fix auth retry loop", "Subtasks", "Write the retry test", "Add the backoff", "Dependencies", "predecessor", "successor"} {
		if !strings.Contains(view, want) {
			t.Errorf("the box lacks %q:\n%s", want, view)
		}
	}
}

func TestRelatedEnterJumpsToTheTask(t *testing.T) {
	m := onListRow(t, demoModel(t), retryLoop)
	m = typeInto(pump(m, keyRunes("r")), "write")
	if _, e, ok := relatedBox(t, m).picked(); !ok || e.task.Title != "Write the retry test" {
		t.Fatalf("the highlighted row is %+v, want the subtask", e)
	}
	_, e, _ := relatedBox(t, m).picked()
	m = pump(m, enterPress)
	if m.overlay != overlayNone || m.selectedTaskID != e.task.ID || m.focus != paneDetail {
		t.Errorf("after enter: overlay %v, selection %q, focus %v, want no box, %q and the detail", m.overlay, m.selectedTaskID, m.focus, e.task.ID)
	}
	if !m.detail.loaded || m.detail.task.ID != e.task.ID {
		t.Errorf("the detail shows %q, want %q", m.detail.task.ID, e.task.ID)
	}
	if m.back.ID != retryLoop {
		t.Errorf("the back target is %q, want the task the jump left", m.back.ID)
	}
}

func TestRelatedWithNothingRelatedToasts(t *testing.T) {
	// A task of the API folder with no relation and no task link in its description.
	m := onListRow(t, demoModel(t), "IEAATASK06")
	m = pump(m, keyRunes("r"))
	if m.overlay != overlayNone {
		t.Errorf("a box opened, %T", m.dialog)
	}
	if m.status.toast != "nothing related to this task" {
		t.Errorf("the toast is %q", m.status.toast)
	}
}

func TestRelatedFromTheListFindsTheDescriptionLinks(t *testing.T) {
	linking := outsideTask(demo.MeID, demo.ProjectAPI)
	linking.Description = `<p>Blocked by <a href="https://www.wrike.com/open.htm?id=1200005">https://www.wrike.com/open.htm?id=1200005</a></p>`
	m := demoModel(t, linking)
	linked, err := m.opts.Store.Tasks().Get(context.Background(), "IEAATASK05")
	if err != nil {
		t.Fatal(err)
	}
	m = onListRow(t, m, linking.ID)
	if m.focus != paneList {
		t.Fatalf("the keys are on %v, want the list", m.focus)
	}
	m = pump(m, keyRunes("r"))
	relatedBox(t, m)
	view := relatedView(m)
	for _, want := range []string{"Linked in the description", linked.Title} {
		if !strings.Contains(view, want) {
			t.Errorf("the box lacks %q:\n%s", want, view)
		}
	}
}

// onRetryTest opens the demo subtask "Write the retry test" the way a jump does, its description links a demo task and 1288000, a number the demo lacks.
func onRetryTest(t *testing.T, m Model) (Model, store.Task) {
	t.Helper()
	subs, err := m.opts.Store.Tasks().Subtasks(context.Background(), retryLoop)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range subs {
		if s.Title == "Write the retry test" {
			return pump(m, openTaskMsg{task: s}), s
		}
	}
	t.Fatal("the demo has no subtask Write the retry test")
	return m, store.Task{}
}

// fetchingHook stands in for the engine: it brings a task for 1288000, stored the way the engine stores a task it reached,
// and answers that Wrike has no such task for anything else.
func fetchingHook(st *store.Store) func(ctx context.Context, ref store.TaskRef) (store.Task, error) {
	return func(ctx context.Context, ref store.TaskRef) (store.Task, error) {
		if ref != (store.TaskRef{Kind: store.RefNumber, Value: "1288000"}) {
			return store.Task{}, ErrNoSuchTask
		}
		task := relTask("IEAAFETCH1", "The old retry test", "1288000")
		if err := st.Tasks().UpsertReached(ctx, []store.Task{task}, "2026-09-03T12:00:00Z"); err != nil {
			return store.Task{}, err
		}
		return st.Tasks().Get(ctx, task.ID)
	}
}

func TestRelatedFetchesATaskTheCacheLacks(t *testing.T) {
	m, sub := onRetryTest(t, demoModel(t))
	m.opts.Hooks.Reach = fetchingHook(m.opts.Store)
	// The address is the one row whose label starts with https.
	m = typeInto(pump(m, keyRunes("r")), "https")
	next, cmd := m.Update(enterPress)
	m = next.(Model)
	if view := relatedView(m); !strings.Contains(view, "fetching from Wrike...") {
		t.Errorf("the row does not say it is fetching:\n%s", view)
	}
	m = pump(m, collect(cmd)...)
	if m.overlay != overlayNone || m.selectedTaskID != "IEAAFETCH1" {
		t.Errorf("after the fetch: overlay %v, selection %q, want no box and the fetched task", m.overlay, m.selectedTaskID)
	}
	if m.back.ID != sub.ID {
		t.Errorf("the back target is %q, want the subtask %q", m.back.ID, sub.ID)
	}
}

func TestRelatedFetchFailureStaysInTheBox(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(m *Model)
		want  string
	}{
		{"Wrike has no such task", func(m *Model) {
			m.opts.Hooks.Reach = func(context.Context, store.TaskRef) (store.Task, error) { return store.Task{}, ErrNoSuchTask }
		}, "no task on Wrike: a folder, a project or no access"},
		{"the demo", func(m *Model) { m.opts.Hooks.Reach = nil }, "not available in the demo"},
		// R is a letter for the filter while the box is open.
		{"offline mode", func(m *Model) { m.opts.Offline = true }, "offline mode, esc and R go online"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := onRetryTest(t, demoModel(t))
			tc.setup(&m)
			m = pump(typeInto(pump(m, keyRunes("r")), "https"), enterPress)
			d := relatedBox(t, m)
			view := relatedView(m)
			if !strings.Contains(view, tc.want) || strings.Contains(view, "fetching from Wrike...") {
				t.Errorf("the box should say %q and no longer fetch:\n%s", tc.want, view)
			}
			if d.fetching != "" {
				t.Errorf("the box still waits for row %q", d.fetching)
			}
		})
	}
}

func TestRelatedFetchAnswerForAClosedBoxIsDropped(t *testing.T) {
	for _, tc := range []struct {
		name  string
		after []tea.Msg
		box   bool
	}{
		{"closed", []tea.Msg{tea.KeyPressMsg{Code: tea.KeyEscape}}, false},
		{"opened again", []tea.Msg{tea.KeyPressMsg{Code: tea.KeyEscape}, keyRunes("r")}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, sub := onRetryTest(t, demoModel(t))
			m.opts.Hooks.Reach = fetchingHook(m.opts.Store)
			m = typeInto(pump(m, keyRunes("r")), "https")
			next, fetch := m.Update(enterPress)
			m = pump(next.(Model), tc.after...)
			m = pump(m, collect(fetch)...)
			if m.selectedTaskID != sub.ID {
				t.Errorf("the answer moved the selection to %q", m.selectedTaskID)
			}
			if tc.box {
				if d := relatedBox(t, m); d.fetching != "" || d.failed != "" {
					t.Errorf("the box opened again took the old answer: fetching %q, failed %q", d.fetching, d.failed)
				}
			} else if m.overlay != overlayNone {
				t.Errorf("a box is open after esc, %T", m.dialog)
			}
		})
	}
}

// firstRow is the row the box opens on, the highlighted one.
func firstRow(t *testing.T, m Model) relatedEntry {
	t.Helper()
	_, e, ok := relatedBox(t, m).picked()
	if !ok {
		t.Fatal("the box has no row")
	}
	return e
}

func TestRelatedBackRowSwapsTheTwoTasks(t *testing.T) {
	m := onListRow(t, demoModel(t), retryLoop)
	m = pump(typeInto(pump(m, keyRunes("r")), "write"), enterPress)
	sub := m.selectedTaskID
	m = pump(m, keyRunes("r"))
	if e := firstRow(t, m); e.label != "back to Fix auth retry loop" || e.section != "" {
		t.Errorf("the box on the subtask opens on %q in %q, want the back row", e.label, e.section)
	}
	if view := relatedView(m); !strings.Contains(view, "Subtask of") {
		t.Errorf("the parent should stay in its section beside the back row:\n%s", view)
	}
	m = pump(m, enterPress)
	if m.selectedTaskID != retryLoop || m.back.ID != sub {
		t.Errorf("the back row went to %q and remembers %q, want %q and %q", m.selectedTaskID, m.back.ID, retryLoop, sub)
	}
	m = pump(m, keyRunes("r"))
	if e := firstRow(t, m); e.label != "back to Write the retry test" {
		t.Errorf("after the way back the box opens on %q, want the way to the subtask again", e.label)
	}
}

func TestRelatedBackRowOnlyAfterAJumpFromTheBox(t *testing.T) {
	// A jump from the search, the way onRetryTest gets there, leaves no way back.
	m, _ := onRetryTest(t, demoModel(t))
	m = pump(m, keyRunes("r"))
	if e := firstRow(t, m); e.section != sectionSupers {
		t.Errorf("the box opens on %q in %q, want the parent and no back row", e.label, e.section)
	}
}

func TestRelatedBackRowAloneOpensTheBox(t *testing.T) {
	// The demo task the subtask's description links to has nothing related of its own.
	m, _ := onRetryTest(t, demoModel(t))
	m = pump(typeInto(pump(m, keyRunes("r")), "remove"), enterPress)
	if m.selectedTaskID != "IEAATASK05" {
		t.Fatalf("the jump went to %q", m.selectedTaskID)
	}
	m = pump(m, keyRunes("r"))
	if e := firstRow(t, m); e.label != "back to Write the retry test" || len(relatedBox(t, m).entries) != 1 {
		t.Errorf("the box should hold the back row alone, it opens on %q with %d rows", e.label, len(relatedBox(t, m).entries))
	}
}

// The rows of the box are read from the store, which takes a while on a large cache.
// Letters typed meanwhile belong to the box, on the main screen they would run task keys.
func TestRelatedBoxOpensBeforeItsRowsLand(t *testing.T) {
	m := onListRow(t, demoModel(t), retryLoop)
	next, read := m.Update(keyRunes("r"))
	m = next.(Model)
	relatedBox(t, m)
	if view := relatedView(m); !strings.Contains(view, "reading...") {
		t.Errorf("the box should say it is reading:\n%s", view)
	}
	m = typeInto(m, "write")
	m = pump(m, collect(read)...)
	if e := firstRow(t, m); e.label != "Write the retry test" {
		t.Errorf("the rows landed under the typed filter on %q, want the subtask", e.label)
	}
	if view := relatedView(m); strings.Contains(view, "reading...") {
		t.Errorf("the box still says reading after the rows landed:\n%s", view)
	}
}

// A sync can take the task away between r and the read, the box closes and says so in the words of the detail pane.
func TestRelatedBoxClosesWhenItsReadFails(t *testing.T) {
	m := onListRow(t, demoModel(t), "IEAATASK06")
	next, read := m.Update(keyRunes("r"))
	m = next.(Model)
	if err := m.opts.Store.Tasks().Delete(context.Background(), "IEAATASK06"); err != nil {
		t.Fatal(err)
	}
	var loaded tea.Msg
	for _, msg := range collect(read) {
		if l, ok := msg.(relatedLoadedMsg); ok {
			loaded = l
		}
	}
	next, cmd := m.Update(loaded)
	m = next.(Model)
	if m.overlay != overlayNone {
		t.Errorf("the box stays open after a failed read, %T", m.dialog)
	}
	want := toastMsg{text: "that task is no longer in the cache", isErr: true}
	if msgs := collect(cmd); len(msgs) != 1 || msgs[0] != want {
		t.Errorf("the failed read answered %#v, want %#v", msgs, want)
	}
}

func TestRelatedBoxFitsAShortTerminal(t *testing.T) {
	th := NewTheme(config.UIConfig{Theme: "dark", ASCII: true})
	var entries []relatedEntry
	for i, section := range []string{sectionSupers, sectionSubs, sectionDeps, sectionLinks} {
		for j := 0; j < 3; j++ {
			entries = append(entries, relatedEntry{section: section, task: store.Task{ID: fmt.Sprint(i, j)}, label: fmt.Sprint("task ", i, j)})
		}
	}
	d, _ := newRelatedDialog(store.Task{Title: "Short terminal"}, relatedEntry{}, 1)
	d.reading = false
	d.show(entries)
	for _, failed := range []string{"", "no task with this link on Wrike, or no access"} {
		d.failed = failed
		// From 14 lines on, below that the list keeps its three rows the way every box does.
		for height := 14; height <= 30; height++ {
			if h := lipgloss.Height(d.View(th, 80, height)); h > height {
				t.Errorf("with the failure %q the box is %d lines in %d", failed, h, height)
			}
		}
	}
}

// The same row of a box opened again asks again, the answer to the old ask must not land in the new box,
// it could be a failure from before the user went online.
func TestRelatedFetchAnswerForAnOlderBoxIsDropped(t *testing.T) {
	m, sub := onRetryTest(t, demoModel(t))
	m.opts.Hooks.Reach = fetchingHook(m.opts.Store)
	next, oldFetch := typeInto(pump(m, keyRunes("r")), "https").Update(enterPress)
	m = pump(next.(Model), tea.KeyPressMsg{Code: tea.KeyEscape})
	next, _ = typeInto(pump(m, keyRunes("r")), "https").Update(enterPress)
	m = pump(next.(Model), collect(oldFetch)...)
	if m.selectedTaskID != sub.ID {
		t.Errorf("the old answer moved the selection to %q", m.selectedTaskID)
	}
	if d := relatedBox(t, m); d.fetching == "" {
		t.Error("the new box stopped waiting for its own answer")
	}
}

// A prefix the config hides on every row is hidden in the box too, the back row included.
func TestRelatedRowsHideTheConfiguredPrefixes(t *testing.T) {
	cfg := rootTestOptions(t).Config
	cfg.UI.HidePrefixes = []string{"Add", "Fix"}
	m := onListRow(t, demoModelWith(t, cfg), retryLoop)
	m = pump(typeInto(pump(m, keyRunes("r")), "write"), enterPress)
	m = pump(m, keyRunes("r"))
	view := relatedView(m)
	for _, want := range []string{"back to auth retry loop", "  auth retry loop"} {
		if !strings.Contains(view, want) {
			t.Errorf("the box lacks %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "to Fix auth") || strings.Contains(view, "  Fix auth") {
		t.Errorf("a row keeps the hidden prefix:\n%s", view)
	}
}

// The way back belongs to the task the jump landed on, a task reached another way did not come from there.
func TestRelatedBackRowOnlyOnTheTaskTheJumpLandedOn(t *testing.T) {
	m := onListRow(t, demoModel(t), retryLoop)
	m = pump(typeInto(pump(m, keyRunes("r")), "write"), enterPress)
	elsewhere, err := m.opts.Store.Tasks().Get(context.Background(), "IEAATASK06")
	if err != nil {
		t.Fatal(err)
	}
	m = pump(pump(m, openTaskMsg{task: elsewhere}), keyRunes("r"))
	if m.overlay != overlayNone || m.status.toast != "nothing related to this task" {
		t.Errorf("a task reached by the search offers %T, toast %q, want no way back", m.dialog, m.status.toast)
	}
}

// r and enter typed back to back, by a person or a script, open the row the read brings, enter is not lost to the read.
func TestRelatedEnterBeforeTheRowsLandIsKept(t *testing.T) {
	m := onListRow(t, demoModel(t), retryLoop)
	next, read := m.Update(keyRunes("r"))
	m = typeInto(next.(Model), "write")
	next, _ = m.Update(enterPress)
	m = pump(next.(Model), collect(read)...)
	if m.overlay != overlayNone || m.detail.task.Title != "Write the retry test" {
		t.Errorf("after the read: overlay %v, detail %q, want the subtask opened", m.overlay, m.detail.task.Title)
	}
}

// The way back is known before the read, r and enter go back at once.
func TestRelatedBackRowIsThereBeforeTheRead(t *testing.T) {
	m := onListRow(t, demoModel(t), retryLoop)
	m = pump(typeInto(pump(m, keyRunes("r")), "write"), enterPress)
	next, _ := m.Update(keyRunes("r"))
	m = next.(Model)
	if e := firstRow(t, m); e.label != "back to Fix auth retry loop" {
		t.Fatalf("before the read the box opens on %q, want the back row", e.label)
	}
	m = pump(m, enterPress)
	if m.selectedTaskID != retryLoop {
		t.Errorf("enter before the read went to %q, want %q", m.selectedTaskID, retryLoop)
	}
}

// The way back belongs to the visit: leaving the task the jump landed on and coming back to it another way drops it.
func TestRelatedBackRowEndsWithTheVisit(t *testing.T) {
	m := onListRow(t, demoModel(t), retryLoop)
	m = pump(typeInto(pump(m, keyRunes("r")), "write"), enterPress)
	sub := m.detail.task
	elsewhere, err := m.opts.Store.Tasks().Get(context.Background(), "IEAATASK06")
	if err != nil {
		t.Fatal(err)
	}
	m = pump(pump(m, openTaskMsg{task: elsewhere}), openTaskMsg{task: sub})
	m = pump(m, keyRunes("r"))
	if e := firstRow(t, m); e.section == "" {
		t.Errorf("back on the subtask by the search the box opens on %q, the way back is from an earlier visit", e.label)
	}
}

// A row can still carry the local id of a create that landed a moment ago, the read follows the swap the way the detail does.
func TestRelatedEntriesFollowACreateThatLanded(t *testing.T) {
	st := rootTestOptions(t).Store
	ctx := context.Background()
	if err := st.Tasks().Upsert(ctx, []store.Task{relTask("L1", "The linked one", "501")}); err != nil {
		t.Fatal(err)
	}
	outboxID, err := st.Outbox().EnqueueTaskCreate(ctx, "F1", store.TaskCreatePayload{Title: "Just made"})
	if err != nil {
		t.Fatal(err)
	}
	queued, err := st.Tasks().FindByTitle(ctx, "Just made", 1)
	if err != nil || len(queued) != 1 || !store.IsLocalID(queued[0].ID) {
		t.Fatalf("the queued create is %+v, %v", queued, err)
	}
	landed := relTask("R1", "Just made", "600")
	landed.Description = `<p>https://www.wrike.com/open.htm?id=501</p>`
	if err := st.Outbox().CompleteTaskCreate(ctx, outboxID, landed); err != nil {
		t.Fatal(err)
	}
	entries, err := relatedEntries(ctx, st, queued[0].ID)
	if err != nil || len(entries) != 1 || entries[0].task.ID != "L1" {
		t.Errorf("the read on the local id gave %+v, %v, want the link of the landed task", entries, err)
	}
}

// The note under the list names no row, so it shows only while the row it is about is highlighted.
func TestRelatedFailureNoteFollowsItsRow(t *testing.T) {
	m, _ := onRetryTest(t, demoModel(t))
	// The subtask's box: its parent, the linked demo task, then the address the demo lacks.
	m = pump(pump(m, keyRunes("r")), downKey, downKey, enterPress)
	if !strings.Contains(relatedView(m), "not available in the demo") {
		t.Fatalf("the failed fetch left no note:\n%s", relatedView(m))
	}
	m = pump(m, upKey)
	if strings.Contains(relatedView(m), "not available in the demo") {
		t.Errorf("the note stays under another row:\n%s", relatedView(m))
	}
	m = pump(m, downKey)
	if !strings.Contains(relatedView(m), "not available in the demo") {
		t.Errorf("the note is gone from its own row:\n%s", relatedView(m))
	}
}
