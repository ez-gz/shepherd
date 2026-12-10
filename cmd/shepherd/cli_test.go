package main

// These tests drive the command handlers directly, which the end-to-end suite
// in e2e_test.go cannot do: it builds the binary and runs it, so it needs tmux,
// a real home directory, and a process per assertion. Both layers earn their
// place. The end-to-end suite proves the thing that ships works; these prove
// the argument handling, the refusal wording and the shape of --json, on every
// verb, without a tmux server anywhere in sight.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ez-gz/shepherd/internal/config"
	"github.com/ez-gz/shepherd/internal/control"
	"github.com/ez-gz/shepherd/internal/control/controltest"
	"github.com/ez-gz/shepherd/internal/format"
	"github.com/ez-gz/shepherd/internal/shepherd"
	"github.com/ez-gz/shepherd/internal/transcript"
	"github.com/ez-gz/shepherd/internal/workstream"
)

const (
	testSessionID    = "018f0000-0000-4000-8000-0000000000a1"
	testWorkstreamID = "018f0000-0000-4000-8000-0000000000b2"
)

// harness runs a verb in-process and records everything it did to the world
// outside itself.
type harness struct {
	out   bytes.Buffer
	errOu bytes.Buffer
	// dials counts how many times the verb reached for a controller. A verb
	// that refuses its arguments must never reach for one.
	dials   int
	service *controltest.Stub
	app     *app
	// claudeProjects is the fixture directory the history verb reads.
	claudeProjects string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{service: populatedService(), claudeProjects: t.TempDir()}
	h.app = &app{
		out:      &h.out,
		err:      &h.errOu,
		settings: func() (config.Store, config.Config, error) { return config.Store{}, config.Default(), nil },
		workdir:  func() string { return t.TempDir() },
		dial: func(string) (control.Service, error) {
			h.dials++
			return h.service, nil
		},
		// Pointed at a temporary directory so a developer's own transcripts are
		// never what a test read.
		transcripts: transcript.Reader{ClaudeProjects: h.claudeProjects},
	}
	return h
}

// writeTranscript files a Claude-shaped transcript for the harness session.
func (h *harness) writeTranscript(t *testing.T, lines ...string) {
	t.Helper()
	h.writeTranscriptFor(t, testSessionID, lines...)
}

// writeTranscriptFor files one under a chosen id. Claude names the file for the
// conversation, which is not the durable session id once a session is resumed.
func (h *harness) writeTranscriptFor(t *testing.T, id string, lines ...string) {
	t.Helper()
	directory := filepath.Join(h.claudeProjects, "-tmp-project")
	if err := os.MkdirAll(directory, 0o755); err != nil {
		t.Fatalf("create project directory: %v", err)
	}
	body := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(directory, id+".jsonl"), []byte(body), 0o600); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
}

// populatedService answers with one workstream and one session, which is enough
// for every verb to find what it was asked about.
func populatedService() *controltest.Stub {
	created := time.Now().Add(-90 * time.Minute)
	session := control.Session{
		ID: testSessionID, Backend: shepherd.BackendClaude, Prompt: "ship the parser",
		Root: "/tmp/project", CreatedAt: created, WorkstreamID: testWorkstreamID,
		Status: control.StatusLive, Durable: true,
	}
	item := workstream.Workstream{
		ID: testWorkstreamID, Name: "Parser", ArtifactDir: "/tmp/artifacts/parser",
		Roots: []string{"/tmp/project"}, Revision: 3,
	}
	return &controltest.Stub{
		SnapshotFunc: func(context.Context) (control.Snapshot, error) {
			return control.Snapshot{
				Revision: 7, Workstreams: []workstream.Workstream{item},
				Sessions: []control.Session{session}, StatePath: "/tmp/state.json",
			}, nil
		},
		FindFunc: func(context.Context, string) (control.Session, error) { return session, nil },
		CreateWorkstreamFunc: func(context.Context, string, string, []string) (workstream.Workstream, error) {
			return item, nil
		},
		CaptureFunc: func(context.Context, string, int) (string, error) { return "frame contents", nil },
	}
}

// A verb that refuses its arguments must fail on the arguments, not on the
// environment. Before the handlers took a dialer, several of them built a
// controller — and therefore required a working tmux — before deciding whether
// the command made sense at all. That turned "you forgot --yes" into "tmux is
// required" on any machine where tmux was missing or the server was wedged.
func TestRefusalsNeverReachForAController(t *testing.T) {
	for _, testCase := range []struct {
		name string
		args []string
		want string
	}{
		{"list rejects a positional", []string{"list", "stray"}, "usage: shepherd list"},
		{"spawn requires a task", []string{"spawn"}, "usage: shepherd spawn"},
		{"spawn rejects empty model", []string{"spawn", "-r", "claude", "--model", "", "task"}, "model cannot be empty"},
		{"spawn rejects dash-leading model", []string{"spawn", "-r", "claude", "--model", "-bad", "task"}, "cannot start with '-'"},
		{"spawn rejects whitespace in model", []string{"spawn", "-r", "codex", "--model", "gpt 5", "task"}, "whitespace"},
		{"spawn rejects model on no-agent", []string{"spawn", "-r", "no-agent", "--model", "sonnet", "shell"}, "no-agent"},
		{"spawn rejects empty title", []string{"spawn", "-r", "claude", "--title", "   ", "task"}, "title cannot be empty"},
		{"send requires a message", []string{"send", testSessionID}, "usage: shepherd send"},
		{"keys requires at least one key", []string{"keys", testSessionID}, "usage: shepherd keys"},
		{"keys rejects unknown multi-char token", []string{"keys", testSessionID, "hello"}, "send --no-enter"},
		{"keys rejects negative delay", []string{"keys", "--delay", "-10", testSessionID, "Enter"}, "delay must be between"},
		{"attach takes exactly one session", []string{"attach"}, "usage: shepherd attach"},
		{"stop takes exactly one session", []string{"stop", "a", "b"}, "usage: shepherd stop"},
		{"peek takes exactly one session", []string{"peek"}, "usage: shepherd peek"},
		{"history takes exactly one session", []string{"history"}, "usage: shepherd history"},
		{"resume requires a message", []string{"resume", testSessionID}, "usage: shepherd resume"},
		{"fork requires a message", []string{"fork", testSessionID}, "usage: shepherd fork"},
		{"conversation takes exactly one session", []string{"conversation"}, "usage: shepherd conversation"},
		{"history refuses a negative count", []string{"history", testSessionID, "--last", "-1"}, "cannot be negative"},
		{"delete demands confirmation", []string{"delete", testSessionID}, "pass --yes to confirm"},
		{"archive demands confirmation", []string{"ws", "archive", "Parser"}, "pass --yes to confirm"},
		{"title refuses an empty title", []string{"title", testSessionID}, "usage: shepherd title"},
		{"title refuses two intents at once", []string{"title", testSessionID, "--clear", "new"}, "not both"},
		{"move demands a destination", []string{"move", testSessionID}, "usage: shepherd move"},
		{"move refuses two destinations", []string{"move", testSessionID, "-w", "Parser", "--ungrouped"}, "usage: shepherd move"},
		{"reorder requires a direction", []string{"reorder", testSessionID}, "--up|--down"},
		{"reorder refuses both directions", []string{"reorder", testSessionID, "--up", "--down"}, "--up|--down"},
		{"ws create requires a name", []string{"ws", "create"}, "usage: shepherd ws create"},
		{"ws rename requires a new name", []string{"ws", "rename", "Parser"}, "usage: shepherd ws rename"},
		{"ws reorder requires a direction", []string{"ws", "reorder", "Parser"}, "--up|--down"},
		{"ws reorder refuses both directions", []string{"ws", "reorder", "Parser", "--up", "--down"}, "--up|--down"},
		{"ws root rejects an unknown action", []string{"ws", "root", "flip", "Parser", "/tmp"}, "want add, set, or rm"},
		{"ws root add needs a directory", []string{"ws", "root", "add", "Parser"}, "usage: shepherd ws root add"},
		{"an unknown verb names the way out", []string{"frobnicate"}, "run shepherd help"},
		{"an unknown ws verb names the way out", []string{"ws", "frobnicate"}, "run shepherd help"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			h := newHarness(t)
			err := h.app.run(testCase.args)
			if err == nil {
				t.Fatalf("shepherd %s succeeded; expected a refusal", strings.Join(testCase.args, " "))
			}
			if !strings.Contains(err.Error(), testCase.want) {
				t.Errorf("refusal = %q, want it to contain %q", err.Error(), testCase.want)
			}
			if h.dials != 0 {
				t.Errorf("shepherd %s built a controller before refusing; a bad argument must not need tmux",
					strings.Join(testCase.args, " "))
			}
			if h.out.Len() != 0 {
				t.Errorf("a refused command wrote %q to stdout; refusals belong in the error", h.out.String())
			}
		})
	}
}

// Every verb that takes a positional parses through parseAnywhere. The
// end-to-end suite proves this for spawn; this proves it for the rest, where a
// silently swallowed flag would be just as wrong and far less obvious.
func TestFlagsAreAcceptedAfterPositionals(t *testing.T) {
	for _, testCase := range []struct {
		name string
		args []string
	}{
		{"ws create", []string{"ws", "create", "API work", "-C", "/tmp/api"}},
		{"ws rename", []string{"ws", "rename", "Parser", "Lexer", "--json"}},
		{"ws archive", []string{"ws", "archive", "Parser", "--yes"}},
		{"ws reorder", []string{"ws", "reorder", "Parser", "--up"}},
		{"ws root add", []string{"ws", "root", "add", "Parser", "/tmp/extra", "--json"}},
		{"title", []string{"title", testSessionID, "a new title", "--json"}},
		{"move", []string{"move", testSessionID, "--ungrouped"}},
		{"reorder", []string{"reorder", testSessionID, "--up"}},
		{"adopt", []string{"adopt", testSessionID, "-w", "Parser"}},
		{"delete", []string{"delete", testSessionID, "--yes"}},
		{"peek", []string{"peek", testSessionID, "--lines", "10"}},
		{"history", []string{"history", testSessionID, "--last", "5"}},
		{"send", []string{"send", testSessionID, "carry on", "--json"}},
		{"send no-enter", []string{"send", testSessionID, "/model", "--no-enter", "--json"}},
		{"keys", []string{"keys", testSessionID, "Down", "Enter", "--delay", "50", "--json"}},
		{"fork", []string{"fork", testSessionID, "branch here", "--json"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			h := newHarness(t)
			if err := h.app.run(testCase.args); err != nil {
				t.Fatalf("shepherd %s: %v", strings.Join(testCase.args, " "), err)
			}
			if h.dials == 0 {
				t.Error("the command succeeded without reaching the controller, so it did nothing")
			}
		})
	}
}

// A --json surface exists so a pilot can read it. Every one of these is checked
// for the keys the pilot is told to look at, because a renamed key does not
// crash the pilot — it stops finding the data and starts guessing.
func TestJSONResultsCarryTheKeysThePilotReads(t *testing.T) {
	for _, testCase := range []struct {
		name string
		args []string
		keys []string
	}{
		{"ws create", []string{"ws", "create", "API work", "--json"},
			[]string{"status", "workstream_id", "name", "roots", "artifact_dir"}},
		{"ws rename", []string{"ws", "rename", "Parser", "Lexer", "--json"},
			[]string{"status", "workstream_id", "name"}},
		{"ws reorder", []string{"ws", "reorder", "Parser", "--up", "--json"},
			[]string{"status", "workstream_id", "moved"}},
		{"ws archive", []string{"ws", "archive", "Parser", "--yes", "--json"},
			[]string{"status", "workstream_id"}},
		{"ws root add", []string{"ws", "root", "add", "Parser", "/tmp/extra", "--json"},
			[]string{"status", "workstream_id", "root"}},
		{"title", []string{"title", testSessionID, "renamed", "--json"},
			[]string{"status", "session_id", "title"}},
		{"move", []string{"move", testSessionID, "--ungrouped", "--json"},
			[]string{"status", "session_id", "workstream_id"}},
		{"reorder", []string{"reorder", testSessionID, "--up", "--json"},
			[]string{"status", "session_id", "moved"}},
		{"adopt", []string{"adopt", testSessionID, "--json"},
			[]string{"status", "session_id", "workstream_id"}},
		{"delete", []string{"delete", testSessionID, "--yes", "--json"},
			[]string{"status", "session_id"}},
		{"send", []string{"send", testSessionID, "carry on", "--json"},
			[]string{"session_id", "status", "no_enter"}},
		{"spawn with model and title", []string{"spawn", "-r", "claude", "--model", "sonnet", "-t", "Sonnet reviewer", "-w", "Parser", "--json", "review"},
			[]string{"id", "runner", "state", "model"}},
		{"keys", []string{"keys", testSessionID, "Down", "Enter", "--json"},
			[]string{"session_id", "keys", "status"}},
		{"peek", []string{"peek", testSessionID, "--json"},
			[]string{"session_id", "state", "capture", "capture_is_current_frame_only"}},
		{"history", []string{"history", testSessionID, "--json"},
			[]string{"session_id", "runner", "availability", "total_turns", "turns"}},
		{"fork", []string{"fork", testSessionID, "branch here", "--json"},
			[]string{"id", "runner", "state", "forked_from", "source_conversation_id"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			h := newHarness(t)
			if err := h.app.run(testCase.args); err != nil {
				t.Fatalf("shepherd %s: %v", strings.Join(testCase.args, " "), err)
			}
			var decoded map[string]any
			if err := json.Unmarshal(h.out.Bytes(), &decoded); err != nil {
				t.Fatalf("--json output is not an object: %v (output %q)", err, h.out.String())
			}
			for _, key := range testCase.keys {
				if _, present := decoded[key]; !present {
					t.Errorf("--json result is missing %q; got keys %v", key, sortedKeys(decoded))
				}
			}
		})
	}
}

// peek is the only surface that hands a pilot raw pane output, and the flag
// that says so is the difference between a pilot quoting a frame and a pilot
// claiming to have read a conversation.
func TestPeekAlwaysLabelsItsCaptureAsAFrame(t *testing.T) {
	h := newHarness(t)
	if err := h.app.run([]string{"peek", testSessionID, "--json"}); err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Capture     string `json:"capture"`
		FrameOnly   bool   `json:"capture_is_current_frame_only"`
		SessionID   string `json:"session_id"`
		StateString string `json:"state"`
	}
	if err := json.Unmarshal(h.out.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if !decoded.FrameOnly {
		t.Error("peek did not mark its capture as a current frame")
	}
	if decoded.Capture != "frame contents" {
		t.Errorf("capture = %q, want the pane contents", decoded.Capture)
	}
}

// shepherd list --json is the pilot's main read. Its top level is a snapshot object,
// not the per-command result the other verbs return.
func TestListJSONReportsTheWholeSnapshot(t *testing.T) {
	h := newHarness(t)
	if err := h.app.run([]string{"list", "--json"}); err != nil {
		t.Fatal(err)
	}
	var snapshot cliSnapshotJSON
	if err := json.Unmarshal(h.out.Bytes(), &snapshot); err != nil {
		t.Fatalf("shepherd list --json is not a snapshot: %v", err)
	}
	if snapshot.Revision != 7 {
		t.Errorf("revision = %d, want 7", snapshot.Revision)
	}
	if len(snapshot.Sessions) != 1 || snapshot.Sessions[0].ID != testSessionID {
		t.Fatalf("sessions = %+v, want the one session", snapshot.Sessions)
	}
	if got := snapshot.Sessions[0].Workstream; got != "Parser" {
		t.Errorf("workstream name = %q, want the resolved name rather than an id", got)
	}
	if len(snapshot.Workstreams) != 1 || snapshot.Workstreams[0].ArtifactDir == "" {
		t.Errorf("workstreams = %+v, want one carrying its artifact directory", snapshot.Workstreams)
	}
}

func TestSessionReorderMapsDirectionAndReportsBoundary(t *testing.T) {
	h := newHarness(t)
	capturedID, capturedDelta := "", 0
	h.service.ReorderSessionFunc = func(_ context.Context, id string, delta int) (bool, error) {
		capturedID, capturedDelta = id, delta
		return false, nil
	}
	if err := h.app.run([]string{"reorder", testSessionID, "--down"}); err != nil {
		t.Fatal(err)
	}
	if capturedID != testSessionID || capturedDelta != 1 {
		t.Fatalf("reorder call = (%q, %d), want (%q, 1)", capturedID, capturedDelta, testSessionID)
	}
	if !strings.Contains(h.out.String(), "already at the edge") {
		t.Fatalf("boundary output = %q", h.out.String())
	}
}

// The table is what a person reads. It must name the session, its state and its
// workstream, and it must not leak an ANSI escape from a pane into the terminal
// that is drawing the table.
func TestListTableNamesTheSessionAndItsGroup(t *testing.T) {
	h := newHarness(t)
	if err := h.app.run([]string{"list"}); err != nil {
		t.Fatal(err)
	}
	output := h.out.String()
	for _, want := range []string{"018f00", "claude", "live", "Parser", "ship the parser"} {
		if !strings.Contains(output, want) {
			t.Errorf("shepherd list output is missing %q:\n%s", want, output)
		}
	}
	if strings.Contains(output, "\x1b") {
		t.Error("shepherd list emitted an escape sequence")
	}
}

// A controller that is unreachable must say so rather than reporting success,
// and it must say so through the error rather than by printing to stdout.
func TestAnUnreachableControllerFailsTheCommand(t *testing.T) {
	h := newHarness(t)
	h.app.dial = func(string) (control.Service, error) {
		h.dials++
		return nil, errors.New("tmux is required: exec: \"tmux\": executable file not found in $PATH")
	}
	err := h.app.run([]string{"list"})
	if err == nil {
		t.Fatal("shepherd list succeeded without a controller")
	}
	if !strings.Contains(err.Error(), "tmux is required") {
		t.Errorf("error = %q, want it to name the missing dependency", err)
	}
	if h.out.Len() != 0 {
		t.Errorf("a failed command wrote %q to stdout", h.out.String())
	}
}

// An error from the controller is the user's answer. Wrapping it away, or
// printing a success line before checking it, would report a mutation that
// never happened.
func TestAControllerRefusalReachesTheUserUnchanged(t *testing.T) {
	h := newHarness(t)
	h.service.DeleteSessionFunc = func(context.Context, string) error {
		return errors.New("cannot delete session while its tmux runtime exists; stop it first")
	}
	err := h.app.run([]string{"delete", testSessionID, "--yes"})
	if err == nil {
		t.Fatal("delete succeeded despite the controller refusing")
	}
	if !strings.Contains(err.Error(), "stop it first") {
		t.Errorf("error = %q, want the controller's own wording including the remedy", err)
	}
	if h.out.Len() != 0 {
		t.Errorf("delete printed %q before the refusal was checked", h.out.String())
	}
}

// The handlers write through the injected writer. Anything reaching os.Stdout
// directly would be invisible here and unroutable anywhere else.
func TestVerbsWriteOnlyThroughTheInjectedWriter(t *testing.T) {
	for _, args := range [][]string{
		{"list"},
		{"ws", "list"},
		{"title", testSessionID, "a title"},
		{"move", testSessionID, "--ungrouped"},
		{"stop", testSessionID},
		{"send", testSessionID, "hello"},
	} {
		h := newHarness(t)
		if err := h.app.run(args); err != nil {
			t.Fatalf("shepherd %s: %v", strings.Join(args, " "), err)
		}
		if h.out.Len() == 0 {
			t.Errorf("shepherd %s produced no output on the injected writer", strings.Join(args, " "))
		}
	}
}

// Empty state is a normal state, not an error, and it should say what to do
// next rather than printing an empty table.
func TestEmptyStateExplainsItselfRatherThanPrintingNothing(t *testing.T) {
	for _, testCase := range []struct {
		args []string
		want string
	}{
		{[]string{"list"}, "no shepherd sessions"},
		{[]string{"ws", "list"}, "shepherd ws create"},
	} {
		h := newHarness(t)
		h.service.SnapshotFunc = func(context.Context) (control.Snapshot, error) {
			return control.Snapshot{}, nil
		}
		if err := h.app.run(testCase.args); err != nil {
			t.Fatalf("shepherd %s: %v", strings.Join(testCase.args, " "), err)
		}
		if !strings.Contains(h.out.String(), testCase.want) {
			t.Errorf("shepherd %s on empty state = %q, want it to mention %q",
				strings.Join(testCase.args, " "), h.out.String(), testCase.want)
		}
	}
}

// spawn resolves -w through the same matcher every other surface uses, so an
// ambiguous or unknown name has to fail rather than pick one.
func TestSpawnRefusesAWorkstreamItCannotResolve(t *testing.T) {
	h := newHarness(t)
	h.service.SnapshotFunc = func(context.Context) (control.Snapshot, error) {
		return control.Snapshot{Workstreams: []workstream.Workstream{
			{ID: "018f0000-0000-4000-8000-0000000000c1", Name: "Parser frontend"},
			{ID: "018f0000-0000-4000-8000-0000000000c2", Name: "Parser backend"},
		}}, nil
	}
	err := h.app.run([]string{"spawn", "a task", "-w", "Parser"})
	if err == nil {
		t.Fatal("spawn picked one of two matching workstreams")
	}
	if !strings.Contains(err.Error(), "ambiguous") {
		t.Errorf("error = %q, want it to say the query is ambiguous", err)
	}
}

// The flags a spawn is given decide which agent runs where. Folding one into
// the prompt starts the wrong runner in the wrong directory, which is the bug
// parseAnywhere exists to prevent.
func TestSpawnCarriesEveryFlagIntoTheStartRequest(t *testing.T) {
	h := newHarness(t)
	var captured control.StartRequest
	h.service.StartFunc = func(_ context.Context, request control.StartRequest) (control.Session, error) {
		captured = request
		return control.Session{ID: testSessionID, Backend: request.Backend}, nil
	}
	if err := h.app.run([]string{"spawn", "ship the parser", "-r", "no-agent", "-C", "/tmp/elsewhere", "-w", "Parser"}); err != nil {
		t.Fatal(err)
	}
	if captured.Prompt != "ship the parser" {
		t.Errorf("prompt = %q, want the task alone with no flags folded in", captured.Prompt)
	}
	if captured.Backend != shepherd.BackendNoAgent {
		t.Errorf("runner = %q, want the one -r asked for", captured.Backend)
	}
	if captured.Root != "/tmp/elsewhere" {
		t.Errorf("root = %q, want the one -C asked for", captured.Root)
	}
	if captured.WorkstreamID != testWorkstreamID {
		t.Errorf("workstream = %q, want the id -w resolved to", captured.WorkstreamID)
	}
}

// A title that begins with a dash is ordinary text a person might write. It is
// reachable through the documented terminator and, without it, must fail
// loudly rather than be read as a flag.
func TestADashLeadingTitleNeedsTheDocumentedTerminator(t *testing.T) {
	h := newHarness(t)
	var recorded string
	h.service.SetSessionTitleFunc = func(_ context.Context, _, title string) error {
		recorded = title
		return nil
	}
	if err := h.app.run([]string{"title", testSessionID, "--", "-w is not a flag here"}); err != nil {
		t.Fatal(err)
	}
	if recorded != "-w is not a flag here" {
		t.Errorf("title = %q, want the text after the terminator verbatim", recorded)
	}

	unescaped := newHarness(t)
	if err := unescaped.app.run([]string{"title", testSessionID, "-w is not a flag here"}); err == nil {
		t.Error("an unescaped dash-leading title was accepted; it must fail and name the fix")
	}
}

func sortedKeys(value map[string]any) []string {
	keys := make([]string, 0, len(value))
	for key := range value {
		keys = append(keys, key)
	}
	return keys
}

// history and peek answer different questions and must never blur. Peek is the
// pane's current frame; history is what the runner recorded happened.
func TestHistoryReportsTurnsRatherThanTerminalOutput(t *testing.T) {
	h := newHarness(t)
	h.writeTranscript(t,
		`{"type":"user","timestamp":"2026-08-13T10:00:00Z","message":{"role":"user","content":"add the retry"}}`,
		`{"type":"assistant","timestamp":"2026-08-13T10:00:01Z","message":{"role":"assistant","content":[{"type":"text","text":"done"},{"type":"tool_use","name":"Edit"},{"type":"tool_use","name":"Edit"}]}}`,
	)
	if err := h.app.run([]string{"history", testSessionID}); err != nil {
		t.Fatal(err)
	}
	output := h.out.String()
	for _, want := range []string{"claude transcript", "2 turns", "add the retry", "done", "ran Edit ×2"} {
		if !strings.Contains(output, want) {
			t.Errorf("history output is missing %q:\n%s", want, output)
		}
	}
	if strings.Contains(output, "frame contents") {
		t.Error("history printed the captured pane; that is what peek is for")
	}
}

// A session with no transcript is a normal answer. Exiting non-zero would make
// a pilot treat a runner's file layout as an operational failure.
func TestHistoryWithoutATranscriptSucceedsAndSaysWhy(t *testing.T) {
	h := newHarness(t)
	if err := h.app.run([]string{"history", testSessionID}); err != nil {
		t.Fatalf("a missing transcript must not be an error: %v", err)
	}
	if !strings.Contains(h.out.String(), "no transcript") {
		t.Errorf("output = %q, want a plain statement that there is none", h.out.String())
	}
}

// A resumed session is launched `--resume <conversation id>` and gets a durable
// id of its own, so Claude goes on appending to the file named for the
// conversation and never writes one named for this session. Asking by the
// durable id reports a session with a full history as having none.
//
// The transcript here exists only under the conversation id, so the answer
// cannot come from anywhere else.
func TestHistoryForAResumedSessionReadsTheConversationItContinued(t *testing.T) {
	const resumedID = "018f0000-0000-4000-8000-0000000000a3"
	h := newHarness(t)
	h.writeTranscriptFor(t, testSessionID,
		`{"type":"user","timestamp":"2026-08-13T10:00:00Z","message":{"role":"user","content":"carry on"}}`,
		`{"type":"assistant","timestamp":"2026-08-13T10:00:01Z","message":{"role":"assistant","content":[{"type":"text","text":"picked it back up"}]}}`,
	)
	h.service.FindFunc = func(context.Context, string) (control.Session, error) {
		return control.Session{
			ID: resumedID, Backend: shepherd.BackendClaude, Root: "/tmp/project",
			Status: control.StatusLive, Durable: true,
			Record: workstream.SessionRecord{
				ID: resumedID, Backend: shepherd.BackendClaude, InitialRoot: "/tmp/project",
				Conversation: &workstream.Conversation{
					ID: testSessionID, Source: workstream.ConversationAssigned, RecordedAt: time.Now(),
				},
			},
		}, nil
	}
	if err := h.app.run([]string{"history", resumedID}); err != nil {
		t.Fatal(err)
	}
	output := h.out.String()
	if strings.Contains(output, "no transcript") {
		t.Fatalf("a resumed session reported no history:\n%s", output)
	}
	for _, want := range []string{"claude transcript", "carry on", "picked it back up"} {
		if !strings.Contains(output, want) {
			t.Errorf("history output is missing %q:\n%s", want, output)
		}
	}
}

// Codex records rollouts under an id it mints itself, so Shepherd cannot say
// which file belongs to this session. That is a different answer from "none
// was written", and --json has to let a caller tell them apart.
func TestHistoryDistinguishesAnUnsupportedRunnerFromAMissingFile(t *testing.T) {
	h := newHarness(t)
	h.service.FindFunc = func(context.Context, string) (control.Session, error) {
		return control.Session{
			ID: testSessionID, Backend: shepherd.BackendCodex, Root: "/tmp/project",
			Status: control.StatusLive, Durable: true,
		}, nil
	}
	if err := h.app.run([]string{"history", testSessionID, "--json"}); err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(h.out.Bytes(), &decoded); err != nil {
		t.Fatalf("--json output is not an object: %v", err)
	}
	if decoded["availability"] != "unsupported" {
		t.Errorf("availability = %v, want unsupported", decoded["availability"])
	}
	if decoded["runner"] != "codex" {
		t.Errorf("runner = %v, want the answer to name what supplied it", decoded["runner"])
	}
}

// The verb prints the source next to the id, because the two mean different
// things: one is what Shepherd told the runner to use, the other is a match
// against files the runner wrote. A reader about to resume needs to know which.
func TestConversationReportsTheIdAndHowShepherdKnowsIt(t *testing.T) {
	h := newHarness(t)
	h.service.RegisterConversationFunc = func(context.Context, string) (workstream.Conversation, error) {
		return workstream.Conversation{
			ID: "019e6d0c-14bd-7792-91d2-f684a8dc6e80", Source: workstream.ConversationObserved,
			RecordedAt: time.Now(),
		}, nil
	}
	if err := h.app.run([]string{"conversation", testSessionID, "--json"}); err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(h.out.Bytes(), &decoded); err != nil {
		t.Fatalf("--json output is not an object: %v", err)
	}
	if decoded["registered"] != true {
		t.Errorf("registered = %v, want true", decoded["registered"])
	}
	if decoded["conversation_id"] != "019e6d0c-14bd-7792-91d2-f684a8dc6e80" {
		t.Errorf("conversation_id = %v", decoded["conversation_id"])
	}
	if decoded["conversation_source"] != "observed" {
		t.Errorf("conversation_source = %v, want observed", decoded["conversation_source"])
	}
}

// An unregistered conversation is an answer, not a failure — Codex mints its
// own id and the record proving which one may simply not be there. Exiting
// non-zero would make a normal state look like a broken installation.
func TestConversationWithoutARegistrationSucceedsAndSaysWhy(t *testing.T) {
	h := newHarness(t)
	h.service.RegisterConversationFunc = func(context.Context, string) (workstream.Conversation, error) {
		return workstream.Conversation{}, errors.New("no rollout matches this session's launch")
	}
	if err := h.app.run([]string{"conversation", testSessionID}); err != nil {
		t.Fatalf("an unregistered conversation must not be an error: %v", err)
	}
	output := h.out.String()
	if !strings.Contains(output, "no conversation registered") || !strings.Contains(output, "no rollout matches") {
		t.Errorf("output = %q, want a plain statement of why", output)
	}
}

func TestResumeReportsTheConversationItContinuedAndTheSessionItMade(t *testing.T) {
	h := newHarness(t)
	const resumedID = "018f0000-0000-4000-8000-0000000000c3"
	h.service.ResumeSessionFunc = func(_ context.Context, id, prompt string) (control.Session, error) {
		if id != testSessionID {
			t.Errorf("resumed session id = %q, want %q", id, testSessionID)
		}
		if prompt != "carry on with the parser" {
			t.Errorf("resume prompt = %q", prompt)
		}
		return control.Session{
			ID: resumedID, Backend: shepherd.BackendClaude, Status: control.StatusLive, Durable: true,
			Record: workstream.SessionRecord{
				ID: resumedID,
				Conversation: &workstream.Conversation{
					ID: testSessionID, Source: workstream.ConversationAssigned, RecordedAt: time.Now(),
				},
			},
		}, nil
	}
	if err := h.app.run([]string{"resume", testSessionID, "carry", "on", "with", "the", "parser"}); err != nil {
		t.Fatal(err)
	}
	output := h.out.String()
	if !strings.Contains(output, "resumed claude conversation") {
		t.Errorf("output = %q", output)
	}
	if !strings.Contains(output, format.ShortID(resumedID)) {
		t.Errorf("output = %q, want it to name the new session", output)
	}
}

func TestResumeReportsWhenItSentToTheExistingCodexOwner(t *testing.T) {
	h := newHarness(t)
	h.service.FindFunc = func(context.Context, string) (control.Session, error) {
		return control.Session{ID: testSessionID, Backend: shepherd.BackendCodex, Durable: true}, nil
	}
	h.service.ResumeSessionFunc = func(_ context.Context, _, prompt string) (control.Session, error) {
		if prompt != "carry on" {
			t.Fatalf("prompt = %q", prompt)
		}
		return control.Session{
			ID: testSessionID, Backend: shepherd.BackendCodex, Status: control.StatusLive,
			Durable: true, ContinuedExisting: true,
			Record: workstream.SessionRecord{ID: testSessionID, Conversation: &workstream.Conversation{
				ID: "019e6d0c-14bd-7792-91d2-f684a8dc6e80", Source: workstream.ConversationObserved,
			}},
		}, nil
	}

	if err := h.app.run([]string{"resume", testSessionID, "carry on"}); err != nil {
		t.Fatal(err)
	}
	if output := h.out.String(); !strings.Contains(output, "sent to live codex owner") || strings.Contains(output, "resumed codex conversation") {
		t.Fatalf("output = %q", output)
	}
}

func TestForkCarriesTheSourceAndPromptToTheExplicitControllerAction(t *testing.T) {
	h := newHarness(t)
	const forkedID = "018f0000-0000-4000-8000-0000000000f4"
	h.service.ForkSessionFunc = func(_ context.Context, id, prompt string) (control.Session, error) {
		if id != testSessionID || prompt != "try the other parser" {
			t.Fatalf("fork = id %q prompt %q", id, prompt)
		}
		return control.Session{ID: forkedID, Backend: shepherd.BackendCodex, Status: control.StatusLive, Durable: true}, nil
	}
	h.service.RegisterConversationFunc = func(context.Context, string) (workstream.Conversation, error) {
		return workstream.Conversation{ID: "019e6d0c-14bd-7792-91d2-f684a8dc6e80", Source: workstream.ConversationObserved}, nil
	}

	if err := h.app.run([]string{"fork", testSessionID, "try", "the", "other", "parser"}); err != nil {
		t.Fatal(err)
	}
	output := h.out.String()
	if !strings.Contains(output, "forked codex conversation") || !strings.Contains(output, format.ShortID(forkedID)) {
		t.Fatalf("output = %q", output)
	}
}

// Resume needs a durable record, because that is where the conversation lives.
// An orphaned pane has a runtime and no registration, and saying so beats
// starting something that continues nothing.
func TestResumeRefusesASessionWithNoDurableRecord(t *testing.T) {
	h := newHarness(t)
	h.service.FindFunc = func(context.Context, string) (control.Session, error) {
		return control.Session{
			ID: testSessionID, Backend: shepherd.BackendCodex,
			Status: control.StatusLive, Orphaned: true, Durable: false,
		}, nil
	}
	err := h.app.run([]string{"resume", testSessionID, "carry on"})
	if err == nil || !strings.Contains(err.Error(), "no durable record") {
		t.Fatalf("error = %v, want a refusal naming the missing record", err)
	}
}

// --last is a reading length. It must never change what the verb reports the
// session actually contains.
func TestHistoryLastTrimsTheOutputWithoutChangingTheCount(t *testing.T) {
	h := newHarness(t)
	lines := make([]string, 0, 6)
	for _, text := range []string{"one", "two", "three", "four", "five", "six"} {
		lines = append(lines, `{"type":"user","timestamp":"2026-08-13T10:00:00Z","message":{"role":"user","content":"`+text+`"}}`)
	}
	h.writeTranscript(t, lines...)
	if err := h.app.run([]string{"history", testSessionID, "--last", "2"}); err != nil {
		t.Fatal(err)
	}
	output := h.out.String()
	if !strings.Contains(output, "turns 5-6 of 6") {
		t.Errorf("output does not say where in the transcript it is:\n%s", output)
	}
	if strings.Contains(output, "one") {
		t.Errorf("--last 2 printed an older turn:\n%s", output)
	}
}
