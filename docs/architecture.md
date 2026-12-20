# Architecture

One rule shapes the whole design: the UI never waits for the network.
Everything on screen is read from a local SQLite database.
A sync engine runs in the background, keeps that database up to date with Wrike and sends local changes back.

- [Modules](#modules)
- [What gets cached](#what-gets-cached)
- [The database](#the-database)
- [Getting changes from Wrike](#getting-changes-from-wrike)
- [Sending changes back](#sending-changes-back)
- [Conflicts](#conflicts)
- [Error handling](#error-handling)
- [Files on disk](#files-on-disk)
- [Testing](#testing)
- [Measuring](#measuring)

## Modules

```mermaid
flowchart LR
    ui["internal/ui<br>the interface"]
    cli["internal/cli<br>a command"]
    store[("internal/store<br>SQLite, the cache and the outbox")]
    syncer["internal/syncer<br>pulls and drains"]
    client["pkg/wrike<br>the REST client"]
    api["Wrike REST API v4"]
    ui <--> store
    cli <--> store
    store <--> syncer
    syncer <--> client
    client <--> api
    cli -- "one drain pass, a cycle or a fetch" --> syncer
    cli -. "internal/control, a unix socket" .-> ui
```

The interface's data flows in one line: ui <-> store <-> syncer <-> `pkg/wrike` <-> Wrike API.
A command reads and queues through the store the same way, and runs the engine itself for the one drain pass that sends its write, the cycle of `wrikery sync` or the fetch of a task the cache lacks.
The code is split into six parts with strict boundaries, plus four small packages, the config, the lock file helper, the atomic file writer and the embedded agent skill:

- `pkg/wrike` talks to the Wrike REST API v4: typed requests and responses, the auth header, a User-Agent that names the app and its version, paging, retries and rate limits.
  The package imports only the standard library and knows nothing about the rest of the app, which a depguard rule in `.golangci.yml` enforces.
  It could become a library of its own one day.
- `internal/store` is the SQLite layer: schema, migrations, queries, the search index and the outbox table.
  No HTTP, no UI code.
- `internal/syncer` is the only module that knows both sides.
  It pulls changes from Wrike into the store and sends the writes waiting in the outbox back to Wrike.
  It depends on a small interface that covers only the part of the client it needs, so its tests run against a fake.
- `internal/ui` is the bubbletea application.
  It reads from the store, writes user actions to the store and the outbox, and never talks to the network.
  When sync changes the store, the UI hears about it through a bubbletea message and refreshes.
  The task list owns the rows and their order, grouped or not, and two views draw them: the list with sections and a board with a column per workflow status and a lane per group.
  The board moves the list's own cursor, so there is one selection and no state to carry across when the shape changes.
  A mouse click is resolved in the root model: the layout names the pane under the pointer, the pane names the row on that line, and the cursor goes there through the function the keys use, so whatever follows a move follows a click.
  A double click is sent down the key path as enter, and nothing reads the mouse while a box or a field has the keys.
  A drag is a selection of screen cells, held inside the box the press landed in.
  It is drawn over the finished frame and its text is cut out of the same frame, so what is copied is what is shown.
- `internal/control` is the channel between a command and a running interface, a unix socket with one JSON line each way.
- `internal/cli` is the command line front end: one operation per run, on the same store and outbox as the TUI.
  It parses its own arguments with the standard library, resolves names against the cache, queues writes the way the TUI does and prints text or JSON.
  It imports the TUI's theme, its description renderer, the editor's markdown translation and the date words of the dates box, so both front ends look the same, write a description the same way and read a day the same way, and nothing flows the other way.
- `internal/config` loads the TOML config file, edits one key of it for the settings screen, and resolves the paths listed at the end.
- `internal/lockfile` is the flock helper the sync engine and the token renewal share, a lock the kernel releases when the holder dies.
- `internal/atomicfile` writes a file through a temporary one that is synced and renamed into place, the config file and the token file go through it.
- `skills` is the agent skill the repository ships under `skills/wrikery`, a package so that the `skill` command embeds the same files the skill installers read from the repository.

### Wiring

`cmd/wrikery` wires the parts together.
It loads the stored sign in through `internal/auth`, a permanent token or a browser session, hands the client a token source, builds the engine, starts the bubbletea program and forwards engine events into it as messages.
The UI gets a few callbacks (refresh, wake the outbox, verify a token, start a browser sign in), so it never imports the client or the engine.
A new sign in rebuilds the client and the engine, because the client holds the token source.
When arguments remain after the global flags, main hands them to `internal/cli` with the store, the config, the sign in check, the client constructor and the host resolver instead of starting the program.
A command appends to the same log file and never rotates it, the interface does the rotation at its start.

### The browser sign in

A browser session is the OAuth 2.0 authorization code flow: `internal/auth` listens on the port of the redirect URI, hands the browser Wrike's authorize page, exchanges the code it gets back and keeps the pair with the expiry and the host the token answer named.
The source renews the access token under five minutes before its expiry and after a 401, under a lock file beside the token file, and re-reads the stored session first, so a pair the other process renewed is adopted instead of a second refresh, which would leave one of them with a dead refresh token.
The stored session is the authority: a renewal that finds nothing there, or a permanent token, stops, so an interface still open after a sign out never writes the session back.
The refresh itself runs past the request's context, Wrike rotates the pair as it answers and a quit at that moment would lose the only live refresh token.

### The data center

Wrike serves accounts from more than one data center under a different host, so the first run with a token probes the known hosts, all at once so a host that does not answer costs the others nothing, and keeps the one that accepted the token in the store meta table.
A host the user picked on the sign in screen is probed alone and kept the same way.
Later runs read that host back instead of probing again, a browser session carries its host, and the `host` config key overrides all of them when set.
When nothing names a host and the probe fails at a start, no engine starts: an answer about the token opens the sign in screen, no answer puts the interface in offline mode with the reason, and `R` probes again.

### The control socket

A running interface listens on a unix socket next to the database, `wrikery.sock` beside the sync lock, and `internal/control` is the channel: one JSON request in, one JSON reply out, a connection per request.
`cmd/wrikery` owns the listener as it owns the engine forwarder, and turns a request into a `ui.ControlMsg` with a buffered reply channel that the model answers from its update loop, so `internal/ui` sees no socket.
Every send to the program runs on a goroutine of its own, because the program blocks while an external editor holds it, and a request nobody answers in five seconds is reported as busy and carries a deadline past which the model drops it.
The command reads for longer than that wait, so the busy answer reaches it instead of a timeout of its own.
A show request is the one that reads: the model answers it with the screen, the shape, the node the list is on, the task its action keys act on and the filter, also while a box is open, where every other request is refused, and `cmd/wrikery` puts that state on the reply.
A reload, what every write command and `wrikery sync` send when they are done, becomes the two messages the engine forwarder sends after a cycle and never reaches the model as a request, and it names the kinds it touched, a write the tasks, comments and time entries, a sync every kind.
A socket path has room for 104 bytes on macOS, so a long data directory gets a hashed name in a directory of the user's own under /tmp, made 0700 and checked, computed the same way on both sides.
The first interface keeps the socket, a second one logs that and runs without it, a file a crash left behind is removed before the bind, and the demo listens on a fixed name in the data directory.

## What gets cached

On the first run, and later from the settings screen, the user picks which spaces and projects to follow.
Only these are synced and searchable, which keeps the database small and the first sync short even on a larger Wrike account.
The user own tasks are always included, and anything outside the followed set can still be fetched on demand while online.

Cached entities:

- tasks with descriptions
- folders and projects, and spaces
- contacts
- comments and timelogs
- workflows, because custom statuses come from them
- the dependencies between tasks
- the account's custom field definitions and the custom field values of every task, for the time budget, which the config maps to one of them or to the Effort field of a task

The Effort field is read only when the config asks for it, since an account whose plan does not have it refuses every read that does.
The account call lists only the account workflows, so the reference pull also asks each space for the workflows it owns, since a task in such a space carries a status from one of those.
Search over task titles and descriptions uses FTS5, the full text search built into SQLite.

## The database

One SQLite file holds everything, with a table for each cached entity.
Most of the mapping is direct, so only three parts need explaining:

- tasks keep their dates in flat columns, with task_responsibles, task_parents, task_supertasks and task_dependencies as join tables.
  The subtasks of a task are the tasks that name it in task_supertasks, nothing is kept on the parent, because adding a subtask on Wrike leaves the parent's updatedDate alone and a list on the parent would go stale.
  A task also carries whether the user follows it, the flag the inbox reads.
- comments keep the text as the thread shows it, the users the comment mentions, a list of ids with `@assignees` and `@followers` for the group forms, read from the anchors of the HTML form before the text is stripped, and when the row entered the cache, set once and kept by every later write of the row.
  A user group in that list is kept by its name as the comment showed it, `@group:Name`, because Wrike writes a group mention with an id of its own form that no read maps back to the group (checked on the live account, a mention posted with the group's contact id comes back rewritten), and group_members holds the members of each group, with the contacts.
  An index on the creation date bounds the inbox query to its window, a year of comments on a large account is hundreds of thousands of rows.
  An index on the arrival time lets the unread count, read again after every sync cycle that changed a comment, walk only the rows that arrived after the seen marker.
- dependencies holds one row per edge between two tasks, predecessor, successor, relation type and lag, and either end can be a task outside the cache
- folders keep the project fields inline, with folder_children for the tree
- workflows keep custom_statuses in the order the API returns them
- custom_fields holds the account's field definitions and task_custom_fields a task's values, replaced on every write of the task: the task queries ask for the values and the read by id carries them unasked (checked on the live account), the answer to a write is taken to carry them too, and an absent key means the task has none.
  The Effort field sits in two columns of tasks and is kept when a write carries no Effort field, because the API answers it only when asked and the answer to an edit would otherwise wipe what the pull read.

The list queries fold both join tables into the row, so the list can be grouped by person or by folder without a second query.
Each reader connection keeps a page cache of 500 KiB.
SQLite's default of 2000 KiB adds five to ten megabytes to the interface at sixty thousand tasks, and the smaller cache costs nothing measurable in query time, the operating system's page cache serves the same pages.
The writer keeps the default, a spill in the middle of a page upsert costs more than the memory.

Timestamps are stored as UTC text in RFC3339 format.
Task start and due dates and the tracked date on a timelog keep the strings without a time zone that the API returns.

Search goes through tasks_fts, an index that SQLite triggers keep in step with the tasks table (see: https://sqlite.org/fts5.html ).
It cannot drift, no matter which code path writes a task.
Descriptions have their HTML stripped before they are stored, and the stripped text is indexed.

The smaller tables:

- scopes lists the followed spaces and projects, plus one row for the user's own tasks.
  Each row remembers how far the last sync got.
  Unfollowing a scope clears that memory, so following it again later pulls it from the start instead of asking only for the changes since the day it was dropped.
- pins lists the folders the sidebar can narrow itself to, local state that never goes to Wrike.
- meta is the key value table: the cursors, the account record, the host, the user id, the pull field set, the Effort flag, the start of the timelog window, and the inbox's seen marker, the arrival stamp of the newest row the user had on screen, a row is unread when it arrived after the marker.
  Arrival and not creation, because comments do not enter the cache in creation order: a task cached late, a task the user starts following, or a thread read on an open brings comments older than what was seen already, and those must still show as unread.
  The marker only moves forward, a second interface on the cache with an older list cannot star rows again, and a move to another person forgets it.
- outbox holds the queued writes, and for thirty days the sent and discarded ones, see [Sending changes back](#sending-changes-back).

## Getting changes from Wrike

### One cycle

The first sync fetches everything in the followed scopes.
After that the engine polls, every 60 seconds by default, and there is a key for a manual refresh.
A cycle runs these steps in this order, and the interface is told after each step that changed something, with the kinds it changed, the reference step says so every time it runs:

1. The account check, once per engine, see [The account record](#the-account-record).
2. The drain of the outbox, oldest write first.
3. The reference data, spaces, folders, contacts, workflows and custom field definitions, on a manual cycle and otherwise once an interval.
4. Each followed scope, the tasks whose updatedDate moved since the scope's cursor.
5. On a manual cycle the sweep, which drops the tasks no scope lists and no stamp keeps.
6. The user's own time entries of the current week and the eight before it.
7. Two account wide reads, the comments created and the time entries changed since their cursors.
8. The tasks opened in the last seven days, the whole thread for one never read, the dependencies for the others.
9. The stamped tasks whose updatedDate moved, their comments and time entries again.
10. The tasks outside the followed scopes that a time entry or a relation names, and a re-read of the ones fetched earlier.
11. The dependencies of the tasks that list an edge the cache does not have yet.

```mermaid
flowchart TD
    start(["a cycle: the poll timer, R or wrikery sync"]) --> home["the account check, once per engine"]
    home --> drain["drain the outbox, oldest first"]
    drain --> ref["reference data<br>manual cycle or once an interval"]
    ref --> scopes["each followed scope<br>tasks whose updatedDate moved since the cursor"]
    scopes --> sweep["the sweep, manual cycle only<br>drop what no scope lists and no stamp keeps"]
    sweep --> logs["own time entries<br>this week and the eight before"]
    logs --> wide["two account wide reads<br>comments created, time entries changed"]
    wide --> opened["tasks opened in the last seven days<br>the thread once, then the dependencies"]
    opened --> stale["stamped tasks whose updatedDate moved<br>comments and time entries again"]
    stale --> reach["tasks outside the scopes<br>named by a time entry or a relation"]
    reach --> deps["dependencies the cache lacks<br>two hundred tasks a cycle"]
    deps --> done(["an event per step that changed something"])
```

### The poll

A poll asks Wrike only for tasks whose updatedDate changed since the last sync.
The task search API supports that filter directly, so a poll with nothing new costs one small request per scope.
A change of the followed set asks the engine for a full cycle, the kind the refresh key asks for: a newly followed scope is pulled from the start, and the sweep after the scope pulls of such a cycle removes the tasks of an unfollowed scope, which is why a scope followed again later starts from scratch as well.
The task search also lists subtasks, including those with no folder of their own, and carries each task's super tasks, dependency ids and attachment count.
A name added to the set of fields the pulls ask for makes the next cycle pull every followed scope from the start once, the way a new column does, so a cache built before the field has it on every task after one full pull.

### The account wide reads

Comments and time entries come from two account wide reads every cycle, the comments created and the time entries changed since the last cycle, two requests whatever the size of the cache.
Each read keeps a cursor in the meta table and starts ten minutes before it, for the skew between Wrike's clock and this machine's, the writes are idempotent and a row read twice counts as no change.
The first run reads the thread window back, seven days, and a gap longer than four windows is cut to four, a cache nobody used for a month is caught up by the per task reads below.
The comments read takes a window of at most seven days (https://developers.wrike.com/api/v4/comments/, checked on the live account), so a gap is read in steps, and a step that answers the documented default limit of 1000 is read again as two halves down to an hour, the read has no paging and no documented order.
It is asked for 5000, the read takes a limit above its default (checked on the live account, 1050 comments in one answer), so the hour the halving stops at is read whole even with more than a thousand comments in it.
Both reads keep only the rows of cached tasks, the comments of folders are dropped too, and a 400 or 403 is logged and still moves the cursor, so a range Wrike refuses is not asked again every cycle.
Any other failure is logged as well and the cycle goes on: the comments read keeps the end of the last step that completed and the time entry read, one request, keeps its cursor as it was, so the next cycle asks what is still missing.
The reads only add data, and a Wrike that times out on the first run's seven day read must not hold the per task reads behind it.
What the two reads cannot show is an edit or a deletion, a deleted row is not in the answer.

### Mentions and the follow flag

The comment reads, the account wide one and the per task one, ask for the HTML form of a comment, because a mention is an anchor in it, `<a class="stream-user-id avatar" rel="KUAAAAAA">@Name</a>`, and the plain form the API can answer instead keeps only the name (https://developers.wrike.com/docs/special-syntax, checked on the live account).
The text is reduced to what the thread shows before it is stored, with a `<br>` kept as a line break the way the plain form kept it, and the mentions are kept beside it.
A comment that mentions the user on a task the cache lacks fetches that task in the same step, one request for the step, and the task is a reached task from then on, see [Tasks outside the followed scopes](#tasks-outside-the-followed-scopes).
A failure of that fetch is logged and the step's comments are still written, the fetch is an extra for the inbox and must not hold the comments of every cached task behind one task whose answer fails.
A cache from before the inbox reads the month of comments again once, four windows, so the rows of the window carry their mentions, a fresh cache reads its first week as before.
Only a mention by id counts there, a group form cannot be judged without the task, and a comment on a followed task outside the followed scopes stays out, the read cannot tell such a task from any other without fetching it.

The follow flag comes with every task: the scope pulls ask for `followerIds`, which brings `followedByMe` with it, the query refuses `followedByMe` as a field name of its own, and the reads by id and the write answers carry both unasked (checked on the live account).
Following a task moves its updatedDate and unfollowing does not (checked on the live account), so a task the user stopped following keeps the flag until it changes for another reason.

The inbox is one query over the comments of the last thirty days joined with their task: the comments of other people on followed tasks, and the ones whose mention list names the user, a group the user is a member of by its name, or `@assignees` on a task the user is responsible for, with a count of the rows after the seen marker for the status bar.
Membership is what the contacts read answers for the group, whether a parent group's list covers the members of its child groups is not checked.
The inbox screen and `wrikery inbox` read the rows through one call of the store, which holds the window, the cap of two hundred rows on the whole list and the read of the seen marker.
The whole list is cut by the creation date and a row is unread by its arrival, so the rows not seen yet are a query of their own that walks the arrival index like the count and has no cap: an older comment that arrived late is past the cap of the whole list and still in the count.
The command writes the marker only with `--seen`, to the newest arrival among the rows it printed, and only when the count says that every row up to that stamp was printed, then it tells a running interface to read its count again.

### The per task reads

An edit or a deletion, of a comment or of a time entry, comes with the per task read of a thread, the comments and the time entries of one task, which stamps the task with the updatedDate it had when the read started.
That read answers at most 1000 comments of a task, takes no limit and has no paging, and a full answer leaves comments out, among the newest as well (checked on the live account with a thread of 1050).
A full answer is therefore stored over what the cache holds and drops nothing, so the comments the account wide read brought stay, and a comment deleted on Wrike stays in such a thread too.
A thread that had more than 1000 comments before its first read starts with the 1000 Wrike answers.
A new, an edited and a deleted comment each move the task's updatedDate (checked on the live account), and a change to a time entry is taken to do the same, its write that account refuses.
If it does not, a deleted entry of another person on a task read before stays until the task changes for another reason, the new and the changed ones still come with the account wide read.
So a cycle reads again the comments and time entries of the stamped tasks whose updatedDate passed the stamp, fifty at most, a set bounded by the tasks read before and not by the cache, the dependencies stay out since a change to them moves no updatedDate.
The stamp is Wrike's clock on purpose: a change made while the read ran, or a local clock ahead of Wrike's, still shows as a later date and is read again.
A stamped task whose read Wrike refuses takes its updatedDate as the stamp and leaves the list until it changes again, or it would cost a request and a warning every cycle.
A task whose thread was never read says so in the detail, and the engine reads it on request, on the caller's goroutine like a fetch: the interface asks when the cursor rests on the task for a second, on enter, or when the detail of a task a jump landed on arrives, and `task show` asks before it prints.
A thread read once is never asked for that way again, the cycle keeps it current, and a failed ask is asked again at the next rest or enter.
The migration that added the stamp set it from the time of the open for the tasks opened before, a queued task is stamped when it is queued, Wrike has nothing on it yet, and the real row takes the task's updatedDate at the swap.

### Opened tasks and dependencies

Every cycle also reads the tasks the user opened in the last seven days, fifty at most, whether or not they changed.
One whose thread was never read is read whole, the thread with the dependencies, which stamps it and repairs an ask that failed.
A stamped one is read for its dependencies alone, one request, because adding or removing a dependency on Wrike moves the updatedDate of neither task, so neither the poll nor the stale list would see the change.
A 404 on that read is an id Wrike has forgotten and drops the task, as on a thread read, while a task in the recycle bin answers 200 on every endpoint (checked on the live account) and is the pull's and the sweep's to drop, like any task no scope lists.
The batch read of missing edges below treats the same 404 differently, because a scope pull listed its task in the same cycle.
The task's own dependencies endpoint answers every edge of the task with both ends, so one read also takes a removed edge off the other end and adds a new one to it.
At the end of a cycle the engine reads the dependencies of the tasks that list an edge the cache does not have yet, two hundred tasks at most per cycle, so a first pull of a large plan catches up over a few cycles.
A read that Wrike refuses forgets that task's dependency ids rather than the task, the pull and the sweep are what decide a task exists, and the ids come back with the task's next pull.

### Time entries

Every cycle also pulls the user's own timelogs for the current week and the eight weeks before it, on top of that per-task pull.
That pull stops at an empty page, because Wrike answers an empty window with a page token and refuses the token on the next request.
The store rows in that range are replaced as a whole, so a deleted or moved entry disappears too.
The first day of the window is written to the meta table, and the timesheet marks a week before it as not synced rather than showing it empty.

### Tasks outside the followed scopes

A task outside the followed scopes is fetched on its own: by id with the task read that takes several ids, or by the number from its link through the permalink filter of the task search, which takes the whole link and ignores the host in it.
The read by id answers the description, the people, the folders and the relations without being asked and refuses those names in its fields parameter, so it is sent with the attachment count alone (checked on the live account).
A task the user cannot see is simply missing from the answer, and a single unknown id answers 404.
A task in the Recycle Bin is still answered, with the scope RbTask, and counts as no answer: a fetch of it says there is no such task, and a re-read that gets it drops the cached task.
Such a task carries a stamp in the tasks table with the time it was fetched, renewed when the user opens it.
The sweep keeps a stamped task for thirty days after that, a scope pull that lists the task clears the stamp, and the upsert of a write's answer leaves it alone.
Every cycle fetches, in one request, the tasks the cache lacks that one of the user's own time entries inside the synced window names, or that a relation of a task without a stamp names, one hop from what the user follows, and it remembers the ids Wrike did not answer until the next manual cycle.
The window matters because time entry rows outlive their tasks, the rows of other people a thread refresh stored and the user's own rows older than the window would otherwise bring an unfollowed task back for good.
No scope poll covers a fetched task, so a poll reads the stamped tasks opened in the thread window again and a manual cycle reads all of them, and a task missing from that answer is deleted.
The interface asks for such a fetch through a hook, the way it asks for a token check, and a command fetches a task argument the cache lacks before it goes on.
In the interface the search, its pick for a time entry, a timesheet row and a row of the related tasks box ask for it, and each answer lands where its ask came from.
A fetch runs without the sync lock, it writes task rows in one transaction and touches no cursor.

### The Effort field

With `budget.source = "effort"` every task read asks for the Effort field as well.
An account whose plan does not have it answers 403, and one answer is enough: the engine writes a meta row, logs once, repeats the read without the field and leaves it out from then on, so later runs and the commands pay no 403 of their own.
A manual cycle, `R` or `wrikery sync --full`, clears the row and asks again.
The custom field definitions are pulled with the reference data, and a 403 there counts as no fields.

## Sending changes back

### The outbox row

Every write becomes a row in the outbox: operation type, entity id, a JSON payload, state (pending, in flight, failed, sent, discarded), attempt count and the last error.
The row and the matching change to the local cache are written in one transaction.
The UI shows the change at once, and the queue can never disagree with the cache.

```mermaid
stateDiagram-v2
    state "in flight" as inflight
    [*] --> pending: a write, with the cache row changed in the same transaction
    pending --> inflight: a drain pass claims the row
    inflight --> sent: Wrike answered, the local row is swapped for the server's
    inflight --> pending: Wrike did not answer, or a 500 with a wait of its own
    inflight --> pending: the next drain pass, when the process died mid-send
    inflight --> failed: Wrike rejected it, or a field moved on Wrike since the enqueue
    pending --> failed: held after a move to another account
    failed --> pending: r on the changes screen
    failed --> discarded: x on the changes screen
    pending --> discarded: x on the changes screen
    sent --> [*]: swept after thirty days
    discarded --> [*]: swept after thirty days
```

The engine sends rows in order.
A write waits while an earlier write on the same entity is backing off after a failure, where the entity is the task for an update, a comment or a time entry create, and the time entry for its own update or delete.
Two changes to one task reach Wrike in the order they were made across sync cycles, and a command queued behind such a write says which write it waits for and why that one failed.
A write Wrike rejected holds nothing, the writes after it go out, and a retry of it from the changes screen lands after them.
When a write succeeds, the temporary local row is swapped for the version the server returned, again in one transaction.
A status change also applies the workflow group to the local task alongside the custom status id, so the lists sort and filter it as done right away.
The drain sends Wrike only the custom status id and lets it derive the group.
A budget edit is a task update with one custom field value, in the field's format with null for a removal, or with the Effort field, sent as mode Basic with the total minutes and asked for back in the same request, since the API answers it only when asked.
Basic is sent whatever mode the task had: a FullTime or Flexible total is Wrike's own, worked out from the schedule or the per person allocations, and the write has not been checked against an account that has the field.
The conflict check compares the budget like the other fields and words a held edit in hours.

A row is not deleted when it has been sent or discarded.
It stays for thirty days, marked sent or discarded with the time, and the sweep that removes the older ones runs inside the transaction that completes or discards a row.
The row also carries the values the write replaced, read in the enqueue transaction before its own update overwrites the cache row, which is the last moment they exist: the old title, description, status, importance or dates block of a task update, the old hours, day and note of a time entry edit, the whole entry for a delete, and the mirror of an assignee or folder change.
It names the task it belongs to, with the title at the time, and the front end that queued it, the interface or a command, or the word a command found in `WRIKERY_SOURCE`, an agent's own name.
The changes screen and `wrikery changes` read these rows next to the queue through one list and describe them with one function, which lives in `internal/ui` with the other text the commands borrow from the interface.
The queries that work the queue, the due pick, the blocker, the marks and the counts, filter on the three queue states and never see the history.

### Created tasks

A created task has no id until Wrike answers, so the store gives it a local one, the outbox row's number behind a `local:` prefix, the same way a queued comment or time entry gets its row.
Until then the row shows the first Active status of the default task workflow of the folder's space, which the sync stores with the space, so the row keeps its place when the answer lands.
Writes queued on that task name the local id and are not sent until the create has landed.
The completion then swaps the local row for the server's and points the comments, time entries and queued writes at the real id, in one transaction.
The deletion sweep and the per task reads never see a local id: the first would prune the task as one Wrike no longer lists, the second would ask Wrike for the comments of an id it cannot parse, a 400 invalid_request (checked on the live account), and log the refusal every cycle.

### Offline mode

Offline mode, the `--offline` flag or the `offline` key of the config file, starts no engine and lets no command drain.
The interface takes no host and asks for no fetch, and a command queues its write without reading the credentials.
Nothing renews the session either, a renewal only ever rides on a request.
The one step of a drain pass an offline start still runs is the reset of the rows a dead process left in flight, under the sync lock with a wait of two seconds, so the changes screen can retry or discard them.
Going online from the interface starts the engine the way a start without the flag does, its first cycle is a manual one and sends the queue first.
The mode belongs to the process: a command without it, `wrikery sync` in another terminal for example, sends the shared queue as always.

### The account record

The cache remembers what it was built from: the account, read with `GET /account`, the host the credential was verified on, whatever the config says, and the user.
A credential that meets anything else sends and pulls nothing until the user says yes, so a queue made offline in one account never reaches another, and a move of the account to another data center is one deliberate step.
A cache from before this record adopts the account it meets when the host and the user it remembers match, the host taken from the probe or, failing that, from the links of its tasks.
The interface's engine compares once before its first cycle and a command in its preflight, both only for a cache without a record, or every time when the credential comes from `WRIKERY_TOKEN`, which no sign in saw.
A command whose account read Wrike does not answer queues its write and sends nothing, the next one compares first.
The user's yes writes the new record, clears the cursors of the followed scopes and sets a marker in one transaction.
Every drain pass, the interface's, a command's and `sync`, reads the marker under the sync lock and first checks the queue against the new account: a row whose task, folder or time entry the account does not have, or whose task carries a title the cache never knew for it, is held on the changes screen.
If the move renumbered anything, an old id must not send a comment or a time entry to another task.
A sign in, a pasted token or the browser, compares before it stores anything, and a mismatch answers the box instead of a name: its yes writes that transaction, then the credential, then starts the engine, whose first cycle is a manual one, so every followed scope is pulled again from scratch and the sweep runs.
The engine that met another account waits for the user like one whose token was rejected, `R` asks the same question.
That first full cycle prunes with the scopes the new account answered: a followed scope it rejects belongs to the old account, its tasks leave with the sweep, and the engine reports the lost scopes so the interface opens the follow box.
A row the check after the move holds starts its error with "held after the move", the way an edit held over a change on Wrike starts with its own words, so the changes screen, a command and a discard tell both from a rejection.

### Two drainers

A command sends its write right away: it queues the row and runs one drain pass with a deadline, then reads the row back to report sent, queued or rejected.
Two processes can therefore drain one outbox, a running TUI and a command.
The claim on a row is atomic, a row is marked in flight only while it is still pending, so no row is sent twice by two drainers.
An advisory lock file next to the database covers what the claim cannot: the reset of in-flight rows, which would resend a row a command is mid-way through, and the order of two rows on one task.
Every drain pass takes the lock, puts back to pending the rows a process that died mid-send left in flight, and then sends.
The kernel releases the lock when its holder dies, so a crash never leaves it taken.
A lock the file system refuses is logged once and the pass continues without it.
A command that cannot take the lock inside its deadline leaves its write queued.
The deadline bounds the wait and the start of a row, a create already sent runs to Wrike's answer because a cut off create may have landed and would be sent again by the next drain.
The client never retries a POST after a network or server error, it does after a rate limit, so a create can wait up to a minute and a half.

### Description edits

A description edit is the one write that sends a whole field, and the field is HTML while the editor shows markdown.
The UI cuts the stored HTML into top level blocks, a block element or a run of text between two line breaks, and hands the editor one piece of markdown per block.
On save, a block whose markdown is still in the file keeps the bytes it came with, only the blocks the user changed are translated back, and markup that markdown cannot express stays in the file as HTML tags.
A description given to a command goes through the same split and merge, and a create converts it whole.
So an untouched paragraph never changes on the server, whatever it holds.
The editor runs with the terminal handed over and its exit ends the edit, except when it exits inside two seconds with the file untouched: that is a command that passed the file to a window of its own, as code and cursor do, so the file stays and a box takes the edit from it on enter.

### When Wrike does not answer

When Wrike does not answer, a network error, a 429 left after the client's own retries, or a 502, 503 or 504 from the edge in front of the API, the write is not at fault.
The row goes back to the queue with no attempt counted and no wait of its own, the pass stops there, and the engine waits before the next cycle, longer after every failure.
The cycle still runs its pulls: when they go through, Wrike answers and the failure is the write's own, a payload it times out on for example, so the row gets the wait a 500 earns and the rest of the queue goes on.
When Wrike answers again the queue goes out in order, the oldest write first.
A 500 and an answer that does not decode can be the fault of that one payload, so such a row waits on its own, twice as long after every attempt up to five minutes, and the writes after it on the same entity wait with it.
Retries with growing waits are what the Wrike documentation asks for.
It puts the limit at around 400 requests per minute (https://developers.wrike.com/faq/ ).

## Conflicts

Comments can only be added, so they cannot conflict.
A timelog is only ever edited by the person who created it.
It can still be locked or approved in a timesheet later, and then Wrike rejects the edit.
The client exposes both flags, so the UI can refuse the change up front instead of queueing a write that is going to fail.

### Task edits

Task edits send only the fields the user changed.
Two people editing different fields of the same task both keep their change.
Before a task edit is sent, the engine reads the task from Wrike and compares the fields the edit sets with the values its row remembered at the enqueue: the title, the status, the importance, the dates by their type and their days, and the description.
A drain pass reads each task once and keeps the read current with the answer of every send, so a queue of edits on one task costs one read.
When one differs, somebody changed it on Wrike since the edit was queued, and the edit is held.
The row moves to the failed state with the fields named in its error, and the values it remembered are replaced with what Wrike holds now, so the changes screen shows what sending it anyway would do.
A retry sends it anyway: the check runs again and passes unless the field moved once more.
A field Wrike already holds at the edit's own value is no conflict, that is a send whose answer was lost, a quit or a timeout mid-send, or the same change made by someone else.
A discarded or rejected edit hands the values it replaced to the next queued edit of the same field, which read its old values from the cache the dropped edit had changed.
A held edit hands nothing on, it remembers Wrike's newer value, and the next edit is held against that value as well.
The description is compared as text, with the tags dropped and the entities decoded.
Wrike writes `=` inside a link as `&#61;` in its answer and turns paragraphs into line breaks about a minute after a write, so a byte comparison would hold the second of two edits of one description over markup nobody changed.
A change of markup alone is not seen, and the last write wins there.
An edit of the people or the folders only adds and removes, it cannot replace somebody's change and goes out without the read.
An edit queued on a task whose create has not landed remembers nothing and goes out unchecked, the local row's status is a guess and its description this client's own HTML.

### Duplicates and writes that fail for good

A create sent again because the answer was lost or not understood, a network error, a server error or a response that does not decode, can land twice when the first attempt had reached Wrike.
The second copy shows up with the next pull and is deleted in the web application, the same ambiguity a comment or a time entry has.

Some writes fail for good: the task was deleted on the server, a permission was revoked, or the API rejects the write.
Those rows move to the failed state.
The changes screen lists them, together with the held edits and the rows still retrying after a failure, and offers a retry or a discard.
The engine cannot tell a failure that passes from one the write earns on every attempt, a garbled answer or a server error for that one payload, and such a row holds the later writes on its entity, so the view is where it is seen and discarded.
The status bar always shows the pending and failed counts, so nothing fails without the user seeing it.

## Error handling

The network is treated as unreliable by default.
A request that fails on the network or on Wrike's side shows the app as offline in the status bar.
A request Wrike rejects with a client error shows as a failing sync instead, the log line carries the request and the reason.
Reads keep coming from the cache and writes keep going to the queue.
The engine reconnects on its own, waiting longer between attempts each time (exponential backoff).
A 401 is the exception: the client asks its token source once for a renewed token, a browser session refreshes and a permanent token has nothing to renew.
A refresh Wrike refused pauses sync and asks for a new sign in, a refresh that could not run, the token endpoint unreachable for example, leaves the request to the retry with the session intact.

The client's own retries: a request that ran into the rate limit is always retried.
After a server or network error only GET, PUT and DELETE are retried, never a POST.
The server may have applied the POST already, and a second attempt would create a duplicate comment or timelog.

A scope that Wrike rejects, because access was revoked or the project was deleted, is skipped with a log line and the other scopes keep syncing.
Logs go to a file through log/slog, never onto the screen.
Every local change is a single SQLite transaction, so a crash cannot leave the cache half written.
The rows the store creates on its own, queued writes and their optimistic cache rows, are stamped from a clock the store holds, so the tests can run on a fixed time.

## Files on disk

The app follows the XDG base directory convention on both macOS and Linux, because the audience is developers who expect `~/.config`.
`XDG_CONFIG_HOME`, `XDG_DATA_HOME` and `XDG_STATE_HOME` override the defaults.

| file | what |
| --- | --- |
| `~/.config/wrikery/config.toml` | the config, read at start and edited one key at a time from the settings screen |
| `~/.local/share/wrikery/wrike.db` | the cache and the outbox in one file, deleting it resets the cache |
| `~/.local/state/wrikery/wrikery.log` | the log, the previous run's log is kept as `wrikery.log.1`, a demo run writes `demo.log` in the same directory and rotates nothing |
| the system keychain | the API token, the macOS Keychain or the Linux Secret Service, falling back to `~/.config/wrikery/token` (mode 0600) on machines without one |
| a second keychain item | the browser session, the access token, the refresh token, the expiry, the host and the app, falling back to `~/.config/wrikery/oauth.json` (mode 0600) |
| `~/.config/wrikery/auth.lock` | held while the browser session is renewed |
| `WRIKERY_TOKEN` in the environment | overrides the stored sign in, keychain and files both |

Two instances at once share the log name and the first one's later lines end up in the `.1` file.
The config edit replaces the key's line, or adds it to its table, and every other line stays as it is, so the comments survive.
The new text is checked by the loader before anything is written, then written through a temporary file that is synced and renamed over the config, so a crash leaves the old file or the new one and never an empty one.
A key written in a form the line edit cannot handle, twice, as a dotted key, in an inline table, over several lines or under an array of tables, is refused and named for a change by hand.
A symbolic link is followed, the target is written and the link stays.

## Testing

Each module is tested on its own, along the boundaries above:

- `pkg/wrike` against a local test HTTP server that serves hand written fixtures shaped like the documented responses
- `internal/store` against a real SQLite database in a temporary file, migrations included
- `internal/syncer` against a fake client and a real store in a temporary file
- `internal/ui` flows with teatest
- `man/wrikery.1` is generated from the command table, the root flags, the key map and the actions without a key by a test in `cmd/wrikery`, and `go test ./cmd/wrikery -update` rewrites it when a command, a flag, a key or such an action changes
- the screenshots under `docs/img` are checked by a test in `cmd/wrikery` too: every image a document links exists, every image is linked, and none is over 300 KB

The sync scenarios cover offline, rate limits, rejected writes, tasks deleted on the server and resuming an interrupted sync.
One more test drives the real client against a local fixture server end to end.

CI runs golangci-lint and the tests on Linux and macOS through GitHub Actions, with cgo disabled like the build.
The same job checks that go.mod and go.sum are tidy, and a second job runs the tests under the race detector with cgo on.
govulncheck runs in its own workflow, on every push and pull request and once a day on main.
The daily run is there for the standard library: go.mod names the exact Go toolchain that CI and the releases build with, and a Go security release does not cause a push.
Releases are single static binaries for Linux and macOS on amd64 and arm64.
`make cross` builds all four.
A pushed `v*` tag runs goreleaser through GitHub Actions: it builds the four archives, each with the manual page inside, an SPDX SBOM per archive and `checksums.txt` with a keyless Sigstore signature, publishes the GitHub release and pushes a Homebrew cask to `mrcne/homebrew-tap`, which installs the manual as well.
Before it publishes, the workflow rebuilds the linux/amd64 binary with a plain `go build` and stops if the bytes differ, and after the release a separate job attests every file in the checksum file with build provenance.
The same workflow runs without a tag from the Actions tab, as a dry run that publishes nothing.
CI validates the goreleaser config on every push, the release workflow itself runs only on a tag or by hand.

## Measuring

Where the resident memory goes, read from the process on Linux with the interface under a pty, on the demo's own sixty tasks and at sixty thousand generated ones:

- the binary's mapped text, about 20 MB of a 37 MB file, clean pages the kernel shares and drops at will, the floor `wrikery --version` shows at 24 MB
- the Go heap in use, 4 to 6 MB on a small cache, almost all tables the packages build at init, and 9 to 11 MB with a list of six thousand rows on screen, a task copy per row
- the heap the runtime has freed and not yet returned, 10 to 20 MB after a large list, returned within seconds
- the garbage collector's metadata and the goroutine stacks, about 5 MB
- SQLite's page caches, about 1 MB on a small cache and 3 to 8 MB at sixty thousand tasks

A small account runs at 36 to 42 MB resident, a cache of sixty thousand tasks at 48 to 58 MB with a list of thousands of rows on screen, and a command that lists five thousand rows peaks at 35 MB, 49 MB with `--json`.

`WRIKERY_PROFILE=DIR` makes a run write `cpu.pprof` and `heap.pprof` into the directory, the interface and the commands alike, for `go tool pprof`.
The CPU profile starts before the store opens, so it covers the migrations and a demo's seeding.
The heap profile is written at exit.
The interface keeps the last screen's model reachable until then, so the default view shows what that screen held.
A command has released everything by then, its allocations are read with `go tool pprof -sample_index=alloc_space`.
`WRIKERY_DEMO_TASKS=60000 wrikery --demo` seeds that many generated tasks on top of the sample data, a third space with sixty projects of five folders and one folder of five thousand tasks, every tenth task the user's and two comments on every fifth, to see the interface at the size of a large account.
`WRIKERY_DEMO_COMMENTS=15` with it gives each generated task fifteen comments spread over three years and every thousandth task a hundred times as many, a long history of discussions.
Ctrl+c during the seeding stops it and removes the demo's directory.

The benchmarks:

- `go test ./internal/store -run xxx -bench Queries -benchmem` runs the reads the interface and the commands make over a store extended with ten thousand generated tasks, one sub-benchmark per query, the before and after of a query change.
- `-bench Comments` in the same package runs the comment reads and writes over two hundred thousand comments with ten threads of two thousand, the inbox, its unread count, a long thread read and refreshed, and one step of the account wide pull.
- `go test ./internal/ui -run xxx -bench ThreadLayout` lays out the detail pane with a thread of 15, 200 and 2000 comments.
- `go test ./internal/syncer -run xxx -bench PullComments` reads a busy week of comments, more than one answer holds.

The resident memory of the interface is read from the process while it runs, `/proc/PID/status` on Linux or `ps -o rss` on macOS, with the keys sent through a pty.
The interface asks the terminal for its background color and the cursor position at start, and a script on the other end of the pty has to answer both.
