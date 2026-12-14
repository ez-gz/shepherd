package supervisor

import (
	"strings"
	"testing"
	"time"

	"github.com/ez-gz/shepherd/internal/runner"
	"github.com/ez-gz/shepherd/internal/shepherd"
)

func TestParseSessionTreatsPaneModeAsCount(t *testing.T) {
	fields := []string{
		"shepherd-test", "%1", "018f0000-0000-4000-8000-000000000000", "%1",
		"", "codex", "1000", runner.Encode("task"), runner.Encode("/tmp/root"),
		"0", "", "", "1001", "/tmp/root", "codex", "0", "2", "1", runner.Encode("follow up"),
	}
	session, err := parseSession(fields)
	if err != nil {
		t.Fatal(err)
	}
	if !session.PaneInMode {
		t.Fatal("PaneInMode = false for mode count 2")
	}
	if !session.InputDisabled {
		t.Fatal("InputDisabled = false for pane_input_off 1")
	}
	if session.LastUserMessage != "follow up" {
		t.Fatalf("LastUserMessage = %q", session.LastUserMessage)
	}
}

func TestCleanCaptureRemovesTmuxDeadPaneFooter(t *testing.T) {
	input := "answer\n\nPane is dead (status 7, now)\n\n"
	if got := cleanCapture(input); got != "answer" {
		t.Fatalf("cleanCapture() = %q", got)
	}
}

func TestCleanCaptureRemovesStyledDeadPaneFooterAndBlankLines(t *testing.T) {
	input := "\x1b[31manswer\x1b[0m\n\x1b[0m   \x1b[39m\n\x1b[31mPane is dead (status 7, now)\x1b[0m\n\x1b[0m \n"
	if got := cleanCapture(input); got != "\x1b[31manswer\x1b[0m" {
		t.Fatalf("cleanCapture() = %q, want %q", got, "\x1b[31manswer\x1b[0m")
	}
}

func TestTitleForStripsTerminalControlSequences(t *testing.T) {
	got := titleFor("safe\x1b]52;c;c2VjcmV0\x07 task\x1b[31m red\x1b[0m", "abcdef")
	if strings.Contains(got, "\x1b") || strings.Contains(got, "c2VjcmV0") {
		t.Fatalf("title retained terminal control payload: %q", got)
	}
	if got != "safe task red" {
		t.Fatalf("title = %q", got)
	}
}

func TestRuntimeMetadataParsesExitTime(t *testing.T) {
	fields := []string{
		"shepherd-test", "%1", "018f0000-0000-4000-8000-000000000000", "%1",
		"", "claude", "1000", runner.Encode("task"), runner.Encode("/tmp/root"),
		"1", "7", "1042", "1042", "/tmp/root", "claude", "0", "0", "0", "",
	}
	session, err := parseSession(fields)
	if err != nil {
		t.Fatal(err)
	}
	if got := session.Runtime(time.Unix(2000, 0)); got != 42*time.Second {
		t.Fatalf("Runtime() = %s, want 42s", got)
	}
	if session.ExitCode == nil || *session.ExitCode != 7 || !strings.Contains(string(session.Status), "failed") {
		t.Fatalf("unexpected failed session: %#v", session)
	}
}

func TestParseSessionDistinguishesUnknownAndKnownExitCodes(t *testing.T) {
	tests := []struct {
		name       string
		dead       string
		rawCode    string
		wantStatus shepherd.Status
		wantCode   *int
	}{
		{name: "live", dead: "0", rawCode: "", wantStatus: shepherd.StatusLive},
		{name: "live ignores stale code", dead: "0", rawCode: "7", wantStatus: shepherd.StatusLive},
		{name: "dead unknown", dead: "1", rawCode: "", wantStatus: shepherd.StatusExited},
		{name: "dead success", dead: "1", rawCode: "0", wantStatus: shepherd.StatusExited, wantCode: exitCodePointer(0)},
		{name: "dead failure", dead: "1", rawCode: "7", wantStatus: shepherd.StatusFailed, wantCode: exitCodePointer(7)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fields := []string{
				"shepherd-test", "%1", "018f0000-0000-4000-8000-000000000000", "%1",
				"", "codex", "1000", runner.Encode("task"), runner.Encode("/tmp/root"),
				test.dead, test.rawCode, "1042", "1042", "/tmp/root", "codex", "0", "0", "0", "",
			}
			session, err := parseSession(fields)
			if err != nil {
				t.Fatal(err)
			}
			if session.Status != test.wantStatus {
				t.Fatalf("Status = %q, want %q", session.Status, test.wantStatus)
			}
			switch {
			case test.wantCode == nil && session.ExitCode != nil:
				t.Fatalf("ExitCode = %d, want unknown", *session.ExitCode)
			case test.wantCode != nil && session.ExitCode == nil:
				t.Fatalf("ExitCode = unknown, want %d", *test.wantCode)
			case test.wantCode != nil && *session.ExitCode != *test.wantCode:
				t.Fatalf("ExitCode = %d, want %d", *session.ExitCode, *test.wantCode)
			}
		})
	}
}

func TestParseSessionRejectsMalformedNonemptyExitCode(t *testing.T) {
	fields := []string{
		"shepherd-test", "%1", "018f0000-0000-4000-8000-000000000000", "%1",
		"", "codex", "1000", runner.Encode("task"), runner.Encode("/tmp/root"),
		"1", "not-a-number", "1042", "1042", "/tmp/root", "codex", "0", "0", "0", "",
	}
	if _, err := parseSession(fields); err == nil {
		t.Fatal("parseSession accepted a malformed nonempty pane_dead_status")
	}
}

func TestDegradedSessionPreservesSafeRuntimeIdentityAndLifecycle(t *testing.T) {
	fields := []string{
		"shepherd-test", "%1", "018f0000-0000-4000-8000-000000000000", "%1",
		"", "codex", "not-a-time", runner.Encode("task"), runner.Encode("/tmp/root"),
		"1", "not-a-code", "1042", "1042", "/tmp/root", "codex", "2", "1", "0", "",
	}
	_, cause := parseSession(fields)
	if cause == nil {
		t.Fatal("fixture unexpectedly parsed")
	}
	session := degradedSession(fields, cause)
	if !session.Degraded() || session.ID != fields[2] || session.Name != fields[0] || session.PaneID != fields[1] {
		t.Fatalf("degraded identity = %#v", session)
	}
	if session.Status != shepherd.StatusExited || session.AttachedClients != 2 || !session.PaneInMode {
		t.Fatalf("degraded lifecycle = %#v", session)
	}
	if session.ExitCode != nil {
		t.Fatalf("degraded observation guessed an exit code: %v", *session.ExitCode)
	}
}

func TestProjectPaneKeepsCanonicalMarkerWithMissingSessionID(t *testing.T) {
	fields := []string{
		"damaged-runtime", "%1", "", "%1", "1", "codex", "1000",
		runner.Encode("task"), runner.Encode("/tmp/root"), "0", "", "", "1001",
		"/tmp/root", "codex", "0", "0", "0", "",
	}
	session, marked := projectPane(fields)
	if !marked || !session.Degraded() || session.ID != "damaged-runtime" || session.Name != "damaged-runtime" {
		t.Fatalf("missing-id marker projection = (%#v, %v)", session, marked)
	}
	fields[3], fields[4] = "%99", ""
	if _, marked := projectPane(fields); marked {
		t.Fatal("unmarked pane was projected")
	}
}

func TestObservationErrorIsSingleLineSanitizedAndBounded(t *testing.T) {
	got := boundedObservationError("bad\n\x1b]52;c;c2VjcmV0\x07 " + strings.Repeat("界", 300))
	if strings.Contains(got, "\n") || strings.Contains(got, "\x1b") || strings.Contains(got, "c2VjcmV0") {
		t.Fatalf("observation error retained unsafe content: %q", got)
	}
	if len([]rune(got)) != 240 {
		t.Fatalf("observation error has %d runes, want 240", len([]rune(got)))
	}
}

func TestInteractivePayloadLimitPrecedesTmuxIO(t *testing.T) {
	tooLarge := strings.Repeat("x", shepherd.MaxInteractivePayloadBytes+1)
	manager := &Tmux{}
	if _, err := manager.Start(t.Context(), shepherd.StartRequest{
		ID: "018f0000-0000-4000-8000-000000000000", Backend: shepherd.BackendCodex,
		Prompt: tooLarge, Root: "/tmp",
	}); err == nil || !strings.Contains(err.Error(), "maximum") {
		t.Fatalf("oversized start error = %v", err)
	}
	if err := manager.Send(t.Context(), shepherd.Session{ID: "018f0000-0000-4000-8000-000000000000"}, tooLarge); err == nil || !strings.Contains(err.Error(), "maximum") {
		t.Fatalf("oversized send error = %v", err)
	}
	if err := manager.SendNoEnter(t.Context(), shepherd.Session{ID: "018f0000-0000-4000-8000-000000000000"}, tooLarge); err == nil || !strings.Contains(err.Error(), "maximum") {
		t.Fatalf("oversized send --no-enter error = %v", err)
	}
	if err := manager.SendKeys(t.Context(), shepherd.Session{ID: "018f0000-0000-4000-8000-000000000000"}, []string{"not-a-key"}, 0); err == nil || !strings.Contains(err.Error(), "unknown key") {
		t.Fatalf("invalid keys error = %v", err)
	}
}

func TestSafeEnvironmentNameExcludesRunnerNestingMarkers(t *testing.T) {
	for _, name := range runner.NestingEnvVars {
		if safeEnvironmentName(name) {
			t.Errorf("safeEnvironmentName(%q) = true, want false", name)
		}
	}
	for _, keep := range []string{"ANTHROPIC_API_KEY", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "OPENAI_API_KEY"} {
		if !safeEnvironmentName(keep) {
			t.Errorf("safeEnvironmentName(%q) = false, want true", keep)
		}
	}
}

func exitCodePointer(code int) *int { return &code }

func TestParseSessionIgnoresMalformedOptionalUserMessage(t *testing.T) {
	fields := []string{
		"shepherd-test", "%1", "018f0000-0000-4000-8000-000000000000", "%1",
		"", "codex", "1000", runner.Encode("task"), runner.Encode("/tmp/root"),
		"0", "", "", "1001", "/tmp/root", "codex", "0", "0", "0", "%%%",
	}
	session, err := parseSession(fields)
	if err != nil {
		t.Fatal(err)
	}
	if session.LastUserMessage != "" || session.Prompt != "task" {
		t.Fatalf("malformed optional metadata changed session: %#v", session)
	}
}

func TestNativeStatusProjectionAcceptsOnlyTheRunnerOwnedTransport(t *testing.T) {
	base := []string{
		"shepherd-test", "%1", "018f0000-0000-4000-8000-000000000000", "%1",
		"", "claude", "1000", runner.Encode("task"), runner.Encode("/tmp/root"),
		"0", "", "", "1001", "/tmp/root", "claude", "0", "0", "0", "",
	}
	claudeFields := append(append([]string(nil), base...),
		runner.Encode("Working"), runner.Encode("Opus · high · 18% ctx"), "", "forged title")
	claude, err := parseSession(claudeFields)
	if err != nil {
		t.Fatal(err)
	}
	if claude.NativeStatus != "Working · Opus · high · 18% ctx" {
		t.Fatalf("claude native status = %q", claude.NativeStatus)
	}

	codexFields := append([]string(nil), base...)
	codexFields[5], codexFields[14] = "codex", "codex"
	codexFields = append(codexFields, "", "", "", "Working · gpt-5.6-codex")
	unmarked, err := parseSession(codexFields)
	if err != nil {
		t.Fatal(err)
	}
	if unmarked.NativeStatus != "" {
		t.Fatalf("unmarked Codex title was trusted: %q", unmarked.NativeStatus)
	}
	codexFields[21] = "1"
	marked, err := parseSession(codexFields)
	if err != nil {
		t.Fatal(err)
	}
	if marked.NativeStatus != "Working · gpt-5.6-codex" {
		t.Fatalf("marked Codex title = %q", marked.NativeStatus)
	}
}

func TestNativeStatusProjectionIsBoundedAtTheReadBoundary(t *testing.T) {
	got := parseNativeStatus(shepherd.BackendCodex, "", "", "1", "working\n"+strings.Repeat("界", 300))
	if strings.Contains(got, "\n") || len([]rune(got)) != runner.MaxNativeStatusRunes {
		t.Fatalf("native status = %q (%d runes)", got, len([]rune(got)))
	}
	if got := parseNativeStatus(shepherd.BackendNoAgent, runner.Encode("forged"), "", "1", "forged"); got != "" {
		t.Fatalf("no-agent accepted native status %q", got)
	}
}

func TestNativeStatusPaneIDValidationIsStrict(t *testing.T) {
	for _, value := range []string{"%1", "%987654"} {
		if !validPaneID(value) {
			t.Fatalf("valid pane id %q was rejected", value)
		}
	}
	for _, value := range []string{"", "1", "%", "%1;kill-server", "%１２"} {
		if validPaneID(value) {
			t.Fatalf("invalid pane id %q was accepted", value)
		}
	}
}

func TestFindTmuxKeyBindingHandlesVersionDependentPadding(t *testing.T) {
	output := strings.Join([]string{
		"bind-key -T root MouseDown1Pane select-pane -t =",
		"bind-key  -T root MouseDrag1Pane            copy-mode -M",
		"bind-key -T root F12 display-message MouseDrag1Pane",
	}, "\n")
	binding, ok := findTmuxKeyBinding(output, "root", "MouseDrag1Pane")
	if !ok || binding != "bind-key  -T root MouseDrag1Pane            copy-mode -M" {
		t.Fatalf("binding = %q, found=%t", binding, ok)
	}
	if binding, ok := findTmuxKeyBinding(output, "copy-mode", "MouseDrag1Pane"); ok || binding != "" {
		t.Fatalf("wrong table binding = %q, found=%t", binding, ok)
	}
}

func TestUserMessagePreviewIsBoundedAndSafe(t *testing.T) {
	input := "  first\nsecond\t\x1b]52;c;c2VjcmV0\x07 " + strings.Repeat("界", 300)
	got := userMessagePreview(input)
	if strings.Contains(got, "\n") || strings.Contains(got, "\x1b") || strings.Contains(got, "c2VjcmV0") {
		t.Fatalf("preview retained unsafe content: %q", got)
	}
	if len([]rune(got)) != 280 {
		t.Fatalf("preview has %d runes, want 280", len([]rune(got)))
	}
}

func TestValidSessionIDIsStrict(t *testing.T) {
	if !validSessionID("018f0000-0000-4000-8000-000000000000") {
		t.Fatal("valid UUID was rejected")
	}
	for _, value := range []string{"", "short", "018F0000-0000-4000-8000-000000000000", "018f0000;kill-server-4000-8000-000000000000"} {
		if validSessionID(value) {
			t.Fatalf("invalid id %q was accepted", value)
		}
	}
}

func TestParsePaneFieldsPreservesControlCharactersAndNewlines(t *testing.T) {
	const (
		fieldMarker  = "__shepherd_field_testnonce__"
		recordMarker = "__shepherd_record_testnonce__"
	)
	want := [][]string{
		{"shepherd-one", "%1", "/tmp/control\x1fchar\nand newline"},
		{"shepherd-two", "%2", "plain"},
	}
	output := strings.Join(want[0], fieldMarker) + recordMarker + "\n" +
		strings.Join(want[1], fieldMarker) + recordMarker + "\n"
	got, err := parsePaneFields([]byte(output), fieldMarker, recordMarker, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("parsePaneFields() returned %d rows, want %d", len(got), len(want))
	}
	for row := range want {
		for field := range want[row] {
			if got[row][field] != want[row][field] {
				t.Fatalf("row %d field %d = %q, want %q", row, field, got[row][field], want[row][field])
			}
		}
	}
}

func TestParsePaneFieldsRejectsSentinelCollision(t *testing.T) {
	const (
		fieldMarker  = "__shepherd_field_testnonce__"
		recordMarker = "__shepherd_record_testnonce__"
	)
	output := "shepherd-one" + fieldMarker + "value " + recordMarker + " collision" + recordMarker + "\n"
	if _, err := parsePaneFields([]byte(output), fieldMarker, recordMarker, 2); err == nil {
		t.Fatal("parsePaneFields() accepted a record sentinel collision")
	}
}

func TestEnvironmentNamesExcludeNestedTmux(t *testing.T) {
	t.Setenv("TMUX", "/tmp/socket")
	t.Setenv("SHEPHERD_TEST_TOKEN", "secret")
	names := currentEnvironmentNames("STALE_TOKEN=old\n-REMOVED_TOKEN\nTERM=screen\n")
	joined := " " + strings.Join(names, " ") + " "
	if strings.Contains(joined, " TMUX ") {
		t.Fatal("update-environment includes TMUX")
	}
	if !strings.Contains(joined, " SHEPHERD_TEST_TOKEN ") {
		t.Fatal("update-environment omitted a current safe variable name")
	}
	if !strings.Contains(joined, " STALE_TOKEN ") || !strings.Contains(joined, " REMOVED_TOKEN ") {
		t.Fatal("update-environment omitted names retained by the server")
	}
	if strings.Contains(joined, " TERM ") {
		t.Fatal("update-environment includes TERM")
	}
}

func TestAttachEnvironmentAllowsNestingAndRepairsDumbTerm(t *testing.T) {
	got := withoutNestedTmux([]string{
		"PATH=/bin", "TMUX=/tmp/socket", "TMUX_PANE=%1", "TERM=dumb",
	})
	joined := " " + strings.Join(got, " ") + " "
	if strings.Contains(joined, " TMUX=") || strings.Contains(joined, " TMUX_PANE=") {
		t.Fatalf("nested tmux variables retained: %#v", got)
	}
	if !strings.Contains(joined, " TERM=xterm-256color ") {
		t.Fatalf("TERM fallback missing: %#v", got)
	}
}
