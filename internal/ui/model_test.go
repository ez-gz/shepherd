package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/ez-gz/shepherd/internal/config"
	"github.com/ez-gz/shepherd/internal/control"
	"github.com/ez-gz/shepherd/internal/control/controltest"
	"github.com/ez-gz/shepherd/internal/format"
	"github.com/ez-gz/shepherd/internal/shepherd"
	"github.com/ez-gz/shepherd/internal/workstream"
)

// fakeController records the calls these tests assert on and inherits the rest
// from controltest.Stub, so a new method on control.Service breaks the stub
// rather than every fake in the repository.
type fakeController struct {
	controltest.Stub

	snapshot               control.Snapshot
	startRequest           control.StartRequest
	adoptSession           string
	adoptTarget            string
	stopped                string
	deleted                string
	movedSession           string
	movedTarget            string
	sentSession            string
	sentText               string
	captureText            string
	captureStyledCalls     int
	addedRootWorkstream    string
	addedRootValue         string
	addRootErr             error
	replacedRootWorkstream string
	replacedRootCurrent    string
	replacedRootValue      string
	replaceRootErr         error
	removedRootWorkstream  string
	removedRootValue       string
	reorderedWorkstream    string
	reorderedDelta         int
	reorderNoop            bool
	reorderedSession       string
	sessionReorderedDelta  int
	sessionReorderNoop     bool
	titledSession          string
	titleValue             string
	createdWorkstream      string
	renamedWorkstream      string
	renamedValue           string
	archivedWorkstream     string
	archiveErr             error
}

func (f *fakeController) Snapshot(context.Context) (control.Snapshot, error) { return f.snapshot, nil }
func (f *fakeController) Start(_ context.Context, request control.StartRequest) (control.Session, error) {
	f.startRequest = request
	return control.Session{ID: "018f0000-0000-4000-8000-000000000099", Backend: request.Backend, Prompt: request.Prompt, Root: request.Root, WorkstreamID: request.WorkstreamID, Durable: true, Status: control.StatusLive}, nil
}
func (f *fakeController) Send(_ context.Context, id, message string) error {
	f.sentSession, f.sentText = id, message
	return nil
}
func (f *fakeController) Capture(context.Context, string, int) (string, error) {
	return f.captureText, nil
}
func (f *fakeController) CaptureStyled(context.Context, string, int) (string, error) {
	f.captureStyledCalls++
	return f.captureText, nil
}
func (f *fakeController) Stop(_ context.Context, id string) error {
	f.stopped = id
	return nil
}
func (f *fakeController) DeleteSession(_ context.Context, id string) error {
	f.deleted = id
	return nil
}
func (f *fakeController) CreateWorkstream(_ context.Context, name, _ string, _ []string) (workstream.Workstream, error) {
	f.createdWorkstream = name
	return workstream.Workstream{}, nil
}
func (f *fakeController) RenameWorkstream(_ context.Context, id, name string) error {
	f.renamedWorkstream, f.renamedValue = id, name
	return nil
}
func (f *fakeController) SetSessionTitle(_ context.Context, id, title string) error {
	f.titledSession, f.titleValue = id, title
	return nil
}
func (f *fakeController) ReorderWorkstream(_ context.Context, id string, delta int) (bool, error) {
	f.reorderedWorkstream, f.reorderedDelta = id, delta
	return !f.reorderNoop, nil
}

func (f *fakeController) ReorderSession(_ context.Context, id string, delta int) (bool, error) {
	f.reorderedSession, f.sessionReorderedDelta = id, delta
	return !f.sessionReorderNoop, nil
}
func (f *fakeController) ArchiveWorkstream(_ context.Context, id string) error {
	f.archivedWorkstream = id
	return f.archiveErr
}
func (f *fakeController) MoveSession(_ context.Context, sessionID, workstreamID string) error {
	f.movedSession, f.movedTarget = sessionID, workstreamID
	return nil
}

func (f *fakeController) AdoptSession(_ context.Context, sessionID, workstreamID string) (control.Session, error) {
	f.adoptSession, f.adoptTarget = sessionID, workstreamID
	return control.Session{}, nil
}
func (f *fakeController) AddRoot(_ context.Context, workstreamID, root string) error {
	f.addedRootWorkstream, f.addedRootValue = workstreamID, root
	return f.addRootErr
}
func (f *fakeController) ReplaceRoot(_ context.Context, workstreamID, current, replacement string) error {
	f.replacedRootWorkstream, f.replacedRootCurrent, f.replacedRootValue = workstreamID, current, replacement
	return f.replaceRootErr
}
func (f *fakeController) RemoveRoot(_ context.Context, workstreamID, root string) error {
	f.removedRootWorkstream, f.removedRootValue = workstreamID, root
	return nil
}

func TestViewStaysWithinTerminalAtCommonSizes(t *testing.T) {
	now := time.Now()
	container := testWorkstream("018f0000-0000-4000-8000-000000000001", "Unicode project", []string{"/tmp/a directory with spaces/日本語-project"}, now)
	session := testDurableSession("018f0000-0000-4000-8000-000000000002", container.ID, shepherd.BackendClaude, "Implement 日本語 support with 👩🏽‍💻 emoji and e\u0301 combining characters in a deliberately very long task title", container.Roots[0], now)
	for _, size := range []struct{ width, height int }{{40, 15}, {80, 24}, {120, 40}} {
		model, _ := newTestModel("/tmp/a directory with spaces", shepherd.BackendCodex)
		model.width, model.height = size.width, size.height
		model.setSnapshot(control.Snapshot{Workstreams: []workstream.Workstream{container}, Sessions: []control.Session{session}, StatePath: "/tmp/shepherd-state.json"})
		model.selected = sessionRowKey(session)
		model.restoreSelection()
		model.previewID = session.ID
		model.preview = "output 日本語\nwide 👩🏽‍💻 and combining e\u0301\n" + strings.Repeat("long output ", 30)
		assertViewFits(t, model.View().Content, size.width, size.height)
	}
}

func TestDashboardClipsAtTinyTerminalHeights(t *testing.T) {
	for height := 1; height <= 7; height++ {
		model, _ := newTestModel("/tmp", shepherd.BackendCodex)
		model.width, model.height = 40, height
		assertViewFits(t, model.View().Content, model.width, model.height)
	}
}

func TestNewWithSelectedSessionRestoresGuideAfterInitialSnapshot(t *testing.T) {
	session := testDurableSession("018f0000-0000-4000-8000-000000000041", "", shepherd.BackendClaude, "guided tour", "/tmp", time.Now())
	controller := &fakeController{snapshot: control.Snapshot{Sessions: []control.Session{session}, StatePath: "/tmp/shepherd-test-state.json"}}
	model := NewWithSelectedSession(controller, "/tmp", shepherd.BackendClaude, config.Store{}, config.Default(), session.ID)
	model.setSnapshot(controller.snapshot)
	model.restoreSelection()
	selected, ok := model.selectedSession()
	if !ok || selected.ID != session.ID {
		t.Fatalf("selected session = (%q, %v), want %q", selected.ID, ok, session.ID)
	}
}

func TestSessionRowKeepsRuntimeVisibleAtEightyColumns(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width = 80
	model.settings.ListStyle = "classic"
	session := testDurableSession("018f0000-0000-4000-8000-000000000003", "", shepherd.BackendCodex, "a task long enough to compete with the runtime column for space", "/tmp", time.Now())
	session.Runtime.StartedAt = time.Now().Add(-2 * time.Minute)
	row := model.renderSessionRow(session, false)
	if !strings.Contains(ansi.Strip(row), "2m") {
		t.Fatalf("runtime was truncated from row: %q", ansi.Strip(row))
	}
	if width := ansi.StringWidth(row); width != 80 {
		t.Fatalf("row width = %d, want 80", width)
	}
}

func TestNarrowSessionRowsPreserveStatusAndTitleBeforeMetadata(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.settings.ListStyle = "classic"
	session := testDurableSession("018f0000-0000-4000-8000-000000000003", "", shepherd.BackendCodex, "initial task", "/tmp", time.Now())
	session.Record.Title = "Release Linux build"

	model.width = 40
	row := model.renderSessionRow(session, false)
	plain := ansi.Strip(row)
	if width := ansi.StringWidth(row); width != model.width {
		t.Errorf("row width = %d, want %d: %q", width, model.width, plain)
	}
	if !strings.Contains(plain, "live") || !strings.Contains(plain, session.Record.Title) {
		t.Errorf("row lost status or title at 40 columns: %q", plain)
	}
	if strings.Contains(plain, "codex") || strings.Contains(plain, format.ShortID(session.ID)) {
		t.Errorf("row retained lower-priority metadata ahead of the title: %q", plain)
	}
}

func TestMediumSessionRowsRestoreRunnerWithoutCrowdingOutTitle(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.settings.ListStyle = "classic"
	model.width = sessionRowRunnerMinWidth
	session := testDurableSession("018f0000-0000-4000-8000-000000000003", "", shepherd.BackendCodex, "initial task", "/tmp", time.Now())
	session.Record.Title = "Release Linux build"

	row := model.renderSessionRow(session, false)
	plain := ansi.Strip(row)
	if width := ansi.StringWidth(row); width != model.width {
		t.Errorf("row width = %d, want %d: %q", width, model.width, plain)
	}
	if !strings.Contains(plain, "codex") || !strings.Contains(plain, session.Record.Title) {
		t.Errorf("row did not restore runner alongside the title: %q", plain)
	}
	if strings.Contains(plain, format.ShortID(session.ID)) {
		t.Errorf("row restored the short ID before the rich-layout threshold: %q", plain)
	}
}

// TestWideRowsStayInsideThePane covers the rich layout, which the narrow and
// medium cases above never reach because both run below sessionRowRichMinWidth.
// The move mark widens the row prefix, so it is exercised in both states.
func TestWideRowsStayInsideThePane(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.settings.ListStyle = "classic"
	session := testDurableSession("018f0000-0000-4000-8000-000000000005", "", shepherd.BackendNoAgent, "initial task", "/tmp", time.Now())
	session.Record.Title = strings.Repeat("a very long title ", 12)

	for _, width := range []int{40, sessionRowRunnerMinWidth, sessionRowRichMinWidth, 80, 120} {
		for _, selected := range []bool{false, true} {
			for _, marked := range []bool{false, true} {
				model.markedSession = ""
				if marked {
					model.markedSession = session.ID
				}
				row := model.renderSessionRowAtWidth(session, selected, width)
				if got := ansi.StringWidth(row); got != width {
					t.Errorf("row width = %d, want %d (selected=%v, marked=%v): %q",
						got, width, selected, marked, ansi.Strip(row))
				}
			}
		}
	}
	for _, terminalWidth := range []int{40, 80, splitLayoutMinWidth, 120, 200} {
		model.width = terminalWidth
		row := model.renderSessionRow(session, true)
		if got, want := ansi.StringWidth(row), model.listWidth(); got != want {
			t.Errorf("terminal %d rendered session row width %d, want pane width %d", terminalWidth, got, want)
		}
	}
}

func TestMarkedSessionStaysIdentifiableAfterTheCursorLeaves(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width = 100
	session := testDurableSession("018f0000-0000-4000-8000-000000000006", "", shepherd.BackendCodex, "marked work", "/tmp", time.Now())

	unmarked := ansi.Strip(model.renderSessionRow(session, false))
	model.markedSession = session.ID
	marked := ansi.Strip(model.renderSessionRow(session, false))

	if strings.Contains(unmarked, "◆") {
		t.Fatalf("unmarked row carries the move mark: %q", unmarked)
	}
	if !strings.Contains(marked, "◆") {
		t.Fatalf("marked row lost its move mark: %q", marked)
	}
}

func TestSelectedRowHasExplicitMarkerAndContinuousWidth(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width = 80
	model.settings.ListStyle = "classic"
	session := testDurableSession("018f0000-0000-4000-8000-000000000004", "", shepherd.BackendNoAgent, "scratch shell", "/tmp", time.Now())
	selected := model.renderSessionRow(session, true)
	unselected := model.renderSessionRow(session, false)
	if !strings.HasPrefix(ansi.Strip(selected), "›") {
		t.Fatalf("selected row has no explicit marker: %q", ansi.Strip(selected))
	}
	if strings.HasPrefix(ansi.Strip(unselected), "›") {
		t.Fatalf("unselected row has selected marker: %q", ansi.Strip(unselected))
	}
	if width := ansi.StringWidth(selected); width != 80 {
		t.Fatalf("selected row width = %d, want 80", width)
	}
}

func TestSessionViewsRenderTitleBeforeLatestMessageSentThroughShepherd(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 220, 30
	model.settings.ListStyle = "classic"
	session := testDurableSession("018f0000-0000-4000-8000-000000000005", "", shepherd.BackendCodex, "initial task", "/tmp", time.Now())
	session.Record.Title = "release linux build"
	session.LastUserMessage = "most recent follow-up"
	model.snapshot.Sessions = []control.Session{session}
	model.setSnapshot(model.snapshot)
	model.selected = sessionRowKey(session)
	model.restoreSelection()
	model.previewID = session.ID

	// Rows carry the message behind the sigil and without the field label; the
	// details pane below is where the noun is still named in full.
	row := ansi.Strip(model.renderSessionRow(session, false))
	if title, latest := strings.Index(row, "release linux build"), strings.Index(row, "↳ most recent follow-up"); title < 0 || latest <= title {
		t.Fatalf("dashboard row did not render title before latest detail: %q", row)
	}
	if strings.Contains(row, "latest via Shepherd") {
		t.Fatalf("dashboard row spent columns on the field label: %q", row)
	}
	details := ansi.Strip(model.renderDetails())
	if !strings.Contains(details, "title release linux build") || !strings.Contains(details, "latest via Shepherd · most recent follow-up") ||
		!strings.Contains(details, "initial task · initial task") {
		t.Fatalf("details did not show title and latest user message: %q", details)
	}
}

func TestStatusLabelDistinguishesUnknownExitFromKnownSuccess(t *testing.T) {
	zero, seven := 0, 7
	tests := []struct {
		name string
		code *int
		want string
	}{
		{name: "unknown", code: nil, want: "exited ?"},
		{name: "success", code: &zero, want: "exited"},
		{name: "failure", code: &seven, want: "failed 7"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runtime := shepherd.Session{Status: shepherd.StatusExited, ExitCode: test.code}
			if test.code != nil && *test.code != 0 {
				runtime.Status = shepherd.StatusFailed
			}
			session := control.Session{Status: control.StatusExited, Runtime: &runtime}
			_, got := statusLabel(session)
			if got != test.want {
				t.Fatalf("statusLabel() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestDegradedStatusExplainsSafeRemainingActions(t *testing.T) {
	runtime := shepherd.Session{Status: shepherd.StatusLive, ObservationError: "invalid prompt metadata"}
	session := control.Session{Status: control.StatusDegraded, Runtime: &runtime}
	icon, label := statusLabel(session)
	if icon != "!" || label != "degraded" {
		t.Fatalf("degraded label = %q %q", icon, label)
	}
	message := unavailableMessage(session)
	if !strings.Contains(message, "invalid prompt metadata") || !strings.Contains(message, "attach or stop") {
		t.Fatalf("degraded message = %q", message)
	}
}

func TestRowsGroupDurableSessionsAndKeepOrphansSeparate(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	now := time.Now()
	container := testWorkstream("018f0000-0000-4000-8000-000000000010", "Core", []string{"/tmp"}, now)
	member := testDurableSession("018f0000-0000-4000-8000-000000000011", container.ID, shepherd.BackendCodex, "member", "/tmp", now)
	ungrouped := testDurableSession("018f0000-0000-4000-8000-000000000012", "", shepherd.BackendClaude, "inbox", "/tmp", now)
	orphan := testOrphan("018f0000-0000-4000-8000-000000000013", "/tmp", now)
	model.setSnapshot(control.Snapshot{Workstreams: []workstream.Workstream{container}, Sessions: []control.Session{member, ungrouped}, Orphans: []control.Session{orphan}})
	rows := model.rows()
	want := []string{workstreamRowKey(container.ID), sessionRowKey(member), ungroupedKey, sessionRowKey(ungrouped), orphanedKey, sessionRowKey(orphan)}
	if len(rows) != len(want) {
		t.Fatalf("rows = %#v", rows)
	}
	for index := range want {
		if rows[index].key != want[index] {
			t.Fatalf("row[%d] = %q, want %q", index, rows[index].key, want[index])
		}
	}
	model.collapsed[workstreamRowKey(container.ID)] = true
	for _, row := range model.rows() {
		if row.sessionID == member.ID {
			t.Fatal("collapsed workstream still rendered its member")
		}
	}
}

func TestInitialSelectionRemainsUngroupedForBackwardCompatibleLaunches(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.snapshot.Workstreams = []workstream.Workstream{testWorkstream("018f0000-0000-4000-8000-000000000014", "Core", []string{"/tmp/core"}, time.Now())}
	model.setSnapshot(model.snapshot)
	model.restoreSelection()
	if model.selected != ungroupedKey || model.launchWorkstreamID() != "" || model.launchRoot() != "/tmp" {
		t.Fatalf("initial launch context = selected %q workstream %q root %q", model.selected, model.launchWorkstreamID(), model.launchRoot())
	}
}

func TestSelectedWorkstreamAndRootDriveLaunch(t *testing.T) {
	model, controller := newTestModel("/tmp/dashboard", shepherd.BackendCodex)
	model.width, model.height = 100, 30
	now := time.Now()
	container := testWorkstream("018f0000-0000-4000-8000-000000000020", "Multi repo", []string{"/tmp/api", "/tmp/web"}, now)
	model.setSnapshot(control.Snapshot{Workstreams: []workstream.Workstream{container}})
	model.selected = workstreamRowKey(container.ID)
	model.restoreSelection()
	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab, Mod: tea.ModShift}))
	model = updated.(Model)
	if got := model.launchRoot(); got != "/tmp/web" {
		t.Fatalf("launch root = %q, want /tmp/web", got)
	}
	model.insertText("build the web")
	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = updated.(Model)
	if cmd == nil {
		t.Fatal("typed Enter did not produce a start command")
	}
	_ = cmd()
	if controller.startRequest.WorkstreamID != container.ID || controller.startRequest.Root != "/tmp/web" {
		t.Fatalf("start request = %#v", controller.startRequest)
	}
	plain := ansi.Strip(model.View().Content)
	if !strings.Contains(plain, "Multi repo") || !strings.Contains(plain, "/tmp/web") {
		t.Fatalf("launch context is not visible:\n%s", plain)
	}
}

func TestEmptyEnterOnHeaderCollapsesInsteadOfAttaching(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	container := testWorkstream("018f0000-0000-4000-8000-000000000030", "Core", []string{"/tmp"}, time.Now())
	model.snapshot.Workstreams = []workstream.Workstream{container}
	model.setSnapshot(model.snapshot)
	model.selected = workstreamRowKey(container.ID)
	model.restoreSelection()
	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = updated.(Model)
	if cmd != nil || !model.collapsed[workstreamRowKey(container.ID)] {
		t.Fatal("header Enter did not toggle collapse locally")
	}
}

func TestEmptyTabCyclesThroughNoAgent(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	model = updated.(Model)
	for _, want := range []shepherd.Backend{shepherd.BackendClaude, shepherd.BackendNoAgent, shepherd.BackendCodex} {
		updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
		model = updated.(Model)
		if model.backend != want {
			t.Fatalf("backend = %q, want %q", model.backend, want)
		}
	}
}

func TestSettingsShortcutDoesNotStealPrintableS(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: 's', Text: "s"}))
	model = updated.(Model)
	if model.screen == screenSettings || model.inputValue() != "s" {
		t.Fatalf("printable s changed mode/input: screen=%v input=%q", model.screen, model.inputValue())
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: 's', Mod: tea.ModCtrl}))
	model = updated.(Model)
	if model.screen != screenSettings {
		t.Fatal("Ctrl-S did not open settings")
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	if updated.(Model).screen != screenDashboard {
		t.Fatal("Escape did not return to dashboard")
	}
}

// Organize verbs are chords precisely so that every printable key stays the
// composer's. A bare n or r has to reach the draft untouched.
func TestOrganizeChordsDoNotStealPrintableInput(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	for _, key := range []tea.Key{
		{Code: 'n', Text: "n"},
		{Code: 'r', Text: "r"},
		{Code: 't', Text: "t"},
		{Code: 'm', Text: "m"},
		{Code: 'a', Text: "a"},
	} {
		updated, _ := model.Update(tea.KeyPressMsg(key))
		model = updated.(Model)
	}
	if model.inputValue() != "nrtma" {
		t.Fatalf("printable organize letters did not reach the composer: %q", model.inputValue())
	}
	if model.composerEdit != composerEditNone {
		t.Fatalf("a printable letter opened an organize edit: %v", model.composerEdit)
	}
}

func TestCtrlNNamesANewWorkstreamThroughTheComposer(t *testing.T) {
	model, controller := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 120, 30

	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: 'n', Mod: tea.ModCtrl}))
	model = updated.(Model)
	if model.composerEdit != composerEditCreateWorkstream {
		t.Fatalf("Ctrl-N did not begin workstream creation: %v", model.composerEdit)
	}
	if !strings.Contains(ansi.Strip(model.composerPrefix()), "new workstream") {
		t.Fatalf("composer prefix does not name the destination: %q", ansi.Strip(model.composerPrefix()))
	}

	// The draft is ordinary composer text, so the reply key stays typeable.
	for _, key := range []tea.Key{
		{Code: 'A', Text: "A", Mod: tea.ModShift},
		{Code: tea.KeySpace, Text: " "},
		{Code: 'b', Text: "b"},
	} {
		updated, _ = model.Update(tea.KeyPressMsg(key))
		model = updated.(Model)
	}
	if model.inputValue() != "A b" {
		t.Fatalf("workstream name draft = %q, want %q", model.inputValue(), "A b")
	}
	if model.replyTarget != "" {
		t.Fatal("the reply key switched destinations while naming a workstream")
	}

	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = updated.(Model)
	if cmd == nil {
		t.Fatal("Enter did not commit the new workstream")
	}
	_ = cmd()
	if controller.createdWorkstream != "A b" {
		t.Fatalf("created workstream = %q, want %q", controller.createdWorkstream, "A b")
	}
}

// F3 no longer opens a view; it is the one catch-all re-read. Notes and files
// are cached until the selection moves, so this is the only way to pick up an
// external write under a stationary cursor.
func TestF3ForcesARefreshWithoutChangingScreen(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyF3}))
	model = updated.(Model)
	if model.screen != screenDashboard {
		t.Fatalf("F3 left the dashboard: screen=%v", model.screen)
	}
	if cmd == nil {
		t.Fatal("F3 did not request a refresh")
	}
	if model.notice != "refreshed" {
		t.Fatalf("F3 notice = %q, want %q", model.notice, "refreshed")
	}
}

func TestTypedScreenAndHelpOverlayReturnToUnderlyingScreen(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)

	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: 's', Mod: tea.ModCtrl}))
	model = updated.(Model)
	if model.screen != screenSettings || model.overlay != overlayNone {
		t.Fatalf("settings navigation = screen %v overlay %v", model.screen, model.overlay)
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyF1}))
	model = updated.(Model)
	if model.screen != screenSettings || model.overlay != overlayHelp {
		t.Fatalf("settings help = screen %v overlay %v", model.screen, model.overlay)
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	model = updated.(Model)
	if model.screen != screenSettings || model.overlay != overlayNone {
		t.Fatalf("closing settings help = screen %v overlay %v", model.screen, model.overlay)
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyF1}))
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	model = updated.(Model)
	if model.screen != screenDashboard || model.overlay != overlayNone {
		t.Fatalf("closing dashboard help = screen %v overlay %v", model.screen, model.overlay)
	}
}

// Ctrl-R carries the verb and the cursor supplies the noun: the same chord
// renames a workstream or retitles a session depending on the selected row.
func TestCtrlRRenamesWhicheverNounIsSelected(t *testing.T) {
	model, controller := newTestModel("/tmp", shepherd.BackendCodex)
	now := time.Now()
	container := testWorkstream("018f0000-0000-4000-8000-000000000020", "Core", []string{"/tmp"}, now)
	session := testDurableSession("018f0000-0000-4000-8000-000000000021", container.ID, shepherd.BackendCodex, "initial task", "/tmp", now)
	session.Record.Title = "Old title"
	model.setSnapshot(control.Snapshot{Workstreams: []workstream.Workstream{container}, Sessions: []control.Session{session}})
	model.selected = sessionRowKey(session)
	model.restoreSelection()

	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: 'r', Mod: tea.ModCtrl}))
	model = updated.(Model)
	if model.composerEdit != composerEditSessionTitle || model.inputValue() != "Old title" {
		t.Fatalf("session title edit = mode %v value %q", model.composerEdit, model.inputValue())
	}
	model.input = splitGraphemes("Release Linux build")
	model.inputCursor = len(model.input)
	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = updated.(Model)
	if cmd == nil {
		t.Fatal("saving a session title did not produce a command")
	}
	message := cmd()
	if controller.titledSession != session.ID || controller.titleValue != "Release Linux build" {
		t.Fatalf("title command = session %q title %q", controller.titledSession, controller.titleValue)
	}
	updated, _ = model.Update(message)
	model = updated.(Model)
	if model.composerEdit != composerEditNone || model.inputValue() != "" {
		t.Fatalf("committing a title left the composer in edit mode: %v %q", model.composerEdit, model.inputValue())
	}

	// An empty draft is a real outcome here: it clears the durable title.
	session.Record.Title = "Release Linux build"
	model.setSnapshot(control.Snapshot{Workstreams: []workstream.Workstream{container}, Sessions: []control.Session{session}})
	model.selected = sessionRowKey(session)
	model.restoreSelection()
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: 'r', Mod: tea.ModCtrl}))
	model = updated.(Model)
	model.clearInput()
	updated, cmd = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = updated.(Model)
	if cmd == nil {
		t.Fatal("clearing a session title did not produce a command")
	}
	_ = cmd()
	if controller.titledSession != session.ID || controller.titleValue != "" {
		t.Fatalf("clear title command = session %q title %q", controller.titledSession, controller.titleValue)
	}

	model.busy = false
	model.cancelComposerEdit()
	model.selected = workstreamRowKey(container.ID)
	model.restoreSelection()
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: 'r', Mod: tea.ModCtrl}))
	model = updated.(Model)
	if model.composerEdit != composerEditRenameWorkstream || model.inputValue() != "Core" {
		t.Fatalf("workstream rename = mode %v value %q", model.composerEdit, model.inputValue())
	}
	model.input = splitGraphemes("Platform")
	model.inputCursor = len(model.input)
	_, cmd = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if cmd == nil {
		t.Fatal("saving a workstream name did not produce a command")
	}
	_ = cmd()
	if controller.renamedWorkstream != container.ID || controller.renamedValue != "Platform" {
		t.Fatalf("rename command = workstream %q name %q", controller.renamedWorkstream, controller.renamedValue)
	}
}

// A rename is a destination, so Esc cancels it in one press rather than
// clearing the draft first and leaving the composer pointed somewhere odd.
func TestEscapeCancelsAnOrganizeEditInOnePress(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	now := time.Now()
	container := testWorkstream("018f0000-0000-4000-8000-000000000022", "Core", []string{"/tmp"}, now)
	model.setSnapshot(control.Snapshot{Workstreams: []workstream.Workstream{container}})
	model.selected = workstreamRowKey(container.ID)
	model.restoreSelection()

	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: 'r', Mod: tea.ModCtrl}))
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	model = updated.(Model)
	if model.composerEdit != composerEditNone || model.inputValue() != "" || model.composerEditTarget != "" {
		t.Fatalf("Esc did not cancel the edit: mode %v value %q target %q",
			model.composerEdit, model.inputValue(), model.composerEditTarget)
	}
}

// TestOptionArrowsJumpBetweenWorkstreams pins the motion, not the key: the
// cursor crosses the list one group at a time, in the order the list draws its
// groups, and stops rather than wrapping at either end.
func TestOptionArrowsJumpBetweenWorkstreams(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	now := time.Now()
	first := testWorkstream("018f0000-0000-4000-8000-000000000071", "First", []string{"/tmp"}, now)
	second := testWorkstream("018f0000-0000-4000-8000-000000000072", "Second", []string{"/tmp"}, now)
	inner := testDurableSession("018f0000-0000-4000-8000-000000000073", first.ID, shepherd.BackendCodex, "one", "/tmp", now)
	last := testDurableSession("018f0000-0000-4000-8000-000000000074", first.ID, shepherd.BackendCodex, "two", "/tmp", now)
	model.snapshot.Workstreams = []workstream.Workstream{first, second}
	model.snapshot.Sessions = []control.Session{
		inner, last,
		testDurableSession("018f0000-0000-4000-8000-000000000075", second.ID, shepherd.BackendCodex, "three", "/tmp", now),
		testDurableSession("018f0000-0000-4000-8000-000000000076", "", shepherd.BackendCodex, "four", "/tmp", now),
	}
	model.snapshot.Orphans = []control.Session{testOrphan("018f0000-0000-4000-8000-000000000077", "/tmp", now)}
	model.setSnapshot(model.snapshot)

	jump := func(t *testing.T, model Model, mod tea.KeyMod, code rune, want, why string) Model {
		t.Helper()
		updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: code, Mod: mod}))
		model = updated.(Model)
		if model.selected != want {
			t.Fatalf("%s: selected %q, want %q", why, model.selected, want)
		}
		return model
	}

	// Up from inside a group lands on that group's own header first, so the
	// press never has to be walked back.
	model.selected = sessionRowKey(last)
	model.restoreSelection()
	model = jump(t, model, tea.ModAlt, tea.KeyUp, workstreamRowKey(first.ID), "Option-Up from a session")
	model = jump(t, model, tea.ModAlt, tea.KeyUp, workstreamRowKey(first.ID), "Option-Up at the first workstream")

	// Down walks the groups the list actually draws, synthetic ones included.
	model = jump(t, model, tea.ModAlt, tea.KeyDown, workstreamRowKey(second.ID), "Option-Down past the sessions of the first workstream")
	model = jump(t, model, tea.ModMeta, tea.KeyDown, ungroupedKey, "Option-Down reported as Meta")
	model = jump(t, model, tea.ModAlt, tea.KeyDown, orphanedKey, "Option-Down onto Orphaned")
	model = jump(t, model, tea.ModAlt, tea.KeyDown, orphanedKey, "Option-Down at the last group")

	// A collapsed group is one row, so it is stepped over exactly like an
	// expanded one rather than being skipped or entered.
	model.collapsed[workstreamRowKey(first.ID)] = true
	model.selected = workstreamRowKey(first.ID)
	model.restoreSelection()
	model = jump(t, model, tea.ModAlt, tea.KeyDown, workstreamRowKey(second.ID), "Option-Down out of a collapsed workstream")

	// In new-session mode the draft owns ↑ and ↓ once it has more than one line,
	// which is when a structural jump is the only way left to move the selection.
	model.collapsed = map[string]bool{}
	model.selected = sessionRowKey(inner)
	model.restoreSelection()
	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	model = updated.(Model)
	model.insertText("alpha\nbravo")
	draft := model.inputValue()
	model = jump(t, model, tea.ModAlt, tea.KeyUp, workstreamRowKey(first.ID), "Option-Up under a multiline draft")
	if model.inputValue() != draft {
		t.Fatalf("Option-Up edited the draft: %q, want %q", model.inputValue(), draft)
	}

	// A reply pins the selection, and a jump is refused for the same reason a
	// single step is: the preview pane must keep showing what is being answered.
	model.clearInput()
	model.composerMode = composerModeReply
	model.selected = sessionRowKey(inner)
	model.restoreSelection()
	model.insertText("reply draft")
	model = jump(t, model, tea.ModAlt, tea.KeyDown, sessionRowKey(inner), "Option-Down while replying")
	if !strings.Contains(model.notice, "replying to") {
		t.Fatalf("locked jump notice = %q", model.notice)
	}
}

func TestShiftArrowsReorderOnlyNamedWorkstreams(t *testing.T) {
	model, controller := newTestModel("/tmp", shepherd.BackendCodex)
	now := time.Now()
	first := testWorkstream("018f0000-0000-4000-8000-000000000061", "First", []string{"/tmp"}, now)
	second := testWorkstream("018f0000-0000-4000-8000-000000000062", "Second", []string{"/tmp"}, now)
	model.snapshot.Workstreams = []workstream.Workstream{first, second}
	model.setSnapshot(model.snapshot)
	model.selected = workstreamRowKey(second.ID)
	model.restoreSelection()

	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyUp, Mod: tea.ModShift}))
	model = updated.(Model)
	if cmd == nil || !model.busy {
		t.Fatal("Shift-Up did not start a workstream reorder")
	}
	message := cmd()
	if controller.reorderedWorkstream != second.ID || controller.reorderedDelta != -1 {
		t.Fatalf("reorder = (%q, %d), want (%q, -1)", controller.reorderedWorkstream, controller.reorderedDelta, second.ID)
	}
	updated, _ = model.Update(message)
	model = updated.(Model)
	if model.selected != workstreamRowKey(second.ID) {
		t.Fatalf("reorder lost selected workstream: %q", model.selected)
	}

	model.busy = false
	model.selected = workstreamRowKey(first.ID)
	model.restoreSelection()
	updated, cmd = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyUp, Mod: tea.ModShift}))
	model = updated.(Model)
	if cmd == nil {
		t.Fatal("locally first workstream did not reach the authoritative controller")
	}
	updated, _ = model.Update(cmd())
	model = updated.(Model)
	if !strings.Contains(model.notice, "moved workstream up") {
		t.Fatalf("authoritative stale-snapshot move notice = %q", model.notice)
	}

	model.busy = false
	controller.reorderNoop = true
	updated, cmd = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyUp, Mod: tea.ModShift}))
	model = updated.(Model)
	if cmd == nil {
		t.Fatal("boundary reorder did not reach the authoritative controller")
	}
	updated, _ = model.Update(cmd())
	model = updated.(Model)
	if !strings.Contains(model.notice, "already first") {
		t.Fatalf("authoritative boundary notice = %q", model.notice)
	}
	controller.reorderNoop = false
	model.busy = false
	updated, cmd = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown, Mod: tea.ModShift}))
	model = updated.(Model)
	if cmd == nil {
		t.Fatal("Shift-Down did not start a workstream reorder")
	}
	_ = cmd()
	if controller.reorderedWorkstream != first.ID || controller.reorderedDelta != 1 {
		t.Fatalf("down reorder = (%q, %d), want (%q, 1)", controller.reorderedWorkstream, controller.reorderedDelta, first.ID)
	}

	model.busy = false
	model.selected = ungroupedKey
	model.restoreSelection()
	updated, cmd = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown, Mod: tea.ModShift}))
	model = updated.(Model)
	if cmd != nil || !strings.Contains(model.errorText, "Ungrouped") {
		t.Fatalf("synthetic reorder = command %v, error %q", cmd != nil, model.errorText)
	}
}

// On a member session the same chord changes only its durable position. Moving
// between workstreams remains the explicit Ctrl-T mark-and-destination flow.
func TestShiftArrowsReorderSessionWithinNamedWorkstream(t *testing.T) {
	model, controller := newTestModel("/tmp", shepherd.BackendCodex)
	now := time.Now()
	first := testWorkstream("018f0000-0000-4000-8000-000000000064", "First", []string{"/tmp"}, now)
	session := testDurableSession("018f0000-0000-4000-8000-000000000066", first.ID, shepherd.BackendCodex, "task", "/tmp", now)
	model.setSnapshot(control.Snapshot{
		Workstreams: []workstream.Workstream{first},
		Sessions:    []control.Session{session},
	})
	model.selected = sessionRowKey(session)
	model.restoreSelection()

	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyUp, Mod: tea.ModShift}))
	model = updated.(Model)
	if cmd == nil {
		t.Fatal("Shift-Up on a session did not reorder it")
	}
	message := cmd()
	if controller.reorderedSession != session.ID || controller.sessionReorderedDelta != -1 {
		t.Fatalf("session reorder = (%q, %d), want (%q, -1)", controller.reorderedSession, controller.sessionReorderedDelta, session.ID)
	}
	updated, _ = model.Update(message)
	model = updated.(Model)
	if !strings.Contains(model.notice, "moved "+format.ShortID(session.ID)+" up") {
		t.Fatalf("session reorder notice = %q", model.notice)
	}

	model.busy = false
	controller.sessionReorderNoop = true
	updated, cmd = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown, Mod: tea.ModShift}))
	model = updated.(Model)
	if cmd == nil {
		t.Fatal("boundary session reorder did not reach the authoritative controller")
	}
	updated, _ = model.Update(cmd())
	model = updated.(Model)
	if !strings.Contains(model.notice, "already last") {
		t.Fatalf("session boundary notice = %q", model.notice)
	}

	// Ungrouped intentionally retains the live/newest projection and therefore
	// has no durable session positions to mutate.
	model.busy = false
	session.WorkstreamID = ""
	model.setSnapshot(control.Snapshot{
		Workstreams: []workstream.Workstream{first},
		Sessions:    []control.Session{session},
	})
	model.selected = sessionRowKey(session)
	model.restoreSelection()
	updated, cmd = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown, Mod: tea.ModShift}))
	model = updated.(Model)
	if cmd != nil || !strings.Contains(model.errorText, "Ungrouped") {
		t.Fatalf("Ungrouped reorder = command %v, error %q", cmd != nil, model.errorText)
	}
}

func TestResizeModeAdjustsTheDashboardSplit(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 120, 30
	container := testWorkstream("018f0000-0000-4000-8000-000000000063", "Core", []string{"/tmp"}, time.Now())
	session := testDurableSession("018f0000-0000-4000-8000-00000000006a", container.ID, shepherd.BackendCodex, "work", "/tmp", time.Now())
	model.snapshot.Workstreams = []workstream.Workstream{container}
	model.snapshot.Sessions = []control.Session{session}
	model.setSnapshot(model.snapshot)
	model.selected = workstreamRowKey(container.ID)
	model.restoreSelection()
	selected := model.selected
	baseList, baseDetail := model.listWidth(), model.detailWidth()

	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: 'g', Mod: tea.ModCtrl}))
	model = updated.(Model)
	header := ansi.Strip(model.renderHeader())
	if !model.resizeMode || !strings.Contains(header, "RESIZE ←/→") {
		t.Fatalf("Ctrl-G header = %q, resizeMode = %v; want RESIZE ←/→", header, model.resizeMode)
	}
	if footer := ansi.Strip(model.renderComposer()); !strings.Contains(footer, "← wider preview") {
		t.Fatalf("split resize footer missing horizontal hint: %q", footer)
	}

	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyLeft}))
	model = updated.(Model)
	if model.listWidth() != baseList-splitResizeStep || model.detailWidth() != baseDetail+splitResizeStep {
		t.Fatalf("split resize left = list %d detail %d, want %d/%d",
			model.listWidth(), model.detailWidth(), baseList-splitResizeStep, baseDetail+splitResizeStep)
	}
	if model.selected != selected || model.inputValue() != "" {
		t.Fatal("dashboard resize mutated selection or composer")
	}

	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight, Mod: tea.ModShift}))
	model = updated.(Model)
	if got, want := model.listWidth(), baseList-splitResizeStep+splitResizeFastStep; got != want {
		t.Fatalf("Shift-Right list width = %d, want %d", got, want)
	}

	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: 'r', Text: "r"}))
	model = updated.(Model)
	if model.listWidth() != baseList || model.detailWidth() != baseDetail {
		t.Fatal("resize reset did not restore automatic 50/50 split")
	}

	// Up/Down are non-layout keys in side-by-side mode, so they exit resize
	// mode and keep their normal navigation meaning.
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model = updated.(Model)
	if model.resizeMode || model.selected == selected {
		t.Fatalf("Down in split resize mode = resizeMode %v selected %q", model.resizeMode, model.selected)
	}
}

func TestResizeModeFallsBackToStackedOnNarrowTerminals(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 80, 30
	container := testWorkstream("018f0000-0000-4000-8000-000000000063", "Core", []string{"/tmp"}, time.Now())
	model.snapshot.Workstreams = []workstream.Workstream{container}
	model.setSnapshot(model.snapshot)
	model.selected = workstreamRowKey(container.ID)
	model.restoreSelection()
	selected := model.selected
	baseDetails, baseList := model.detailHeight(), model.listHeight()

	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: 'g', Mod: tea.ModCtrl}))
	model = updated.(Model)
	header := ansi.Strip(model.renderHeader())
	if !model.resizeMode || !strings.Contains(header, "RESIZE ↑/↓") {
		t.Fatalf("Ctrl-G narrow header = %q, resizeMode = %v; want RESIZE ↑/↓", header, model.resizeMode)
	}
	if footer := ansi.Strip(model.renderComposer()); !strings.Contains(footer, "↑ bigger preview") {
		t.Fatalf("stacked resize footer missing vertical hint: %q", footer)
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyUp}))
	model = updated.(Model)
	if model.detailHeight() != baseDetails+1 || model.listHeight() != baseList-1 {
		t.Fatalf("stacked resize = details %d list %d, want %d/%d", model.detailHeight(), model.listHeight(), baseDetails+1, baseList-1)
	}
	if model.selected != selected || model.inputValue() != "" {
		t.Fatal("stacked resize mutated selection or composer")
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: 'r', Text: "r"}))
	model = updated.(Model)
	if model.detailHeight() != baseDetails || model.listHeight() != baseList {
		t.Fatal("resize reset did not restore automatic stacked sizing")
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	model = updated.(Model)
	if model.resizeMode {
		t.Fatal("Escape did not close resize mode")
	}
}

func TestResizeModeClampsSafelyAcrossTerminalAndComposerSizes(t *testing.T) {
	for _, size := range []struct{ width, height int }{{20, 8}, {80, 24}} {
		model, _ := newTestModel("/tmp", shepherd.BackendCodex)
		model.width, model.height = size.width, size.height
		model.resizeMode = true
		for range 100 {
			model.resizeLowerPane(1)
		}
		if model.detailHeight() < 0 || model.listHeight() < 2 {
			t.Fatalf("grown stacked split at %dx%d = list %d detail %d", size.width, size.height, model.listHeight(), model.detailHeight())
		}
		for range 200 {
			model.resizeLowerPane(-1)
		}
		if model.detailHeight() != 0 {
			t.Fatalf("shrunk stacked detail at %dx%d = %d, want 0", size.width, size.height, model.detailHeight())
		}
		model.insertText("one\ntwo\nthree\nfour\nfive")
		assertViewFits(t, model.View().Content, size.width, size.height)
	}
	for _, size := range []struct{ width, height int }{{splitLayoutMinWidth, 24}, {120, 50}, {200, 30}} {
		model, _ := newTestModel("/tmp", shepherd.BackendCodex)
		model.width, model.height = size.width, size.height
		model.resizeMode = true
		for range 200 {
			model.resizeSplit(splitResizeStep)
		}
		if model.detailWidth() < splitMinDetailWidth || model.listWidth()+splitDividerWidth+model.detailWidth() != size.width {
			t.Fatalf("grown split at %dx%d = list %d detail %d", size.width, size.height, model.listWidth(), model.detailWidth())
		}
		for range 200 {
			model.resizeSplit(-splitResizeStep)
		}
		if model.listWidth() < splitMinListWidth || model.listWidth()+splitDividerWidth+model.detailWidth() != size.width {
			t.Fatalf("shrunk split at %dx%d = list %d detail %d", size.width, size.height, model.listWidth(), model.detailWidth())
		}
		model.insertText("one\ntwo\nthree\nfour\nfive")
		assertViewFits(t, model.View().Content, size.width, size.height)
	}
}

func TestResizeUsesVisibleHeightAfterTerminalShrinks(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 80, 50
	for range 100 {
		model.resizeLowerPane(1)
	}
	model.height = 24
	before := model.detailHeight()
	model.resizeLowerPane(-1)
	if got, want := model.detailHeight(), max(0, before-1); got != want {
		t.Fatalf("stacked resize after terminal shrink = %d, want %d", got, want)
	}
}

func TestSplitResizeUsesVisibleWidthAfterTerminalShrinks(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 200, 30
	for range 200 {
		model.resizeSplit(splitResizeStep)
	}
	model.width = 120
	before := model.listWidth()
	model.resizeSplit(-splitResizeStep)
	if got, want := model.listWidth(), before-splitResizeStep; got != want {
		t.Fatalf("split resize after terminal shrink = %d, want %d", got, want)
	}
}

func TestResizeUsesVisibleHeightAfterComposerExpands(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 80, 30
	for range 100 {
		model.resizeLowerPane(1)
	}
	model.insertText("one\ntwo\nthree\nfour\nfive")
	before := model.detailHeight()
	model.resizeLowerPane(-1)
	if got, want := model.detailHeight(), max(0, before-1); got != want {
		t.Fatalf("stacked resize after composer growth = %d, want %d", got, want)
	}
}

func TestSplitLayoutRendersListBesidePreviewWithDivider(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 120, 24
	now := time.Now()
	container := testWorkstream("018f0000-0000-4000-8000-00000000006b", "SplitWS", []string{"/tmp/project"}, now)
	session := testDurableSession("018f0000-0000-4000-8000-00000000006c", container.ID, shepherd.BackendClaude, "Build vertical split", "/tmp/project", now)
	model.setSnapshot(control.Snapshot{Workstreams: []workstream.Workstream{container}, Sessions: []control.Session{session}})
	model.selected = sessionRowKey(session)
	model.restoreSelection()
	model.previewID = session.ID
	model.preview = "preview-sentinel-line"

	layout := model.dashboardLayout()
	if !layout.split {
		t.Fatal("120-column dashboard did not use split layout")
	}
	if layout.list.height != layout.detail.height || layout.list.height != model.dashboardAvailableHeight() {
		t.Fatalf("split heights = list %d detail %d available %d", layout.list.height, layout.detail.height, model.dashboardAvailableHeight())
	}
	if diff := layout.list.width - layout.detail.width; diff < -1 || diff > 1 {
		t.Fatalf("default split is not ~50/50: list %d detail %d", layout.list.width, layout.detail.width)
	}

	view := model.View().Content
	assertViewFits(t, view, model.width, model.height)
	lines := strings.Split(view, "\n")
	bodyLines := lines[dashboardListTop : dashboardListTop+layout.list.height]
	foundList, foundPreview := false, false
	for index, raw := range bodyLines {
		plain := ansi.Strip(raw)
		if got := ansi.StringWidth(raw); got != model.width {
			t.Fatalf("body line %d width = %d, want %d: %q", index, got, model.width, plain)
		}
		left := ansi.Cut(plain, 0, layout.divider)
		divider := ansi.Cut(plain, layout.divider, layout.divider+1)
		right := ansi.Cut(plain, layout.divider+1, model.width)
		if divider != "│" {
			t.Fatalf("body line %d missing vertical divider at col %d: %q", index, layout.divider, plain)
		}
		if strings.Contains(left, "SplitWS") {
			foundList = true
		}
		if strings.Contains(right, "preview-sentinel-line") {
			foundPreview = true
		}
	}
	if !foundList || !foundPreview {
		t.Fatalf("split body missing left=%v or right=%v:\n%s", foundList, foundPreview, ansi.Strip(view))
	}
}

func TestLayoutThresholdSwitchesBetweenStackedAndSplit(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.height = 24

	model.width = splitLayoutMinWidth - 1
	narrow := model.dashboardLayout()
	if narrow.split || narrow.divider != -1 || narrow.detail.y != narrow.list.y+narrow.list.height {
		t.Fatalf("width %d layout = %+v, want stacked", model.width, narrow)
	}

	model.width = splitLayoutMinWidth
	wide := model.dashboardLayout()
	if !wide.split || wide.divider != wide.list.width || wide.detail.y != wide.list.y {
		t.Fatalf("width %d layout = %+v, want split", model.width, wide)
	}
}

func TestSplitLayoutClipsANSIStylesAcrossDivider(t *testing.T) {
	left := fitPaneLine("\x1b[41m"+strings.Repeat("styled ", 20), 25)
	if got := ansi.StringWidth(left); got != 25 {
		t.Fatalf("clipped width = %d, want 25", got)
	}
	if !strings.HasSuffix(left, ansi.ResetStyle) {
		t.Fatalf("clipped ANSI line did not close its escape sequence: %q", left)
	}

	short := fitPaneLine("\x1b[41mhi", 10)
	if got := ansi.StringWidth(short); got != 10 {
		t.Fatalf("padded ANSI width = %d, want 10", got)
	}
	resetAt := strings.Index(short, ansi.ResetStyle)
	if resetAt < 0 || !strings.HasSuffix(short, strings.Repeat(" ", 8)) {
		t.Fatalf("unclosed ANSI sequence bled into trailing padding: %q", short)
	}
}

func TestSplitLayoutPgDownStepsByFullListHeight(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 120, 24
	model.settings.ListStyle = "classic"
	now := time.Now()
	container := testWorkstream("018f0000-0000-4000-8000-00000000006d", "Long", []string{"/tmp"}, now)
	model.snapshot.Workstreams = []workstream.Workstream{container}
	for index := 0; index < 30; index++ {
		id := "session-pg-" + string(rune('a'+index%26)) + string(rune('0'+index/26))
		model.snapshot.Sessions = append(model.snapshot.Sessions, testDurableSession(id, container.ID, shepherd.BackendCodex, "task", "/tmp", now))
	}
	model.setSnapshot(model.snapshot)
	model.selected = workstreamRowKey(container.ID)
	model.restoreSelection()

	expectedStep := model.listHeight() - 1
	if expectedStep <= model.defaultListHeight() {
		t.Fatalf("split list step %d did not grow beyond stacked default %d", expectedStep, model.defaultListHeight())
	}
	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyPgDown}))
	model = updated.(Model)
	if model.cursor != expectedStep {
		t.Fatalf("PgDown cursor = %d, want %d", model.cursor, expectedStep)
	}
}

func TestSplitLayoutWrapsDetailsAndWorkstreamRowsToPaneWidth(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 100, 24
	now := time.Now()
	container := testWorkstream("018f0000-0000-4000-8000-00000000006e", strings.Repeat("LongWorkstreamName", 5), []string{"/tmp"}, now)
	session := testDurableSession("018f0000-0000-4000-8000-00000000006f", container.ID, shepherd.BackendCodex, "task", "/tmp", now)
	model.setSnapshot(control.Snapshot{Workstreams: []workstream.Workstream{container}, Sessions: []control.Session{session}})
	model.selected = sessionRowKey(session)
	model.restoreSelection()
	model.previewID = session.ID
	model.preview = "alpha beta gamma delta epsilon zeta eta theta iota kappa lambda mu nu xi omicron pi rho sigma tau"

	detailWidth := model.detailWidth()
	detailLines := strings.Split(model.renderDetails(), "\n")
	wrapped := 0
	for _, line := range detailLines {
		if got := ansi.StringWidth(line); got > detailWidth {
			t.Fatalf("detail line width %d exceeded pane width %d: %q", got, detailWidth, ansi.Strip(line))
		}
		if strings.Contains(ansi.Strip(line), "alpha") || strings.Contains(ansi.Strip(line), "sigma") {
			wrapped++
		}
	}
	if wrapped < 2 {
		t.Fatalf("long preview did not wrap within right pane width %d:\n%s", detailWidth, ansi.Strip(model.renderDetails()))
	}

	listWidth := model.listWidth()
	for _, line := range strings.Split(model.renderWorkstreams(), "\n") {
		if got := ansi.StringWidth(line); got > listWidth {
			t.Fatalf("list line width %d exceeded pane width %d: %q", got, listWidth, ansi.Strip(line))
		}
	}
	assertViewFits(t, model.View().Content, model.width, model.height)
}

func TestNonLayoutKeyLeavesResizeModeAndKeepsItsMeaning(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.resizeMode = true
	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: 'x', Text: "x"}))
	model = updated.(Model)
	if model.resizeMode || model.inputValue() != "x" {
		t.Fatalf("printable key after resize = mode %v input %q", model.resizeMode, model.inputValue())
	}

	model.clearInput()
	model.resizeMode = true
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, Mod: tea.ModShift}))
	model = updated.(Model)
	if model.resizeMode || model.inputValue() != "\n" {
		t.Fatalf("Shift-Enter after resize = mode %v input %q", model.resizeMode, model.inputValue())
	}
}

// Ctrl-T carries both halves of a move: it marks on a session row and completes
// on a workstream row, so the cursor is free to travel in between.
func TestCtrlTMarksASessionAndMovesItToTheSelectedWorkstream(t *testing.T) {
	model, controller := newTestModel("/tmp", shepherd.BackendCodex)
	now := time.Now()
	core := testWorkstream("018f0000-0000-4000-8000-000000000038", "Core", []string{"/tmp/core"}, now)
	web := testWorkstream("018f0000-0000-4000-8000-000000000039", "Web", []string{"/tmp/web"}, now)
	member := testDurableSession("018f0000-0000-4000-8000-00000000003a", core.ID, shepherd.BackendCodex, "member", "/tmp/core", now)
	model.setSnapshot(control.Snapshot{Workstreams: []workstream.Workstream{core, web}, Sessions: []control.Session{member}})
	model.selected = sessionRowKey(member)
	model.restoreSelection()

	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: 't', Mod: tea.ModCtrl}))
	model = updated.(Model)
	if cmd != nil || model.markedSession != member.ID {
		t.Fatalf("Ctrl-T on a session did not mark it: marked=%q cmd=%v", model.markedSession, cmd != nil)
	}

	model.selected = workstreamRowKey(web.ID)
	model.restoreSelection()
	updated, cmd = model.Update(tea.KeyPressMsg(tea.Key{Code: 't', Mod: tea.ModCtrl}))
	model = updated.(Model)
	if cmd == nil {
		t.Fatal("Ctrl-T on the destination did not produce a move command")
	}
	message := cmd()
	if controller.movedSession != member.ID || controller.movedTarget != web.ID {
		t.Fatalf("move = session %q target %q", controller.movedSession, controller.movedTarget)
	}
	updated, _ = model.Update(message)
	model = updated.(Model)
	if model.markedSession != "" {
		t.Fatalf("a completed move left the mark behind: %q", model.markedSession)
	}
}

func TestCtrlTOnTheSameSessionCancelsTheMark(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	now := time.Now()
	session := testDurableSession("018f0000-0000-4000-8000-00000000003e", "", shepherd.BackendCodex, "task", "/tmp", now)
	model.setSnapshot(control.Snapshot{Sessions: []control.Session{session}})
	model.selected = sessionRowKey(session)
	model.restoreSelection()

	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: 't', Mod: tea.ModCtrl}))
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: 't', Mod: tea.ModCtrl}))
	model = updated.(Model)
	if model.markedSession != "" {
		t.Fatalf("a second Ctrl-T did not cancel the mark: %q", model.markedSession)
	}

	// Esc releases it too, before it falls through to the Ungrouped reset.
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: 't', Mod: tea.ModCtrl}))
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	model = updated.(Model)
	if model.markedSession != "" {
		t.Fatalf("Esc did not cancel the mark: %q", model.markedSession)
	}
}

// Adoption stays explicit: an orphan has no durable record to move, so the
// shared chord issues a different command and refuses the synthetic inbox.
func TestCtrlTAdoptsAnOrphanIntoANamedWorkstreamOnly(t *testing.T) {
	model, controller := newTestModel("/tmp", shepherd.BackendCodex)
	now := time.Now()
	container := testWorkstream("018f0000-0000-4000-8000-00000000003f", "Core", []string{"/tmp"}, now)
	orphan := testOrphan("018f0000-0000-4000-8000-00000000003b", "/tmp", now)
	model.setSnapshot(control.Snapshot{Workstreams: []workstream.Workstream{container}, Orphans: []control.Session{orphan}})
	model.selected = sessionRowKey(orphan)
	model.restoreSelection()

	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: 't', Mod: tea.ModCtrl}))
	model = updated.(Model)
	if model.markedSession != orphan.ID {
		t.Fatalf("orphan was not marked: %q", model.markedSession)
	}

	model.selected = ungroupedKey
	model.restoreSelection()
	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: 't', Mod: tea.ModCtrl}))
	model = updated.(Model)
	if cmd != nil || !strings.Contains(model.errorText, "named workstream") {
		t.Fatalf("adopting into Ungrouped = command %v, error %q", cmd != nil, model.errorText)
	}

	model.busy = false
	model.selected = workstreamRowKey(container.ID)
	model.restoreSelection()
	_, cmd = model.Update(tea.KeyPressMsg(tea.Key{Code: 't', Mod: tea.ModCtrl}))
	if cmd == nil {
		t.Fatal("Ctrl-T on a named workstream did not adopt the orphan")
	}
	_ = cmd()
	if controller.adoptSession != orphan.ID || controller.adoptTarget != container.ID {
		t.Fatalf("adoption = session %q target %q", controller.adoptSession, controller.adoptTarget)
	}
}

func TestCreatedWorkstreamBecomesTheDashboardSelection(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendClaude)
	now := time.Now()
	destination := testWorkstream("018f0000-0000-4000-8000-000000000074", "First project", []string{"/tmp"}, now)

	updated, _ := model.Update(workstreamMsg{action: "create", item: destination})
	model = updated.(Model)
	model.snapshot.Workstreams = []workstream.Workstream{destination}
	model.setSnapshot(model.snapshot)
	model.restoreSelection()
	if model.selected != workstreamRowKey(destination.ID) {
		t.Fatalf("post-create selection = %q, want the new workstream", model.selected)
	}
	if model.launchWorkstreamID() != destination.ID {
		t.Fatalf("composer launch target = %q, want the new workstream", model.launchWorkstreamID())
	}
}

func TestSettingsAndHelpViewsStayWithinTerminal(t *testing.T) {
	for _, size := range []struct{ width, height int }{{1, 12}, {2, 12}, {8, 12}, {20, 12}, {40, 15}, {80, 24}, {120, 40}} {
		model, _ := newTestModel("/tmp", shepherd.BackendCodex)
		model.width, model.height = size.width, size.height
		model.screen = screenSettings
		assertViewFits(t, model.View().Content, size.width, size.height)
		model.screen, model.overlay = screenDashboard, overlayHelp
		assertViewFits(t, model.View().Content, size.width, size.height)
	}
}

func TestSelectedRowsRemainValidAtNarrowWidths(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	now := time.Now()
	container := testWorkstream("018f0000-0000-4000-8000-000000000053", "Narrow", []string{"/tmp"}, now)
	session := testDurableSession("018f0000-0000-4000-8000-000000000054", container.ID, shepherd.BackendCodex, "narrow row", "/tmp", now)
	model.setSnapshot(control.Snapshot{Workstreams: []workstream.Workstream{container}, Sessions: []control.Session{session}})
	model.height = 12

	for width := 1; width <= 20; width++ {
		model.width = width
		for _, key := range []string{workstreamRowKey(container.ID), sessionRowKey(session)} {
			model.selected = key
			model.restoreSelection()
			assertViewFits(t, model.View().Content, width, model.height)
		}
	}
}

func TestTopBarNamesEveryView(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 100, 30

	assertMode := func(name string, content string) {
		t.Helper()
		first := strings.Split(ansi.Strip(content), "\n")[0]
		if !strings.Contains(first, name) {
			t.Fatalf("top bar %q does not name mode %q", first, name)
		}
	}
	assertMode("DASHBOARD", model.View().Content)
	model.screen = screenSettings
	assertMode("SETTINGS", model.View().Content)
	model.screen, model.overlay = screenDashboard, overlayHelp
	assertMode("HELP", model.View().Content)
}

func TestDetailPaneShowsWorkstreamNotesAndArtifactTree(t *testing.T) {
	artifactDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(artifactDir, "notes.md"), []byte("Ship the smallest useful version.\nThen dogfood it."), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(artifactDir, "docs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(artifactDir, "docs", "plan.md"), []byte("plan"), 0o600); err != nil {
		t.Fatal(err)
	}

	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 100, 30
	container := testWorkstream("018f0000-0000-4000-8000-000000000054", "Payments", []string{"/tmp"}, time.Now())
	container.ArtifactDir = artifactDir
	session := testDurableSession("018f0000-0000-4000-8000-000000000055", container.ID, shepherd.BackendCodex, "member", "/tmp", time.Now())
	model.setSnapshot(control.Snapshot{Workstreams: []workstream.Workstream{container}, Sessions: []control.Session{session}})
	model.selected = workstreamRowKey(container.ID)
	model.restoreSelection()

	cmd := model.artifactContextCmd(true)
	if cmd == nil {
		t.Fatal("selecting a named workstream did not request artifact context")
	}
	updated, _ := model.Update(cmd())
	model = updated.(Model)
	plain := ansi.Strip(model.View().Content)
	for _, want := range []string{"Payments", "NOTES", "Ship the smallest useful version.", "FILES", "docs/", "plan.md"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("dashboard detail pane is missing %q:\n%s", want, plain)
		}
	}

	// A session resolves to its parent workstream, so moving between a group and
	// its members must not cost another filesystem read.
	model.selected = sessionRowKey(session)
	model.restoreSelection()
	if cmd := model.artifactContextCmd(false); cmd != nil {
		t.Fatal("moving to a session in the same workstream re-read artifact context")
	}
	assertViewFits(t, model.View().Content, model.width, model.height)

	// A session row hands the pane back to its terminal preview.
	model.previewID, model.preview = session.ID, "terminal tail"
	if detail := ansi.Strip(model.renderDetails()); strings.Contains(detail, "NOTES") {
		t.Fatalf("a selected session still rendered workstream notes: %q", detail)
	}
}

// The artifact cache is keyed on the selection, so an external write under a
// stationary cursor is invisible until F3 forces the re-read. That is the whole
// reason F3 survives the organizer it used to open.
func TestF3RefreshPicksUpAnExternalNotesWrite(t *testing.T) {
	artifactDir := t.TempDir()
	notesPath := filepath.Join(artifactDir, "notes.md")
	if err := os.WriteFile(notesPath, []byte("before agent edit"), 0o600); err != nil {
		t.Fatal(err)
	}
	model, controller := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 100, 30
	container := testWorkstream("018f0000-0000-4000-8000-000000000022", "Refresh", []string{"/tmp"}, time.Now())
	container.ArtifactDir = artifactDir
	controller.snapshot = control.Snapshot{Workstreams: []workstream.Workstream{container}}
	model.setSnapshot(controller.snapshot)
	model.selected = workstreamRowKey(container.ID)
	model.restoreSelection()
	initial := model.artifactContextCmd(true)
	if initial == nil {
		t.Fatal("initial context read was not requested")
	}
	updated, _ := model.Update(initial())
	model = updated.(Model)
	if model.artifactContext.snapshot.Notes != "before agent edit" {
		t.Fatalf("initial notes = %q", model.artifactContext.snapshot.Notes)
	}
	if err := os.WriteFile(notesPath, []byte("after agent edit"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Without F3 the cached read stands, because the selection never moved.
	if cmd := model.artifactContextCmd(false); cmd != nil {
		t.Fatal("a stationary cursor re-read the artifact context on its own")
	}

	updated, refresh := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyF3}))
	model = updated.(Model)
	if refresh == nil {
		t.Fatal("F3 did not force an artifact context refresh")
	}
	for _, message := range collectMessages(refresh) {
		updated, _ = model.Update(message)
		model = updated.(Model)
	}
	if model.artifactContext.snapshot.Notes != "after agent edit" {
		t.Fatalf("refreshed notes = %q", model.artifactContext.snapshot.Notes)
	}
}

func TestLargeContextPaneGivesNotesAndTreeMoreRoom(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 100, 40
	container := testWorkstream("018f0000-0000-4000-8000-000000000064", "Deep context", []string{"/tmp"}, time.Now())
	model.snapshot.Workstreams = []workstream.Workstream{container}
	model.setSnapshot(model.snapshot)
	model.selected = workstreamRowKey(container.ID)
	model.restoreSelection()

	tree := make([]artifactTreeEntry, 12)
	for index := range tree {
		tree[index] = artifactTreeEntry{Name: "artifact-" + string(rune('a'+index)), Depth: 1, Regular: true}
	}
	model.artifactContext.snapshot = artifactContextSnapshot{
		WorkstreamID: container.ID,
		ArtifactDir:  container.ArtifactDir,
		Notes:        strings.Repeat("one useful note line\n", 12),
		NotesStatus:  artifactNotesReady,
		Tree:         tree,
	}
	// Ctrl-G grows the pane; the split inside it should follow.
	for range 100 {
		model.resizeLowerPane(1)
	}
	lines := model.renderWorkstreamArtifacts(container, model.detailWidth(), model.detailHeight())
	filesIndex := -1
	for index, line := range lines {
		if strings.Contains(ansi.Strip(line), "FILES") {
			filesIndex = index
			break
		}
	}
	if filesIndex <= 4 {
		t.Fatalf("notes received only %d rows, want more than a three-row cap", filesIndex)
	}
	if treeRows := len(lines) - filesIndex - 1; treeRows <= 4 {
		t.Fatalf("artifact tree received only %d rows", treeRows)
	}
}

func TestArtifactContextIgnoresStaleSelectionRead(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	first := testWorkstream("018f0000-0000-4000-8000-000000000058", "First", []string{"/tmp"}, time.Now())
	first.ArtifactDir = t.TempDir()
	second := testWorkstream("018f0000-0000-4000-8000-000000000059", "Second", []string{"/tmp"}, time.Now())
	second.ArtifactDir = t.TempDir()
	model.snapshot.Workstreams = []workstream.Workstream{first, second}
	model.setSnapshot(model.snapshot)
	model.selected = workstreamRowKey(first.ID)
	model.restoreSelection()

	firstCmd := model.artifactContextCmd(true)
	model.selectRowKey(workstreamRowKey(second.ID))
	secondCmd := model.artifactContextCmd(false)
	if firstCmd == nil || secondCmd == nil {
		t.Fatal("selection changes did not produce distinct artifact reads")
	}
	updated, _ := model.Update(firstCmd())
	model = updated.(Model)
	if model.artifactContext.snapshot.WorkstreamID == first.ID {
		t.Fatal("stale first-workstream context replaced the current selection")
	}
	updated, _ = model.Update(secondCmd())
	model = updated.(Model)
	if model.artifactContext.snapshot.WorkstreamID != second.ID {
		t.Fatalf("current context = %q, want %q", model.artifactContext.snapshot.WorkstreamID, second.ID)
	}
}

func TestArtifactContextRetriesSelectionWhoseStaleReadCompletedElsewhere(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	first := testWorkstream("018f0000-0000-4000-8000-00000000005a", "First", []string{"/tmp"}, time.Now())
	first.ArtifactDir = t.TempDir()
	second := testWorkstream("018f0000-0000-4000-8000-00000000005b", "Second", []string{"/tmp"}, time.Now())
	second.ArtifactDir = t.TempDir()
	model.snapshot.Workstreams = []workstream.Workstream{first, second}
	model.setSnapshot(model.snapshot)
	model.selected = workstreamRowKey(first.ID)
	model.restoreSelection()

	firstCmd := model.artifactContextCmd(true)
	updated, _ := model.Update(firstCmd())
	model = updated.(Model)
	if model.artifactContext.snapshot.WorkstreamID != first.ID {
		t.Fatalf("cached context = %q, want %q", model.artifactContext.snapshot.WorkstreamID, first.ID)
	}

	model.selectRowKey(workstreamRowKey(second.ID))
	staleSecondCmd := model.artifactContextCmd(false)
	if staleSecondCmd == nil {
		t.Fatal("selecting the second workstream did not begin a context read")
	}
	model.selectRowKey(workstreamRowKey(first.ID))
	if cmd := model.artifactContextCmd(false); cmd != nil {
		t.Fatal("returning to cached first context unexpectedly re-read it")
	}
	if model.artifactContext.loadingKey != "" {
		t.Fatalf("abandoned second read remains marked loading: %q", model.artifactContext.loadingKey)
	}

	updated, _ = model.Update(staleSecondCmd())
	model = updated.(Model)
	model.selectRowKey(workstreamRowKey(second.ID))
	retryCmd := model.artifactContextCmd(false)
	if retryCmd == nil {
		t.Fatal("stale second completion permanently suppressed its retry")
	}
	updated, _ = model.Update(retryCmd())
	model = updated.(Model)
	if model.artifactContext.snapshot.WorkstreamID != second.ID {
		t.Fatalf("retried context = %q, want %q", model.artifactContext.snapshot.WorkstreamID, second.ID)
	}
}

func TestSnapshotFetchesAreSingleFlightAndRejectLateOlderCompletion(t *testing.T) {
	model, controller := newTestModel("/tmp", shepherd.BackendCodex)
	firstCmd := model.requestSnapshot()
	if firstCmd == nil {
		t.Fatal("first snapshot request did not start")
	}
	firstGeneration := model.snapshotFetch.activeGeneration
	if cmd := model.requestSnapshot(); cmd != nil || !model.snapshotFetch.queued {
		t.Fatalf("overlapping snapshot request was not coalesced: cmd=%v queued=%v", cmd != nil, model.snapshotFetch.queued)
	}

	controller.snapshot = control.Snapshot{StatePath: "older"}
	firstResult := firstCmd()
	firstMessage, ok := firstResult.(snapshotMsg)
	if !ok {
		t.Fatalf("first snapshot command returned %T", firstResult)
	}
	updated, secondCmd := model.Update(firstMessage)
	model = updated.(Model)
	if secondCmd == nil || model.snapshotFetch.activeGeneration <= firstGeneration {
		t.Fatalf("queued snapshot did not start: generation=%d first=%d", model.snapshotFetch.activeGeneration, firstGeneration)
	}

	controller.snapshot = control.Snapshot{StatePath: "newer"}
	secondResult := secondCmd()
	secondMessage, ok := secondResult.(snapshotMsg)
	if !ok {
		t.Fatalf("second snapshot command returned %T", secondResult)
	}
	updated, _ = model.Update(secondMessage)
	model = updated.(Model)
	if model.snapshot.StatePath != "newer" {
		t.Fatalf("current snapshot = %q, want newer", model.snapshot.StatePath)
	}

	firstMessage.snapshot.StatePath = "late older"
	updated, _ = model.Update(firstMessage)
	model = updated.(Model)
	if model.snapshot.StatePath != "newer" {
		t.Fatalf("late older snapshot replaced newer state: %q", model.snapshot.StatePath)
	}
}

func TestPreviewFetchesAreSingleFlightAndRejectLateOlderCompletion(t *testing.T) {
	model, controller := newTestModel("/tmp", shepherd.BackendCodex)
	session := testDurableSession("018f0000-0000-4000-8000-00000000005c", "", shepherd.BackendCodex, "preview", "/tmp", time.Now())
	model.snapshot.Sessions = []control.Session{session}
	model.setSnapshot(model.snapshot)
	model.selected = sessionRowKey(session)
	model.restoreSelection()

	controller.captureText = "older preview"
	firstCmd := model.requestPreview(session.ID)
	if firstCmd == nil {
		t.Fatal("first preview request did not start")
	}
	firstGeneration := model.previewFetch.activeGeneration
	if cmd := model.requestPreview(session.ID); cmd != nil || model.previewFetch.queuedID != session.ID {
		t.Fatalf("overlapping preview request was not coalesced: cmd=%v queued=%q", cmd != nil, model.previewFetch.queuedID)
	}
	firstResult := firstCmd()
	firstMessage, ok := firstResult.(previewMsg)
	if !ok {
		t.Fatalf("first preview command returned %T", firstResult)
	}
	updated, secondCmd := model.Update(firstMessage)
	model = updated.(Model)
	if secondCmd == nil || model.previewFetch.activeGeneration <= firstGeneration {
		t.Fatalf("queued preview did not start: generation=%d first=%d", model.previewFetch.activeGeneration, firstGeneration)
	}

	controller.captureText = "newer preview"
	secondResult := secondCmd()
	secondMessage, ok := secondResult.(previewMsg)
	if !ok {
		t.Fatalf("second preview command returned %T", secondResult)
	}
	updated, _ = model.Update(secondMessage)
	model = updated.(Model)
	if model.preview != "newer preview" {
		t.Fatalf("current preview = %q, want newer preview", model.preview)
	}

	firstMessage.text = "late older preview"
	updated, _ = model.Update(firstMessage)
	model = updated.(Model)
	if model.preview != "newer preview" {
		t.Fatalf("late older preview replaced newer output: %q", model.preview)
	}
}

func TestPreviewCompletionDoesNotReviveOutputForUnavailableSession(t *testing.T) {
	model, controller := newTestModel("/tmp", shepherd.BackendCodex)
	session := testDurableSession("018f0000-0000-4000-8000-00000000005d", "", shepherd.BackendCodex, "preview", "/tmp", time.Now())
	model.snapshot.Sessions = []control.Session{session}
	model.setSnapshot(model.snapshot)
	model.selected = sessionRowKey(session)
	model.restoreSelection()
	controller.captureText = "stale live output"
	previewCmd := model.requestPreview(session.ID)
	if previewCmd == nil {
		t.Fatal("live session preview did not start")
	}

	unavailable := session
	unavailable.Runtime = nil
	unavailable.Status = control.StatusStopped
	controller.snapshot = control.Snapshot{Sessions: []control.Session{unavailable}}
	snapshotCmd := model.requestSnapshot()
	snapshotResult := snapshotCmd()
	snapshotMessage, ok := snapshotResult.(snapshotMsg)
	if !ok {
		t.Fatalf("snapshot command returned %T", snapshotResult)
	}
	updated, _ := model.Update(snapshotMessage)
	model = updated.(Model)
	if model.preview != "" || model.previewID != "" {
		t.Fatalf("unavailable snapshot retained preview %q for %q", model.preview, model.previewID)
	}

	previewResult := previewCmd()
	previewMessage, ok := previewResult.(previewMsg)
	if !ok {
		t.Fatalf("preview command returned %T", previewResult)
	}
	updated, _ = model.Update(previewMessage)
	model = updated.(Model)
	if model.preview != "" || model.previewID != "" {
		t.Fatalf("late preview revived unavailable output %q for %q", model.preview, model.previewID)
	}
}

func TestListViewportKeepsSelectedSessionVisible(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 60, 12
	now := time.Now()
	container := testWorkstream("018f0000-0000-4000-8000-000000000050", "Many", []string{"/tmp"}, now)
	model.snapshot.Workstreams = []workstream.Workstream{container}
	for index := 0; index < 18; index++ {
		id := "session-" + string(rune('a'+index))
		model.snapshot.Sessions = append(model.snapshot.Sessions, testDurableSession(id, container.ID, shepherd.BackendNoAgent, "task "+id, "/tmp", now))
	}
	model.setSnapshot(model.snapshot)
	last := model.snapshot.Sessions[len(model.snapshot.Sessions)-1]
	model.selectRowKey(sessionRowKey(last))
	content := ansi.Strip(model.renderWorkstreams())
	if !strings.Contains(content, "task "+last.ID) {
		t.Fatalf("selected session is outside the list viewport:\n%s", content)
	}
	assertViewFits(t, model.View().Content, model.width, model.height)
}

func TestQuestionMarkHelpDoesNotStealComposerText(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 80, 24
	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: '?', Text: "?"}))
	model = updated.(Model)
	if model.overlay != overlayHelp {
		t.Fatal("? on an empty composer did not open help")
	}
	plain := ansi.Strip(strings.Join(model.helpContentLines(), "\n"))
	for _, want := range []string{"local command center", "Nouns", "Workstream", "Orphaned", "Ctrl-G", "Shift-↑"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("help is missing %q:\n%s", want, plain)
		}
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	model = updated.(Model)
	model.insertText("why")
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: '?', Text: "?"}))
	model = updated.(Model)
	if model.overlay == overlayHelp || model.inputValue() != "why?" {
		t.Fatalf("printable ? changed mode/input: overlay=%v input=%q", model.overlay, model.inputValue())
	}
}

func TestHelpPanelScrolls(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height, model.overlay = 50, 12, overlayHelp
	before := ansi.Strip(model.renderHelp())
	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyPgDown}))
	model = updated.(Model)
	after := ansi.Strip(model.renderHelp())
	if model.helpOffset == 0 || before == after {
		t.Fatal("PageDown did not scroll help")
	}
	assertViewFits(t, model.View().Content, model.width, model.height)
}

func TestOpeningHelpCancelsDestructiveConfirmations(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	session := testDurableSession("018f0000-0000-4000-8000-000000000054", "", shepherd.BackendCodex, "finished", "/tmp", time.Now())
	session.Runtime = nil
	session.Status = control.StatusStopped
	model.snapshot.Sessions = []control.Session{session}
	model.setSnapshot(model.snapshot)
	model.selected = sessionRowKey(session)
	model.restoreSelection()
	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: 'x', Mod: tea.ModCtrl}))
	model = updated.(Model)
	if model.confirmDelete != session.ID {
		t.Fatal("delete confirmation was not armed")
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyF1}))
	model = updated.(Model)
	if model.confirmDelete != "" || model.overlay != overlayHelp {
		t.Fatal("opening help did not cancel the destructive confirmation")
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	model = updated.(Model)
	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: 'x', Mod: tea.ModCtrl}))
	model = updated.(Model)
	if cmd != nil || model.confirmDelete != session.ID {
		t.Fatal("Ctrl-X after help did not require a fresh confirmation")
	}
}

func TestConfiguredComposerKeysDriveActions(t *testing.T) {
	model, controller := newTestModel("/tmp", shepherd.BackendCodex)
	model.settings.ComposerKeys = config.ComposerKeys{Reply: "ctrl+shift+n", CycleRunner: "f6", CycleRoot: "alt+r"}
	session := testDurableSession("018f0000-0000-4000-8000-000000000054", "", shepherd.BackendCodex, "original", "/tmp", time.Now())
	model.snapshot.Sessions = []control.Session{session}
	model.setSnapshot(model.snapshot)
	model.selected = sessionRowKey(session)
	model.restoreSelection()

	// Rebound away from Space: Space is now ordinary text, so typing it in reply
	// mode inserts a space and pins the selected live session instead of opening
	// the new-session composer.
	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	model = updated.(Model)
	if !model.inReplyMode() || model.replyTarget != session.ID {
		t.Fatalf("rebound Space switched composer mode: mode=%v target=%q", model.composerMode, model.replyTarget)
	}
	if model.inputValue() != " " {
		t.Fatalf("rebound Space did not fall through to text: %q", model.inputValue())
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	model = updated.(Model)

	// Configured Ctrl-Shift-N toggles into new-session mode on an empty composer.
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: 'n', Text: "N", Mod: tea.ModCtrl | tea.ModShift}))
	model = updated.(Model)
	if !model.inNewSessionMode() {
		t.Fatalf("configured Ctrl-Shift-N did not open new-session mode: %v", model.composerMode)
	}

	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model = updated.(Model)
	if model.backend != shepherd.BackendCodex {
		t.Fatal("default Tab still cycled runner after rebinding")
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyF6}))
	model = updated.(Model)
	if model.backend != shepherd.BackendClaude {
		t.Fatal("configured F6 did not cycle runner")
	}

	// Pressing Ctrl-Shift-N again on an empty composer returns to reply mode.
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: 'n', Text: "N", Mod: tea.ModCtrl | tea.ModShift}))
	model = updated.(Model)
	if !model.inReplyMode() {
		t.Fatalf("configured Ctrl-Shift-N did not return to reply mode: %v", model.composerMode)
	}
	model.insertText("follow up")
	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = updated.(Model)
	if cmd == nil {
		t.Fatal("Enter did not commit the reply")
	}
	updated, _ = model.Update(cmd())
	model = updated.(Model)
	if controller.sentSession != session.ID || controller.sentText != "follow up" {
		t.Fatalf("send = session %q text %q", controller.sentSession, controller.sentText)
	}
}

// The whole point of choosing the destination first is that the commit key is
// unambiguous: Enter replies by default, or starts a session after switching to
// the new-session composer.
func TestEnterCommitsToWhicheverDestinationTheComposerShows(t *testing.T) {
	model, controller := newTestModel("/tmp", shepherd.BackendCodex)
	session := testDurableSession("018f0000-0000-4000-8000-000000000055", "", shepherd.BackendCodex, "original", "/tmp", time.Now())
	model.snapshot.Sessions = []control.Session{session}
	model.setSnapshot(model.snapshot)
	model.selected = sessionRowKey(session)
	model.restoreSelection()

	// Default mode is reply: typing pins the selected live session and Enter sends.
	model.insertText("reply me")
	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = updated.(Model)
	if cmd == nil {
		t.Fatal("Enter did not send in default reply mode")
	}
	updated, _ = model.Update(cmd())
	model = updated.(Model)
	if controller.sentSession != session.ID || controller.sentText != "reply me" {
		t.Fatalf("send = session %q text %q", controller.sentSession, controller.sentText)
	}
	if controller.startRequest.Prompt != "" {
		t.Fatalf("the reply also started a session: %q", controller.startRequest.Prompt)
	}

	// Space on an empty composer switches to new-session mode without leaking a space.
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	model = updated.(Model)
	if !model.inNewSessionMode() || len(model.input) != 0 {
		t.Fatalf("Space on empty composer = mode %v input %q", model.composerMode, model.inputValue())
	}
	model.insertText("start me")
	updated, cmd = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = updated.(Model)
	if cmd == nil {
		t.Fatal("Enter did not start a session from new-session mode")
	}
	updated, _ = model.Update(cmd())
	model = updated.(Model)
	if controller.startRequest.Prompt != "start me" {
		t.Fatalf("start = %q, want %q", controller.startRequest.Prompt, "start me")
	}
	if !model.inReplyMode() {
		t.Fatalf("starting a session did not return composer to reply mode: %v", model.composerMode)
	}
}

// In reply mode with an empty draft the destination follows selection freely.
func TestReplyTargetFollowsSelectionWhileDraftIsEmpty(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 120, 24
	now := time.Now()
	first := testDurableSession("018f0000-0000-4000-8000-000000000051", "", shepherd.BackendCodex, "alpha task", "/tmp", now)
	second := testDurableSession("018f0000-0000-4000-8000-000000000052", "", shepherd.BackendClaude, "beta task", "/tmp", now)
	model.setSnapshot(control.Snapshot{Sessions: []control.Session{first, second}})
	model.selected = sessionRowKey(first)
	model.restoreSelection()

	if !model.inReplyMode() || model.replyTarget != "" || model.selectionLocked() {
		t.Fatalf("initial reply state = mode %v target %q locked %v", model.composerMode, model.replyTarget, model.selectionLocked())
	}
	prefix := ansi.Strip(model.composerPrefix())
	if !strings.Contains(prefix, "↳ reply "+format.ShortID(first.ID)) || !strings.Contains(prefix, "alpha task") {
		t.Fatalf("first prefix = %q, want first session", prefix)
	}

	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model = updated.(Model)
	if selected, ok := model.selectedSession(); !ok || selected.ID != second.ID {
		t.Fatalf("Down did not move selection in empty reply mode: %q", model.selected)
	}
	prefix = ansi.Strip(model.composerPrefix())
	if !strings.Contains(prefix, "↳ reply "+format.ShortID(second.ID)) || !strings.Contains(prefix, "beta task") {
		t.Fatalf("second prefix = %q, want second session", prefix)
	}
}

// Typing the first character or pasting in reply mode pins the selection and
// locks navigation until the draft is cleared or discarded.
func TestReplyModeLocksTheSelection(t *testing.T) {
	model, controller := newTestModel("/tmp", shepherd.BackendCodex)
	now := time.Now()
	first := testDurableSession("018f0000-0000-4000-8000-000000000056", "", shepherd.BackendCodex, "first", "/tmp", now)
	second := testDurableSession("018f0000-0000-4000-8000-000000000057", "", shepherd.BackendCodex, "second", "/tmp", now)
	model.snapshot.Sessions = []control.Session{first, second}
	model.setSnapshot(model.snapshot)
	model.selected = sessionRowKey(first)
	model.restoreSelection()

	// Typing a single character pins and locks navigation.
	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: 'f', Text: "f"}))
	model = updated.(Model)
	if model.replyTarget != first.ID || !model.selectionLocked() {
		t.Fatalf("first keystroke did not pin and lock: target=%q locked=%v", model.replyTarget, model.selectionLocked())
	}
	model.insertText("or the first one")

	for _, key := range []tea.Key{
		{Code: tea.KeyDown},
		{Code: tea.KeyUp},
		{Code: tea.KeyPgDown},
		{Code: tea.KeyPgUp},
		{Code: tea.KeyDown, Mod: tea.ModAlt},
	} {
		updated, _ = model.Update(tea.KeyPressMsg(key))
		model = updated.(Model)
		if selected, ok := model.selectedSession(); !ok || selected.ID != first.ID {
			t.Fatalf("%v moved the selection away from the reply target", key.Code)
		}
	}
	if !strings.Contains(model.notice, format.ShortID(first.ID)) {
		t.Fatalf("locked navigation did not say why: %q", model.notice)
	}

	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = updated.(Model)
	if cmd == nil {
		t.Fatal("Enter did not send")
	}
	_ = cmd()
	if controller.sentSession != first.ID || controller.sentText != "for the first one" {
		t.Fatalf("send = session %q text %q, want %q", controller.sentSession, controller.sentText, first.ID)
	}

	// Pasting into an empty reply composer also pins and locks.
	model.clearInput()
	model.replyTarget = ""
	model.busy = false
	updated, _ = model.Update(tea.PasteMsg{Content: "pasted reply"})
	model = updated.(Model)
	if model.replyTarget != first.ID || !model.selectionLocked() {
		t.Fatalf("paste did not pin and lock: target=%q locked=%v", model.replyTarget, model.selectionLocked())
	}
}

// Clearing the draft back to empty releases the pin so navigation works again,
// and a multiline draft still gets its own vertical motion while locked.
func TestSelectionUnlocksAfterLeavingReplyMode(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	now := time.Now()
	first := testDurableSession("018f0000-0000-4000-8000-00000000005c", "", shepherd.BackendCodex, "first", "/tmp", now)
	second := testDurableSession("018f0000-0000-4000-8000-00000000005d", "", shepherd.BackendCodex, "second", "/tmp", now)
	model.snapshot.Sessions = []control.Session{first, second}
	model.setSnapshot(model.snapshot)
	model.selected = sessionRowKey(first)
	model.restoreSelection()

	// Backspacing the draft back to empty releases the pin and unlocks navigation.
	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: 'x', Text: "x"}))
	model = updated.(Model)
	if model.replyTarget != first.ID || !model.selectionLocked() {
		t.Fatalf("typing did not pin: target=%q locked=%v", model.replyTarget, model.selectionLocked())
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyBackspace}))
	model = updated.(Model)
	if model.replyTarget != "" || model.selectionLocked() {
		t.Fatalf("backspacing draft to empty kept lock: target=%q locked=%v", model.replyTarget, model.selectionLocked())
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model = updated.(Model)
	if selected, ok := model.selectedSession(); !ok || selected.ID != second.ID {
		t.Fatal("clearing draft with Backspace did not restore list navigation")
	}

	// Multiline draft keeps Up/Down cursor motion, and Esc discards and unlocks.
	model.selected = sessionRowKey(first)
	model.restoreSelection()
	model.insertText("line one\nline two")
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyUp}))
	model = updated.(Model)
	if selected, ok := model.selectedSession(); !ok || selected.ID != first.ID {
		t.Fatal("multiline Up moved the selection instead of the cursor")
	}

	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model = updated.(Model)
	if selected, ok := model.selectedSession(); !ok || selected.ID != second.ID {
		t.Fatal("Esc in reply mode did not restore list navigation")
	}
}

// A delivered reply clears the draft and releases the pin so navigation works
// again, while staying in reply mode for the next follow-up.
func TestADeliveredReplyReleasesItsTarget(t *testing.T) {
	model, controller := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 100, 24
	session := testDurableSession("018f0000-0000-4000-8000-000000000061", "", shepherd.BackendCodex, "original", "/tmp", time.Now())
	model.snapshot.Sessions = []control.Session{session}
	model.setSnapshot(model.snapshot)
	model.selected = sessionRowKey(session)
	model.restoreSelection()

	model.insertText("reply me")
	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = updated.(Model)
	if cmd == nil {
		t.Fatal("Enter did not send from reply mode")
	}
	updated, _ = model.Update(cmd())
	model = updated.(Model)
	if controller.sentSession != session.ID || controller.sentText != "reply me" {
		t.Fatalf("send = session %q text %q", controller.sentSession, controller.sentText)
	}
	if model.replyTarget != "" || model.selectionLocked() {
		t.Fatalf("the composer stayed pinned after sending: target=%q locked=%v", model.replyTarget, model.selectionLocked())
	}
	if len(model.input) != 0 {
		t.Fatalf("the sent draft survived: %q", model.inputValue())
	}
	if !model.inReplyMode() {
		t.Fatalf("composer left reply mode after sending: %v", model.composerMode)
	}
	plain := ansi.Strip(model.View().Content)
	if !strings.Contains(plain, "↳ reply "+format.ShortID(session.ID)) {
		t.Fatalf("composer did not stay in reply mode following selection:\n%s", plain)
	}
}

// A refused send leaves the message undelivered, so the destination and the
// text both have to survive for the retry the user is about to make.
func TestAFailedReplyKeepsItsTargetAndDraft(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 100, 24
	session := testDurableSession("018f0000-0000-4000-8000-000000000062", "", shepherd.BackendCodex, "original", "/tmp", time.Now())
	model.snapshot.Sessions = []control.Session{session}
	model.setSnapshot(model.snapshot)
	model.selected = sessionRowKey(session)
	model.restoreSelection()

	model.insertText("reply me")
	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = updated.(Model)
	updated, _ = model.Update(sendMsg{id: session.ID, err: errors.New("tmux refused the keys")})
	model = updated.(Model)
	if model.replyTarget != session.ID {
		t.Fatalf("a failed send released the target: %q", model.replyTarget)
	}
	if model.inputValue() != "reply me" {
		t.Fatalf("a failed send cleared the draft: %q", model.inputValue())
	}
}

// Space toggles an empty composer into new-session mode and back to reply mode,
// while remaining ordinary text once a draft has begun.
func TestSpaceTogglesNewSessionModeAndBack(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 100, 24
	session := testDurableSession("018f0000-0000-4000-8000-000000000058", "", shepherd.BackendClaude, "original", "/tmp", time.Now())
	model.setSnapshot(control.Snapshot{Sessions: []control.Session{session}})
	model.selected = sessionRowKey(session)
	model.restoreSelection()

	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	model = updated.(Model)
	if !model.inNewSessionMode() || len(model.input) != 0 {
		t.Fatalf("first Space = mode %v input %q, want empty new-session mode", model.composerMode, model.inputValue())
	}
	if prefix := ansi.Strip(model.composerPrefix()); !strings.Contains(prefix, string(shepherd.BackendCodex)+" · ") {
		t.Fatalf("new-session prefix = %q", prefix)
	}

	// Space again while empty returns to reply mode.
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	model = updated.(Model)
	if !model.inReplyMode() || len(model.input) != 0 {
		t.Fatalf("second Space = mode %v input %q, want empty reply mode", model.composerMode, model.inputValue())
	}

	// Once text is present, Space is ordinary text in both modes.
	model.insertText("hello")
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	model = updated.(Model)
	if !model.inReplyMode() || model.inputValue() != "hello " {
		t.Fatalf("Space mid-reply = mode %v input %q", model.composerMode, model.inputValue())
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	model = updated.(Model)
	model.insertText("new")
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	model = updated.(Model)
	if !model.inNewSessionMode() || model.inputValue() != "new " {
		t.Fatalf("Space mid-new-session = mode %v input %q", model.composerMode, model.inputValue())
	}
}

// Esc in reply mode discards the draft and releases the pin while staying in
// reply mode. In new-session mode, Esc clears a draft and a subsequent Esc on
// the empty new-session composer returns to reply mode.
func TestEscapeBehaviorInReplyAndNewSessionModes(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 100, 24
	session := testDurableSession("018f0000-0000-4000-8000-000000000058", "", shepherd.BackendClaude, "original", "/tmp", time.Now())
	model.snapshot.Sessions = []control.Session{session}
	model.setSnapshot(model.snapshot)
	model.selected = sessionRowKey(session)
	model.restoreSelection()

	// Reply mode: Esc discards draft, releases pin, stays in reply mode.
	model.insertText("drafting")
	if plain := ansi.Strip(model.View().Content); !strings.Contains(plain, "reply "+format.ShortID(session.ID)) {
		t.Fatalf("composer does not name its reply target:\n%s", plain)
	}
	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	model = updated.(Model)
	if !model.inReplyMode() || model.replyTarget != "" || len(model.input) != 0 || cmd != nil {
		t.Fatalf("Esc in reply mode = mode %v target %q input %q", model.composerMode, model.replyTarget, model.inputValue())
	}
	if plain := ansi.Strip(model.View().Content); !strings.Contains(plain, "↳ reply "+format.ShortID(session.ID)) {
		t.Fatalf("Esc did not stay in reply mode:\n%s", plain)
	}

	// New-session mode: first Esc clears draft, second Esc on empty returns to reply mode.
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	model = updated.(Model)
	model.insertText("launch task")
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	model = updated.(Model)
	if !model.inNewSessionMode() || len(model.input) != 0 {
		t.Fatalf("Esc with new-session draft = mode %v input %q", model.composerMode, model.inputValue())
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	model = updated.(Model)
	if !model.inReplyMode() {
		t.Fatalf("Esc on empty new-session composer did not return to reply mode: %v", model.composerMode)
	}

	// Organize edits (Ctrl-N / Ctrl-R / Ctrl-O) return to reply mode when canceled or finished.
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: 'n', Mod: tea.ModCtrl}))
	model = updated.(Model)
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	model = updated.(Model)
	if !model.inReplyMode() || model.composerEdit != composerEditNone {
		t.Fatalf("canceling Ctrl-N from new-session mode did not return to reply mode: mode=%v edit=%v", model.composerMode, model.composerEdit)
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: 'r', Mod: tea.ModCtrl}))
	model = updated.(Model)
	updated, _ = model.Update(sessionTitleMsg{id: session.ID, title: "Updated"})
	model = updated.(Model)
	if !model.inReplyMode() || model.composerEdit != composerEditNone {
		t.Fatalf("finishing Ctrl-R did not return to reply mode: mode=%v edit=%v", model.composerMode, model.composerEdit)
	}
}

// Esc never quits. With an empty composer it parks the cursor on Ungrouped, so
// a mashed Esc is a reset rather than an exit.
func TestEscapeResetsToUngroupedInsteadOfQuitting(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 100, 24
	now := time.Now()
	container := testWorkstream("018f0000-0000-4000-8000-00000000005e", "Core", []string{"/tmp"}, now)
	model.setSnapshot(control.Snapshot{Workstreams: []workstream.Workstream{container}})
	model.selected = workstreamRowKey(container.ID)
	model.restoreSelection()

	for range 3 {
		updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
		model = updated.(Model)
		if cmd != nil {
			if message := cmd(); message != nil {
				if _, quit := message.(tea.QuitMsg); quit {
					t.Fatal("Esc quit the dashboard")
				}
			}
		}
		if model.selected != ungroupedKey {
			t.Fatalf("Esc did not park on Ungrouped: %q", model.selected)
		}
	}
}

// A dead target cannot receive the draft, so the prefix must stop promising it,
// and Enter must refuse with an error without spawning a new session.
func TestReplyModeReleasesATargetThatStopped(t *testing.T) {
	model, controller := newTestModel("/tmp", shepherd.BackendCodex)
	session := testDurableSession("018f0000-0000-4000-8000-000000000059", "", shepherd.BackendCodex, "original", "/tmp", time.Now())
	model.snapshot.Sessions = []control.Session{session}
	model.setSnapshot(model.snapshot)
	model.selected = sessionRowKey(session)
	model.restoreSelection()
	model.insertText("follow up before exit")
	if model.replyTarget != session.ID {
		t.Fatalf("typing did not pin target: %q", model.replyTarget)
	}

	// Target dies before Enter (without snapshot refresh clearing the pin first):
	// Enter refuses with an error and spawns nothing.
	stopped := session
	stopped.Runtime = nil
	stopped.Status = control.StatusExited
	direct := model
	direct.setSnapshot(control.Snapshot{Sessions: []control.Session{stopped}, StatePath: "/tmp/shepherd-test-state.json"})
	updated, cmd := direct.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	direct = updated.(Model)
	if cmd != nil || !strings.Contains(direct.errorText, "no longer live") || !direct.inReplyMode() {
		t.Fatalf("dead-target Enter = cmd:%v err:%q mode:%v", cmd != nil, direct.errorText, direct.composerMode)
	}
	if controller.startRequest.Prompt != "" || controller.sentText != "" {
		t.Fatalf("dead-target Enter dispatched start=%q send=%q", controller.startRequest.Prompt, controller.sentText)
	}

	// Snapshot refresh observing the death releases the pin, keeps reply mode,
	// and a subsequent Enter still refuses without spawning.
	model.snapshotFetch.generation, model.snapshotFetch.activeGeneration = 1, 1
	updated, _ = model.Update(snapshotMsg{
		generation: 1,
		snapshot:   control.Snapshot{Sessions: []control.Session{stopped}, StatePath: "/tmp/shepherd-test-state.json"},
	})
	model = updated.(Model)
	if model.replyTarget != "" || !model.inReplyMode() {
		t.Fatalf("snapshot death = target %q mode %v", model.replyTarget, model.composerMode)
	}
	if !strings.Contains(model.notice, "reply target ended") {
		t.Fatalf("notice = %q; want it to explain the released target", model.notice)
	}
	updated, cmd = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = updated.(Model)
	if cmd != nil || model.errorText == "" || controller.startRequest.Prompt != "" {
		t.Fatalf("Enter after target death = cmd:%v err:%q start:%q", cmd != nil, model.errorText, controller.startRequest.Prompt)
	}
}

// With no live session selected (workstream row, exited, or unavailable session),
// reply mode states so plainly, still allows typing, and refuses Enter with an
// error without ever falling through to spawning a new session.
func TestReplyModeRefusesEnterOnNonLiveSelectionWithoutSpawning(t *testing.T) {
	now := time.Now()
	container := testWorkstream("018f0000-0000-4000-8000-000000000060", "Core", []string{"/tmp"}, now)
	exited := testDurableSession("018f0000-0000-4000-8000-00000000006a", container.ID, shepherd.BackendCodex, "done", "/tmp", now)
	exited.Runtime = nil
	exited.Status = control.StatusExited
	unavailable := testDurableSession("018f0000-0000-4000-8000-00000000006b", container.ID, shepherd.BackendClaude, "lost", "/tmp", now)
	unavailable.Runtime = nil
	unavailable.Status = control.StatusUnavailable

	cases := []struct {
		name string
		row  string
	}{
		{name: "workstream", row: workstreamRowKey(container.ID)},
		{name: "exited session", row: sessionRowKey(exited)},
		{name: "unavailable session", row: sessionRowKey(unavailable)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			model, controller := newTestModel("/tmp", shepherd.BackendCodex)
			model.width, model.height = 120, 24
			model.setSnapshot(control.Snapshot{
				Workstreams: []workstream.Workstream{container},
				Sessions:    []control.Session{exited, unavailable},
			})
			model.selected = tc.row
			model.restoreSelection()

			prefix := ansi.Strip(model.composerPrefix())
			if !strings.Contains(prefix, "no live session selected") || !strings.Contains(prefix, "Space for new session") {
				t.Fatalf("prefix = %q, want plain no-live-session prompt", prefix)
			}

			updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: 'h', Text: "h"}))
			model = updated.(Model)
			model.insertText("ello")
			if model.inputValue() != "hello" {
				t.Fatalf("typing on non-live row failed: %q", model.inputValue())
			}

			updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
			model = updated.(Model)
			if cmd != nil {
				t.Fatal("Enter on non-live selection in reply mode dispatched a command")
			}
			if !strings.Contains(model.errorText, "no live session") {
				t.Fatalf("error = %q, want no live session refusal", model.errorText)
			}
			if controller.startRequest.Prompt != "" || controller.sentText != "" {
				t.Fatalf("non-live Enter spawned=%q sent=%q", controller.startRequest.Prompt, controller.sentText)
			}
		})
	}
}

// Enter is no longer overloaded, so cycling is safe mid-draft in new-session
// mode — while reply mode refuses runner/root cycling with an explanation.
func TestCycleKeysWorkWhileTheComposerHasText(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	now := time.Now()
	container := testWorkstream("018f0000-0000-4000-8000-000000000061", "Multi repo", []string{"/tmp/api", "/tmp/web"}, now)
	model.setSnapshot(control.Snapshot{Workstreams: []workstream.Workstream{container}})
	model.selected = workstreamRowKey(container.ID)
	model.restoreSelection()

	// Reply mode keeps runner and root fixed to the target session.
	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model = updated.(Model)
	if model.backend != shepherd.BackendCodex || !strings.Contains(model.notice, "Space") {
		t.Fatalf("Tab in reply mode = backend %q notice %q", model.backend, model.notice)
	}

	// Switch to new-session mode and cycle mid-draft.
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	model = updated.(Model)
	model.insertText("half a thought")

	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model = updated.(Model)
	if model.backend != shepherd.BackendClaude {
		t.Fatalf("Tab did not cycle the runner mid-draft: %q", model.backend)
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab, Mod: tea.ModShift}))
	model = updated.(Model)
	if got := model.launchRoot(); got != "/tmp/web" {
		t.Fatalf("Shift-Tab did not cycle the root mid-draft: %q", got)
	}
	if model.inputValue() != "half a thought" {
		t.Fatalf("cycling disturbed the draft: %q", model.inputValue())
	}
}

func TestSettingsRendersComposerBindings(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height, model.screen = 80, 24, screenSettings
	model.settings.ComposerKeys = config.ComposerKeys{Reply: "ctrl+n", CycleRunner: "f6", CycleRoot: "alt+r"}
	plain := ansi.Strip(model.View().Content)
	for _, want := range []string{"composer keys", "Enter", "Ctrl+N", "new session composer", "F6", "Alt+R"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("settings view is missing %q:\n%s", want, plain)
		}
	}
}

func TestSmallSettingsPaneScrollsToLaunchCommands(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height, model.screen = 40, 15, screenSettings
	if strings.Contains(ansi.Strip(model.View().Content), "launch commands") {
		t.Fatal("test fixture no longer needs scrolling")
	}
	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnd}))
	model = updated.(Model)
	plain := ansi.Strip(model.View().Content)
	if !strings.Contains(plain, "launch commands") || !strings.Contains(plain, "codex") {
		t.Fatalf("settings did not scroll to launch commands:\n%s", plain)
	}
}

func TestCtrlXStopsRuntimeBeforeDeletingDurableRecord(t *testing.T) {
	model, controller := newTestModel("/tmp", shepherd.BackendCodex)
	session := testDurableSession("018f0000-0000-4000-8000-000000000060", "", shepherd.BackendCodex, "cleanup", "/tmp", time.Now())
	model.snapshot.Sessions = []control.Session{session}
	model.setSnapshot(model.snapshot)
	model.selected = sessionRowKey(session)
	model.restoreSelection()

	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: 'x', Mod: tea.ModCtrl}))
	model = updated.(Model)
	if cmd != nil || model.confirmStop != session.ID {
		t.Fatal("first Ctrl-X did not arm runtime stop")
	}
	updated, cmd = model.Update(tea.KeyPressMsg(tea.Key{Code: 'x', Mod: tea.ModCtrl}))
	model = updated.(Model)
	if cmd == nil {
		t.Fatal("second Ctrl-X did not stop runtime")
	}
	_ = cmd()
	if controller.stopped != session.ID || controller.deleted != "" {
		t.Fatalf("cleanup called stop=%q delete=%q", controller.stopped, controller.deleted)
	}

	session.Runtime = nil
	session.Status = control.StatusStopped
	model.busy = false
	model.confirmStop = ""
	model.snapshot.Sessions = []control.Session{session}
	model.setSnapshot(model.snapshot)
	updated, cmd = model.Update(tea.KeyPressMsg(tea.Key{Code: 'x', Mod: tea.ModCtrl}))
	model = updated.(Model)
	if cmd != nil || model.confirmDelete != session.ID {
		t.Fatal("first Ctrl-X did not arm durable record deletion")
	}
	_, cmd = model.Update(tea.KeyPressMsg(tea.Key{Code: 'x', Mod: tea.ModCtrl}))
	if cmd == nil {
		t.Fatal("second Ctrl-X did not delete durable record")
	}
	_ = cmd()
	if controller.deleted != session.ID {
		t.Fatalf("deleted session = %q", controller.deleted)
	}
}

func TestSettingsErrorsSurviveSnapshotRefresh(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height, model.screen = 80, 24, screenSettings
	updated, _ := model.Update(settingsMsg{err: context.DeadlineExceeded})
	model = updated.(Model)
	model.snapshotFetch.generation = 1
	model.snapshotFetch.activeGeneration = 1
	updated, _ = model.Update(snapshotMsg{generation: 1, snapshot: control.Snapshot{}})
	model = updated.(Model)
	if !strings.Contains(model.errorText, "deadline exceeded") {
		t.Fatalf("settings error was cleared by refresh: %q", model.errorText)
	}
}

func TestPastePreservesMultilineComposer(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	updated, _ := model.Update(tea.PasteMsg{Content: "first line\r\nsecond\tline\nthird"})
	if got := updated.(Model).inputValue(); got != "first line\nsecond\tline\nthird" {
		t.Fatalf("input = %q", got)
	}
}

func TestShiftEnterCreatesMultilineLaunch(t *testing.T) {
	model, controller := newTestModel("/tmp", shepherd.BackendCodex)
	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	model = updated.(Model)
	model.insertText("\tfirst line")
	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter, Mod: tea.ModShift}))
	model = updated.(Model)
	if cmd != nil || model.inputValue() != "\tfirst line\n" {
		t.Fatalf("Shift-Enter = input %q, command %v", model.inputValue(), cmd != nil)
	}
	model.insertText("second line")
	updated, cmd = model.Update(tea.KeyPressMsg(tea.Key{Code: 'j', Mod: tea.ModCtrl}))
	model = updated.(Model)
	if cmd != nil || model.inputValue() != "\tfirst line\nsecond line\n" {
		t.Fatalf("Ctrl-J = input %q, command %v", model.inputValue(), cmd != nil)
	}
	updated, cmd = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if cmd == nil {
		t.Fatal("Enter did not launch the multiline prompt")
	}
	_ = updated
	_ = cmd()
	if controller.startRequest.Prompt != "\tfirst line\nsecond line\n" {
		t.Fatalf("launch prompt = %q", controller.startRequest.Prompt)
	}
}

func TestMacComposerNavigation(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.insertText("alpha beta\ngamma delta")
	secondLine := len(splitGraphemes("alpha beta\n"))

	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyLeft, Mod: tea.ModSuper}))
	model = updated.(Model)
	if model.inputCursor != secondLine {
		t.Fatalf("Command-Left cursor = %d, want %d", model.inputCursor, secondLine)
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight, Mod: tea.ModAlt}))
	model = updated.(Model)
	if model.inputCursor != secondLine+len(splitGraphemes("gamma")) {
		t.Fatalf("Option-Right cursor = %d", model.inputCursor)
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: 'b', Mod: tea.ModAlt}))
	model = updated.(Model)
	if model.inputCursor != secondLine {
		t.Fatalf("legacy Option-Left cursor = %d, want %d", model.inputCursor, secondLine)
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight, Mod: tea.ModMeta}))
	model = updated.(Model)
	if model.inputCursor != secondLine+len(splitGraphemes("gamma")) {
		t.Fatalf("Meta Option-Right cursor = %d", model.inputCursor)
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight, Mod: tea.ModSuper}))
	model = updated.(Model)
	if model.inputCursor != len(model.input) {
		t.Fatalf("Command-Right cursor = %d, want %d", model.inputCursor, len(model.input))
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyUp, Mod: tea.ModSuper}))
	model = updated.(Model)
	if model.inputCursor != 0 {
		t.Fatalf("Command-Up cursor = %d", model.inputCursor)
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown, Mod: tea.ModSuper}))
	if updated.(Model).inputCursor != len(model.input) {
		t.Fatalf("Command-Down cursor = %d, want %d", updated.(Model).inputCursor, len(model.input))
	}
}

func TestMacComposerDeletionUsesLogicalLines(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.insertText("alpha beta\ngamma delta")
	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyBackspace, Mod: tea.ModSuper}))
	model = updated.(Model)
	if got := model.inputValue(); got != "alpha beta\n" {
		t.Fatalf("Command-Delete input = %q", got)
	}

	model.clearInput()
	model.insertText("alpha beta\ngamma delta")
	model.inputCursor = len(splitGraphemes("alpha beta\ngamma "))
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: 'u', Mod: tea.ModCtrl}))
	model = updated.(Model)
	if got := model.inputValue(); got != "alpha beta\ndelta" {
		t.Fatalf("Ctrl-U input = %q", got)
	}

	model.clearInput()
	model.insertText("alpha beta")
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyBackspace, Mod: tea.ModAlt}))
	if got := updated.(Model).inputValue(); got != "alpha " {
		t.Fatalf("Option-Delete input = %q", got)
	}

	model.clearInput()
	model.insertText("first\nsecond")
	model.inputCursor = len(splitGraphemes("first"))
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: 'k', Mod: tea.ModCtrl}))
	if got := updated.(Model).inputValue(); got != "firstsecond" {
		t.Fatalf("Ctrl-K at line end input = %q", got)
	}
}

func TestMultilineArrowsKeepPreferredColumnAndSelection(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.insertText("abcd\nx\nwxyz")
	model.inputCursor = len(splitGraphemes("abcd"))
	selected := model.selected
	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model = updated.(Model)
	if model.inputCursor != len(splitGraphemes("abcd\nx")) {
		t.Fatalf("first Down cursor = %d", model.inputCursor)
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model = updated.(Model)
	if model.inputCursor != len(model.input) {
		t.Fatalf("second Down cursor = %d, want %d", model.inputCursor, len(model.input))
	}
	if model.selected != selected {
		t.Fatalf("multiline navigation changed dashboard selection from %q to %q", selected, model.selected)
	}
}

func TestMultilineComposerViewportFollowsCursor(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 60, 12
	model.insertText("line 1\nline 2\nline 3\nline 4\nline 5\nline 6\nline 7")
	plain := ansi.Strip(model.View().Content)
	if !strings.Contains(plain, "  7 │ line 7") || strings.Contains(plain, "  2 │ line 2") {
		t.Fatalf("composer viewport did not follow the cursor:\n%s", plain)
	}
	assertViewFits(t, model.View().Content, model.width, model.height)
}

func TestComposerKeepsSpacesAndGraphemeClusters(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.insertText("a 👩🏽‍💻 e\u0301")
	if got := model.inputValue(); got != "a 👩🏽‍💻 e\u0301" {
		t.Fatalf("input = %q", got)
	}
	if got, want := len(splitGraphemes("👩🏽‍💻e\u0301")), 2; got != want {
		t.Fatalf("grapheme count = %d, want %d", got, want)
	}
}

func TestUntrustedMetadataCannotInjectTerminalEscapes(t *testing.T) {
	model, _ := newTestModel("/tmp/\x1b]52;c;cm9vdA==\x07root", shepherd.BackendCodex)
	model.width, model.height = 80, 24
	session := testDurableSession("018f0000-0000-4000-8000-000000000040", "", shepherd.BackendCodex, "safe\x1b]52;c;c2VjcmV0\x07task", "/tmp/\x1b[31mred\x1b[0m", time.Now())
	model.snapshot.Sessions = []control.Session{session}
	model.setSnapshot(model.snapshot)
	model.selected = sessionRowKey(session)
	model.restoreSelection()
	model.previewID, model.preview = session.ID, "preview\x1b]52;c;c2VjcmV0\x07"
	content := model.View().Content
	if strings.Contains(content, "\x1b]52") || strings.Contains(content, "c2VjcmV0") {
		t.Fatalf("view retained an OSC payload: %q", content)
	}
}

func newTestModel(root string, backend shepherd.Backend) (Model, *fakeController) {
	controller := &fakeController{snapshot: control.Snapshot{StatePath: "/tmp/shepherd-test-state.json"}}
	return New(controller, root, backend, config.Store{Path: "/tmp/shepherd-test-config.json"}, config.Default()), controller
}

func testWorkstream(id, name string, roots []string, now time.Time) workstream.Workstream {
	return workstream.Workstream{ID: id, Name: name, Roots: roots, ArtifactDir: "/tmp/artifacts/" + id, Revision: 1, CreatedAt: now, UpdatedAt: now}
}

func testDurableSession(id, workstreamID string, backend shepherd.Backend, prompt, root string, now time.Time) control.Session {
	runtime := shepherd.Session{ID: id, Name: "shepherd-" + id, PaneID: "%1", Backend: backend, Prompt: prompt, Root: root, CurrentPath: root, Status: shepherd.StatusLive, StartedAt: now.Add(-time.Minute), LastActivityAt: now}
	record := workstream.SessionRecord{ID: id, Backend: backend, InitialPrompt: prompt, InitialRoot: root, CreatedAt: now.Add(-time.Minute), Launch: workstream.LaunchIntent{Status: workstream.LaunchPending}}
	return control.Session{ID: id, Backend: backend, Prompt: prompt, Root: root, CreatedAt: record.CreatedAt, WorkstreamID: workstreamID, Status: control.StatusLive, Durable: true, Record: record, Runtime: &runtime}
}

func testOrphan(id, root string, now time.Time) control.Session {
	runtime := shepherd.Session{ID: id, Name: "shepherd-" + id, PaneID: "%2", Backend: shepherd.BackendNoAgent, Prompt: "legacy pane", Root: root, CurrentPath: root, Status: shepherd.StatusLive, StartedAt: now}
	return control.Session{ID: id, Backend: runtime.Backend, Prompt: runtime.Prompt, Root: root, CreatedAt: now, Status: control.StatusLive, Orphaned: true, Runtime: &runtime}
}

// collectMessages flattens a possibly batched command into the messages it
// produces, so a test can feed each one back through Update.
func collectMessages(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	message := cmd()
	batch, ok := message.(tea.BatchMsg)
	if !ok {
		return []tea.Msg{message}
	}
	var messages []tea.Msg
	for _, child := range batch {
		messages = append(messages, collectMessages(child)...)
	}
	return messages
}

func assertViewFits(t *testing.T, content string, width, height int) {
	t.Helper()
	if !utf8.ValidString(content) {
		t.Fatalf("view contains invalid UTF-8 at %dx%d: %q", width, height, content)
	}
	lines := strings.Split(content, "\n")
	if len(lines) > height {
		t.Fatalf("view has %d lines, terminal height %d\n%s", len(lines), height, ansi.Strip(content))
	}
	for index, line := range lines {
		if got := ansi.StringWidth(line); got > width {
			t.Fatalf("line %d width = %d, terminal width %d: %q", index, got, width, ansi.Strip(line))
		}
	}
}

// ctrlO is the roots chord. Roots are the one organize action with three verbs
// on one chord, so most of these tests are about the composer saying which of
// the three Enter is about to perform.
var ctrlO = tea.KeyPressMsg(tea.Key{Code: 'o', Mod: tea.ModCtrl})

func rootsModel(t *testing.T, roots ...string) (Model, *fakeController, workstream.Workstream) {
	t.Helper()
	model, controller := newTestModel("/tmp/cwd", shepherd.BackendCodex)
	now := time.Now()
	container := testWorkstream("018f0000-0000-4000-8000-0000000000c1", "Core", roots, now)
	model.setSnapshot(control.Snapshot{Workstreams: []workstream.Workstream{container}})
	model.selected = workstreamRowKey(container.ID)
	model.restoreSelection()
	return model, controller, container
}

func TestCtrlOOpensTheRootTheDashboardHasSelected(t *testing.T) {
	model, _, container := rootsModel(t, "/tmp/one", "/tmp/two")
	model.rootIndex[container.ID] = 1

	updated, _ := model.Update(ctrlO)
	model = updated.(Model)
	if model.composerEdit != composerEditRoot || model.inputValue() != "/tmp/two" {
		t.Fatalf("root edit = mode %v value %q, want the cycled root", model.composerEdit, model.inputValue())
	}
	if label := model.composerEditLabel(); label != "✎ root 2/2 · Core" {
		t.Fatalf("prefix = %q, want it to name which root Enter changes", label)
	}
}

// Add is the slot past the end rather than its own chord, so the walk has to
// reach it and say what it is.
func TestCtrlOWalksToAnAddSlotAndBackAround(t *testing.T) {
	model, _, _ := rootsModel(t, "/tmp/one", "/tmp/two")

	updated, _ := model.Update(ctrlO)
	model = updated.(Model)
	updated, _ = model.Update(ctrlO)
	model = updated.(Model)
	updated, _ = model.Update(ctrlO)
	model = updated.(Model)
	if model.inputValue() != "/tmp/cwd" {
		t.Fatalf("add slot value = %q, want the dashboard's own directory", model.inputValue())
	}
	if label := model.composerEditLabel(); label != "✎ new root · Core" {
		t.Fatalf("prefix = %q, want the add slot named", label)
	}

	updated, _ = model.Update(ctrlO)
	model = updated.(Model)
	if model.inputValue() != "/tmp/one" {
		t.Fatalf("the walk did not wrap back to the first root: %q", model.inputValue())
	}
}

func TestCtrlOAddsFromTheEmptySlotAndReplacesFromAFilledOne(t *testing.T) {
	model, controller, _ := rootsModel(t, "/tmp/one")

	updated, _ := model.Update(ctrlO)
	model = updated.(Model)
	model.input, model.inputCursor = splitGraphemes("/tmp/renamed"), 12
	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = updated.(Model)
	if cmd == nil {
		t.Fatal("editing a root produced no command")
	}
	message := cmd()
	if controller.replacedRootCurrent != "/tmp/one" || controller.replacedRootValue != "/tmp/renamed" {
		t.Fatalf("replace = %q → %q", controller.replacedRootCurrent, controller.replacedRootValue)
	}
	updated, _ = model.Update(message)
	model = updated.(Model)
	if model.composerEdit != composerEditNone {
		t.Fatal("a committed root edit left the composer open")
	}

	updated, _ = model.Update(ctrlO)
	model = updated.(Model)
	updated, _ = model.Update(ctrlO)
	model = updated.(Model)
	model.input, model.inputCursor = splitGraphemes("/tmp/extra"), 10
	_, cmd = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if cmd == nil {
		t.Fatal("adding a root produced no command")
	}
	cmd()
	if controller.addedRootValue != "/tmp/extra" {
		t.Fatalf("added root = %q", controller.addedRootValue)
	}
}

// Emptying a field is a quiet gesture for unregistering a directory, so it asks
// once before doing it.
func TestAnEmptyRootDraftAsksBeforeRemoving(t *testing.T) {
	model, controller, _ := rootsModel(t, "/tmp/one", "/tmp/two")

	updated, _ := model.Update(ctrlO)
	model = updated.(Model)
	model.clearInput()
	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = updated.(Model)
	if cmd != nil {
		t.Fatal("the first empty Enter removed a root without asking")
	}
	if !strings.Contains(model.notice, "Enter again") {
		t.Fatalf("notice = %q, want it to say a second press removes the root", model.notice)
	}

	_, cmd = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if cmd == nil {
		t.Fatal("the second empty Enter did not remove the root")
	}
	cmd()
	if controller.removedRootValue != "/tmp/one" {
		t.Fatalf("removed root = %q, want the slot that was open", controller.removedRootValue)
	}
}

// A workstream with no root cannot launch anything, and the validator rejects
// it, so the refusal belongs here where it can name the alternative.
func TestTheLastRootCannotBeRemoved(t *testing.T) {
	model, controller, _ := rootsModel(t, "/tmp/only")

	updated, _ := model.Update(ctrlO)
	model = updated.(Model)
	model.clearInput()
	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = updated.(Model)
	if cmd != nil || controller.removedRootValue != "" {
		t.Fatal("the only root was removed")
	}
	if !strings.Contains(model.errorText, "must keep one root") {
		t.Fatalf("error = %q, want it to say why and what to do instead", model.errorText)
	}
}

// An armed removal must not survive an unrelated commit, or a refused replace
// leaves the next empty Enter primed to delete with no second press.
func TestARefusedReplaceDisarmsAPendingRemoval(t *testing.T) {
	model, controller, _ := rootsModel(t, "/tmp/one", "/tmp/two")
	controller.replaceRootErr = errors.New("root is not a directory")

	updated, _ := model.Update(ctrlO)
	model = updated.(Model)
	model.clearInput()
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = updated.(Model)

	model.input, model.inputCursor = splitGraphemes("/tmp/nowhere"), 12
	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = updated.(Model)
	updated, _ = model.Update(cmd())
	model = updated.(Model)

	model.clearInput()
	_, cmd = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if cmd != nil {
		t.Fatal("a removal armed before a failed replace fired without asking again")
	}
}

// A root that another process removed while the composer was open must not be
// edited by position, or the edit lands on whichever root shifted into the slot.
func TestARootThatVanishedUnderTheEditIsRefused(t *testing.T) {
	model, controller, container := rootsModel(t, "/tmp/one", "/tmp/two")

	updated, _ := model.Update(ctrlO)
	model = updated.(Model)
	container.Roots = []string{"/tmp/two"}
	model.setSnapshot(control.Snapshot{Workstreams: []workstream.Workstream{container}})

	model.input, model.inputCursor = splitGraphemes("/tmp/three"), 10
	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = updated.(Model)
	if cmd != nil || controller.replacedRootValue != "" {
		t.Fatal("an edit committed against a root that is no longer registered")
	}
	if !strings.Contains(model.errorText, "no longer registered") {
		t.Fatalf("error = %q", model.errorText)
	}
}

// The chord is contextual like the others: a session row resolves to the
// workstream that owns it rather than refusing.
func TestCtrlOOnASessionEditsItsWorkstreamRoots(t *testing.T) {
	model, _ := newTestModel("/tmp/cwd", shepherd.BackendCodex)
	now := time.Now()
	container := testWorkstream("018f0000-0000-4000-8000-0000000000c2", "Core", []string{"/tmp/one"}, now)
	session := testDurableSession("018f0000-0000-4000-8000-0000000000c3", container.ID, shepherd.BackendCodex, "task", "/tmp/one", now)
	model.setSnapshot(control.Snapshot{Workstreams: []workstream.Workstream{container}, Sessions: []control.Session{session}})
	model.selected = sessionRowKey(session)
	model.restoreSelection()

	updated, _ := model.Update(ctrlO)
	model = updated.(Model)
	if model.composerEdit != composerEditRoot || model.composerEditTarget != container.ID {
		t.Fatalf("root edit target = %q, want the session's workstream", model.composerEditTarget)
	}
}

func TestCtrlOOnUngroupedExplainsItHasNoRoots(t *testing.T) {
	model, _ := newTestModel("/tmp/cwd", shepherd.BackendCodex)
	now := time.Now()
	session := testDurableSession("018f0000-0000-4000-8000-0000000000c4", "", shepherd.BackendCodex, "task", "/tmp", now)
	model.setSnapshot(control.Snapshot{Sessions: []control.Session{session}})
	model.selected = ungroupedKey
	model.restoreSelection()

	updated, _ := model.Update(ctrlO)
	model = updated.(Model)
	if model.composerEdit != composerEditNone {
		t.Fatal("Ungrouped opened a root editor; it is a synthetic inbox with no roots")
	}
	if !strings.Contains(model.errorText, "named workstream") {
		t.Fatalf("error = %q", model.errorText)
	}
}

// A reply's destination label carries a session id and a title. Inline it
// pushes the cursor across the terminal and a short message wraps for nothing.
func TestReplyModeGivesTheDraftItsOwnLine(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	now := time.Now()
	session := testDurableSession("018f0000-0000-4000-8000-0000000000c5", "", shepherd.BackendClaude, "the initial task", "/tmp", now)
	model.setSnapshot(control.Snapshot{Sessions: []control.Session{session}})
	model.width, model.height = 100, 30
	model.selected = sessionRowKey(session)
	model.restoreSelection()

	model.insertText("carry on")

	rows := model.renderComposerInput(model.composerPrefix())
	if len(rows) != 2 {
		t.Fatalf("composer rendered %d rows, want the label and the draft on separate lines", len(rows))
	}
	if !strings.Contains(ansi.Strip(rows[0]), "reply") || strings.Contains(ansi.Strip(rows[0]), "carry on") {
		t.Fatalf("first row = %q, want only the destination label", ansi.Strip(rows[0]))
	}
	if !strings.HasPrefix(strings.TrimRight(ansi.Strip(rows[1]), " "), "carry on") {
		t.Fatalf("second row = %q, want the draft to start the line", ansi.Strip(rows[1]))
	}
}

// In new-session mode the label is short, and naming the destination on the
// same line as the text is the whole point of the prefix.
func TestAnOrdinaryComposerKeepsItsLabelInline(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 100, 30
	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	model = updated.(Model)
	model.insertText("a new task")

	rows := model.renderComposerInput(model.composerPrefix())
	if len(rows) != 1 {
		t.Fatalf("composer rendered %d rows, want one", len(rows))
	}
	if !strings.Contains(ansi.Strip(rows[0]), "a new task") {
		t.Fatalf("row = %q, want the draft beside the label", ansi.Strip(rows[0]))
	}
}

// The extra row has to come out of the layout budget, or the list grows past
// the bottom of the terminal in reply mode.
func TestTheReplyLabelRowIsPaidForOutOfTheLayout(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	now := time.Now()
	session := testDurableSession("018f0000-0000-4000-8000-0000000000c6", "", shepherd.BackendCodex, "task", "/tmp", now)
	model.setSnapshot(control.Snapshot{Sessions: []control.Session{session}})
	model.width, model.height = 100, 30
	model.selected = sessionRowKey(session)
	model.restoreSelection()
	replying := model.dashboardAvailableHeight()

	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeySpace, Text: " "}))
	model = updated.(Model)
	if newSession := model.dashboardAvailableHeight(); replying != newSession-1 {
		t.Fatalf("available height = %d in reply mode, want %d (one less than new-session %d)", replying, newSession-1, newSession)
	}
}

// ctrlV is the archive chord. It is the one organize verb that takes a row off
// the dashboard, so most of these tests are about the presses that must not
// archive: the first one, the wrong row, and the one after something else was
// typed.
var ctrlV = tea.KeyPressMsg(tea.Key{Code: 'v', Mod: tea.ModCtrl})

// pressArchiveChord delivers one archive chord at a stated moment.
//
// The chord is gated on how long ago the previous one arrived, because a press
// that lands milliseconds after the arming one is a held key repeating rather
// than a decision. So a test that means "the user pressed it again" has to say
// when, and none of them depend on how fast the machine running them is.
func pressArchiveChord(t *testing.T, model Model, at time.Time) (Model, tea.Cmd) {
	t.Helper()
	model.now = func() time.Time { return at }
	updated, cmd := model.Update(ctrlV)
	return updated.(Model), cmd
}

func archiveModel(t *testing.T, sessions ...control.Session) (Model, *fakeController, workstream.Workstream) {
	t.Helper()
	model, controller := newTestModel("/tmp/cwd", shepherd.BackendCodex)
	container := testWorkstream("018f0000-0000-4000-8000-0000000000d1", "Core", []string{"/tmp/cwd"}, time.Now())
	for index := range sessions {
		sessions[index].WorkstreamID = container.ID
	}
	model.setSnapshot(control.Snapshot{Workstreams: []workstream.Workstream{container}, Sessions: sessions})
	model.selected = workstreamRowKey(container.ID)
	model.restoreSelection()
	return model, controller, container
}

func TestArchiveChordAsksBeforeItReachesTheCommandPlane(t *testing.T) {
	now := time.Now()
	live := testDurableSession("018f0000-0000-4000-8000-0000000000d2", "", shepherd.BackendCodex, "still working", "/tmp/cwd", now)
	stopped := testDurableSession("018f0000-0000-4000-8000-0000000000d3", "", shepherd.BackendClaude, "finished", "/tmp/cwd", now)
	stopped.Runtime, stopped.Status = nil, control.StatusStopped
	model, controller, container := archiveModel(t, live, stopped)

	model, cmd := pressArchiveChord(t, model, now)
	if cmd != nil {
		t.Fatal("the first archive chord dispatched a command")
	}
	if model.confirmArchive != container.ID {
		t.Fatalf("confirmArchive = %q, want %q", model.confirmArchive, container.ID)
	}
	if controller.archivedWorkstream != "" {
		t.Fatalf("an unconfirmed chord archived %q", controller.archivedWorkstream)
	}
	// The consequence a chord could otherwise hide: the member sessions are not
	// deleted and the live runtime is not stopped.
	for _, want := range []string{"Core", "2 sessions move to Ungrouped", "1 live keep running"} {
		if !strings.Contains(model.notice, want) {
			t.Fatalf("armed notice = %q, want it to mention %q", model.notice, want)
		}
	}

	model, cmd = pressArchiveChord(t, model, now.Add(time.Second))
	if cmd == nil {
		t.Fatal("the second archive chord did not dispatch")
	}
	if model.confirmArchive != "" {
		t.Fatal("the confirmation outlived the press that consumed it")
	}
	message := cmd()
	if controller.archivedWorkstream != container.ID {
		t.Fatalf("archived workstream = %q, want %q", controller.archivedWorkstream, container.ID)
	}
	updated, _ := model.Update(message)
	model = updated.(Model)
	for _, want := range []string{"Core", "Ungrouped"} {
		if !strings.Contains(model.notice, want) {
			t.Fatalf("completion notice = %q, want it to mention %q", model.notice, want)
		}
	}
	if model.selected != "" {
		t.Fatalf("selection = %q, want it released so the cursor follows the sessions to Ungrouped", model.selected)
	}
}

func TestArchiveChordAnswersToANamedWorkstreamRowOnly(t *testing.T) {
	now := time.Now()
	session := testDurableSession("018f0000-0000-4000-8000-0000000000d4", "", shepherd.BackendCodex, "task", "/tmp/cwd", now)
	orphan := testOrphan("018f0000-0000-4000-8000-0000000000d5", "/tmp/cwd", now)
	model, controller := newTestModel("/tmp/cwd", shepherd.BackendCodex)
	model.setSnapshot(control.Snapshot{Sessions: []control.Session{session}, Orphans: []control.Session{orphan}})

	for _, test := range []struct{ name, row, want string }{
		{"ungrouped", ungroupedKey, "cannot be archived"},
		{"session", sessionRowKey(session), "Ctrl-X is the session chord"},
		{"orphan header", orphanedKey, "adopt one with Ctrl-T"},
		{"orphan", sessionRowKey(orphan), "Ctrl-X is the session chord"},
	} {
		t.Run(test.name, func(t *testing.T) {
			model.selected = test.row
			model.restoreSelection()
			updated, cmd := model.Update(ctrlV)
			refused := updated.(Model)
			if cmd != nil || refused.confirmArchive != "" {
				t.Fatalf("%s armed an archive", test.name)
			}
			if !strings.Contains(refused.errorText, test.want) {
				t.Fatalf("error = %q, want it to mention %q", refused.errorText, test.want)
			}
		})
	}
	if controller.archivedWorkstream != "" {
		t.Fatalf("a row that is not a named workstream archived %q", controller.archivedWorkstream)
	}
}

// The gate has to be a gate rather than a delay: anything else the user does
// between the two presses means the second one is no longer a confirmation.
func TestAnythingElseDisarmsAPendingArchive(t *testing.T) {
	model, controller, container := archiveModel(t)

	updated, _ := model.Update(ctrlV)
	model = updated.(Model)
	if model.confirmArchive != container.ID {
		t.Fatal("the archive was not armed")
	}
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: 'a', Text: "a"}))
	model = updated.(Model)
	if model.confirmArchive != "" {
		t.Fatal("typing into the composer left the archive armed")
	}

	updated, cmd := model.Update(ctrlV)
	model = updated.(Model)
	if cmd != nil || model.confirmArchive != container.ID {
		t.Fatal("the chord after a disarm archived instead of asking again")
	}
	if controller.archivedWorkstream != "" {
		t.Fatalf("archived %q without a confirmed pair of presses", controller.archivedWorkstream)
	}
}

// Holding the chord down is the one way to satisfy a press-twice gate without
// deciding anything: past the terminal's repeat delay the key delivers arm and
// fire back to back, and archiving is irreversible.
//
// The fix stays a gate rather than becoming a timeout. Nothing expires — the
// arm below survives more than a second of repeats and then an hour of
// thinking — but a press cannot count as an answer to a question it arrived
// too fast to have read.
func TestAHeldArchiveChordNeverSatisfiesItsOwnGate(t *testing.T) {
	model, controller, container := archiveModel(t)

	held := time.Now()
	model, cmd := pressArchiveChord(t, model, held)
	if cmd != nil {
		t.Fatal("the arming press dispatched a command")
	}

	// A held key repeats every few tens of milliseconds for as long as it is
	// held, so no number of repeats may add up to a confirmation.
	const repeat = 30 * time.Millisecond
	for range 40 {
		held = held.Add(repeat)
		model, cmd = pressArchiveChord(t, model, held)
		if cmd != nil {
			t.Fatalf("a repeat of a held key archived after %s", 40*repeat)
		}
	}
	if controller.archivedWorkstream != "" {
		t.Fatalf("a held key archived %q", controller.archivedWorkstream)
	}
	if model.confirmArchive != container.ID {
		t.Fatal("the repeats disarmed the workstream; a held key must leave the question standing, not answer it")
	}

	// The arm is still live and still patient, which is the property the gate
	// exists for: the user reads the notice, takes as long as they like, and
	// the second press they actually meant archives.
	model, cmd = pressArchiveChord(t, model, held.Add(time.Hour))
	if cmd == nil {
		t.Fatal("a deliberate second press did not archive")
	}
	cmd()
	if controller.archivedWorkstream != container.ID {
		t.Fatalf("archived workstream = %q, want %q", controller.archivedWorkstream, container.ID)
	}

	// The threshold itself is the earliest a press can be a decision, so a
	// press exactly that far apart is one.
	prompt, promptController, promptContainer := archiveModel(t)
	at := time.Now()
	prompt, _ = pressArchiveChord(t, prompt, at)
	if _, cmd = pressArchiveChord(t, prompt, at.Add(archiveChordMinInterval)); cmd == nil {
		t.Fatal("a press at the threshold was refused")
	}
	cmd()
	if promptController.archivedWorkstream != promptContainer.ID {
		t.Fatalf("archived workstream = %q", promptController.archivedWorkstream)
	}
}

// A bracketed paste never reaches the key handler, so it was the one thing a
// user could do between the two presses that left the second one still looking
// like a confirmation of the first.
func TestAPasteDisarmsAPendingArchive(t *testing.T) {
	model, controller, container := archiveModel(t)

	armed := time.Now()
	model, _ = pressArchiveChord(t, model, armed)
	if model.confirmArchive != container.ID {
		t.Fatal("the archive was not armed")
	}

	updated, _ := model.Update(tea.PasteMsg{Content: "a task from the clipboard"})
	model = updated.(Model)
	if model.confirmArchive != "" {
		t.Fatal("a paste between the two presses left the archive armed")
	}

	model, cmd := pressArchiveChord(t, model, armed.Add(time.Second))
	if cmd != nil || model.confirmArchive != container.ID {
		t.Fatal("the chord after a paste archived instead of asking again")
	}
	if controller.archivedWorkstream != "" {
		t.Fatalf("archived %q with a paste standing between the two presses", controller.archivedWorkstream)
	}
}

// Archiving never routes through the composer, so it must neither fire while a
// rename owns it nor quietly discard a launch draft that happens to be typed.
func TestArchiveChordLeavesTheComposerAlone(t *testing.T) {
	model, controller, container := archiveModel(t)

	updated, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: 'r', Mod: tea.ModCtrl}))
	model = updated.(Model)
	if model.composerEdit != composerEditRenameWorkstream {
		t.Fatalf("Ctrl-R did not open the rename: %v", model.composerEdit)
	}
	updated, cmd := model.Update(ctrlV)
	model = updated.(Model)
	if cmd != nil || model.confirmArchive != "" {
		t.Fatal("the archive chord fired while a rename owned the composer")
	}
	if !strings.Contains(model.errorText, "before archiving") {
		t.Fatalf("error = %q", model.errorText)
	}

	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	model = updated.(Model)
	model.selected = workstreamRowKey(container.ID)
	model.restoreSelection()
	model.insertText("a task for later")
	armed := time.Now()
	model, _ = pressArchiveChord(t, model, armed)
	model, cmd = pressArchiveChord(t, model, armed.Add(time.Second))
	if cmd == nil {
		t.Fatal("the confirmed archive did not dispatch")
	}
	updated, _ = model.Update(cmd())
	model = updated.(Model)
	if controller.archivedWorkstream != container.ID {
		t.Fatalf("archived workstream = %q", controller.archivedWorkstream)
	}
	if model.inputValue() != "a task for later" {
		t.Fatalf("draft = %q, want the archive to have left it untouched", model.inputValue())
	}
}

func TestPreviewRendersSGRColorsAndFitsSplitAndStackedWidths(t *testing.T) {
	styledPreview := strings.Join([]string{
		"\x1b[31mred\x1b[0m plain",
		"\x1b[38;2;0;128;255m" + strings.Repeat("coloredword ", 12) + "\x1b[0m",
		"\x1b[33m" + strings.Repeat("Z", 85) + "\x1b[0m",
		"\x1b]8;;https://evil.example\x07click\x1b]8;;\x07 \x1b[2J\x1b[H\x1b[5Aafter",
		"\x1b[32munclosed green line",
		"\x1b[31m   \x1b[0m",
	}, "\n")

	for _, layoutCase := range []struct {
		name   string
		width  int
		height int
		split  bool
	}{
		{name: "split", width: 120, height: 28, split: true},
		{name: "stacked", width: 80, height: 28, split: false},
	} {
		t.Run(layoutCase.name, func(t *testing.T) {
			model, controller := newTestModel("/tmp", shepherd.BackendCodex)
			model.width, model.height = layoutCase.width, layoutCase.height
			now := time.Now()
			session := testDurableSession("018f0000-0000-4000-8000-0000000000c3", "", shepherd.BackendCodex, "task", "/tmp", now)
			model.setSnapshot(control.Snapshot{Sessions: []control.Session{session}})
			model.selected = sessionRowKey(session)
			model.restoreSelection()
			controller.captureText = styledPreview

			// Live preview fetches must opt into CaptureStyled.
			cmd := model.requestPreview(session.ID)
			if cmd == nil {
				t.Fatal("requestPreview did not return a command")
			}
			msg := cmd()
			if controller.captureStyledCalls != 1 {
				t.Fatalf("captureStyledCalls = %d, want 1", controller.captureStyledCalls)
			}
			updated, _ := model.Update(msg)
			model = updated.(Model)

			if got := model.dashboardLayout().split; got != layoutCase.split {
				t.Fatalf("split = %v, want %v", got, layoutCase.split)
			}

			view := model.View().Content
			assertViewFits(t, view, layoutCase.width, layoutCase.height)

			// SGR colors from the preview survive into View().
			for _, wantSGR := range []string{"\x1b[31m", "\x1b[38;2;0;128;255m", "\x1b[33m", "\x1b[32m"} {
				if !strings.Contains(view, wantSGR) {
					t.Errorf("View() did not preserve SGR sequence %q", wantSGR)
				}
			}

			// Hostile non-SGR escapes (OSC 8 hyperlinks and cursor moves) are stripped.
			for _, forbidden := range []string{"\x1b]8", "evil.example", "\x1b[2J", "\x1b[H", "\x1b[5A"} {
				if strings.Contains(view, forbidden) {
					t.Errorf("View() retained stripped escape/payload %q", forbidden)
				}
			}
			if !strings.Contains(ansi.Strip(view), "click after") {
				t.Errorf("View() lost visible text around stripped escapes:\n%s", ansi.Strip(view))
			}

			// Detail pane lines fit pane width, wrap long colored lines with valid
			// intact SGR escapes and continuation colors, and end with a reset.
			detailWidth := model.detailWidth()
			detailLines := strings.Split(model.renderDetails(), "\n")
			coloredWordLines := 0
			longTokenLines := 0
			for _, line := range detailLines {
				if got := ansi.StringWidth(line); got > detailWidth {
					t.Fatalf("detail line width %d exceeded pane width %d: %q", got, detailWidth, ansi.Strip(line))
				}
				assertOnlyValidSGR(t, line)
				plain := ansi.Strip(line)
				if strings.Contains(plain, "coloredword") {
					coloredWordLines++
					if !strings.Contains(line, "\x1b[38;2;0;128;255m") {
						t.Errorf("wrapped coloredword line lost active truecolor SGR: %q", line)
					}
					if !endsWithSGRReset(line) {
						t.Errorf("styled preview line did not end with SGR reset: %q", line)
					}
				}
				if strings.Contains(plain, "ZZZ") {
					longTokenLines++
					if !strings.Contains(line, "\x1b[33m") {
						t.Errorf("wrapped long token line lost active SGR: %q", line)
					}
					if !endsWithSGRReset(line) {
						t.Errorf("styled preview line did not end with SGR reset: %q", line)
					}
				}
				if strings.Contains(plain, "unclosed green line") && !endsWithSGRReset(line) {
					t.Errorf("unclosed SGR preview line did not end with SGR reset: %q", line)
				}
			}
			if coloredWordLines < 2 {
				t.Fatalf("long colored sentence did not wrap across multiple lines: got %d", coloredWordLines)
			}
			if longTokenLines < 2 {
				t.Fatalf("long unbroken colored token did not wrap across multiple lines: got %d", longTokenLines)
			}
		})
	}
}

func TestPreviewStatusMessagesStayPlainAndTrimSGROnlyBlankPreview(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 120, 24
	now := time.Now()
	session := testDurableSession("018f0000-0000-4000-8000-0000000000c4", "", shepherd.BackendCodex, "task", "/tmp", now)
	model.setSnapshot(control.Snapshot{Sessions: []control.Session{session}})
	model.selected = sessionRowKey(session)
	model.restoreSelection()

	// Loading state stays plain.
	if details := model.renderDetails(); !strings.Contains(details, " loading terminal preview…") {
		t.Fatalf("loading message changed unexpectedly:\n%s", details)
	}

	// Preview containing only SGR codes and spaces is treated as empty.
	model.previewID = session.ID
	model.preview = "\x1b[31m   \x1b[0m\n\x1b[0m\t\n"
	if details := model.renderDetails(); !strings.Contains(details, " terminal preview is empty") {
		t.Fatalf("SGR-only blank preview did not render empty message:\n%s", details)
	}

	// Unavailable message strips any ANSI codes in error text.
	session.Status = control.StatusStartFailed
	session.Runtime = nil
	session.Record.Outcome = &workstream.Outcome{Kind: workstream.OutcomeStartFailed, Error: "\x1b[31mbad\x1b[0m\x1b]52;c;secret\x07"}
	model.setSnapshot(control.Snapshot{Sessions: []control.Session{session}})
	details := model.renderDetails()
	if strings.Contains(details, "\x1b[31m") || strings.Contains(details, "\x1b]52") {
		t.Fatalf("unavailable message leaked ANSI escapes:\n%q", details)
	}
	if !strings.Contains(ansi.Strip(details), "start failed: bad") {
		t.Fatalf("unavailable message missing expected text:\n%s", ansi.Strip(details))
	}
}

func assertOnlyValidSGR(t *testing.T, line string) {
	t.Helper()
	var state byte
	remaining := line
	for len(remaining) > 0 {
		seq, _, n, newState := ansi.DecodeSequence(remaining, state, nil)
		if n <= 0 {
			t.Fatalf("failed to decode sequence in %q", line)
		}
		remaining = remaining[n:]
		if state != ansi.NormalState || newState != ansi.NormalState {
			t.Fatalf("corrupted or unterminated escape sequence %q in %q", seq, line)
		}
		state = newState
		if len(seq) > 0 && seq[0] == ansi.ESC {
			if len(seq) < 3 || seq[1] != '[' || seq[len(seq)-1] != 'm' {
				t.Fatalf("non-SGR escape sequence %q survived in %q", seq, line)
			}
		}
	}
}
