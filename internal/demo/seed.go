// Package demo seeds a store with fixture data for --demo runs, README screenshots and the UI tests.
package demo

import (
	"context"
	"fmt"
	"time"

	"github.com/mrcne/wrikery/internal/store"
)

const (
	// BudgetField is the title of the demo's one custom field, a Duration the demo config names as the budget source.
	BudgetField    = "Budget"
	budgetFieldID  = "IEAACF01"
	MeID           = "KUAAAAME"
	SpacePlatform  = "IEAAPLAT"
	SpaceMobile    = "IEAAMOBI"
	ProjectAPI     = "IEAAAPI1"
	folderWishlist = "IEAAWISH"
	taskCount      = 60
)

var contacts = []store.Contact{
	{ID: MeID, FirstName: "Ada", LastName: "Nowak", Type: "Person", PrimaryEmail: "ada@example.com", Me: true},
	{ID: "KUAAAAB1", FirstName: "Bartek", LastName: "Lis", Type: "Person", PrimaryEmail: "bartek@example.com"},
	{ID: "KUAAAAC1", FirstName: "Celina", LastName: "Wrona", Type: "Person", PrimaryEmail: "celina@example.com"},
	{ID: "KUAAAAD1", FirstName: "Dawid", LastName: "Mroz", Type: "Person", PrimaryEmail: "dawid@example.com"},
	{ID: "KUAAAAE1", FirstName: "Ewa", LastName: "Zajac", Type: "Person", PrimaryEmail: "ewa@example.com"},
	{ID: "KUAAAAF1", FirstName: "Filip", LastName: "Gone", Type: "Person", Deleted: true},
	// A user group with Ada in it, so a comment that mentions the group reaches her inbox.
	{ID: "KXAAAAG1", FirstName: "Platform team", Type: "Group", MemberIDs: []string{MeID, "KUAAAAB1"}},
}

var workflows = []store.Workflow{
	{ID: "IEAAWF01", Name: "Default Workflow", Standard: true, CustomStatuses: []store.CustomStatus{
		{ID: "IEAAST01", Name: "New", Color: "Blue", Group: "Active", Standard: true},
		{ID: "IEAAST02", Name: "In Progress", Color: "Turquoise", Group: "Active"},
		{ID: "IEAAST03", Name: "Completed", Color: "Green", Group: "Completed", Standard: true},
		{ID: "IEAAST04", Name: "On Hold", Color: "Yellow", Group: "Deferred", Standard: true},
		{ID: "IEAAST05", Name: "Cancelled", Color: "Gray", Group: "Cancelled", Standard: true},
	}},
	{ID: "IEAAWF02", Name: "Engineering", CustomStatuses: []store.CustomStatus{
		{ID: "IEAAST11", Name: "Backlog", Color: "Gray", Group: "Active"},
		{ID: "IEAAST12", Name: "In progress", Color: "Blue", Group: "Active"},
		{ID: "IEAAST13", Name: "In review", Color: "Purple", Group: "Active"},
		{ID: "IEAAST14", Name: "Blocked", Color: "Red", Group: "Active"},
		{ID: "IEAAST15", Name: "Done", Color: "Green", Group: "Completed"},
		{ID: "IEAAST16", Name: "Later", Color: "Yellow", Group: "Deferred"},
		{ID: "IEAAST17", Name: "Dropped", Color: "Gray", Group: "Cancelled"},
		{ID: "IEAAST18", Name: "Hidden one", Color: "Gray", Group: "Active", Hidden: true},
	}},
}

// statusCycle cycles tasks through the Engineering workflow so every group shows up in the list.
var statusCycle = []struct{ id, group string }{
	{"IEAAST12", "Active"}, {"IEAAST11", "Active"}, {"IEAAST13", "Active"}, {"IEAAST15", "Completed"},
	{"IEAAST12", "Active"}, {"IEAAST14", "Active"}, {"IEAAST16", "Deferred"}, {"IEAAST15", "Completed"},
	{"IEAAST17", "Cancelled"},
}

var spaces = []store.Space{
	{ID: SpacePlatform, Title: "Platform", AccessType: "Private", DefaultTaskWorkflowID: "IEAAWF02"},
	{ID: SpaceMobile, Title: "Mobile", AccessType: "Public", DefaultTaskWorkflowID: "IEAAWF01"},
}

var folders = []store.Folder{
	{ID: SpacePlatform, Title: "Platform", Scope: "WsFolder", Space: true, ChildIDs: []string{ProjectAPI, "IEAAWEB1", "IEAADSGN", "IEAAINFR"}},
	{ID: ProjectAPI, Title: "API", Scope: "WsFolder", Project: &store.Project{Status: "Green", CustomStatusID: "IEAAST12"}},
	{ID: "IEAAWEB1", Title: "Web", Scope: "WsFolder", Project: &store.Project{Status: "Green", CustomStatusID: "IEAAST12"}},
	{ID: "IEAADSGN", Title: "Design system", Scope: "WsFolder"},
	{ID: "IEAAINFR", Title: "Infra", Scope: "WsFolder", ChildIDs: []string{"IEAAINF2"}},
	{ID: "IEAAINF2", Title: "On-call", Scope: "WsFolder"},
	{ID: SpaceMobile, Title: "Mobile", Scope: "WsFolder", Space: true, ChildIDs: []string{"IEAAIOS1", folderWishlist}},
	{ID: "IEAAIOS1", Title: "iOS app", Scope: "WsFolder", Project: &store.Project{Status: "Yellow", CustomStatusID: "IEAAST14"}},
	{ID: folderWishlist, Title: "Wishlist", Scope: "WsFolder"},
}

// taskFolders is where tasks live. Space roots hold none directly, like most real accounts.
// Wishlist holds none either, so the empty task list has a fixture next to the full ones.
var taskFolders = []string{ProjectAPI, "IEAAWEB1", "IEAADSGN", "IEAAINFR", "IEAAINF2", "IEAAIOS1"}

var verbs = []string{"Fix", "Add", "Rotate", "Document", "Refactor", "Remove", "Bump", "Investigate", "Design", "Write tests for"}
var objects = []string{"auth retry loop", "signing keys", "rate limit test", "error codes", "sync cursor", "legacy config loader",
	"dependencies", "flaky CI job", "onboarding flow", "search ranking", "timesheet export", "dark theme"}

var descriptions = []string{
	`<p>The retry loop sends the request again on <b>401</b>, which never helps.</p><ul><li>stop after the first 401</li><li>ask for a new token</li></ul>`,
	`<h2>Steps</h2><ol><li>Generate the new key pair</li><li>Deploy the public key</li><li>Rotate the secret in the vault</li></ol><pre><code>make rotate KEY=prod</code></pre>`,
	`<p>See the <a href="https://developers.wrike.com/">API reference</a> for the error shape.</p><table><tr><th>Code</th><th>Meaning</th></tr><tr><td>429</td><td>rate limit</td></tr><tr><td>401</td><td>bad token</td></tr></table>`,
	`<p>Plain paragraph, nothing fancy. Long enough to wrap in a narrow detail pane so the wrapping code gets exercised too.</p>`,
	``,
}

// retryTestDescription links a cached task and a number the demo has no task for, the way Wrike stores a link to one of its tasks,
// with the address as the words of the link (checked on the live account), so the related box shows a description link of each kind.
func retryTestDescription(linked string) string {
	const missing = "https://www.wrike.com/open.htm?id=1288000"
	return `<p>Cover the 401 case first. The loader change in <a href="` + linked + `">` + linked + `</a> touches the same client,` +
		` and the old test lived in <a href="` + missing + `">` + missing + `</a>.</p>`
}

// clocks gives the two ways a fixture date is written, relative to now:
// day is a day offset as the API writes a date, stamp a day offset and an hour as a UTC timestamp.
func clocks(now time.Time) (day func(offset int) string, stamp func(offset, hour int) string) {
	day = func(offset int) string { return now.AddDate(0, 0, offset).Format("2006-01-02") }
	stamp = func(offset, hour int) string {
		d := now.AddDate(0, 0, offset)
		return time.Date(d.Year(), d.Month(), d.Day(), hour, 0, 0, 0, time.UTC).Format(time.RFC3339)
	}
	return day, stamp
}

// Seed fills an empty store. Seeding twice appends more outbox rows, so it is for a fresh store only.
// Everything derives from now except the rows the store stamps itself (optimistic outbox rows, last sync times), which carry the real time.
func Seed(ctx context.Context, st *store.Store, now time.Time) error {
	day, stamp := clocks(now)

	if err := st.SetMeta(ctx, store.MetaKeyMe, MeID); err != nil {
		return err
	}
	// The demo store never syncs, so it marks the timelog window itself or the timesheet would call every week unsynced.
	windowFrom, _ := store.TimelogWindow(now)
	if err := st.SetMeta(ctx, store.MetaKeyTimelogFrom, windowFrom); err != nil {
		return err
	}
	if err := st.Contacts().ReplaceAll(ctx, contacts); err != nil {
		return err
	}
	if err := st.Workflows().ReplaceAll(ctx, workflows); err != nil {
		return err
	}
	if err := st.Spaces().ReplaceAll(ctx, spaces); err != nil {
		return err
	}
	if err := st.Folders().ReplaceTree(ctx, folders); err != nil {
		return err
	}
	if err := st.CustomFields().ReplaceAll(ctx, []store.CustomField{{ID: budgetFieldID, Title: BudgetField, Type: "Duration"}}); err != nil {
		return err
	}

	var tasks []store.Task
	var mine []store.Task
	for i := 0; i < taskCount; i++ {
		// i picks the folder, row is the task's position inside it.
		// Keying the other cycles on row gives every folder all statuses, every assignee mix and some undated tasks.
		row := i / len(taskFolders)
		cs := statusCycle[row%len(statusCycle)]
		t := store.Task{
			ID:             fmt.Sprintf("IEAATASK%02d", i),
			Title:          verbs[i%len(verbs)] + " " + objects[(i/len(verbs)+i)%len(objects)],
			Description:    descriptions[i%len(descriptions)],
			Status:         cs.group,
			CustomStatusID: cs.id,
			Importance:     "Normal",
			Permalink:      fmt.Sprintf("https://www.wrike.com/open.htm?id=%d", 1200000+i),
			ParentIDs:      []string{taskFolders[i%len(taskFolders)]},
			CreatedDate:    stamp(-(30 + i%20), 9),
			UpdatedDate:    stamp(-(i % 12), 8+i%9),
		}
		if i%13 == 0 {
			t.Importance = "High"
		}
		// A followed task is one Ada is on, or one she chose to follow, every third of the others.
		t.FollowedByMe = row%3 != 1 || i%3 == 0
		switch row % 3 {
		case 0:
			t.ResponsibleIDs = []string{MeID}
		case 1:
			t.ResponsibleIDs = []string{"KUAAAAB1"}
		default:
			t.ResponsibleIDs = []string{MeID, "KUAAAAC1"}
		}
		if row%4 != 0 {
			// Every fourth row in a folder has no dates block, the rest are Planned with the due date after the start.
			t.Dates = &store.TaskDates{Type: store.DatesPlanned, Start: day(-(i % 9)), Due: day(-(i % 9) + 1 + i%11)}
		}
		if row%3 == 0 {
			mine = append(mine, t)
		}
		tasks = append(tasks, t)
	}
	// Two subtasks under "Fix auth retry loop", with no folder of their own the way a subtask made under a task has none,
	// a dependency into it and one out of it, and a couple of attachment counts, so the detail shows every relation it can.
	tasks[0].AttachmentCount, tasks[7].AttachmentCount = 2, 1
	// Budgets in minutes against the entries below: the first task well under, the second over, the fourth spot on, the seventh with no entries.
	for i, minutes := range map[int]string{0: "1200", 1: "60", 3: "360", 6: "480"} {
		tasks[i].CustomFields = []store.CustomFieldValue{{ID: budgetFieldID, Value: minutes}}
	}
	tasks[0].DependencyIDs = []string{"IEAADEP01", "IEAADEP02"}
	tasks[12].DependencyIDs = []string{"IEAADEP01"}
	tasks[18].DependencyIDs = []string{"IEAADEP02"}
	// Their ids continue the generated run, so they cannot collide with it whatever taskCount is.
	tasks = append(tasks,
		store.Task{ID: fmt.Sprintf("IEAATASK%02d", taskCount), Title: "Write the retry test", Status: "Active", CustomStatusID: "IEAAST11", Importance: "Normal",
			Description: retryTestDescription(tasks[5].Permalink),
			Permalink:   fmt.Sprintf("https://www.wrike.com/open.htm?id=%d", 1200000+taskCount), ResponsibleIDs: []string{"KUAAAAB1"}, SuperTaskIDs: []string{tasks[0].ID},
			CreatedDate: stamp(-4, 9), UpdatedDate: stamp(-2, 10)},
		store.Task{ID: fmt.Sprintf("IEAATASK%02d", taskCount+1), Title: "Add the backoff", Status: "Completed", CustomStatusID: "IEAAST15", Importance: "Normal",
			Permalink: fmt.Sprintf("https://www.wrike.com/open.htm?id=%d", 1200001+taskCount), ResponsibleIDs: []string{"KUAAAAB1"}, SuperTaskIDs: []string{tasks[0].ID},
			CreatedDate: stamp(-6, 9), UpdatedDate: stamp(-3, 10)})
	if err := st.Tasks().Upsert(ctx, tasks); err != nil {
		return err
	}
	// The demo shows no unsynced thread, every task there is as the seed made it.
	for _, t := range tasks {
		if err := st.Tasks().MarkThreadRead(ctx, t.ID, now.UTC().Format(time.RFC3339)); err != nil {
			return err
		}
	}
	if err := st.Dependencies().ReplaceForTask(ctx, tasks[0].ID, []store.Dependency{
		{ID: "IEAADEP01", PredecessorID: tasks[12].ID, SuccessorID: tasks[0].ID, RelationType: "FinishToStart", LagMinutes: 960},
		{ID: "IEAADEP02", PredecessorID: tasks[0].ID, SuccessorID: tasks[18].ID, RelationType: "StartToStart"},
	}); err != nil {
		return err
	}

	// A comment enters the demo's cache when it was written, the way a poll soon after would stamp it, so the inbox marker below reads right.
	clock := func(rfc string) {
		at, _ := time.Parse(time.RFC3339, rfc)
		st.Now = func() time.Time { return at }
	}
	for i, t := range tasks {
		row := i / len(taskFolders)
		if row%3 != 1 {
			continue
		}
		comments := []store.Comment{
			{ID: fmt.Sprintf("IEAACMT%02da", i), TaskID: t.ID, AuthorID: "KUAAAAB1", Text: "Reproduced on staging, logs attached in the thread.", CreatedDate: stamp(-1, 15)},
			{ID: fmt.Sprintf("IEAACMT%02db", i), TaskID: t.ID, AuthorID: MeID, Text: "Taking this one.", CreatedDate: stamp(-3, 11)},
		}
		clock(stamp(-1, 15))
		if err := st.Comments().ReplaceForTask(ctx, t.ID, comments); err != nil {
			return err
		}
	}
	// Three comments by other people on followed tasks the loop above left alone, for the inbox:
	// a mention of Ada, one to the assignees of a task she is on, and a plain one.
	// The seen marker sits between them, so the two later ones are unread and the bar shows the count.
	for _, cm := range []store.Comment{
		{ID: "IEAACMTI1", TaskID: tasks[2].ID, AuthorID: "KUAAAAC1", Text: "@Ada Nowak the staging run is green, can you check the retry counts?", CreatedDate: stamp(0, 9), Mentions: []string{MeID}},
		{ID: "IEAACMTI2", TaskID: tasks[4].ID, AuthorID: "KUAAAAD1", Text: "@assignees the deploy window moved to Thursday.", CreatedDate: stamp(-1, 17), Mentions: []string{"@assignees"}},
		{ID: "IEAACMTI3", TaskID: tasks[13].ID, AuthorID: "KUAAAAE1", Text: "Leaving the old flag in place until the mobile build ships.", CreatedDate: stamp(-1, 8)},
	} {
		clock(cm.CreatedDate)
		if err := st.Comments().ReplaceForTask(ctx, cm.TaskID, []store.Comment{cm}); err != nil {
			return err
		}
	}
	// A mention of Ada's group on a task she neither follows nor is on, the group alone brings it into the inbox.
	clock(stamp(-1, 12))
	if _, err := st.Comments().UpsertCached(ctx, []store.Comment{{ID: "IEAACMTI4", TaskID: tasks[7].ID, AuthorID: "KUAAAAD1",
		Text: "@Platform team the build is green again, the retry change can go out.", CreatedDate: stamp(-1, 12), Mentions: []string{store.GroupMentionPrefix + "Platform team"}}}); err != nil {
		return err
	}
	st.Now = func() time.Time { return now }
	if err := st.SetMeta(ctx, store.MetaKeyInboxSeenTo, stamp(-1, 16)); err != nil {
		return err
	}

	// Three weeks of my time on my tasks, weekdays only, so the timesheet has totals to show.
	var logs []store.Timelog
	// The wordings rotate over a task's entries, so the note field of the log time box has a few to step through.
	notes := []string{"Pairing on the fix", "Review and retest", "Writing tests", ""}
	seen := map[string]int{}
	n := 0
	for offset := -21; offset <= 0; offset++ {
		d := now.AddDate(0, 0, offset)
		if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
			continue
		}
		for j := 0; j < 2; j++ {
			task := mine[n%len(mine)]
			n++
			logs = append(logs, store.Timelog{
				ID:          fmt.Sprintf("IEAATLOG%03d", len(logs)),
				TaskID:      task.ID,
				UserID:      MeID,
				TrackedDate: d.Format("2006-01-02"),
				Comment:     notes[seen[task.ID]%len(notes)],
				Hours:       []float64{1.5, 2, 0.5, 3}[len(logs)%4],
				CreatedDate: stamp(offset, 17),
				UpdatedDate: stamp(offset, 17),
			})
			seen[task.ID]++
		}
	}
	// One locked entry so the refusal path is visible.
	logs[0].LockStatus = "Locked"
	if err := st.Timelogs().Upsert(ctx, logs); err != nil {
		return err
	}

	cursor := now.UTC().Format(time.RFC3339)
	for _, sc := range []store.Scope{
		{ID: store.ScopeKindMe, Kind: store.ScopeKindMe, Title: "My tasks", Followed: true},
		{ID: SpacePlatform, Kind: store.ScopeKindSpace, Title: "Platform", Followed: true},
		{ID: SpaceMobile, Kind: store.ScopeKindSpace, Title: "Mobile", Followed: true},
	} {
		if err := st.Scopes().Upsert(ctx, sc); err != nil {
			return err
		}
		// ApplyPage with no tasks and a cursor is how a scope gets marked as synced.
		if err := st.Tasks().ApplyPage(ctx, sc.ID, nil, cursor); err != nil {
			return err
		}
	}

	// Outbox: two failures and a comment retrying after a failure, so the markers and the issues screen have content.
	// A failed update never rolls back its optimistic write.
	// The target status must stay in the same group as the task's own Status, or the row would fail its own consistency check forever.
	id, err := st.Outbox().EnqueueTaskUpdate(ctx, tasks[1].ID, store.TaskUpdatePayload{CustomStatusID: "IEAAST13"})
	if err != nil {
		return err
	}
	if err := st.Outbox().Fail(ctx, id, "wrike: 404 Task not found"); err != nil {
		return err
	}
	id, err = st.Outbox().EnqueueTimelogCreate(ctx, tasks[2].ID, MeID, store.TimelogCreatePayload{Hours: 1, TrackedDate: day(-8)})
	if err != nil {
		return err
	}
	if err := st.Outbox().Fail(ctx, id, "wrike: 400 Timesheet is locked"); err != nil {
		return err
	}
	id, err = st.Outbox().EnqueueComment(ctx, tasks[0].ID, MeID, "Queued while offline.")
	if err != nil {
		return err
	}
	if err := st.Outbox().Reschedule(ctx, id, "dial tcp: connect: connection refused", now.Add(5*time.Minute).UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	return seedHistory(ctx, st, now, tasks, day, stamp)
}

// seedHistory leaves a handful of writes that went out over the last days, so the changes screen has rows under the queue.
// Each one is queued against the task's earlier state and completed with the task as the seed has it,
// so the lists and the goldens that show the task are the same with or without this.
// The store clock moves for each row so the times spread over the days, and is put back at the end.
// Oldest first, the screen orders the history by row id.
func seedHistory(ctx context.Context, st *store.Store, now time.Time, tasks []store.Task, day func(int) string, stamp func(int, int) string) error {
	prevNow, prevSource := st.Now, st.Source
	defer func() { st.Now, st.Source = prevNow, prevSource }()
	at := func(d time.Duration) { st.Now = func() time.Time { return now.Add(d) } }
	change := func(t store.Task, p store.TaskUpdatePayload, before func(*store.Task)) error {
		old := t
		before(&old)
		if err := st.Tasks().Upsert(ctx, []store.Task{old}); err != nil {
			return err
		}
		id, err := st.Outbox().EnqueueTaskUpdate(ctx, t.ID, p)
		if err != nil {
			return err
		}
		return st.Outbox().CompleteTask(ctx, id, t)
	}

	at(-5 * 24 * time.Hour)
	if err := change(tasks[46], store.TaskUpdatePayload{Importance: "Normal"}, func(t *store.Task) { t.Importance = "High" }); err != nil {
		return err
	}
	if err := change(tasks[46], store.TaskUpdatePayload{Dates: tasks[46].Dates}, func(t *store.Task) { t.Dates = nil }); err != nil {
		return err
	}
	at(-4 * 24 * time.Hour)
	// Logged time sits on my own tasks, the rule the seed keeps everywhere, so the entry goes on one of mine.
	id, err := st.Outbox().EnqueueTimelogCreate(ctx, tasks[36].ID, MeID, store.TimelogCreatePayload{Hours: 1.5, TrackedDate: day(-10), Comment: "Pairing on the fix"})
	if err != nil {
		return err
	}
	if err := st.Outbox().CompleteTimelog(ctx, id, store.Timelog{ID: "IEAATLOGH1", TaskID: tasks[36].ID, UserID: MeID, TrackedDate: day(-10),
		Comment: "Pairing on the fix", Hours: 1.5, CreatedDate: stamp(-4, 17), UpdatedDate: stamp(-4, 17)}); err != nil {
		return err
	}
	at(-3 * 24 * time.Hour)
	id, err = st.Outbox().EnqueueComment(ctx, tasks[46].ID, MeID, "Wrong task, sorry.")
	if err != nil {
		return err
	}
	if err := st.Outbox().Discard(ctx, id); err != nil {
		return err
	}
	at(-2 * 24 * time.Hour)
	if err := change(tasks[27], store.TaskUpdatePayload{Title: tasks[27].Title}, func(t *store.Task) { t.Title = "Check the config loader" }); err != nil {
		return err
	}
	at(-26 * time.Hour)
	id, err = st.Outbox().EnqueueComment(ctx, tasks[28].ID, MeID, "Moved it along, the fix is on staging.")
	if err != nil {
		return err
	}
	if err := st.Outbox().CompleteComment(ctx, id, store.Comment{ID: "IEAACMTH1", TaskID: tasks[28].ID, AuthorID: MeID,
		Text: "Moved it along, the fix is on staging.", CreatedDate: stamp(-1, 10)}); err != nil {
		return err
	}
	// The newest one came from a command, the way an agent moves a task.
	at(-2 * time.Hour)
	st.Source = store.SourceCLI
	return change(tasks[28], store.TaskUpdatePayload{CustomStatusID: "IEAAST12", Status: "Active"}, func(t *store.Task) { t.CustomStatusID = "IEAAST11" })
}
