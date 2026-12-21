package server

import (
	"strconv"
	"strings"
	"testing"

	"github.com/rivo/uniseg"

	"github.com/demongiggle/qmm/internal/protocol"
)

func newHelpClient() *clientConn {
	return &clientConn{
		notify: make(chan struct{}, 1),
		done:   make(chan struct{}),
	}
}

func newHelpServer(cols, rows int) (*Server, *clientConn) {
	c := newHelpClient()
	s := &Server{
		sess:    newTestSession(),
		cols:    cols,
		rows:    rows,
		clients: map[*clientConn]struct{}{c: {}},
	}
	return s, c
}

func TestPrefixQuestionOpensStyledHelp(t *testing.T) {
	if !isExactBinding("?") {
		t.Fatal("prefix ? is not registered")
	}
	s, c := newHelpServer(120, 24)
	fireBinding(s, c, "?")
	if c.menu != menuHelp {
		t.Fatal("prefix ? did not open help")
	}
	if c.frame == nil {
		t.Fatal("help binding did not render a frame")
	}
	f := *c.frame
	text := frameText(f)
	for _, want := range []string{
		"QMM HELP", "PREFIX: Ctrl-a",
		"PANES", "WINDOWS", "LAYOUT", "SESSION", "COPY MODE", "MOUSE",
		"Esc/q close", "C-a S", "C-a L",
		"C-a Shift+←/→", "C-a Ctrl+←/→/↑/↓", "C-a Ctrl+a",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("help frame missing %q:\n%s", want, text)
		}
	}
	for _, sec := range helpSections {
		for _, item := range sec.Items {
			for _, want := range []string{item.Key, item.Desc} {
				if !strings.Contains(text, want) {
					t.Errorf("help frame missing full row %q:\n%s", want, text)
				}
			}
		}
	}
	if strings.Contains(text, "…") {
		t.Errorf("help frame truncated a row:\n%s", text)
	}
	if strings.Contains(text, "Shift+s") {
		t.Errorf("help frame uses expanded sessions key:\n%s", text)
	}
	if f.CursorVisible {
		t.Error("help overlay should hide the pane cursor")
	}
	if len(f.Panes) != 0 || len(f.Splitters) != 0 {
		t.Error("help overlay should hide pane hit targets")
	}

	keyHighlighted, headerHighlighted := false, false
	for _, cell := range f.Cells {
		if cell.FG == colHelpKeyFG && cell.BG == colHelpKeyBG && cell.Style&protocol.StyleBold != 0 {
			keyHighlighted = true
		}
		if cell.FG == colHelpHeader && cell.Style&protocol.StyleBold != 0 {
			headerHighlighted = true
		}
	}
	if !keyHighlighted || !headerHighlighted {
		t.Errorf("missing help highlights: key=%v header=%v", keyHighlighted, headerHighlighted)
	}
}

func TestHelpOverlayIsPerClient(t *testing.T) {
	s, c1 := newHelpServer(80, 24)
	c2 := newHelpClient()
	s.clients[c2] = struct{}{}

	c1.setMenu(menuHelp)
	c1.forceFull = true
	s.broadcast()

	if c1.frame == nil || c2.frame == nil {
		t.Fatal("broadcast did not render both client frames")
	}
	if !strings.Contains(frameText(*c1.frame), "QMM HELP") {
		t.Error("requesting client is missing the help overlay")
	}
	if strings.Contains(frameText(*c2.frame), "QMM HELP") {
		t.Error("help overlay leaked to another attached client")
	}
}

func TestHelpInputScrollsAndDismisses(t *testing.T) {
	s, c := newHelpServer(40, 10)
	page, maxTop := helpScrollMetrics(s.cols, s.rows)
	if maxTop == 0 {
		t.Fatal("expected a scrollable help menu at 40x10")
	}
	c.setMenu(menuHelp)
	c.forceFull = true
	s.broadcast()

	s.handleHelpInput(c, []byte("\x1b[B"))
	if c.menu != menuHelp || c.helpTop != 1 {
		t.Fatalf("down arrow = open:%v top:%d, want open:true top:1", c.menu == menuHelp, c.helpTop)
	}
	s.handleHelpInput(c, []byte("\x1bOB")) // SS3 down-arrow encoding
	if c.menu != menuHelp || c.helpTop != 2 {
		t.Fatalf("SS3 down arrow = open:%v top:%d, want open:true top:2", c.menu == menuHelp, c.helpTop)
	}
	s.handleHelpInput(c, []byte("\x1b[6~"))
	if want := min(2+page, maxTop); c.helpTop != want {
		t.Fatalf("page down top = %d, want %d", c.helpTop, want)
	}
	s.handleHelpInput(c, []byte("G"))
	if c.helpTop != maxTop {
		t.Fatalf("End top = %d, want %d", c.helpTop, maxTop)
	}
	s.handleHelpInput(c, []byte("q"))
	if c.menu == menuHelp {
		t.Fatal("q did not close help")
	}
}

func TestHelpOverlayClampsScrollOnSmallTerminal(t *testing.T) {
	comp := &clientView{menuView: menuView{menu: menuHelp, helpTop: 999}}
	f := comp.compose(newTestSession(), 40, 10, true)
	_, want := helpScrollMetrics(40, 10)
	if comp.helpTop != want {
		t.Fatalf("helpTop = %d, want clamped to %d", comp.helpTop, want)
	}
	text := frameText(f)
	if !strings.Contains(text, "q/Esc close") || !strings.Contains(text, "↑/↓") {
		t.Fatalf("small help frame missing scroll hints:\n%s", text)
	}
}

func TestOverlayMenusRespectExplicitDimensions(t *testing.T) {
	helpWidth, helpHeight := helpMenuDimensions()
	if helpWidth <= compactMenuWidth || helpHeight <= compactMenuHeight {
		t.Fatalf("help dimensions = %dx%d, want larger than compact %dx%d",
			helpWidth, helpHeight, compactMenuWidth, compactMenuHeight)
	}
	if helpWidth >= 120-2 || helpHeight >= 40-3 {
		t.Fatalf("help dimensions = %dx%d, want centered margins at 120x40", helpWidth, helpHeight)
	}

	sess := newTestSession()
	menus := []struct {
		kind   overlayKind
		title  string
		width  int
		height int
	}{
		{menuHelp, "QMM HELP", helpWidth, helpHeight},
		{menuSettings, "QMM SETTINGS", compactMenuWidth, compactMenuHeight},
		{menuSessions, "QMM SESSIONS", compactMenuWidth, compactMenuHeight},
		{menuLayouts, "QMM LAYOUTS", compactMenuWidth, compactMenuHeight},
	}
	for _, size := range []struct{ cols, rows int }{{40, 10}, {80, 24}, {120, 40}} {
		for _, menu := range menus {
			x0, y0, x1, y1 := helpBox(size.cols, size.rows, menu.width, menu.height)
			wantWidth := min(size.cols-2, menu.width)
			if wantWidth < 10 {
				wantWidth = size.cols
			}
			wantHeight := min(size.rows-3, menu.height)
			if wantHeight < 3 {
				wantHeight = max(size.rows-1, 1)
			}
			if got := x1 - x0 + 1; got != wantWidth {
				t.Errorf("%s width at %dx%d = %d, want %d", menu.title, size.cols, size.rows, got, wantWidth)
			}
			if got := y1 - y0 + 1; got != wantHeight {
				t.Errorf("%s height at %dx%d = %d, want %d", menu.title, size.cols, size.rows, got, wantHeight)
			}
			if y1 >= size.rows-statusRows {
				t.Errorf("%s box at %dx%d overlaps the status row", menu.title, size.cols, size.rows)
			}
			f := (&clientView{menuView: menuView{menu: menu.kind}}).compose(sess, size.cols, size.rows, true)
			if got := cellAt(f, x0, y0).Ch; got != '╭' {
				t.Errorf("%s top-left border at %dx%d = %q, want %q", menu.title, size.cols, size.rows, got, '╭')
			}
			if got := cellAt(f, x1, y1).Ch; got != '╯' {
				t.Errorf("%s bottom-right border at %dx%d = %q, want %q", menu.title, size.cols, size.rows, got, '╯')
			}
			if !strings.Contains(frameText(f), menu.title) {
				t.Errorf("%s missing its title at %dx%d", menu.title, size.cols, size.rows)
			}
		}
	}
}

func TestHelpUsesOneColumnAt80WithCompleteRows(t *testing.T) {
	view := buildHelpView(80, 24, 0)
	if len(view.columns) != 1 {
		t.Fatalf("columns at 80x24 = %d, want 1", len(view.columns))
	}
	if !view.scrollable || !view.scrollbarReserved {
		t.Fatalf("80x24 help = scrollable:%v reserved:%v, want both true", view.scrollable, view.scrollbarReserved)
	}
	if view.descWidth < maxHelpDescWidth() {
		t.Fatalf("description width = %d, want at least %d", view.descWidth, maxHelpDescWidth())
	}

	descriptions := map[string]bool{}
	for _, sec := range helpSections {
		for _, item := range sec.Items {
			descriptions[item.Desc] = true
		}
	}
	for _, line := range view.columns[0] {
		if line.continuation {
			t.Fatalf("unexpected wrapped row at 80x24: %+v", line)
		}
		if line.desc != "" && !descriptions[line.desc] {
			t.Fatalf("visible description %q is not a complete help description", line.desc)
		}
		if uniseg.StringWidth(line.desc) > view.descWidth {
			t.Fatalf("visible description %q exceeds width %d", line.desc, view.descWidth)
		}
	}

	text := frameText((&clientView{menuView: menuView{menu: menuHelp}}).compose(newTestSession(), 80, 24, true))
	if strings.Contains(text, "…") {
		t.Errorf("80x24 help truncated a description:\n%s", text)
	}
	if !strings.Contains(text, "↑/↓") {
		t.Errorf("80x24 help missing scroll hint:\n%s", text)
	}
}

func TestHelpUsesTwoColumnsOnlyWhenEveryRowFits(t *testing.T) {
	if helpMenuInnerWidth(80, 24) >= helpTwoColumnMinWidth() {
		t.Fatal("80-column terminal unexpectedly has enough inner width for two full rows")
	}
	cols := minCols
	for helpMenuInnerWidth(cols, 24) < helpTwoColumnMinWidth() {
		cols++
	}

	narrow := buildHelpView(cols-1, 24, 0)
	if len(narrow.columns) != 1 {
		t.Fatalf("columns just below threshold = %d, want 1", len(narrow.columns))
	}
	wide := buildHelpView(cols, 24, 0)
	if len(wide.columns) != 2 {
		t.Fatalf("columns at threshold = %d, want 2", len(wide.columns))
	}
	if wide.scrollable || wide.scrollbarReserved {
		t.Fatal("two-column help unexpectedly reserved a scrollbar")
	}
	minColumnWidth := helpFullBadgeWidth() + helpDescriptionGap + maxHelpDescWidth()
	if wide.colWidth < minColumnWidth || wide.descWidth < maxHelpDescWidth() {
		t.Fatalf("two-column geometry = col:%d desc:%d, want at least col:%d desc:%d",
			wide.colWidth, wide.descWidth, minColumnWidth, maxHelpDescWidth())
	}

	text := frameText((&clientView{menuView: menuView{menu: menuHelp}}).compose(newTestSession(), cols, 24, true))
	for _, sec := range helpSections {
		for _, item := range sec.Items {
			for _, want := range []string{item.Key, item.Desc} {
				if !strings.Contains(text, want) {
					t.Errorf("two-column help missing full row %q:\n%s", want, text)
				}
			}
		}
	}
	if strings.Contains(text, "…") {
		t.Errorf("two-column help truncated a row:\n%s", text)
	}
}

func TestHelpTwoColumnsBalanceSectionsOnTallTerminal(t *testing.T) {
	view := buildHelpView(120, 40, 0)
	if len(view.columns) != 2 {
		t.Fatalf("columns at 120x40 = %d, want 2", len(view.columns))
	}
	headers := func(lines []helpLine) []string {
		var found []string
		for _, line := range lines {
			if line.header != "" {
				found = append(found, line.header)
			}
		}
		return found
	}
	if got, want := strings.Join(headers(view.columns[0]), "|"), "PANES|WINDOWS|LAYOUT"; got != want {
		t.Errorf("left column headers = %q, want %q", got, want)
	}
	if got, want := strings.Join(headers(view.columns[1]), "|"), "SESSION|COPY MODE|MOUSE (NO PREFIX)"; got != want {
		t.Errorf("right column headers = %q, want %q", got, want)
	}
}

func TestHelpResizeRecomputesColumnsAndClampsScroll(t *testing.T) {
	sess := newTestSession()
	comp := &clientView{menuView: menuView{menu: menuHelp, helpTop: 999}}
	small := comp.compose(sess, 80, 24, true)
	_, smallMax := helpScrollMetrics(80, 24)
	if !small.Full || comp.helpTop != smallMax {
		t.Fatalf("80x24 resize = full:%v top:%d, want true:%d", small.Full, comp.helpTop, smallMax)
	}
	if got := len(buildHelpView(80, 24, comp.helpTop).columns); got != 1 {
		t.Fatalf("80x24 columns = %d, want 1", got)
	}

	wide := comp.compose(sess, 120, 40, true)
	if !wide.Full || comp.helpTop != 0 {
		t.Fatalf("120x40 resize = full:%v top:%d, want true:0", wide.Full, comp.helpTop)
	}
	if got := len(buildHelpView(120, 40, 0).columns); got != 2 {
		t.Fatalf("120x40 columns = %d, want 2", got)
	}

	comp.helpTop = 999
	back := comp.compose(sess, 80, 24, true)
	if !back.Full || comp.helpTop != smallMax {
		t.Fatalf("resize back = full:%v top:%d, want true:%d", back.Full, comp.helpTop, smallMax)
	}
}

func TestWrapHelpTextUsesDisplayWidth(t *testing.T) {
	cases := []struct {
		name, text string
		width      int
		want       string
	}{
		{"word boundaries", "Divider resize / text select", 13, "Divider|resize / text|select"},
		{"single line", "Short", 20, "Short"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := wrapHelpText(tc.text, tc.width)
			if strings.Join(got, "|") != tc.want {
				t.Fatalf("wrapped %q = %q, want %q", tc.text, strings.Join(got, "|"), tc.want)
			}
			assertHelpWrapWidths(t, got, tc.width)
		})
	}

	longWord := wrapHelpText("unbreakable", 4)
	if strings.Join(longWord, "") != "unbreakable" {
		t.Fatalf("long word split = %q, want no lost characters", longWord)
	}
	assertHelpWrapWidths(t, longWord, 4)

	wideGlyphs := wrapHelpText("界界界", 4)
	if strings.Join(wideGlyphs, "") != "界界界" {
		t.Fatalf("wide glyph split = %q, want no lost characters", wideGlyphs)
	}
	assertHelpWrapWidths(t, wideGlyphs, 4)
}

func assertHelpWrapWidths(t *testing.T, lines []string, width int) {
	t.Helper()
	for _, line := range lines {
		if strings.Contains(line, "…") {
			t.Fatalf("wrapped line %q contains an ellipsis", line)
		}
		if got := uniseg.StringWidth(line); got > width {
			t.Fatalf("wrapped line %q has width %d, want <= %d", line, got, width)
		}
	}
}

func TestHelpWrapsDescriptionsAndCountsPhysicalRows(t *testing.T) {
	helpWidth, helpHeight := helpMenuDimensions()
	view := buildHelpView(40, 10, 0)
	if len(view.columns) != 1 || !view.scrollable {
		t.Fatalf("40x10 help = columns:%d scrollable:%v, want 1:true", len(view.columns), view.scrollable)
	}
	if view.descWidth >= maxHelpDescWidth() {
		t.Fatalf("description width = %d, want less than %d", view.descWidth, maxHelpDescWidth())
	}
	logicalRows := len(flattenHelpBlocks(helpBlocks()))
	if view.lineCount <= logicalRows {
		t.Fatalf("lineCount = %d, want more than %d logical rows after wrapping", view.lineCount, logicalRows)
	}
	page, maxTop := helpScrollMetrics(40, 10)
	if page != max(1, view.contentRows) || maxTop != view.maxTop {
		t.Fatalf("scroll metrics = page:%d maxTop:%d, want page:%d maxTop:%d",
			page, maxTop, max(1, view.contentRows), view.maxTop)
	}
	if footer := helpFooter(view); !strings.Contains(footer, "/"+strconv.Itoa(view.lineCount)) {
		t.Fatalf("footer %q does not count %d physical rows", footer, view.lineCount)
	}

	foundWrappedDrag := false
	for top := 0; top <= maxTop && !foundWrappedDrag; top++ {
		scrolled := buildHelpView(40, 10, top)
		lines := scrolled.columns[0]
		for i, line := range lines {
			if line.key != "Drag" || i+1 >= len(lines) || !lines[i+1].continuation {
				continue
			}
			foundWrappedDrag = true
			sess := newTestSession()
			ch := sess.opts().chrome().help
			comp := &clientView{menuView: menuView{menu: menuHelp, helpTop: top}}
			f := comp.compose(sess, 40, 10, true)
			if comp.helpTop != top {
				t.Fatalf("helpTop = %d, want %d", comp.helpTop, top)
			}
			text := frameText(f)
			if strings.Contains(text, "…") {
				t.Fatalf("wrapped help frame contains an ellipsis:\n%s", text)
			}
			x0, y0, _, _ := helpBox(40, 10, helpWidth, helpHeight)
			descX := x0 + 2 + scrolled.badgeWidth + helpDescriptionGap
			continuationY := y0 + 1 + i + 1
			wantRune := []rune(lines[i+1].desc)[0]
			if got := cellAt(f, descX, continuationY).Ch; got != wantRune {
				t.Fatalf("continuation at x=%d = %q, want %q", descX, got, wantRune)
			}
			if got := cellAt(f, x0+2, continuationY).BG; got == ch.keyBG {
				t.Fatal("continuation row unexpectedly drew a key badge")
			}
			break
		}
	}
	if !foundWrappedDrag {
		t.Fatal("no scroll position exposed a wrapped Drag description")
	}
}

func TestMergeFramesKeepsCellsFromCoalescedFrames(t *testing.T) {
	old := protocol.Frame{
		Cols: 2, Rows: 1,
		Cells: []protocol.Cell{{Row: 0, Col: 0, Ch: 'A'}, {Row: 0, Col: 1, Ch: ' '}},
	}
	next := protocol.Frame{
		Cols: 2, Rows: 1,
		Cells:         []protocol.Cell{{Row: 0, Col: 1, Ch: 'B'}},
		CursorVisible: true,
	}
	merged := mergeFrames(old, next)
	if len(merged.Cells) != 2 || merged.Cells[0].Ch != 'A' || merged.Cells[1].Ch != 'B' {
		t.Fatalf("merged cells = %+v, want A and B", merged.Cells)
	}
	if !merged.CursorVisible {
		t.Error("merged frame lost newer cursor metadata")
	}
}

func TestPutHelpSpansStylesKeysAndTruncates(t *testing.T) {
	h := defaultChrome().help
	canvas := newCellCanvas(12, 1, h.panelBG)
	spans := []helpSpan{
		textSpan(" "),
		keySpan("r"),
		textSpan(" reload "),
		keySpan("q"),
		textSpan(" close "),
	}
	used := putHelpSpans(canvas.set, 0, 0, 12, spans, h)
	if used != 12 {
		t.Fatalf("used = %d, want 12", used)
	}
	var got strings.Builder
	for x := 0; x < 12; x++ {
		got.WriteRune(canvas.cells[x].Ch)
	}
	if got.String() != " r reload q…" {
		t.Fatalf("truncated text = %q, want %q", got.String(), " r reload q…")
	}
	for _, x := range []int{1, 10} {
		cell := canvas.cells[x]
		if cell.FG != h.footerKey || cell.BG != h.panelBG || cell.Style != 0 {
			t.Errorf("key cell[%d] %q = FG:%d BG:%d Style:%d, want FG:%d BG:%d Style:0",
				x, cell.Ch, cell.FG, cell.BG, cell.Style, h.footerKey, h.panelBG)
		}
	}
	for _, x := range []int{0, 3, 11} {
		cell := canvas.cells[x]
		if cell.FG != h.muted || cell.BG != h.panelBG || cell.Style != 0 {
			t.Errorf("muted cell[%d] %q = FG:%d BG:%d Style:%d, want FG:%d BG:%d Style:0",
				x, cell.Ch, cell.FG, cell.BG, cell.Style, h.muted, h.panelBG)
		}
	}
}

func TestMenuFootersEmphasizeKeys(t *testing.T) {
	helpW, helpH := helpMenuDimensions()
	for _, themeID := range []string{"default", "ayu-dark"} {
		t.Run(themeID, func(t *testing.T) {
			sess := newTestSession()
			setTheme(t, sess.opts(), themeID)
			h := sess.opts().chrome().help
			if h.footerKey == h.muted {
				t.Fatalf("theme %s footerKey equals muted (%#x)", themeID, h.muted)
			}

			menus := []struct {
				name       string
				view       clientView
				w, h       int
				keyToken   string
				mutedToken string
			}{
				{"help", clientView{menuView: menuView{menu: menuHelp}}, helpW, helpH, "q/Esc", "close"},
				{"settings", clientView{menuView: menuView{menu: menuSettings}}, compactMenuWidth, compactMenuHeight, "r", "reload"},
				{"sessions", clientView{menuView: menuView{menu: menuSessions}}, compactMenuWidth, compactMenuHeight, "Enter", "switch"},
				{"layouts", clientView{menuView: menuView{menu: menuLayouts}}, compactMenuWidth, compactMenuHeight, "Enter", "restore"},
				{"paste history", clientView{menuView: menuView{menu: menuPasteHistory, pasteEntries: []string{"hello"}}}, compactMenuWidth, compactMenuHeight, "Enter", "paste"},
			}
			for _, tc := range menus {
				t.Run(tc.name, func(t *testing.T) {
					v := tc.view
					f := v.compose(sess, 90, 26, true)
					x0, _, x1, y1 := helpBox(90, 26, tc.w, tc.h)
					row := footerRowText(f, x0, x1, y1)
					assertRowTokenColor(t, f, x0, y1, row, tc.keyToken, h.footerKey, h.panelBG)
					assertRowTokenColor(t, f, x0, y1, row, tc.mutedToken, h.muted, h.panelBG)
				})
			}

			t.Run("confirm modal", func(t *testing.T) {
				v := clientView{confirmOpen: true}
				f := v.compose(sess, 90, 26, true)
				x0, y0, x1, y1 := confirmBox(90, 26, 3)
				var hintY int
				var row string
				for y := y0 + 1; y < y1; y++ {
					if r := footerRowText(f, x0, x1, y); strings.Contains(r, "shut down") {
						hintY, row = y, r
						break
					}
				}
				if row == "" {
					t.Fatalf("confirm hint row not found:\n%s", frameText(f))
				}
				assertRowTokenColor(t, f, x0, hintY, row, "y/Enter", h.footerKey, h.panelBG)
				assertRowTokenColor(t, f, x0, hintY, row, "shut down", h.muted, h.panelBG)
			})

			t.Run("config warning modal", func(t *testing.T) {
				v := clientView{configWarningOpen: true, configWarning: configWarning{Reason: "bad config", ConfigPath: "/tmp/cfg"}}
				f := v.compose(sess, 90, 26, true)
				x0, y0, x1, y1 := confirmBox(90, 26, 3)
				var hintY int
				var row string
				for y := y0 + 1; y < y1; y++ {
					if r := footerRowText(f, x0, x1, y); strings.Contains(r, "dismiss") {
						hintY, row = y, r
						break
					}
				}
				if row == "" {
					t.Fatalf("config warning hint row not found:\n%s", frameText(f))
				}
				assertRowTokenColor(t, f, x0, hintY, row, "q/Esc/Enter/Space/Ctrl-c", h.footerKey, h.panelBG)
				assertRowTokenColor(t, f, x0, hintY, row, "dismiss", h.muted, h.panelBG)
			})

			t.Run("frozen warning modal", func(t *testing.T) {
				v := clientView{frozenWarningOpen: true, frozenWarningText: "closing the session"}
				f := v.compose(sess, 90, 26, true)
				x0, y0, x1, y1 := confirmBox(90, 26, 4)
				var hintY int
				var row string
				for y := y0 + 1; y < y1; y++ {
					if r := footerRowText(f, x0, x1, y); strings.Contains(r, "dismiss") {
						hintY, row = y, r
						break
					}
				}
				if row == "" {
					t.Fatalf("frozen warning hint row not found:\n%s", frameText(f))
				}
				assertRowTokenColor(t, f, x0, hintY, row, "q/Esc/Enter", h.footerKey, h.panelBG)
				assertRowTokenColor(t, f, x0, hintY, row, ": dismiss", h.muted, h.panelBG)
			})
		})
	}
}

func footerRowText(f protocol.Frame, x0, x1, y int) string {
	var b strings.Builder
	for x := x0; x <= x1; x++ {
		b.WriteRune(cellAt(f, x, y).Ch)
	}
	return b.String()
}

func assertRowTokenColor(t *testing.T, f protocol.Frame, x0, y int, row, token string, wantFG, wantBG int32) {
	t.Helper()
	idx := strings.Index(row, token)
	if idx < 0 {
		t.Fatalf("row %q missing %q", row, token)
	}
	colOffset := len([]rune(row[:idx]))
	for i, r := range []rune(token) {
		cell := cellAt(f, x0+colOffset+i, y)
		if cell.Ch != r {
			t.Fatalf("cell at x=%d y=%d = %q, want %q", x0+colOffset+i, y, cell.Ch, r)
		}
		if cell.FG != wantFG || cell.BG != wantBG || cell.Style != 0 {
			t.Errorf("token %q char %q = FG:%#x BG:%#x Style:%d, want FG:%#x BG:%#x Style:0",
				token, r, cell.FG, cell.BG, cell.Style, wantFG, wantBG)
		}
	}
}
