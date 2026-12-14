package runner

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/ez-gz/shepherd/internal/shepherd"
)

func TestRunnerLaunchesInstallSessionLocalNativeStatus(t *testing.T) {
	codex, _ := AdapterFor(shepherd.BackendCodex)
	codexArgs := codex.Arguments(Launch{Prompt: "task"})
	if len(codexArgs) < 2 || codexArgs[0] != "-c" || codexArgs[1] != CodexTerminalTitleOverride {
		t.Fatalf("codex instrumentation = %#v", codexArgs)
	}
	if strings.Contains(strings.Join(codexArgs, " "), "notify") {
		t.Fatalf("codex instrumentation replaced the user's notify callback: %#v", codexArgs)
	}

	claude, _ := AdapterFor(shepherd.BackendClaude)
	claudeArgs := claude.Arguments(Launch{Prompt: "task", Callback: "/Applications/Shepherd App/shepherd"})
	if len(claudeArgs) < 2 || claudeArgs[0] != "--settings" {
		t.Fatalf("claude instrumentation = %#v", claudeArgs)
	}
	var settings struct {
		StatusLine map[string]any              `json:"statusLine"`
		Hooks      map[string][]map[string]any `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(claudeArgs[1]), &settings); err != nil {
		t.Fatal(err)
	}
	if command, _ := settings.StatusLine["command"].(string); !strings.Contains(command, "__statusline claude") ||
		!strings.Contains(command, "Shepherd App") {
		t.Fatalf("statusLine command = %q", command)
	}
	for _, event := range []string{
		"SessionStart", "UserPromptSubmit", "PostToolUse", "PermissionRequest", "Notification",
		"Elicitation", "ElicitationResult", "Stop", "StopFailure", "SessionEnd",
	} {
		if len(settings.Hooks[event]) != 1 {
			t.Fatalf("hook %s = %#v", event, settings.Hooks[event])
		}
	}
}

func TestClaudeStatusPublishesMetricsAndLifecycleSeparately(t *testing.T) {
	metrics, err := ReadClaudeStatus(strings.NewReader(`{
		"model":{"display_name":"Opus"},"effort":{"level":"high"},
		"context_window":{"used_percentage":18.4,"total_input_tokens":15000,"total_output_tokens":1700},
		"cost":{"total_cost_usd":0.01234}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if metrics.State != "" || metrics.Metrics != "Opus · high · 18% ctx · 16.7k tok · $0.0123" || metrics.Display != metrics.Metrics {
		t.Fatalf("metrics update = %#v", metrics)
	}

	for event, want := range map[string]string{
		"SessionStart": "Ready", "UserPromptSubmit": "Working", "PostToolUse": "Working",
		"PermissionRequest": "Needs input", "Elicitation": "Needs input", "ElicitationResult": "Working",
		"StopFailure": "Error", "SessionEnd": "Done", "Stop": "Ready",
	} {
		update, err := ReadClaudeStatus(strings.NewReader(`{"hook_event_name":"` + event + `"}`))
		if err != nil {
			t.Fatal(err)
		}
		if update.State != want || update.Metrics != "" || update.Display != "" {
			t.Fatalf("%s update = %#v, want state %q", event, update, want)
		}
	}
	needsInput, err := ReadClaudeStatus(strings.NewReader(`{"hook_event_name":"Notification","notification_type":"permission_prompt"}`))
	if err != nil || needsInput.State != "Needs input" {
		t.Fatalf("permission notification = %#v, err = %v", needsInput, err)
	}
	completed, err := ReadClaudeStatus(strings.NewReader(`{"hook_event_name":"Notification","notification_type":"agent_completed"}`))
	if err != nil || completed.State != "" {
		t.Fatalf("non-input notification = %#v, err = %v", completed, err)
	}
}

func TestNativeStatusIsSingleLineAndRuneBounded(t *testing.T) {
	got := BoundedNativeStatus("\x1b[31mWorking\x1b[0m\n" + strings.Repeat("界", 300))
	if strings.Contains(got, "\x1b") || strings.Contains(got, "\n") {
		t.Fatalf("status retained terminal controls: %q", got)
	}
	if len([]rune(got)) != MaxNativeStatusRunes {
		t.Fatalf("status has %d runes, want %d", len([]rune(got)), MaxNativeStatusRunes)
	}
}

func TestParseNativeStatusRoundTripsClaudeAndCodexOutputs(t *testing.T) {
	// Round-trip directly against ReadClaudeStatus output joined the same way
	// supervisor/tmux.go composes state + metrics.
	metricsUpdate, err := ReadClaudeStatus(strings.NewReader(`{
		"model":{"display_name":"Opus 5.5"},"effort":{"level":"medium"},
		"context_window":{"used_percentage":10.2,"total_input_tokens":15000,"total_output_tokens":1700},
		"cost":{"total_cost_usd":0.01234}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	stateUpdate, err := ReadClaudeStatus(strings.NewReader(`{"hook_event_name":"PermissionRequest"}`))
	if err != nil {
		t.Fatal(err)
	}
	combinedClaude := stateUpdate.State + " · " + metricsUpdate.Metrics
	if got, want := ParseNativeStatus(shepherd.BackendClaude, combinedClaude), (NativeFields{
		State: "Needs input", Model: "Opus 5.5", Effort: "medium", Context: "10% ctx",
	}); got != want {
		t.Fatalf("ParseNativeStatus(claude, %q) = %+v, want %+v", combinedClaude, got, want)
	}

	// Metrics-only Claude update (before any hook event) still extracts model/effort/ctx.
	if got, want := ParseNativeStatus(shepherd.BackendClaude, metricsUpdate.Metrics), (NativeFields{
		Model: "Opus 5.5", Effort: "medium", Context: "10% ctx",
	}); got != want {
		t.Fatalf("ParseNativeStatus(claude metrics-only) = %+v, want %+v", got, want)
	}

	// Real Codex pane-title samples from shepherd list --json (CodexTerminalTitleOverride),
	// real Claude samples, state mappings, unrecognized segments, and unparseable fallbacks.
	for _, tc := range []struct {
		name    string
		backend shepherd.Backend
		input   string
		want    NativeFields
	}{
		{
			name:    "codex ready terra high",
			backend: shepherd.BackendCodex,
			input:   "Ready | GPT-6.1 Terra high | Context 23% used | 135K used",
			want:    NativeFields{State: "Ready", Model: "GPT-6.1 Terra", Effort: "high", Context: "23% ctx"},
		},
		{
			name:    "codex ready terra xhigh",
			backend: shepherd.BackendCodex,
			input:   "Ready | GPT-6.1 Terra xhigh | Context 50% used | 374K used",
			want:    NativeFields{State: "Ready", Model: "GPT-6.1 Terra", Effort: "xhigh", Context: "50% ctx"},
		},
		{
			name:    "codex ready luna medium",
			backend: shepherd.BackendCodex,
			input:   "Ready | GPT-6-Luna medium | Context 36% used | 193K used",
			want:    NativeFields{State: "Ready", Model: "GPT-6-Luna", Effort: "medium", Context: "36% ctx"},
		},
		{
			name:    "codex working state",
			backend: shepherd.BackendCodex,
			input:   "Working | GPT-6.1 Terra low | Context 12% used | 40K used",
			want:    NativeFields{State: "Working", Model: "GPT-6.1 Terra", Effort: "low", Context: "12% ctx"},
		},
		{
			name:    "codex running state",
			backend: shepherd.BackendCodex,
			input:   "Running | GPT-6.1 Terra none | Context 5% used | 12K used",
			want:    NativeFields{State: "Working", Model: "GPT-6.1 Terra", Effort: "none", Context: "5% ctx"},
		},
		{
			name:    "codex thinking state",
			backend: shepherd.BackendCodex,
			input:   "Thinking | GPT-6.1 Terra max | Context 80% used | 1.2M used",
			want:    NativeFields{State: "Working", Model: "GPT-6.1 Terra", Effort: "max", Context: "80% ctx"},
		},
		{
			name:    "codex needs input state",
			backend: shepherd.BackendCodex,
			input:   "Needs input | GPT-6.1 Terra high | Context 40% used | 100K used",
			want:    NativeFields{State: "Needs input", Model: "GPT-6.1 Terra", Effort: "high", Context: "40% ctx"},
		},
		{
			name:    "codex waiting state",
			backend: shepherd.BackendCodex,
			input:   "Waiting | GPT-6.1 Terra high | Context 40% used | 100K used",
			want:    NativeFields{State: "Needs input", Model: "GPT-6.1 Terra", Effort: "high", Context: "40% ctx"},
		},
		{
			name:    "codex approval state",
			backend: shepherd.BackendCodex,
			input:   "Approval | GPT-6.1 Terra | Context 40% used | 100K used",
			want:    NativeFields{State: "Needs input", Model: "GPT-6.1 Terra", Context: "40% ctx"},
		},
		{
			name:    "codex unrecognized run-state leaves state empty",
			backend: shepherd.BackendCodex,
			input:   "Compacting | GPT-6.1 Terra high | Context 90% used | 500K used",
			want:    NativeFields{Model: "GPT-6.1 Terra", Effort: "high", Context: "90% ctx"},
		},
		{
			name:    "codex unrecognized trailing segments dropped",
			backend: shepherd.BackendCodex,
			input:   "Ready | GPT-6.1 Terra high | Context 23% used | 135K used | extra noise",
			want:    NativeFields{State: "Ready", Model: "GPT-6.1 Terra", Effort: "high", Context: "23% ctx"},
		},
		{
			name:    "codex unparseable raw string returns empty",
			backend: shepherd.BackendCodex,
			input:   "unrecognized pane title without separators",
			want:    NativeFields{},
		},
		{
			name:    "codex unparseable pipe string returns empty",
			backend: shepherd.BackendCodex,
			input:   "foo | bar | baz",
			want:    NativeFields{},
		},
		{
			name:    "codex wrong separator returns empty",
			backend: shepherd.BackendCodex,
			input:   "Working · gpt-5.6-codex · 42% ctx",
			want:    NativeFields{},
		},
		{
			name:    "claude real working sample",
			backend: shepherd.BackendClaude,
			input:   "Working · Opus 5.5 · medium · 45% ctx · 158.2k tok · $10.9490",
			want:    NativeFields{State: "Working", Model: "Opus 5.5", Effort: "medium", Context: "45% ctx"},
		},
		{
			name:    "claude real needs input sample",
			backend: shepherd.BackendClaude,
			input:   "Needs input · Sonnet 5.5 · xhigh · 31% ctx · 109.8k tok · $11.8608",
			want:    NativeFields{State: "Needs input", Model: "Sonnet 5.5", Effort: "xhigh", Context: "31% ctx"},
		},
		{
			name:    "claude state only",
			backend: shepherd.BackendClaude,
			input:   "Ready",
			want:    NativeFields{State: "Ready"},
		},
		{
			name:    "claude unrecognized trailing segments dropped",
			backend: shepherd.BackendClaude,
			input:   "Working · Sonnet · 25% ctx · extra noise · more noise",
			want:    NativeFields{State: "Working", Model: "Sonnet", Context: "25% ctx"},
		},
		{
			name:    "claude unparseable raw string returns empty",
			backend: shepherd.BackendClaude,
			input:   "unrecognized raw status string",
			want:    NativeFields{},
		},
		{
			name:    "no-agent always empty",
			backend: shepherd.BackendNoAgent,
			input:   "Ready | GPT-6.1 Terra high | Context 23% used | 135K used",
			want:    NativeFields{},
		},
		{
			name:    "empty string",
			backend: shepherd.BackendCodex,
			input:   "",
			want:    NativeFields{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ParseNativeStatus(tc.backend, tc.input); got != tc.want {
				t.Errorf("ParseNativeStatus(%s, %q) = %+v, want %+v", tc.backend, tc.input, got, tc.want)
			}
		})
	}
}

func TestInteractiveEnvironmentRemovesOnlyNoColor(t *testing.T) {
	input := []string{"NO_COLOR=1", "OPENAI_API_KEY=secret", "MY_NO_COLOR=keep", "NO_COLORISH=keep"}
	got := interactiveEnvironment(input)
	if slices.Contains(got, "NO_COLOR=1") {
		t.Fatalf("NO_COLOR survived: %#v", got)
	}
	for _, want := range input[1:] {
		if !slices.Contains(got, want) {
			t.Fatalf("interactive environment lost %q: %#v", want, got)
		}
	}
}

func TestForkArgumentsAreExplicit(t *testing.T) {
	launch := Launch{Prompt: "branch here", Resume: "019e6d0c-14bd-7792-91d2-f684a8dc6e80", Fork: true}
	for backend, want := range map[shepherd.Backend][]string{
		shepherd.BackendCodex:  {"fork", launch.Resume, "--", launch.Prompt},
		shepherd.BackendClaude: {"--resume", launch.Resume, "--fork-session", "--name", "", "--", launch.Prompt},
	} {
		adapter, _ := AdapterFor(backend)
		got := withoutInstrumentation(backend, adapter.Arguments(launch))
		if !slices.Equal(got, want) {
			t.Fatalf("%s fork argv = %#v, want %#v", backend, got, want)
		}
	}
}
