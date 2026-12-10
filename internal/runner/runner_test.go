package runner

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ez-gz/shepherd/internal/shepherd"
)

func TestCodexArgumentsUseOptionTerminator(t *testing.T) {
	adapter, err := AdapterFor(shepherd.BackendCodex)
	if err != nil {
		t.Fatal(err)
	}
	got := withoutInstrumentation(shepherd.BackendCodex, adapter.Arguments(Launch{Prompt: "--help", Title: "ignored", SessionID: "ignored"}))
	want := []string{"--", "--help"}
	if !slices.Equal(got, want) {
		t.Fatalf("Arguments() = %#v, want %#v", got, want)
	}
}

func TestClaudeArgumentsCarryStableSessionIdentity(t *testing.T) {
	adapter, err := AdapterFor(shepherd.BackendClaude)
	if err != nil {
		t.Fatal(err)
	}
	got := withoutInstrumentation(shepherd.BackendClaude, adapter.Arguments(Launch{
		Prompt: "task", Title: "title", SessionID: "018f0000-0000-4000-8000-000000000000",
	}))
	want := []string{
		"--session-id", "018f0000-0000-4000-8000-000000000000",
		"--name", "title", "--", "task",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Arguments() = %#v, want %#v", got, want)
	}
}

// A resumed launch must name the conversation being continued and must not also
// claim a new identity. Claude rejects --session-id together with --resume, and
// Codex takes the id as a positional after its subcommand, so this asserts the
// exact argv each runner accepts rather than a shape that merely looks right.
func TestResumeArgumentsNameTheConversationBeingContinued(t *testing.T) {
	launch := Launch{
		Prompt: "--keep going", Title: "title",
		SessionID: "018f0000-0000-4000-8000-000000000000",
		Resume:    "019e6d0c-14bd-7792-91d2-f684a8dc6e80",
	}
	tests := []struct {
		backend shepherd.Backend
		want    []string
	}{
		{
			backend: shepherd.BackendClaude,
			want: []string{
				"--resume", "019e6d0c-14bd-7792-91d2-f684a8dc6e80",
				"--name", "title", "--", "--keep going",
			},
		},
		{
			backend: shepherd.BackendCodex,
			want:    []string{"resume", "019e6d0c-14bd-7792-91d2-f684a8dc6e80", "--", "--keep going"},
		},
	}
	for _, test := range tests {
		t.Run(string(test.backend), func(t *testing.T) {
			adapter, err := AdapterFor(test.backend)
			if err != nil {
				t.Fatal(err)
			}
			if !adapter.SupportsResume() {
				t.Fatalf("%s reports it cannot resume", test.backend)
			}
			got := withoutInstrumentation(test.backend, adapter.Arguments(launch))
			if !slices.Equal(got, test.want) {
				t.Fatalf("Arguments() = %#v, want %#v", got, test.want)
			}
			if slices.Contains(got, "--session-id") {
				t.Fatal("a resumed launch also claimed a new session id")
			}
		})
	}
}

func TestEncodeRoundTrip(t *testing.T) {
	want := "quotes '$()` and 日本語\nsecond line"
	got, err := decode(Encode(want))
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("round trip = %q, want %q", got, want)
	}
}

func TestCommandEncodeRoundTrip(t *testing.T) {
	want := []string{"/a path/agent", "--flag", "", "$(touch nope)", "日本語"}
	encoded, err := EncodeCommand(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeCommand(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("round trip = %#v, want %#v", got, want)
	}
}

func TestResolveCommandPreservesConfiguredArguments(t *testing.T) {
	t.Setenv("PATH", "/bin:/usr/bin")
	got, err := ResolveCommand(shepherd.BackendClaude, []string{"/bin/sh", "--flag", "$(touch nope)"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/bin/sh", "--flag", "$(touch nope)"}
	if !slices.Equal(got, want) {
		t.Fatalf("ResolveCommand() = %#v, want %#v", got, want)
	}
}

func TestFirstExecutableFindsAbsoluteCandidateWithRestrictedPath(t *testing.T) {
	directory := t.TempDir()
	candidate := filepath.Join(directory, "Codex App", "codex")
	if err := os.MkdirAll(filepath.Dir(candidate), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(candidate, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "/usr/bin:/bin")
	got, err := firstExecutable([]string{filepath.Join(directory, "missing"), candidate})
	if err != nil {
		t.Fatal(err)
	}
	if got != candidate {
		t.Fatalf("firstExecutable() = %q, want %q", got, candidate)
	}
}

func TestResolveCommandMissingRunnerNamesBackend(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := ResolveCommand(shepherd.BackendClaude, []string{"definitely-not-a-runner"})
	if err == nil || !strings.Contains(err.Error(), "claude") || !strings.Contains(err.Error(), "definitely-not-a-runner") {
		t.Fatalf("ResolveCommand() error = %v", err)
	}
}

func TestExecEncodedCarriesConfiguredArgvWithoutShellEvaluation(t *testing.T) {
	directory := t.TempDir()
	target := filepath.Join(directory, "fake agent with spaces")
	result := filepath.Join(directory, "arguments.txt")
	marker := filepath.Join(directory, "shell-evaluated")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$@\" > \"$SHEPHERD_TEST_ARGUMENTS\"\n"
	if err := os.WriteFile(target, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	configured := []string{target, "--configured", "$(touch " + marker + ")"}
	encodedCommand, err := EncodeCommand(configured)
	if err != nil {
		t.Fatal(err)
	}
	prompt := "--leading prompt with `ticks` and 日本語"
	command := exec.Command(os.Args[0], "-test.run=^TestExecEncodedHelper$")
	command.Env = append(os.Environ(),
		"SHEPHERD_EXEC_HELPER=1",
		"SHEPHERD_TEST_ARGUMENTS="+result,
		"SHEPHERD_TEST_BACKEND=claude",
		"SHEPHERD_TEST_PROMPT="+Encode(prompt),
		"SHEPHERD_TEST_TITLE="+Encode("configured title"),
		"SHEPHERD_TEST_COMMAND="+encodedCommand,
		"SHEPHERD_SESSION_ID=018f0000-0000-4000-8000-000000000000",
	)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("helper: %v\n%s", err, output)
	}
	data, err := os.ReadFile(result)
	if err != nil {
		t.Fatal(err)
	}
	got := withoutInstrumentation(shepherd.BackendClaude, strings.Split(strings.TrimSuffix(string(data), "\n"), "\n"))
	want := []string{
		"--configured", "$(touch " + marker + ")",
		"--session-id", "018f0000-0000-4000-8000-000000000000",
		"--name", "configured title", "--", prompt,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("argv = %#v, want %#v", got, want)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("configured argument was evaluated by a shell: %v", err)
	}
}

// The resume target crosses a tmux argv boundary like the prompt does, so it
// gets the same proof: a value full of shell syntax must arrive at the runner
// byte-for-byte and must never be evaluated on the way.
func TestExecEncodedCarriesResumeTargetWithoutShellEvaluation(t *testing.T) {
	directory := t.TempDir()
	target := filepath.Join(directory, "fake agent")
	result := filepath.Join(directory, "arguments.txt")
	marker := filepath.Join(directory, "shell-evaluated")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$@\" > \"$SHEPHERD_TEST_ARGUMENTS\"\n"
	if err := os.WriteFile(target, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	encodedCommand, err := EncodeCommand([]string{target})
	if err != nil {
		t.Fatal(err)
	}
	resume := "$(touch " + marker + ")"
	command := exec.Command(os.Args[0], "-test.run=^TestExecEncodedHelper$")
	command.Env = append(os.Environ(),
		"SHEPHERD_EXEC_HELPER=1",
		"SHEPHERD_TEST_ARGUMENTS="+result,
		"SHEPHERD_TEST_BACKEND=claude",
		"SHEPHERD_TEST_PROMPT="+Encode("carry on"),
		"SHEPHERD_TEST_TITLE="+Encode("title"),
		"SHEPHERD_TEST_COMMAND="+encodedCommand,
		"SHEPHERD_TEST_RESUME="+Encode(resume),
		"SHEPHERD_SESSION_ID=018f0000-0000-4000-8000-000000000000",
	)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("helper: %v\n%s", err, output)
	}
	data, err := os.ReadFile(result)
	if err != nil {
		t.Fatal(err)
	}
	got := withoutInstrumentation(shepherd.BackendClaude, strings.Split(strings.TrimSuffix(string(data), "\n"), "\n"))
	want := []string{"--resume", resume, "--name", "title", "--", "carry on"}
	if !slices.Equal(got, want) {
		t.Fatalf("argv = %#v, want %#v", got, want)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("resume target was evaluated by a shell: %v", err)
	}
}

func TestModelFlagTableAndArguments(t *testing.T) {
	for backend, wantFlag := range map[shepherd.Backend]string{
		shepherd.BackendCodex:  "-m",
		shepherd.BackendClaude: "--model",
	} {
		flag, ok := ModelFlag(backend)
		if !ok || flag != wantFlag {
			t.Fatalf("ModelFlag(%q) = (%q, %v), want (%q, true)", backend, flag, ok, wantFlag)
		}
	}
	if _, ok := ModelFlag(shepherd.BackendNoAgent); ok {
		t.Fatal("ModelFlag(no-agent) unexpectedly returned a flag")
	}

	codex, err := AdapterFor(shepherd.BackendCodex)
	if err != nil {
		t.Fatal(err)
	}
	gotCodex := withoutInstrumentation(shepherd.BackendCodex, codex.Arguments(Launch{
		Prompt: "fix it", Model: "gpt-5.4",
	}))
	if want := []string{"-m", "gpt-5.4", "--", "fix it"}; !slices.Equal(gotCodex, want) {
		t.Fatalf("codex args = %#v, want %#v", gotCodex, want)
	}

	claude, err := AdapterFor(shepherd.BackendClaude)
	if err != nil {
		t.Fatal(err)
	}
	gotClaude := withoutInstrumentation(shepherd.BackendClaude, claude.Arguments(Launch{
		Prompt: "review", Title: "Sonnet", Model: "sonnet",
		SessionID: "018f0000-0000-4000-8000-000000000000",
	}))
	wantClaude := []string{
		"--model", "sonnet",
		"--session-id", "018f0000-0000-4000-8000-000000000000",
		"--name", "Sonnet", "--", "review",
	}
	if !slices.Equal(gotClaude, wantClaude) {
		t.Fatalf("claude args = %#v, want %#v", gotClaude, wantClaude)
	}
}

func TestInteractiveEnvironmentStripsNestingMarkersAndKeepsCredentials(t *testing.T) {
	input := []string{
		"PATH=/usr/bin",
		"NO_COLOR=1",
		"ANTHROPIC_API_KEY=secret",
		"CLAUDE_CODE_USE_BEDROCK=1",
		"CLAUDE_CODE_USE_VERTEX=1",
		"OPENAI_API_KEY=openai-secret",
		"SHEPHERD_SESSION_ID=018f0000-0000-4000-8000-000000000000",
	}
	for _, name := range NestingEnvVars {
		input = append(input, name+"=inherited")
	}
	got := interactiveEnvironment(input)
	for _, forbidden := range append([]string{"NO_COLOR"}, NestingEnvVars...) {
		for _, entry := range got {
			if strings.HasPrefix(entry, forbidden+"=") {
				t.Errorf("interactiveEnvironment retained %q", entry)
			}
		}
	}
	for _, keep := range []string{
		"PATH=/usr/bin",
		"ANTHROPIC_API_KEY=secret",
		"CLAUDE_CODE_USE_BEDROCK=1",
		"CLAUDE_CODE_USE_VERTEX=1",
		"OPENAI_API_KEY=openai-secret",
		"SHEPHERD_SESSION_ID=018f0000-0000-4000-8000-000000000000",
	} {
		if !slices.Contains(got, keep) {
			t.Errorf("interactiveEnvironment dropped %q", keep)
		}
	}
}

func TestExecEncodedHelper(t *testing.T) {
	if os.Getenv("SHEPHERD_EXEC_HELPER") != "1" {
		return
	}
	err := ExecEncoded(
		os.Getenv("SHEPHERD_TEST_BACKEND"),
		os.Getenv("SHEPHERD_TEST_PROMPT"),
		os.Getenv("SHEPHERD_TEST_TITLE"),
		os.Getenv("SHEPHERD_TEST_COMMAND"),
		os.Getenv("SHEPHERD_TEST_RESUME"),
		os.Getenv("SHEPHERD_TEST_FORK"),
		os.Getenv("SHEPHERD_TEST_MODEL"),
	)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(127)
	}
}

func withoutInstrumentation(backend shepherd.Backend, arguments []string) []string {
	result := append([]string(nil), arguments...)
	flag := "--settings"
	if backend == shepherd.BackendCodex {
		flag = "-c"
	}
	for index := 0; index+1 < len(result); index++ {
		if result[index] == flag {
			return append(result[:index], result[index+2:]...)
		}
	}
	return result
}
