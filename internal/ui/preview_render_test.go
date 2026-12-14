package ui

import (
	"fmt"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/ez-gz/shepherd/internal/format"
)

// drawWithRenderer draws lines exactly as Bubble Tea's renderer does, so a
// sequence the renderer cannot decode panics here instead of in the TUI.
func drawWithRenderer(t *testing.T, lines []string, width int) {
	t.Helper()
	screen := uv.NewScreenBuffer(width+2, len(lines)+1)
	uv.NewStyledString(strings.Join(lines, "\n")).Draw(screen, screen.Bounds())
}

// truecolorPane mimics an agent pane that recolors every word with 24-bit
// colors and attributes, the shape that crashed the dashboard (c3d04aa).
func truecolorPane() string {
	var pane strings.Builder
	for line := 0; line < 30; line++ {
		for word := 0; word < 40; word++ {
			fmt.Fprintf(&pane, "\x1b[1;3;4;9;38;2;%d;%d;%d;48;2;%d;%d;%dmw%d ", word, line, 7, line, word, 9, word)
		}
		pane.WriteString("\n")
	}
	return pane.String()
}

func TestPreviewWrapNeverEmitsMoreSGRParamsThanTheRendererHolds(t *testing.T) {
	pane := format.SanitizeSGR(truecolorPane())
	for _, width := range []int{8, 20, 47, 80, 133} {
		lines := renderPreviewLines(pane, width, 200)
		if !decodesSafely(lines) {
			t.Fatalf("width %d: preview lines do not decode safely", width)
		}
		parser := ansi.NewParser()
		for _, line := range lines {
			var state byte
			for remaining := line; len(remaining) > 0; {
				parser.Reset()
				seq, _, n, newState := ansi.DecodeSequence(remaining, state, parser)
				if len(seq) > 0 && seq[0] == ansi.ESC && len(parser.Params()) > format.MaxSGRParams {
					t.Fatalf("width %d: %q has %d params", width, seq, len(parser.Params()))
				}
				remaining, state = remaining[n:], newState
			}
		}
		drawWithRenderer(t, lines, width)
	}
}

func TestPreviewContinuationKeepsColorsAfterLongStyleHistory(t *testing.T) {
	var state sgrState
	state.consume(truecolorPane())
	state.consume("\x1b[22;31m")
	if got, want := state.prefix(), "\x1b[3;4;9m\x1b[31m\x1b[48;2;29;39;9m"; got != want {
		t.Fatalf("prefix = %q, want %q", got, want)
	}
	state.consume("\x1b[0m")
	if got := state.prefix(); got != "" {
		t.Fatalf("prefix after reset = %q", got)
	}
}

func TestDecodesSafelyRejectsOversizedAndUnterminatedSequences(t *testing.T) {
	oversized := "\x1b[" + strings.Repeat("1;", 40) + "1mx"
	for _, lines := range [][]string{{oversized}, {"text \x1b[31"}, {"\x1b]8;;http://x"}} {
		if decodesSafely(lines) {
			t.Fatalf("decodesSafely(%q) = true", lines)
		}
	}
	if !decodesSafely([]string{"\x1b[31mred\x1b[m plain"}) {
		t.Fatal("plain SGR line rejected")
	}
}

func FuzzPreviewPipelineNeverPanicsRenderer(f *testing.F) {
	f.Add(truecolorPane(), 40)
	f.Add("\x1b["+strings.Repeat("38;2;1;2;3;", 20)+"mx", 10)
	f.Add("\x1b[4:3;58:2::1:2:3mcurly\x1b]8;;u\x07l\x1b]8;;\x07\x1bP+q\x1b\\\x9b31m", 5)
	f.Fuzz(func(t *testing.T, pane string, width int) {
		width = 1 + abs(width)%160
		lines := renderPreviewLines(format.SanitizeSGR(pane), width, 60)
		if !decodesSafely(lines) {
			t.Fatalf("sanitized preview does not decode safely: %q", lines)
		}
		drawWithRenderer(t, lines, width)
	})
}

func abs(value int) int {
	if value < 0 {
		return -value
	}
	return value
}
