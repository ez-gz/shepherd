package ui

import tea "charm.land/bubbletea/v2"

const (
	// The dashboard body starts below the one-line header and rule. Keeping the
	// coordinate here makes rendering and mouse hit-testing share one geometry
	// instead of growing parallel magic numbers.
	dashboardListTop = 2

	// Header, top rule, composer rule, and footer line occupy four rows outside
	// the composer input and dashboard body.
	dashboardChromeHeight = 4

	// Below this width a side-by-side split leaves both panes too cramped to
	// read, so the dashboard falls back to the stacked layout.
	splitLayoutMinWidth = 100

	// Minimum pane widths in side-by-side mode so resize cannot crush either
	// pane into an unreadable sliver.
	splitMinListWidth   = 24
	splitMinDetailWidth = 24
	splitDividerWidth   = 1

	stackedResizeStep     = 1
	stackedResizeFastStep = 3
	splitResizeStep       = 2
	splitResizeFastStep   = 6
)

type paneRect struct {
	x      int
	y      int
	width  int
	height int
}

func (r paneRect) contains(x, y int) bool {
	return r.width > 0 && r.height > 0 &&
		x >= r.x && x < r.x+r.width &&
		y >= r.y && y < r.y+r.height
}

// dashboardLayout is the single source of truth for dashboard pane geometry.
// Both rendering and mouse hit-testing read from it so coordinates cannot drift.
type dashboardLayout struct {
	split   bool
	list    paneRect
	detail  paneRect
	divider int
}

func (m Model) isSplitLayout() bool {
	return m.width >= splitLayoutMinWidth
}

func (m Model) dashboardLayout() dashboardLayout {
	if m.isSplitLayout() {
		bodyHeight := max(2, m.dashboardAvailableHeight())
		listWidth := m.splitListWidth()
		detailWidth := max(0, m.width-listWidth-splitDividerWidth)
		return dashboardLayout{
			split:   true,
			list:    paneRect{x: 0, y: dashboardListTop, width: listWidth, height: bodyHeight},
			detail:  paneRect{x: listWidth + splitDividerWidth, y: dashboardListTop, width: detailWidth, height: bodyHeight},
			divider: listWidth,
		}
	}

	detailH := m.stackedDetailHeight()
	listH := max(2, m.dashboardAvailableHeight()-detailH)
	width := max(0, m.width)
	return dashboardLayout{
		split:   false,
		list:    paneRect{x: 0, y: dashboardListTop, width: width, height: listH},
		detail:  paneRect{x: 0, y: dashboardListTop + listH, width: width, height: detailH},
		divider: -1,
	}
}

// handleResizeKey is a small, explicit layout mode rather than a collection of
// printable-key overrides. Ctrl-G enters it on the dashboard; arrows move the
// active divider until Ctrl-G, Enter, or Esc closes the mode.
func (m Model) handleResizeKey(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	stroke := key.String()
	switch stroke {
	case "ctrl+g", "enter", "esc":
		m.resizeMode = false
		m.notice = "resize mode closed"
		return m, nil
	case "r":
		m.detailAdjust = 0
		m.splitAdjust = 0
		return m, nil
	}

	if m.isSplitLayout() {
		switch stroke {
		case "left":
			m.resizeSplit(-splitResizeStep)
			return m, nil
		case "right":
			m.resizeSplit(splitResizeStep)
			return m, nil
		case "shift+left", "pgup":
			m.resizeSplit(-splitResizeFastStep)
			return m, nil
		case "shift+right", "pgdown":
			m.resizeSplit(splitResizeFastStep)
			return m, nil
		}
	} else {
		switch stroke {
		case "up":
			m.resizeLowerPane(stackedResizeStep)
			return m, nil
		case "down":
			m.resizeLowerPane(-stackedResizeStep)
			return m, nil
		case "pgup":
			m.resizeLowerPane(stackedResizeFastStep)
			return m, nil
		case "pgdown":
			m.resizeLowerPane(-stackedResizeFastStep)
			return m, nil
		}
	}

	// A non-layout key closes the mode and then keeps its normal meaning, so a
	// stray prefix never traps composer input or an organize chord.
	m.resizeMode = false
	return m.handleKey(key)
}

func (m Model) resizeHeaderLabel() string {
	if m.isSplitLayout() {
		return "RESIZE ←/→"
	}
	return "RESIZE ↑/↓"
}

func (m Model) resizeFooterHint() string {
	if m.isSplitLayout() {
		return "RESIZE · ← wider preview · → wider list · Shift-←/→ faster · r reset · Ctrl-G/Esc done"
	}
	return "RESIZE · ↑ bigger preview · ↓ more sessions · PgUp/PgDn faster · r reset · Ctrl-G/Esc done"
}

func (m *Model) resizeSplit(delta int) {
	if !m.isSplitLayout() {
		return
	}
	target := min(m.splitMaximumListWidth(), max(m.splitMinimumListWidth(), m.splitListWidth()+delta))
	m.splitAdjust = target - m.defaultSplitListWidth()
}

func (m *Model) resizeLowerPane(delta int) {
	target := min(m.dashboardMaximumDetailHeight(), max(0, m.stackedDetailHeight()+delta))
	m.detailAdjust = target - m.defaultDetailHeight()
}

func (m Model) defaultSplitListWidth() int {
	return max(1, (m.width-splitDividerWidth)/2)
}

func (m Model) splitMinimumListWidth() int {
	return min(splitMinListWidth, m.defaultSplitListWidth())
}

func (m Model) splitMaximumListWidth() int {
	return max(m.splitMinimumListWidth(), m.width-splitDividerWidth-splitMinDetailWidth)
}

func (m Model) splitListWidth() int {
	return min(m.splitMaximumListWidth(), max(m.splitMinimumListWidth(), m.defaultSplitListWidth()+m.splitAdjust))
}

func (m Model) defaultListHeight() int {
	effectiveHeight := m.height - (m.composerHeight() - 1)
	if effectiveHeight < 18 {
		return max(2, effectiveHeight-9)
	}
	return max(5, min(14, (effectiveHeight-8)/2))
}

func (m Model) dashboardAvailableHeight() int {
	return max(0, m.height-m.composerHeight()-dashboardChromeHeight)
}

func (m Model) dashboardMaximumDetailHeight() int {
	return max(0, m.dashboardAvailableHeight()-2)
}

func (m Model) defaultDetailHeight() int {
	available := m.dashboardAvailableHeight()
	base := max(0, available-m.defaultListHeight())
	return min(m.dashboardMaximumDetailHeight(), base)
}

func (m Model) stackedDetailHeight() int {
	return min(m.dashboardMaximumDetailHeight(), max(0, m.defaultDetailHeight()+m.detailAdjust))
}

func (m Model) listHeight() int {
	return m.dashboardLayout().list.height
}

func (m Model) listWidth() int {
	return m.dashboardLayout().list.width
}

func (m Model) detailHeight() int {
	return m.dashboardLayout().detail.height
}

func (m Model) detailWidth() int {
	return m.dashboardLayout().detail.width
}

func (m Model) listViewportStart(rows []listRow) int {
	height := m.dashboardLayout().list.height
	start := 0
	if m.cursor >= height {
		start = m.cursor - height + 1
	}
	if start+height > len(rows) {
		start = max(0, len(rows)-height)
	}
	return start
}
