package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// handleHelpKey owns navigation while the full-screen help panel is open.
// Keeping it separate prevents help navigation from mutating the composer or
// the dashboard selection hidden underneath the panel.
func (m Model) handleHelpKey(stroke string) (tea.Model, tea.Cmd) {
	switch stroke {
	case "f1", "?", "esc":
		m.overlay = overlayNone
		m.helpOffset = 0
		return m, nil
	case "up":
		m.helpOffset--
	case "down":
		m.helpOffset++
	case "pgup":
		m.helpOffset -= max(1, m.helpViewportHeight()-1)
	case "pgdown":
		m.helpOffset += max(1, m.helpViewportHeight()-1)
	case "home":
		m.helpOffset = 0
	case "end":
		m.helpOffset = m.helpMaxOffset()
	}
	m.clampHelpOffset()
	return m, nil
}

// renderHelp renders a height-safe viewport over the help document. Every
// line is wrapped before styling and truncated once more at the boundary so
// even very narrow terminals cannot overflow.
func (m Model) renderHelp() string {
	if m.width <= 0 || m.height <= 0 {
		return ""
	}

	title := m.renderModeHeader("HELP", "")
	if m.height == 1 {
		return truncateANSI(title, m.width)
	}

	header := []string{title}
	if m.height >= 4 {
		header = append(header, m.renderRule())
	}

	content := m.helpContentLines()
	viewportHeight := m.helpViewportHeight()
	maxOffset := max(0, len(content)-viewportHeight)
	offset := min(max(0, m.helpOffset), maxOffset)
	end := min(len(content), offset+viewportHeight)
	body := append([]string(nil), content[offset:end]...)
	for len(body) < viewportHeight {
		body = append(body, "")
	}

	position := "empty"
	if len(content) > 0 {
		first := min(len(content), offset+1)
		last := min(len(content), offset+viewportHeight)
		position = fmt.Sprintf("%d–%d/%d", first, last, len(content))
	}
	legend := "F1 / ? / Esc close · ↑↓ PgUp/PgDn Home/End scroll · " + position
	footer := []string{mutedStyle.Render(legend)}
	if m.height >= 6 {
		footer = append([]string{m.renderRule()}, footer...)
	}

	lines := append(header, body...)
	lines = append(lines, footer...)
	if len(lines) > m.height {
		lines = lines[:m.height]
	}
	for len(lines) < m.height {
		lines = append(lines, "")
	}
	for index := range lines {
		lines[index] = truncateANSI(lines[index], m.width)
	}
	return strings.Join(lines, "\n")
}

func (m Model) helpContentLines() []string {
	var lines []string
	lines = appendHelpParagraph(lines, m.width,
		"Shepherd is a local command center for parallel native coding agents. Operate it directly here or ask an LLM to use the same guarded CLI. Workstreams provide durable organization while tmux owns terminals and current process observation. Closing the dashboard never stops a runtime.")

	lines = appendHelpSection(lines, m.width, "Nouns")
	for _, item := range []struct {
		term        string
		description string
	}{
		{"Workstream", "A durable logical bundle for one outcome, with a name, registered roots, notes and artifacts, and zero or more sessions. Development, testing, QA, and review may all belong to it; it does not imply a manager or autonomy."},
		{"Session", "A durable launch identity with an optional title, initial task, root, runner, and recorded outcome. It remains after its process stops."},
		{"Runtime", "The tmux pane currently associated with a session. It supplies live process observations and may be live, retained after exit, or unavailable."},
		{"Root", "An explicitly registered directory route used as the working directory for a new launch. Several roots let one workstream span repositories."},
		{"Runner", "The native program Shepherd launches: Codex, Claude, or a no-agent interactive shell. Codex and Claude commands may target compatible wrappers or variants."},
		{"Composer", "The input bar at the bottom of the dashboard. Reply is the default mode: while empty it follows the selected live session, and the first character pins that target. Press " + helpKeyLabel(m.settings.ReplyKey()) + " on an empty composer to start a new session instead."},
		{"Brief", m.briefGlossaryDescription()},
		{"Ungrouped", "Durable sessions that currently have no workstream membership."},
		{"Orphaned", "tmux panes carrying a Shepherd ID that is unknown to durable state. They remain outside workstreams until explicitly adopted."},
	} {
		lines = appendHelpDefinition(lines, m.width, item.term, item.description)
	}

	lines = appendHelpSection(lines, m.width, "Dashboard and composer")
	composerBindings := []struct {
		key         string
		description string
	}{
		{"Enter · text", "Commit the draft to the destination named in the composer prefix: reply to the pinned live session, or start a new session when in new-session mode. Reply mode never spawns a new session."},
		{helpKeyLabel(m.settings.ReplyKey()) + " · empty", "Switch to the new-session composer (or press again while empty to return to reply mode). Once text is typed, it is ordinary text."},
		{helpKeyLabel(m.settings.CycleRunnerKey()), "In new-session mode, cycle Codex, Claude, and no-agent for the next launch, with or without composer text."},
		{helpKeyLabel(m.settings.CycleRootKey()), "In new-session mode, cycle the registered roots of the selected workstream, with or without composer text."},
		{"↑ / ↓", "Select a workstream or session; in a multiline composer, move between its logical lines instead. Navigation stays free while the reply draft is empty, locks once you start typing a reply (clearing back to empty unlocks it), and stays free in new-session mode."},
		{"Option-↑ / Option-↓", "Jump to the previous or next workstream, passing over the sessions between. From inside a workstream the first press up lands on its own header. Both keep working while a multiline draft owns ↑ and ↓."},
		{"PgUp / PgDn", "Move through the dashboard list one viewport at a time."},
		{"Mouse click", "Select a workstream or session without attaching or acting on it. Click a workstream's disclosure triangle to collapse or expand it."},
		{"Mouse wheel", "Move the dashboard list, settings, or help viewport. A pointer gesture disarms lifecycle and archive confirmations."},
		{"← / → · empty", "Collapse or expand the selected workstream."},
		{"← / → · text", "Move the composer cursor."},
		{"Enter · empty", "Collapse a workstream, or attach to an available session runtime."},
		{"Shift-Enter / Ctrl-J", "Insert a composer newline. Both are reserved, like every other key on this page, so a composer binding cannot take one away."},
		{"Option-← / Option-→", "Move one word; Option-Delete removes the previous word."},
		{"Command-← / Command-→", "Move to the start or end of the logical line; Command-↑ / Command-↓ jumps across the whole draft."},
		{"Home / Ctrl-A", "Move to the start of the logical line; End / Ctrl-E moves to its end."},
		{"Backspace / Ctrl-H", "Delete the previous character; Delete removes the next one."},
		{"Ctrl-W / Ctrl-U", "Delete the previous word, or clear text back to the current line start."},
		{"Ctrl-G", "Enter resize mode; ← / → move the vertical split divider (Shift-←/→ or PgUp/PgDn faster), r restores automatic sizing, and Ctrl-G, Enter, or Esc exits. Narrow terminals fall back to a stacked layout resized with ↑ / ↓."},
		{"Ctrl-L", "Cycle the session list style (two-line B → compact chips A → classic) and save the choice to settings."},
		{"Ctrl-X twice", "Stop an available runtime while keeping its durable session record. Once no pane remains, the same chord twice permanently deletes that record and membership."},
		{"F3", "Re-read everything: sessions, the terminal preview, and the selected workstream's notes and files."},
		{"Ctrl-S / F2", "Open settings."},
		{"F1 / ?", "Open this help panel."},
		{"Esc", "Cancel an organize edit (returning to reply mode); discard a reply draft and release its pin (staying in reply mode); clear a new-session draft, or return an empty new-session composer to reply mode; otherwise release a move mark; otherwise select Ungrouped. Esc never quits."},
		{"Ctrl-C", "Quit the dashboard immediately without stopping runtimes."},
	}
	for _, binding := range composerBindings {
		lines = appendHelpBinding(lines, m.width, binding.key, binding.description)
	}
	lines = appendHelpParagraph(lines, m.width,
		"The composer picks its destination before you type, not when you commit. Reply is the default mode: while the draft is empty its prefix follows the selected live session, and the first character pins that session and locks navigation until the draft is sent, cleared back to empty, or discarded with Esc. Press "+helpKeyLabel(m.settings.ReplyKey())+" on an empty composer to switch to the new-session composer; press "+helpKeyLabel(m.settings.ReplyKey())+" or Esc while empty to return. Reply mode never falls through to spawning a new session.")
	lines = appendHelpParagraph(lines, m.width,
		"The macOS terminal decides which modifier chords reach Shepherd. Enhanced Option/Command events and common Alt, Home/End, and Ctrl-key fallbacks are supported; use Ctrl-J when Shift-Enter is reported as ordinary Enter.")

	lines = appendHelpSection(lines, m.width, "Organizing")
	lines = appendHelpParagraph(lines, m.width,
		"Organizing happens on the dashboard. Each chord below carries a verb and reads the selected row for its noun, so the same key renames whichever of a workstream or a session the cursor is on. There is no separate organizer screen and no second set of keys to learn.")
	for _, binding := range []struct {
		key         string
		description string
	}{
		{"Ctrl-N", "Create a workstream, named through the composer. Its first root is the directory Shepherd was launched in."},
		{"Ctrl-R · workstream", "Rename it. The composer takes the draft, so paste and word motion work as they do anywhere else."},
		{"Ctrl-R · session", "Edit its durable title. Committing an empty draft clears the title and falls back to the initial task."},
		{"Ctrl-T · session", "Mark it for a move, or unmark it. The mark shows as ◆ and survives moving the cursor."},
		{"Ctrl-T · workstream", "Move the marked session here. An orphaned runtime is explicitly adopted instead, which a named workstream accepts and Ungrouped does not."},
		{"Shift-↑ / Shift-↓ · workstream", "Move a named workstream one position up or down; the order is durable."},
		{"Shift-↑ / Shift-↓ · session", "Move it one position within its named workstream; the order is durable. Ungrouped keeps live/newest order."},
		{"Ctrl-O", "Edit the selected workstream's roots. The composer opens on the root Shift-Tab has selected; press Ctrl-O again to walk to the next one and then to an empty slot that adds."},
		{"Ctrl-O · committing", "Enter saves the path shown. An empty draft removes that root and asks once more first; a workstream always keeps its last root."},
		{archiveChordLabel + " · workstream", "Archive it, which takes it off the dashboard. The first press says what will happen and the second does it; every other key cancels. Archiving is organization rather than deletion or shutdown: no session record is removed and no runtime is stopped, so its sessions carry on running under Ungrouped. shepherd ws archive still does the same thing from the CLI."},
		{"Preview pane", "Sits to the right of the session list (or below it on narrow terminals). A selected workstream shows its notes.md and a shallow artifact tree; a selected session shows its terminal preview instead. A session resolves to its parent workstream, so moving between them costs no extra read."},
	} {
		lines = appendHelpBinding(lines, m.width, binding.key, binding.description)
	}

	lines = appendHelpSection(lines, m.width, "Settings · Ctrl-S or F2")
	lines = appendHelpBinding(lines, m.width, "e", "Edit the JSON settings file, including runner commands and composer bindings.")
	lines = appendHelpBinding(lines, m.width, "r", "Reload settings from disk.")
	lines = appendHelpBinding(lines, m.width, "↑ / ↓ · PgUp / PgDn", "Scroll settings; Home and End jump to the first and last rows.")
	lines = appendHelpBinding(lines, m.width, "Esc", "Return to the dashboard. Changes affect new sessions and future key presses.")

	lines = appendHelpSection(lines, m.width, "Attached terminal")
	lines = appendHelpParagraph(lines, m.width,
		"Attachment enters the native Codex, Claude, or shell terminal. Use Ctrl-\\ or Ctrl-b d to detach back to the same Shepherd dashboard. Detaching and quitting Shepherd leave the agent running.")
	lines = appendHelpParagraph(lines, m.width,
		"While attached, tmux owns every drag even when the runner asked for mouse events, so dragging selects and copies consistently in Codex, Claude, and a shell. Plain clicks and wheel events remain available to runners that use them. The selection follows the drawn screen, stops at the pane edge, and includes any borders the runner paints. Hold Shift while dragging on the dashboard or in an attached session for terminal-native, cross-pane selection. iTerm2 uses Option instead.")
	lines = appendHelpParagraph(lines, m.width,
		"For keyboard copy, press Ctrl-b [, move to the start, press Space, extend the selection, and press Enter. Esc exits copy mode. Shepherd installs those same keys for tmux's vi and emacs mode tables.")

	lines = appendHelpSection(lines, m.width, "CLI commands")
	for _, binding := range []struct {
		key         string
		description string
	}{
		{"shepherd", "Open the dashboard."},
		{"shepherd quickstart", "Launch Claude in the Shepherd home and attach an agent-guided first-use tour."},
		{"shepherd spawn [--json] [-r RUNNER] [-m MODEL] [-t TITLE] [-C DIR] [-w WORKSTREAM] LABEL", "Start a session without opening the dashboard; --json returns a machine-readable result."},
		{"shepherd list [--json]", "List durable sessions and orphaned runtimes; --json returns the complete machine-readable projection."},
		{"shepherd send [--no-enter] [--json] ID MESSAGE", "Send literal text through tmux (optionally without submitting Enter); --json returns a machine-readable result."},
		{"shepherd keys [--delay MS] [--json] ID KEY...", "Send named keys, control chords, or single characters to a live pane."},
		{"shepherd attach ID", "Enter a session's native terminal."},
		{"shepherd stop ID", "Stop its runtime and keep the durable record."},
		{"shepherd doctor", "Check tmux, runners, settings, and local state paths."},
		{"shepherd version", "Print the installed Shepherd version."},
		{"shepherd help", "Print command-line help."},
	} {
		lines = appendHelpBinding(lines, m.width, binding.key, binding.description)
	}
	return lines
}

func (m Model) helpViewportHeight() int {
	if m.height <= 1 {
		return 0
	}
	headerHeight := 1
	if m.height >= 4 {
		headerHeight = 2
	}
	footerHeight := 1
	if m.height >= 6 {
		footerHeight = 2
	}
	return max(0, m.height-headerHeight-footerHeight)
}

func (m Model) helpMaxOffset() int {
	return max(0, len(m.helpContentLines())-m.helpViewportHeight())
}

func (m *Model) clampHelpOffset() {
	m.helpOffset = min(max(0, m.helpOffset), m.helpMaxOffset())
}

func appendHelpSection(lines []string, width int, title string) []string {
	if len(lines) > 0 {
		lines = append(lines, "")
	}
	style := lipgloss.NewStyle().Bold(true).Foreground(colorText)
	return append(lines, style.Render(truncatePlain(title, max(0, width))))
}

func appendHelpParagraph(lines []string, width int, text string) []string {
	return append(lines, helpWrappedLines(width, 0, text)...)
}

func appendHelpDefinition(lines []string, width int, term, description string) []string {
	return appendHelpLabeled(lines, width, term, description, 13)
}

func appendHelpBinding(lines []string, width int, key, description string) []string {
	return appendHelpLabeled(lines, width, key, description, 24)
}

func appendHelpLabeled(lines []string, width int, label, description string, column int) []string {
	labelStyle := lipgloss.NewStyle().Bold(true).Foreground(colorText)
	if width >= column+20 && lipgloss.Width(label) < column-2 {
		prefix := " " + padPlain(label, column-1)
		wrapped := wrapLines(description, max(1, width-column))
		if len(wrapped) == 0 {
			wrapped = []string{""}
		}
		for index, line := range wrapped {
			if index == 0 {
				lines = append(lines, labelStyle.Render(prefix)+truncatePlain(line, max(1, width-column)))
			} else {
				lines = append(lines, strings.Repeat(" ", min(column, width))+truncatePlain(line, max(1, width-column)))
			}
		}
		return lines
	}
	lines = append(lines, labelStyle.Render(truncatePlain(" "+label, max(0, width))))
	return append(lines, helpWrappedLines(width, 3, description)...)
}

func helpWrappedLines(width, indent int, text string) []string {
	if width <= 0 {
		return nil
	}
	indent = min(max(0, indent), max(0, width-1))
	prefix := strings.Repeat(" ", indent)
	wrapped := wrapLines(text, max(1, width-indent))
	if len(wrapped) == 0 {
		return []string{prefix}
	}
	for index := range wrapped {
		wrapped[index] = truncatePlain(prefix+wrapped[index], width)
	}
	return wrapped
}

func helpKeyLabel(value string) string {
	parts := strings.Split(strings.TrimSpace(strings.ToLower(value)), "+")
	for index, part := range parts {
		switch part {
		case "ctrl":
			parts[index] = "Ctrl"
		case "alt":
			parts[index] = "Alt"
		case "shift":
			parts[index] = "Shift"
		case "meta":
			parts[index] = "Meta"
		case "super":
			parts[index] = "Super"
		case "enter":
			parts[index] = "Enter"
		case "tab":
			parts[index] = "Tab"
		case "space":
			parts[index] = "Space"
		case "backspace":
			parts[index] = "Backspace"
		case "delete":
			parts[index] = "Delete"
		case "esc":
			parts[index] = "Esc"
		case "up":
			parts[index] = "↑"
		case "down":
			parts[index] = "↓"
		case "left":
			parts[index] = "←"
		case "right":
			parts[index] = "→"
		default:
			if len([]rune(part)) == 1 {
				parts[index] = strings.ToUpper(part)
			} else if part != "" {
				parts[index] = strings.ToUpper(part[:1]) + part[1:]
			}
		}
	}
	return strings.Join(parts, "+")
}
