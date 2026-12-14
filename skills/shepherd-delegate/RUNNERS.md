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
  (so `shepherd history` reports `missing`). Shepherd strips these verified
  Claude nesting markers (`CLAUDECODE`, `CLAUDE_CODE_CHILD_SESSION`,
  `CLAUDE_CODE_ENTRYPOINT`, `CLAUDE_CODE_SESSION_ID`, `CLAUDE_PID`) from
  spawned runner environments; panes launched outside Shepherd may still
  inherit them, so verify with `shepherd history <id>` if transcripts are
  missing.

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

- **Launch (per-session flags; never edits `~/.gemini/antigravity-cli/settings.json`):**
  ```sh
  shepherd spawn --json -r no-agent -t "<title>" -w WORKSTREAM -C DIR "agy <model>"
  shepherd send <id> "agy --model <model> --dangerously-skip-permissions --mode accept-edits --settings '{\"artifactReviewPolicy\":\"always-proceed\"}'"
  ```
- **`"auto"` status badge:** Under `--dangerously-skip-permissions`, the `"auto"`
  badge is display-only and does not gate commands; `--mode accept-edits` clears
  it for the session.
- **Trust-folder prompt:** On first launch in a directory, `agy` stops at a
  trust-folder prompt. Run `shepherd peek <id> --lines 25`, confirm the prompt
  is for the intended directory, and accept it with `shepherd keys <id> Enter`.
- **Why an `agy` pane can still stall, and how to handle it:**
  - **Plan/artifact review:** `--dangerously-skip-permissions` leaves artifact
    review at `asks-for-review`, so `/plan` or review-requested artifacts pause
    until approved. Passing `--settings '{"artifactReviewPolicy":"always-proceed"}'`
    (included in the launch command above) prevents this pause.
  - **System denylist:** Denylisted commands are blocked outright, not prompted.
  - **Agent-initiated questions:** The agent can still pause to ask a question
    itself — answer it if within your authority, or escalate to the user.
  - **Missing flags or older `agy`:** Panes started without
    `--dangerously-skip-permissions` or running an older `agy` version can still
    pause on tool approvals; relaunch them with the command above.
  - **Scheduled checks:** Do not wait passively for a report. Check worker panes
    on a schedule with `shepherd peek <id> --lines 30`. When a prompt or
    question is waiting, answer it with `shepherd keys` / `shepherd send`
    **only** if the user has authorized that class of action; otherwise alert
    the user to attach and decide.

## Adding another runner

1. Add a new `## <Runner>` section here covering launch command/flags, interactive
   pickers, trust/approval prompts, and history/status caveats.
2. For a new native runner that supports session-only `--model`, add its flag to
   the `modelFlags` table in `internal/runner/runner.go`.
