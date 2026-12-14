// Package format holds the presentation helpers that every Shepherd surface
// shares: how long a session has been running, how an id is abbreviated, how a
// path is shortened, and how untrusted text is made safe to print on one line.
//
// These lived separately in cmd/shepherd and internal/ui and drifted. The terminal
// dashboard learned to render a three-day-old session as "3d" while shepherd list kept
// reporting "72h00m" for the same session, because the two copies of
// formatDuration were edited at different times. A user comparing the two
// surfaces saw a discrepancy that no test could catch, since each copy was
// self-consistent.
//
// The package deliberately imports nothing from the rest of Shepherd. It is a
// leaf, so any surface can use it without creating a dependency cycle, and
// there is never a reason to write a second copy.
package format

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// Duration renders an elapsed time in the most significant unit that still
// carries information, so a column stays narrow without becoming a lie.
func Duration(value time.Duration) string {
	if value < time.Minute {
		return fmt.Sprintf("%ds", max(0, int(value.Seconds())))
	}
	if value < time.Hour {
		return fmt.Sprintf("%dm", int(value.Minutes()))
	}
	if value < 24*time.Hour {
		return fmt.Sprintf("%dh%02dm", int(value.Hours()), int(value.Minutes())%60)
	}
	return fmt.Sprintf("%dd", int(value.Hours()/24))
}

// RelativeTime renders how long ago something happened. A moment that has only
// just passed reads as "now" rather than a jittering second count.
func RelativeTime(value, now time.Time) string {
	delta := now.Sub(value)
	if delta < 0 {
		delta = 0
	}
	if delta < 2*time.Second {
		return "now"
	}
	return Duration(delta) + " ago"
}

// ShortID abbreviates a durable identifier to the prefix a human types.
//
// Separators are removed first so that the abbreviation counts six significant
// characters rather than six bytes of a UUID's layout. Shepherd's ids are UUIDs,
// whose first group is already eight hex digits, so this matters only if the id
// format ever changes — which is exactly when a silent disagreement between two
// copies of this function would have been most expensive.
func ShortID(id string) string {
	clean := strings.ReplaceAll(id, "-", "")
	if len(clean) <= 6 {
		return clean
	}
	return clean[:6]
}

// CompactPath replaces the user's home directory with ~ so a root fits a column
// without losing the part that identifies it.
func CompactPath(path string) string {
	home, err := os.UserHomeDir()
	if err == nil && (path == home || strings.HasPrefix(path, home+string(filepath.Separator))) {
		return "~" + strings.TrimPrefix(path, home)
	}
	return path
}

// Sanitize strips ANSI sequences and control characters from text that came
// from an agent's terminal, keeping newlines and tabs so multi-line output
// remains readable. Everything Shepherd prints from a pane passes through here:
// an escape sequence that survived would let a session's output move the
// cursor, repaint the dashboard, or hide what it did.
func Sanitize(value string) string {
	value = ansi.Strip(value)
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) {
			return r
		}
		return -1
	}, value)
}

// SanitizeSGR keeps valid 7-bit CSI SGR (...m) styling sequences while
// dropping every other escape sequence (OSC, DCS, APC, PM, SOS, cursor moves,
// private or intermediate CSI, 8-bit C1 sequences, malformed escapes) and every
// C0/C1 control character except newlines and tabs. Untrusted pane output that
// wants terminal colors must pass through here so nothing other than SGR can
// reach the dashboard terminal.
func SanitizeSGR(value string) string {
	if value == "" {
		return ""
	}
	var out strings.Builder
	out.Grow(len(value))
	var state byte
	remaining := value
	for len(remaining) > 0 {
		seq, _, n, newState := ansi.DecodeSequence(remaining, state, nil)
		if n <= 0 {
			remaining = remaining[1:]
			state = ansi.NormalState
			continue
		}
		remaining = remaining[n:]
		if state != ansi.NormalState || newState != ansi.NormalState {
			state = newState
			continue
		}
		if isSafeSGR(seq) {
			writeBoundedSGR(&out, seq[2:len(seq)-1])
			continue
		}
		if len(seq) > 0 && (seq[0] == ansi.ESC || (seq[0] >= 0x80 && seq[0] <= 0x9f)) {
			continue
		}
		for _, r := range seq {
			if r == '\n' || r == '\t' || !unicode.IsControl(r) {
				out.WriteRune(r)
			}
		}
	}
	return out.String()
}

func isSafeSGR(seq string) bool {
	if len(seq) < 3 || len(seq) > 256 || seq[0] != ansi.ESC || seq[1] != '[' || seq[len(seq)-1] != 'm' {
		return false
	}
	for index := 2; index < len(seq)-1; index++ {
		b := seq[index]
		if (b < '0' || b > '9') && b != ';' && b != ':' {
			return false
		}
	}
	return true
}

// MaxSGRParams bounds the parameters (including ':' sub-parameters) in any SGR
// sequence the preview emits. Terminal renderers decode into fixed-size
// parameter buffers (charmbracelet/x/ansi uses 32 and panics past it), so pane
// output must never reach them with more.
const MaxSGRParams = 16

// SGRUnits splits SGR parameters into self-contained attributes, keeping
// extended colors (38/48/58 with 5;n or 2;r;g;b) together so they can be
// re-emitted or split across sequences without changing their meaning. An
// empty parameter string yields a single reset unit.
func SGRUnits(params string) []string {
	tokens := strings.Split(params, ";")
	units := make([]string, 0, len(tokens))
	for index := 0; index < len(tokens); {
		step := 1
		if token := tokens[index]; (token == "38" || token == "48" || token == "58") && index+1 < len(tokens) {
			switch tokens[index+1] {
			case "5":
				step = 3
			case "2":
				step = 5
			}
		}
		step = min(step, len(tokens)-index)
		units = append(units, strings.Join(tokens[index:index+step], ";"))
		index += step
	}
	return units
}

// SGRParamCount counts the parameter slots a unit occupies in a decoder.
func SGRParamCount(unit string) int {
	return strings.Count(unit, ";") + strings.Count(unit, ":") + 1
}

// writeBoundedSGR re-emits SGR parameters as one or more sequences of at most
// MaxSGRParams parameters each, dropping any single unit that cannot fit.
func writeBoundedSGR(out *strings.Builder, params string) {
	var chunk []string
	count := 0
	flush := func() {
		if len(chunk) > 0 {
			out.WriteString("\x1b[" + strings.Join(chunk, ";") + "m")
			chunk, count = chunk[:0], 0
		}
	}
	for _, unit := range SGRUnits(params) {
		size := SGRParamCount(unit)
		if size > MaxSGRParams {
			continue
		}
		if count+size > MaxSGRParams {
			flush()
		}
		chunk = append(chunk, unit)
		count += size
	}
	flush()
}

// OneLine collapses sanitized text onto a single line, which is what a table
// cell or a status row can actually hold. It is idempotent, so wrapping text
// that was already flattened is harmless.
func OneLine(value string) string {
	return strings.Join(strings.Fields(Sanitize(value)), " ")
}
