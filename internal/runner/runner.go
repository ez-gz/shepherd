package runner

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/ez-gz/shepherd/internal/env"
	"github.com/ez-gz/shepherd/internal/shepherd"
)

// Launch is everything an adapter needs to build a runner's argv. It is a
// struct rather than a parameter list because Resume is the fourth thing that
// varies and a fourth bare string argument would be one nobody could read at
// the call site.
type Launch struct {
	Prompt string
	Title  string
	// Model is an optional session-scoped model override forwarded via modelFlags.
	Model string
	// Callback is the Shepherd executable a runner may invoke for session-local
	// instrumentation. It is an absolute path in real launches; tests and other
	// adapter callers may leave it empty, in which case "shepherd" is used.
	Callback string
	// SessionID is Shepherd's durable id for the session being started. Claude
	// accepts it as its own conversation id, which is what makes a fresh Claude
	// session's conversation known without asking anyone.
	SessionID string
	// Resume names a native conversation to continue instead of beginning one.
	// Empty starts fresh. When it is set the runner, not Shepherd, owns the
	// resulting conversation id — it is the id being resumed.
	Resume string
	// Fork branches Resume into a new native conversation instead of attaching
	// another writer to it. It is meaningful only when Resume is non-empty.
	Fork bool
}

// Resuming reports whether this launch continues an existing conversation.
func (l Launch) Resuming() bool { return strings.TrimSpace(l.Resume) != "" }
func (l Launch) Forking() bool  { return l.Resuming() && l.Fork }

type Adapter interface {
	Backend() shepherd.Backend
	Binary() string
	Arguments(Launch) []string
	// SupportsResume reports whether this runner can continue a conversation by
	// id. A runner that cannot must refuse the request rather than silently
	// starting a fresh session that looks resumed.
	SupportsResume() bool
	SupportsFork() bool
}

// modelFlags maps each native runner to its session-scoped model CLI flag.
// Keeping this in one table means adding a runner's model flag is a one-line
// edit here.
var modelFlags = map[shepherd.Backend]string{
	shepherd.BackendCodex:  "-m",
	shepherd.BackendClaude: "--model",
}

// ModelFlag returns the CLI flag that selects a session-only model for backend.
func ModelFlag(backend shepherd.Backend) (string, bool) {
	flag, ok := modelFlags[backend]
	return flag, ok
}

// NestingEnvVars lists parent-session nesting markers stripped from spawned
// runners' environments so sessions launched by a pilot or lead run as
// independent top-level sessions. Only markers verified against the installed
// runner binaries and live tmux environments belong here:
//   - CLAUDECODE: Claude Code's nested-session detection guard.
//   - CLAUDE_CODE_CHILD_SESSION: marks a child Claude Code process and disables
//     transcript saving, which otherwise breaks `shepherd history`.
//   - CLAUDE_CODE_ENTRYPOINT: parent Claude Code invocation entrypoint marker.
//   - CLAUDE_CODE_SESSION_ID: parent Claude Code session UUID.
//   - CLAUDE_PID: parent Claude Code process ID.
var NestingEnvVars = []string{
	"CLAUDECODE",
	"CLAUDE_CODE_CHILD_SESSION",
	"CLAUDE_CODE_ENTRYPOINT",
	"CLAUDE_CODE_SESSION_ID",
	"CLAUDE_PID",
}

// IsNestingEnvVar reports whether name is a runner nesting marker that must not
// propagate from a parent agent into independent Shepherd sessions.
func IsNestingEnvVar(name string) bool {
	for _, candidate := range NestingEnvVars {
		if candidate == name {
			return true
		}
	}
	return false
}

type codexAdapter struct{}

func (codexAdapter) Backend() shepherd.Backend { return shepherd.BackendCodex }
func (codexAdapter) Binary() string {
	return env.ValueOr(env.CodexBinary, "codex")
}
func (codexAdapter) SupportsResume() bool { return true }
func (codexAdapter) SupportsFork() bool   { return true }

// Arguments builds Codex argv. Codex has no flag for choosing a session id at
// launch, so a fresh session carries no identity Shepherd chose; `codex resume`
// takes the id Codex minted as a positional argument.
func (codexAdapter) Arguments(launch Launch) []string {
	args := []string{"-c", CodexTerminalTitleOverride}
	if launch.Model != "" {
		if flag, ok := ModelFlag(shepherd.BackendCodex); ok {
			args = append(args, flag, launch.Model)
		}
	}
	if launch.Forking() {
		return append(args, "fork", launch.Resume, "--", launch.Prompt)
	}
	if launch.Resuming() {
		return append(args, "resume", launch.Resume, "--", launch.Prompt)
	}
	return append(args, "--", launch.Prompt)
}

type claudeAdapter struct{}

func (claudeAdapter) Backend() shepherd.Backend { return shepherd.BackendClaude }
func (claudeAdapter) Binary() string {
	return env.ValueOr(env.ClaudeBinary, "claude")
}
func (claudeAdapter) SupportsResume() bool { return true }
func (claudeAdapter) SupportsFork() bool   { return true }

// Arguments builds Claude argv. --session-id and --resume are mutually
// exclusive: the first names a conversation to create, the second names one
// that already exists, and passing both asks Claude to do two different things
// with one identity.
func (claudeAdapter) Arguments(launch Launch) []string {
	args := []string{"--settings", ClaudeSettings(launch.Callback)}
	if launch.Model != "" {
		if flag, ok := ModelFlag(shepherd.BackendClaude); ok {
			args = append(args, flag, launch.Model)
		}
	}
	if launch.Forking() {
		return append(args,
			"--resume", launch.Resume, "--fork-session", "--name", launch.Title, "--", launch.Prompt)
	}
	if launch.Resuming() {
		return append(args,
			"--resume", launch.Resume, "--name", launch.Title, "--", launch.Prompt)
	}
	return append(args,
		"--session-id", launch.SessionID, "--name", launch.Title, "--", launch.Prompt)
}

func AdapterFor(backend shepherd.Backend) (Adapter, error) {
	switch backend {
	case shepherd.BackendCodex:
		return codexAdapter{}, nil
	case shepherd.BackendClaude:
		return claudeAdapter{}, nil
	default:
		return nil, fmt.Errorf("unsupported runner %q", backend)
	}
}

// ResolveCommand snapshots the executable and fixed arguments before tmux is
// involved. This keeps dashboard and CLI launches consistent even when the
// private tmux server has an older PATH. The macOS application candidates
// cover Codex installations bundled with the desktop app but not linked into
// the user's login-shell PATH.
func ResolveCommand(backend shepherd.Backend, configured []string) ([]string, error) {
	adapter, err := AdapterFor(backend)
	if err != nil {
		return nil, err
	}
	command := append([]string(nil), configured...)
	if len(command) == 0 {
		command = []string{adapter.Binary()}
	}
	if strings.TrimSpace(command[0]) == "" {
		return nil, fmt.Errorf("find %s runner: command executable is empty", backend)
	}
	path, err := exec.LookPath(command[0])
	if err != nil && command[0] == "codex" && backend == shepherd.BackendCodex {
		path, err = firstExecutable(codexAppCandidates())
	}
	if err != nil {
		return nil, fmt.Errorf("find %s runner %q: %w", backend, command[0], err)
	}
	if !filepath.IsAbs(path) {
		path, err = filepath.Abs(path)
		if err != nil {
			return nil, fmt.Errorf("resolve %s runner %q: %w", backend, command[0], err)
		}
	}
	command[0] = path
	return command, nil
}

func codexAppCandidates() []string {
	paths := []string{
		"/Applications/ChatGPT.app/Contents/Resources/codex",
		"/Applications/Codex.app/Contents/Resources/codex",
	}
	if home, err := os.UserHomeDir(); err == nil {
		paths = append(paths,
			filepath.Join(home, "Applications", "ChatGPT.app", "Contents", "Resources", "codex"),
			filepath.Join(home, "Applications", "Codex.app", "Contents", "Resources", "codex"),
		)
	}
	return paths
}

func firstExecutable(candidates []string) (string, error) {
	var lastErr error
	for _, candidate := range candidates {
		path, err := exec.LookPath(candidate)
		if err == nil {
			return path, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = exec.ErrNotFound
	}
	return "", lastErr
}

// ExecEncoded is the hidden child-process entry point launched directly by
// tmux. Prompt, title, resume target, and model are encoded only to keep tmux
// argv metadata compact; no value is ever evaluated by a shell.
func ExecEncoded(backendValue, encodedPrompt, encodedTitle, encodedCommand, encodedResume, forkValue, encodedModel string) error {
	backend, err := shepherd.ParseBackend(backendValue)
	if err != nil {
		return err
	}
	prompt, err := decode(encodedPrompt)
	if err != nil {
		return fmt.Errorf("decode prompt: %w", err)
	}
	title, err := decode(encodedTitle)
	if err != nil {
		return fmt.Errorf("decode title: %w", err)
	}
	resume, err := decode(encodedResume)
	if err != nil {
		return fmt.Errorf("decode resume target: %w", err)
	}
	model, err := decode(encodedModel)
	if err != nil {
		return fmt.Errorf("decode model: %w", err)
	}
	if model != "" {
		if err := shepherd.ValidateModel(backend, model); err != nil {
			return err
		}
	}

	adapter, err := AdapterFor(backend)
	if err != nil {
		return err
	}
	launch := Launch{
		Prompt: prompt, Title: title, Model: model,
		SessionID: os.Getenv(env.SessionID), Resume: resume, Fork: forkValue == "1",
	}
	if callback, callbackErr := os.Executable(); callbackErr == nil {
		launch.Callback = callback
	}
	if launch.Resuming() && !adapter.SupportsResume() {
		return fmt.Errorf("runner %s cannot resume a conversation", backend)
	}
	if launch.Forking() && !adapter.SupportsFork() {
		return fmt.Errorf("runner %s cannot fork a conversation", backend)
	}
	if launch.Fork && !launch.Resuming() {
		return errors.New("fork requires a conversation to branch")
	}
	command, err := DecodeCommand(encodedCommand)
	if err != nil {
		return fmt.Errorf("decode runner command: %w", err)
	}
	if len(command) == 0 {
		return errors.New("runner command cannot be empty")
	}
	path, err := exec.LookPath(command[0])
	if err != nil {
		return fmt.Errorf("find %s runner %q: %w", backend, command[0], err)
	}
	args := append([]string{path}, command[1:]...)
	args = append(args, adapter.Arguments(launch)...)
	return syscall.Exec(path, args, interactiveEnvironment(os.Environ()))
}

// interactiveEnvironment removes the conventional color opt-out and parent
// agent nesting markers from the environment handed to an interactive coding
// agent. Shepherd's own process, the user's shell, and every credential keep
// their original values; a fresh slice is built for this one exec boundary.
func interactiveEnvironment(environment []string) []string {
	result := make([]string, 0, len(environment))
	for _, entry := range environment {
		name, _, _ := strings.Cut(entry, "=")
		if name == "NO_COLOR" || IsNestingEnvVar(name) {
			continue
		}
		result = append(result, entry)
	}
	return result
}

func Encode(value string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(value))
}

func EncodeCommand(command []string) (string, error) {
	data, err := json.Marshal(command)
	if err != nil {
		return "", err
	}
	return Encode(string(data)), nil
}

func DecodeCommand(value string) ([]string, error) {
	decoded, err := decode(value)
	if err != nil {
		return nil, err
	}
	var command []string
	if err := json.Unmarshal([]byte(decoded), &command); err != nil {
		return nil, err
	}
	return command, nil
}

func decode(value string) (string, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	return string(decoded), err
}
