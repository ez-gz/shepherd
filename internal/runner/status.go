package runner

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"github.com/ez-gz/shepherd/internal/shepherd"
)

const (
	// MaxNativeStatusRunes is the transport bound shared by runner publishers
	// and the tmux projection. Keeping the limit at both ends means neither a
	// changed runner nor hand-edited pane metadata can grow a dashboard row.
	MaxNativeStatusRunes = 240

	// CodexTerminalTitleOverride asks Codex itself to publish only documented,
	// bounded run metadata into the pane title. The supervisor accepts that
	// title only on panes it marked for this launch contract.
	CodexTerminalTitleOverride = `tui.terminal_title=["run-state","model-with-reasoning","context-used","used-tokens"]`
)

// NativeStatusUpdate is one Claude callback's bounded contribution. Hooks and
// the status line use separate pane options so a frequent metrics refresh does
// not erase the lifecycle state, and a lifecycle edge does not erase metrics.
type NativeStatusUpdate struct {
	State   string
	Metrics string
	// Display is written back to Claude only for statusLine callbacks. Hook
	// callbacks must stay silent because stdout from some hooks enters context.
	Display string
}

// NativeFields holds the structured fields extracted from a runner-published
// NativeStatus line. Every field is empty when not published by the runner;
// Shepherd never infers these from terminal pane text.
type NativeFields struct {
	State   string
	Model   string
	Effort  string
	Context string
}

// ParseNativeStatus extracts structured fields from the bounded NativeStatus
// string published by Claude (ReadClaudeStatus + supervisor join, separated by
// " · ") or Codex (CodexTerminalTitleOverride, separated by " | ").
// Unrecognized segments and no-agent inputs are dropped cleanly so callers only
// see runner-published metadata and never dump raw unparseable strings.
func ParseNativeStatus(backend shepherd.Backend, status string) NativeFields {
	clean := BoundedNativeStatus(status)
	if clean == "" {
		return NativeFields{}
	}
	switch backend {
	case shepherd.BackendClaude:
		return parseClaudeNativeStatus(clean)
	case shepherd.BackendCodex:
		return parseCodexNativeStatus(clean)
	default:
		return NativeFields{}
	}
}

func parseClaudeNativeStatus(clean string) NativeFields {
	parts := strings.Split(clean, " · ")
	var (
		fields         NativeFields
		candidateModel string
		sawMetric      bool
		pastModel      bool
	)
	for index, raw := range parts {
		part := strings.TrimSpace(raw)
		if part == "" {
			continue
		}
		if index == 0 {
			if state, ok := parseClaudeState(part); ok {
				fields.State = state
				continue
			}
		}
		if isClaudeContextMetric(part) {
			if fields.Context == "" {
				fields.Context = part
			}
			sawMetric = true
			pastModel = true
			continue
		}
		if isIgnoredClaudeMetric(part) {
			sawMetric = true
			pastModel = true
			continue
		}
		if effort, ok := parseEffortLevel(part); ok {
			if fields.Effort == "" {
				fields.Effort = effort
			}
			sawMetric = true
			pastModel = true
			continue
		}
		if !pastModel && candidateModel == "" {
			candidateModel = part
			pastModel = true
		}
	}
	if candidateModel != "" && (fields.State != "" || sawMetric) {
		fields.Model = candidateModel
	}
	return fields
}

func parseCodexNativeStatus(clean string) NativeFields {
	parts := strings.Split(clean, " | ")
	if len(parts) == 0 {
		return NativeFields{}
	}
	var fields NativeFields
	if state, ok := parseCodexState(parts[0]); ok {
		fields.State = state
	}
	if len(parts) == 1 {
		return fields
	}

	var (
		candidateModel  string
		candidateEffort string
		sawMetric       bool
		pastModel       bool
	)
	for _, raw := range parts[1:] {
		part := strings.TrimSpace(raw)
		if part == "" {
			continue
		}
		if ctx, ok := parseCodexContext(part); ok {
			if fields.Context == "" {
				fields.Context = ctx
			}
			sawMetric = true
			pastModel = true
			continue
		}
		if isCodexTokenCount(part) {
			sawMetric = true
			pastModel = true
			continue
		}
		if !pastModel && candidateModel == "" {
			if effort, ok := parseEffortLevel(part); ok {
				if fields.Effort == "" {
					fields.Effort = effort
				}
				pastModel = true
				continue
			}
			candidateModel, candidateEffort = splitCodexModelAndEffort(part)
			pastModel = true
		}
	}
	if candidateModel != "" && (fields.State != "" || candidateEffort != "" || sawMetric) {
		fields.Model = candidateModel
		if candidateEffort != "" && fields.Effort == "" {
			fields.Effort = candidateEffort
		}
	}
	return fields
}

func parseClaudeState(value string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "needs input":
		return "Needs input", true
	case "ready":
		return "Ready", true
	case "done":
		return "Done", true
	case "working":
		return "Working", true
	case "error":
		return "Error", true
	default:
		return "", false
	}
}

func parseCodexState(value string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "ready":
		return "Ready", true
	case "working", "running", "thinking":
		return "Working", true
	case "needs input", "waiting", "approval":
		return "Needs input", true
	default:
		return "", false
	}
}

func parseEffortLevel(value string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "none", "low", "medium", "high", "xhigh", "max":
		return strings.ToLower(strings.TrimSpace(value)), true
	default:
		return "", false
	}
}

func splitCodexModelAndEffort(value string) (string, string) {
	trimmed := strings.TrimSpace(value)
	if idx := strings.LastIndexByte(trimmed, ' '); idx > 0 {
		if effort, ok := parseEffortLevel(trimmed[idx+1:]); ok {
			if model := strings.TrimSpace(trimmed[:idx]); model != "" {
				return model, effort
			}
		}
	}
	return trimmed, ""
}

func parseCodexContext(value string) (string, bool) {
	trimmed := strings.TrimSpace(value)
	lower := strings.ToLower(trimmed)
	if !strings.HasPrefix(lower, "context ") || !strings.HasSuffix(lower, "% used") {
		return "", false
	}
	num := strings.TrimSpace(trimmed[len("context ") : len(trimmed)-len("% used")])
	if !isDecimalNumber(num) {
		return "", false
	}
	return num + "% ctx", true
}

func isCodexTokenCount(value string) bool {
	trimmed := strings.TrimSpace(value)
	lower := strings.ToLower(trimmed)
	if !strings.HasSuffix(lower, " used") {
		return false
	}
	qty := strings.TrimSpace(trimmed[:len(trimmed)-len(" used")])
	if qty == "" {
		return false
	}
	switch qty[len(qty)-1] {
	case 'K', 'k', 'M', 'm', 'B', 'b':
		qty = qty[:len(qty)-1]
	}
	return isDecimalNumber(qty)
}

func isClaudeContextMetric(value string) bool {
	if !strings.HasSuffix(value, "% ctx") {
		return false
	}
	prefix := strings.TrimSpace(strings.TrimSuffix(value, "% ctx"))
	return isDecimalNumber(prefix)
}

func isIgnoredClaudeMetric(value string) bool {
	if strings.HasPrefix(value, "$") {
		return true
	}
	if strings.HasSuffix(value, " tok") || strings.HasSuffix(value, " tokens") {
		return true
	}
	return false
}

func isDecimalNumber(value string) bool {
	if value == "" {
		return false
	}
	digits := 0
	dots := 0
	for _, r := range value {
		switch {
		case r >= '0' && r <= '9':
			digits++
		case r == '.':
			dots++
			if dots > 1 {
				return false
			}
		default:
			return false
		}
	}
	return digits > 0
}

// ClaudeSettings returns an inline, session-local settings layer. It is passed
// through --settings for this launch only; Shepherd never edits the user's
// settings file and never rewrites an already-running process.
func ClaudeSettings(callback string) string {
	if strings.TrimSpace(callback) == "" {
		callback = "shepherd"
	}
	command := shellQuote(callback) + " __statusline claude"
	hook := func() []map[string]any {
		entry := map[string]any{"type": "command", "command": command}
		return []map[string]any{{"hooks": []map[string]any{entry}}}
	}
	settings := map[string]any{
		"statusLine": map[string]any{"type": "command", "command": command},
		"hooks": map[string]any{
			"SessionStart":      hook(),
			"UserPromptSubmit":  hook(),
			"PostToolUse":       hook(),
			"PermissionRequest": hook(),
			"Notification":      hook(),
			"Elicitation":       hook(),
			"ElicitationResult": hook(),
			"Stop":              hook(),
			"StopFailure":       hook(),
			"SessionEnd":        hook(),
		},
	}
	data, _ := json.Marshal(settings)
	return string(data)
}

// ReadClaudeStatus interprets the documented subset shared by Claude's
// statusLine and lifecycle-hook payloads. Unknown events publish nothing;
// instrumentation must fail soft when a runner adds an event or field.
func ReadClaudeStatus(reader io.Reader) (NativeStatusUpdate, error) {
	decoder := json.NewDecoder(io.LimitReader(reader, 256<<10))
	var payload struct {
		HookEventName    string `json:"hook_event_name"`
		NotificationType string `json:"notification_type"`
		Model            struct {
			DisplayName string `json:"display_name"`
		} `json:"model"`
		Effort struct {
			Level string `json:"level"`
		} `json:"effort"`
		Cost struct {
			TotalCostUSD float64 `json:"total_cost_usd"`
		} `json:"cost"`
		ContextWindow struct {
			TotalInputTokens  int64   `json:"total_input_tokens"`
			TotalOutputTokens int64   `json:"total_output_tokens"`
			UsedPercentage    float64 `json:"used_percentage"`
		} `json:"context_window"`
	}
	if err := decoder.Decode(&payload); err != nil {
		return NativeStatusUpdate{}, fmt.Errorf("decode claude status: %w", err)
	}
	if payload.HookEventName != "" {
		return NativeStatusUpdate{State: claudeLifecycleState(payload.HookEventName, payload.NotificationType)}, nil
	}

	parts := make([]string, 0, 5)
	if model := nativeStatusText(payload.Model.DisplayName); model != "" {
		parts = append(parts, model)
	}
	if effort := nativeStatusText(payload.Effort.Level); effort != "" {
		parts = append(parts, effort)
	}
	if percentage := payload.ContextWindow.UsedPercentage; percentage > 0 && !math.IsNaN(percentage) && !math.IsInf(percentage, 0) {
		parts = append(parts, fmt.Sprintf("%.0f%% ctx", percentage))
	}
	if tokens := payload.ContextWindow.TotalInputTokens + payload.ContextWindow.TotalOutputTokens; tokens > 0 {
		parts = append(parts, tokenCount(tokens)+" tok")
	}
	if cost := payload.Cost.TotalCostUSD; cost > 0 && !math.IsNaN(cost) && !math.IsInf(cost, 0) {
		parts = append(parts, fmt.Sprintf("$%.4f", cost))
	}
	metrics := BoundedNativeStatus(strings.Join(parts, " · "))
	return NativeStatusUpdate{Metrics: metrics, Display: metrics}, nil
}

func claudeLifecycleState(event, notificationType string) string {
	switch event {
	case "SessionStart", "Stop":
		return "Ready"
	case "UserPromptSubmit", "PostToolUse", "ElicitationResult":
		return "Working"
	case "PermissionRequest", "Elicitation":
		return "Needs input"
	case "Notification":
		switch notificationType {
		case "permission_prompt", "idle_prompt", "elicitation_dialog", "elicitation_url_dialog", "agent_needs_input":
			return "Needs input"
		default:
			return ""
		}
	case "StopFailure":
		return "Error"
	case "SessionEnd":
		return "Done"
	default:
		return ""
	}
}

// BoundedNativeStatus makes runner-owned text safe for a one-line terminal
// projection and caps it by runes rather than bytes.
func BoundedNativeStatus(value string) string {
	value = nativeStatusText(value)
	runes := []rune(value)
	if len(runes) > MaxNativeStatusRunes {
		value = string(runes[:MaxNativeStatusRunes])
	}
	return value
}

func nativeStatusText(value string) string {
	value = ansi.Strip(value)
	value = strings.Map(func(character rune) rune {
		if unicode.IsControl(character) {
			return ' '
		}
		return character
	}, value)
	return strings.Join(strings.Fields(value), " ")
}

func tokenCount(value int64) string {
	switch {
	case value >= 1_000_000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(value)/1_000_000), ".0") + "m"
	case value >= 1_000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(value)/1_000), ".0") + "k"
	default:
		return fmt.Sprintf("%d", value)
	}
}

// shellQuote quotes one argv element for the shell Claude uses to execute hook
// commands. The callback itself never contains user content, but an installed
// application path may contain spaces or a single quote.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'"
}
