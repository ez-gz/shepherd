---
name: manage-shepherd
description: Operate Shepherd itself through the `shepherd` CLI — create and rename workstreams, register roots, move sessions between workstreams, title sessions, start and steer agent sessions, maintain workstream notes, and report honest session state. Use when running inside ~/.shepherd, when asked to organize Shepherd workstreams or sessions, or when asked what Shepherd is currently running.
---

# Managing Shepherd state

Complete command reference for operating Shepherd itself — workstreams, roots,
sessions, titles, ordering, notes, remote control, and dashboard interaction.
The operating rules live in `AGENTS.md` next to this file.

For agent-to-agent delegation (brief files, report tags, model pickers,
unsticking worker panes, and per-runner quirks), read
`skills/shepherd-delegate/SKILL.md` and `skills/shepherd-delegate/RUNNERS.md`.

Shepherd may be operated directly through its dashboard or managed by an LLM
through these commands. Both surfaces act on the same topology:

```text
workstream: one outcome or bundle of related work
├── roots: registered directory routes where sessions may start
├── sessions: durable launches, each using one root and runner
└── artifact_dir: notes.md and other persistent shared files
```

A workstream is not a pipeline stage. It can bundle development, testing, QA,
and PR-feedback sessions for one feature, even when those sessions launch into
different repositories. Membership never moves files or registers a root.

Every command accepts `--json` for a machine-readable result and `--socket` to
target a non-default tmux socket. Workstreams and sessions may be named by full
id, id prefix, or — for workstreams — name or name prefix. An ambiguous prefix
is an error rather than a guess.

Flags may appear before or after positional arguments, so you can write a
command in whatever order reads naturally. The one exception is text that
itself begins with a dash — a title or a message — which must follow an
explicit `--`:

```sh
shepherd title SESSION -- "-w is not a flag here"
shepherd send SESSION -- "-y"
```

Without the `--` the command fails rather than guessing, which is the intended
behaviour: quietly sending the wrong message or starting the wrong runner is
worse than an error you can see.

## Orient

```sh
shepherd list --json          # every workstream and session, with ids and paths
shepherd list                 # the same, human-readable
shepherd ws list --json       # workstreams only, with roots and session counts
```

`shepherd list --json` returns per workstream: `id`, `name`, `description`,
`artifact_dir`, `roots`, `revision`. Per session: `id`, `runner`, `state`,
`title`, `display_title`, `initial_prompt`, `latest_via_shepherd`,
`workstream_id`, `workstream`, `root`, `available`, `alive`, `orphaned`,
`exit_code`, `runtime_seconds`, `last_activity_at`, `native_status`.

`state` is one of `live`, `exited`, `stopped`, `start_failed`, `unavailable`.
`exit_code` is `null` when tmux cannot prove the outcome — that is an unknown
result, not a success. `native_status`, when present, is a bounded ephemeral
line the runner published. It is not stored in durable state and must not be
reconstructed from `peek` output when absent.

The dashboard may also show an optional automatic title. It is off by default,
requires `OPENAI_API_KEY`, makes one GPT-5.6 Luna call from the first completed
turn, and exists only in that dashboard process. It is not returned as a
durable title, must never be written back to state automatically, and always
yields to a title the user set.

## Workstreams

A new installation is seeded once with `shepherd-managers`, rooted only at the
Shepherd home directory. It is where pilots run. If the user removes it, it stays
removed; `shepherd init` is the only way it comes back.

```sh
shepherd ws create NAME -C DIR [-d DESCRIPTION]   # DIR becomes the first root
shepherd ws rename WORKSTREAM NEW-NAME
shepherd ws reorder WORKSTREAM --up | --down      # display order in the dashboard
shepherd ws archive WORKSTREAM --yes              # ask the user first
```

Archiving keeps every session record and moves its members to Ungrouped. It is
not a delete, but it is not reversible through the CLI either.

## Roots

A root is Shepherd's name for a directory route a workstream may launch agents
into. A workstream may register several roots to coordinate one outcome across
repositories. Registering one never touches the filesystem, and editing roots
never rewrites the root recorded on sessions that already launched.

```sh
shepherd ws root add WORKSTREAM DIR
shepherd ws root set WORKSTREAM CURRENT-DIR NEW-DIR
shepherd ws root rm  WORKSTREAM DIR
```

A workstream always keeps at least one root; removing the last one is refused.

## Sessions

```sh
shepherd spawn -r claude [-m MODEL] [-t TITLE] -C DIR -w WORKSTREAM "task"   # confirm with the user first
shepherd spawn -r codex  [-m MODEL] [-t TITLE] -C DIR -w WORKSTREAM "task"
shepherd spawn -r no-agent [-t TITLE] -C DIR -w WORKSTREAM "label"           # plain shell; label does not run
shepherd send [--no-enter] SESSION "follow-up message"
shepherd keys [--delay MS] SESSION KEY...                                    # Enter, Esc, Up/Down, Tab, S-Tab, F1-F12, C-c, single chars
shepherd title SESSION "A durable name"
shepherd title SESSION --clear
shepherd move SESSION --workstream WORKSTREAM
shepherd move SESSION --ungrouped
shepherd reorder SESSION --up|--down                                         # order within a named workstream
shepherd adopt SESSION [-w WORKSTREAM]                                       # claim an orphaned tmux pane
shepherd stop SESSION                                                        # confirm with the user first
shepherd delete SESSION --yes                                                # confirm with the user first
shepherd peek SESSION [--lines N]                                            # current frame, not history
shepherd history SESSION [--last N] [--json]                                 # what the runner recorded
shepherd conversation SESSION [--json]                                       # the runner conversation id, and its source
shepherd resume SESSION MESSAGE                                              # send to its live Codex owner, or resume it when unowned
shepherd fork SESSION MESSAGE                                                # explicitly branch a Codex conversation
shepherd attach SESSION                                                      # hands over the terminal
```

`-C` must be a root registered on the workstream when `-w` is given; otherwise
the launch is refused. That is deliberate — membership never implicitly adds a
root. If the directory should be usable, add it with `shepherd ws root add` first and
say so.

`--model` (`-m`) selects a session-only model for `claude` or `codex` without
mutating global runner defaults; it is refused on `no-agent`. A `no-agent`
spawn's initial prompt is recorded only as a label and never executed as a shell
command — send any hosted CLI command afterwards with `shepherd send`.

`shepherd send` delivers literal UTF-8 into the pane (pass `--no-enter` to stage
text without submitting). `shepherd keys` sends validated named keys, control
chords, or single characters to TUI pickers and prompts. Both are refused for a
dead pane, degraded metadata, a pane in tmux copy mode, and a pane with input
disabled.

Do not run `shepherd attach` yourself. It takes over the terminal and is a thing the
human does.

## Notes and artifacts

Each workstream owns a directory, reported as `artifact_dir`. Write `notes.md`
there with ordinary file edits. The dashboard previews it in the preview pane
whenever that workstream is selected. The preview is cached against the
selection, so a user parked on the row will not see your write until they press
`F3` or move off the row and back.

Use other files and shallow subdirectories when the work benefits from shared
plans, QA checklists, handoffs, or generated artifacts. These files belong to
the workstream rather than to any one runner conversation and are rendered in
the same dashboard file tree.

Notes are not state mutations. Do not route them through `shepherd`.

## Dashboard and remote control

The user's dashboard reflects durable state on a one-second poll:
- **Layout:** Workstreams and sessions sit on the left; the read-only preview
  pane (terminal tail for a session, `notes.md` + files for a workstream) sits
  on the right on terminals ≥ 100 columns and stacks below on narrower screens.
- **Reply-first composer:** Typing replies directly to the selected live session
  (pinning it on the first character); `Space` on an empty composer switches to
  the new-session composer; `Esc` discards a draft or returns to reply mode.
- **Titles & ordering:** `shepherd title`, `shepherd reorder`, and
  `shepherd ws reorder` update the exact labels and row order the user sees.
- **Remote control:** `shepherd send` (with or without `--no-enter`),
  `shepherd keys`, and `shepherd peek` let you steer and inspect live panes
  remotely without calling raw `tmux`.

## Recipe: setting up a multi-agent workstream

When a user asks for a concrete workspace — for example, *"make a workstream X
with a Sonnet and a Neon in ~/code/app"* — confirm the spawns (workstream,
root, runners/models, tasks) before running `shepherd spawn`, then run:

```sh
# 1. Create the workstream with its launch root (or add the root to an existing one)
shepherd ws create X -C ~/code/app

# 2. Spawn the Claude Sonnet session with a durable title (session-only model)
shepherd spawn --json -r claude --model sonnet -t "Sonnet" -w X -C ~/code/app "Stand by for tasks in X."

# 3. Spawn a no-agent shell for agy Neon with --json, read the `id` field, and send the launch command
shepherd spawn --json -r no-agent -t "Neon" -w X -C ~/code/app "agy neon"
# use the `id` field from the JSON response as <neon-id>:
shepherd send <neon-id> "agy --model gemini-4-neon-xhigh --dangerously-skip-permissions --mode accept-edits --settings '{\"artifactReviewPolicy\":\"always-proceed\"}'"

# 4. Peek the Neon pane and accept the trust-folder prompt if shown
shepherd peek <neon-id> --lines 25
shepherd keys <neon-id> Enter
```

Title and reorder the sessions as requested (`shepherd title`, `shepherd reorder`),
and report back in one line per session with short ids.

## Delegating to worker agents

When coordinating agents (file-based briefs, report tags, model pickers,
parallel git worktrees, and unsticking blocked panes), follow
`skills/shepherd-delegate/SKILL.md` and `skills/shepherd-delegate/RUNNERS.md`.

## Things that are refused, and why

| Attempt | Result |
| --- | --- |
| launching into a directory not registered on the target workstream | refused; add the root first |
| removing a workstream's only root | refused; edit it instead |
| deleting a session whose tmux pane still exists | refused; stop it first, and ask the user before doing so |
| deleting a record bound to a different tmux socket | refused; it names the socket to retry with |
| sending text or keys to a dead pane, degraded pane, or one in copy mode | refused with the reason |
| passing `--model` to `no-agent`, or a model starting with `-` / containing spaces | refused before launch |
| resuming a Codex conversation with multiple live owners | refused; stop one owner before continuing |
| creating a second active workstream with an existing name | refused |

These messages are specific. Show them to the user rather than paraphrasing.

## Never

- edit `state.json`, its lock files, or anything under `workstreams/` other than
  ordinary notes and artifacts
- pass `--yes` without being asked to
- run `shepherd spawn` or `shepherd stop` without confirming the specifics first
- infer working, ready, blocked, or needs-input state from terminal text;
  report `native_status` only when Shepherd supplies it
- present `shepherd peek` output as a record of what a session did; `shepherd history` is
  the surface that answers that, and it says when it cannot
- run `shepherd resume` or `shepherd fork` without confirming with the user
  first — resume sends a message and may launch when unowned; fork always
  launches a new Codex branch
- delete or rewrite Codex's own session lock files
- report a conversation id without its source. `assigned` means Shepherd chose the
  id and passed it to the runner; `observed` means Shepherd matched a file the
  runner wrote. If `shepherd conversation` says nothing is registered, say that, and do
  not offer a likely id
