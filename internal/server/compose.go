package server

import (
	"fmt"
	"sort"
	"time"

	"github.com/demongiggle/qmm/internal/layout"
	"github.com/demongiggle/qmm/internal/protocol"
)

const (
	colDefault = protocol.ColorDefault

	colBorder       = 238
	colActiveBorder = 46
	colBarBG        = 236
	colBarFG        = 248
	colBarActiveFG  = 16
	colTooSmall     = 203

	colHelpBackdrop  = 233
	colHelpPanelBG   = 235
	colHelpBorder    = 39
	colHelpTitle     = 46
	colHelpHeader    = 81
	colHelpKeyFG     = 228
	colHelpKeyBG     = 238
	colHelpFG        = 252
	colHelpMuted     = 244
	colHelpFooterKey = 187

	colConfirmBackdrop = colHelpBackdrop
	colConfirmPanelBG  = colHelpPanelBG
	colConfirmBorder   = colTooSmall
	colConfirmTitle    = colTooSmall
	colConfirmFG       = colHelpFG
	colConfirmMuted    = colHelpMuted
)

// compositor borrows one client's view for the duration of a frame.
type compositor struct {
	*clientView
	chrome chrome
}

// frameDiff retains the last grid delivered to this client's send queue.
type frameDiff struct {
	lastCols, lastRows int
	last               []protocol.Cell
	haveLast           bool
}

func blankCell(row, col int, bg int32) protocol.Cell {
	return protocol.Cell{Row: row, Col: col, Ch: ' ', FG: colDefault, BG: bg}
}

// copyCellSetter writes one styled terminal cell (including optional OSC 8
// hyperlink metadata) at screen coordinates (x, y).
type copyCellSetter func(x, y int, cell copyCell)

// cellCanvas owns the per-frame cell grid and bounds checking. Chrome and
// overlay drawers use set for plain styled runes; pane blitters use setCell
// for full copyCell values.
type cellCanvas struct {
	cols, rows int
	cells      []protocol.Cell
}

func newCellCanvas(cols, rows int, bg int32) *cellCanvas {
	cells := make([]protocol.Cell, cols*rows)
	for i := range cells {
		cells[i] = blankCell(i/cols, i%cols, bg)
	}
	return &cellCanvas{cols: cols, rows: rows, cells: cells}
}

func (g *cellCanvas) setCell(x, y int, cell copyCell) {
	if x < 0 || y < 0 || x >= g.cols || y >= g.rows {
		return
	}
	g.cells[y*g.cols+x] = protocol.Cell{
		Row: y, Col: x,
		Ch: cell.Ch, FG: cell.FG, BG: cell.BG, Style: cell.Style,
		URL: cell.URL, URLID: cell.URLID,
	}
}

func (g *cellCanvas) set(x, y int, ch rune, fg, bg int32, style uint8) {
	g.setCell(x, y, copyCell{Ch: ch, FG: fg, BG: bg, Style: style})
}

// compose renders the current session state into a frame. It is called from
// the server's single event loop, so session state is stable while it runs.
func (v *clientView) compose(s *session, cols, rows int, forceFull bool) protocol.Frame {
	opts := s.opts()
	c := compositor{clientView: v, chrome: opts.chrome()}
	canvas := newCellCanvas(cols, rows, c.chrome.background)
	setCell := canvas.set
	setPaneCell := canvas.setCell

	frame := protocol.Frame{
		Cols:        cols,
		Rows:        rows,
		CursorShape: opts.cursorShape(),
		CursorBlink: opts.cursorBlink(),
	}
	w := s.activeWindow()
	activeColor := c.chrome.activeBorder
	paneNumbers := make(map[int]int)
	for n, id := range s.windowPaneIDs(w) {
		paneNumbers[id] = n
	}
	render := func() protocol.Frame {
		if overlay := v.frontOverlay(); overlay != nil && overlay.draw != nil {
			overlay.draw(overlayFrame{view: c, session: s, frame: &frame, canvas: canvas})
		}
		// Keep pane metadata deterministic despite the layout's rect map.
		// The client gives zoom overlays priority regardless of this order.
		sort.SliceStable(frame.Panes, func(i, j int) bool {
			a, b := frame.Panes[i], frame.Panes[j]
			if a.Number != b.Number {
				return a.Number < b.Number
			}
			if a.Zoomed != b.Zoomed {
				return b.Zoomed
			}
			return a.ID < b.ID
		})
		return v.frames.diff(canvas.cells, forceFull, frame)
	}

	if cols < minCols || rows < minRows {
		msg := fmt.Sprintf("terminal too small — need at least %dx%d", minCols, minRows)
		start := (cols - len([]rune(msg))) / 2
		if start < 0 {
			start = 0
		}
		for i, r := range []rune(msg) {
			setCell(start+i, rows/2, r, c.chrome.tooSmall, c.chrome.background, protocol.StyleBold)
		}
		frame.CursorVisible = false
		if st := c.focusedCopyModeIn(s); st != nil {
			c.drawCopyStatusBar(&frame, setCell, s, st)
		}
		return render()
	}

	area := paneArea(cols, rows)

	var marks map[int]uint8 // cellIndex -> bitmask 1=vert 2=horiz

	var activeRect layout.Rect
	var haveActive bool

	if previewTree, previewPaneID, previewing := c.paneMovePreview(s, area); previewing {
		rects := previewTree.Compute(area)
		borders := previewTree.Borders(area)

		previewIDs := previewTree.Panes()
		sort.Ints(previewIDs)
		previewNumbers := make(map[int]int, len(previewIDs))
		for n, id := range previewIDs {
			previewNumbers[id] = n
		}

		for id, r := range rects {
			p := s.panes[id]
			if p == nil {
				continue
			}
			if copySt := c.copyModeFor(id); copySt != nil {
				c.drawCopyMode(setPaneCell, copySt, r, false)
			} else {
				blitPane(setPaneCell, p, r, &c.chrome)
			}
			if id == previewPaneID {
				activeRect, haveActive = r, true
			}
			frame.Panes = append(frame.Panes, protocol.PaneRect{
				ID: id, Number: previewNumbers[id], X: r.X, Y: r.Y, W: r.W, H: r.H,
				Active: id == previewPaneID,
			})
		}
		frame.CursorVisible = false

		marks = map[int]uint8{}
		for _, b := range borders {
			for i := 0; i < b.Len; i++ {
				x, y := b.X, b.Y+i
				if !b.Vertical {
					x, y = b.X+i, b.Y
				}
				if x < 0 || y < 0 || x >= cols || y >= area.H {
					continue
				}
				idx := y*cols + x
				if b.Vertical {
					marks[idx] |= 1
				} else {
					marks[idx] |= 2
				}
			}
		}
		for idx, m := range marks {
			var ch rune
			switch m {
			case 1:
				ch = '│'
			case 2:
				ch = '─'
			default:
				ch = '┼'
			}
			x, y := idx%cols, idx/cols
			color := c.chrome.border
			if haveActive && borderTouchesRect(x, y, m, activeRect) {
				color = activeColor
			}
			setCell(x, y, ch, color, c.chrome.background, 0)
		}
		if haveActive {
			label := "Swap panes"
			if c.paneMove.targetWindow != protocol.MoveTargetPane {
				label = "Move → " + movePaneTargetLabel(s, c.paneMove.targetWindow)
			}
			drawMovePaneBanner(setCell, activeRect, label, c.chrome.activeFG, activeColor)
		}
	} else if w != nil {
		geometry := v.frameGeometry(w, area)
		rects := geometry.splitRects()
		borders := geometry.tree.Borders(area)

		for id, r := range rects {
			p := s.panes[id]
			if p == nil {
				continue
			}
			// A copy-mode view or mouse selection shows a frozen snapshot of its
			// pane, so the highlight cannot drift while output keeps arriving.
			// Everything else on screen stays live.
			copySt := c.copyModeFor(id)
			selected := c.selection != nil && c.selection.paneID == id && c.selection.rect == r
			isFocused := id == w.activePane && geometry.zoom == nil && !s.dropdown.open
			if copySt != nil {
				c.drawCopyMode(setPaneCell, copySt, r, isFocused)
			} else if selected {
				c.drawSelection(setPaneCell, c.selection, r)
			} else {
				blitPane(setPaneCell, p, r, &c.chrome)
			}
			if id == w.activePane {
				activeRect, haveActive = r, true
			}
			if id == w.activePane && geometry.zoom == nil {
				cur := p.vtCursor()
				frame.CursorX, frame.CursorY = r.X+clampInt(cur.x, 0, r.W-1), r.Y+cur.y
				// A frozen snapshot has no live caret, and a copy view
				// replaces the pane's cells with scrollback.
				frame.CursorVisible = cur.visible && !selected && copySt == nil
				if geometry.tree != w.tree && (cur.x >= r.W || cur.y >= r.H) {
					frame.CursorVisible = false
				}
			}
			frame.Panes = append(frame.Panes, protocol.PaneRect{
				ID: id, Number: paneNumbers[id], X: r.X, Y: r.Y, W: r.W, H: r.H,
				Active: id == w.activePane && (geometry.zoom == nil || c.displayPanesOpen),
			})
		}

		// Draw borders; intersections become '+'. Track cell ownership.
		marks = map[int]uint8{}
		for _, b := range borders {
			for i := 0; i < b.Len; i++ {
				x, y := b.X, b.Y+i
				if !b.Vertical {
					x, y = b.X+i, b.Y
				}
				if x < 0 || y < 0 || x >= cols || y >= area.H {
					continue
				}
				idx := y*cols + x
				if b.Vertical {
					marks[idx] |= 1
				} else {
					marks[idx] |= 2
				}
			}
		}
		for idx, m := range marks {
			var ch rune
			switch m {
			case 1:
				ch = '│'
			case 2:
				ch = '─'
			default:
				ch = '┼'
			}
			x, y := idx%cols, idx/cols
			color := c.chrome.border
			if haveActive && borderTouchesRect(x, y, m, activeRect) {
				color = activeColor
			}
			setCell(x, y, ch, color, c.chrome.background, 0)
		}
		if geometry.zoom == nil {
			for _, b := range borders {
				frame.Splitters = append(frame.Splitters, protocol.Splitter{ID: b.ID, X: b.X, Y: b.Y, Len: b.Len, Vertical: b.Vertical})
			}
		}

		if z := geometry.zoom; z != nil {
			frame.Splitters = nil // the overlay covers the drag handles
			// While pane numbers are visible, show the underlying split
			// layout for this client instead of the floating zoom overlay.
			// Session PTY sizes stay unchanged; the display is transient.
			if !c.displayPanesOpen {
				// Zoom is a floating overlay: the split panes and their borders
				// remain visible in a 2% margin around all four sides.
				outer, inner := z.outer, z.inner
				for y := outer.Y; y < outer.Bottom(); y++ {
					for x := outer.X; x < outer.Right(); x++ {
						setCell(x, y, ' ', c.chrome.text, c.chrome.background, 0)
					}
				}
				p := s.panes[w.activePane]
				if p != nil {
					copySt := c.copyModeFor(p.id)
					selected := c.selection != nil && c.selection.paneID == p.id && c.selection.rect == inner
					if copySt != nil {
						c.drawCopyMode(setPaneCell, copySt, inner, !s.dropdown.open)
					} else if selected {
						c.drawSelection(setPaneCell, c.selection, inner)
					} else {
						blitPane(setPaneCell, p, inner, &c.chrome)
					}
					cur := p.vtCursor()
					frame.CursorX, frame.CursorY = inner.X+clampInt(cur.x, 0, inner.W-1), inner.Y+cur.y
					// A frozen snapshot has no live caret, and a copy view
					// replaces the pane's cells with scrollback.
					frame.CursorVisible = cur.visible && !selected && copySt == nil
				} else {
					frame.CursorVisible = false
				}
				// Box border; corners are drawn with the horizontal edges, so
				// the verticals skip them.
				x0, y0 := outer.X, outer.Y
				x1, y1 := outer.Right()-1, outer.Bottom()-1
				for x := x0; x <= x1; x++ {
					setCell(x, y0, boxChar(x, x0, x1, '┌', '─', '┐'), activeColor, c.chrome.background, 0)
					setCell(x, y1, boxChar(x, x0, x1, '└', '─', '┘'), activeColor, c.chrome.background, 0)
				}
				for y := y0 + 1; y < y1; y++ {
					setCell(x0, y, '│', activeColor, c.chrome.background, 0)
					setCell(x1, y, '│', activeColor, c.chrome.background, 0)
				}
				frame.Panes = append(frame.Panes, protocol.PaneRect{
					ID: w.activePane, Number: paneNumbers[w.activePane], X: outer.X, Y: outer.Y,
					W: outer.W, H: outer.H, Active: true, Zoomed: true,
				})
			}
		}
	}

	// The copy status line covers the session bar instead of stacking a second
	// status line under the split layout, so the copy view keeps the pane's full
	// height. Compact window tabs share that row with the copy state.
	if st := c.focusedCopyModeIn(s); st != nil && !c.displayPanesOpen && c.paneMove == nil {
		c.drawCopyStatusBar(&frame, setCell, s, st)
	} else {
		c.drawStatusBar(&frame, setCell, s, opts, cols, rows)
	}

	if s.dropdown.open && s.dropdown.pane != nil {
		c.drawDropdown(&frame, setCell, setPaneCell, s, opts, area)
	}

	return render()
}

// drawStatusBar renders the bottom status bar (window tabs, optional clock)
// and records the tab hit zones in frame.Tabs. It is used for the live view, so
// a pending mouse selection keeps the same bar and tab hit zones.
func (c *compositor) drawStatusBar(frame *protocol.Frame, setCell func(x, y int, ch rune, fg, bg int32, style uint8), s *session, opts *settingsState, cols, rows int) {
	sbY := rows - 1
	frozen := s.activeWindow() != nil && s.activeWindow().frozen
	showClock := opts.showClock() && !frozen
	activeColor := c.chrome.activeBorder
	bar := c.chrome.statusBar
	modalOpen := c.hasOverlayPanel()
	mv := c.paneMove
	if modalOpen || c.displayPanesOpen {
		mv = nil
	}
	if frozen || mv != nil || (c.displayPanesOpen && !modalOpen) {
		bar = c.chrome.modeStatus
	}
	for x := 0; x < cols; x++ {
		setCell(x, sbY, ' ', bar.fg, bar.bg, 0)
	}
	col := 0
	baseReserve := 0
	if showClock {
		baseReserve = displayPanesClockWidth + 2 // clock plus a small gap
	}
	const frozenHint = "Frozen · Ctrl-A f to thaw"
	if frozen {
		baseReserve = len([]rune(frozenHint)) + 1
	}
	const splitPaneLabel = "[⧉]"
	const newWindowLabel = "[+]"
	newWindowWidth := len([]rune(newWindowLabel))
	splitPaneWidth := len([]rune(splitPaneLabel))
	// Pinned-right [+] button: one gap cell plus the label, kept clear of
	// the clock/frozen reserve. Tabs truncate first; the button hides when
	// even it no longer fits.
	wantNewWindow := cols-baseReserve >= newWindowWidth+1 && cols > 0 && rows > 0
	// The split-pane button sits one gap cell left of the new-window
	// button; it hides before [+] does when the row runs out of room.
	wantSplitPane := wantNewWindow && cols-baseReserve >= newWindowWidth+1+splitPaneWidth+1
	tabLimit := cols - baseReserve
	if wantNewWindow {
		tabLimit -= newWindowWidth + 1
	}
	if wantSplitPane {
		tabLimit -= splitPaneWidth + 1
	}
	if tabLimit < 0 {
		tabLimit = 0
	}
	badgeLimit := tabLimit
	if frozen {
		// Keep enough room for the active frozen tab's "[F]" indicator on
		// narrow bars so the session badge never crowds it out.
		minFrozenTab := len([]rune(fmt.Sprintf(" %d:[F]", s.activeWindow().displayNumber())))
		badgeLimit = max(0, tabLimit-minFrozenTab-1)
		if badgeLimit < 3 {
			badgeLimit = 0
		}
	}
	if badge := fmt.Sprintf("[%s]", s.sessionName()); len(badge) > 0 && col < badgeLimit {
		badgeRunes := []rune(badge)
		if col+len(badgeRunes) > badgeLimit {
			badgeRunes = []rune(fitHelpText(badge, max(0, badgeLimit-col)))
		}
		for _, r := range badgeRunes {
			setCell(col, sbY, r, bar.accent, bar.bg, protocol.StyleBold)
			col++
		}
		if col < tabLimit {
			col++ // separator gap before window tabs
		}
	}
	mvHasTarget := mv != nil && mv.hasTarget
	for _, ww := range s.windows.ordered {
		idx := ww.displayNumber()
		label := fmt.Sprintf(" %d:%s", idx, ww.name)
		if ww.frozen {
			label = fmt.Sprintf(" %d:[F] %s", idx, ww.name)
		}
		isActive := ww == s.activeWindow()
		if isActive {
			label += "*"
			if ww.zoomed {
				label += "Z"
			}
		}
		label += " "
		runes := []rune(label)
		if col+len(runes) > tabLimit {
			truncated := string(runes[:max(0, tabLimit-col)]) + "…"
			runes = []rune(truncated)
		}
		start := col
		isMoveTarget := mvHasTarget && idx == mv.targetWindow
		for _, r := range runes {
			fg, bg := bar.fg, bar.bg
			var st uint8
			switch {
			case isMoveTarget:
				fg, bg = c.chrome.activeFG, activeColor
				st = protocol.StyleBold
			case isActive && mvHasTarget:
				fg, bg = bar.accent, bar.bg
				st = protocol.StyleBold
			case isActive:
				fg, bg = c.chrome.activeFG, activeColor
				st = protocol.StyleBold
			}
			setCell(col, sbY, r, fg, bg, st)
			col++
		}
		frame.Tabs = append(frame.Tabs, protocol.Tab{Index: idx, Start: start, End: col, Name: ww.name, Active: isActive, Zoomed: ww.zoomed, Frozen: ww.frozen})
		col++ // separator gap
		if col >= tabLimit {
			break
		}
	}
	if frozen {
		putHelpText(setCell, cols-baseReserve+1, sbY, baseReserve-1, frozenHint, bar.accent, bar.bg, protocol.StyleBold)
		frame.CursorVisible = false
	}
	if mv != nil {
		drawMovePaneStatusHint(frame, setCell, cols, rows, mv, s, showClock, bar)
	}
	// Pinned-right [⧉] button: one gap cell plus the label, immediately
	// left of the [+] button. Hidden when even it no longer fits.
	if wantSplitPane {
		buttonEnd := cols - baseReserve - newWindowWidth - 1
		buttonStart := buttonEnd - splitPaneWidth
		if buttonStart >= 0 && buttonEnd <= cols {
			for i, r := range []rune(splitPaneLabel) {
				setCell(buttonStart+i, sbY, r, c.chrome.activeFG, activeColor, protocol.StyleBold)
			}
			frame.HasSplitPaneButton = true
			frame.SplitPaneStart = buttonStart
			frame.SplitPaneEnd = buttonEnd
		}
	}
	if wantNewWindow {
		buttonEnd := cols - baseReserve
		buttonStart := buttonEnd - newWindowWidth
		if buttonStart >= 0 && buttonEnd <= cols {
			for i, r := range []rune(newWindowLabel) {
				setCell(buttonStart+i, sbY, r, c.chrome.activeFG, activeColor, protocol.StyleBold)
			}
			frame.HasNewWindowButton = true
			frame.NewWindowStart = buttonStart
			frame.NewWindowEnd = buttonEnd
		}
	}
	totalReserve := baseReserve
	if wantNewWindow {
		totalReserve += newWindowWidth + 1
	}
	if wantSplitPane {
		totalReserve += splitPaneWidth + 1
	}
	if c.windowDrag != nil && c.menu == menuNone && !c.confirmOpen && !c.configWarningOpen && !c.displayPanesOpen {
		if marker, ok := windowDragMarkerX(c.windowDrag.slot, frame.Tabs, cols, totalReserve); ok {
			setCell(marker, sbY, '│', activeColor, bar.bg, protocol.StyleBold)
		}
	}
	if showClock {
		clock := time.Now().Format("15:04:05")
		for i, r := range []rune(clock) {
			setCell(cols-len(clock)+i, sbY, r, bar.fg, bar.bg, 0)
		}
	}
}

// windowDragMarkerX places the tab-drag marker in a one-cell separator gap.
// Tabs keep their original hit zones until the drop commits.
func windowDragMarkerX(slot int, tabs []protocol.Tab, cols, reserve int) (int, bool) {
	if len(tabs) == 0 {
		return 0, false
	}
	slot = max(0, min(slot, len(tabs)))
	limit := cols - reserve - 1
	if limit < 0 {
		return 0, false
	}
	if slot == 0 {
		x := tabs[0].Start - 1
		return x, x >= 0 && x <= limit
	}
	if slot >= len(tabs) {
		x := tabs[len(tabs)-1].End
		return x, x <= limit
	}
	x := tabs[slot].Start - 1
	return x, x >= tabs[slot-1].End && x <= limit
}

func boxChar(x, x0, x1 int, left, mid, right rune) rune {
	switch x {
	case x0:
		return left
	case x1:
		return right
	default:
		return mid
	}
}

// borderTouchesRect reports whether the border cell at (x, y) lies on the
// edge of r. m is the cell's orientation bitmask (1 = vertical, 2 = horizontal).
func borderTouchesRect(x, y int, m uint8, r layout.Rect) bool {
	if m&1 != 0 { // vertical border cell
		if (x == r.Right() && y >= r.Y && y < r.Bottom()) || (x == r.X-1 && y >= r.Y && y < r.Bottom()) {
			return true
		}
	}
	if m&2 != 0 { // horizontal border cell
		if (y == r.Bottom() && x >= r.X && x < r.Right()) || (y == r.Y-1 && x >= r.X && x < r.Right()) {
			return true
		}
	}
	return false
}

// blitPane copies the pane's virtual screen into the cell buffer.
func blitPane(setCell copyCellSetter, p *pane, r layout.Rect, colors *chrome) {
	p.vt.Lock()
	defer p.vt.Unlock()
	cols, rows := p.vt.Size()
	for y := 0; y < r.H && y < rows; y++ {
		projectVTRow(p.vt, y, cols, r.W, func(x int, cell copyCell) {
			// Copy buffers skip a wide glyph's continuation. A frame needs
			// a painted space there, in the original glyph's colors.
			if cell.Ch == 0 {
				cell.Ch = ' '
			}
			cell.FG, cell.BG = colors.mapPaneColors(cell.FG, cell.BG)
			setCell(r.X+x, r.Y+y, cell)
		})
	}
}

// blitSnapshotLine draws a frozen row in terminal columns. Wide characters
// occupy two columns, with a space drawn in the continuation cell. The
// caller supplies selection and cursor highlights in the same coordinates.
func blitSnapshotLine(setCell copyCellSetter, line copyLine, x0, y, width int, hl func(col int) (fg, bg int32, style uint8, ok bool), colors *chrome) {
	for x := 0; x < width; x++ {
		cell := blankCopyCell()
		if x < len(line.cells) {
			cell = line.cells[x]
		}
		if cell.Ch == 0 {
			cell.Ch = ' '
		}
		cell.FG, cell.BG = colors.mapPaneColors(cell.FG, cell.BG)
		if hl != nil {
			if hfg, hbg, hstyle, ok := hl(x); ok {
				cell.FG, cell.BG, cell.Style = hfg, hbg, hstyle
			}
		}
		setCell(x0+x, y, cell)
	}
}

// diff compares the new grid against the previous one and returns the frame.
func (c *frameDiff) diff(grid []protocol.Cell, forceFull bool, frame protocol.Frame) protocol.Frame {
	cols, rows := frame.Cols, frame.Rows
	sizeChanged := !c.haveLast || c.lastCols != cols || c.lastRows != rows || len(c.last) != len(grid)
	full := forceFull || sizeChanged

	var updates []protocol.Cell
	if full {
		updates = make([]protocol.Cell, len(grid))
		copy(updates, grid)
	} else {
		for i := range grid {
			if grid[i] != c.last[i] {
				updates = append(updates, grid[i])
			}
		}
		// If most of the screen changed anyway, send a full frame instead.
		if len(updates) > len(grid)/2 {
			updates = make([]protocol.Cell, len(grid))
			copy(updates, grid)
			full = true
		}
	}

	cp := make([]protocol.Cell, len(grid))
	copy(cp, grid)
	c.last = cp
	c.lastCols, c.lastRows = cols, rows
	c.haveLast = true

	frame.Full = full
	frame.Cells = updates
	return frame
}
