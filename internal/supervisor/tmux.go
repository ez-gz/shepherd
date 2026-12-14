package supervisor

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"
	"github.com/ez-gz/shepherd/internal/env"
	"github.com/ez-gz/shepherd/internal/format"
	"github.com/ez-gz/shepherd/internal/runner"
	"github.com/ez-gz/shepherd/internal/shepherd"
)

const (
	DefaultSocket       = "shepherd"
	nativeStateOption   = "@shepherd_native_state"
	nativeMetricsOption = "@shepherd_native_metrics"
	codexTitleMarker    = "@shepherd_codex_title"
	// bootstrapVersion is the marker that lets a long-lived server skip
	// reconfiguration. Bump it whenever the option set changes, or servers
	// already running keep the configuration they were started with.
	bootstrapVersion = "3"
	framingAttempts  = 3
)

type Tmux struct {
	binary     string
	socket     string
	executable string
}

// TmuxHealth is a read-only snapshot of the private server configuration that
// affects session discovery and reliable copy/selection behavior.
type TmuxHealth struct {
	ServerRunning bool
	Bootstrap     string
	Mouse         string
	SetClipboard  string
	CopyCommand   string
	DragBinding   string
	CopyBinding   string
	SessionCount  int
	DegradedPanes []DegradedPane
}

type DegradedPane struct {
	ID     string
	Reason string
}

func New(socket string) (*Tmux, error) {
	if strings.TrimSpace(socket) == "" {
		socket = DefaultSocket
	}
	binary, err := exec.LookPath("tmux")
	if err != nil {
		return nil, fmt.Errorf("tmux is required: %w", err)
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("locate shepherd executable: %w", err)
	}
	return &Tmux{binary: binary, socket: socket, executable: executable}, nil
}

func (t *Tmux) Socket() string         { return t.socket }
func ExpectedBootstrapVersion() string { return bootstrapVersion }

// Inspect reports a running server without bootstrapping or rewriting it. A
// missing server is healthy idle state: Shepherd starts it on first launch.
func (t *Tmux) Inspect(ctx context.Context) (TmuxHealth, error) {
	health := TmuxHealth{}
	if _, err := t.run(ctx, nil, "list-sessions", "-F", "#{session_name}"); err != nil {
		if isMissingServer(err) {
			return health, nil
		}
		if !strings.Contains(err.Error(), "no sessions") {
			return health, fmt.Errorf("inspect tmux socket: %w", err)
		}
	}
	health.ServerRunning = true
	read := func(args ...string) string {
		output, _ := t.run(ctx, nil, args...)
		return format.OneLine(string(output))
	}
	readKey := func(table, key string) string {
		binding, _ := t.keyBinding(ctx, table, key)
		return format.OneLine(binding)
	}
	health.Bootstrap = read("show-options", "-sv", "@shepherd_bootstrap_version")
	health.Mouse = read("show-options", "-gv", "mouse")
	health.SetClipboard = read("show-options", "-gv", "set-clipboard")
	health.CopyCommand = read("show-options", "-sv", "copy-command")
	health.DragBinding = readKey("root", "MouseDrag1Pane")
	health.CopyBinding = readKey("copy-mode", "MouseDragEnd1Pane")
	sessions, err := t.Sessions(ctx)
	if err != nil {
		return health, err
	}
	health.SessionCount = len(sessions)
	for _, session := range sessions {
		if session.Degraded() {
			health.DegradedPanes = append(health.DegradedPanes, DegradedPane{
				ID: session.ID, Reason: session.ObservationError,
			})
		}
	}
	return health, nil
}

// Bootstrap creates a configuration-isolated tmux server and sets global pane
// defaults before any runner can start. In particular, remain-on-exit must be
// installed before new-session or a fast failure could disappear immediately.
func (t *Tmux) Bootstrap(ctx context.Context) error {
	// These two options share the start-server invocation so a zero-session
	// server cannot exit, and a fast child cannot vanish, before configuration.
	if _, err := t.run(ctx, nil,
		"-f", "/dev/null", "start-server", ";",
		"set-option", "-s", "exit-empty", "off", ";",
		"set-option", "-gw", "remain-on-exit", "on",
	); err != nil {
		return fmt.Errorf("start tmux server: %w", err)
	}
	serverEnvironment, err := t.run(ctx, nil, "show-environment", "-g")
	if err != nil {
		return fmt.Errorf("read tmux server environment: %w", err)
	}
	// Include names retained by the long-lived server even when the current
	// client has unset them. tmux will then mark those names removed in the new
	// session instead of leaking a stale credential into future agents.
	environmentNames := currentEnvironmentNames(string(serverEnvironment))
	if _, err := t.run(ctx, nil, "set-option", "-g", "update-environment", strings.Join(environmentNames, " ")); err != nil {
		return fmt.Errorf("refresh tmux environment policy: %w", err)
	}
	marker, _ := t.run(ctx, nil, "show-options", "-sv", "@shepherd_bootstrap_version")
	if strings.TrimSpace(string(marker)) == bootstrapVersion {
		return nil
	}

	commands := [][]string{
		{"set-option", "-s", "exit-empty", "off"},
		{"set-option", "-gw", "remain-on-exit", "on"},
		{"set-option", "-gw", "history-limit", "100000"},
		{"set-option", "-g", "status", "off"},
		{"set-option", "-g", "mouse", "on"},
		{"set-option", "-g", "focus-events", "on"},
		{"set-option", "-g", "set-clipboard", "on"},
		{"set-option", "-gw", "window-size", "latest"},
		{"set-option", "-s", "escape-time", "10"},
		{"set-option", "-gw", "allow-passthrough", "on"},
		// The outer half of the keyboard path: what tmux asks the user's own
		// terminal for. The inner half, what tmux then offers a pane, is set
		// after this batch.
		{"set-option", "-as", "terminal-features", ",xterm*:extkeys"},
		// A drag means selection in every attached runner. tmux's default
		// MouseDrag1Pane binding forwards the drag when the foreground program
		// requested mouse events, which makes the same gesture runner-dependent.
		// Starting copy mode unconditionally on the first drag event keeps plain
		// clicks and wheel events available to the runner while giving selection
		// one owner. The copy-mode bindings are named explicitly rather than left
		// to tmux defaults so upgrades cannot silently change the contract.
		{"bind-key", "-T", "root", "MouseDrag1Pane", "copy-mode", "-M"},
		{"bind-key", "-T", "copy-mode", "MouseDragEnd1Pane", "send-keys", "-X", "copy-pipe-and-cancel"},
		{"bind-key", "-T", "copy-mode-vi", "MouseDragEnd1Pane", "send-keys", "-X", "copy-pipe-and-cancel"},
		// Keyboard selection is the same in both tmux mode-key tables. Without
		// these bindings emacs mode uses Space for page-down and Meta-W to copy,
		// while vi mode uses Space and Enter, making the fallback depend on an
		// otherwise invisible server option.
		{"bind-key", "-T", "copy-mode", "Space", "send-keys", "-X", "begin-selection"},
		{"bind-key", "-T", "copy-mode", "Enter", "send-keys", "-X", "copy-pipe-and-cancel"},
		{"bind-key", "-T", "copy-mode-vi", "Space", "send-keys", "-X", "begin-selection"},
		{"bind-key", "-T", "copy-mode-vi", "Enter", "send-keys", "-X", "copy-pipe-and-cancel"},
		{"bind-key", "-n", "C-\\", "detach-client"},
	}
	// set-clipboard still supplies the portable OSC 52 path and keeps the tmux
	// paste buffer populated. On macOS, copy-command also gives copy-mode a
	// direct system-clipboard path, so a terminal that blocks OSC 52 does not
	// make a successful selection look broken.
	if command := systemClipboardCommand(); command != "" {
		commands = append(commands, []string{"set-option", "-s", "copy-command", command})
	}
	commands = append(commands, []string{"set-option", "-s", "@shepherd_bootstrap_version", bootstrapVersion})
	args := joinTmuxCommands(commands)
	if _, err := t.run(ctx, nil, args...); err != nil {
		return fmt.Errorf("configure tmux server: %w", err)
	}
	t.configureKeyReporting(ctx)
	return nil
}

func systemClipboardCommand() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	const pbcopy = "/usr/bin/pbcopy"
	if info, err := os.Stat(pbcopy); err == nil && !info.IsDir() {
		return pbcopy
	}
	return ""
}

// configureKeyReporting decides how tmux encodes a modified key for the pane,
// rather than letting the runner negotiate for it.
//
// Claude Code asks tmux for xterm modifyOtherKeys, which tmux implements, so it
// gets Shift-Enter on its own. Codex asks for the kitty keyboard protocol,
// which tmux does not implement at all; its fallback to modifyOtherKeys is not
// reliably granted, and a pane left in the legacy encoding receives a bare
// carriage return for Shift-Enter -- so the key meant to open a line sends the
// message instead. "always" takes the choice away from the runner and encodes
// modified keys for every pane; csi-u is the wire format both runners parse.
//
// Both are sent alone and neither failure is fatal. "always" and the format
// option postdate the oldest tmux Shepherd supports, and inside the bootstrap
// batch an unknown option or value aborts every command after it -- trading the
// whole configuration for a keyboard nicety. An older server falls back to what
// it does have and loses only this.
//
// A pane reads the result when it starts, so this reaches new sessions only.
func (t *Tmux) configureKeyReporting(ctx context.Context) {
	if _, err := t.run(ctx, nil, "set-option", "-s", "extended-keys", "always"); err != nil {
		_, _ = t.run(ctx, nil, "set-option", "-s", "extended-keys", "on")
	}
	_, _ = t.run(ctx, nil, "set-option", "-s", "extended-keys-format", "csi-u")
}

func (t *Tmux) Sessions(ctx context.Context) ([]shepherd.Session, error) {
	formatFields := []string{
		"#{session_name}",
		"#{pane_id}",
		"#{@shepherd_id}",
		"#{@shepherd_pane}",
		"#{@shepherd_canonical}",
		"#{@shepherd_backend}",
		"#{@shepherd_started}",
		"#{@shepherd_prompt}",
		"#{@shepherd_root}",
		"#{pane_dead}",
		"#{pane_dead_status}",
		"#{pane_dead_time}",
		"#{window_activity}",
		"#{pane_current_path}",
		"#{pane_current_command}",
		"#{session_attached}",
		"#{pane_in_mode}",
		"#{pane_input_off}",
		"#{@shepherd_last_user_message}",
		"#{@shepherd_native_state}",
		"#{@shepherd_native_metrics}",
		"#{@shepherd_codex_title}",
		"#{pane_title}",
	}

	rows, err := t.listPaneFields(ctx, formatFields)
	if err != nil {
		if isMissingServer(err) || strings.Contains(err.Error(), "no current target") {
			return nil, nil
		}
		return nil, fmt.Errorf("list tmux panes: %w", err)
	}

	var sessions []shepherd.Session
	for _, fields := range rows {
		if session, marked := projectPane(fields); marked {
			sessions = append(sessions, session)
		}
	}

	sort.SliceStable(sessions, func(i, j int) bool {
		if sessions[i].Alive() != sessions[j].Alive() {
			return sessions[i].Alive()
		}
		return sessions[i].StartedAt.After(sessions[j].StartedAt)
	})
	return sessions, nil
}

func projectPane(fields []string) (shepherd.Session, bool) {
	if len(fields) < 5 {
		return shepherd.Session{}, false
	}
	if fields[2] == "" && strings.HasPrefix(fields[0], "shepherd-") {
		candidate := strings.TrimPrefix(fields[0], "shepherd-")
		if validSessionID(candidate) {
			fields[2] = candidate
		}
	}
	// @shepherd_pane is the V0 marker. New sessions receive a pane-scoped
	// canonical marker in the same tmux command queue that creates them. The
	// marker itself is enough to keep a partially-written pane visible; when its
	// ID is absent, its unique tmux session name is the degraded lookup key.
	if fields[3] != fields[1] && fields[4] != "1" {
		return shepherd.Session{}, false
	}
	if fields[2] == "" {
		fields[2] = fields[0]
		return degradedSession(fields, errors.New("missing Shepherd session id metadata")), true
	}
	session, err := parseSession(fields)
	if err != nil {
		return degradedSession(fields, err), true
	}
	return session, true
}

func (t *Tmux) Find(ctx context.Context, query string) (shepherd.Session, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return shepherd.Session{}, errors.New("session id is required")
	}
	sessions, err := t.Sessions(ctx)
	if err != nil {
		return shepherd.Session{}, err
	}
	var matches []shepherd.Session
	for _, session := range sessions {
		if session.ID == query || session.Name == query {
			return session, nil
		}
		if strings.HasPrefix(session.ID, query) || strings.HasPrefix(session.Name, query) {
			matches = append(matches, session)
		}
	}
	if len(matches) == 0 {
		return shepherd.Session{}, fmt.Errorf("no session matches %q", query)
	}
	if len(matches) > 1 {
		return shepherd.Session{}, fmt.Errorf("session prefix %q is ambiguous", query)
	}
	return matches[0], nil
}

// RuntimeExists deliberately uses only the durable identity and stable tmux
// name. Sessions() is a rich projection and may omit a pane whose optional or
// partially-written metadata cannot be decoded; lifecycle deletion must not
// mistake that omission for proof that the tmux runtime is absent.
func (t *Tmux) RuntimeExists(ctx context.Context, id, boundName string) (bool, error) {
	id = strings.TrimSpace(id)
	boundName = strings.TrimSpace(boundName)
	if id == "" && boundName == "" {
		return false, errors.New("runtime id or bound name is required")
	}

	rows, err := t.listPaneFields(ctx, []string{"#{session_name}", "#{@shepherd_id}"})
	if err != nil {
		if isMissingServer(err) || strings.Contains(err.Error(), "no current target") {
			return false, nil
		}
		return false, fmt.Errorf("check tmux runtime existence: %w", err)
	}

	defaultName := ""
	if id != "" {
		defaultName = "shepherd-" + id
	}
	for _, fields := range rows {
		if (boundName != "" && fields[0] == boundName) ||
			(defaultName != "" && fields[0] == defaultName) ||
			(id != "" && fields[1] == id) {
			return true, nil
		}
	}
	return false, nil
}

// listPaneFields frames tmux's formatted output with printable, per-call
// sentinels. tmux 3.5 and older escape C0 control bytes in list-panes output,
// so a control character cannot safely delimit fields across supported tmux
// versions. A fresh nonce also keeps user-controlled paths from becoming
// ambiguous framing. Malformed output is retried with new sentinels.
func (t *Tmux) listPaneFields(ctx context.Context, formatFields []string) ([][]string, error) {
	if len(formatFields) == 0 {
		return nil, errors.New("at least one tmux format field is required")
	}
	var parseErr error
	for attempt := 0; attempt < framingAttempts; attempt++ {
		token, err := randomToken()
		if err != nil {
			return nil, err
		}
		fieldMarker := "__shepherd_field_" + token + "__"
		recordMarker := "__shepherd_record_" + token + "__"
		format := strings.Join(formatFields, fieldMarker) + recordMarker
		output, err := t.run(ctx, nil, "list-panes", "-a", "-F", format)
		if err != nil {
			return nil, err
		}
		rows, err := parsePaneFields(output, fieldMarker, recordMarker, len(formatFields))
		if err == nil {
			return rows, nil
		}
		parseErr = err
	}
	return nil, fmt.Errorf("decode tmux pane list after %d attempts: %w", framingAttempts, parseErr)
}

func parsePaneFields(output []byte, fieldMarker, recordMarker string, fieldCount int) ([][]string, error) {
	remaining := string(output)
	if remaining == "" {
		return nil, nil
	}

	var rows [][]string
	for remaining != "" {
		if len(rows) > 0 {
			switch {
			case strings.HasPrefix(remaining, "\r\n"):
				remaining = strings.TrimPrefix(remaining, "\r\n")
			case strings.HasPrefix(remaining, "\n"):
				remaining = strings.TrimPrefix(remaining, "\n")
			default:
				return nil, errors.New("tmux pane record is missing its line ending")
			}
			if remaining == "" {
				break
			}
		}

		record, rest, found := strings.Cut(remaining, recordMarker)
		if !found {
			return nil, errors.New("tmux pane record is missing its sentinel")
		}
		fields := strings.Split(record, fieldMarker)
		if len(fields) != fieldCount {
			return nil, fmt.Errorf("tmux pane record has %d fields, want %d", len(fields), fieldCount)
		}
		rows = append(rows, fields)
		remaining = rest
	}
	return rows, nil
}

func (t *Tmux) Start(ctx context.Context, request shepherd.StartRequest) (shepherd.Session, error) {
	if !validSessionID(request.ID) {
		return shepherd.Session{}, fmt.Errorf("invalid caller-supplied session id %q", request.ID)
	}
	if strings.TrimSpace(request.Prompt) == "" {
		return shepherd.Session{}, errors.New("prompt cannot be empty")
	}
	if err := shepherd.ValidateInteractivePayload("prompt", request.Prompt); err != nil {
		return shepherd.Session{}, err
	}
	if _, err := shepherd.ParseBackend(string(request.Backend)); err != nil {
		return shepherd.Session{}, err
	}
	if request.Model != "" {
		if err := shepherd.ValidateModel(request.Backend, request.Model); err != nil {
			return shepherd.Session{}, err
		}
	}
	var command []string
	if request.Backend != shepherd.BackendNoAgent {
		var err error
		command, err = runner.ResolveCommand(request.Backend, request.Command)
		if err != nil {
			return shepherd.Session{}, err
		}
	}
	root, err := filepath.Abs(request.Root)
	if err != nil {
		return shepherd.Session{}, fmt.Errorf("resolve root: %w", err)
	}
	info, err := os.Stat(root)
	if err != nil {
		return shepherd.Session{}, fmt.Errorf("open root %q: %w", root, err)
	}
	if !info.IsDir() {
		return shepherd.Session{}, fmt.Errorf("root %q is not a directory", root)
	}
	if err := t.Bootstrap(ctx); err != nil {
		return shepherd.Session{}, err
	}

	id := request.ID
	name := "shepherd-" + id
	titleSource := request.Prompt
	if strings.TrimSpace(request.Title) != "" {
		titleSource = request.Title
	}
	title := titleFor(titleSource, id)
	started := time.Now()
	newSession := []string{
		"new-session", "-d", "-P", "-F", "#{pane_id}",
		"-s", name, "-n", string(request.Backend), "-c", root,
		"-x", "120", "-y", "36",
		"-e", env.SessionID + "=" + id,
	}
	if request.Backend != shepherd.BackendNoAgent {
		encodedCommand, err := runner.EncodeCommand(command)
		if err != nil {
			return shepherd.Session{}, fmt.Errorf("encode %s runner command: %w", request.Backend, err)
		}
		newSession = append(newSession,
			t.executable, "__agent", string(request.Backend),
			runner.Encode(request.Prompt), runner.Encode(title), encodedCommand,
			runner.Encode(request.Resume), forkArgument(request.Fork),
			runner.Encode(request.Model),
		)
	}
	commands := [][]string{
		newSession,
		{"set-option", "-t", name, "@shepherd_id", id},
		{"set-option", "-p", "-t", name + ":0.0", "@shepherd_canonical", "1"},
		{"set-option", "-t", name, "@shepherd_backend", string(request.Backend)},
		{"set-option", "-t", name, "@shepherd_started", strconv.FormatInt(started.Unix(), 10)},
		{"set-option", "-t", name, "@shepherd_prompt", runner.Encode(request.Prompt)},
		{"set-option", "-t", name, "@shepherd_root", runner.Encode(root)},
	}
	if request.Backend == shepherd.BackendCodex {
		// Clear tmux's default title before marking the pane. From this point on,
		// pane_title is accepted as native status because this launch installed
		// Codex's terminal-title contract. Older panes have no marker.
		commands = append(commands,
			[]string{"select-pane", "-t", name + ":0.0", "-T", ""},
			[]string{"set-option", "-p", "-t", name + ":0.0", codexTitleMarker, "1"},
		)
	}
	output, err := t.run(ctx, nil, joinTmuxCommands(commands)...)
	if err != nil {
		if recovered, ok := t.findAfterAmbiguousStart(id); ok {
			return recovered, nil
		}
		return shepherd.Session{}, fmt.Errorf("spawn %s session: %w", request.Backend, err)
	}
	paneID := strings.TrimSpace(string(output))
	if paneID == "" {
		if recovered, ok := t.findAfterAmbiguousStart(id); ok {
			return recovered, nil
		}
		return shepherd.Session{}, errors.New("tmux did not return a pane id")
	}

	return shepherd.Session{
		ID: id, Name: name, PaneID: paneID, Backend: request.Backend,
		Prompt: request.Prompt, Root: root, CurrentPath: root,
		Status: shepherd.StatusLive, StartedAt: started,
	}, nil
}

func forkArgument(fork bool) string {
	if fork {
		return "1"
	}
	return "0"
}

func (t *Tmux) Send(ctx context.Context, session shepherd.Session, message string) error {
	return t.sendMessage(ctx, session, message, true)
}

func (t *Tmux) SendNoEnter(ctx context.Context, session shepherd.Session, message string) error {
	return t.sendMessage(ctx, session, message, false)
}

func (t *Tmux) sendMessage(ctx context.Context, session shepherd.Session, message string, submit bool) error {
	if (submit && strings.TrimSpace(message) == "") || (!submit && message == "") {
		return errors.New("message cannot be empty")
	}
	if err := shepherd.ValidateInteractivePayload("message", message); err != nil {
		return err
	}
	current, err := t.requireInteractiveTarget(ctx, session)
	if err != nil {
		return err
	}

	bufferID, err := randomToken()
	if err != nil {
		return err
	}
	bufferName := "shepherd-" + bufferID
	if _, err := t.run(ctx, []byte(message), "load-buffer", "-b", bufferName, "-"); err != nil {
		return fmt.Errorf("load message buffer: %w", err)
	}
	// Use tmux's terminal-native LF-to-CR conversion so every logical newline
	// is accepted by the pane line discipline, including on tmux 3.4.
	if _, err := t.run(ctx, nil, "paste-buffer", "-d", "-p", "-b", bufferName, "-t", current.PaneID); err != nil {
		_, _ = t.run(context.Background(), nil, "delete-buffer", "-b", bufferName)
		return fmt.Errorf("paste message: %w", err)
	}
	if !submit {
		return nil
	}
	if _, err := t.run(ctx, nil, "send-keys", "-t", current.PaneID, "Enter"); err != nil {
		return fmt.Errorf("submit message: %w", err)
	}
	// Delivery has already succeeded, so presentation metadata is best effort.
	// Returning an error here could encourage the caller to resend the message.
	if preview := userMessagePreview(message); preview != "" {
		_, _ = t.run(ctx, nil, "set-option", "-t", current.Name, "@shepherd_last_user_message", runner.Encode(preview))
	}
	return nil
}

// SendKeys delivers validated named keys, control chords, or single characters
// to a live pane under the same safety refusals as Send. Key presses are UI
// navigation rather than a routed prompt, so they never overwrite the session's
// latest-message brief.
func (t *Tmux) SendKeys(ctx context.Context, session shepherd.Session, keys []string, delay time.Duration) error {
	specs, err := shepherd.ValidateKeys(keys, delay)
	if err != nil {
		return err
	}
	current, err := t.requireInteractiveTarget(ctx, session)
	if err != nil {
		return err
	}
	for index, spec := range specs {
		if index > 0 && delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
		if spec.Literal {
			if _, err := t.run(ctx, nil, "send-keys", "-l", "-t", current.PaneID, "--", spec.TmuxName); err != nil {
				return fmt.Errorf("send key %q: %w", spec.Input, err)
			}
			continue
		}
		if _, err := t.run(ctx, nil, "send-keys", "-t", current.PaneID, spec.TmuxName); err != nil {
			return fmt.Errorf("send key %q: %w", spec.Input, err)
		}
	}
	return nil
}

func (t *Tmux) requireInteractiveTarget(ctx context.Context, session shepherd.Session) (shepherd.Session, error) {
	current, err := t.Find(ctx, session.ID)
	if err != nil {
		return shepherd.Session{}, err
	}
	if !current.Alive() {
		return shepherd.Session{}, fmt.Errorf("session %s has exited", format.ShortID(current.ID))
	}
	if current.Degraded() {
		return shepherd.Session{}, fmt.Errorf("session %s metadata is degraded: %s; attach or stop it instead of injecting input",
			format.ShortID(current.ID), current.ObservationError)
	}
	if current.PaneInMode {
		return shepherd.Session{}, fmt.Errorf("session %s is in a tmux mode; attach and leave that mode before sending", format.ShortID(current.ID))
	}
	if current.InputDisabled {
		return shepherd.Session{}, fmt.Errorf("session %s has tmux input disabled", format.ShortID(current.ID))
	}
	return current, nil
}

func (t *Tmux) Capture(ctx context.Context, session shepherd.Session, lines int) (string, error) {
	return t.capture(ctx, session, lines, false)
}

func (t *Tmux) CaptureStyled(ctx context.Context, session shepherd.Session, lines int) (string, error) {
	return t.capture(ctx, session, lines, true)
}

func (t *Tmux) capture(ctx context.Context, session shepherd.Session, lines int, styled bool) (string, error) {
	if lines <= 0 {
		lines = 80
	}
	args := []string{"capture-pane", "-p"}
	if styled {
		args = append(args, "-e")
	}
	args = append(args, "-J", "-S", fmt.Sprintf("-%d", lines), "-t", session.PaneID)
	output, err := t.run(ctx, nil, args...)
	if err != nil {
		return "", fmt.Errorf("capture session: %w", err)
	}
	return cleanCapture(string(output)), nil
}

func (t *Tmux) Stop(ctx context.Context, session shepherd.Session) error {
	if err := t.killByName(ctx, session.Name); err != nil {
		return fmt.Errorf("stop tmux runtime %s: %w", format.ShortID(session.ID), err)
	}
	return nil
}

func (t *Tmux) AttachCommand(session shepherd.Session) *exec.Cmd {
	command := exec.Command(t.binary, "-L", t.socket, "attach-session", "-t", session.Name)
	command.Env = withoutNestedTmux(os.Environ())
	command.Stdin = os.Stdin
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	return command
}

func (t *Tmux) killByName(ctx context.Context, name string) error {
	_, err := t.run(ctx, nil, "kill-session", "-t", name)
	return err
}

func (t *Tmux) findAfterAmbiguousStart(id string) (shepherd.Session, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	session, err := t.Find(ctx, id)
	return session, err == nil
}

func (t *Tmux) run(ctx context.Context, input []byte, args ...string) ([]byte, error) {
	fullArgs := append([]string{"-L", t.socket}, args...)
	command := exec.CommandContext(ctx, t.binary, fullArgs...)
	if input != nil {
		command.Stdin = bytes.NewReader(input)
	}
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = err.Error()
		}
		return nil, fmt.Errorf("%s", message)
	}
	return stdout.Bytes(), nil
}

// keyBinding reads a single binding without asking tmux to filter to one key.
// tmux 3.7 sends a one-result list-keys query to the target client's status
// line instead of stdout, even for a command running without a client. Listing
// the table and selecting its structured -T <table> <key> prefix works from the
// minimum supported tmux 3.3 onward and keeps doctor output version-neutral.
func (t *Tmux) keyBinding(ctx context.Context, table, key string) (string, error) {
	output, err := t.run(ctx, nil, "list-keys", "-T", table)
	if err != nil {
		return "", err
	}
	if binding, ok := findTmuxKeyBinding(string(output), table, key); ok {
		return binding, nil
	}
	return "", fmt.Errorf("tmux key %s is not bound in table %s", key, table)
}

func findTmuxKeyBinding(output, table, key string) (string, bool) {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		for index := 0; index+2 < len(fields); index++ {
			if fields[index] == "-T" && fields[index+1] == table && fields[index+2] == key {
				return strings.TrimSpace(line), true
			}
		}
	}
	return "", false
}

func parseSession(fields []string) (shepherd.Session, error) {
	if len(fields) < 19 {
		return shepherd.Session{}, fmt.Errorf("tmux session has %d fields, want at least 19", len(fields))
	}
	// The final four fields are optional presentation metadata added after the
	// lifecycle projection. Treat an absent value as empty so fixtures and any
	// transitional caller cannot turn a missing status into a lost runtime.
	for len(fields) < 23 {
		fields = append(fields, "")
	}
	if fields[0] == "" || !validPaneID(fields[1]) || !validSessionID(fields[2]) {
		return shepherd.Session{}, errors.New("invalid Shepherd runtime identity metadata")
	}
	backend, err := shepherd.ParseBackend(fields[5])
	if err != nil {
		return shepherd.Session{}, err
	}
	startedUnix, err := strconv.ParseInt(fields[6], 10, 64)
	if err != nil {
		return shepherd.Session{}, err
	}
	if startedUnix <= 0 {
		return shepherd.Session{}, fmt.Errorf("invalid session start time %q", fields[6])
	}
	prompt, err := decodeMetadata(fields[7])
	if err != nil {
		return shepherd.Session{}, err
	}
	root, err := decodeMetadata(fields[8])
	if err != nil {
		return shepherd.Session{}, err
	}
	if strings.TrimSpace(prompt) == "" || strings.TrimSpace(root) == "" {
		return shepherd.Session{}, errors.New("missing Shepherd prompt or root metadata")
	}
	// This option is optional presentation metadata. A malformed value must not
	// hide an otherwise valid runtime from discovery.
	lastUserMessage, _ := decodeMetadata(fields[18])
	nativeStatus := parseNativeStatus(backend, fields[19], fields[20], fields[21], fields[22])
	deadUnix, _ := strconv.ParseInt(fields[11], 10, 64)
	activityUnix, _ := strconv.ParseInt(fields[12], 10, 64)
	attached, _ := strconv.Atoi(fields[15])
	paneModeCount, _ := strconv.Atoi(fields[16])

	status := shepherd.StatusLive
	var exitCode *int
	if fields[9] == "1" {
		status = shepherd.StatusExited
		if fields[10] != "" {
			code, err := strconv.Atoi(fields[10])
			if err != nil {
				return shepherd.Session{}, fmt.Errorf("parse pane exit status %q: %w", fields[10], err)
			}
			exitCode = &code
			if code != 0 {
				status = shepherd.StatusFailed
			}
		}
	}
	return shepherd.Session{
		Name: fields[0], PaneID: fields[1], ID: fields[2], Backend: backend,
		Prompt: prompt, LastUserMessage: lastUserMessage, NativeStatus: nativeStatus,
		Root: root, Status: status,
		StartedAt: time.Unix(startedUnix, 0), EndedAt: unixTime(deadUnix),
		LastActivityAt: unixTime(activityUnix), ExitCode: exitCode,
		CurrentPath: fields[13], CurrentCommand: fields[14],
		AttachedClients: attached, PaneInMode: paneModeCount != 0,
		InputDisabled: fields[17] == "1",
	}, nil
}

// degradedSession preserves the process truth that tmux can still prove when
// required Shepherd metadata is malformed. It intentionally does not guess at
// backend, prompt, root, or exit code values that failed strict parsing.
func degradedSession(fields []string, cause error) shepherd.Session {
	for len(fields) < 23 {
		fields = append(fields, "")
	}
	backend, _ := shepherd.ParseBackend(fields[5])
	startedUnix, _ := strconv.ParseInt(fields[6], 10, 64)
	prompt, _ := decodeMetadata(fields[7])
	root, _ := decodeMetadata(fields[8])
	lastUserMessage, _ := decodeMetadata(fields[18])
	deadUnix, _ := strconv.ParseInt(fields[11], 10, 64)
	activityUnix, _ := strconv.ParseInt(fields[12], 10, 64)
	attached, _ := strconv.Atoi(fields[15])
	paneModeCount, _ := strconv.Atoi(fields[16])

	status := shepherd.StatusLive
	if fields[9] == "1" {
		status = shepherd.StatusExited
	}
	return shepherd.Session{
		Name: fields[0], PaneID: fields[1], ID: fields[2], Backend: backend,
		Prompt: prompt, LastUserMessage: lastUserMessage,
		NativeStatus: parseNativeStatus(backend, fields[19], fields[20], fields[21], fields[22]),
		Root:         root, Status: status, StartedAt: unixTime(startedUnix), EndedAt: unixTime(deadUnix),
		LastActivityAt: unixTime(activityUnix), CurrentPath: fields[13], CurrentCommand: fields[14],
		AttachedClients: attached, PaneInMode: paneModeCount != 0, InputDisabled: fields[17] == "1",
		ObservationError: boundedObservationError(cause.Error()),
	}
}

func boundedObservationError(value string) string {
	const maxRunes = 240
	value = format.OneLine(value)
	runes := []rune(value)
	if len(runes) > maxRunes {
		value = string(runes[:maxRunes])
	}
	return value
}

func parseNativeStatus(backend shepherd.Backend, encodedState, encodedMetrics, titleMarker, paneTitle string) string {
	switch backend {
	case shepherd.BackendClaude:
		state, _ := decodeMetadata(encodedState)
		metrics, _ := decodeMetadata(encodedMetrics)
		return runner.BoundedNativeStatus(strings.Join(nonemptyStatusParts(state, metrics), " · "))
	case shepherd.BackendCodex:
		if titleMarker != "1" {
			return ""
		}
		return runner.BoundedNativeStatus(paneTitle)
	default:
		return ""
	}
}

func nonemptyStatusParts(values ...string) []string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		if value = runner.BoundedNativeStatus(value); value != "" {
			parts = append(parts, value)
		}
	}
	return parts
}

// PublishNativeStatus writes one Claude callback into pane-scoped tmux
// metadata. The callback runs inside the pane, so TMUX_PANE is the authority;
// values are base64 encoded and later sanitized and bounded again on read.
func PublishNativeStatus(ctx context.Context, update runner.NativeStatusUpdate) error {
	pane := strings.TrimSpace(os.Getenv("TMUX_PANE"))
	if !validPaneID(pane) {
		return errors.New("native status callback is not running in a tmux pane")
	}
	binary, err := exec.LookPath("tmux")
	if err != nil {
		return fmt.Errorf("publish native status: %w", err)
	}
	commands := make([][]string, 0, 2)
	if state := runner.BoundedNativeStatus(update.State); state != "" {
		commands = append(commands, []string{"set-option", "-p", "-t", pane, nativeStateOption, runner.Encode(state)})
	}
	if metrics := runner.BoundedNativeStatus(update.Metrics); metrics != "" {
		commands = append(commands, []string{"set-option", "-p", "-t", pane, nativeMetricsOption, runner.Encode(metrics)})
	}
	if len(commands) == 0 {
		return nil
	}
	command := exec.CommandContext(ctx, binary, joinTmuxCommands(commands)...)
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("publish native status: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

func validPaneID(value string) bool {
	if len(value) < 2 || value[0] != '%' {
		return false
	}
	for _, character := range value[1:] {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}

func userMessagePreview(message string) string {
	message = ansi.Strip(message)
	message = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, message)
	message = strings.Join(strings.Fields(message), " ")
	runes := []rune(message)
	if len(runes) > 280 {
		message = string(runes[:280])
	}
	return message
}

func decodeMetadata(value string) (string, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return "", fmt.Errorf("decode session metadata: %w", err)
	}
	return string(decoded), nil
}

func randomToken() (string, error) {
	var value [5]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", fmt.Errorf("generate session id: %w", err)
	}
	return hex.EncodeToString(value[:]), nil
}

func validSessionID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for index, r := range value {
		switch index {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
				return false
			}
		}
	}
	return true
}

func titleFor(prompt, id string) string {
	prompt = ansi.Strip(prompt)
	prompt = strings.Map(func(r rune) rune {
		if !unicode.IsControl(r) || unicode.IsSpace(r) {
			return r
		}
		return -1
	}, prompt)
	words := strings.Fields(prompt)
	if len(words) > 5 {
		words = words[:5]
	}
	title := strings.Join(words, " ")
	if len([]rune(title)) > 36 {
		title = string([]rune(title)[:36])
	}
	if title == "" {
		title = "shepherd " + format.ShortID(id)
	}
	return title
}

func unixTime(value int64) time.Time {
	if value <= 0 {
		return time.Time{}
	}
	return time.Unix(value, 0)
}

func joinTmuxCommands(commands [][]string) []string {
	var result []string
	for index, command := range commands {
		if index > 0 {
			result = append(result, ";")
		}
		result = append(result, command...)
	}
	return result
}

func isMissingServer(err error) bool {
	message := err.Error()
	return strings.Contains(message, "no server running") ||
		strings.Contains(message, "No such file or directory") ||
		strings.Contains(message, "error connecting")
}

func withoutNestedTmux(environment []string) []string {
	result := make([]string, 0, len(environment))
	termFound := false
	for _, entry := range environment {
		if strings.HasPrefix(entry, "TMUX=") || strings.HasPrefix(entry, "TMUX_PANE=") {
			continue
		}
		if strings.HasPrefix(entry, "TERM=") {
			termFound = true
			if entry == "TERM=" || entry == "TERM=dumb" {
				entry = "TERM=xterm-256color"
			}
		}
		result = append(result, entry)
	}
	if !termFound {
		result = append(result, "TERM=xterm-256color")
	}
	return result
}

func cleanCapture(value string) string {
	lines := strings.Split(strings.ReplaceAll(value, "\r", ""), "\n")
	isBlank := func(line string) bool {
		return strings.TrimSpace(ansi.Strip(line)) == ""
	}
	for len(lines) > 0 && isBlank(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	if len(lines) > 0 && strings.HasPrefix(strings.TrimSpace(ansi.Strip(lines[len(lines)-1])), "Pane is dead (") {
		lines = lines[:len(lines)-1]
	}
	for len(lines) > 0 && isBlank(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

// baselineEnvironmentNames are the variables the long-lived tmux server must
// re-read from each client rather than remember, so that a credential the user
// has since removed cannot survive into a later session.
//
// Only the runner overrides are listed from Shepherd's own set. The rest are
// read by the shepherd process rather than by an agent, and
// SHEPHERD_SESSION_ID is written per session with new-session -e: refreshing
// that one from the attaching client would replace a session's own identity
// with the identity of whoever attached.
var baselineEnvironmentNames = []string{
	"DISPLAY", "KRB5CCNAME", "SSH_ASKPASS", "SSH_AUTH_SOCK", "SSH_AGENT_PID",
	"SSH_CONNECTION", "WINDOWID", "XAUTHORITY", "PATH", "SHELL", "USER",
	"LOGNAME", "LANG", "LC_ALL", "LC_CTYPE", "COLORTERM", "TERM_PROGRAM",
	"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "CLAUDE_CODE_USE_BEDROCK",
	"CLAUDE_CODE_USE_VERTEX", "AWS_PROFILE", "AWS_REGION", "AWS_DEFAULT_REGION",
	"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN",
	"GOOGLE_APPLICATION_CREDENTIALS", "CLOUD_ML_REGION",
	"ANTHROPIC_VERTEX_PROJECT_ID", "AZURE_OPENAI_API_KEY",
	env.CodexBinary, env.ClaudeBinary,
}

func currentEnvironmentNames(serverEnvironment string) []string {
	names := make(map[string]struct{}, len(os.Environ())+len(baselineEnvironmentNames))
	for _, name := range baselineEnvironmentNames {
		names[name] = struct{}{}
	}
	for _, entry := range os.Environ() {
		name, _, ok := strings.Cut(entry, "=")
		if !ok || !safeEnvironmentName(name) {
			continue
		}
		names[name] = struct{}{}
	}
	for _, entry := range strings.Split(serverEnvironment, "\n") {
		entry = strings.TrimPrefix(entry, "-")
		name, _, _ := strings.Cut(entry, "=")
		if !safeEnvironmentName(name) {
			continue
		}
		names[name] = struct{}{}
	}
	result := make([]string, 0, len(names))
	for name := range names {
		result = append(result, name)
	}
	sort.Strings(result)
	return result
}

func safeEnvironmentName(value string) bool {
	if !validEnvironmentName(value) || runner.IsNestingEnvVar(value) {
		return false
	}
	switch value {
	case "TMUX", "TMUX_PANE", "TERM", "PWD", "OLDPWD", "SHLVL", "_":
		return false
	default:
		return true
	}
}

func validEnvironmentName(value string) bool {
	if value == "" {
		return false
	}
	for index, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' || (index > 0 && r >= '0' && r <= '9') {
			continue
		}
		return false
	}
	return true
}
