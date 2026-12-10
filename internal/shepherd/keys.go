package shepherd

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// MaxKeysPerCall bounds one `shepherd keys` invocation so a single command
	// cannot queue an unbounded burst of keystrokes.
	MaxKeysPerCall = 64

	// MaxKeyDelay bounds the optional inter-key pause in `shepherd keys --delay`.
	MaxKeyDelay = 5 * time.Second
)

// KeySpec is one validated keystroke ready for tmux send-keys. Named keys and
// control chords map to a canonical tmux key name; single printable ASCII runes
// are delivered literally (-l) so tmux never misinterprets them as key names.
type KeySpec struct {
	Input    string
	TmuxName string
	Literal  bool
}

// namedKeys is the single table mapping lowercase key names and ergonomic
// aliases to canonical tmux 3.3+ send-keys names. Adding a key name is a
// one-line edit here and applies uniformly to CLI validation, controller checks,
// and tmux dispatch.
var namedKeys = map[string]string{
	"enter":     "Enter",
	"return":    "Enter",
	"esc":       "Escape",
	"escape":    "Escape",
	"up":        "Up",
	"down":      "Down",
	"left":      "Left",
	"right":     "Right",
	"tab":       "Tab",
	"s-tab":     "BTab",
	"btab":      "BTab",
	"space":     "Space",
	"bspace":    "BSpace",
	"backspace": "BSpace",
	"dc":        "DC",
	"delete":    "DC",
	"del":       "DC",
	"home":      "Home",
	"end":       "End",
	"pgup":      "PPage",
	"ppage":     "PPage",
	"pageup":    "PPage",
	"pgdn":      "NPage",
	"pgdown":    "NPage",
	"npage":     "NPage",
	"pagedown":  "NPage",
	"f1":        "F1",
	"f2":        "F2",
	"f3":        "F3",
	"f4":        "F4",
	"f5":        "F5",
	"f6":        "F6",
	"f7":        "F7",
	"f8":        "F8",
	"f9":        "F9",
	"f10":       "F10",
	"f11":       "F11",
	"f12":       "F12",
}

// ParseKey validates one key token for `shepherd keys`. Any multi-character
// token that is not a known named key or C-<key> control chord is rejected so
// callers route literal text through `shepherd send --no-enter` instead.
func ParseKey(raw string) (KeySpec, error) {
	if raw == "" {
		return KeySpec{}, errors.New("key cannot be empty")
	}
	if utf8.RuneCountInString(raw) == 1 {
		r, _ := utf8.DecodeRuneInString(raw)
		if r == ' ' {
			return KeySpec{Input: "Space", TmuxName: "Space"}, nil
		}
		if r >= 0x21 && r <= 0x7e {
			return KeySpec{Input: raw, TmuxName: raw, Literal: true}, nil
		}
		return KeySpec{}, fmt.Errorf("unsupported key %q (use named keys like Enter, Tab, or C-c)", raw)
	}
	if strings.TrimSpace(raw) != raw {
		return KeySpec{}, fmt.Errorf("unknown key %q (cannot have leading or trailing whitespace)", raw)
	}
	lower := strings.ToLower(raw)
	if canonical, ok := namedKeys[lower]; ok {
		return KeySpec{Input: canonical, TmuxName: canonical}, nil
	}
	if rest, ok := strings.CutPrefix(lower, "c-"); ok && len(rest) == 1 {
		b := rest[0]
		if (b >= 'a' && b <= 'z') || b == '[' || b == '\\' || b == ']' || b == '^' || b == '_' || b == '@' {
			canonical := "C-" + rest
			return KeySpec{Input: canonical, TmuxName: canonical}, nil
		}
	}
	return KeySpec{}, fmt.Errorf("unknown key %q (use named keys like Enter, Esc, Up, Down, Tab, S-Tab, F1-F12, C-c, or single characters; use shepherd send --no-enter for literal text)", raw)
}

// ValidateKeys checks a key sequence and inter-key delay before any tmux I/O.
func ValidateKeys(keys []string, delay time.Duration) ([]KeySpec, error) {
	if len(keys) == 0 {
		return nil, errors.New("at least one key is required")
	}
	if len(keys) > MaxKeysPerCall {
		return nil, fmt.Errorf("too many keys (%d); maximum is %d", len(keys), MaxKeysPerCall)
	}
	if delay < 0 || delay > MaxKeyDelay {
		return nil, fmt.Errorf("delay must be between 0ms and %dms", MaxKeyDelay.Milliseconds())
	}
	specs := make([]KeySpec, 0, len(keys))
	for _, raw := range keys {
		spec, err := ParseKey(raw)
		if err != nil {
			return nil, err
		}
		specs = append(specs, spec)
	}
	return specs, nil
}
