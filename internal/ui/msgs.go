package ui

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/mrcne/wrikery/internal/config"
	"github.com/mrcne/wrikery/internal/store"
)

// Messages main sends from engine events. Strings mirror the syncer constants so this package does not import it.
type SyncStateMsg struct{ State string }

// WentOfflineMsg says a start found no data center and no engine runs: the interface goes into offline mode and R probes again.
type WentOfflineMsg struct{ Reason string }
type StoreChangedMsg struct{ Entities []string }
type OutboxChangedMsg struct{ Pending, Failed int }

// ScopesLostMsg says the first full cycle after a move found followed spaces or projects the new account does not have.
type ScopesLostMsg struct{}

type errMsg struct{ err error }

// threadRestMsg is the tick after threadRest, carrying the task the cursor was on when it started.
type threadRestMsg struct{ id string }

// threadFetchedMsg is the outcome of a thread fetch, the error when it failed.
type threadFetchedMsg struct {
	id  string
	err error
}

// toastMsg reports the result of work the update loop handed to a command, such as a clipboard write.
// The root turns it into a status bar toast.
type toastMsg struct {
	text  string
	isErr bool
}

type inboxUnreadMsg struct{ count int }

type refData struct {
	meID         string
	contacts     map[string]store.Contact
	statuses     map[string]store.CustomStatus
	workflows    []store.Workflow
	customFields []store.CustomField // the account's custom field definitions, the budget setting names one of them
	// effortUnavailable is the engine's meta row: a read of the Effort field answered 403, the budget cannot come from it.
	effortUnavailable bool
}

// statusOf is the custom status of a task as far as the reference data knows it.
// A status id the cache has no row for keeps the group the task itself carries, so the glyph and the colour still have something to go on.
func (r refData) statusOf(t store.Task) store.CustomStatus {
	cs := r.statuses[t.CustomStatusID]
	if cs.Group == "" {
		cs.Group = t.Status
	}
	return cs
}

type refLoadedMsg struct{ ref refData }
type scopesLoadedMsg struct{ scopes []store.Scope }
type treeLoadedMsg struct {
	nodes []treeNode
	pins  *pinState // nil keeps the pins the sidebar has
	asked bool      // the user changed the followed set, a move the new tree makes is theirs
}
type nodeSelectedMsg struct{ node treeNode } // intent: show this node's tasks
type focusMsg struct{ pane pane }            // intent: move focus
type tasksLoadedMsg struct {
	nodeID, crumb string
	tasks         []store.Task
	states        map[string]store.OutboxState
	selectID      string // the row to land on: a create just queued, a jump, or the task on screen after a swap
	lift          bool   // show the row even where the done toggle or a filter would hide it, a jump and a create ask for it, a swap does not
}
type taskSelectedMsg struct{ id string } // intent: show this task in the detail pane
type taskGoneMsg struct{ id string }     // the task is no longer in the cache and no swap explains it

// notesLoadedMsg carries the notes of a task's earlier entries to the log time box open on it.
type notesLoadedMsg struct {
	taskID string
	notes  []string
}

type taskLoadedMsg struct {
	asked    string // the id the read was asked for, the task's own unless a swap stepped in
	task     store.Task
	comments []store.Comment
	logs     []store.Timelog
	subtasks []store.Task
	deps     []store.Dependency
	related  map[string]store.Task // the cached super tasks and dependency ends by id, a missing one is outside the followed spaces
	states   map[string]store.OutboxState
	crumb    string
	budget   budgetInfo // where the task's budget lives and what it is, see resolveBudget
}
type pickerLoadedMsg struct {
	seq      int // see Model.pickerSeq
	spaces   []store.Space
	projects map[string][]store.Folder // per space id, projects directly under the root
	followed []store.Scope             // read in the same command, so the Follow box ticks the set as it stands at the read
}
type hostLoadedMsg struct{ host string }                       // the Wrike host the token probe found, shown on the settings screen
type savedFlagsMsg struct{ sidebarHidden, moveConfirmed bool } // the choices kept in the meta table, read once at start
type tokenVerifiedMsg struct {
	name    string
	err     error
	browser bool   // the sign in ran through the browser, not through a pasted token
	app     string // the client id of the app a browser sign in used
}
type searchResultsMsg struct {
	seq    int
	tasks  []store.Task
	crumbs map[string]string
	ref    string // the query as a task reference the cache lacks, drawn as the row that fetches it from Wrike, else empty
}

// reachOrigin says who asked for a task from outside the followed scopes, so the answer lands where the ask came from.
type reachOrigin int

const (
	reachFromSearch    reachOrigin = iota // the quick search, the task opens on the main screen
	reachFromPick                         // the search in pick mode, the task goes to the time entry box
	reachFromTimesheet                    // enter on a timesheet row, the task opens beside the grid
	reachFromRelated                      // enter on a row of the related box, the task opens on the main screen
)

type reachMsg struct { // intent: fetch a task the cache lacks from Wrike
	ref    store.TaskRef
	text   string // the row the answer is matched to: the typed text or the id on the search row, the row id in the related box
	seq    int    // the search seq or the related box's seq at the ask, an answer to an older ask is dropped
	origin reachOrigin
}
type reachedMsg struct { // the answer to a reachMsg, task or err
	ref    store.TaskRef
	text   string
	seq    int
	origin reachOrigin
	task   store.Task
	err    error
}
type goOnlineMsg struct{}                    // intent: end offline mode and start the sync engine
type openTaskMsg struct{ task store.Task }   // intent: leave the search overlay or the changes screen for this task
type openBesideMsg struct{ id string }       // intent: show the task in the detail pane beside the timesheet grid
type searchPickMsg struct{ task store.Task } // intent: pick mode, hand the task back to whoever asked for it
type runSearchMsg struct {
	seq   int
	query string
}

// openConfirmMsg is an intent from a child screen: the root opens a confirmDialog from it.
type openConfirmMsg struct {
	prompt string
	onYes  tea.Msg
}

// Intents from the first run child. The root turns them into commands.
type firstRunSubmitTokenMsg struct{ token, host string } // host is the picked data center, empty to detect it
type firstRunStartSignInMsg struct {
	attempt int
	secret  string
}
type firstRunCopyAddressMsg struct{ address string }

// signInStartedMsg lands when the hook started a browser sign in, or could not.
type signInStartedMsg struct {
	attempt int
	signIn  SignIn
	err     error
}

// signInResultMsg is the end of a browser sign in. The attempt tells the late answer of a cancelled one apart from the current one.
type signInResultMsg struct {
	attempt int
	name    string
	app     string
	err     error
}
type firstRunConfirmScopesMsg struct{ scopes []store.Scope }
type firstRunFinishedMsg struct{}

// scopesSavedMsg lands once the followed set chosen on the settings screen or the first run is written and read back,
// so the tree is built again from the new set only after the write is through, and a failed write never reports a success.
type scopesSavedMsg struct {
	scopes []store.Scope
	toast  string
}

func intent(msg tea.Msg) tea.Cmd { return func() tea.Msg { return msg } }

// ControlMsg is a request from a command on the control socket, handed in by cmd/wrikery the way the engine events are.
// The fields follow the operation, the rest stay empty. Reply is buffered by the sender, so Update never waits on it.
// Deadline is when the sender stopped waiting: a message held up behind an external editor is dropped past it,
// the command was told the interface is busy and a filter that lands minutes later would surprise. Zero means no deadline.
type ControlMsg struct {
	Op             string
	Importance     []string
	Person         string
	Statuses       []string
	TaskID         string
	ParentIDs      []string // the folders of the task to select, the first one the sidebar has is opened
	ResponsibleIDs []string // the people on that task, the user's own task lands in My tasks when no folder is in the sidebar
	FolderID       string
	Shape          string
	Screen         string
	Deadline       time.Time
	Reply          chan<- ControlReply
}

// ControlReply is the interface's answer: a line for the person, the reason it did nothing, or for a show request the state.
type ControlReply struct {
	Text  string
	Err   error
	State *ControlState
}

// ControlState is what the interface has in view, the answer to a show request.
// The shape, the folder and the filter are the tasks screen's and are answered whatever screen is in view.
type ControlState struct {
	Screen string // the word a screen request opens it by, or sign-in
	Shape  string // list or board
	Busy   bool   // something has the keys that refuses every other request
	// The node the list is on, both empty before the first one.
	FolderID, FolderTitle string
	// The task the action keys act on, both empty when no key acts on one.
	TaskID, TaskTitle string
	// The filter box's choice: the levels, the person as a contact id or unassigned with the name to show, the status names.
	Importance           []string
	PersonID, PersonName string
	Statuses             []string
}

// setConfigMsg is enter on an open row of the settings screen: the key and the value typed the way the config package takes it.
type setConfigMsg struct {
	key   string
	value any
}

// configSavedMsg is the hook's answer: the running config with the key applied, the interface takes it over.
type configSavedMsg struct {
	key string
	cfg config.Config
}

// configSaveFailedMsg carries the loader's refusal or the write error, the row stays open with the typed value.
type configSaveFailedMsg struct {
	key string
	err error
}
