# Wrikery

[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/mrcne/wrikery/badge)](https://scorecard.dev/viewer/?uri=github.com/mrcne/wrikery)

An unofficial terminal client (TUI/CLI) for Wrike.
Browse tasks, read descriptions, add comments, change statuses, log time and check your timesheet without leaving the terminal.
It keeps a local copy of what you follow, so browsing and search are instant and reading works offline.

## Screenshots

![The main screen: the spaces tree, the task list and the detail of one task with its description, subtasks, dependencies, comments and time](docs/img/main.png)

![The board: the tasks of a space as cards in a column per status](docs/img/board.png)

![The timesheet: a week of time entries as a grid with totals](docs/img/timesheet.png)

The inbox, the changes screen, the settings screen and the actions list are shown in [docs/overview.md](docs/overview.md).

## Install

- macOS with Homebrew: `brew install mrcne/tap/wrikery`, which also installs the manual, `man wrikery`.
- Linux, or macOS without Homebrew: download the archive for your system from the [releases page](https://github.com/mrcne/wrikery/releases), `wrikery_<version>_<os>_<arch>.tar.gz` for Linux and macOS on amd64 and arm64, with `checksums.txt` next to them.
  Unpack it and put the `wrikery` binary on your PATH.
  The archive also carries the manual, `man/wrikery.1`, for a `man1` directory on your MANPATH.
  On macOS a browser download is quarantined and Gatekeeper refuses the first run, run `xattr -d com.apple.quarantine wrikery` once after unpacking.
  The checksum file is signed and each archive has an SBOM and a build provenance attestation, see [Checking a release](SECURITY.md#checking-a-release).
- From source, with Go 1.26 or newer: `go install github.com/mrcne/wrikery/cmd/wrikery@latest`.

## First run

1. `wrikery` asks for a Wrike API token, a permanent access token created in the Wrike App Console with Get token, and keeps it in the system keychain.
   With an API app named in the config it signs in through the browser instead, with short lived tokens it renews on its own, see [docs/overview.md](docs/overview.md).
2. The data center is detected from the token, or picked on the sign in screen.
3. Pick the spaces and projects to follow from a checklist and watch the first sync run.

`wrikery --demo` runs on built in sample data instead, with no token and no network, to look around first.

## Features

- sign in with a permanent token, or through the browser with OAuth 2.0 when the config names an API app
- browse the spaces, projects and folders you follow, and change that set from the settings screen
- task list and task detail: description, status, assignee, dates, comments, subtasks, dependencies and the number of attachments
- instant full text search over everything cached
- open any task by its link or id, followed or not
- open a related task from the selected one: its parent, a subtask, the other end of a dependency or a task its description links to
- a timesheet view of your own logged time
- a board over workflow statuses, plain or with a lane per person or per folder
- the mouse as a second way around: a click selects, the wheel scrolls, a double click opens, a drag copies text
- narrow the list and the board to importance levels, a person and statuses, in any combination
- create tasks
- add comments
- change task title, description, importance, status, assignee and dates
- move a task between folders, or put it in several
- log, edit and delete your own time entries
- a time budget against the logged time in the task detail, from Wrike's Effort field or a custom field the config names, editable from the actions list
- commands for scripts and agents: list, show, create, edit, comment on, assign, move, set the dates and change the status of tasks from a shell, and read the inbox and the changes made through Wrikery, with JSON output
- commands that drive the running interface: set its filter, show a task, open a folder, switch the shape or the screen, and read back which task and folder it has in view
- an agent skill, installed by `wrikery skill install` where Claude Code, Codex, Cursor and the other coding agents look, and a `WRIKERY_SOURCE` word that tells an agent's writes from yours on the changes screen
- an inbox of the comments that mention you or land on tasks you follow, with an unread count in the status bar
- offline: reads come from the local cache, writes are queued and sent later, and a changes screen lists what went out over the last thirty days with the old and the new values, and the writes that failed for a retry or a discard
- start offline on purpose with `--offline`, look over the queue, then go online with `R`, and a queued edit of a field someone changed on Wrike meanwhile waits for you instead of overwriting it

## Keys

| key | action |
| --- | --- |
| `j` `k` | move |
| `enter` | open |
| `/` | filter the list, or the tree |
| `f` `F` | filter by importance, person and status, and clear it |
| `space` `P` | pin a folder, show only the pinned ones |
| `ctrl+f` | search |
| `.` | every action on the selected task, with its key |
| `c` | comment |
| `s` | status |
| `e` | edit the title |
| `E` | edit the description in `$EDITOR`, unless `$VISUAL` is set |
| `p` | importance |
| `m` | move, or add to folders |
| `r` | related tasks, and open one |
| `n` | new task |
| `t` | log time |
| `@` | inbox, the comments addressed to you |
| `T` | timesheet |
| `R` | refresh from Wrike, or go online when started with `--offline` |
| `,` | settings, with the followed spaces and projects |
| `?` | every key for the current screen |
| `q` | quit |

## Commands

`wrikery` alone opens the interface.
With a command it runs one operation on the same local cache and exits.
`wrikery help` lists the commands and `wrikery help <command>` explains one.
An AI agent learns them from the skill in `skills/wrikery`: `wrikery skill install` puts it where Claude Code, Codex, Cursor and the other coding agents look, `gh skill install mrcne/wrikery` and `npx skills add mrcne/wrikery` do the same from the repository.

```sh
wrikery sync                                 # one sync cycle, --full also checks for deleted tasks
wrikery changes                              # the changes made through Wrikery, the queue first, then 30 days back
wrikery inbox --unread                       # the comments for you that are not seen yet, mentions and followed tasks
wrikery task list --folder "4 Later"         # tasks of a folder, project or space
wrikery task list                            # your own open tasks
wrikery task show "licence file"             # one task with its description and comments
wrikery task show "https://app-eu.wrike.com/open.htm?id=4552825748"
wrikery task status MAAAAAEPXpuT "In Progress"
wrikery task create --folder Sandbox Try the new command
wrikery task create --folder Sandbox --importance High --description notes.md Try it with a description
wrikery task edit MAAAAAEPXpuT --title "A plainer title" --description -
wrikery task dates MAAAAAEPXpuT --due fri    # a day as the dates box reads it, fri, +3d or an ISO date
wrikery task comment MAAAAAEPXpuT Pushed the branch
wrikery task assign MAAAAAEPXpuT me
wrikery task move MAAAAAEPXpuT --to "Next release" --from Backlog
wrikery ui filter --importance High --person me # narrow the interface that is running
wrikery ui folder "Next release"                # open a folder there, as from the sidebar
wrikery ui show --json                          # what it has in view: the screen, the folder, the task, the filter
wrikery skill install                        # the agent skill, into ~/.claude/skills and ~/.agents/skills
```

A task or a folder is an id or a part of its title that matches exactly one cached row.
A task may also be the number or the link from the browser, the link goes in quotes.
A person is `me`, a contact id or a part of a name, a description is markdown from a file or from stdin with `-`.
The `ui` commands act on the interface that is running and print what it did, a write command tells it to re-read the cache.
Every command takes `--json`.
A write is sent right away and reported as sent, queued when Wrike could not be reached, rejected, or blocked when Wrike refused the token, which leaves the change queued and exits with 1.
Exit codes: 0 done, 1 error, 2 usage, 3 queued but not on Wrike yet.

## Config

The config file is `~/.config/wrikery/config.toml`, `--config PATH` reads another one.
Most keys can also be changed on the settings screen, the file keeps its comments.
The keys people set most, the rest are in [docs/overview.md](docs/overview.md#config):

| key | what it sets |
| --- | --- |
| `poll_interval` | how often the app checks Wrike for changes |
| `log_level` | how much it logs |
| `host` | the Wrike data center, `www.wrike.com`, `app-eu.wrike.com` or `app-us2.wrike.com`, when neither the detection nor the pick at the sign in is wanted |
| `[ui]` `theme` | auto, dark or light |
| `[ui]` `accent` | the highlight color |
| `[ui]` `ascii` | plain drawing characters for a terminal without the glyphs |
| `[ui]` `mouse` | false turns the mouse off and leaves it to the terminal and its own text selection |
| `[ui]` `branch_template` | the branch name `Y` copies |

## Docs

The product description is in [docs/overview.md](docs/overview.md), the technical design in [docs/architecture.md](docs/architecture.md), and technology decisions in [docs/adr/](docs/adr/).
A few requests for checking a token and the API by hand live in `tools/wrike-requests/wrike.http`.
See [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request.

## License

Mozilla Public License 2.0, see [LICENSE](LICENSE).
Changes to these files have to stay under this license when they are distributed.
A larger program that includes them may use other terms.

Wrike is a trademark of Wrike, Inc.
This project is not affiliated with or endorsed by Wrike.
