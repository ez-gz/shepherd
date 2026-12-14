package control

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ez-gz/shepherd/internal/shepherd"
	"github.com/ez-gz/shepherd/internal/workstream"
)

type memoryRepository struct {
	mu          sync.Mutex
	lifecycleMu sync.Mutex
	state       workstream.State
	path        string
	artifacts   string
	mutateErr   error
}

func newMemoryRepository(root string) *memoryRepository {
	return &memoryRepository{state: workstream.EmptyState(), path: filepath.Join(root, "state.json"), artifacts: filepath.Join(root, "artifacts")}
}

func (r *memoryRepository) Load(context.Context) (workstream.State, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneState(r.state), nil
}

func (r *memoryRepository) Mutate(_ context.Context, mutate func(*workstream.State) (bool, error)) (workstream.State, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.mutateErr != nil {
		return workstream.State{}, r.mutateErr
	}
	state := cloneState(r.state)
	changed, err := mutate(&state)
	if err != nil {
		return workstream.State{}, err
	}
	if changed {
		state.Version = workstream.StateVersion
		state.Revision++
		if err := state.Validate(); err != nil {
			return workstream.State{}, err
		}
		r.state = cloneState(state)
	}
	return cloneState(state), nil
}

func (r *memoryRepository) StatePath() string    { return r.path }
func (r *memoryRepository) ArtifactBase() string { return r.artifacts }
func (r *memoryRepository) WithLifecycleLock(_ context.Context, operation func() error) error {
	r.lifecycleMu.Lock()
	defer r.lifecycleMu.Unlock()
	return operation()
}

type fakeSupervisor struct {
	mu            sync.Mutex
	sessions      []shepherd.Session
	start         func(shepherd.StartRequest) (shepherd.Session, error)
	exists        func(string, string) (bool, error)
	send          func(shepherd.Session, string, bool) error
	sendKeys      func(shepherd.Session, []string, time.Duration) error
	capture       func(shepherd.Session, int) (string, error)
	captureStyled func(shepherd.Session, int) (string, error)
	stopErr       error
}

func (f *fakeSupervisor) Bootstrap(context.Context) error { return nil }
func (f *fakeSupervisor) Sessions(context.Context) ([]shepherd.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]shepherd.Session(nil), f.sessions...), nil
}
func (f *fakeSupervisor) Find(_ context.Context, query string) (shepherd.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, session := range f.sessions {
		if session.ID == query {
			return session, nil
		}
	}
	return shepherd.Session{}, errors.New("not found")
}
func (f *fakeSupervisor) RuntimeExists(_ context.Context, id, boundName string) (bool, error) {
	if f.exists != nil {
		return f.exists(id, boundName)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, session := range f.sessions {
		if session.ID == id || session.Name == boundName || session.Name == "shepherd-"+id {
			return true, nil
		}
	}
	return false, nil
}
func (f *fakeSupervisor) Start(_ context.Context, request shepherd.StartRequest) (shepherd.Session, error) {
	if f.start != nil {
		return f.start(request)
	}
	return shepherd.Session{}, errors.New("start failed")
}
func (f *fakeSupervisor) Send(_ context.Context, session shepherd.Session, message string) error {
	if f.send != nil {
		return f.send(session, message, false)
	}
	return nil
}
func (f *fakeSupervisor) SendNoEnter(_ context.Context, session shepherd.Session, message string) error {
	if f.send != nil {
		return f.send(session, message, true)
	}
	return nil
}
func (f *fakeSupervisor) SendKeys(_ context.Context, session shepherd.Session, keys []string, delay time.Duration) error {
	if f.sendKeys != nil {
		return f.sendKeys(session, keys, delay)
	}
	return nil
}
func (f *fakeSupervisor) Capture(_ context.Context, session shepherd.Session, lines int) (string, error) {
	if f.capture != nil {
		return f.capture(session, lines)
	}
	return "", nil
}
func (f *fakeSupervisor) CaptureStyled(_ context.Context, session shepherd.Session, lines int) (string, error) {
	if f.captureStyled != nil {
		return f.captureStyled(session, lines)
	}
	return "", nil
}
func (f *fakeSupervisor) Stop(_ context.Context, session shepherd.Session) error {
	if f.stopErr != nil {
		return f.stopErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	remaining := f.sessions[:0]
	for _, candidate := range f.sessions {
		if candidate.ID != session.ID {
			remaining = append(remaining, candidate)
		}
	}
	f.sessions = remaining
	return nil
}
func (f *fakeSupervisor) AttachCommand(shepherd.Session) *exec.Cmd { return exec.Command("true") }

func TestReorderWorkstreamPersistsVisibleOrderAndSkipsArchived(t *testing.T) {
	root := t.TempDir()
	repository := newMemoryRepository(root)
	controller := New(&fakeSupervisor{}, repository, "shepherd-test")

	var items []workstream.Workstream
	for _, name := range []string{"Alpha", "Archived", "Charlie", "Delta"} {
		item, err := controller.CreateWorkstream(context.Background(), name, "", []string{root})
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, item)
	}
	if err := controller.ArchiveWorkstream(context.Background(), items[1].ID); err != nil {
		t.Fatal(err)
	}

	if moved, err := controller.ReorderWorkstream(context.Background(), items[2].ID, -1); err != nil {
		t.Fatal(err)
	} else if !moved {
		t.Fatal("valid reorder reported a no-op")
	}
	snapshot, err := controller.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(snapshot.Workstreams))
	for _, item := range snapshot.Workstreams {
		got = append(got, item.Name)
	}
	want := []string{"Charlie", "Alpha", "Delta"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("visible workstream order = %v, want %v", got, want)
	}

	state, err := repository.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	beforeBoundary := state.Revision
	if moved, err := controller.ReorderWorkstream(context.Background(), items[2].ID, -1); err != nil {
		t.Fatal(err)
	} else if moved {
		t.Fatal("boundary reorder reported a move")
	}
	state, err = repository.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if state.Revision != beforeBoundary {
		t.Fatalf("boundary reorder advanced revision from %d to %d", beforeBoundary, state.Revision)
	}
	if _, err := controller.ReorderWorkstream(context.Background(), items[1].ID, 1); err == nil {
		t.Fatal("archived workstream was reorderable")
	}
	if _, err := controller.ReorderWorkstream(context.Background(), items[0].ID, 0); err == nil {
		t.Fatal("invalid reorder delta was accepted")
	}
}

func TestReorderSessionPersistsOrderWithinItsWorkstream(t *testing.T) {
	root := t.TempDir()
	repository := newMemoryRepository(root)
	controller := New(&fakeSupervisor{}, repository, "shepherd-test")
	container, err := controller.CreateWorkstream(context.Background(), "Core", "", []string{root})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0).UTC()
	ids := []string{
		"018f0000-0000-4000-8000-0000000000c1",
		"018f0000-0000-4000-8000-0000000000c2",
		"018f0000-0000-4000-8000-0000000000c3",
	}
	_, err = repository.Mutate(context.Background(), func(state *workstream.State) (bool, error) {
		for position, id := range ids {
			state.Sessions = append(state.Sessions, workstream.SessionRecord{
				ID: id, Backend: shepherd.BackendCodex, InitialPrompt: fmt.Sprintf("task %d", position),
				InitialRoot: root, CreatedAt: now.Add(time.Duration(position) * time.Minute),
				Launch: workstream.LaunchIntent{Status: workstream.LaunchPending},
			})
			state.Memberships = append(state.Memberships, workstream.Membership{
				WorkstreamID: container.ID, SessionID: id, Position: position, JoinedAt: now,
			})
		}
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if moved, err := controller.ReorderSession(context.Background(), ids[1], -1); err != nil {
		t.Fatal(err)
	} else if !moved {
		t.Fatal("valid session reorder reported a no-op")
	}
	snapshot, err := controller.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(snapshot.Sessions))
	for _, session := range snapshot.Sessions {
		if session.WorkstreamID == container.ID {
			got = append(got, session.ID)
		}
	}
	want := []string{ids[1], ids[0], ids[2]}
	if !slices.Equal(got, want) {
		t.Fatalf("visible session order = %v, want %v", got, want)
	}

	state, err := repository.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	beforeBoundary := state.Revision
	if moved, err := controller.ReorderSession(context.Background(), ids[1], -1); err != nil {
		t.Fatal(err)
	} else if moved {
		t.Fatal("boundary session reorder reported a move")
	}
	state, err = repository.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if state.Revision != beforeBoundary {
		t.Fatalf("boundary reorder advanced revision from %d to %d", beforeBoundary, state.Revision)
	}
	if _, err := controller.ReorderSession(context.Background(), ids[0], 0); err == nil {
		t.Fatal("invalid session reorder delta was accepted")
	}
}

func TestMoveSessionCompactsSourceOrderAndAppendsToDestination(t *testing.T) {
	root := t.TempDir()
	repository := newMemoryRepository(root)
	controller := New(&fakeSupervisor{}, repository, "shepherd-test")
	first, err := controller.CreateWorkstream(context.Background(), "First", "", []string{root})
	if err != nil {
		t.Fatal(err)
	}
	second, err := controller.CreateWorkstream(context.Background(), "Second", "", []string{root})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0).UTC()
	ids := []string{
		"018f0000-0000-4000-8000-0000000000d1",
		"018f0000-0000-4000-8000-0000000000d2",
		"018f0000-0000-4000-8000-0000000000d3",
	}
	_, err = repository.Mutate(context.Background(), func(state *workstream.State) (bool, error) {
		for index, id := range ids {
			state.Sessions = append(state.Sessions, workstream.SessionRecord{
				ID: id, Backend: shepherd.BackendCodex, InitialPrompt: "task", InitialRoot: root,
				CreatedAt: now, Launch: workstream.LaunchIntent{Status: workstream.LaunchPending},
			})
			workstreamID, position := first.ID, index
			if index == 2 {
				workstreamID, position = second.ID, 0
			}
			state.Memberships = append(state.Memberships, workstream.Membership{
				WorkstreamID: workstreamID, SessionID: id, Position: position, JoinedAt: now,
			})
		}
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := controller.MoveSession(context.Background(), ids[0], second.ID); err != nil {
		t.Fatal(err)
	}
	state, err := repository.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	positions := make(map[string]int)
	for _, membership := range state.Memberships {
		positions[membership.SessionID] = membership.Position
	}
	if positions[ids[1]] != 0 || positions[ids[2]] != 0 || positions[ids[0]] != 1 {
		t.Fatalf("positions after move = %v", positions)
	}
}

func TestStartPersistsPendingIdentityBeforeSupervisorAndBindsSuccess(t *testing.T) {
	root := t.TempDir()
	repository := newMemoryRepository(root)
	supervisor := &fakeSupervisor{}
	controller := New(supervisor, repository, "shepherd-test")
	controller.now = func() time.Time { return time.Unix(1_700_000_000, 0).UTC() }
	container, err := controller.CreateWorkstream(context.Background(), "Core", "", []string{root})
	if err != nil {
		t.Fatal(err)
	}
	prompt := "\tbuild it\n  exactly\n"
	supervisor.start = func(request shepherd.StartRequest) (shepherd.Session, error) {
		state, loadErr := repository.Load(context.Background())
		if loadErr != nil {
			t.Fatal(loadErr)
		}
		record, ok := state.Session(request.ID)
		if !ok || record.Launch.Status != workstream.LaunchPending {
			t.Fatalf("pending record did not precede Start: %#v", state)
		}
		if got := state.WorkstreamForSession(request.ID); got != container.ID {
			t.Fatalf("membership = %q, want %q", got, container.ID)
		}
		if request.Prompt != prompt || record.InitialPrompt != prompt {
			t.Fatalf("prompt was not preserved: request=%q record=%q", request.Prompt, record.InitialPrompt)
		}
		runtime := shepherd.Session{ID: request.ID, Name: "shepherd-" + request.ID, PaneID: "%1", Backend: request.Backend, Prompt: request.Prompt, Root: request.Root, Status: shepherd.StatusLive, StartedAt: controller.now()}
		supervisor.sessions = append(supervisor.sessions, runtime)
		return runtime, nil
	}
	session, err := controller.Start(context.Background(), StartRequest{Backend: shepherd.BackendCodex, Prompt: prompt, Root: root, WorkstreamID: container.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !session.Alive() || session.Record.Launch.Binding == nil || session.Record.Launch.Binding.Socket != "shepherd-test" {
		t.Fatalf("successful projection = %#v", session)
	}
	if session.Prompt != prompt || session.Record.InitialPrompt != prompt {
		t.Fatalf("projected prompt was not preserved: session=%q record=%q", session.Prompt, session.Record.InitialPrompt)
	}
}

func TestFailedStartKeepsRecordMembershipAndOutcome(t *testing.T) {
	root := t.TempDir()
	repository := newMemoryRepository(root)
	controller := New(&fakeSupervisor{}, repository, "shepherd-test")
	container, err := controller.CreateWorkstream(context.Background(), "Core", "", []string{root})
	if err != nil {
		t.Fatal(err)
	}
	session, err := controller.Start(context.Background(), StartRequest{Backend: shepherd.BackendClaude, Prompt: "fail safely", Root: root, WorkstreamID: container.ID})
	if err == nil {
		t.Fatal("Start succeeded")
	}
	state, loadErr := repository.Load(context.Background())
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	record, ok := state.Session(session.ID)
	if !ok || record.Outcome == nil || record.Outcome.Kind != workstream.OutcomeStartFailed {
		t.Fatalf("failed durable record = %#v", record)
	}
	if state.WorkstreamForSession(session.ID) != container.ID {
		t.Fatal("failed launch membership was rolled back")
	}
}

func TestReconciliationIsConservativeAndFindsOrphans(t *testing.T) {
	root := t.TempDir()
	repository := newMemoryRepository(root)
	now := time.Unix(1_700_000_100, 0).UTC()
	ids := []string{
		"018f0000-0000-4000-8000-000000000021",
		"018f0000-0000-4000-8000-000000000022",
		"018f0000-0000-4000-8000-000000000023",
		"018f0000-0000-4000-8000-000000000024",
	}
	_, err := repository.Mutate(context.Background(), func(state *workstream.State) (bool, error) {
		for _, id := range ids[:3] {
			state.Sessions = append(state.Sessions, workstream.SessionRecord{ID: id, Backend: shepherd.BackendCodex, InitialPrompt: id, InitialRoot: root, CreatedAt: now.Add(-time.Minute), Launch: workstream.LaunchIntent{Status: workstream.LaunchPending}})
		}
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	exitCode := 7
	supervisor := &fakeSupervisor{sessions: []shepherd.Session{
		{ID: ids[0], Name: "shepherd-" + ids[0], Backend: shepherd.BackendCodex, Status: shepherd.StatusLive, StartedAt: now.Add(-time.Minute)},
		{ID: ids[1], Name: "shepherd-" + ids[1], Backend: shepherd.BackendCodex, Status: shepherd.StatusFailed, ExitCode: &exitCode, StartedAt: now.Add(-time.Minute), EndedAt: now},
		{ID: ids[3], Name: "shepherd-" + ids[3], Backend: shepherd.BackendClaude, Status: shepherd.StatusLive, StartedAt: now},
	}}
	controller := New(supervisor, repository, "shepherd-test")
	controller.now = func() time.Time { return now }
	snapshot, err := controller.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	statuses := make(map[string]Status)
	for _, session := range snapshot.Sessions {
		statuses[session.ID] = session.Status
	}
	if statuses[ids[0]] != StatusLive || statuses[ids[1]] != StatusExited || statuses[ids[2]] != StatusUnavailable {
		t.Fatalf("reconciled statuses = %#v", statuses)
	}
	if len(snapshot.Orphans) != 1 || snapshot.Orphans[0].ID != ids[3] {
		t.Fatalf("orphans = %#v", snapshot.Orphans)
	}
	state, err := repository.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	dead, _ := state.Session(ids[1])
	if dead.Outcome == nil || dead.Outcome.Kind != workstream.OutcomeExited || dead.Outcome.ExitCode == nil || *dead.Outcome.ExitCode != 7 {
		t.Fatalf("dead outcome = %#v", dead.Outcome)
	}
	unavailable, _ := state.Session(ids[2])
	if unavailable.Outcome != nil {
		t.Fatalf("absence inferred an outcome: %#v", unavailable.Outcome)
	}
	revision := state.Revision
	if _, err := controller.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	state, _ = repository.Load(context.Background())
	if state.Revision != revision {
		t.Fatalf("idempotent reconciliation advanced revision from %d to %d", revision, state.Revision)
	}
}

func TestDegradedRuntimeIsVisibleWithoutRewritingDurableState(t *testing.T) {
	root := t.TempDir()
	repository := newMemoryRepository(root)
	id := "018f0000-0000-4000-8000-000000000027"
	created := time.Unix(1_700_000_100, 0).UTC()
	_, err := repository.Mutate(context.Background(), func(state *workstream.State) (bool, error) {
		state.Sessions = append(state.Sessions, workstream.SessionRecord{
			ID: id, Backend: shepherd.BackendCodex, InitialPrompt: "task", InitialRoot: root,
			CreatedAt: created, Launch: workstream.LaunchIntent{Status: workstream.LaunchPending},
		})
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	revision := repository.state.Revision
	supervisor := &fakeSupervisor{sessions: []shepherd.Session{{
		ID: id, Name: "shepherd-" + id, PaneID: "%1", Status: shepherd.StatusLive,
		ObservationError: "invalid backend metadata",
	}}}
	controller := New(supervisor, repository, "shepherd-test")
	snapshot, err := controller.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Sessions) != 1 || snapshot.Sessions[0].Status != StatusDegraded || !snapshot.Sessions[0].Available() {
		t.Fatalf("degraded projection = %#v", snapshot.Sessions)
	}
	state, _ := repository.Load(context.Background())
	if state.Revision != revision || state.Sessions[0].Launch.Status != workstream.LaunchPending || state.Sessions[0].Launch.Binding != nil {
		t.Fatalf("degraded observation rewrote durable state: %#v", state.Sessions[0])
	}
	if err := controller.Send(context.Background(), id, "hello"); err == nil || !strings.Contains(err.Error(), "degraded") {
		t.Fatalf("degraded send error = %v", err)
	}
	if err := controller.SendNoEnter(context.Background(), id, "hello"); err == nil || !strings.Contains(err.Error(), "degraded") {
		t.Fatalf("degraded send --no-enter error = %v", err)
	}
	if err := controller.SendKeys(context.Background(), id, []string{"Enter"}, 0); err == nil || !strings.Contains(err.Error(), "degraded") {
		t.Fatalf("degraded keys error = %v", err)
	}
	if _, err := controller.AdoptSession(context.Background(), id, ""); err == nil || !strings.Contains(err.Error(), "degraded") {
		t.Fatalf("degraded adopt error = %v", err)
	}
}

func TestCreateWorkstreamRemovesNewEmptyArtifactDirectoryOnMutationFailure(t *testing.T) {
	root := t.TempDir()
	repository := newMemoryRepository(root)
	repository.mutateErr = errors.New("state write failed")
	controller := New(&fakeSupervisor{}, repository, "shepherd-test")
	if _, err := controller.CreateWorkstream(context.Background(), "Core", "", []string{root}); err == nil {
		t.Fatal("CreateWorkstream succeeded despite repository failure")
	}
	entries, err := os.ReadDir(repository.ArtifactBase())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("failed workstream left artifacts: %#v", entries)
	}
}

func TestDeadRuntimeWithUnknownExitCodeNeverBecomesGuessedSuccess(t *testing.T) {
	root := t.TempDir()
	repository := newMemoryRepository(root)
	now := time.Unix(1_700_000_150, 0).UTC()
	id := "018f0000-0000-4000-8000-000000000025"
	_, err := repository.Mutate(context.Background(), func(state *workstream.State) (bool, error) {
		state.Sessions = append(state.Sessions, workstream.SessionRecord{
			ID: id, Backend: shepherd.BackendCodex, InitialPrompt: "unknown outcome",
			InitialRoot: root, CreatedAt: now.Add(-time.Minute),
			Launch:  workstream.LaunchIntent{Status: workstream.LaunchPending},
			Outcome: &workstream.Outcome{Kind: workstream.OutcomeStartFailed, Error: "ambiguous launch", RecordedAt: now.Add(-30 * time.Second)},
		})
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	supervisor := &fakeSupervisor{sessions: []shepherd.Session{{
		ID: id, Name: "shepherd-" + id, Backend: shepherd.BackendCodex,
		Status: shepherd.StatusExited, ExitCode: nil,
		StartedAt: now.Add(-time.Minute),
	}}}
	controller := New(supervisor, repository, "shepherd-test")
	controller.now = func() time.Time { return now }

	snapshot, err := controller.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Sessions) != 1 || snapshot.Sessions[0].Status != StatusExited {
		t.Fatalf("runtime projection = %#v, want retained exited pane", snapshot.Sessions)
	}
	if _, known := snapshot.Sessions[0].ExitCode(); known {
		t.Fatal("unknown tmux exit status was presented as known")
	}
	state, err := repository.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	record, _ := state.Session(id)
	if record.Outcome != nil {
		t.Fatalf("unknown exit persisted terminal outcome: %#v", record.Outcome)
	}
	if record.Launch.Status != workstream.LaunchStarted || record.Launch.Binding == nil {
		t.Fatalf("positive runtime evidence did not repair launch binding: %#v", record.Launch)
	}

	supervisor.sessions = nil
	snapshot, err = controller.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Sessions[0].Status != StatusUnavailable || snapshot.Sessions[0].Record.Outcome != nil {
		t.Fatalf("absent unknown outcome = %#v, want unavailable without outcome", snapshot.Sessions[0])
	}
}

func TestSetSessionTitleNormalizesClearsAndPreservesRuntimeIdentity(t *testing.T) {
	root := t.TempDir()
	repository := newMemoryRepository(root)
	id := "018f0000-0000-4000-8000-000000000026"
	_, err := repository.Mutate(context.Background(), func(state *workstream.State) (bool, error) {
		state.Sessions = append(state.Sessions, workstream.SessionRecord{
			ID: id, Backend: shepherd.BackendClaude, InitialPrompt: "immutable launch prompt",
			InitialRoot: root, CreatedAt: time.Now(),
			Launch: workstream.LaunchIntent{Status: workstream.LaunchStarted, Binding: &workstream.RuntimeBinding{
				Driver: "tmux", Socket: "shepherd-test", SessionName: "shepherd-" + id, BoundAt: time.Now(),
			}},
		})
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	controller := New(&fakeSupervisor{}, repository, "shepherd-test")
	if err := controller.SetSessionTitle(context.Background(), id, "  Release\n  Linux\tbuild  "); err != nil {
		t.Fatal(err)
	}
	state, err := repository.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	record, _ := state.Session(id)
	if record.Title != "Release Linux build" {
		t.Fatalf("title = %q, want canonical display title", record.Title)
	}
	if record.InitialPrompt != "immutable launch prompt" || record.Launch.Binding.SessionName != "shepherd-"+id {
		t.Fatalf("title changed launch identity: %#v", record)
	}
	revision := state.Revision
	if err := controller.SetSessionTitle(context.Background(), id, "Release Linux build"); err != nil {
		t.Fatal(err)
	}
	state, _ = repository.Load(context.Background())
	if state.Revision != revision {
		t.Fatalf("no-op title write advanced revision from %d to %d", revision, state.Revision)
	}
	if err := controller.SetSessionTitle(context.Background(), id, ""); err != nil {
		t.Fatal(err)
	}
	state, _ = repository.Load(context.Background())
	record, _ = state.Session(id)
	if record.Title != "" || record.InitialPrompt != "immutable launch prompt" {
		t.Fatalf("clear title changed durable launch identity: %#v", record)
	}
}

func TestStopRecordsOutcomeOnlyAfterTmuxKillSucceeds(t *testing.T) {
	root := t.TempDir()
	repository := newMemoryRepository(root)
	id := "018f0000-0000-4000-8000-000000000031"
	now := time.Now()
	_, err := repository.Mutate(context.Background(), func(state *workstream.State) (bool, error) {
		state.Sessions = append(state.Sessions, workstream.SessionRecord{ID: id, Backend: shepherd.BackendCodex, InitialPrompt: "stop me", InitialRoot: root, CreatedAt: now, Launch: workstream.LaunchIntent{Status: workstream.LaunchPending}})
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime := shepherd.Session{ID: id, Name: "shepherd-" + id, PaneID: "%1", Backend: shepherd.BackendCodex, Status: shepherd.StatusLive, StartedAt: now}
	supervisor := &fakeSupervisor{sessions: []shepherd.Session{runtime}, stopErr: errors.New("kill failed")}
	controller := New(supervisor, repository, "shepherd-test")
	if err := controller.Stop(context.Background(), id); err == nil {
		t.Fatal("failed kill was reported as success")
	}
	state, _ := repository.Load(context.Background())
	record, _ := state.Session(id)
	if record.Outcome != nil {
		t.Fatalf("failed kill recorded an outcome: %#v", record.Outcome)
	}
	supervisor.stopErr = nil
	if err := controller.Stop(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	state, _ = repository.Load(context.Background())
	record, _ = state.Session(id)
	if record.Outcome == nil || record.Outcome.Kind != workstream.OutcomeStopped {
		t.Fatalf("successful kill outcome = %#v", record.Outcome)
	}
}

func TestDeleteSessionRefusesAnyRetainedRuntime(t *testing.T) {
	root := t.TempDir()
	now := time.Now().UTC()
	id := "018f0000-0000-4000-8000-000000000032"

	for _, test := range []struct {
		name   string
		status shepherd.Status
	}{
		{name: "live pane", status: shepherd.StatusLive},
		{name: "dead retained pane", status: shepherd.StatusExited},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := newMemoryRepository(root)
			controller := New(&fakeSupervisor{sessions: []shepherd.Session{{
				ID: id, Name: "shepherd-" + id, Backend: shepherd.BackendCodex, Status: test.status,
			}}}, repository, "shepherd-test")
			container, err := controller.CreateWorkstream(context.Background(), "Core", "", []string{root})
			if err != nil {
				t.Fatal(err)
			}
			_, err = repository.Mutate(context.Background(), func(state *workstream.State) (bool, error) {
				state.Sessions = append(state.Sessions, workstream.SessionRecord{
					ID: id, Backend: shepherd.BackendCodex, InitialPrompt: "keep me", InitialRoot: root,
					CreatedAt: now, Launch: workstream.LaunchIntent{
						Status: workstream.LaunchStarted,
						Binding: &workstream.RuntimeBinding{
							Driver: "tmux", Socket: "shepherd-test", SessionName: "shepherd-" + id, BoundAt: now,
						},
					},
				})
				state.Memberships = append(state.Memberships, workstream.Membership{
					WorkstreamID: container.ID, SessionID: id, JoinedAt: now,
				})
				return true, nil
			})
			if err != nil {
				t.Fatal(err)
			}

			if err := controller.DeleteSession(context.Background(), id); err == nil {
				t.Fatal("DeleteSession removed a record with a retained runtime")
			}
			state, err := repository.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := state.Session(id); !ok || state.WorkstreamForSession(id) != container.ID {
				t.Fatalf("refused delete changed durable state: %#v", state)
			}
		})
	}
}

func TestDeleteSessionRemovesAbsentRuntimeRecordAndMembership(t *testing.T) {
	root := t.TempDir()
	now := time.Now().UTC()
	exitCode := 0

	for index, test := range []struct {
		name    string
		outcome *workstream.Outcome
	}{
		{name: "stopped", outcome: &workstream.Outcome{Kind: workstream.OutcomeStopped, RecordedAt: now}},
		{name: "start failed", outcome: &workstream.Outcome{Kind: workstream.OutcomeStartFailed, Error: "runner missing", RecordedAt: now}},
		{name: "exited", outcome: &workstream.Outcome{Kind: workstream.OutcomeExited, ExitCode: &exitCode, RecordedAt: now}},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := newMemoryRepository(root)
			controller := New(&fakeSupervisor{}, repository, "shepherd-test")
			container, err := controller.CreateWorkstream(context.Background(), "Core", "", []string{root})
			if err != nil {
				t.Fatal(err)
			}
			id := "018f0000-0000-4000-8000-00000000004" + string(rune('1'+index))
			siblingID := "018f0000-0000-4000-8000-00000000005" + string(rune('1'+index))
			_, err = repository.Mutate(context.Background(), func(state *workstream.State) (bool, error) {
				state.Sessions = append(state.Sessions, workstream.SessionRecord{
					ID: id, Backend: shepherd.BackendClaude, InitialPrompt: "delete me", InitialRoot: root,
					CreatedAt: now, Launch: workstream.LaunchIntent{Status: workstream.LaunchPending}, Outcome: test.outcome,
				}, workstream.SessionRecord{
					ID: siblingID, Backend: shepherd.BackendCodex, InitialPrompt: "keep me", InitialRoot: root,
					CreatedAt: now, Launch: workstream.LaunchIntent{Status: workstream.LaunchPending},
				})
				state.Memberships = append(state.Memberships, workstream.Membership{
					WorkstreamID: container.ID, SessionID: id, Position: 0, JoinedAt: now,
				}, workstream.Membership{
					WorkstreamID: container.ID, SessionID: siblingID, Position: 1, JoinedAt: now,
				})
				return true, nil
			})
			if err != nil {
				t.Fatal(err)
			}

			if err := controller.DeleteSession(context.Background(), id); err != nil {
				t.Fatal(err)
			}
			state, err := repository.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := state.Session(id); ok {
				t.Fatalf("session %s remains after deletion", id)
			}
			for _, membership := range state.Memberships {
				if membership.SessionID == id {
					t.Fatalf("membership remains after deletion: %#v", membership)
				}
				if membership.SessionID == siblingID && membership.Position != 0 {
					t.Fatalf("sibling position after deletion = %d, want 0", membership.Position)
				}
			}
		})
	}
}

func TestDeleteSessionRefusesUnboundPendingLaunchWithUnknownSocket(t *testing.T) {
	root := t.TempDir()
	now := time.Now().UTC()
	id := "018f0000-0000-4000-8000-000000000055"
	repository := newMemoryRepository(root)
	before, err := repository.Mutate(context.Background(), func(state *workstream.State) (bool, error) {
		state.Sessions = append(state.Sessions, workstream.SessionRecord{
			ID: id, Backend: shepherd.BackendCodex, InitialPrompt: "ambiguous launch", InitialRoot: root,
			CreatedAt: now, Launch: workstream.LaunchIntent{Status: workstream.LaunchPending},
		})
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	supervisor := &fakeSupervisor{exists: func(_, _ string) (bool, error) {
		t.Fatal("an unbound pending launch must be rejected before checking only the current socket")
		return false, nil
	}}
	controller := New(supervisor, repository, "socket-b")
	err = controller.DeleteSession(context.Background(), id)
	if err == nil || !strings.Contains(err.Error(), "tmux socket is unknown") {
		t.Fatalf("DeleteSession() error = %v", err)
	}
	after, loadErr := repository.Load(context.Background())
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	if _, ok := after.Session(id); !ok {
		t.Fatal("ambiguous pending-launch delete removed the durable record")
	}
	if after.Revision != before.Revision {
		t.Fatalf("refused delete advanced revision from %d to %d", before.Revision, after.Revision)
	}
}

func TestDeleteSessionRejectsUnknownID(t *testing.T) {
	repository := newMemoryRepository(t.TempDir())
	controller := New(&fakeSupervisor{}, repository, "shepherd-test")
	before, err := repository.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	id := "018f0000-0000-4000-8000-000000000051"
	if err := controller.DeleteSession(context.Background(), id); err == nil {
		t.Fatal("DeleteSession accepted an unknown durable id")
	}
	after, err := repository.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if after.Revision != before.Revision {
		t.Fatalf("unknown delete changed revision from %d to %d", before.Revision, after.Revision)
	}
}

func TestDeleteSessionFailsClosedForPlausibleUnprojectableRuntime(t *testing.T) {
	root := t.TempDir()
	id := "018f0000-0000-4000-8000-000000000053"
	now := time.Now().UTC()
	repository := newMemoryRepository(root)
	_, err := repository.Mutate(context.Background(), func(state *workstream.State) (bool, error) {
		state.Sessions = append(state.Sessions, workstream.SessionRecord{
			ID: id, Backend: shepherd.BackendCodex, InitialPrompt: "keep partial runtime", InitialRoot: root,
			CreatedAt: now, Launch: workstream.LaunchIntent{
				Status: workstream.LaunchStarted,
				Binding: &workstream.RuntimeBinding{
					Driver: "tmux", Socket: "shepherd-test", SessionName: "shepherd-" + id, BoundAt: now,
				},
			},
		})
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	supervisor := &fakeSupervisor{exists: func(gotID, gotName string) (bool, error) {
		if gotID != id || gotName != "shepherd-"+id {
			t.Fatalf("RuntimeExists(%q, %q)", gotID, gotName)
		}
		return true, nil
	}}
	controller := New(supervisor, repository, "shepherd-test")
	if err := controller.DeleteSession(context.Background(), id); err == nil || !strings.Contains(err.Error(), "runtime exists") {
		t.Fatalf("DeleteSession() error = %v", err)
	}
	state, err := repository.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := state.Session(id); !ok {
		t.Fatal("fail-closed delete removed the durable record")
	}
}

func TestDeleteSessionRefusesDifferentBoundSocket(t *testing.T) {
	root := t.TempDir()
	id := "018f0000-0000-4000-8000-000000000054"
	now := time.Now().UTC()
	repository := newMemoryRepository(root)
	_, err := repository.Mutate(context.Background(), func(state *workstream.State) (bool, error) {
		state.Sessions = append(state.Sessions, workstream.SessionRecord{
			ID: id, Backend: shepherd.BackendClaude, InitialPrompt: "bound elsewhere", InitialRoot: root,
			CreatedAt: now,
			Launch: workstream.LaunchIntent{Status: workstream.LaunchStarted, Binding: &workstream.RuntimeBinding{
				Driver: "tmux", Socket: "socket-a", SessionName: "shepherd-" + id, BoundAt: now,
			}},
		})
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	supervisor := &fakeSupervisor{exists: func(_, _ string) (bool, error) {
		t.Fatal("a mismatched binding must be rejected before querying the current socket")
		return false, nil
	}}
	controller := New(supervisor, repository, "socket-b")
	err = controller.DeleteSession(context.Background(), id)
	if err == nil || !strings.Contains(err.Error(), `--socket "socket-a"`) {
		t.Fatalf("DeleteSession() error = %v", err)
	}
	state, loadErr := repository.Load(context.Background())
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	if _, ok := state.Session(id); !ok {
		t.Fatal("socket-mismatch delete removed the durable record")
	}
}

func TestDeleteSessionRejectsOrphanedRuntime(t *testing.T) {
	id := "018f0000-0000-4000-8000-000000000052"
	repository := newMemoryRepository(t.TempDir())
	supervisor := &fakeSupervisor{sessions: []shepherd.Session{{
		ID: id, Name: "shepherd-" + id, Backend: shepherd.BackendCodex, Status: shepherd.StatusLive,
	}}}
	controller := New(supervisor, repository, "shepherd-test")
	if err := controller.DeleteSession(context.Background(), id); err == nil {
		t.Fatal("DeleteSession accepted an orphaned runtime")
	}
	state, err := repository.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Sessions) != 0 || len(state.Memberships) != 0 {
		t.Fatalf("orphan rejection created durable state: %#v", state)
	}
	observed, err := supervisor.Find(context.Background(), id)
	if err != nil || observed.ID != id {
		t.Fatal("orphan rejection stopped the runtime")
	}
}

func TestDeleteSessionCannotRaceAConcurrentStartIntoAnOrphan(t *testing.T) {
	root := t.TempDir()
	repository := newMemoryRepository(root)
	supervisor := &fakeSupervisor{}
	starter := New(supervisor, repository, "shepherd-test")
	deleter := New(supervisor, repository, "shepherd-test")
	requestSeen := make(chan shepherd.StartRequest, 1)
	releaseStart := make(chan struct{})
	supervisor.start = func(request shepherd.StartRequest) (shepherd.Session, error) {
		requestSeen <- request
		<-releaseStart
		runtime := shepherd.Session{
			ID: request.ID, Name: "shepherd-" + request.ID, PaneID: "%9", Backend: request.Backend,
			Prompt: request.Prompt, Root: request.Root, Status: shepherd.StatusLive, StartedAt: time.Now().UTC(),
		}
		supervisor.mu.Lock()
		supervisor.sessions = append(supervisor.sessions, runtime)
		supervisor.mu.Unlock()
		return runtime, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	type startResult struct {
		session Session
		err     error
	}
	started := make(chan startResult, 1)
	go func() {
		session, err := starter.Start(ctx, StartRequest{Backend: shepherd.BackendCodex, Prompt: "launch", Root: root})
		started <- startResult{session: session, err: err}
	}()
	request := <-requestSeen

	deleted := make(chan error, 1)
	go func() { deleted <- deleter.DeleteSession(ctx, request.ID) }()
	select {
	case err := <-deleted:
		t.Fatalf("delete completed while start held the lifecycle boundary: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(releaseStart)
	result := <-started
	if result.err != nil || !result.session.Alive() {
		t.Fatalf("Start() = session %#v, error %v", result.session, result.err)
	}
	if err := <-deleted; err == nil || !strings.Contains(err.Error(), "runtime exists") {
		t.Fatalf("DeleteSession() after concurrent start error = %v", err)
	}
	state, err := repository.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := state.Session(request.ID); !ok {
		t.Fatal("concurrent delete removed the launched session record")
	}
}

func TestPositiveRuntimeEvidenceWinsOverAmbiguousStartError(t *testing.T) {
	root := t.TempDir()
	repository := newMemoryRepository(root)
	supervisor := &fakeSupervisor{}
	controller := New(supervisor, repository, "shepherd-test")
	supervisor.start = func(request shepherd.StartRequest) (shepherd.Session, error) {
		runtime := shepherd.Session{ID: request.ID, Name: "shepherd-" + request.ID, PaneID: "%1", Backend: request.Backend, Prompt: request.Prompt, Root: request.Root, Status: shepherd.StatusLive, StartedAt: time.Now()}
		supervisor.sessions = append(supervisor.sessions, runtime)
		return shepherd.Session{}, context.DeadlineExceeded
	}
	session, err := controller.Start(context.Background(), StartRequest{Backend: shepherd.BackendNoAgent, Prompt: "ambiguous", Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if !session.Alive() || session.Record.Outcome != nil || session.Record.Launch.Status != workstream.LaunchStarted {
		t.Fatalf("ambiguous start projection = %#v", session)
	}
}

func TestOrphanRequiresExplicitAdoptionBeforeMembership(t *testing.T) {
	root := t.TempDir()
	repository := newMemoryRepository(root)
	id := "018f0000-0000-4000-8000-000000000041"
	now := time.Now()
	runtime := shepherd.Session{ID: id, Name: "shepherd-" + id, PaneID: "%1", Backend: shepherd.BackendClaude, Prompt: "legacy task", Root: root, Status: shepherd.StatusLive, StartedAt: now}
	supervisor := &fakeSupervisor{sessions: []shepherd.Session{runtime}}
	controller := New(supervisor, repository, "shepherd-test")
	container, err := controller.CreateWorkstream(context.Background(), "Imported", "", []string{root})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := controller.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Orphans) != 1 || len(snapshot.Sessions) != 0 {
		t.Fatalf("pre-adoption snapshot = %#v", snapshot)
	}
	state, _ := repository.Load(context.Background())
	if len(state.Sessions) != 0 || len(state.Memberships) != 0 {
		t.Fatal("reconciliation silently adopted an orphan")
	}
	adopted, err := controller.AdoptSession(context.Background(), id, container.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !adopted.Durable || adopted.Orphaned || adopted.WorkstreamID != container.ID || !adopted.Alive() {
		t.Fatalf("adopted projection = %#v", adopted)
	}
	snapshot, err = controller.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Orphans) != 0 || len(snapshot.Sessions) != 1 {
		t.Fatalf("post-adoption snapshot = %#v", snapshot)
	}
}

func TestControllerCaptureAndCaptureStyledRouteSeparately(t *testing.T) {
	id := "018f0000-0000-4000-8000-0000000000c2"
	supervisor := &fakeSupervisor{
		sessions: []shepherd.Session{{ID: id, Name: "shepherd-" + id, PaneID: "%1", Backend: shepherd.BackendNoAgent, Status: shepherd.StatusLive}},
		capture: func(_ shepherd.Session, lines int) (string, error) {
			return "plain", nil
		},
		captureStyled: func(_ shepherd.Session, lines int) (string, error) {
			return "\x1b[31mstyled\x1b[0m", nil
		},
	}
	controller := New(supervisor, newMemoryRepository(t.TempDir()), "shepherd-test")
	plain, err := controller.Capture(context.Background(), id, 40)
	if err != nil || plain != "plain" {
		t.Fatalf("Capture() = (%q, %v), want (%q, nil)", plain, err, "plain")
	}
	styled, err := controller.CaptureStyled(context.Background(), id, 40)
	if err != nil || styled != "\x1b[31mstyled\x1b[0m" {
		t.Fatalf("CaptureStyled() = (%q, %v), want (%q, nil)", styled, err, "\x1b[31mstyled\x1b[0m")
	}
}

func cloneState(state workstream.State) workstream.State {
	copy := state
	copy.Workstreams = append([]workstream.Workstream(nil), state.Workstreams...)
	for index := range copy.Workstreams {
		copy.Workstreams[index].Roots = append([]string(nil), copy.Workstreams[index].Roots...)
	}
	copy.Sessions = append([]workstream.SessionRecord(nil), state.Sessions...)
	for index := range copy.Sessions {
		if state.Sessions[index].Launch.Binding != nil {
			binding := *state.Sessions[index].Launch.Binding
			copy.Sessions[index].Launch.Binding = &binding
		}
		if state.Sessions[index].Outcome != nil {
			outcome := *state.Sessions[index].Outcome
			if outcome.ExitCode != nil {
				code := *outcome.ExitCode
				outcome.ExitCode = &code
			}
			copy.Sessions[index].Outcome = &outcome
		}
	}
	copy.Memberships = append([]workstream.Membership(nil), state.Memberships...)
	return copy
}
