# Threads: how each coding tool marks its state

Research for the threads feature: which files and processes show a coding
tool's live sessions ("threads") and their state, for the four tools Claude
Code, Codex, OpenCode and Pi, on Linux and macOS.

Everything in this folder is made up: user `demo`, projects `/home/demo/shop`
and `/home/demo/notes`, made-up session IDs, and text marked
`PROMPT-LEAK-<tool>` so tests can check that no prompt text leaks.

States:

| State     | Meaning                                                              |
| --------- | -------------------------------------------------------------------- |
| `working` | busy on a turn                                                       |
| `waiting` | blocked on a permission prompt or a question to the user             |
| `idle`    | turn finished, process still alive (a finished turn is not waiting) |

If the files cannot tell, the rule is: `working` if the file changed in the
last 30 seconds, else `idle`.

Each finding says where it comes from:

- **real**: seen in real files of Claude Code 2.1.346 and 2.1.348 on Linux
  (Debian 13). The files were read, not copied.
- **code**: read in the tool's source at the version and commit named in its
  section. Paths are relative to that repository. Not run.

## Summary

| Tool        | Session files                                  | Session ID           | Title                            | Waiting on a question         | Waiting on permission     | Process to session             |
| ----------- | ---------------------------------------------- | -------------------- | -------------------------------- | ----------------------------- | ------------------------- | ------------------------------ |
| Claude Code | `~/.claude/projects/<dir>/<id>.jsonl`          | file name            | `custom-title` line, or `name`   | yes: `AskUserQuestion` call   | no: looks like working    | `~/.claude/sessions/<pid>.json` |
| Codex       | `~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl` | `session_meta.id`    | `session_index.jsonl`            | yes: `request_user_input` call | no: looks like working    | open file and lock file        |
| OpenCode    | `~/.local/share/opencode/opencode.db`          | `session_v2.id`      | `session_v2.title`               | yes: running `question` tool  | no: looks like working    | none (one server, many TUIs)   |
| Pi          | `~/.pi/agent/sessions/--<dir>--/*.jsonl`       | header `id`          | `session_info` line              | no: looks like working        | no built-in prompts       | cwd and newest file only       |

## Claude Code

Source: **real** (2.1.346, 2.1.348 on Linux). The binary is compiled, so the
full list of values could not be read from code.

Files:

- Transcript: `~/.claude/projects/<cwd>/<sessionId>.jsonl`, where `<cwd>` is the
  starting folder with `/` and `.` turned into `-` (`/home/demo/shop` becomes
  `-home-demo-shop`). `CLAUDE_CONFIG_DIR` moves `~/.claude`. Every line has
  `type`. Only `user`, `assistant`, `attachment` and `system` lines also have
  `sessionId`, `cwd`, `timestamp`, `uuid`, `parentUuid`, `isSidechain` and
  `version`. The other 15 types seen (such as `custom-title`, `last-prompt`,
  `mode`, `queue-operation`, `tools-used` and `api-request`) carry only their
  own fields, mostly with `sessionId` and seldom with `timestamp`. A reader must
  skip types it doesn't know and not expect those fields on them. The `cwd` of
  later lines can differ after a `cd`.
- Sub-agents: `<sessionId>/subagents/agent-<id>.jsonl` next to the transcript,
  lines with `isSidechain: true`. They belong to the parent session.
- Live sessions: `~/.claude/sessions/<pid>.json`, one per running interactive
  process, with `pid`, `sessionId`, `cwd`, `startedAt` (ms), `procStart`,
  `version`, `kind` (`interactive`), `name`, `nameSource`, `status`,
  `statusUpdatedAt` and `updatedAt`. `procStart` is field 22 of
  `/proc/<pid>/stat` (start time in clock ticks since boot), so a reused pid can
  be told apart. Real files also have `entrypoint`, `peerProtocol`,
  `messagingSocketPath` and other fields that are not needed here. The
  `<pid>.key` files next to them were not read and must never be read.

States:

| State                 | Marker                                                                                              | Source |
| --------------------- | --------------------------------------------------------------------------------------------------- | ------ |
| working               | `sessions/<pid>.json` `status: "busy"`                                                              | real   |
| working               | last `assistant` line has `message.stop_reason: "tool_use"` and no `user` line with its `tool_result` yet | real   |
| waiting (question)    | last `tool_use` is `AskUserQuestion` (or `ExitPlanMode`) with no `tool_result`                      | real (AskUserQuestion), `ExitPlanMode` untried |
| waiting (permission)  | none: a tool waiting for approval looks the same as a running tool                                  | real   |
| idle                  | `sessions/<pid>.json` `status: "idle"`, or last `assistant` line has `stop_reason: "end_turn"`      | real   |

Only `busy` and `idle` were seen in `status`. Whether a permission prompt or a
question shows another value there is untried. A `tool_result` that ran after
approval carries `permissionDecision`, but only after the fact. A refused or
cancelled tool shows `toolDenialKind` or `interruptedByCancel` on the result.

Title: the last `custom-title` line (`{"type":"custom-title","customTitle":...}`)
in the transcript, which is also `name` in `sessions/<pid>.json`
(`nameSource: "auto"`). Claude Code names sessions by itself, so most have
one. No `summary` lines were seen in these versions. A `last-prompt` line holds
real prompt text: never read it for a title.

Session ID: the transcript file name, or `sessionId` in `sessions/<pid>.json`.
The command line shows it only after `--resume <id>`; a new session, `-c` or a
picked resume show no ID.

Process: `comm` and `argv[0]` are `claude` (the npm package's native binary).
The process does **not** keep the transcript or the sessions file open, so
matching by open files fails. Match with `sessions/<pid>.json`, then check
`procStart` against `/proc/<pid>/stat`. Without that file the fallback is the
process's cwd to the project folder and the newest transcript there, which is
ambiguous when two sessions run in one folder.

## Codex

Source: **code**, openai/codex tag `rust-v0.178.0`, commit
`1009efd55b938f3e7c7e04d2ca19e4e54b2d389d`, paths under `codex-rs/`. Codex was
not installed or run.

Files:

- Home: `$CODEX_HOME`, else `~/.codex` (`utils/home-dir/src/lib.rs:6-14`).
- Sessions: `<home>/sessions/YYYY/MM/DD/rollout-YYYY-MM-DDTHH-MM-SS-<threadId>.jsonl`.
  The date folders use **local** time (`rollout/src/recorder.rs:1665-1686`,
  `rollout/src/rollout_file_name.rs:62-73`). Archived ones go to
  `<home>/archived_sessions/`. Old files may be `.jsonl.zst`. The fixtures use
  UTC.
- Each line is `{"timestamp","type","payload"}` with type `session_meta`,
  `response_item`, `event_msg`, `turn_context` or `compacted`
  (`recorder.rs:2095-2101`). The first line is `session_meta` with `id` (the
  thread ID), `session_id` (the root thread's ID), `cwd`, `cli_version`,
  `source` and `history_mode` (`protocol/src/protocol.rs:3625-3705`).
- The file appears only once something is saved, so a fresh session may have
  no file yet (`recorder.rs:981,1863-1865`).
- Sub-agents write their own rollout with `parent_thread_id` and
  `source: {"subagent": {"thread_spawn": ...}}`
  (`core/src/thread_spawn.rs:192-198`). They belong to the parent.

States (saved lines are filtered by `rollout/src/policy.rs:141-245`):

| State                 | Marker                                                                                                   | Source |
| --------------------- | -------------------------------------------------------------------------------------------------------- | ------ |
| working               | `event_msg` `task_started` with no later `task_complete` or `turn_aborted` for its `turn_id`             | code (`protocol.rs:1593-1603`) |
| working               | `response_item` `function_call` or `custom_tool_call` with no matching `*_output` by `call_id`           | code (`core/src/stream_events_utils.rs:366-389`) |
| waiting (question)    | open `function_call` named `request_user_input`                                                          | code (`thread-store/src/local/rollout_migration_tests.rs:1464`) |
| waiting (permission)  | none: approval requests are not saved (`policy.rs:209-243`), so it looks like a running tool              | code   |
| idle                  | `event_msg` `task_complete` (or `turn_aborted`, reason `interrupted`, `replaced`, `review_ended`, `budget_limited`) | code (`protocol.rs:1732,4797-4835`) |

`history_mode: "paginated"` saves `item_completed` events instead of
`user_message` and `agent_message` (`policy.rs:158-171`). Which mode new CLI
sessions use was not confirmed; `task_started` and `task_complete` are saved in
both.

Title: `<home>/session_index.jsonl`, one `{"id","thread_name","updated_at"}` per
line, newest line wins (`rollout/src/session_index.rs:23-52`). It is written only
when the user names or renames a thread, so many threads have no title. There
is also `<home>/state_5.sqlite` with a `threads` table (`name`, `title`,
`first_user_message`): `title` and `first_user_message` hold prompt text, so do
not use them.

Session ID: `session_meta.payload.id`, also the end of the file name. The
command line shows it only for `codex resume <id>` (`cli/src/main.rs:203-225`).

Process and liveness:

- The writer keeps the rollout file open for its whole life
  (`recorder.rs:2050-2129`), and holds an flock on
  `<home>/thread-writer-locks/<threadId>.lock` (`rollout/src/writer_lock.rs:20-85`,
  `thread-store/src/local/mod.rs:302,417-431`). The lock file has no pid in it.
  A held lock means the thread is live, and the pid in `/proc/locks` is its
  writer. Read it without locking: `/proc/locks` with the lock file's inode on
  Linux, `lsof <file>` on macOS. A lock file without a held lock is left over.
- The writer may not be the `codex` process the user sees. The TUI uses a
  shared background server when one runs: `codex app-server --listen unix://`,
  pid in `<home>/app-server-daemon/daemon.pid`
  (`app-server-daemon/src/lib.rs:66-72,370-384`; `tui/src/lib.rs:1129-1140`).
  Then the files tie a thread to the server, not to a terminal; only
  `codex resume <id>` on a TUI command line names the thread.

## OpenCode

Source: **code**, anomalyco/opencode tag `v2.5.1`, commit
`d98c6c183c72d0f9aa66108721b2a27c04936df2`, paths under `packages/`. One real
2.5.1 database on Linux was read for its schema only; its one session had
`title` NULL.

Files:

- Database: `$XDG_DATA_HOME/opencode/opencode.db`, default
  `~/.local/share/opencode/` on macOS too (`util/src/global-roots.ts:5-16`).
  Other channels use `opencode-<channel>.db`; `OPENCODE_DB` overrides it
  (`cli/src/database-path.ts:4-12`). WAL mode: open it read-only.
- Tables: `session_v2` (one row per session), `session_message` (`type` is
  `user`, `assistant`, `idle` and others, `data` is JSON) and `session_part`
  (`text`, `reasoning`, `tool`) (`core/src/session/sql.ts:28-147`). Older
  `session` and `message` tables can stay in the same file as import sources:
  ignore them for threads.
- Sub-agents: `session_v2.parent_id` is set. They belong to the parent.
- The fixture is `opencode.sql`, a text file with the 2.5.1 column names. Load
  it with `sqlite3 opencode.db < opencode.sql`.

States:

| State                 | Marker                                                                                              | Source |
| --------------------- | --------------------------------------------------------------------------------------------------- | ------ |
| working               | `time_busy > coalesce(time_idle, -1)`; `time_suspended` is set while a turn runs                    | code (`core/src/session/projector.ts:867,1121-1125`, `core/src/session/store.ts:274-296`), columns real |
| working               | a `session_part` of type `tool` with `data.state.status` `running`                                   | code (`schema/src/session-message.ts:136-170`) |
| waiting (question)    | busy, and the running tool part is named `question`                                                 | code (`core/src/tool/plugin/question.ts:10,63-85`), inferred |
| waiting (permission)  | none: pending permissions live in memory only (`core/src/permission.ts:198,334-337`)                | code   |
| idle                  | `time_idle >= time_busy`, `idle_outcome` set, last `session_message` of type `idle`                 | code (`projector.ts:885-900`), real row seen |

A server shut down mid-turn keeps the busy marks and resumes the turn on next
start (`core/src/session/execution.ts:84-91`), so busy counts only while the
server process is alive.

Title: `session_v2.title`. New sessions have NULL until the auto-title is
written after the first prompt (`core/src/session/runner/llm.ts:225-228`).
Treat NULL and the old placeholders `New session - <ISO time>` and
`Child session - <ISO time>` as no title (`util/src/session-title-fallback.ts:3-35`).

Session ID: `session_v2.id`, `ses_` plus 26 characters
(`schema/src/session-id.ts:5-10`). The command line shows it only after
`-s <id>` or `--session <id>` (`cli/src/commands/commands.ts:73-91`).

Process: by default every `opencode` TUI is a client of one background server,
`opencode serve --service`, registered in
`$XDG_STATE_HOME/opencode/service.json` with its `pid`
(`cli/src/services/service-config.ts:51-156`). `--standalone` runs its own
`opencode serve --stdio --port 0` child. Only the server opens the database,
and one server runs every session. The TUI keeps no file that says which
session it shows. So a session can be tied to the server's pid, but to a TUI
process (and its tmux pane) only through `-s <id>`. `service.json` also holds
a `password` field: never read or copy it. The fixture leaves it out.

## Pi

Source: **code**, earendil-works/pi (formerly badlogic/pi-mono) tag `v1.10.0`,
commit `23b38e60d3506a7fefc2b31db65e680f4d7a8350`, paths under
`packages/coding-agent/src/` unless shown. Pi was not installed or run.

Files:

- Folder: `$PI_CODING_AGENT_DIR/sessions`, default `~/.pi/agent/sessions`
  (`config.ts:606-691`), or `--session-dir`, `$PI_CODING_AGENT_SESSION_DIR` or
  the `sessionDir` setting (`main.ts:746-749`).
- One folder per project: `--` + the cwd without the leading `/`, with `/`, `\`
  and `:` turned into `-`, + `--` (`core/session-manager.ts:592-596`).
- File: `<ISO time with : and . as ->_<sessionId>.jsonl`
  (`session-manager.ts:1099-1100`). The first line is
  `{"type":"session","version":3,"id","timestamp","cwd"}`. Other lines have
  `type`, `id`, `parentId` and `timestamp`; `message` lines hold
  `message.role` (`user`, `assistant`, `toolResult`, ...) and
  `message.stopReason` (`packages/ai/src/types.ts:521,618-689`).
- A line is written when a message ends. The file appears with the first
  message, so a fresh session has no file (`session-manager.ts:1188-1214`).
- Pi has no built-in sub-agents. Extensions may run child `pi` processes with
  `--no-session`, which write no file.

States:

| State                 | Marker                                                                                   | Source |
| --------------------- | ---------------------------------------------------------------------------------------- | ------ |
| working               | last message is `user` or `toolResult`, or `assistant` with `stopReason: "toolUse"` whose calls lack results | code (`packages/agent/src/agent-loop.ts:129-130,430-653`) |
| waiting (question)    | none: questions come only from extensions, and a blocked tool looks like a running one   | code (`docs/security.md:3`) |
| waiting (permission)  | none: Pi has no built-in permission prompts                                              | code   |
| idle                  | last message is `assistant` with `stopReason` `stop`, `error`, `aborted` or `length`      | code (`agent-loop.ts:254-264`) |

With parallel tools (the default) the results of one batch are written
together after every tool in it finishes. Pi tells the terminal it is blocked
through an escape code (`modes/interactive/program-status-reporter.ts:16-21`),
which never reaches a file. A trailing `error` may be retried automatically.

Title: the last `session_info` line's `name`; an empty name clears it
(`session-manager.ts:141-145,1343-1368`). Pi never names a session by itself:
only `/name`, `--name` or an extension do, so most sessions have no title.

Session ID: the first line's `id` (a UUIDv7), also the end of the file name.
The command line shows it only after `--session <id>`.

Process: Pi opens the file, writes and closes it each time
(`session-manager.ts:1206-1216`), and keeps no lock or pid file. The only
match is the process's cwd to the project folder and the newest file there (or
the one named by `--session`). Two `pi` processes in one folder cannot be told
apart.

## Finding the processes

### Linux

Tried on Debian 13 for Claude Code only.

1. List processes from `/proc/<pid>/`. Read `cmdline` (NUL-separated) and match
   the base name of `argv[0]`: `claude` (real), `codex`, `opencode`, `pi`
   (code). When a tool runs under Node, `argv[0]` is `node` and the tool name is
   in `argv[1]`: untried.
2. `stat`: field 4 is the parent pid, field 22 the start time in clock ticks
   since boot. Split after the last `)`, because the process name can hold
   spaces.
3. `readlink /proc/<pid>/cwd` gives the folder. This needs the same user or
   root.
4. `/proc/<pid>/fd/*` lists open files. Works for Codex (code) and the OpenCode
   server's database (code); Claude Code and Pi keep nothing open (real, code).
5. `/proc/<pid>/environ` has `TMUX` and `TMUX_PANE` for a process started in
   tmux (real). Same user only.

Or with one command: `ps -Ao pid=,ppid=,lstart=,args=` (real on Linux). `lstart`
is local time to the second, so it is a weaker check than field 22.

### macOS

All untried: nobody ran this on a Mac.

- `ps -Ao pid=,ppid=,lstart=,args=` for pid, parent, start time and command line.
- `lsof -a -p <pid> -d cwd -Fn` for the cwd, `lsof -p <pid> -Fn` for open files.
- No `/proc`, so no start time in ticks: Claude Code's `procStart` on macOS is
  unknown, and so is whether `~/.claude/sessions/<pid>.json` exists there.
- Reading another process's environment (`TMUX_PANE`) is not easy on macOS;
  use the parent walk below.

## tmux

Tried on Linux with tmux 3.5a (a private test server, removed afterwards).
macOS untried.

```sh
tmux list-panes -a -F '#{pane_pid} #{session_name}:#{window_index}.#{pane_index}'
```

prints one line per pane: the pid of the pane's shell and its target. To find a
thread's pane, walk the tool process's parents (field 4 of `stat`, or `ppid`
from `ps`) until a pid matches a `pane_pid`. A tool started straight from a
pane (`tmux new-window claude`) is the pane pid itself.

`list-panes` reaches only the tmux server of the calling user's socket
(`/tmp/tmux-<uid>/default`, or `$TMUX_TMPDIR`). The agent runs as the user who
installed it, so it sees that user's tmux. Reaching another user's tmux, or
running as root, is untried. With `tmux -L <name>` sockets, only the default
socket is found.

## Fixture map

Files: `ps.txt` (as from `ps -Ao pid=,ppid=,lstart=,args=`), `cwd.txt` (`<pid>
<cwd>`), `tmux-panes.txt` (as from the `list-panes` command above), and one
`<tool>/home/` folder per tool laid out like a real home folder. For Codex,
`codex/proc-locks.txt` is as from `/proc/locks` and `codex/lock-inodes.txt` (as
from `ls -i`) gives each lock file's inode, since a checkout can't keep inodes.

Every link below follows the rules above, so a reader can make it from the
fixtures alone. Where the rules can't link a process, the row says unknown.

| pid  | Tool     | Session (last digits) | State                         | Title                          | tmux     |
| ---- | -------- | --------------------- | ----------------------------- | ------------------------------ | -------- |
| 4101 | claude   | 1                     | working                       | Fix the checkout total         | work:1.1 |
| 4102 | claude   | 2                     | waiting (question)            | Pick a colour for the banner   | work:1.2 |
| 4103 | claude   | 3                     | waiting (permission), looks working | Rename the config loader | none     |
| 4104 | claude   | 4                     | idle, has a sub-agent         | Add a test for refunds         | none     |
| 4105 | claude   | 5                     | idle                          | none: `notes · 7c1a0000`       | none     |
| 4111 | (child of 4101) | none           | not a thread                  |                                | work:1.1 |
| 4201 | codex    | unknown (TUI, no ID in argv) |                       |                                | work:2.1 |
| 4202 | codex    | 3 (`resume <id>`)     | waiting (permission), looks working | Clean the build folder   | work:2.2 |
| 4203 | codex    | unknown (TUI, no ID in argv) |                       |                                | none     |
| 4204 | codex    | unknown (TUI, no ID in argv) |                       |                                | none     |
| 4205 | codex    | unknown (`resume --last`) |                       |                                | none     |
| 4210 | codex    | server: writes 1 to 5 and 7 | not a thread itself |                                | none     |
| 4301 | opencode | server for all        | not a thread                  |                                | none     |
| 4302 | opencode | unknown (TUI)         |                               |                                | dev:1.1  |
| 4303 | opencode | 5 (`-s`)              | idle                          | none: `notes · ses_7f3a`       | none     |
| 4401 | pi       | unknown: two `pi` in `/home/demo/shop` |          |                                | dev:1.2  |
| 4402 | pi       | 2                     | waiting (question), looks working | Choose a cache size        | none     |
| 4403 | pi       | unknown: two `pi` in `/home/demo/shop` |          |                                | none     |
| 4404 | pi       | 4                     | idle                          | none: `notes · 019c0000`       | none     |
| 4500 | vim      | none                  | not a thread                  |                                | dev:2.1  |

Codex: `daemon.pid` names the server 4210, and `proc-locks.txt` shows it holds
the locks of sessions 1 to 5 and 7, so it writes them all and they are live.
Only 4202 names its session on the command line, so only session 3 has a pane.
Sessions 1 (working, "Make the search faster"), 2 (waiting on a question,
"Which port for the dev proxy"), 4 (idle, "Write the 0.4 release notes", with
sub-agent 7) and 5 (idle, no title: `notes · 019c1000`) are threads of the
server with no pane; which TUI shows each of them can't be told.

Pi: 4401 (`pi`) and 4403 (`pi -c`) both run in `/home/demo/shop` without
`--session`. The cwd and newest-file rule gives session 3 for both, so neither
can be linked. Sessions 1 (working, "Speed up the image resize") and 3 (idle,
"Tidy the README") have no process the rules can tie to them. Session 2 is
named by `--session`, and session 4 is the only one in `/home/demo/notes`.

Also: Claude session 6 and Codex session 6 are finished with no live process
(no `sessions/<pid>.json`, no lock file), so they are not threads. OpenCode
sessions 1 to 4 and 6 are live only through the server 4301; session 6 is a
sub-agent of 4. Codex session 4 has two `session_index.jsonl` lines: the newest
wins. The no-title fallback shows the first 8 characters of the session ID, so
OpenCode IDs show their `ses_` prefix.

## Untried

- Everything on macOS.
- Codex, OpenCode and Pi were not run; their findings come from code only.
- Whether Claude Code's `status` shows anything other than `busy` and `idle`
  during a permission prompt or a question.
- Whether `~/.claude/sessions/<pid>.json` exists in older or newer Claude Code
  versions, or on macOS.
- `ExitPlanMode` as a Claude Code wait.
- Which `history_mode` new Codex sessions use, and whether every Codex
  sub-agent writes its own file.
- How Codex, OpenCode and Pi appear in the process list when started through
  Node or Bun (`argv[0]` may be `node` or `bun`).
- Reading the Codex lock through `/proc/locks` or `lsof`.
- tmux of another user, tmux as root, and non-default tmux sockets.
