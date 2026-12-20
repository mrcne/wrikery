// Package ui holds the bubbletea application. It reads from the store, writes to the store and the outbox,
// and never talks to the network. main forwards engine events as messages and injects the hooks.
package ui

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/mrcne/wrikery/internal/config"
	"github.com/mrcne/wrikery/internal/store"
)

// Hooks are the few things the UI needs from outside the store.
// Any of them may be nil, the UI then reports it instead of failing.
type Hooks struct {
	Refresh    func()
	WakeOutbox func()
	// VerifyToken checks a pasted token: host is the data center picked on the screen, empty when it is to be detected.
	VerifyToken func(ctx context.Context, token, host string) (string, error)
	// SignIn starts a browser sign in with the secret typed on the screen, empty when the config has it.
	// Nil when the config names no API app, the first run then offers the token alone.
	SignIn  func(secret string) (SignIn, error)
	OpenURL func(url string) error
	Copy    func(text string) error
	// Reach fetches a task the followed scopes do not cover, by id or by the number from its link, into the cache.
	// It answers ErrNoSuchTask when Wrike does not list the task for this user and ErrSignInNeeded when no session can ask.
	// Nil in the demo.
	Reach func(ctx context.Context, ref store.TaskRef) (store.Task, error)
	// FetchThread reads the task's comments and time entries when the cache never read them, see the engine.
	// Nil in the demo.
	FetchThread func(ctx context.Context, id string) (bool, error)
	// GoOnline ends offline mode: it resolves the host and starts the sync engine the way a start without --offline does,
	// and when no host is found it sends SyncStateMsg auth_required or WentOfflineMsg instead of an engine.
	GoOnline func()
	// SwitchHome reads the account of the current credential again for R in the another account state:
	// the box to ask, or nil when the account matches the cache again.
	SwitchHome func() (*SwitchNeeded, error)
	// SetConfig writes one key to the config file and applies what the interface cannot, the poll interval and the log level.
	// It returns the running config with the key applied, the interface takes it over.
	// Nil in the demo, the file rows of the settings screen are then read only.
	SetConfig func(key string, value any) (config.Config, error)
}

// ErrNoSuchTask is what Hooks.Reach returns for a task Wrike does not list for this user, gone or never shared.
var ErrNoSuchTask = errors.New("no such task on Wrike, or no access")

// ErrSignInNeeded is what Hooks.Reach returns when there is no session, or Wrike rejected the one there is.
var ErrSignInNeeded = errors.New("sign in needed")

// ErrOffline answers what needs Wrike while the interface runs in offline mode, a fetch or a retry.
var ErrOffline = errors.New("offline mode, R goes online")

// ErrAnotherAccount answers a fetch while the engine waits for the user's answer about another account, nothing is pulled until then.
var ErrAnotherAccount = errors.New("another account, R decides")

// ErrAccountUnchecked answers a fetch before the engine compared the account of a credential no sign in checked.
var ErrAccountUnchecked = errors.New("checking the account first, try again in a moment")

// SignIn is one browser sign in the hook started: the address for a copy by hand, the answer, and the two ways to end it early.
type SignIn struct {
	URL       string
	Listening bool                // a listener waits on the port of the redirect address, else only a paste can finish the attempt
	Result    <-chan SignInResult // one value, after the listener, a paste or Cancel
	Paste     func(address string) error
	Cancel    func()
}

type SignInResult struct {
	Name string
	App  string // the client id of the app the session was made with
	Err  error
}

// The values of Options.SignedInWith, what the settings screen and the re-auth notice say.
const (
	SignedInWithToken   = "token"
	SignedInWithBrowser = "browser"
)

type Options struct {
	Version string
	Store   *store.Store
	Hooks   Hooks
	Config  config.Config
	// ConfigFile is shown on the settings screen, Hooks.SetConfig writes it.
	ConfigFile string
	// AutoTheme is what ui.theme = "auto" resolves to on this terminal, dark or light.
	// Empty when the start did not ask the terminal because the file named a theme, auto picked on the settings screen then waits for the next start.
	AutoTheme string
	Demo      bool
	// Offline starts the interface in offline mode: no engine runs until R and a yes go online through Hooks.GoOnline.
	Offline  bool
	FirstRun bool
	// DataCenters are the Wrike hosts the sign in screen offers next to the detection, in the order shown.
	DataCenters  []string
	SignedInWith string // SignedInWithToken or SignedInWithBrowser, empty on a first run and in the demo
	SignedInApp  string // the client id of a stored browser session, for the settings screen
	Now          func() time.Time
}

type screen int

const (
	screenMain screen = iota
	screenTimesheet
	screenChanges
	screenInbox
	screenSettings
	screenFirstRun
)

type overlay int

const (
	overlayNone overlay = iota
	overlayHelp
	overlaySearch
	overlayDialog
)

type Model struct {
	opts    Options
	width   int
	height  int
	theme   Theme
	keys    KeyMap
	actions []taskAction // taskActionTable(keys), built once, the task bindings never change while the process runs
	help    help.Model

	screen  screen
	overlay overlay
	focus   pane
	shape   shape
	// The sidebar pane is out of the window and the focus cycle while hidden, the choice is kept in the store meta.
	sidebarHidden bool

	status        statusModel
	firstRun      firstRunModel
	ref           refData
	sidebar       sidebarModel
	list          taskListModel
	board         boardModel
	detail        taskDetailModel
	search        searchModel
	changes       changesModel
	inbox         inboxModel
	timesheet     timesheetModel
	settings      settingsModel
	dialog        dialog
	moveConfirmed bool // the saved yes to the first H or L, read at start and set on the yes

	// pickerSeq numbers the picker loads, pickerShown is the one the first run or the Follow box shows.
	// Each change of the spaces starts a load, and one that read the store earlier can answer later.
	pickerSeq, pickerShown int

	selectedNode   treeNode
	unasked        bool // the list is on a node a reload moved it to, not one the user picked, and the pane keeps its task until they move
	selectedTaskID string
	pendingDate    string // date a new timesheet entry is for, set while search stands in as its task picker
	threadAsked    string // the task whose thread was asked for, so a reload does not ask again while it stays selected
	threadWanted   string // the task enter asked for before its detail loaded, asked for when the load lands
	lastClick      click  // what the last click landed on, a second one there in time is a double click
	held           held
	selection      selection
	// back is the task the last jump from the related box left, and backOn the task it landed on,
	// the box on that task offers the way back.
	back   store.Task
	backOn string
	// relatedSeq numbers the related boxes, a fetch answer for a box closed or opened again since is dropped.
	relatedSeq int
}

func New(o Options) Model {
	if o.Now == nil {
		o.Now = time.Now
	}
	m := Model{opts: o, theme: NewTheme(o.Config.UI), keys: defaultKeyMap(), help: help.New(), focus: paneList}
	m.actions = taskActionTable(m.keys)
	m.sidebar = newSidebar(m.keys, m.theme.HidePrefixes)
	m.list = newTaskList(m.keys)
	m.detail.keys = m.keys
	m.search = newSearch(m.keys)
	m.changes.keys = m.keys
	m.inbox.keys = m.keys
	m.timesheet.keys = m.keys
	m.settings = newSettings(o.Config, o.Config.UI.Theme, o.ConfigFile, m.keys)
	m.settings.setSignedIn(o.SignedInWith, o.SignedInApp)
	m.settings.editable = o.Hooks.SetConfig != nil
	m.board.keys = m.keys
	// The config comes as the file has it, the same way a save hands it back, and one place turns it into the theme on screen.
	m.applyConfig(o.Config)
	m.status.demo = o.Demo
	if o.Demo {
		m.status.state = "idle"
		m.status.lastSynced = o.Now()
	}
	if o.Offline {
		m.status.state = "offline_mode"
		m.keys.Refresh.SetHelp("R", "go online")
	}
	if o.FirstRun {
		m.screen = screenFirstRun
		m.firstRun = m.newFirstRun("")
	}
	return m
}

// applyHelpGlyphs follows the theme: bubbles joins help entries with a bullet and truncates with a real ellipsis, both non ASCII.
// The colors of the hints come in a dark and a light set.
func (m *Model) applyHelpGlyphs() {
	plain := help.New()
	m.help.Styles = help.DefaultStyles(m.theme.dark())
	m.help.ShortSeparator, m.help.FullSeparator, m.help.Ellipsis = plain.ShortSeparator, plain.FullSeparator, plain.Ellipsis
	if m.theme.ASCII {
		m.help.ShortSeparator, m.help.FullSeparator = "  ", "    "
		m.help.Ellipsis = "..."
	}
}

// applyConfig takes the config over, at the start and after a save: the theme and the glyphs, the hidden prefixes of the sidebar, the list and the board, and the settings rows.
// A theme set to auto resolves to what the start detected, the render path never asks the terminal.
// When the start did not ask, the file named a theme then, the colors on screen stay as they are until the next start.
func (m *Model) applyConfig(cfg config.Config) {
	theme := cfg.UI.Theme
	if theme == "auto" {
		cfg.UI.Theme = m.opts.AutoTheme
		if cfg.UI.Theme == "" {
			cfg.UI.Theme = m.opts.Config.UI.Theme
		}
	}
	m.opts.Config = cfg
	m.theme = NewTheme(cfg.UI)
	m.applyHelpGlyphs()
	m.sidebar.setHidePrefixes(m.theme.HidePrefixes)
	m.settings.setConfig(cfg, theme)
	// The detail pane is drawn with the theme's colors and glyphs and the sidebar's width follows the prefixes, both live in the layout.
	if m.width > 0 {
		m.syncPaneSizes()
	}
}

// browserSignIn is true when the sign in screen offers the browser: the config names an app and main gave the hook.
func (m Model) browserSignIn() bool {
	return m.opts.Hooks.SignIn != nil && m.opts.Config.OAuth.ClientID != ""
}

func (m Model) newFirstRun(notice string) firstRunModel {
	oauth := m.opts.Config.OAuth
	f := newFirstRun(stepSignIn, notice, m.keys, m.browserSignIn(), oauth.ClientSecret == "", oauth.ClientID)
	f.hosts, f.configHost = m.opts.DataCenters, m.opts.Config.Host
	return f
}

// panes is the pane order of the current shape, what tab cycles through and the layout slides over.
// A hidden sidebar is not in it.
func (m Model) panes() []pane {
	order := []pane{paneSidebar, paneList, paneDetail}
	if m.shape == shapeBoard {
		order[1] = paneBoard
	}
	if m.sidebarHidden {
		return order[1:]
	}
	return order
}

// layout is where the panes of the main screen are.
func (m Model) layout() layout { return m.layoutFor(m.layoutFocus()) }

// layoutFocus is the pane the panes are laid out for: the focused one, except after a click, see held.
func (m Model) layoutFocus() pane {
	if m.held.on && m.held.focus == m.focus {
		// A resize or a hidden sidebar can take the focused pane out of the window the click held.
		if lay := m.layoutFor(m.held.window); slices.Contains(lay.visible, m.focus) {
			return m.held.window
		}
	}
	return m.focus
}

func (m Model) layoutFor(focus pane) layout {
	if m.shape == shapeBoard {
		return computeBoardLayout(m.width, m.height-1, focus, m.sidebar.width())
	}
	return computeLayout(m.width, m.height-1, focus, m.sidebar.width(), m.panes())
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(m.loadRef(), m.loadScopes(), m.loadCounts(), m.loadFlags())
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.held.on && m.held.focus != m.focus {
		// The focus went on from the pane a click had put it on, and from here the window follows the focus again.
		m.held = held{}
	}
	if m.held.on && m.screen != screenMain {
		// A request from the command line, a lost scope or a rejected token put another screen up with no key.
		// The hold is the main screen's and ends with it, or the first esc on the new screen would be spent on panes nobody sees.
		m.release()
	}
	if m.selection.screen != m.screen {
		// The same for a press and for a selection: the cells they name are of the screen that was up.
		m.selection = selection{}
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.selection = selection{}
		m.search.visible = searchMaxRows(m.height)
		m.syncPaneSizes()
		if d, ok := m.dialog.(timelogDialog); ok {
			d.setWidth(m.dialogWidth())
			m.dialog = d
		}
		return m, nil
	case tea.KeyPressMsg:
		msg = legacyKey(msg)
		// A key moves what is on screen, the selection was made on the screen before.
		m.selection = selection{}
		if m.release() && key.Matches(msg, m.keys.Back) {
			// The panes a click held are let go, esc does no more than that: the pane beside the board closes before the board is left.
			return m, nil
		}
		return m.handleKey(msg)
	case tea.PasteMsg:
		m.release()
		return m.handlePaste(msg)
	case tea.MouseClickMsg:
		return m.handleClick(msg)
	case tea.MouseWheelMsg:
		return m.handleWheel(msg)
	case tea.MouseMotionMsg:
		return m.handleMotion(msg)
	case tea.MouseReleaseMsg:
		return m.handleRelease(msg)
	case SyncStateMsg:
		return m.onSyncState(msg.State)
	case setConfigMsg:
		return m, m.saveConfig(msg.key, msg.value)
	case configSavedMsg:
		m.applyConfig(msg.cfg)
		m.settings = m.settings.endEdit()
		text := msg.key + " saved"
		switch msg.key {
		case "offline":
			text += ", read at the next start"
		case "ui.theme":
			if msg.cfg.UI.Theme == "auto" && m.opts.AutoTheme == "" {
				text += ", auto applies at the next start"
			}
		case "poll_interval":
			// Only an engine between cycles restarts its wait with the new interval, offline mode, a backoff and a sign in wait do not.
			if m.status.state == "" || m.status.state == "idle" || m.status.state == "syncing" {
				text += fmt.Sprintf(", next check in %ds", int(msg.cfg.PollInterval.Seconds()))
			} else {
				text += ", applies to the next check"
			}
		}
		return m, m.status.show(text, false)
	case configSaveFailedMsg:
		m.settings = m.settings.saveFailed()
		// The loader names the file first, the footer of the screen does that already and the bar would cut the reason off.
		return m, m.status.show(strings.TrimPrefix(msg.err.Error(), "reading "+m.opts.ConfigFile+": "), true)
	case WentOfflineMsg:
		// Offline mode as --offline starts it, see New, under a state of its own: the bar says what happened and what to press
		// for as long as it lasts, the toast carries the reason, which names every host asked.
		m.opts.Offline = true
		m.keys.Refresh.SetHelp("R", "go online")
		m.status.state = "no_data_center"
		m.syncPaneSizes()
		return m, m.status.show("could not detect the Wrike data center: "+msg.Reason, true)
	case StoreChangedMsg:
		cmd := m.reload(msg.Entities)
		return m, cmd
	case ScopesLostMsg:
		if m.screen == screenFirstRun {
			// The first run's own picker is on screen and shows the new account's spaces.
			return m, nil
		}
		// The box opens on the settings screen, the one the picker's answer opens it on.
		return m, tea.Batch(m.openScreen(screenSettings), intent(openScopesMsg{}),
			intent(toastMsg{text: "the followed spaces and projects are not in this account, pick them again"}))
	case ControlMsg:
		return m.control(msg)
	case OutboxChangedMsg:
		m.status.pending, m.status.failed = msg.Pending, msg.Failed
		if m.screen == screenChanges {
			return m, m.loadChanges()
		}
		if m.selectedNode.kind == nodeNone {
			// The queue can change before the tree lands, and there is no list to reread until a node is picked.
			return m, m.reloadTask()
		}
		// The pending and failed markers live on the task row and on the detail header, so a queue change rereads both.
		return m, tea.Batch(m.loadTasks(m.selectedNode, m.sidebar.crumb(m.selectedNode), m.swapWatch(), false), m.reloadTask())
	case toastMsg:
		return m, m.status.show(msg.text, msg.isErr)
	case toastExpiredMsg:
		if msg.seq == m.status.toastSeq {
			m.status.toast = ""
		}
		return m, nil
	case errMsg:
		slog.Error("ui", "error", msg.err)
		return m, m.status.show(msg.err.Error(), true)
	case refLoadedMsg:
		m.ref = msg.ref
		m.settings.budget = budgetRowText(m.opts.Config.Budget, msg.ref.customFields, msg.ref.effortUnavailable)
		// The by assignee grouping and the columns read contacts and workflows off the list's own copy.
		m.list.ref = msg.ref
		m.list.regroup()
		// Contact names and status names are drawn from ref, so the detail has to be built again once it lands.
		m.syncPaneSizes()
		// The tree needs meID for the open task count and statuses for the project glyphs, both live on ref,
		// and the detail's budget was resolved against the custom fields of its load, so the task is read again with these.
		// The inbox count needs the user's id, which arrives here, and a contact change can rename an author on the screen.
		cmds := []tea.Cmd{m.loadTree(false), m.reloadTask(), m.loadUnread()}
		if m.screen == screenTimesheet {
			// The row glyphs were resolved against the reference data of their load, the week is read again with this one.
			cmds = append(cmds, m.loadWeek(m.timesheet.weekStart))
		}
		if m.screen == screenInbox {
			cmds = append(cmds, m.loadInbox())
		}
		return m, tea.Batch(cmds...)
	case treeLoadedMsg:
		before, had := m.sidebar.current()
		m.sidebar.setTree(msg.nodes, msg.pins)
		m.list.folders = newFolderIndex(msg.nodes)
		m.list.regroup()
		m.syncPaneSizes()
		n, ok := m.sidebar.current()
		if !ok {
			return m, nil
		}
		if had && n.id != before.id && !msg.asked {
			// The node left the sidebar and the cursor went where reselect put it: the nearest parent still in the tree,
			// My tasks when the whole space left, or the row at the old height.
			// That move is the reload's, not the user's: the list shows the new node, the pane keeps its task, and the bar says what moved.
			// A user who thinks a key goes to the task they opened must never find it went to another one.
			// The rows land on the pane's task when they hold it, a parent lists the tasks of its subtree.
			m.selectedNode, m.unasked = n, true
			text := displayTitle(before.title, m.theme.HidePrefixes) + " left the sidebar, the list shows " + displayTitle(n.title, m.theme.HidePrefixes)
			return m, tea.Batch(m.loadTasks(n, m.sidebar.crumb(n), m.selectedTaskID, false), intent(toastMsg{text: text}))
		}
		if msg.asked {
			return m, intent(nodeSelectedMsg{node: n})
		}
		// The same node as before, or the first tree: its rows are read again, and a pane held through an earlier move stays held,
		// the user still picked nothing. Not through nodeSelectedMsg, which is the user's pick and ends the hold.
		m.selectedNode = n
		return m, m.loadTasks(n, m.sidebar.crumb(n), "", false)
	case focusMsg:
		if m.screen == screenTimesheet {
			// The detail pane names the list on h, beside the grid that means the grid.
			m.timesheet.detailFocus = false
			return m, nil
		}
		if m.sidebarHidden && msg.pane == paneSidebar {
			// h on the list names the sidebar, hidden it is not there to go to.
			return m, nil
		}
		prev := m.focus
		m.focus = msg.pane
		// The children name the list, the shape decides whether that means the list or the board.
		if m.shape == shapeBoard && m.focus == paneList {
			m.focus = paneBoard
		}
		if m.shape == shapeList && m.focus == paneBoard {
			m.focus = paneList
		}
		m.syncPaneSizes()
		return m, m.afterFocus(prev)
	case nodeSelectedMsg:
		m.selectedNode, m.unasked = msg.node, false
		return m, m.loadTasks(msg.node, m.sidebar.crumb(msg.node), "", false)
	case tasksLoadedMsg:
		// Loads run in the background, so an answer for a node the sidebar has left since is dropped,
		// or two quick moves could leave the list showing the folder passed on the way.
		if msg.nodeID != m.selectedNode.id {
			return m, nil
		}
		// The pane follows the row under the cursor when the user moves the list to another node, when the load names a row
		// to land on (a create), and when the selected task was among the rows before, so a task that left the folder
		// or got its real id after a swap is not shown on.
		// A task the rows did not hold is one a jump brought in from outside the folder on screen, and the reloads
		// after a sync or an outbox change leave it in the pane, only a move to the list or the board replaces it (afterFocus).
		// A move to another node that a reload made by itself is not the user's, the pane keeps its task, see treeLoadedMsg.
		// That holds for every load of the node until the user moves, a sync loads the tree twice and the second load reads the node again,
		// so the hold is on the model and not on one answer, the two reads land in either order.
		follow := m.selectedTaskID == "" || !m.unasked && (msg.nodeID != m.list.nodeID || msg.lift || m.list.has(m.selectedTaskID))
		if m.list.nodeID != msg.nodeID && (msg.selectID == "" || m.unasked) {
			m.list.cursor = 0
		}
		found := m.list.setRows(msg.nodeID, msg.crumb, msg.tasks, msg.states, msg.selectID, msg.lift)
		if !found && m.shape == shapeBoard {
			// The selected card left the board, a status move onto a hidden status does that, so the cursor stays in its cell.
			m.list.cursor = m.board.fallback(&m.list)
		}
		if m.shape == shapeBoard {
			// In the list shape the board has no width yet, and a window placed at width zero would stick to the cursor column.
			m.board.fit(&m.list, m.theme.HidePrefixes)
		}
		// The list reloads behind the timesheet after every drain and every sync, its row must not replace the pane's task.
		if m.paneBesideGrid() {
			return m, nil
		}
		if !follow {
			if cur, ok := m.list.current(); m.unasked && ok && cur.task.ID == m.selectedTaskID {
				// The rows landed on the pane's task, the list and the pane agree again and the next loads follow the cursor as usual.
				m.unasked = false
			} else if m.unasked && m.screen == screenMain && (m.focus == paneList || m.focus == paneBoard) {
				// The highlighted row is not the task in the pane, so the pane takes the focus and the keys with it, as after a jump.
				// The way back to the list puts its row in the pane.
				// In the sidebar, or behind another screen, the focus stays where it is, selectedTask reads the pane while the list lacks its task.
				// A move would take the next key away from the pane the user is in and slide the sidebar out at some widths.
				// Not through focusMsg: nothing was opened, so the task is not marked opened and its thread is not asked for again.
				m.focus = paneDetail
				m.syncPaneSizes()
			}
			return m, nil
		}
		if cur, ok := m.list.current(); ok && cur.task.ID != m.selectedTaskID {
			return m, m.showRow(cur.task.ID)
		}
		m.clearIfListEmpty()
		return m, nil
	case taskSelectedMsg:
		// The intent travels through the queue, and a list load that lands before it can leave the list without that row.
		// Such a late selection is dropped, or an empty folder would show a task from the folder before.
		if !m.list.has(msg.id) || m.paneBesideGrid() {
			return m, nil
		}
		return m, m.showRow(msg.id)
	case taskLoadedMsg:
		// The cursor is free to move while the read runs, so an answer for a task nobody is on any more is dropped.
		if msg.asked != m.selectedTaskID {
			return m, nil
		}
		// The read may have followed a swap, the selection follows it too.
		m.selectTask(msg.task.ID)
		m.detail.set(msg)
		m.syncPaneSizes()
		if m.threadWanted == msg.task.ID {
			// Enter came before the detail, see askThread.
			m.threadWanted = ""
			return m, m.askThread(msg.task.ID)
		}
		return m, m.restOnThread(msg.task)
	case threadRestMsg:
		// The cursor may have moved on, or the stamp landed meanwhile, then the rest asks nothing.
		if msg.id != m.selectedTaskID {
			return m, nil
		}
		return m, m.askThread(msg.id)
	case threadFetchedMsg:
		if msg.err != nil {
			slog.Warn("thread fetch", "task", msg.id, "error", msg.err)
			// The next rest or enter on the same task asks again.
			if m.threadAsked == msg.id {
				m.threadAsked = ""
			}
		}
		return m, nil
	case taskGoneMsg:
		if msg.id != m.selectedTaskID {
			return m, nil
		}
		// Without this the detail and the action keys would stay on the task from before.
		m.selectTask("")
		m.detail = taskDetailModel{keys: m.keys}
		m.syncPaneSizes()
		gone := intent(toastMsg{text: "that task is no longer in the cache", isErr: true})
		if m.focus == paneDetail && m.screen != screenTimesheet {
			// An empty pane with the focus answers every key with "no task selected", the list has a row to put in it, see afterFocus.
			return m, tea.Batch(gone, intent(focusMsg{pane: paneList}))
		}
		return m, gone
	case firstRunSubmitTokenMsg:
		return m, m.verifyToken(msg.token, msg.host)
	case firstRunStartSignInMsg:
		return m, m.startSignIn(msg.attempt, msg.secret)
	case firstRunCopyAddressMsg:
		return m, m.copyText(msg.address, "address copied")
	case signInStartedMsg:
		var cmd tea.Cmd
		m.firstRun, cmd = m.firstRun.Update(msg)
		if msg.err == nil && msg.attempt == m.firstRun.attempt {
			cmd = tea.Batch(cmd, waitSignIn(msg.attempt, msg.signIn.Result))
		}
		return m, cmd
	case signInResultMsg:
		// A cancelled attempt answers too, late, and esc moved the counter on.
		if msg.attempt != m.firstRun.attempt || m.firstRun.signIn == nil {
			return m, nil
		}
		m.firstRun.signIn = nil
		return m.Update(tokenVerifiedMsg{name: msg.name, err: msg.err, browser: true, app: msg.app})
	case firstRunConfirmScopesMsg:
		return m, tea.Batch(m.saveScopes(msg.scopes, ""), m.firstRun.spinner.Tick)
	case scopesLoadedMsg:
		m.settings.setScopes(msg.scopes)
		if m.screen == screenFirstRun {
			var cmd tea.Cmd
			m.firstRun, cmd = m.firstRun.Update(msg)
			return m, cmd
		}
		return m, nil
	case openScopesMsg:
		cmd := m.loadPicker()
		return m, cmd
	case toggleSidebarMsg:
		cmd := m.toggleSidebar()
		return m, cmd
	case savedFlagsMsg:
		m.moveConfirmed = msg.moveConfirmed
		m.settings.setMoveConfirmed(msg.moveConfirmed)
		if msg.sidebarHidden {
			m.setSidebarHidden(true)
		}
		return m, nil
	case pickerLoadedMsg:
		if msg.seq < m.pickerShown {
			return m, nil
		}
		m.pickerShown = msg.seq
		if m.screen == screenSettings {
			if d, ok := m.dialog.(scopesDialog); ok && m.overlay == overlayDialog {
				// The spaces landed while the box was open, see reload.
				next, cmd := d.reload(msg)
				m.dialog = next
				return m, cmd
			}
			d, cmd := newScopesDialog(pickerItems(msg, followedSet(msg.followed)), msg.followed)
			m.openDialog(d)
			return m, cmd
		}
		if m.screen == screenFirstRun {
			var cmd tea.Cmd
			m.firstRun, cmd = m.firstRun.Update(msg)
			return m, cmd
		}
		return m, nil
	case submitScopesMsg:
		return m, m.saveScopes(msg.scopes, msg.toast)
	case scopesSavedMsg:
		m.settings.setScopes(msg.scopes)
		if m.screen == screenFirstRun {
			var cmd tea.Cmd
			m.firstRun, cmd = m.firstRun.Update(scopesLoadedMsg{scopes: msg.scopes})
			return m, cmd
		}
		return m, tea.Batch(m.status.show(msg.toast, false), m.loadTree(true))
	case hostLoadedMsg:
		m.settings.host = msg.host
		return m, nil
	case firstRunFinishedMsg:
		if m.firstRun.reauth {
			// verifyToken restarted the engine, so a cycle is already running and the bar would otherwise still read as rejected.
			m.status.state = "syncing"
		}
		m.screen = screenMain
		return m, tea.Batch(m.loadRef(), m.loadScopes())
	case tokenVerifiedMsg:
		var sw *SwitchNeeded
		if errors.As(msg.err, &sw) {
			m.firstRun.verifying = false
			m.openDialog(switchDialog{sw: sw, signIn: true, browser: msg.browser, app: msg.app})
			return m, nil
		}
		var cmd tea.Cmd
		m.firstRun, cmd = m.firstRun.Update(msg)
		if msg.err == nil {
			with := SignedInWithToken
			if msg.browser {
				with = SignedInWithBrowser
			}
			m.settings.setSignedIn(with, msg.app)
		}
		if msg.err == nil && !m.firstRun.reauth {
			cmd = tea.Batch(cmd, m.loadPicker(), m.firstRun.spinner.Tick)
		}
		return m, cmd
	case runSearchMsg:
		return m, m.runSearch(msg.seq, msg.query)
	case searchResultsMsg:
		var cmd tea.Cmd
		m.search, cmd = m.search.Update(msg)
		return m, cmd
	case openTaskMsg:
		var leaving tea.Cmd
		if m.screen == screenInbox {
			leaving = m.leaveInbox()
		}
		next, cmd := m.jumpToTask(msg.task.ID, msg.task.ParentIDs, m.mine(msg.task.ResponsibleIDs))
		return next, tea.Batch(cmd, leaving)
	case relatedLoadedMsg:
		return m.fillRelated(msg)
	case reachMsg:
		return m, m.reach(msg)
	case reachedMsg:
		return m.reached(msg)
	case openBesideMsg:
		// The intent travels through the queue, a key typed right after enter can have left the timesheet already.
		if m.screen != screenTimesheet {
			return m, nil
		}
		if m.timesheet.detailOpen && msg.id == m.selectedTaskID && m.detail.loaded && m.detail.task.ID == msg.id {
			// The pane followed the row here already, enter only hands it the keys.
			// A pane still on the row before, its read of this one not landed, is opened afresh below instead.
			m.timesheet.detailFocus = true
			return m, tea.Batch(m.markOpened(msg.id), m.askThread(msg.id))
		}
		// The pane starts empty rather than show the main screen's task until the read lands.
		m.timesheet.detailOpen, m.timesheet.detailFocus = true, true
		m.selectTask(msg.id)
		m.detail = taskDetailModel{keys: m.keys}
		m.syncPaneSizes()
		// A deliberate open, like enter on the main screen, so the thread of the task gets refreshed.
		return m, tea.Batch(m.loadTask(msg.id), m.markOpened(msg.id))
	case searchPickMsg:
		m.overlay, m.search.pickMode = overlayNone, false
		m.search.blur()
		cmd := m.openTimelogDialog(msg.task.ID, msg.task.Title, nil, m.pendingDate)
		return m, cmd
	case notesLoadedMsg:
		if d, ok := m.dialog.(timelogDialog); ok && m.overlay == overlayDialog && d.taskID == msg.taskID {
			// The notes landed while the box is open, see openTimelogDialog.
			// A second read for the same box starts the steps over, a position in the old list could count past the new one.
			d.notes, d.noteIdx = msg.notes, -1
			m.dialog = d
		}
		return m, nil
	case closeDialogMsg:
		m.overlay, m.dialog = overlayNone, nil
		return m, nil
	case openConfirmMsg:
		m.openDialog(confirmDialog{prompt: msg.prompt, onYes: msg.onYes})
		return m, nil
	case goOnlineMsg:
		return m.goOnline()
	case confirmSwitchMsg:
		d := msg.d
		if d.signIn {
			// The spinner stopped when the box opened, the move, the keychain write and the engine start take a moment.
			m.firstRun.verifying = true
			return m, tea.Batch(m.firstRun.spinner.Tick, func() tea.Msg {
				name, err := d.sw.Confirm()
				return tokenVerifiedMsg{name: name, err: err, browser: d.browser, app: d.app}
			})
		}
		m.status.state = "syncing"
		return m, func() tea.Msg {
			_, err := d.sw.Confirm()
			return switchDoneMsg{err: err}
		}
	case switchDeclinedMsg:
		if msg.d.signIn && m.screen == screenFirstRun {
			m.firstRun.errText = msg.d.sw.Declined()
			m.firstRun.focus()
		}
		return m, nil
	case switchLoadedMsg:
		switch {
		case msg.err != nil:
			return m, m.status.show(msg.err.Error(), true)
		case msg.sw == nil:
			// The credential changed back meanwhile, the hook let the engine go on already.
			return m, m.status.show("the sign in matches the cache again", false)
		}
		m.openDialog(switchDialog{sw: msg.sw})
		return m, nil
	case switchDoneMsg:
		if msg.err != nil {
			// The engine still waits for the answer, R asks again.
			m.status.state = "another_account"
			return m, m.status.show(msg.err.Error(), true)
		}
		return m, m.status.show("the queue goes to the new account", false)
	case changesLoadedMsg:
		m.changes.set(msg.rows)
	case inboxLoadedMsg:
		// A load that lands after the screen was left would be rows nobody saw, the next open loads its own.
		if m.screen == screenInbox {
			m.inbox.set(msg.rows, msg.seenTo)
		}
	case inboxUnreadMsg:
		m.status.unread = msg.count
		return m, nil
	case weekLoadedMsg:
		m.timesheet.set(msg)
		if m.timesheet.detailFocus {
			// The keys are in the pane, it keeps its task even when the reload dropped its row and the cursor moved.
			return m, nil
		}
		follow := m.followTimesheetRow()
		return m, follow
	case loadWeekMsg:
		return m, m.loadWeek(msg.start)
	case newEntryMsg:
		if msg.taskID == "" {
			m.pendingDate = msg.date
			m.overlay = overlaySearch
			cmd := m.search.reset()
			m.search.pickMode = true
			return m, cmd
		}
		cmd := m.openTimelogDialog(msg.taskID, m.timesheet.titleFor(msg.taskID), nil, msg.date)
		return m, cmd
	case editEntryMsg:
		if timelogLocked(msg.log) {
			return m, m.status.show("this entry is locked or approved in Wrike and cannot be changed", true)
		}
		cmd := m.openTimelogDialog(msg.log.TaskID, m.timesheet.titleFor(msg.log.TaskID), &msg.log, "")
		return m, cmd
	case deleteEntryMsg:
		if timelogLocked(msg.log) {
			return m, m.status.show("this entry is locked or approved in Wrike and cannot be changed", true)
		}
		prompt := fmt.Sprintf("Delete %s on %s?", hoursText(msg.log.Hours), msg.log.TrackedDate)
		m.openDialog(confirmDialog{prompt: prompt, onYes: deleteTimelogMsg{id: msg.log.ID}})
		return m, nil
	case pickEntryMsg:
		m.openDialog(newEntryPicker(msg.logs, msg.forDelete))
		return m, nil
	case retryWriteMsg:
		if m.opts.Offline {
			return m, intent(toastMsg{text: ErrOffline.Error()})
		}
		st := m.opts.Store
		return m, m.enqueueWriteOp(func(ctx context.Context) error { return st.Outbox().Retry(ctx, msg.id) }, "Retrying")
	case discardWriteMsg:
		st := m.opts.Store
		return m, m.enqueueWriteOp(func(ctx context.Context) error { return st.Outbox().Discard(ctx, msg.id) }, "Discarded")
	case writeQueuedMsg:
		m.status.pending, m.status.failed = msg.pending, msg.failed
		cmds := []tea.Cmd{m.status.show(msg.toast, false), m.reloadCurrent(msg.selectID)}
		if m.screen == screenChanges {
			cmds = append(cmds, m.loadChanges())
		}
		if m.screen == screenTimesheet {
			cmds = append(cmds, m.loadWeek(m.timesheet.weekStart))
		}
		return m, tea.Batch(cmds...)
	case editorDoneMsg:
		// The temp file is a small OS side effect of the editor path,
		// the text itself still goes through a submit message so it reaches the outbox by the same path as a dialog.
		// A file that cannot be read is treated as empty, there is nothing better to send.
		if msg.err != nil {
			_ = os.Remove(msg.path)
			return m, m.status.show("editor failed: "+msg.err.Error(), true)
		}
		text, _ := os.ReadFile(msg.path)
		if untouched(msg.edit, text) && msg.elapsed < editorWindowReturn {
			// An editor that came back at once without writing has opened the file in a window of its own,
			// so the file stays for the window and the box sends it later.
			m.openDialog(editorWindowDialog{taskID: msg.taskID, path: msg.path, edit: msg.edit})
			return m, nil
		}
		_ = os.Remove(msg.path)
		return m, m.finishEditorFile(msg.taskID, msg.edit, text)
	case descriptionReadyMsg:
		cmd, err := openEditor(msg.task.ID, &descriptionEdit{html: msg.task.Description, text: EditorText(msg.task.Description)})
		if err != nil {
			return m, m.status.show(err.Error(), true)
		}
		return m, cmd
	case submitDescriptionMsg:
		st := m.opts.Store
		return m, m.enqueue(func(ctx context.Context) error {
			_, err := st.Outbox().EnqueueTaskUpdate(ctx, msg.taskID, store.TaskUpdatePayload{Description: msg.html})
			return err
		}, "Description updated")
	case submitCommentMsg:
		st, meID := m.opts.Store, m.ref.meID
		return m, m.enqueue(func(ctx context.Context) error {
			_, err := st.Outbox().EnqueueComment(ctx, msg.taskID, meID, msg.text)
			return err
		}, "Comment queued")
	case confirmedMoveMsg:
		return m, tea.Batch(m.setMoveConfirmed(true), m.moveAfterYes(msg))
	case toggleMoveAskMsg:
		return m, m.setMoveConfirmed(!m.moveConfirmed)
	case submitStatusMsg:
		st := m.opts.Store
		return m, m.enqueue(func(ctx context.Context) error {
			_, err := st.Outbox().EnqueueTaskUpdate(ctx, msg.taskID, store.TaskUpdatePayload{CustomStatusID: msg.statusID, Status: msg.group})
			return err
		}, "Status set to "+msg.name)
	case submitAssigneesMsg:
		st := m.opts.Store
		return m, m.enqueue(func(ctx context.Context) error {
			_, err := st.Outbox().EnqueueTaskUpdate(ctx, msg.taskID, store.TaskUpdatePayload{AddResponsibles: msg.add, RemoveResponsibles: msg.remove})
			return err
		}, "Assignees updated")
	case submitDatesMsg:
		st := m.opts.Store
		dates := msg.dates
		return m, m.enqueue(func(ctx context.Context) error {
			_, err := st.Outbox().EnqueueTaskUpdate(ctx, msg.taskID, store.TaskUpdatePayload{Dates: &dates})
			return err
		}, "Dates updated")
	case submitBudgetMsg:
		// The box was opened on the detail's budget, which says where the task's budget lives.
		if !m.detail.loaded || m.detail.task.ID != msg.taskID {
			return m, m.status.show("the selection changed, open the budget again", true)
		}
		p, ok := budgetPayload(m.detail.budget, msg.hours)
		if !ok {
			return m, m.status.show("the budget has no field to write to, open the budget again", true)
		}
		st := m.opts.Store
		return m, m.enqueue(func(ctx context.Context) error {
			_, err := st.Outbox().EnqueueTaskUpdate(ctx, msg.taskID, p)
			return err
		}, "Budget updated")
	case submitCreateMsg:
		st, meID := m.opts.Store, m.ref.meID
		p := store.TaskCreatePayload{Title: msg.title}
		// The reference data may not have loaded yet, then there is nobody to assign.
		if msg.assignMe && meID != "" {
			p.Responsibles = []string{meID}
		}
		toast := "Task added"
		if msg.where != "" {
			toast += " to " + msg.where
		}
		return m, m.enqueueSelecting(func(ctx context.Context) (string, error) {
			id, err := st.Outbox().EnqueueTaskCreate(ctx, msg.folderID, p)
			if err != nil {
				return "", err
			}
			return store.LocalID(id), nil
		}, toast)
	case submitTitleMsg:
		st := m.opts.Store
		return m, m.enqueue(func(ctx context.Context) error {
			_, err := st.Outbox().EnqueueTaskUpdate(ctx, msg.taskID, store.TaskUpdatePayload{Title: msg.title})
			return err
		}, "Title updated")
	case submitFilterMsg:
		return m, m.setNarrow(msg.filter)
	case submitImportanceMsg:
		st := m.opts.Store
		return m, m.enqueue(func(ctx context.Context) error {
			_, err := st.Outbox().EnqueueTaskUpdate(ctx, msg.taskID, store.TaskUpdatePayload{Importance: msg.importance})
			return err
		}, "Importance set to "+msg.importance)
	case submitFoldersMsg:
		st := m.opts.Store
		return m, m.enqueue(func(ctx context.Context) error {
			_, err := st.Outbox().EnqueueTaskUpdate(ctx, msg.taskID, store.TaskUpdatePayload{AddParents: msg.add, RemoveParents: msg.remove})
			return err
		}, foldersToast(msg.add, msg.remove, m.list.folders.title))
	case submitTimelogMsg:
		st, meID := m.opts.Store, m.ref.meID
		if msg.timelogID == "" {
			if m.screen == screenTimesheet {
				// A new task's row appears with the reload that follows, the cursor goes with it.
				m.timesheet.focusTask = msg.taskID
			}
			return m, m.enqueue(func(ctx context.Context) error {
				_, err := st.Outbox().EnqueueTimelogCreate(ctx, msg.taskID, meID, store.TimelogCreatePayload{Hours: msg.hours, TrackedDate: msg.date, Comment: msg.comment})
				return err
			}, "Logged "+hoursText(msg.hours))
		}
		return m, m.enqueue(func(ctx context.Context) error {
			_, err := st.Outbox().EnqueueTimelogUpdate(ctx, msg.timelogID, store.TimelogUpdatePayload{Hours: msg.hours, TrackedDate: msg.date, Comment: msg.comment})
			return err
		}, "Time entry updated")
	case deleteTimelogMsg:
		st := m.opts.Store
		return m, m.enqueue(func(ctx context.Context) error {
			_, err := st.Outbox().EnqueueTimelogDelete(ctx, msg.id)
			return err
		}, "Time entry deleted")
	}
	if m.screen == screenFirstRun {
		var cmd tea.Cmd
		m.firstRun, cmd = m.firstRun.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m Model) onSyncState(state string) (tea.Model, tea.Cmd) {
	m.status.state = state
	var cmd tea.Cmd
	switch state {
	case "idle":
		m.status.lastSynced = m.opts.Now()
	case "offline", "failed":
		if m.status.since.IsZero() {
			m.status.since = m.opts.Now()
		}
	case "auth_required":
		if m.screen != screenFirstRun {
			// The way back lands on the main screen, which must not find the pane beside the grid still open, and the inbox writes what was read.
			cmd = m.leaveScreen()
			m.screen = screenFirstRun
			notice := "Wrike did not accept the stored token. Paste it again to continue."
			switch {
			case m.settings.signedIn == SignedInWithBrowser:
				notice = "Wrike no longer accepts the session. Sign in again to continue."
			case m.browserSignIn():
				// The box below is the browser one, the token field is a tab away.
				notice = "Wrike did not accept the stored token. Sign in again to continue."
			}
			m.firstRun = m.newFirstRun(notice)
			m.firstRun.reauth = true
		}
	}
	if state != "offline" && state != "failed" {
		m.status.since = time.Time{}
	}
	return m, cmd
}

// reload re-reads what is on screen for the caches that changed.
func (m *Model) reload(entities []string) tea.Cmd {
	var cmds []tea.Cmd
	if slices.Contains(entities, "contacts") || slices.Contains(entities, "workflows") || slices.Contains(entities, "custom_fields") {
		cmds = append(cmds, m.loadRef())
	}
	if slices.Contains(entities, "folders") || slices.Contains(entities, "spaces") || slices.Contains(entities, "tasks") {
		cmds = append(cmds, m.loadTree(false))
	}
	// The first sync writes tasks before the tree is on screen, and the zero node has no folder to list.
	if slices.Contains(entities, "tasks") && m.selectedNode.kind != nodeNone {
		cmds = append(cmds, m.loadTasks(m.selectedNode, m.sidebar.crumb(m.selectedNode), m.swapWatch(), false))
	}
	if slices.Contains(entities, "tasks") || slices.Contains(entities, "comments") || slices.Contains(entities, "timelogs") || slices.Contains(entities, "dependencies") {
		cmds = append(cmds, m.reloadTask())
	}
	// A comment or a follow flag can add an inbox row, the count follows and so does the screen when it is open.
	if slices.Contains(entities, "tasks") || slices.Contains(entities, "comments") {
		cmds = append(cmds, m.loadUnread())
		if m.screen == screenInbox {
			cmds = append(cmds, m.loadInbox())
		}
	}
	// A task change can be a status, and the row glyph is resolved when the week loads.
	if (slices.Contains(entities, "timelogs") || slices.Contains(entities, "tasks")) && m.screen == screenTimesheet {
		cmds = append(cmds, m.loadWeek(m.timesheet.weekStart))
	}
	if _, open := m.dialog.(scopesDialog); open && m.overlay == overlayDialog && (slices.Contains(entities, "spaces") || slices.Contains(entities, "folders")) {
		cmds = append(cmds, m.loadPicker())
	}
	if m.screen == screenFirstRun {
		if m.firstRun.step == stepScopes && (slices.Contains(entities, "spaces") || slices.Contains(entities, "folders")) {
			cmds = append(cmds, m.loadPicker())
		}
		if m.firstRun.step == stepSyncing {
			cmds = append(cmds, m.loadScopes())
		}
	}
	return tea.Batch(cmds...)
}

// updateSidebar hands the key to the sidebar and writes the pin changes it made before the update returns.
// An intent message could land after a quit key, so the writes do not travel as commands.
func (m *Model) updateSidebar(msg tea.KeyPressMsg) tea.Cmd {
	var cmd tea.Cmd
	m.sidebar, cmd = m.sidebar.Update(msg)
	m.syncPaneSizes()
	return tea.Batch(cmd, m.flushPins())
}

// flushPins writes what the sidebar changed about the pins, in the order it happened.
// The writes are small and local, a sync transaction can hold the writer for a moment and no longer.
func (m *Model) flushPins() tea.Cmd {
	ctx := context.Background()
	for _, c := range m.sidebar.takeChanges() {
		var err error
		if c.id == "" {
			value := "0"
			if c.on {
				value = "1"
			}
			err = m.opts.Store.SetMeta(ctx, store.MetaKeySidebarPinned, value)
		} else {
			err = m.opts.Store.Pins().Set(ctx, c.id, c.on)
		}
		if err != nil {
			slog.Error("ui", "error", err)
			return m.status.show("could not save the pin: "+err.Error(), true)
		}
	}
	return nil
}

// afterFocus is the tail of a focus change, prev is the pane the keys came from.
// Arriving at the detail pane marks the task opened.
// Arriving at the list or the board puts the row under the cursor in the pane, the action keys read that row there:
// a task a jump brought in from outside the rows gives way to it, or to nothing when the list is empty.
func (m *Model) afterFocus(prev pane) tea.Cmd {
	if m.focus == prev {
		return nil
	}
	switch m.focus {
	case paneDetail:
		if m.selectedTaskID != "" {
			return tea.Batch(m.markOpened(m.selectedTaskID), m.askThread(m.selectedTaskID))
		}
	case paneList, paneBoard:
		if cur, ok := m.list.current(); ok && cur.task.ID != m.selectedTaskID {
			return m.showRow(cur.task.ID)
		}
		m.clearIfListEmpty()
	}
	return nil
}

// jumpToTask leaves the search overlay, the changes screen, the inbox or the timesheet and shows the task on the main screen.
// selectedTaskID is set here rather than waiting for the sidebar/list round trip, taskLoadedMsg drops an answer for a task nobody is on yet.
// The list lands in the first of the task's folders the sidebar has, else in My tasks when the task is the user's own,
// the one node that lists a task from outside the followed scopes.
// A task in neither stays in the pane over the folder left behind, the reload rule in tasksLoadedMsg keeps it there.
func (m Model) jumpToTask(id string, parents []string, mine bool) (tea.Model, tea.Cmd) {
	m.screen, m.overlay, m.focus = screenMain, overlayNone, paneDetail
	m.unasked = false
	m.selectTask(id)
	// The pane starts empty rather than draw the task left behind until the read lands, as the pane beside the grid does at an open.
	// The keys go by the selection either way, see selectedTask.
	if m.detail.task.ID != id {
		m.detail = taskDetailModel{keys: m.keys}
	}
	m.search.blur()
	// A pick from the search overlay leaves the timesheet too, the grid has no pane beside it when T comes back.
	m.timesheet.detailOpen, m.timesheet.detailFocus = false, false
	var cmds []tea.Cmd
	if m.landOn(parents, mine) {
		n, _ := m.sidebar.current()
		// selectedNode has to follow the jump, or a later reload keyed off it (an outbox write, a store change)
		// reloads the node the jump left behind instead of the one now on screen.
		m.selectedNode = n
		cmds = append(cmds, m.loadTasks(n, m.sidebar.crumb(n), id, true), m.flushPins())
	}
	// The screen, the focus, the pane beside the grid and the sidebar changed, the panes are laid out for that before the reads land.
	m.syncPaneSizes()
	// A jump is a deliberate open whatever pane it came from, the pane itself included, so the mark is not left to a focus change.
	// The thread is asked for when the detail lands.
	cmds = append(cmds, m.loadTask(id), m.markOpened(id), m.askThread(id))
	return m, tea.Batch(cmds...)
}

// reached lands the answer to a reach where the ask came from, or drops it when the user has moved on.
// A fetched task goes the way a search hit or a timesheet row goes, so the jump and the landing rules stay in one place.
func (m Model) reached(msg reachedMsg) (tea.Model, tea.Cmd) {
	if msg.origin == reachFromRelated {
		return m.relatedReached(msg)
	}
	if msg.origin == reachFromTimesheet {
		m.timesheet.fetching = ""
		if msg.err != nil {
			return m, m.status.show(reachErrorText(msg.ref, msg.err), true)
		}
		// The week reads its titles again, the one reload the row needs.
		// The task opens beside the grid only while the cursor still sits on its row,
		// an answer that lands after the user moved on must not push out what they read now.
		cmds := []tea.Cmd{m.loadWeek(m.timesheet.weekStart)}
		if ts := m.timesheet; ts.cursorRow < len(ts.rows) && ts.rows[ts.cursorRow].taskID == msg.task.ID {
			cmds = append(cmds, intent(openBesideMsg{id: msg.task.ID}))
		} else {
			cmds = append(cmds, intent(toastMsg{text: "fetched from Wrike: " + msg.task.Title}))
		}
		return m, tea.Batch(cmds...)
	}
	// The ask is the search seq at enter and the text on the row: the same text typed again, or in pick mode, is another ask.
	if m.overlay != overlaySearch || msg.seq != m.search.seq || msg.text != m.search.ref {
		return m, nil
	}
	if msg.err != nil {
		m.search.reachFailed(msg.text, reachErrorText(msg.ref, msg.err))
		return m, nil
	}
	if msg.origin == reachFromPick {
		return m, intent(searchPickMsg{task: msg.task})
	}
	return m, intent(openTaskMsg{task: msg.task})
}

// landOn puts the sidebar on a node that lists the task, and tells whether there is one.
func (m *Model) landOn(parents []string, mine bool) bool {
	for _, id := range parents {
		if m.sidebar.reveal(id) {
			return true
		}
	}
	return mine && m.sidebar.reveal(store.ScopeKindMe)
}

// mine tells whether the user is among the people on a task, given as the task carries them.
func (m Model) mine(responsible []string) bool {
	return m.ref.meID != "" && slices.Contains(responsible, m.ref.meID)
}

// reloadTask re-reads the task the detail pane is showing.
// Nothing is open before the first selection, hence the guard.
func (m Model) reloadTask() tea.Cmd {
	if m.selectedTaskID == "" {
		return nil
	}
	return m.loadTask(m.selectedTaskID)
}

// timesheetKey routes a key on the timesheet screen: to the grid, or to the detail pane open beside it while that has the keys.
// With the grid focused and the pane open, the pane follows the row under the cursor, the way it follows the list.
func (m Model) timesheetKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.timesheet.detailOpen && key.Matches(msg, m.keys.NextPane, m.keys.PrevPane) {
		m.timesheet.detailFocus = !m.timesheet.detailFocus
		if m.timesheet.detailFocus {
			return m, nil
		}
		// A reload may have moved the cursor while the pane had the keys, back on the grid the pane is on its row again.
		follow := m.followTimesheetRow()
		return m, follow
	}
	if m.timesheet.detailOpen && m.timesheet.detailFocus {
		if key.Matches(msg, m.keys.Enter) {
			// On to the main screen with the folder selected, the way a pick from the search goes.
			if !m.detail.loaded {
				return m, nil
			}
			t := m.detail.task
			return m.jumpToTask(t.ID, t.ParentIDs, m.mine(t.ResponsibleIDs))
		}
		if cmd, ok := m.taskAction(msg); ok {
			return m, cmd
		}
		var cmd tea.Cmd
		m.detail, cmd = m.detail.Update(msg)
		m.syncPaneSizes()
		return m, cmd
	}
	var cmd tea.Cmd
	m.timesheet, cmd = m.timesheet.Update(msg)
	follow := m.followTimesheetRow()
	return m, tea.Batch(cmd, follow)
}

// paneBesideGrid tells whether the detail shows the timesheet's task rather than the list's row.
func (m Model) paneBesideGrid() bool {
	return m.screen == screenTimesheet && m.timesheet.detailOpen
}

// followTimesheetRow keeps the pane beside the grid on the row under the cursor.
// The new task row and a row whose task the cache does not hold empty it.
func (m *Model) followTimesheetRow() tea.Cmd {
	if !m.timesheet.detailOpen {
		return nil
	}
	id := m.timesheet.currentTask()
	if id == m.selectedTaskID {
		return nil
	}
	m.selectTask(id)
	if id == "" {
		m.detail = taskDetailModel{keys: m.keys}
		m.syncPaneSizes()
		return nil
	}
	return m.loadTask(id)
}

// showRow puts a row of the list in the pane, a hold from a reload's move is over.
// The selection moves at once and only the read waits, so a key pressed before the read lands goes to the row, see selectedTask.
func (m *Model) showRow(id string) tea.Cmd {
	m.unasked = false
	m.selectTask(id)
	return m.loadTask(id)
}

// selectTask moves the selection and forgets what was asked for the task before, so a return to it asks again.
func (m *Model) selectTask(id string) {
	if id != m.selectedTaskID {
		m.threadAsked, m.threadWanted = "", ""
	}
	// The way back of the related box belongs to the visit of the task the jump landed on.
	// The jump sets it before it selects that task, any other selection ends it.
	if id != m.backOn {
		m.back, m.backOn = store.Task{}, ""
	}
	m.selectedTaskID = id
}

// closeTimesheetDetail closes the pane beside the grid and puts the detail back on the list's own row,
// so coming back to the main screen does not show a task the list is not on.
func (m *Model) closeTimesheetDetail() tea.Cmd {
	if !m.timesheet.detailOpen {
		return nil
	}
	m.timesheet.detailOpen, m.timesheet.detailFocus = false, false
	m.selectTask("")
	m.detail = taskDetailModel{keys: m.keys}
	m.syncPaneSizes()
	if row, ok := m.list.current(); ok {
		m.selectTask(row.task.ID)
		return m.loadTask(row.task.ID)
	}
	return nil
}

// clearIfListEmpty drops the selected task when the list shows none: an empty folder, a filter nothing matches,
// or the done toggle hiding the last row. Without it the detail pane and the action keys stay on a task from before.
// It runs wherever the rows are rebuilt: after a load, and after a key the list or the board handled.
func (m *Model) clearIfListEmpty() {
	if _, ok := m.list.current(); !ok && m.selectedTaskID != "" {
		m.selectTask("")
		m.detail = taskDetailModel{keys: m.keys}
		m.syncPaneSizes()
	}
}

// openTimelogDialog opens the log time box and starts the read of the task's earlier notes for its note field.
// The notes land through notesLoadedMsg, into the box only while it is still open on that task.
func (m *Model) openTimelogDialog(taskID, title string, existing *store.Timelog, date string) tea.Cmd {
	d, cmd := newTimelogDialog(taskID, title, existing, date, m.opts.Now(), m.dialogWidth())
	m.openDialog(d)
	current := ""
	if existing != nil {
		current = existing.Comment
	}
	return tea.Batch(cmd, m.loadNotes(taskID, current))
}

// dialogWidth is what a dialog and the search box are drawn at, and what a field inside one is sized from.
func (m Model) dialogWidth() int {
	return min(m.width-4, 80)
}

// openDialog opens a dialog and switches the overlay to it.
// The pointer receiver mutates the caller's m in place, and the caller returns that same m afterward,
// so a caller must not also read m in the same statement, the order between the two is unspecified.
func (m *Model) openDialog(d dialog) {
	m.dialog = d
	m.overlay = overlayDialog
}

// handlePaste hands pasted text to the field that has the keys, as a paste and not as key presses, so no letter of it can run a binding.
// It follows the order handleKey gives the keys away in, and where no field has them the paste is dropped.
func (m Model) handlePaste(msg tea.PasteMsg) (tea.Model, tea.Cmd) {
	m.selection = selection{}
	var cmd tea.Cmd
	switch {
	case m.overlay == overlayDialog:
		if t, ok := m.dialog.(typer); ok {
			m.dialog, cmd = t.typed(msg)
		}
	case m.overlay == overlaySearch:
		m.search, cmd = m.search.typed(msg)
	case m.overlay != overlayNone:
	case m.screen == screenFirstRun:
		m.firstRun, cmd = m.firstRun.typed(msg)
	case m.list.filtering:
		m.list, cmd = m.list.typed(msg)
		if m.shape == shapeBoard {
			m.board.fit(&m.list, m.theme.HidePrefixes)
		}
		m.clearIfListEmpty()
	case m.sidebar.filtering:
		m.sidebar, cmd = m.sidebar.typed(msg)
		m.syncPaneSizes()
	case m.screen == screenSettings:
		m.settings, cmd = m.settings.typed(msg)
	}
	return m, cmd
}

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "ctrl+c" {
		if d, ok := m.dialog.(editorWindowDialog); ok {
			_ = os.Remove(d.path)
		}
		return m.quit()
	}
	if m.overlay == overlayDialog && m.dialog != nil {
		if msg.String() == "esc" {
			cmd := m.dropEditorFile()
			if d, ok := m.dialog.(switchDialog); ok && !d.answered {
				// Esc is the answer no, the first run says what to do instead.
				cmd = intent(switchDeclinedMsg{d: d})
			}
			m.overlay, m.dialog = overlayNone, nil
			return m, cmd
		}
		if d, ok := m.dialog.(editorWindowDialog); ok && msg.String() == "enter" {
			return m, m.sendEditorBox(d)
		}
		if d, ok := m.dialog.(actionsDialog); ok && msg.String() == "enter" {
			return m.runPickedAction(d)
		}
		if d, ok := m.dialog.(relatedDialog); ok && msg.String() == "enter" {
			return m.openRelated(d)
		}
		var cmd tea.Cmd
		m.dialog, cmd = m.dialog.Update(msg)
		return m, cmd
	}
	if m.overlay == overlayHelp {
		if key.Matches(msg, m.keys.Help, m.keys.Back, m.keys.Quit) {
			m.overlay = overlayNone
		}
		return m, nil
	}
	if m.overlay == overlaySearch {
		if key.Matches(msg, m.keys.Back) {
			m.overlay = overlayNone
			m.search.blur()
			return m, nil
		}
		var cmd tea.Cmd
		m.search, cmd = m.search.Update(msg)
		return m, cmd
	}
	if m.screen == screenFirstRun {
		// A token or a secret may contain a q, so only the step with the fields swallows it.
		if m.firstRun.step != stepSignIn && key.Matches(msg, m.keys.Quit) {
			return m, tea.Quit
		}
		var cmd tea.Cmd
		m.firstRun, cmd = m.firstRun.Update(msg)
		return m, cmd
	}
	if m.list.filtering {
		// A filter query may contain any letter, including the ones bound to quit or the pane switches.
		var cmd tea.Cmd
		m.list, cmd = m.list.Update(msg)
		if m.shape == shapeBoard {
			// Every keystroke rebuilds the rows, and the board's window and offset describe the rows it saw last.
			m.board.fit(&m.list, m.theme.HidePrefixes)
		}
		m.clearIfListEmpty()
		return m, cmd
	}
	if m.sidebar.filtering {
		return m, m.updateSidebar(msg)
	}
	if m.screen == screenSettings && m.settings.editing {
		// An open row owns every key: the letters bound to quit and the screens type into its field, esc closes the row and not the screen.
		var cmd tea.Cmd
		m.settings, cmd = m.settings.Update(msg)
		return m, cmd
	}
	if m.screen == screenChanges || m.screen == screenInbox || m.screen == screenTimesheet || m.screen == screenSettings {
		// Only the keys that make sense with no task on screen fall through:
		// everything else would otherwise reach whatever task the main screen had last selected,
		// underneath the box this screen is showing instead, the task action keys below included.
		switch {
		case key.Matches(msg, m.keys.Quit):
			return m.quit()
		case key.Matches(msg, m.keys.Help):
			m.overlay = overlayHelp
			return m, nil
		case key.Matches(msg, m.keys.Search):
			m.overlay = overlaySearch
			return m, m.search.reset()
		case key.Matches(msg, m.keys.Refresh):
			return m.refresh()
		case key.Matches(msg, m.keys.Changes) && m.screen != screenChanges:
			cmd := m.openScreen(screenChanges)
			return m, cmd
		case key.Matches(msg, m.keys.Inbox) && m.screen != screenInbox:
			cmd := m.openScreen(screenInbox)
			return m, cmd
		case key.Matches(msg, m.keys.Timesheet) && m.screen != screenTimesheet:
			cmd := m.openScreen(screenTimesheet)
			return m, cmd
		case key.Matches(msg, m.keys.Settings) && m.screen != screenSettings:
			cmd := m.openScreen(screenSettings)
			return m, cmd
		case key.Matches(msg, m.keys.Back):
			if m.paneBesideGrid() {
				// One level at a time: the pane beside the grid goes first, the next esc leaves the timesheet.
				closing := m.closeTimesheetDetail()
				return m, closing
			}
			leaving := m.leaveScreen()
			m.screen = screenMain
			return m, leaving
		}
		var cmd tea.Cmd
		switch m.screen {
		case screenChanges:
			m.changes, cmd = m.changes.Update(msg)
		case screenInbox:
			m.inbox, cmd = m.inbox.Update(msg)
		case screenTimesheet:
			return m.timesheetKey(msg)
		default:
			m.settings, cmd = m.settings.Update(msg)
		}
		return m, cmd
	}
	if cmd, ok := m.taskAction(msg); ok {
		return m, cmd
	}
	prevFocus := m.focus
	switch {
	case key.Matches(msg, m.keys.Quit):
		return m, tea.Quit
	case key.Matches(msg, m.keys.Help):
		m.overlay = overlayHelp
	case key.Matches(msg, m.keys.Search):
		m.overlay = overlaySearch
		return m, m.search.reset()
	case key.Matches(msg, m.keys.Refresh):
		return m.refresh()
	case key.Matches(msg, m.keys.Changes):
		cmd := m.openScreen(screenChanges)
		return m, cmd
	case key.Matches(msg, m.keys.Inbox):
		cmd := m.openScreen(screenInbox)
		return m, cmd
	case key.Matches(msg, m.keys.Settings):
		cmd := m.openScreen(screenSettings)
		return m, cmd
	case key.Matches(msg, m.keys.Timesheet):
		cmd := m.openScreen(screenTimesheet)
		return m, cmd
	case key.Matches(msg, m.keys.NextPane):
		m.focus = m.cyclePane(1)
	case key.Matches(msg, m.keys.PrevPane):
		m.focus = m.cyclePane(-1)
	case key.Matches(msg, m.keys.HideSidebar):
		cmd := m.toggleSidebar()
		return m, cmd
	case key.Matches(msg, m.keys.Back):
		if m.screen != screenMain {
			m.screen = screenMain
		} else if m.shape == shapeBoard {
			// The board is the home pane of its shape: a side pane hands the width back to it, and on the board itself esc leaves it like b.
			// The one pane rule below counts panes down and would land on the detail, which sits before the board in the order.
			if m.focus == paneBoard {
				// The toggle sizes the panes itself, and the key must not reach the list the toggle just focused.
				m.toggleShape()
				return m, nil
			}
			m.focus = paneBoard
		} else if visibleCount(m.width) == 1 {
			// One pane on screen: esc steps back to the pane before this one in the order, the first has none.
			order := m.panes()
			if i := slices.Index(order, m.focus); i > 0 {
				m.focus = order[i-1]
			}
		}
	case key.Matches(msg, m.keys.Board):
		m.toggleShape()
	case key.Matches(msg, m.keys.GroupBy):
		m.list.cycleGroup(m.shape == shapeBoard)
	case key.Matches(msg, m.keys.FilterBox):
		d, cmd := newFilterDialog(&m.list)
		m.openDialog(d)
		return m, cmd
	case key.Matches(msg, m.keys.ClearFilter):
		return m, m.setNarrow(rowFilter{})
	case key.Matches(msg, m.keys.New):
		d, cmd := newCreateDialog(m.sidebar.nodes, m.sidebar.pinned, m.folderCrumbs(), m.createPreset(),
			m.selectedNode.kind == nodeMe, min(m.width-4, 80))
		m.openDialog(d)
		return m, cmd
	}
	opened := m.afterFocus(prevFocus)
	// The sizes are computed after the child handled the key, not before,
	// the scroll clamp in syncPaneSizes wants the rows as the key left them.
	switch m.focus {
	case paneSidebar:
		return m, tea.Batch(opened, m.updateSidebar(msg))
	case paneList:
		var cmd tea.Cmd
		m.list, cmd = m.list.Update(msg)
		m.clearIfListEmpty()
		m.syncPaneSizes()
		return m, tea.Batch(opened, cmd)
	case paneDetail:
		var cmd tea.Cmd
		m.detail, cmd = m.detail.Update(msg)
		m.syncPaneSizes()
		return m, tea.Batch(opened, cmd)
	case paneBoard:
		var cmd tea.Cmd
		m.board, cmd = m.board.Update(msg, &m.list, m.theme.HidePrefixes)
		m.clearIfListEmpty()
		m.syncPaneSizes()
		return m, tea.Batch(opened, cmd)
	}
	m.syncPaneSizes()
	return m, opened
}

// taskAction runs the keys that act on the selected task: the dialogs, the editor hand offs, the browser and the clipboard.
// The main screen and the detail pane beside the timesheet grid share them. The second result is false when the key is none of them.
// The actions come from taskActionTable, which is also what the actions list shows.
func (m *Model) taskAction(msg tea.KeyPressMsg) (tea.Cmd, bool) {
	if key.Matches(msg, m.keys.Actions) {
		cmd := m.withTask(func(t store.Task) tea.Cmd {
			d, cmd := newActionsDialog(t, m.actions)
			m.openDialog(d)
			return cmd
		})
		return cmd, true
	}
	for _, a := range m.actions {
		if key.Matches(msg, a.key) {
			return a.run(m), true
		}
	}
	return nil, false
}

// runPickedAction is enter in the actions box: the box closes and its highlighted row runs in this same update,
// so a second enter already in the queue meets the box the run opened and never runs the row again.
// The runs read the selected task, and the list can move under an open box, a sync that completed or moved the task,
// so a pick on a task that is no longer the selected one is refused instead of acting on another task.
func (m Model) runPickedAction(d actionsDialog) (tea.Model, tea.Cmd) {
	index, ok := d.picked()
	if !ok || index >= len(m.actions) {
		return m, nil
	}
	m.overlay, m.dialog = overlayNone, nil
	if t, ok := m.selectedTask(); !ok || t.ID != d.taskID {
		cmd := m.status.show("the selection changed, open the list again", true)
		return m, cmd
	}
	// The run may open a box on m, so it goes in a statement of its own, see openDialog.
	cmd := m.actions[index].run(&m)
	return m, cmd
}

// setSidebarHidden takes the sidebar out of the window and the focus cycle, or puts it back.
// The focus leaves the sidebar for the first pane that stays, the folder under its cursor stays selected.
func (m *Model) setSidebarHidden(hidden bool) {
	m.sidebarHidden = hidden
	m.settings.setSidebarHidden(hidden)
	desc := "hide sidebar"
	if hidden {
		desc = "show sidebar"
	}
	m.keys.HideSidebar.SetHelp(m.keys.HideSidebar.Help().Key, desc)
	if hidden && m.focus == paneSidebar {
		m.focus = m.panes()[0]
	}
	m.syncPaneSizes()
}

// toggleSidebar is S and the settings row: hide the sidebar, or show it again with the focus on it, and keep the choice in the store.
// The write is small and local, as with the pins.
func (m *Model) toggleSidebar() tea.Cmd {
	value := "1"
	if m.sidebarHidden {
		value = "0"
		m.focus = paneSidebar
	}
	m.setSidebarHidden(!m.sidebarHidden)
	if err := m.opts.Store.SetMeta(context.Background(), store.MetaKeySidebarHidden, value); err != nil {
		slog.Error("ui", "error", err)
		return m.status.show("could not save the sidebar setting: "+err.Error(), true)
	}
	return nil
}

// cyclePane moves focus by delta over the panes of the current shape.
func (m Model) cyclePane(delta int) pane {
	panes := m.panes()
	for i, p := range panes {
		if p == m.focus {
			return panes[(i+delta+len(panes))%len(panes)]
		}
	}
	return panes[0]
}

// setNarrow applies the filter box's choice, or clears it on F, and keeps the board, the detail and the sizes in step with the rows it leaves.
func (m *Model) setNarrow(f rowFilter) tea.Cmd {
	before, _ := m.list.current()
	m.list.setNarrow(f)
	if m.shape == shapeBoard {
		m.board.fit(&m.list, m.theme.HidePrefixes)
	}
	// Beside the timesheet grid the selected task is the pane's, not the list's, a filter from a command must not blank it.
	if !m.paneBesideGrid() {
		m.clearIfListEmpty()
	}
	m.syncPaneSizes()
	_, cmd := m.list.afterMove(before, nil)
	return cmd
}

// toggleShape switches the list and the board. The selection is the list's cursor either way, so nothing is carried over.
// The board has no by status grouping, its columns already are the status, so that grouping drops to none.
func (m *Model) toggleShape() {
	if m.shape == shapeBoard {
		m.shape = shapeList
		if m.focus == paneBoard {
			m.focus = paneList
		}
	} else {
		m.shape = shapeBoard
		if m.focus == paneList {
			m.focus = paneBoard
		}
		if m.list.groupBy == groupStatus {
			m.list.setGroup(groupNone)
		}
	}
	m.syncPaneSizes()
}

// moveStatus steps the task to the neighbouring status of its workflow, through the message the status dialog sends,
// so the toast, the cache update and the outbox row are the ones that exist.
func (m *Model) moveStatus(t store.Task, delta int) tea.Cmd {
	// The bucket rule is about the board, which only the main screen shows.
	if m.screen == screenMain && m.shape == shapeBoard && m.list.inBucket(t.ID) {
		return m.status.show("this task is on another workflow, s picks a status", true)
	}
	cs, known, ok := stepStatus(t, m.ref, delta)
	if !known {
		return m.status.show(noWorkflowKnown, true)
	}
	if !ok {
		if delta > 0 {
			return m.status.show("already at the last status", false)
		}
		return m.status.show("already at the first status", false)
	}
	if m.moveConfirmed {
		return intent(submitStatusMsg{taskID: t.ID, statusID: cs.ID, name: cs.Name, group: cs.Group})
	}
	// A newcomer presses keys to see what they do, so the first press that would write says what it does and asks, once.
	k := m.keys.StatusNext
	if delta < 0 {
		k = m.keys.StatusPrev
	}
	prompt := fmt.Sprintf("%s moves \"%s\" from %s to %s.\n\n%s and %s send the change to Wrike without a box. This question comes only once.",
		k.Help().Key, displayTitle(t.Title, m.theme.HidePrefixes), m.ref.statusOf(t).Name, cs.Name, m.keys.StatusPrev.Help().Key, m.keys.StatusNext.Help().Key)
	m.openDialog(confirmDialog{prompt: prompt, onYes: confirmedMoveMsg{taskID: t.ID, delta: delta, from: t.CustomStatusID}})
	return nil
}

// moveAfterYes steps the task again from the status the cache holds when the yes comes.
// The box is one a newcomer reads slowly, a pull may have moved the task meanwhile, and the yes was to the move the box named.
func (m Model) moveAfterYes(msg confirmedMoveMsg) tea.Cmd {
	st, ref := m.opts.Store, m.ref
	return func() tea.Msg {
		t, err := st.Tasks().Get(context.Background(), msg.taskID)
		if err != nil {
			return toastMsg{text: "nothing queued, the task is gone", isErr: true}
		}
		cs, _, ok := stepStatus(t, ref, msg.delta)
		if t.CustomStatusID != msg.from || !ok {
			return toastMsg{text: "not moved, the task is " + ref.statusOf(t).Name + " now, press the key again", isErr: true}
		}
		return submitStatusMsg{taskID: t.ID, statusID: cs.ID, name: cs.Name, group: cs.Group}
	}
}

// setMoveConfirmed keeps the answer to the question before the first one key status move,
// the yes from the box or the flip from the settings screen. The write is small and local, as with the sidebar flag.
func (m *Model) setMoveConfirmed(confirmed bool) tea.Cmd {
	m.moveConfirmed = confirmed
	m.settings.setMoveConfirmed(confirmed)
	value := "0"
	if confirmed {
		value = "1"
	}
	if err := m.opts.Store.SetMeta(context.Background(), store.MetaKeyStatusMoveConfirmed, value); err != nil {
		slog.Error("ui", "error", err)
		return m.status.show("could not save the answer, the question comes back at the next start: "+err.Error(), true)
	}
	return nil
}

// refresh asks the sync engine for a cycle right away, the demo and the tests run without an engine.
// In offline mode there is no engine yet, R asks whether to go online and names what goes out first.
func (m Model) refresh() (Model, tea.Cmd) {
	if m.opts.Offline {
		prompt := "Go online? Nothing is queued, the pull starts at once."
		switch n := m.status.pending; {
		case n == 1:
			prompt = "Go online? 1 queued write goes out first, oldest first."
		case n > 1:
			prompt = fmt.Sprintf("Go online? %d queued writes go out first, oldest first.", n)
		}
		m.openDialog(confirmDialog{prompt: prompt, onYes: goOnlineMsg{}})
		return m, nil
	}
	if m.status.state == "another_account" {
		hook := m.opts.Hooks.SwitchHome
		if hook == nil {
			return m, m.status.show("deciding about the account is not available", true)
		}
		return m, func() tea.Msg {
			sw, err := hook()
			return switchLoadedMsg{sw: sw, err: err}
		}
	}
	if m.opts.Hooks.Refresh == nil {
		return m, m.status.show("refresh is not available", true)
	}
	m.opts.Hooks.Refresh()
	return m, m.status.show("refreshing", false)
}

// goOnline ends offline mode for the rest of the session, the hook starts the engine on a command goroutine.
// The bar reads syncing until the engine's own states take over.
func (m Model) goOnline() (tea.Model, tea.Cmd) {
	hook := m.opts.Hooks.GoOnline
	if hook == nil {
		return m, m.status.show("going online is not available", true)
	}
	m.opts.Offline = false
	m.keys.Refresh.SetHelp("R", "refresh")
	m.status.state = "syncing"
	m.syncPaneSizes()
	return m, tea.Batch(m.status.show("going online", false), func() tea.Msg { hook(); return nil })
}

// selectedTask is the task the action keys act on.
// The selection moves at once and the pane's read waits, so the pane can draw a task behind the selection for one read.
// The list waits the same way: after a move to another node it keeps the rows of the node before until the read lands.
// With the keys on the pane: the pane's task when it is the selected one, else the row under the cursor when that is, else nothing.
// With the keys elsewhere: nothing while the rows are of a node the user has left, else the pane's task when it holds
// the selected task the rows do not have, else the row under the cursor.
func (m Model) selectedTask() (store.Task, bool) {
	if m.screen == screenTimesheet {
		// The grid has no task of its own, only the pane open beside it, and that pane follows the grid's row one read behind.
		if m.timesheet.detailOpen && m.detail.loaded && m.detail.task.ID == m.selectedTaskID {
			return m.detail.task, true
		}
		return store.Task{}, false
	}
	if m.focus == paneDetail {
		if m.detail.loaded && m.detail.task.ID == m.selectedTaskID {
			return m.detail.task, true
		}
		// After a jump into a folder of the tree the list can be on the picked task before the pane is.
		if row, ok := m.list.current(); ok && row.task.ID == m.selectedTaskID {
			return row.task, true
		}
		return store.Task{}, false
	}
	// The rows are the selected node's once their read landed. Until then the row under the cursor and the task in the pane
	// are of the node before, and a user who moved on must not reach them. A move a reload made keeps the pane's task on purpose.
	fresh := m.list.nodeID == m.selectedNode.id
	if !fresh && !m.unasked {
		return store.Task{}, false
	}
	// The pane holds a task the list does not after a jump from outside the tree or a reload's move, and the user sees that task,
	// so the keys act on it from the list or the sidebar until the list is brought back to a row of its own.
	if m.detail.loaded && m.detail.task.ID == m.selectedTaskID && (!fresh || !m.list.has(m.detail.task.ID)) {
		return m.detail.task, true
	}
	if row, ok := m.list.current(); ok && fresh {
		return row.task, true
	}
	return store.Task{}, false
}

// withTask runs f on the selected task, or reports there is none.
// status.show mutates the status model, so this takes a pointer receiver.
// handleKey has a value receiver, so it calls this on its own local copy of m and returns that copy.
func (m *Model) withTask(f func(store.Task) tea.Cmd) tea.Cmd {
	t, ok := m.selectedTask()
	if !ok {
		return m.status.show("no task selected", true)
	}
	return f(t)
}

const noPermalink = "this task has no permalink yet"

const notOnWrike = "not on Wrike yet"

// unconfirmed tells a task whose create is still in the outbox: no permalink and an id Wrike does not know.
func unconfirmed(t store.Task) bool { return store.IsLocalID(t.ID) }

func (m *Model) copy(pick func(store.Task) (text, toast string)) tea.Cmd {
	return m.withTask(func(t store.Task) tea.Cmd {
		if unconfirmed(t) {
			return m.status.show(notOnWrike, true)
		}
		text, toast := pick(t)
		if text == "" {
			// The permalink is the only one of the three that can be missing, the id and the branch name are always there.
			return m.status.show(noPermalink, true)
		}
		return m.copyText(text, toast)
	})
}

// copyText puts text on the clipboard through the hook and answers with a toast.
// The hook writes to the terminal and runs a clipboard tool, so it goes into a command rather than into the update loop.
func (m Model) copyText(text, toast string) tea.Cmd {
	cp := m.opts.Hooks.Copy
	if cp == nil {
		return m.status.show("clipboard not available", true)
	}
	return func() tea.Msg {
		if err := cp(text); err != nil {
			// The error says what did and did not reach the clipboard, so it is shown as it is.
			return toastMsg{text: err.Error(), isErr: true}
		}
		return toastMsg{text: toast}
	}
}

func (m Model) View() tea.View {
	v := tea.NewView(m.frame())
	v.AltScreen = true
	if m.opts.Config.UI.Mouse {
		// Cell motion is the least bubbletea offers: clicks, releases and the wheel, and motion only with a button held.
		v.MouseMode = tea.MouseModeCellMotion
	}
	return v
}

func (m Model) frame() string {
	if m.width == 0 || m.height == 0 {
		return ""
	}
	bodyHeight := m.height - 1
	var body string
	switch m.screen {
	case screenFirstRun:
		body = m.firstRun.View(m.theme, m.width, bodyHeight)
	case screenChanges:
		body = m.viewChanges(bodyHeight)
	case screenInbox:
		body = m.theme.box(fmt.Sprintf("Inbox, last %d days", store.InboxDays), m.inbox.View(m.theme, m.opts.Now(), m.width-2, bodyHeight-2), m.width, bodyHeight, true)
	case screenTimesheet:
		body = m.viewTimesheet(bodyHeight)
	case screenSettings:
		body = m.theme.box("Settings", m.settings.View(m.theme, m.width-2, bodyHeight-2), m.width, bodyHeight, true)
	default:
		body = m.viewMain()
	}
	hints := ""
	// None of the main screen keys work under the first run box, so it gets no hints.
	if m.height >= 20 && m.screen != screenFirstRun {
		available := m.width - m.status.leftWidth(m.theme, m.opts.Now()) - 3
		hints = fitHints(m.help, m.hintBindings(), available)
	}
	out := body + "\n" + m.status.View(m.theme, m.width, hints, m.opts.Now())
	// The frame after a request that put another screen up is drawn before the next message drops the selection.
	if m.selection.active && m.selection.screen == m.screen {
		out = m.selection.highlight(out)
	}
	if m.overlay == overlayHelp {
		out = centered(out, helpView(m.theme, m.help, m.helpGroups(), m.width, "wrikery "+m.opts.Version), m.width, m.height)
	}
	if m.overlay == overlaySearch {
		out = centered(out, m.search.View(m.theme, m.ref, m.dialogWidth()), m.width, m.height)
	}
	if m.overlay == overlayDialog && m.dialog != nil {
		out = centered(out, m.dialog.View(m.theme, m.dialogWidth(), m.height), m.width, m.height)
	}
	return out
}

// syncPaneSizes pushes the computed pane heights down to the child models.
// A View method takes its size as a plain argument each frame and has no way to remember it between calls on its own.
func (m *Model) syncPaneSizes() {
	lay := m.layout()
	if r, ok := lay.rects[paneSidebar]; ok {
		m.sidebar.setSize(r.w-2, r.h-2)
	}
	if r, ok := lay.rects[paneList]; ok {
		m.list.height = r.h - 2
		// A taller pane can leave the window past the end of the list, scroll pulls it back.
		m.list.scroll()
	}
	if r, ok := lay.rects[paneBoard]; ok {
		m.board.width, m.board.height = r.w-2, r.h-2
		m.board.fit(&m.list, m.theme.HidePrefixes)
	}
	if r, ok := m.detailRect(lay); ok {
		m.detail.layout(m.theme, m.ref, m.opts.Now(), r.w-2, r.h-2, m.opts.Config.UI.Theme, m.opts.Offline)
	}
	// The changes screen replaces the whole body with one box, its inner height mirrors what viewChanges gives its View.
	m.changes.height = max(0, m.height-3)
	m.inbox.height = max(0, m.height-3)
	// Same box, same formula: the timesheet screen also replaces the whole body with one box.
	m.timesheet.height = max(0, m.height-3)
}

// detailRect is where the detail pane draws: beside the timesheet grid, or over it, while a task is open there,
// else its place in the main layout.
func (m Model) detailRect(lay layout) (rect, bool) {
	if m.screen == screenTimesheet && m.timesheet.detailOpen {
		w := timesheetDetailWidth(m.width)
		if w == 0 {
			w = m.width
		}
		return rect{w: w, h: m.height - 1}, true
	}
	r, ok := lay.rects[paneDetail]
	return r, ok
}

// viewChanges fills the whole body with one box, there is no sidebar or detail pane to share it with.
func (m Model) viewChanges(height int) string {
	body := m.changes.View(m.theme, m.opts.Now(), m.width-2, height-2, m.opts.Offline)
	return m.theme.box(fmt.Sprintf("Changes, last %d days", store.HistoryDays), body, m.width, height, true)
}

// viewTimesheet fills the whole body with the grid's box, the same way viewChanges does,
// or shares it with the detail pane while a task is open beside the grid.
// Before the first weekLoadedMsg lands the box is titled plainly, with nothing in it yet.
func (m Model) viewTimesheet(height int) string {
	dw := 0
	if m.timesheet.detailOpen {
		dw = timesheetDetailWidth(m.width)
		if dw == 0 && m.timesheet.detailFocus {
			// Too narrow for both, the focused one takes the whole body.
			return m.theme.box(m.detail.title(), m.detail.View(), m.width, height, true)
		}
	}
	title := "Timesheet"
	if m.timesheet.loaded {
		title = m.timesheet.title()
	}
	body := ""
	if m.timesheet.loaded {
		body = m.timesheet.View(m.theme, m.width-dw-2, height-2)
	}
	grid := m.theme.box(title, body, m.width-dw, height, !m.timesheet.detailFocus)
	if dw == 0 {
		return grid
	}
	detail := m.theme.box(m.detail.title(), m.detail.View(), dw, height, m.timesheet.detailFocus)
	return lipgloss.JoinHorizontal(lipgloss.Top, grid, detail)
}

func (m Model) viewMain() string {
	lay := m.layout()
	parts := make([]string, 0, len(lay.visible))
	for _, p := range lay.visible {
		r := lay.rects[p]
		parts = append(parts, m.theme.box(m.paneTitle(p), m.paneBody(p, r), r.w, r.h, p == m.focus))
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, parts...)
}

func (m Model) paneTitle(p pane) string {
	switch p {
	case paneSidebar:
		if m.sidebar.pinnedOnly {
			return "Pinned"
		}
		return "Spaces"
	case paneList:
		return m.list.title()
	case paneBoard:
		return m.list.titled("Board")
	}
	return m.detail.title()
}

func (m Model) paneBody(p pane, r rect) string {
	switch p {
	case paneSidebar:
		return m.sidebar.View(m.theme, r.w-2, r.h-2, m.focus == paneSidebar)
	case paneList:
		return m.list.View(m.theme, m.ref, m.opts.Now(), r.w-2, r.h-2, m.focus == paneList)
	case paneBoard:
		return m.board.View(m.theme, m.ref, m.opts.Now(), &m.list, m.focus == paneBoard)
	}
	// The detail pane laid itself out in Update, View only reads the viewport.
	return m.detail.View()
}

// Only the keys that already do something, the overlay lists the whole map.
func (m Model) hintBindings() []key.Binding {
	if m.opts.Offline && m.screen != screenFirstRun {
		// The way out of offline mode leads the bar on every screen, it is the one key nothing else names.
		online := m
		online.opts.Offline = false
		return append([]key.Binding{m.keys.Refresh}, online.hintBindings()...)
	}
	if m.screen == screenChanges {
		return []key.Binding{m.keys.Retry, m.keys.Discard, m.keys.Enter, m.keys.Back}
	}
	if m.screen == screenInbox {
		return []key.Binding{m.keys.Enter, m.keys.Back}
	}
	if m.screen == screenTimesheet {
		if m.timesheet.detailFocus {
			return []key.Binding{m.keys.Up, m.keys.Down, m.keys.Status, m.keys.Comment, m.keys.LogTime, m.keys.Enter, m.keys.NextPane, m.keys.Back}
		}
		keys := []key.Binding{
			m.keys.DayLeft, m.keys.DayRight, m.keys.Down, m.keys.Up, m.keys.WeekPrev, m.keys.WeekNext,
			m.keys.ThisWeek, m.keys.Add, m.keys.Edit, m.keys.Delete, m.keys.Enter,
		}
		if m.timesheet.detailOpen {
			keys = append(keys, m.keys.NextPane)
		}
		return append(keys, m.keys.Back)
	}
	if m.screen == screenSettings {
		if m.settings.editing {
			return m.settings.editBindings()
		}
		return []key.Binding{m.keys.Down, m.keys.Up, m.keys.EditRow, m.keys.Back}
	}
	base := []key.Binding{m.keys.NextPane, m.keys.Search, m.keys.Help, m.keys.Quit}
	if m.sidebarHidden {
		// The pane is away and its key is not on screen anywhere else, the bar names the way back.
		base = slices.Insert(base, 1, m.keys.HideSidebar)
	}
	// The filter keys come last, after the global ones, so a narrower bar drops them before ? and q,
	// and the clear key is offered only while there is something to clear.
	filter := []key.Binding{m.keys.FilterBox}
	if m.list.narrow.active() {
		filter = append(filter, m.keys.ClearFilter)
	}
	// The actions list is the way to the task keys without the overlay, it goes before the filter keys and after the global ones.
	actions := []key.Binding{m.keys.Actions}
	if m.focus == paneBoard {
		return slices.Concat([]key.Binding{m.keys.ColPrev, m.keys.ColNext, m.keys.StatusNext, m.keys.Enter, m.keys.Board, m.keys.GroupBy}, base, actions, filter)
	}
	if m.focus == paneList {
		return slices.Concat([]key.Binding{m.keys.Enter, m.keys.Filter, m.keys.GroupBy, m.keys.Board, m.keys.ToggleDone}, base, actions, filter)
	}
	if m.focus == paneDetail {
		return slices.Concat([]key.Binding{m.keys.Up, m.keys.Down, m.keys.Left}, base, actions)
	}
	return append([]key.Binding{m.keys.Enter, m.keys.Filter, m.keys.Pin, m.keys.Pinned}, base...)
}

// createPreset is the folder the new task goes into before the user changes it:
// the folder of the group under the cursor when the rows are grouped by folder, else the node in view.
// My tasks is no folder, there the box starts empty.
func (m Model) createPreset() string {
	if m.list.groupBy == groupFolder {
		if g := m.list.groupOf(m.list.cursor); g >= 0 && m.list.groups[g].id != "" {
			return m.list.groups[g].id
		}
	}
	if m.selectedNode.kind == nodeMe || m.selectedNode.kind == nodeNone {
		return ""
	}
	return m.selectedNode.id
}

// folderCrumbs is the path of every sidebar node by id, for the folder line of the create box.
// The nodes come in tree order with their depth, so one walk with the path so far gives every crumb.
// A folder under two parents is listed where it first appears, as the box lists it.
func (m Model) folderCrumbs() map[string]string {
	out := map[string]string{}
	var path []string
	for _, n := range m.sidebar.nodes {
		if n.kind == nodeMe {
			continue
		}
		path = append(path[:n.depth], n.title)
		if _, ok := out[n.id]; !ok {
			out[n.id] = strings.Join(path, " / ")
		}
	}
	return out
}

func (m Model) helpGroups() [][]key.Binding {
	if m.screen == screenChanges {
		return [][]key.Binding{m.keys.global(), m.keys.changes()}
	}
	if m.screen == screenInbox {
		return [][]key.Binding{m.keys.global(), m.keys.inbox()}
	}
	if m.screen == screenTimesheet {
		if m.timesheet.detailFocus {
			return [][]key.Binding{m.keys.global(), m.keys.task()}
		}
		return [][]key.Binding{m.keys.global(), m.keys.timesheet()}
	}
	if m.screen == screenSettings {
		return [][]key.Binding{m.keys.global(), m.keys.settings()}
	}
	if m.shape == shapeBoard {
		return [][]key.Binding{m.keys.global(), m.keys.board(), m.keys.task()}
	}
	return [][]key.Binding{m.keys.global(), m.keys.list(), m.keys.task()}
}
