# Runner reference for Shepherd delegation

Per-runner mechanics and field quirks live in this single file so adding or
updating a runner is a local edit without changing `SKILL.md` or
`manage-shepherd`.

## Codex (`-r codex`)

- **Session-only model at launch:** `shepherd spawn -r codex -m <model> ...`
  passes `-m <model>` directly for that session without editing global config.
- **Interactive `/model` picker:**
  1. Send `/model` (`shepherd send <id> "/model"`), then **always `shepherd peek <id> --lines 25` first** — the cursor starts on the **current** model, not the top of the list.
  2. Count the exact offset from the highlighted row and move with `shepherd keys --delay 120 <id> Down ... Enter` (or `Up`).
  3. On the reasoning-effort confirmation screen, press `s` (`shepherd keys <id> s`) for **session-only**. Pressing Enter without checking can change the user's global default.
- **History & conversation id:** Codex mints its own session id (`observed`, not `assigned`). `shepherd history` is currently `unsupported` for Codex; rely on durable facts (`list --json`), `peek`, and git state.

## Claude Code (`-r claude`)

- **Session-only model at launch (preferred):** `shepherd spawn -r claude -m <model> ...`
  (e.g. `-m sonnet`, `-m opus`) passes `--model <model>` for that session only
  without modifying `~/.claude/settings.json`.
- **Interactive `/model X` side effect:** Running `/model <model>` inside a live
  Claude session shows a confirmation and then **saves `<model>` as the user's
  global default**. Prefer `shepherd spawn -m` for per-session models; if you
  use `/model` mid-session, tell the user or restore their default afterwards.
- **Child-session transcript saving (`CLAUDE_CODE_CHILD_SESSION`):** When a
  Claude pilot or lead spawns another Claude session, inheriting
  `CLAUDE_CODE_CHILD_SESSION` causes Claude Code to turn transcript saving off
  (so `shepherd history` reports `missing`). **Fixed in Shepherd ≥ this
  release:** Shepherd strips verified Claude nesting markers (`CLAUDECODE`,
  `CLAUDE_CODE_CHILD_SESSION`, `CLAUDE_CODE_ENTRYPOINT`,
  `CLAUDE_CODE_SESSION_ID`, `CLAUDE_PID`) from spawned runner environments.
  On older Shepherd binaries or manually launched panes, verify with
  `shepherd history <id>` before assuming transcripts are being saved.

## Hosted CLIs (`-r no-agent`)

- **Initial prompt does not execute:** `shepherd spawn -r no-agent ... "label"`
  opens a plain interactive shell and records `"label"` purely as the session
  label — it is never executed as a shell command. Always send the CLI launch
  command afterwards with `shepherd send <id> "<command>"`.
- **Observation limits:** Hosted CLIs are recorded as `no-agent`, have no
  Shepherd runner history, and publish no `native_status`. `shepherd peek` is
  the only view into the pane — state that plainly when reporting.
- **Quotas & global config:** Hosted CLIs spend their own quotas and their own
  in-agent `/model` commands may save a global default. Check the CLI's usage
  view before starting long work.

### `agy` (Antigravity CLI, hosted in `no-agent`)

- **Launch:**
  ```sh
  shepherd spawn -r no-agent -t "<title>" -w WORKSTREAM -C DIR "agy <model>"
  shepherd send <id> "agy --model gemini-4-neon-xhigh --dangerously-skip-permissions"
  ```
- **Trust-folder prompt:** On first launch in a directory, `agy` stops at a
  trust-folder prompt. Run `shepherd peek <id> --lines 25`, confirm the prompt
  is for the intended directory, and accept it with `shepherd keys <id> Enter`.
- **Permission-prompt hang in `"auto"` mode (known issue, under investigation — improvements item 4):**
  Even when launched with `--dangerously-skip-permissions`, `agy` in `"auto"`
  mode still pauses for approval on deploys, git pushes, and live-state
  commands, and a session can sit stuck waiting silently for days.
  - **Mitigation:** Do not wait passively for a report. Check worker panes on a
    schedule with `shepherd peek <id> --lines 30`. When a prompt is waiting,
    answer it with `shepherd keys` / `shepherd send` **only** if the user has
    authorized that class of action; otherwise alert the user to attach and
    decide.

## Adding another runner

1. Add a new `## <Runner>` section here covering launch command/flags, interactive
   pickers, trust/approval prompts, and history/status caveats.
2. For a new native runner that supports session-only `--model`, add its flag to
   the `modelFlags` table in `internal/runner/runner.go`.
