package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

type TaskRepo interface {
	Upsert(ctx context.Context, tasks []Task) error
	ApplyPage(ctx context.Context, scopeID string, tasks []Task, cursor string) error
	Get(ctx context.Context, id string) (Task, error)
	Delete(ctx context.Context, ids ...string) error
	// PruneExcept deletes every task outside keep, except local creates and tasks reached in the last ReachKeepDays.
	PruneExcept(ctx context.Context, keep []string) (int64, error)
	// MarkOpened records the open and renews the reach stamp of a reached task, a pulled task gets none.
	MarkOpened(ctx context.Context, id, openedAt string) error
	RecentlyOpenedIDs(ctx context.Context, since string, limit int) ([]string, error)
	// MarkThreadRead records a per task read of the thread, the detail tells a thread never read by the empty stamp.
	MarkThreadRead(ctx context.Context, id, at string) error
	// StaleThreadIDs lists up to limit stamped tasks whose updated date is later than the stamp, the latest change first.
	// A change to the thread moves the task's updated date, so these are the threads to read again, a set bounded by the tasks read before.
	StaleThreadIDs(ctx context.Context, limit int) ([]string, error)
	Search(ctx context.Context, query string, limit int) ([]Task, error)
	ListInFolder(ctx context.Context, folderID string) ([]Task, error)
	ListForResponsible(ctx context.Context, contactID string) ([]Task, error)
	// CountOpenForResponsible is how many of a person's tasks are neither completed nor cancelled, the number next to My tasks in the sidebar.
	CountOpenForResponsible(ctx context.Context, contactID string) (int, error)
	// Subtasks lists the tasks that name the given one as a super task, in list order.
	Subtasks(ctx context.Context, superID string) ([]Task, error)
	// ByIDs returns the cached tasks among the ids in list order, an unknown id is left out.
	ByIDs(ctx context.Context, ids []string) ([]Task, error)
	FindByTitle(ctx context.Context, fragment string, limit int) ([]Task, error)
	ByPermalinkID(ctx context.Context, numeric string) (Task, error)
	// ByPermalinkIDs returns the cached tasks among the numbers from their links, in list order, an unknown number is left out.
	ByPermalinkIDs(ctx context.Context, numerics []string) ([]Task, error)
	// UpsertReached writes tasks fetched from outside the followed scopes and stamps them with at, one transaction.
	UpsertReached(ctx context.Context, tasks []Task, at string) error
	// ReachedIDs lists the stamped tasks, only those opened since openedSince when it is not empty.
	ReachedIDs(ctx context.Context, openedSince string) ([]string, error)
	// MissingReferencedIDs lists up to limit ids the cache lacks that an entry of userID tracked since the given day names,
	// or a relation of a task without a stamp, so a reach of them is one hop from what the user follows and never crawls a foreign plan.
	MissingReferencedIDs(ctx context.Context, userID, since string, limit int) ([]string, error)
	// ByRef reads the task a reference names, by id or by the number from its link.
	ByRef(ctx context.Context, ref TaskRef) (Task, error)
}

// ReachKeepDays is how long a reached task stays in the cache after the last reach or open.
const ReachKeepDays = 30

func (s *Store) Tasks() TaskRepo { return taskRepo{w: s.writer, r: s.reader, now: s.Now} }

type taskRepo struct {
	w, r *sql.DB
	now  func() time.Time
}

// A Backlog task has a dates block with a type and no dates at all, see https://developers.wrike.com/api/v4/tasks/.
// Written as an empty string a missing due date would sort ahead of every real one, so an empty end reaches the column as NULL.
func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// reachedAt stamps the rows the statement creates and leaves the rows already there alone, see UpsertReached.
// clearStamp drops the stamp of a row that is already there, what a scope pull does, see ApplyPage.
func upsertTasksTx(ctx context.Context, tx *sql.Tx, tasks []Task, reachedAt string, clearStamp bool) error {
	for _, t := range tasks {
		var dType, dStart, dDue any
		var dDur any
		if t.Dates != nil {
			dDur = t.Dates.Duration
			dType, dStart, dDue = nullIfEmpty(t.Dates.Type), nullIfEmpty(t.Dates.Start), nullIfEmpty(t.Dates.Due)
		}
		// The API answers the Effort field only when asked, a write's answer or a by id read without it carries nil,
		// so NULL keeps what the pull read instead of wiping it, where the other columns take the new value.
		var eMode, eMinutes any
		if t.Effort != nil {
			eMode, eMinutes = t.Effort.Mode, t.Effort.TotalMinutes
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO tasks (id, title, description, description_plain, status,
				custom_status_id, importance, permalink, dates_type, dates_duration,
				dates_start, dates_due, created_date, updated_date, attachment_count, followed_by_me, reached_at,
				effort_mode, effort_minutes)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, ''), ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				title = excluded.title, description = excluded.description,
				description_plain = excluded.description_plain, status = excluded.status,
				custom_status_id = excluded.custom_status_id, importance = excluded.importance,
				permalink = excluded.permalink, dates_type = excluded.dates_type,
				dates_duration = excluded.dates_duration, dates_start = excluded.dates_start,
				dates_due = excluded.dates_due, created_date = excluded.created_date,
				updated_date = excluded.updated_date, attachment_count = excluded.attachment_count,
				followed_by_me = excluded.followed_by_me,
				reached_at = CASE WHEN ? THEN NULL ELSE reached_at END,
				effort_mode = COALESCE(excluded.effort_mode, effort_mode),
				effort_minutes = COALESCE(excluded.effort_minutes, effort_minutes)`,
			t.ID, t.Title, t.Description, StripHTML(t.Description), t.Status,
			t.CustomStatusID, t.Importance, t.Permalink, dType, dDur,
			dStart, dDue, t.CreatedDate, t.UpdatedDate, t.AttachmentCount, t.FollowedByMe, reachedAt, eMode, eMinutes, clearStamp); err != nil {
			return err
		}
		// The values come with every read that can carry them, so a task without the key has none and the rows go.
		if _, err := tx.ExecContext(ctx, `DELETE FROM task_custom_fields WHERE task_id = ?`, t.ID); err != nil {
			return err
		}
		for _, cf := range t.CustomFields {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO task_custom_fields (task_id, field_id, value) VALUES (?, ?, ?)`, t.ID, cf.ID, cf.Value); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM task_responsibles WHERE task_id = ?`, t.ID); err != nil {
			return err
		}
		for _, c := range t.ResponsibleIDs {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO task_responsibles (task_id, contact_id) VALUES (?, ?)`, t.ID, c); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM task_parents WHERE task_id = ?`, t.ID); err != nil {
			return err
		}
		for _, f := range t.ParentIDs {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO task_parents (task_id, folder_id) VALUES (?, ?)`, t.ID, f); err != nil {
				return err
			}
		}
		if err := replaceJoinRows(ctx, tx, "task_supertasks", "super_id", t.ID, t.SuperTaskIDs); err != nil {
			return err
		}
		if err := replaceJoinRows(ctx, tx, "task_dependencies", "dependency_id", t.ID, t.DependencyIDs); err != nil {
			return err
		}
	}
	return nil
}

func replaceJoinRows(ctx context.Context, tx *sql.Tx, table, column, taskID string, ids []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE task_id = ?`, taskID); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO `+table+` (task_id, `+column+`) VALUES (?, ?)`, taskID, id); err != nil {
			return err
		}
	}
	return nil
}

func (t taskRepo) Upsert(ctx context.Context, tasks []Task) error {
	return t.ApplyPage(ctx, "", tasks, "")
}

// ApplyPage writes one pulled page.
// A non empty cursor marks the final page of a pull and advances the scope in the same transaction,
// so a crash can never leave a cursor ahead of its data.
func (t taskRepo) ApplyPage(ctx context.Context, scopeID string, tasks []Task, cursor string) error {
	tx, err := t.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// A task a followed scope lists is a normal task from then on, the reach stamp would only keep re-reading it.
	// The drain's upsert of a write's answer comes without a scope and leaves the stamp alone.
	if err := upsertTasksTx(ctx, tx, tasks, "", scopeID != ""); err != nil {
		return err
	}
	if cursor != "" {
		res, err := tx.ExecContext(ctx, `
			UPDATE scopes SET cursor = ?,
				last_synced_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
			WHERE scope_id = ?`, cursor, scopeID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("store: unknown scope %s", scopeID)
		}
	}
	return tx.Commit()
}

func (t taskRepo) Get(ctx context.Context, id string) (Task, error) {
	row := t.r.QueryRowContext(ctx, `
		SELECT id, title, description, description_plain, status, custom_status_id,
		       importance, permalink, dates_type, dates_duration, dates_start,
		       dates_due, created_date, updated_date, COALESCE(last_opened_at, ''), COALESCE(thread_read_at, ''), attachment_count,
		       followed_by_me, effort_mode, effort_minutes
		FROM tasks WHERE id = ?`, id)
	var task Task
	var dType, dStart, dDue, eMode sql.NullString
	var dDur, eMinutes sql.NullInt64
	err := row.Scan(&task.ID, &task.Title, &task.Description, &task.DescriptionPlain,
		&task.Status, &task.CustomStatusID, &task.Importance, &task.Permalink,
		&dType, &dDur, &dStart, &dDue, &task.CreatedDate, &task.UpdatedDate,
		&task.LastOpenedAt, &task.ThreadReadAt, &task.AttachmentCount, &task.FollowedByMe, &eMode, &eMinutes)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	if dType.Valid {
		task.Dates = &TaskDates{
			Type:     dType.String,
			Duration: int(dDur.Int64),
			Start:    dStart.String,
			Due:      dDue.String,
		}
	}
	if eMode.Valid {
		task.Effort = &TaskEffort{Mode: eMode.String, TotalMinutes: int(eMinutes.Int64)}
	}
	task.CustomFields, err = t.customFieldValues(ctx, id)
	if err != nil {
		return Task{}, err
	}
	task.ResponsibleIDs, err = t.stringColumn(ctx,
		`SELECT contact_id FROM task_responsibles WHERE task_id = ? ORDER BY contact_id`, id)
	if err != nil {
		return Task{}, err
	}
	task.ParentIDs, err = t.stringColumn(ctx,
		`SELECT folder_id FROM task_parents WHERE task_id = ? ORDER BY folder_id`, id)
	if err != nil {
		return Task{}, err
	}
	task.SuperTaskIDs, err = t.stringColumn(ctx,
		`SELECT super_id FROM task_supertasks WHERE task_id = ? ORDER BY super_id`, id)
	if err != nil {
		return Task{}, err
	}
	task.DependencyIDs, err = t.stringColumn(ctx,
		`SELECT dependency_id FROM task_dependencies WHERE task_id = ? ORDER BY dependency_id`, id)
	if err != nil {
		return Task{}, err
	}
	return task, nil
}

// customFieldValues are the task's values ordered by field id, nil when it has none.
func (t taskRepo) customFieldValues(ctx context.Context, taskID string) ([]CustomFieldValue, error) {
	rows, err := t.r.QueryContext(ctx, `SELECT field_id, value FROM task_custom_fields WHERE task_id = ? ORDER BY field_id`, taskID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []CustomFieldValue
	for rows.Next() {
		var cf CustomFieldValue
		if err := rows.Scan(&cf.ID, &cf.Value); err != nil {
			return nil, err
		}
		out = append(out, cf)
	}
	return out, rows.Err()
}

func (t taskRepo) stringColumn(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := t.r.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (t taskRepo) Delete(ctx context.Context, ids ...string) error {
	tx, err := t.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PruneExcept implements the deletion sweep.
// The keep set goes through a temp table because an IN list has a practical size limit
// and a followed account can hold tens of thousands of tasks.
func (t taskRepo) PruneExcept(ctx context.Context, keep []string) (int64, error) {
	tx, err := t.w.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx,
		`CREATE TEMP TABLE keep_ids (id TEXT PRIMARY KEY)`); err != nil {
		return 0, err
	}
	for _, id := range keep {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO keep_ids (id) VALUES (?)`, id); err != nil {
			return 0, err
		}
	}
	// A local task is a create still in the outbox, Wrike has never listed it and the sweep must not take it for a deleted one.
	// A reached task sits in no scope, so no keep list ever names it, the stamp is what keeps it for ReachKeepDays.
	since := t.now().UTC().AddDate(0, 0, -ReachKeepDays).Format(time.RFC3339)
	res, err := tx.ExecContext(ctx,
		`DELETE FROM tasks WHERE id NOT IN (SELECT id FROM keep_ids) AND id NOT LIKE ? AND COALESCE(reached_at, '') < ?`,
		LocalIDPrefix+"%", since)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE keep_ids`); err != nil {
		return 0, err
	}
	return n, tx.Commit()
}

func (t taskRepo) MarkOpened(ctx context.Context, id, openedAt string) error {
	res, err := t.w.ExecContext(ctx,
		`UPDATE tasks SET last_opened_at = ?, reached_at = CASE WHEN reached_at IS NULL THEN NULL ELSE ? END WHERE id = ?`,
		openedAt, openedAt, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// An empty stamp clears the read, as NULL, so StaleThreadIDs does not take the task for one read before anything.
func (t taskRepo) MarkThreadRead(ctx context.Context, id, at string) error {
	_, err := t.w.ExecContext(ctx, `UPDATE tasks SET thread_read_at = NULLIF(?, '') WHERE id = ?`, at, id)
	return err
}

func (t taskRepo) StaleThreadIDs(ctx context.Context, limit int) ([]string, error) {
	// Both columns hold RFC 3339 in UTC, so the string compare is a time compare.
	// A local task has no thread on the server yet, see RecentlyOpenedIDs.
	// The condition names thread_read_at IS NOT NULL as the partial index does, so the walk stays off the unstamped tasks.
	return t.stringColumn(ctx, `
		SELECT id FROM tasks WHERE thread_read_at IS NOT NULL AND updated_date > thread_read_at AND id NOT LIKE ?
		ORDER BY updated_date DESC LIMIT ?`, LocalIDPrefix+"%", limit)
}

// UpsertReached stamps only the rows it creates.
// The callers decide that a task is not cached before the request, and a scope pull can land in between,
// so a row that is already there is a task a scope lists, or a reached one with a stamp of its own, and keeps what it has.
func (t taskRepo) UpsertReached(ctx context.Context, tasks []Task, at string) error {
	tx, err := t.w.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := upsertTasksTx(ctx, tx, tasks, at, false); err != nil {
		return err
	}
	return tx.Commit()
}

func (t taskRepo) ByRef(ctx context.Context, ref TaskRef) (Task, error) {
	if ref.Kind == RefNumber {
		return t.ByPermalinkID(ctx, ref.Value)
	}
	return t.Get(ctx, ref.Value)
}

func (t taskRepo) ReachedIDs(ctx context.Context, openedSince string) ([]string, error) {
	return t.stringColumn(ctx, `
		SELECT id FROM tasks WHERE reached_at IS NOT NULL AND (? = '' OR COALESCE(last_opened_at, '') >= ?)
		ORDER BY id`, openedSince, openedSince)
}

func (t taskRepo) MissingReferencedIDs(ctx context.Context, userID, since string, limit int) ([]string, error) {
	// An edge or a super link counts only from a task without a stamp, the relations of a reached task are not followed.
	// A time entry counts only inside the window the pull keeps current: the rows of other people a thread refresh stored,
	// and the user's own rows older than the window, outlive their tasks and would bring an unfollowed task back for good.
	return t.stringColumn(ctx, `
		SELECT ref FROM (
			SELECT task_id AS ref FROM timelogs WHERE user_id = ? AND tracked_date >= ?
			UNION SELECT d.predecessor_id FROM dependencies d JOIN tasks t ON t.id = d.successor_id AND t.reached_at IS NULL
			UNION SELECT d.successor_id FROM dependencies d JOIN tasks t ON t.id = d.predecessor_id AND t.reached_at IS NULL
			UNION SELECT s.super_id FROM task_supertasks s JOIN tasks t ON t.id = s.task_id AND t.reached_at IS NULL
		) WHERE ref NOT IN (SELECT id FROM tasks) AND ref NOT LIKE ?
		ORDER BY ref LIMIT ?`, userID, since, LocalIDPrefix+"%", limit)
}

func (t taskRepo) RecentlyOpenedIDs(ctx context.Context, since string, limit int) ([]string, error) {
	// A local task has no thread on the server yet, asking for it would answer 404 and delete the task.
	return t.stringColumn(ctx, `
		SELECT id FROM tasks WHERE last_opened_at >= ? AND id NOT LIKE ?
		ORDER BY last_opened_at DESC LIMIT ?`, since, LocalIDPrefix+"%", limit)
}

// Search runs the user's words as quoted FTS terms, the last one as a prefix.
// Quoting is what keeps FTS5 operators in user input from being parsed as syntax.
func (t taskRepo) Search(ctx context.Context, query string, limit int) ([]Task, error) {
	terms := strings.Fields(query)
	if len(terms) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 50
	}
	var m strings.Builder
	for i, term := range terms {
		if i > 0 {
			m.WriteByte(' ')
		}
		m.WriteByte('"')
		m.WriteString(strings.ReplaceAll(term, `"`, `""`))
		m.WriteByte('"')
	}
	m.WriteByte('*')
	matchIDs, err := t.stringColumn(ctx, `
		SELECT tasks.id FROM tasks_fts
		JOIN tasks ON tasks.rowid = tasks_fts.rowid
		WHERE tasks_fts MATCH ? ORDER BY tasks_fts.rank LIMIT ?`, m.String(), limit)
	if err != nil {
		return nil, err
	}
	var out []Task
	for _, id := range matchIDs {
		task, err := t.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, task)
	}
	return out, nil
}

// The list queries skip the description columns on purpose: a folder can hold thousands of tasks and the list never shows them.
const taskListColumns = `t.id, t.title, t.status, t.custom_status_id, t.importance, t.permalink,
	t.dates_type, t.dates_duration, t.dates_start, t.dates_due, t.created_date, t.updated_date,
	COALESCE(t.last_opened_at, ''), COALESCE(t.thread_read_at, ''), t.followed_by_me,
	COALESCE((SELECT GROUP_CONCAT(contact_id) FROM task_responsibles r WHERE r.task_id = t.id), ''),
	COALESCE((SELECT GROUP_CONCAT(folder_id) FROM task_parents p WHERE p.task_id = t.id), '')`

// doneStatuses are the status groups of a finished task, the list order and the sidebar's count read the same ones.
const doneStatuses = `('Completed', 'Cancelled')`

// Open tasks first, then by due date with undated tasks after dated ones, newest change first inside a day.
// NULLIF covers a database written before the empty due date became a NULL, where the column still holds an empty string.
const taskListOrder = `ORDER BY CASE WHEN t.status IN ` + doneStatuses + ` THEN 1 ELSE 0 END,
	NULLIF(t.dates_due, '') IS NULL, NULLIF(t.dates_due, ''), t.updated_date DESC`

// A task in two folders of the tree has two task_parents rows, the IN keeps its id once without the sort of whole rows a DISTINCT needs.
// The CROSS JOIN makes SQLite walk the tree's folders and read their rows through the folder index,
// the planner's own choice scans every task_parents row of the cache for each list,
// five times the time for a folder or a project at sixty thousand tasks, while a space that holds all of them lists a tenth faster that way.
func (t taskRepo) ListInFolder(ctx context.Context, folderID string) ([]Task, error) {
	return t.list(ctx, `
		WITH RECURSIVE tree(id) AS (
			SELECT ?
			UNION
			SELECT fc.child_id FROM folder_children fc JOIN tree ON fc.parent_id = tree.id
		)
		SELECT `+taskListColumns+` FROM tasks t
		WHERE t.id IN (SELECT tp.task_id FROM tree CROSS JOIN task_parents tp ON tp.folder_id = tree.id)
		`+taskListOrder, folderID)
}

func (t taskRepo) Subtasks(ctx context.Context, superID string) ([]Task, error) {
	return t.list(ctx, `
		SELECT `+taskListColumns+` FROM tasks t
		JOIN task_supertasks ts ON ts.task_id = t.id
		WHERE ts.super_id = ? `+taskListOrder, superID)
}

func (t taskRepo) ByIDs(ctx context.Context, ids []string) ([]Task, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return t.list(ctx, `
		SELECT `+taskListColumns+` FROM tasks t
		WHERE t.id IN (?`+strings.Repeat(", ?", len(ids)-1)+`) `+taskListOrder, args...)
}

func (t taskRepo) ListForResponsible(ctx context.Context, contactID string) ([]Task, error) {
	return t.list(ctx, `
		SELECT `+taskListColumns+` FROM tasks t
		JOIN task_responsibles tr ON tr.task_id = t.id
		WHERE tr.contact_id = ? `+taskListOrder, contactID)
}

// A count, the sidebar reads it on every sync cycle that changed a task, and the tasks of one person can run into thousands.
func (t taskRepo) CountOpenForResponsible(ctx context.Context, contactID string) (int, error) {
	var n int
	err := t.r.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM tasks t
		JOIN task_responsibles tr ON tr.task_id = t.id
		WHERE tr.contact_id = ? AND t.status NOT IN `+doneStatuses, contactID).Scan(&n)
	return n, err
}

// FindByTitle is the lookup behind a title fragment on the command line.
// It is a plain substring on the folded title, the search index would match descriptions too.
// SQLite folds each title through title_contains, so the list order and the limit apply to the matches alone.
func (t taskRepo) FindByTitle(ctx context.Context, fragment string, limit int) ([]Task, error) {
	want := FoldTitle(fragment)
	// A fragment of only combining marks folds to empty, which every title contains, and SQLite reads a negative limit as none.
	if want == "" || limit <= 0 {
		return nil, nil
	}
	ids, err := t.stringColumn(ctx, `SELECT t.id FROM tasks t WHERE title_contains(t.title, ?) `+taskListOrder+` LIMIT ?`, want, limit)
	if err != nil {
		return nil, err
	}
	out := make([]Task, 0, len(ids))
	for _, id := range ids {
		task, err := t.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, task)
	}
	return out, nil
}

// ByPermalinkIDs is ByPermalinkID for several numbers in one statement.
// No index serves a match on the end of the permalink, so each lookup reads the whole table,
// and one statement for all the links of a description is one such read instead of one per link.
func (t taskRepo) ByPermalinkIDs(ctx context.Context, numerics []string) ([]Task, error) {
	if len(numerics) == 0 {
		return nil, nil
	}
	args := make([]any, len(numerics))
	for i, n := range numerics {
		args[i] = n
	}
	return t.list(ctx, `
		SELECT `+taskListColumns+` FROM tasks t
		WHERE instr(t.permalink, 'open.htm?id=') > 0
		AND substr(t.permalink, instr(t.permalink, 'open.htm?id=') + 12) IN (?`+strings.Repeat(", ?", len(numerics)-1)+`) `+taskListOrder, args...)
}

// ByPermalinkID finds the task whose permalink ends in open.htm?id=<numeric>, the caller passes digits only.
// The suffix is matched because the numeric id is the one in links, the API carries it only inside the permalink and in the id conversion call, see https://developers.wrike.com/api/v4/ids/.
// The host differs per data center.
func (t taskRepo) ByPermalinkID(ctx context.Context, numeric string) (Task, error) {
	var id string
	err := t.r.QueryRowContext(ctx, `SELECT t.id FROM tasks t WHERE t.permalink LIKE '%open.htm?id=' || ? ESCAPE '\' LIMIT 1`, numeric).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	return t.Get(ctx, id)
}

func (t taskRepo) list(ctx context.Context, query string, args ...any) ([]Task, error) {
	rows, err := t.r.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Task
	// One row value for the whole scan, a value declared inside the loop escapes to the heap through Scan and costs an allocation for every row of a long list.
	var task Task
	var dType, dStart, dDue sql.NullString
	var dDur sql.NullInt64
	var resp, parents string
	for rows.Next() {
		task = Task{}
		if err := rows.Scan(&task.ID, &task.Title, &task.Status, &task.CustomStatusID, &task.Importance,
			&task.Permalink, &dType, &dDur, &dStart, &dDue, &task.CreatedDate, &task.UpdatedDate,
			&task.LastOpenedAt, &task.ThreadReadAt, &task.FollowedByMe, &resp, &parents); err != nil {
			return nil, err
		}
		if dType.Valid {
			task.Dates = &TaskDates{Type: dType.String, Duration: int(dDur.Int64), Start: dStart.String, Due: dDue.String}
		}
		if resp != "" {
			task.ResponsibleIDs = strings.Split(resp, ",")
			sort.Strings(task.ResponsibleIDs)
		}
		if parents != "" {
			task.ParentIDs = strings.Split(parents, ",")
			sort.Strings(task.ParentIDs)
		}
		out = append(out, task)
	}
	return out, rows.Err()
}
