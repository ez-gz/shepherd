package ui

// listItemSpan is one logical list row's vertical extent inside the virtual
// line buffer. Headers occupy 1 line; sessions occupy renderer.Height(ctx).
type listItemSpan struct {
	rowIndex int
	top      int // inclusive virtual line offset from start of list
	height   int // >= 1
}

// listGeometry is the single height-aware line-offset model shared by list
// rendering, scroll clamping, keep-visible, PgUp/PgDown, and mouse hit-testing
// so the visible rows and pointer coordinates can never drift.
type listGeometry struct {
	rows       []listRow
	spans      []listItemSpan
	totalLines int
	viewportH  int
	scrollTop  int
}

func buildListGeometry(rows []listRow, width, viewportH int, renderer RowRenderer, cursor, prevScroll int) listGeometry {
	viewportH = max(0, viewportH)
	if len(rows) == 0 {
		return listGeometry{viewportH: viewportH}
	}
	if renderer == nil {
		renderer = defaultRowRenderer()
	}
	spans := make([]listItemSpan, len(rows))
	offset := 0
	for index, row := range rows {
		rowHeight := 1
		if row.kind == rowSession || row.kind == rowOrphan {
			rowHeight = max(1, renderer.Height(RowCtx{Width: width}))
		}
		spans[index] = listItemSpan{
			rowIndex: index,
			top:      offset,
			height:   rowHeight,
		}
		offset += rowHeight
	}

	scroll := max(0, prevScroll)
	if cursor >= 0 && cursor < len(spans) && viewportH > 0 {
		selected := spans[cursor]
		if selected.height >= viewportH {
			// If a row is taller than the viewport, pin its top line so the
			// title stays visible.
			scroll = selected.top
		} else {
			if selected.top < scroll {
				scroll = selected.top
			}
			if selected.top+selected.height > scroll+viewportH {
				scroll = selected.top + selected.height - viewportH
			}
		}
	}
	maxScroll := max(0, offset-viewportH)
	scroll = min(max(0, scroll), maxScroll)

	return listGeometry{
		rows:       rows,
		spans:      spans,
		totalLines: offset,
		viewportH:  viewportH,
		scrollTop:  scroll,
	}
}

// rowAtY maps a viewport-relative Y coordinate (0 <= relY < viewportH) to the
// logical row index rendered on that terminal line.
func (g listGeometry) rowAtY(relY int) (int, bool) {
	if relY < 0 || relY >= g.viewportH {
		return 0, false
	}
	virtualLine := g.scrollTop + relY
	if virtualLine < 0 || virtualLine >= g.totalLines {
		return 0, false
	}
	// Binary search g.spans by top offset.
	lo, hi := 0, len(g.spans)-1
	for lo <= hi {
		mid := (lo + hi) / 2
		span := g.spans[mid]
		if virtualLine < span.top {
			hi = mid - 1
		} else if virtualLine >= span.top+span.height {
			lo = mid + 1
		} else {
			return span.rowIndex, true
		}
	}
	return 0, false
}

// pageTarget returns the row index one visual page (viewportH - 1 lines, at
// least one row) above (direction < 0) or below (direction > 0) cursor.
func (g listGeometry) pageTarget(cursor, direction int) int {
	if len(g.spans) == 0 || direction == 0 {
		return 0
	}
	cursor = min(max(0, cursor), len(g.spans)-1)
	step := 1
	if direction < 0 {
		step = -1
	}
	budget := max(1, g.viewportH-1)
	used := 0
	target := cursor
	for next := cursor + step; next >= 0 && next < len(g.spans); next += step {
		h := g.spans[next].height
		if target != cursor && used+h > budget {
			break
		}
		used += h
		target = next
		if used >= budget {
			break
		}
	}
	return target
}

func (m Model) listGeometry(rows []listRow, width, height int) listGeometry {
	return buildListGeometry(rows, width, height, m.activeRowRenderer(), m.cursor, m.listScroll)
}

func (m *Model) syncListScroll() {
	layout := m.dashboardLayout()
	rows := m.rows()
	m.listScroll = m.listGeometry(rows, layout.list.width, layout.list.height).scrollTop
}
