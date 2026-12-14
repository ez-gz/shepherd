package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/ez-gz/shepherd/internal/config"
	"github.com/ez-gz/shepherd/internal/control"
	"github.com/ez-gz/shepherd/internal/shepherd"
	"github.com/ez-gz/shepherd/internal/workstream"
)

func fixedRowTestSessions(now time.Time) (claudeNeedsInput, codexWorking, noAgentLive, claudeReady control.Session) {
	claudeNeedsInput = testDurableSession("018f0000-0000-4000-8000-0000000000d1", "ws-1", shepherd.BackendClaude, "initial claude task", "/tmp/shepherd", now)
	claudeNeedsInput.Record.Title = "Fix OAuth token refresh race"
	claudeNeedsInput.LastUserMessage = "check retry backoff"
	claudeNeedsInput.Runtime.StartedAt = now.Add(-10 * 24 * time.Hour)
	claudeNeedsInput.CreatedAt = claudeNeedsInput.Runtime.StartedAt
	claudeNeedsInput.Runtime.NativeStatus = "Needs input · Opus 5.5 · medium · 10% ctx · 12.4k tok · $0.0410"

	codexWorking = testDurableSession("018f0000-0000-4000-8000-0000000000d2", "ws-1", shepherd.BackendCodex, "initial codex task", "/tmp/shepherd", now)
	codexWorking.Record.Title = "Build row renderers"
	codexWorking.Runtime.StartedAt = now.Add(-2*time.Hour - 15*time.Minute)
	codexWorking.CreatedAt = codexWorking.Runtime.StartedAt
	codexWorking.Runtime.NativeStatus = "Thinking | GPT-6.1 Terra high | Context 23% used | 135K used"

	noAgentLive = testDurableSession("018f0000-0000-4000-8000-0000000000d3", "ws-1", shepherd.BackendNoAgent, "agy neon", "/tmp/shepherd", now)
	noAgentLive.Record.Title = "Neon builder"
	noAgentLive.Runtime.StartedAt = now.Add(-45 * time.Second)
	noAgentLive.CreatedAt = noAgentLive.Runtime.StartedAt

	claudeReady = testDurableSession("018f0000-0000-4000-8000-0000000000d4", "ws-1", shepherd.BackendClaude, "review diff", "/tmp/shepherd", now)
	claudeReady.Record.Title = "Sonnet reviewer"
	claudeReady.Runtime.StartedAt = now.Add(-12 * time.Minute)
	claudeReady.CreatedAt = claudeReady.Runtime.StartedAt
	claudeReady.Runtime.NativeStatus = "Ready · Sonnet · low · 8% ctx"
	return claudeNeedsInput, codexWorking, noAgentLive, claudeReady
}

func TestRowRendererGoldensAtWidths40_64_100(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	claudeNeeds, codexWork, noAgent, claudeReady := fixedRowTestSessions(now)

	model, _ := newTestModel("/tmp/shepherd", shepherd.BackendCodex)
	model.now = func() time.Time { return now }

	views := map[string]SessionView{
		"claude_needs_input": model.sessionView(claudeNeeds, now),
		"codex_working":      model.sessionView(codexWork, now),
		"no_agent_live":      model.sessionView(noAgent, now),
		"claude_ready":       model.sessionView(claudeReady, now),
	}

	goldens := []struct {
		style    string
		sample   string
		width    int
		selected bool
		marked   bool
		want     []string
	}{
		// Design B (two-line rows) at widths 40, 64, 100
		{
			style: "b", sample: "claude_needs_input", width: 40,
			want: []string{
				`┃▲ Fix OAuth token refresh race      10d`,
				`┃   Needs input · Opus 5.5 · medium · 1…`,
			},
		},
		{
			style: "b", sample: "claude_needs_input", width: 64, selected: true,
			want: []string{
				`┃▲ Fix OAuth token refresh race                              10d`,
				`┃   Needs input · Opus 5.5 · medium · 10% ctx · "check retry ba…`,
			},
		},
		{
			style: "b", sample: "claude_needs_input", width: 100,
			want: []string{
				`┃▲ Fix OAuth token refresh race                                                                  10d`,
				`┃   Needs input · Opus 5.5 · medium · 10% ctx · "check retry backoff"                               `,
			},
		},
		{
			style: "b", sample: "codex_working", width: 64, marked: true,
			want: []string{
				`▌⠹ ◆ Build row renderers                                   2h15m`,
				`▌   Working · GPT-6.1 Terra · high · 23% ctx                    `,
			},
		},
		{
			style: "b", sample: "no_agent_live", width: 40,
			want: []string{
				`▌◌ Neon builder                      45s`,
				`▌   live                                `,
			},
		},
		{
			style: "b", sample: "claude_ready", width: 64,
			want: []string{
				`▌✓ Sonnet reviewer                                           12m`,
				`▌   Ready · Sonnet · low · 8% ctx                               `,
			},
		},

		// Design A (compact chips) at widths 40, 64, 100
		{
			style: "a", sample: "claude_needs_input", width: 40,
			want: []string{
				`  [CL] Fix OAuth token refresh ra… ▲ 10d`,
			},
		},
		{
			style: "a", sample: "claude_needs_input", width: 64, selected: true,
			want: []string{
				`▌ [CL] Fix OAuth token refresh race                        ▲ 10d`,
			},
		},
		{
			style: "a", sample: "claude_needs_input", width: 100,
			want: []string{
				`  [CL] Fix OAuth token refresh race                                                            ▲ 10d`,
			},
		},
		{
			style: "a", sample: "codex_working", width: 64, marked: true,
			want: []string{
				`◆ [CX] Build row renderers                               ⠹ 2h15m`,
			},
		},
		{
			style: "a", sample: "no_agent_live", width: 40,
			want: []string{
				`  [AG] Neon builder                ◌ 45s`,
			},
		},
		{
			style: "a", sample: "claude_ready", width: 64,
			want: []string{
				`  [CL] Sonnet reviewer                                     ✓ 12m`,
			},
		},

		// Classic at widths 40, 64, 100 (byte-identical to original layout)
		{
			style: "classic", sample: "claude_needs_input", width: 40,
			want: []string{
				`    ● live        Fix OAuth token refre…`,
			},
		},
		{
			style: "classic", sample: "claude_needs_input", width: 64,
			want: []string{
				`    ● claude   018f00  live        Fix OAuth token ref…  10d    `,
			},
		},
		{
			style: "classic", sample: "claude_needs_input", width: 100,
			want: []string{
				`    ● claude   018f00  live        Fix OAuth token refresh ra… ↳ Needs input…  shepherd      10d    `,
			},
		},
	}

	for _, tc := range goldens {
		renderer, ok := resolveRowRenderer(tc.style)
		if !ok {
			t.Fatalf("unknown renderer %q", tc.style)
		}
		ctx := RowCtx{
			Width:    tc.width,
			Selected: tc.selected,
			Focused:  true,
			Marked:   tc.marked,
			Theme:    defaultRowTheme(),
		}
		got := renderer.Render(views[tc.sample], ctx)
		if len(got) != renderer.Height(ctx) {
			t.Fatalf("%s/%s@%d returned %d lines, want %d", tc.style, tc.sample, tc.width, len(got), renderer.Height(ctx))
		}
		for idx, line := range got {
			if w := ansi.StringWidth(line); w != tc.width {
				t.Errorf("%s/%s@%d line %d width = %d, want %d: %q", tc.style, tc.sample, tc.width, idx, w, tc.width, ansi.Strip(line))
			}
			assertOnlyValidSGR(t, line)
			var trailing sgrState
			trailing.consume(line)
			if prefix := trailing.prefix(); prefix != "" {
				t.Errorf("%s/%s@%d line %d left unclosed SGR state %q: %q", tc.style, tc.sample, tc.width, idx, prefix, line)
			}
			if tc.style != "classic" && strings.ContainsRune(line, '\x1b') && !endsWithSGRReset(line) {
				t.Errorf("%s/%s@%d line %d did not end with SGR reset: %q", tc.style, tc.sample, tc.width, idx, line)
			}
		}
		for idx, wantLine := range tc.want {
			if plain := ansi.Strip(got[idx]); plain != wantLine {
				t.Errorf("%s/%s@%d line %d:\ngot:  %q\nwant: %q", tc.style, tc.sample, tc.width, idx, plain, wantLine)
			}
		}
	}
}

func TestRowRenderersPreservePaletteAndMark(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	claudeNeeds, codexWork, noAgent, claudeReady := fixedRowTestSessions(now)
	model, _ := newTestModel("/tmp/shepherd", shepherd.BackendCodex)
	model.now = func() time.Time { return now }

	// B: amber 214 for Needs input, 114 for Ready, 81 for Working, 105 for no-agent, 173/79 for Claude/Codex.
	b, _ := resolveRowRenderer("b")
	needsLines := b.Render(model.sessionView(claudeNeeds, now), RowCtx{Width: 80, Theme: defaultRowTheme()})
	if !strings.Contains(needsLines[0], "38;5;214") || !strings.Contains(needsLines[1], "38;5;214") {
		t.Fatalf("design B Needs input missing amber 214 SGR:\n%q\n%q", needsLines[0], needsLines[1])
	}
	readyLines := b.Render(model.sessionView(claudeReady, now), RowCtx{Width: 80, Theme: defaultRowTheme()})
	if !strings.Contains(readyLines[0], "38;5;173") || !strings.Contains(readyLines[0], "38;5;114") {
		t.Fatalf("design B Claude Ready missing 173/114 SGR:\n%q", readyLines[0])
	}
	workLines := b.Render(model.sessionView(codexWork, now), RowCtx{Width: 80, Marked: true, Theme: defaultRowTheme()})
	if !strings.Contains(workLines[0], "38;5;79") || !strings.Contains(workLines[0], "38;5;81") || !strings.Contains(ansi.Strip(workLines[0]), "◆") {
		t.Fatalf("design B Codex Working missing 79/81/◆:\n%q", workLines[0])
	}
	noAgentLines := b.Render(model.sessionView(noAgent, now), RowCtx{Width: 80, Theme: defaultRowTheme()})
	if !strings.Contains(noAgentLines[0], "38;5;105") {
		t.Fatalf("design B no-agent missing color 105:\n%q", noAgentLines[0])
	}

	// A: solid runner bg chip (48;5;173, 48;5;79, 48;5;105) + marked ◆ even when selected.
	a, _ := resolveRowRenderer("a")
	aClaude := a.Render(model.sessionView(claudeNeeds, now), RowCtx{Width: 64, Selected: true, Marked: true, Theme: defaultRowTheme()})
	if !strings.Contains(aClaude[0], "48;5;173") || !strings.Contains(ansi.Strip(aClaude[0]), "◆") || !strings.Contains(ansi.Strip(aClaude[0]), "[CL]") {
		t.Fatalf("design A selected+marked Claude chip unexpected:\n%q", aClaude[0])
	}
	aCodex := a.Render(model.sessionView(codexWork, now), RowCtx{Width: 64, Theme: defaultRowTheme()})
	if !strings.Contains(aCodex[0], "48;5;79") || !strings.Contains(ansi.Strip(aCodex[0]), "[CX]") {
		t.Fatalf("design A Codex chip unexpected:\n%q", aCodex[0])
	}
	aNoAgent := a.Render(model.sessionView(noAgent, now), RowCtx{Width: 64, Theme: defaultRowTheme()})
	if !strings.Contains(aNoAgent[0], "48;5;105") || !strings.Contains(ansi.Strip(aNoAgent[0]), "[AG]") {
		t.Fatalf("design A no-agent chip unexpected:\n%q", aNoAgent[0])
	}
}

func TestDesignBCodexRealNativeStatusAndUnparseableFallback(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	model, _ := newTestModel("/tmp/shepherd", shepherd.BackendCodex)
	model.now = func() time.Time { return now }
	b, _ := resolveRowRenderer("b")

	// Real Codex Ready native_status renders ✓ glyph and parsed fields (never raw pipe string).
	codexReady := testDurableSession("018f0000-0000-4000-8000-0000000000e1", "ws-1", shepherd.BackendCodex, "review", "/tmp/shepherd", now)
	codexReady.Record.Title = "Codex review"
	codexReady.LastUserMessage = "check diff"
	codexReady.Runtime.NativeStatus = "Ready | GPT-6.1 Terra xhigh | Context 50% used | 374K used"
	readyLines := b.Render(model.sessionView(codexReady, now), RowCtx{Width: 100, Theme: defaultRowTheme()})
	if !strings.Contains(ansi.Strip(readyLines[0]), "✓") || !strings.Contains(readyLines[0], "38;5;114") {
		t.Fatalf("codex Ready line 1 missing green ✓ glyph:\n%q", readyLines[0])
	}
	if got, want := strings.TrimRight(ansi.Strip(readyLines[1]), " "), `▌   Ready · GPT-6.1 Terra · xhigh · 50% ctx · "check diff"`; got != want {
		t.Fatalf("codex Ready line 2:\ngot:  %q\nwant: %q", got, want)
	}

	// When nothing parses, line 2 must not dump the raw native string: show only lifecycle and message.
	for _, tc := range []struct {
		name    string
		backend shepherd.Backend
		raw     string
	}{
		{name: "codex raw title", backend: shepherd.BackendCodex, raw: "unrecognized raw codex title"},
		{name: "codex bogus pipes", backend: shepherd.BackendCodex, raw: "foo | bar | baz"},
		{name: "claude raw status", backend: shepherd.BackendClaude, raw: "unrecognized raw claude status"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session := testDurableSession("018f0000-0000-4000-8000-0000000000e2", "ws-1", tc.backend, "task", "/tmp/shepherd", now)
			session.Record.Title = "Fallback session"
			session.LastUserMessage = "keep going"
			session.Runtime.NativeStatus = tc.raw
			lines := b.Render(model.sessionView(session, now), RowCtx{Width: 100, Theme: defaultRowTheme()})
			if !strings.Contains(ansi.Strip(lines[0]), "◌") {
				t.Fatalf("unparseable status line 1 missing dim ◌ glyph: %q", ansi.Strip(lines[0]))
			}
			line2 := strings.TrimRight(ansi.Strip(lines[1]), " ")
			if want := `▌   live · "keep going"`; line2 != want {
				t.Fatalf("unparseable status line 2:\ngot:  %q\nwant: %q", line2, want)
			}
		})
	}
}

func TestCtrlLCyclesListStyleAndPersistsWithoutBreakingOnSaveError(t *testing.T) {
	dir := t.TempDir()
	store := config.Store{Path: filepath.Join(dir, "config.json")}
	controller := &fakeController{snapshot: control.Snapshot{StatePath: filepath.Join(dir, "state.json")}}
	model := New(controller, dir, shepherd.BackendCodex, store, config.Default())
	model.width, model.height = 120, 24

	// Default is B.
	if got := model.activeRowRenderer().Name(); got != "b" {
		t.Fatalf("default active renderer = %q, want %q", got, "b")
	}

	// Typing uppercase 'L' still goes into the reply-first composer, and Ctrl-L
	// cycles the list style without disturbing the draft.
	updatedDraft, _ := model.Update(tea.KeyPressMsg(tea.Key{Code: 'L', Text: "L"}))
	model = updatedDraft.(Model)
	if model.inputValue() != "L" || model.activeRowRenderer().Name() != "b" {
		t.Fatalf("typing L got input=%q style=%q, want input=\"L\" style=\"b\"", model.inputValue(), model.activeRowRenderer().Name())
	}
	model.clearInput()
	model.replyTarget = ""

	// Cycle order: b -> a -> classic -> b.
	for _, want := range []string{"a", "classic", "b"} {
		updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: 'l', Mod: tea.ModCtrl}))
		model = updated.(Model)
		if got := model.activeRowRenderer().Name(); got != want {
			t.Fatalf("after Ctrl-L active renderer = %q, want %q", got, want)
		}
		if !strings.Contains(model.notice, "Ctrl-L") {
			t.Fatalf("cycle notice = %q, want Ctrl-L hint", model.notice)
		}
		if cmd == nil {
			t.Fatal("Ctrl-L did not return a persistence command")
		}
		msg := cmd()
		updated, _ = model.Update(msg)
		model = updated.(Model)
		loaded, err := store.Load()
		if err != nil {
			t.Fatalf("Load() after Ctrl-L -> %s failed: %v", want, err)
		}
		if loaded.ListStyle != want {
			t.Fatalf("persisted list_style = %q, want %q", loaded.ListStyle, want)
		}
	}

	// Save failure keeps in-memory choice and surfaces a notice.
	if err := os.WriteFile(store.Path, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	updated, cmd := model.Update(tea.KeyPressMsg(tea.Key{Code: 'l', Mod: tea.ModCtrl}))
	model = updated.(Model)
	if model.activeRowRenderer().Name() != "a" {
		t.Fatalf("in-memory style = %q, want %q", model.activeRowRenderer().Name(), "a")
	}
	updated, _ = model.Update(cmd())
	model = updated.(Model)
	if model.activeRowRenderer().Name() != "a" {
		t.Fatalf("save failure reverted in-memory style to %q", model.activeRowRenderer().Name())
	}
	if !strings.Contains(model.notice, "not saved") {
		t.Fatalf("save failure notice = %q, want not-saved hint", model.notice)
	}
}

func TestUnknownListStyleFallsBackToDefaultBWithOneTimeNotice(t *testing.T) {
	settings := config.Default()
	settings.ListStyle = "future-design-c"
	controller := &fakeController{}
	model := New(controller, "/tmp", shepherd.BackendCodex, config.Store{}, settings)
	if got := model.activeRowRenderer().Name(); got != "b" {
		t.Fatalf("unknown list_style resolved to %q, want %q", got, "b")
	}
	if !strings.Contains(model.notice, "future-design-c") || !strings.Contains(model.notice, "two-line (B)") {
		t.Fatalf("startup fallback notice = %q", model.notice)
	}

	// Reloading settings with an unknown list_style also warns once and falls back.
	model.notice = ""
	updated, _ := model.Update(settingsMsg{settings: settings})
	model = updated.(Model)
	if !strings.Contains(model.notice, "future-design-c") {
		t.Fatalf("reload fallback notice = %q", model.notice)
	}
}

func TestTwoLineRowsClickSecondLineScrollPastBottomAndCollapseGroup(t *testing.T) {
	model, _ := newTestModel("/tmp", shepherd.BackendCodex)
	model.width, model.height = 120, 14 // split layout, list height = 8 lines
	now := time.Now()
	wsA := testWorkstream("ws-a", "Alpha", []string{"/tmp"}, now)
	wsB := testWorkstream("ws-b", "Beta", []string{"/tmp"}, now)
	sessions := []control.Session{
		testDurableSession("sess-a1", wsA.ID, shepherd.BackendClaude, "a1", "/tmp", now),
		testDurableSession("sess-a2", wsA.ID, shepherd.BackendCodex, "a2", "/tmp", now),
		testDurableSession("sess-a3", wsA.ID, shepherd.BackendNoAgent, "a3", "/tmp", now),
		testDurableSession("sess-b1", wsB.ID, shepherd.BackendClaude, "b1", "/tmp", now),
		testDurableSession("sess-b2", wsB.ID, shepherd.BackendCodex, "b2", "/tmp", now),
	}
	model.setSnapshot(control.Snapshot{Workstreams: []workstream.Workstream{wsA, wsB}, Sessions: sessions})
	model.selected = workstreamRowKey(wsA.ID)
	model.restoreSelection()
	// Confirm we are running on default 2-line renderer B.
	if model.activeRowRenderer().Name() != "b" {
		t.Fatalf("renderer = %q, want b", model.activeRowRenderer().Name())
	}

	// Layout at scrollTop=0:
	// y+0: wsA header (1 line)
	// y+1, y+2: sess-a1 (2 lines)
	// y+3, y+4: sess-a2 (2 lines)
	// Clicking LINE 2 of sess-a1 (y = dashboardListTop + 2) must select sess-a1.
	updated, _ := model.Update(tea.MouseClickMsg(tea.Mouse{X: 10, Y: dashboardListTop + 2, Button: tea.MouseLeft}))
	model = updated.(Model)
	if model.selected != "session:sess-a1" {
		t.Fatalf("clicking line 2 of sess-a1 selected %q, want session:sess-a1", model.selected)
	}

	// Clicking line 2 of sess-a2 (y = dashboardListTop + 4) must select sess-a2.
	updated, _ = model.Update(tea.MouseClickMsg(tea.Mouse{X: 10, Y: dashboardListTop + 4, Button: tea.MouseLeft}))
	model = updated.(Model)
	if model.selected != "session:sess-a2" {
		t.Fatalf("clicking line 2 of sess-a2 selected %q, want session:sess-a2", model.selected)
	}

	// Scroll selection past viewport bottom using Down keys all the way to sess-b2.
	rows := model.rows()
	for model.selected != "session:sess-b2" {
		before := model.cursor
		updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
		model = updated.(Model)
		if model.cursor == before {
			t.Fatalf("cursor stuck at %d before reaching sess-b2", model.cursor)
		}
	}
	list := model.dashboardLayout().list
	geom := model.listGeometry(rows, list.width, list.height)
	span := geom.spans[model.cursor]
	if span.top < geom.scrollTop || span.top+span.height > geom.scrollTop+list.height {
		t.Fatalf("selected 2-line row [%d,%d) is outside viewport [%d,%d)",
			span.top, span.top+span.height, geom.scrollTop, geom.scrollTop+list.height)
	}
	// Clicking line 2 of sess-b2 at its scrolled screen position must still resolve to sess-b2.
	line2Y := list.y + (span.top - geom.scrollTop) + 1
	idx, row, ok := model.listRowAt(10, line2Y)
	if !ok || idx != model.cursor || row.key != "session:sess-b2" {
		t.Fatalf("scrolled line-2 hit = (%d, %q, %v), want (%d, session:sess-b2, true)", idx, row.key, ok, model.cursor)
	}

	// PgUp with 2-line rows moves by visual line budget, not listHeight()-1 rows.
	beforePgUp := model.cursor
	updated, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyPgUp}))
	model = updated.(Model)
	if model.cursor >= beforePgUp || beforePgUp-model.cursor >= list.height-1 {
		t.Fatalf("2-line PgUp moved from %d to %d (listHeight=%d), expected fewer than %d rows",
			beforePgUp, model.cursor, list.height, list.height-1)
	}

	// Collapse Alpha: rows become [wsA (1), wsB (1), sess-b1 (2), sess-b2 (2), Ungrouped (1)].
	model.selected = workstreamRowKey(wsA.ID)
	model.restoreSelection()
	updated, _ = model.Update(tea.MouseClickMsg(tea.Mouse{X: 2, Y: dashboardListTop, Button: tea.MouseLeft}))
	model = updated.(Model)
	if !model.collapsed[workstreamRowKey(wsA.ID)] {
		t.Fatal("Alpha did not collapse")
	}
	// With Alpha collapsed: y+0=wsA, y+1=wsB, y+2..y+3=sess-b1. Click line 2 of sess-b1 (y+3).
	updated, _ = model.Update(tea.MouseClickMsg(tea.Mouse{X: 10, Y: dashboardListTop + 3, Button: tea.MouseLeft}))
	model = updated.(Model)
	if model.selected != "session:sess-b1" {
		t.Fatalf("after collapsing Alpha, clicking line 2 of sess-b1 selected %q", model.selected)
	}

	// View fits cleanly in both split and stacked widths for all three renderers.
	for _, style := range []string{"b", "a", "classic"} {
		model.settings.ListStyle = style
		model.syncListScroll()
		for _, dims := range [][2]int{{120, 24}, {80, 24}} {
			model.width, model.height = dims[0], dims[1]
			assertViewFits(t, model.View().Content, dims[0], dims[1])
		}
	}
}

func TestListGeometryPinsSelectedRowTopWhenViewportShorterThanRow(t *testing.T) {
	rows := []listRow{
		{key: "workstream:ws", kind: rowWorkstream, workstreamID: "ws"},
		{key: "session:s1", kind: rowSession, workstreamID: "ws", sessionID: "s1"},
	}
	b, _ := resolveRowRenderer("b")
	geom := buildListGeometry(rows, 60, 1, b, 1, 0)
	if geom.scrollTop != 1 {
		t.Fatalf("scrollTop = %d, want 1 (pinned to selected 2-line row top)", geom.scrollTop)
	}
	rowIdx, ok := geom.rowAtY(0)
	if !ok || rowIdx != 1 {
		t.Fatalf("rowAtY(0) = (%d, %v), want (1, true)", rowIdx, ok)
	}
}
