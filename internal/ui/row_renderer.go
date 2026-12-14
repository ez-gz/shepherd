package ui

import (
	"image/color"
	"path/filepath"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ez-gz/shepherd/internal/brief"
	"github.com/ez-gz/shepherd/internal/control"
	"github.com/ez-gz/shepherd/internal/format"
	"github.com/ez-gz/shepherd/internal/runner"
	"github.com/ez-gz/shepherd/internal/shepherd"
)

// RowAttention is the runner-published attention state for a session row. It is
// mapped strictly from runner.ParseNativeStatus and never inferred from pane
// text.
type RowAttention uint8

const (
	AttentionNone RowAttention = iota
	AttentionWorking
	AttentionReady
	AttentionNeedsInput
	AttentionError
)

// SessionView is a read-only, plain-data view model built once per rendered
// session row. Row renderers consume SessionView and RowCtx exclusively and
// never touch Model, control.Session, or wall clocks.
type SessionView struct {
	ID             string
	ShortID        string
	Backend        shepherd.Backend
	RootBase       string
	Title          string      // plain resolved lead (with ~ mark when unproven); used by A and B
	Brief          brief.Brief // full resolved brief; used only by classic
	LifecycleIcon  string
	LifecycleLabel string
	Alive          bool
	Failed         bool
	Orphaned       bool

	NativeStatus  string
	Attention     RowAttention
	StatusText    string // runner-published state when present, else LifecycleLabel
	Model         string
	Effort        string
	Context       string
	LatestMessage string
	Age           string
}

// RowTheme carries the palette used by pluggable session-row renderers.
type RowTheme struct {
	ClaudeColor     color.Color
	CodexColor      color.Color
	NoAgentColor    color.Color
	NeedsInputColor color.Color
	ReadyColor      color.Color
	WorkingColor    color.Color
	ErrorColor      color.Color
	MutedColor      color.Color
	TextColor       color.Color
	MarkColor       color.Color
	SelectionBg     color.Color
	ChipFg          color.Color
	SelectedTitleFg color.Color
}

func defaultRowTheme() RowTheme {
	return RowTheme{
		ClaudeColor:     lipgloss.Color("173"),
		CodexColor:      lipgloss.Color("79"),
		NoAgentColor:    lipgloss.Color("105"),
		NeedsInputColor: lipgloss.Color("214"),
		ReadyColor:      lipgloss.Color("114"),
		WorkingColor:    lipgloss.Color("81"),
		ErrorColor:      colorFailed,
		MutedColor:      colorMuted,
		TextColor:       colorText,
		MarkColor:       colorNotice,
		SelectionBg:     colorSelection,
		ChipFg:          lipgloss.Color("16"),
		SelectedTitleFg: lipgloss.Color("255"),
	}
}

// RowCtx is the per-row rendering context supplied to a RowRenderer.
type RowCtx struct {
	Width    int
	Selected bool
	Focused  bool
	Marked   bool
	Theme    RowTheme
}

// RowRenderer defines one pluggable session-row design. Adding a new design
// requires implementing this interface (or wrapping a function with
// newRowRenderer) and appending one entry to registeredRowRenderers.
type RowRenderer interface {
	Name() string
	Label() string
	Height(RowCtx) int
	Render(SessionView, RowCtx) []string
}

type rowRendererSpec struct {
	name   string
	label  string
	height func(RowCtx) int
	render func(SessionView, RowCtx) []string
}

func (r rowRendererSpec) Name() string                            { return r.name }
func (r rowRendererSpec) Label() string                           { return r.label }
func (r rowRendererSpec) Height(ctx RowCtx) int                   { return r.height(ctx) }
func (r rowRendererSpec) Render(v SessionView, c RowCtx) []string { return r.render(v, c) }

// registeredRowRenderers is the single source of truth for available session
// row styles and their Ctrl-L cycle order: B -> A -> classic.
var registeredRowRenderers = []RowRenderer{
	rowRendererSpec{
		name:   "b",
		label:  "two-line (B)",
		height: func(RowCtx) int { return 2 },
		render: renderTwoLineRow,
	},
	rowRendererSpec{
		name:   "a",
		label:  "compact chips (A)",
		height: func(RowCtx) int { return 1 },
		render: renderCompactChipsRow,
	},
	rowRendererSpec{
		name:   "classic",
		label:  "classic",
		height: func(RowCtx) int { return 1 },
		render: renderClassicRow,
	},
}

var rowRenderersByName = buildRowRendererIndex(registeredRowRenderers)

func buildRowRendererIndex(renderers []RowRenderer) map[string]RowRenderer {
	index := make(map[string]RowRenderer, len(renderers))
	for _, item := range renderers {
		index[item.Name()] = item
	}
	return index
}

func defaultRowRenderer() RowRenderer {
	return registeredRowRenderers[0]
}

// resolveRowRenderer maps a configured list_style string to a registered
// renderer. Empty means unset (default B, ok=true). An unknown non-empty name
// falls back to default B with ok=false so the dashboard can show a one-time
// notice instead of refusing to start.
func resolveRowRenderer(name string) (RowRenderer, bool) {
	normalized := strings.ToLower(strings.TrimSpace(name))
	if normalized == "" {
		return defaultRowRenderer(), true
	}
	if renderer, ok := rowRenderersByName[normalized]; ok {
		return renderer, true
	}
	return defaultRowRenderer(), false
}

func nextRowRenderer(current string) RowRenderer {
	resolved, _ := resolveRowRenderer(current)
	for index, item := range registeredRowRenderers {
		if item.Name() == resolved.Name() {
			return registeredRowRenderers[(index+1)%len(registeredRowRenderers)]
		}
	}
	return defaultRowRenderer()
}

func (m Model) activeRowRenderer() RowRenderer {
	renderer, _ := resolveRowRenderer(m.settings.ListStyle)
	return renderer
}

func (m Model) sessionView(session control.Session, now time.Time) SessionView {
	resolvedBrief := m.sessionBrief(session)
	title := resolvedBrief.Lead.Text
	if !resolvedBrief.Lead.Proven && !resolvedBrief.Lead.Empty() {
		title = briefApproximateMark + title
	}
	icon, lifecycle := statusLabel(session)
	code, hasExitCode := session.ExitCode()
	failed := (hasExitCode && code != 0) || session.Status == control.StatusStartFailed

	nativeStatus := ""
	if session.Runtime != nil {
		nativeStatus = session.Runtime.NativeStatus
	}
	fields := runner.ParseNativeStatus(session.Backend, nativeStatus)
	attention := attentionFromNativeState(fields.State)
	statusText := fields.State
	if statusText == "" {
		statusText = lifecycle
	}

	return SessionView{
		ID:             session.ID,
		ShortID:        format.ShortID(session.ID),
		Backend:        session.Backend,
		RootBase:       format.OneLine(filepath.Base(session.Root)),
		Title:          title,
		Brief:          resolvedBrief,
		LifecycleIcon:  icon,
		LifecycleLabel: lifecycle,
		Alive:          session.Alive(),
		Failed:         failed,
		Orphaned:       session.Orphaned,
		NativeStatus:   nativeStatus,
		Attention:      attention,
		StatusText:     statusText,
		Model:          fields.Model,
		Effort:         fields.Effort,
		Context:        fields.Context,
		LatestMessage:  format.OneLine(session.LastUserMessage),
		Age:            format.Duration(session.RuntimeDuration(now)),
	}
}

func attentionFromNativeState(state string) RowAttention {
	switch state {
	case "Needs input":
		return AttentionNeedsInput
	case "Ready", "Done":
		return AttentionReady
	case "Working":
		return AttentionWorking
	case "Error":
		return AttentionError
	default:
		return AttentionNone
	}
}

func rowRunnerColor(backend shepherd.Backend, theme RowTheme) color.Color {
	switch backend {
	case shepherd.BackendClaude:
		return theme.ClaudeColor
	case shepherd.BackendCodex:
		return theme.CodexColor
	default:
		return theme.NoAgentColor
	}
}

func rowRunnerChip(backend shepherd.Backend) string {
	switch backend {
	case shepherd.BackendClaude:
		return "CL"
	case shepherd.BackendCodex:
		return "CX"
	default:
		return "AG"
	}
}

func rowStatusGlyph(attention RowAttention, theme RowTheme) (string, color.Color) {
	switch attention {
	case AttentionNeedsInput:
		return "▲", theme.NeedsInputColor
	case AttentionReady:
		return "✓", theme.ReadyColor
	case AttentionWorking:
		return "⠹", theme.WorkingColor
	default:
		return "◌", theme.MutedColor
	}
}

func rowStatusColor(view SessionView, theme RowTheme) color.Color {
	switch view.Attention {
	case AttentionNeedsInput:
		return theme.NeedsInputColor
	case AttentionReady:
		return theme.ReadyColor
	case AttentionWorking:
		return theme.WorkingColor
	case AttentionError:
		return theme.ErrorColor
	default:
		if view.Failed {
			return theme.ErrorColor
		}
		return theme.MutedColor
	}
}

func withSelectionBg(style lipgloss.Style, ctx RowCtx) lipgloss.Style {
	if ctx.Selected {
		return style.Background(ctx.Theme.SelectionBg)
	}
	return style
}

func fillSpaces(count int, ctx RowCtx) string {
	if count <= 0 {
		return ""
	}
	spaces := strings.Repeat(" ", count)
	if ctx.Selected {
		return lipgloss.NewStyle().Background(ctx.Theme.SelectionBg).Render(spaces)
	}
	return spaces
}

// fitRowLine guarantees a rendered row line never exceeds width, pads to exact
// width (preserving selection background across trailing cells), and closes any
// ANSI SGR state with a reset.
func fitRowLine(line string, ctx RowCtx) string {
	if ctx.Width <= 0 {
		return ""
	}
	clipped := truncateANSI(line, ctx.Width)
	if pad := ctx.Width - ansi.StringWidth(clipped); pad > 0 {
		clipped += fillSpaces(pad, ctx)
	}
	if strings.ContainsRune(clipped, '\x1b') {
		clipped = ensureTrailingReset(clipped)
	}
	return clipped
}

// renderTwoLineRow implements Design B: two-line rows with a runner-colored
// left bar, status glyph, bold title + right-aligned age on line 1, and a dim
// metadata/message line on line 2.
func renderTwoLineRow(view SessionView, ctx RowCtx) []string {
	if ctx.Width <= 0 {
		return []string{"", ""}
	}
	runnerColor := rowRunnerColor(view.Backend, ctx.Theme)
	barChar := "▌"
	barColor := runnerColor
	if view.Attention == AttentionNeedsInput {
		barChar = "┃"
		barColor = ctx.Theme.NeedsInputColor
	}
	bar := withSelectionBg(lipgloss.NewStyle().Foreground(barColor), ctx).Render(barChar)

	// Line 1: <bar><glyph> <◆?><title> ... <age>
	glyph, glyphColor := rowStatusGlyph(view.Attention, ctx.Theme)
	space := fillSpaces(1, ctx)
	prefix := bar + withSelectionBg(lipgloss.NewStyle().Foreground(glyphColor), ctx).Render(glyph) + space
	if ctx.Marked {
		prefix += withSelectionBg(lipgloss.NewStyle().Foreground(ctx.Theme.MarkColor), ctx).Render("◆") + space
	}
	prefixWidth := ansi.StringWidth(prefix)

	ageText := view.Age
	ageWidth := ansi.StringWidth(ageText)
	showAge := ageText != "" && ctx.Width-prefixWidth-ageWidth-1 >= 4

	titleAvail := ctx.Width - prefixWidth
	if showAge {
		titleAvail -= ageWidth + 1
	}
	titleAvail = max(0, titleAvail)
	titleText := truncatePlain(view.Title, titleAvail)

	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(runnerColor)
	if ctx.Selected {
		titleStyle = lipgloss.NewStyle().Bold(true).Foreground(ctx.Theme.SelectedTitleFg)
	} else if view.Attention == AttentionNeedsInput {
		titleStyle = lipgloss.NewStyle().Bold(true).Foreground(ctx.Theme.NeedsInputColor)
	}
	titleRendered := withSelectionBg(titleStyle, ctx).Render(titleText)

	var line1 string
	if showAge {
		gap := max(1, ctx.Width-prefixWidth-ansi.StringWidth(titleText)-ageWidth)
		ageRendered := withSelectionBg(lipgloss.NewStyle().Foreground(ctx.Theme.MutedColor), ctx).Render(ageText)
		line1 = prefix + titleRendered + fillSpaces(gap, ctx) + ageRendered
	} else {
		line1 = prefix + titleRendered
	}
	line1 = fitRowLine(line1, ctx)

	// Line 2: <bar>   <status> · <model> · <effort> · <ctx> · "<latest>"
	line2Prefix := bar + fillSpaces(3, ctx)
	detailAvail := max(0, ctx.Width-ansi.StringWidth(line2Prefix))

	dimStyle := withSelectionBg(lipgloss.NewStyle().Foreground(ctx.Theme.MutedColor), ctx)
	sep := dimStyle.Render(" · ")
	parts := make([]string, 0, 5)
	if view.StatusText != "" {
		statusStyle := withSelectionBg(lipgloss.NewStyle().Foreground(rowStatusColor(view, ctx.Theme)), ctx)
		parts = append(parts, statusStyle.Render(view.StatusText))
	}
	for _, field := range []string{view.Model, view.Effort, view.Context} {
		if field != "" {
			parts = append(parts, dimStyle.Render(field))
		}
	}
	if view.LatestMessage != "" {
		parts = append(parts, dimStyle.Render(`"`+view.LatestMessage+`"`))
	}

	detail := ""
	if detailAvail > 0 && len(parts) > 0 {
		joined := strings.Join(parts, sep)
		ellipsis := dimStyle.Render("…")
		detail = ansi.Truncate(joined, detailAvail, ellipsis)
	}
	line2 := fitRowLine(line2Prefix+detail, ctx)
	return []string{line1, line2}
}

// renderCompactChipsRow implements Design A: single-line rows with a solid
// runner-colored chip, title filling the middle, status glyph, and dim age.
func renderCompactChipsRow(view SessionView, ctx RowCtx) []string {
	if ctx.Width <= 0 {
		return []string{""}
	}
	runnerColor := rowRunnerColor(view.Backend, ctx.Theme)

	var gutter string
	switch {
	case ctx.Selected && ctx.Marked:
		gutter = withSelectionBg(lipgloss.NewStyle().Foreground(runnerColor), ctx).Render("▌") +
			withSelectionBg(lipgloss.NewStyle().Foreground(ctx.Theme.MarkColor), ctx).Render("◆")
	case ctx.Selected:
		gutter = withSelectionBg(lipgloss.NewStyle().Foreground(runnerColor), ctx).Render("▌") + fillSpaces(1, ctx)
	case ctx.Marked:
		gutter = lipgloss.NewStyle().Foreground(ctx.Theme.MarkColor).Render("◆") + " "
	default:
		gutter = "  "
	}

	chipStyle := lipgloss.NewStyle().
		Foreground(ctx.Theme.ChipFg).
		Background(runnerColor).
		Bold(true)
	chip := chipStyle.Render("[" + rowRunnerChip(view.Backend) + "]")
	left := gutter + chip + fillSpaces(1, ctx)
	leftWidth := ansi.StringWidth(left)

	glyph, glyphColor := rowStatusGlyph(view.Attention, ctx.Theme)
	glyphRendered := withSelectionBg(lipgloss.NewStyle().Foreground(glyphColor), ctx).Render(glyph)
	ageText := view.Age
	ageWidth := ansi.StringWidth(ageText)

	right := ""
	fullRightWidth := 1 + 1 + 1 + ageWidth // " " + glyph + " " + age
	glyphOnlyWidth := 1 + 1                // " " + glyph
	switch {
	case ageText != "" && ctx.Width-leftWidth-fullRightWidth >= 4:
		ageRendered := withSelectionBg(lipgloss.NewStyle().Foreground(ctx.Theme.MutedColor), ctx).Render(ageText)
		right = fillSpaces(1, ctx) + glyphRendered + fillSpaces(1, ctx) + ageRendered
	case ctx.Width-leftWidth-glyphOnlyWidth >= 4:
		right = fillSpaces(1, ctx) + glyphRendered
	}
	rightWidth := ansi.StringWidth(right)

	titleAvail := max(0, ctx.Width-leftWidth-rightWidth)
	titleText := truncatePlain(view.Title, titleAvail)
	titleStyle := lipgloss.NewStyle().Foreground(ctx.Theme.TextColor)
	if ctx.Selected {
		titleStyle = lipgloss.NewStyle().Bold(true).Foreground(ctx.Theme.SelectedTitleFg)
	} else if view.Attention == AttentionNeedsInput {
		titleStyle = lipgloss.NewStyle().Bold(true).Foreground(ctx.Theme.NeedsInputColor)
	}
	titleRendered := withSelectionBg(titleStyle, ctx).Render(titleText)
	gap := max(0, titleAvail-ansi.StringWidth(titleText))

	return []string{fitRowLine(left+titleRendered+fillSpaces(gap, ctx)+right, ctx)}
}

// renderClassicRow preserves the original Shepherd session row pixel-for-pixel.
func renderClassicRow(view SessionView, ctx RowCtx) []string {
	width := ctx.Width
	icon, status := view.LifecycleIcon, view.LifecycleLabel
	iconStyle := mutedStyle
	if view.Alive {
		iconStyle = liveStyle
	} else if view.Failed {
		iconStyle = failedStyle
	}
	const runnerWidth = 8
	marker := " "
	if ctx.Selected {
		marker = "›"
	}
	// A marked session has to stay identifiable after the cursor leaves it,
	// because completing the move means selecting a different row.
	mark := " "
	markStyle := mutedStyle
	if ctx.Marked {
		mark, markStyle = "◆", noticeStyle
	}
	if width < sessionRowRichMinWidth {
		prefix := marker + " " + markStyle.Render(mark) + " " + iconStyle.Render(icon) + " "
		if width >= sessionRowRunnerMinWidth {
			prefix += padANSI(backendStyle(view.Backend).Render(string(view.Backend)), runnerWidth) + " "
		}
		prefix += padANSI(mutedStyle.Render(truncatePlain(status, 11)), 11) + " "
		taskWidth := max(1, width-ansi.StringWidth(prefix))
		row := prefix + padPlain(renderBrief(view.Brief, taskWidth), taskWidth)
		row = padANSI(truncateANSI(row, width), width)
		if ctx.Selected {
			return []string{selectedStyle.Render(ansi.Strip(row))}
		}
		return []string{row}
	}
	// 35 columns of prefix (marker, icon, runner, short id, state) plus the
	// nine-column runtime suffix. This used to read 42, two short of what the
	// row actually builds, so every row overflowed by two columns and the final
	// truncate clipped the tail of the runtime — a session alive ten hours or
	// more rendered "23h59" instead of "23h59m".
	fixedWidth := 44
	path := ""
	if width >= 96 {
		path = truncatePlain(view.RootBase, rowRootWidth)
		fixedWidth += rowRootWidth + 2
	}
	taskWidth := max(1, width-fixedWidth)
	task := renderBrief(view.Brief, taskWidth)
	row := marker + " " + markStyle.Render(mark) + " " + iconStyle.Render(icon) + " " +
		padANSI(backendStyle(view.Backend).Render(string(view.Backend)), runnerWidth) + " " +
		padPlain(view.ShortID, 7) + " " +
		padANSI(mutedStyle.Render(truncatePlain(status, 11)), 11) + " " +
		padPlain(task, taskWidth)
	if path != "" {
		row += "  " + padANSI(mutedStyle.Render(path), rowRootWidth)
	}
	row += "  " + padANSI(mutedStyle.Render(view.Age), 7)
	row = padANSI(truncateANSI(row, width), width)
	if ctx.Selected {
		return []string{selectedStyle.Render(ansi.Strip(row))}
	}
	return []string{row}
}
