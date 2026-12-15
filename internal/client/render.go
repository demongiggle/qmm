package client

import (
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"

	"github.com/demongiggle/qmm/internal/protocol"
)

const (
	doubleClickInterval = 500 * time.Millisecond
	doubleClickSlop     = 2
	// caretBlinkInterval is the half-cycle of the client-owned cursor
	// visibility toggle, independent of pane output and frame rate. The
	// native cursor uses steady shapes so tcell's per-redraw hide/show
	// cannot reset a terminal-controlled blink phase.
	caretBlinkInterval = 500 * time.Millisecond
)

// paneClick records a completed or pending click on a pane hit target.
type paneClick struct {
	x, y   int
	paneID int
	at     time.Time
}

type dropTarget struct{ window, pane int }

type paneMoveGesture struct {
	paneID           int
	anchorX, anchorY int
	previewing       bool
	target           dropTarget
	panes            []protocol.PaneRect // Original hit zones remain stable throughout the live preview.
}

// attach holds the interactive state of an attached client.
type attach struct {
	screen tcell.Screen
	codec  *protocol.Codec

	cols, rows int // terminal size reported to the server
	frameCols  int // size of the last frame the server sent us
	frameRows  int

	frame protocol.Frame // last frame, for mouse hit-testing

	// grid holds the unadorned server frame. It bounds cell updates and
	// detects stale screens; the caret is the host terminal's native cursor,
	// positioned locally over the grid.
	grid          []protocol.Cell
	gridCols      int
	gridRows      int
	hasFrame      bool
	caretX        int
	caretY        int
	caretVisible  bool
	caretShape    uint8
	caretBlink    bool
	caretBlinkOff bool // zero value means the native cursor is shown

	// blinkCleared tracks whether the cell under the shown caret is
	// currently drawn without its text-blink attribute. The grid always
	// keeps the original style; the screen copy clears blink while the
	// native cursor is visible so a blinking cell underneath cannot make
	// a steady caret look like it blinks at the terminal's slow rate.
	blinkCleared bool
	clearedX     int
	clearedY     int

	dragging     bool
	dragID       int
	dragVertical bool
	lastDragAxis int
	mouseDown    bool

	// Status-bar tab press: armed on press, promoted to a drag once the
	// pointer leaves the press cell while staying on the status row. A plain
	// release selects the tab; a drag commits through the server.
	tabArmed    bool
	tabDragging bool
	tabIndex    int
	tabAnchorX  int
	tabAnchorY  int
	tabSlot     int

	// Status-bar [+] new-window button: armed on press, fires on release
	// inside the button. Motion never promotes to a tab drag and the button
	// is never a pane-move drop target.
	newWindowArmed   bool
	newWindowAnchorX int
	newWindowAnchorY int

	// Status-bar [⧉] split-pane button: same press/release semantics as
	// the [+] button; fires ActionSplitAuto on release inside.
	splitPaneArmed   bool
	splitPaneAnchorX int
	splitPaneAnchorY int

	// Text-selection gesture: armed on a press inside a pane, promoted to
	// selecting once the pointer leaves the press cell. While selecting,
	// splitter-drag handling is bypassed and motion events stream
	// ActionSelectStart/ActionSelectUpdate to the server.
	selectArmed   bool
	selecting     bool
	selectAnchorX int
	selectAnchorY int

	secondaryDown bool
	paneMove      *paneMoveGesture
	paste         pasteBuffer

	pendingClick paneClick
	lastClick    paneClick
}

// colorOf converts a protocol color to a tcell color. Palette indexes must
// go through tcell.PaletteColor: a bare tcell.Color(index) lacks ColorValid,
// so tcell silently omits it when writing SGR sequences to the terminal.
func colorOf(v int32) tcell.Color {
	switch {
	case v < 0:
		return tcell.ColorDefault
	case v&protocol.ColorRGBFlag != 0:
		return tcell.NewHexColor(v & 0xffffff)
	case v <= 255:
		return tcell.PaletteColor(int(v))
	default:
		return tcell.ColorDefault
	}
}

func styleOf(c protocol.Cell) tcell.Style {
	s := tcell.StyleDefault.Foreground(colorOf(c.FG)).Background(colorOf(c.BG))
	if c.Style&protocol.StyleBold != 0 {
		s = s.Bold(true)
	}
	if c.Style&protocol.StyleItalic != 0 {
		s = s.Italic(true)
	}
	if c.Style&protocol.StyleUnderline != 0 {
		s = s.Underline(true)
	}
	if c.Style&protocol.StyleBlink != 0 {
		s = s.Blink(true)
	}
	if c.Style&protocol.StyleReverse != 0 {
		s = s.Reverse(true)
	}
	if c.URL != "" {
		s = s.Url(c.URL)
		if c.URLID != "" {
			s = s.UrlId(c.URLID)
		}
	}
	return s
}

func blankClientCell(row, col int) protocol.Cell {
	return protocol.Cell{Row: row, Col: col, Ch: ' ', FG: protocol.ColorDefault, BG: protocol.ColorDefault}
}

func cellRune(ch rune) rune {
	if ch == 0 {
		return ' '
	}
	return ch
}

func wideCell(ch rune) bool {
	return uniseg.StringWidth(string(cellRune(ch))) == 2
}

func (a *attach) resetGrid(cols, rows int) {
	a.gridCols, a.gridRows = cols, rows
	a.grid = make([]protocol.Cell, cols*rows)
	for y := 0; y < rows; y++ {
		for x := 0; x < cols; x++ {
			a.grid[y*cols+x] = blankClientCell(y, x)
		}
	}
	a.blinkCleared = false
}

// ensureGrid rebuilds the local copy after a full frame or a size change.
// It reports whether the baseline was rebuilt, so an incremental frame
// that arrives without a usable local grid can clear stale screen contents.
func (a *attach) ensureGrid(f protocol.Frame) bool {
	cols, rows := a.frameCols, a.frameRows
	if cols <= 0 || rows <= 0 {
		a.grid, a.gridCols, a.gridRows = nil, 0, 0
		a.blinkCleared = false
		return false
	}
	if !f.Full && a.gridCols == cols && a.gridRows == rows && len(a.grid) == cols*rows {
		return false
	}
	a.resetGrid(cols, rows)
	return true
}

func (a *attach) inGrid(x, y int) bool {
	return x >= 0 && y >= 0 && x < a.gridCols && y < a.gridRows
}

func (a *attach) setScreenCell(c protocol.Cell) {
	if !a.inGrid(c.Col, c.Row) {
		return
	}
	a.screen.SetContent(c.Col, c.Row, cellRune(c.Ch), nil, styleOf(c))
}

// paintCell restores one unadorned cell, including the trailing cell that
// tcell may reserve when the rune is double-width.
func (a *attach) paintCell(x, y int) {
	if !a.inGrid(x, y) {
		return
	}
	c := a.grid[y*a.gridCols+x]
	c.Row, c.Col = y, x
	a.setScreenCell(c)
	if wideCell(c.Ch) && x+1 < a.gridCols {
		next := a.grid[y*a.gridCols+x+1]
		next.Row, next.Col = y, x+1
		a.setScreenCell(next)
	}
}

// drawSteadyCell redraws the caret cell without its text-blink attribute,
// including the trailing cell for double-width runes. The server emits the
// same style on both halves of a wide rune, so the second half must be
// steadied too or the blinking resumes right next to the steady caret. The
// grid keeps the original style; only the screen copy is steadied while the
// native cursor is visible.
func (a *attach) drawSteadyCell(x, y int) {
	if !a.inGrid(x, y) {
		return
	}
	c := a.grid[y*a.gridCols+x]
	c.Row, c.Col = y, x
	c.Style &^= protocol.StyleBlink
	a.setScreenCell(c)
	if wideCell(c.Ch) && x+1 < a.gridCols {
		next := a.grid[y*a.gridCols+x+1]
		next.Row, next.Col = y, x+1
		next.Style &^= protocol.StyleBlink
		a.setScreenCell(next)
	}
}

// caretShown reports whether the native cursor will be visible for the
// current caret state.
func (a *attach) caretShown() bool {
	return a.caretVisible && (!a.caretBlink || !a.caretBlinkOff) && a.inGrid(a.caretX, a.caretY)
}

// restoreBlinkCell returns a previously steadied caret cell to its original
// blinking style.
func (a *attach) restoreBlinkCell() {
	if !a.blinkCleared {
		return
	}
	a.blinkCleared = false
	a.paintCell(a.clearedX, a.clearedY)
}

// nativeCursorShape maps the shared cursor-shape setting to a steady
// DECSCUSR style. Blink is owned by qmm's visibility ticker: using a
// terminal-controlled blinking style would let tcell's per-redraw
// hide/show restart the terminal's blink phase on every frame.
func nativeCursorShape(shape uint8) tcell.CursorStyle {
	switch shape {
	case protocol.CursorShapeUnderline:
		return tcell.CursorStyleSteadyUnderline
	case protocol.CursorShapeBar:
		return tcell.CursorStyleSteadyBar
	default: // protocol.CursorShapeBlock
		return tcell.CursorStyleSteadyBlock
	}
}

// syncCursor applies the native cursor's shape and visibility. It runs
// before screen.Show(), which flushes cursor state as part of its redraw.
func (a *attach) syncCursor() {
	a.screen.SetCursorStyle(nativeCursorShape(a.caretShape))
	if a.caretShown() {
		a.screen.ShowCursor(a.caretX, a.caretY)
		return
	}
	a.screen.HideCursor()
}

// blinkCaret advances the native cursor's fixed-rate visibility phase.
// A steady cursor never requests a repaint, and hidden cursors never
// advance the phase.
func (a *attach) blinkCaret() bool {
	if !a.caretBlink || !a.caretVisible {
		return false
	}
	a.caretBlinkOff = !a.caretBlinkOff
	if a.caretShown() {
		a.drawSteadyCell(a.caretX, a.caretY)
		a.blinkCleared = true
		a.clearedX, a.clearedY = a.caretX, a.caretY
	} else {
		a.restoreBlinkCell()
	}
	a.syncCursor()
	return true
}

func (a *attach) applyFrame(f protocol.Frame) bool {
	if f.Cols > 0 && f.Rows > 0 {
		a.frameCols, a.frameRows = f.Cols, f.Rows
	}
	cleared := false
	if f.Full {
		a.screen.Clear()
		cleared = true
	}
	if a.ensureGrid(f) && !cleared {
		a.screen.Clear()
		cleared = true
	}
	dirty := !a.hasFrame || cleared
	a.hasFrame = true
	if cleared {
		a.blinkCleared = false
	} else {
		// Restore a previously steadied caret cell before new cells arrive,
		// so a moved or hidden caret never leaves a blink-free copy behind.
		a.restoreBlinkCell()
	}
	for _, c := range f.Cells {
		if !a.inGrid(c.Col, c.Row) {
			continue
		}
		idx := c.Row*a.gridCols + c.Col
		if cleared || a.grid[idx] != c {
			dirty = true
		}
		a.grid[idx] = c
		a.setScreenCell(c)
	}
	wasVisible := a.caretVisible
	wasShown := a.caretShown()
	wasX, wasY := a.caretX, a.caretY
	styleChanged := a.caretShape != f.CursorShape || a.caretBlink != f.CursorBlink
	a.caretVisible = f.CursorVisible
	a.caretX, a.caretY = f.CursorX, f.CursorY
	a.caretShape = f.CursorShape
	a.caretBlink = f.CursorBlink
	// Style changes, a steady caret, and a cursor returning from an
	// application-hidden state all start on the shown phase. Ordinary output
	// frames leave a blinking caret's phase untouched.
	if styleChanged || (!wasVisible && a.caretVisible) || !a.caretBlink {
		a.caretBlinkOff = false
	}
	nowShown := a.caretShown()
	if nowShown {
		a.drawSteadyCell(a.caretX, a.caretY)
		a.blinkCleared = true
		a.clearedX, a.clearedY = a.caretX, a.caretY
	}
	if styleChanged || wasShown != nowShown || (nowShown && (wasX != a.caretX || wasY != a.caretY)) {
		dirty = true
	}
	a.syncCursor()
	a.frame = f
	return dirty
}

// statusRow is the row index of the status bar, in frame coordinates.
func (a *attach) statusRow() int {
	if a.frameRows > 0 {
		return a.frameRows - 1
	}
	return a.rows - 1
}

func (a *attach) handleMouse(ev *tcell.EventMouse) {
	x, y := ev.Position()
	// The server routes wheel steps to the current view.
	buttons := ev.Buttons()
	if buttons&tcell.WheelUp != 0 {
		a.cancelPaneMove()
		_ = a.codec.Send(protocol.ActionWheel{Delta: -1})
		return
	}
	if buttons&tcell.WheelDown != 0 {
		a.cancelPaneMove()
		_ = a.codec.Send(protocol.ActionWheel{Delta: 1})
		return
	}
	if buttons&(tcell.WheelLeft|tcell.WheelRight) != 0 {
		a.cancelPaneMove()
		return
	}
	if a.secondaryDown || buttons&tcell.ButtonSecondary != 0 {
		if !a.mouseDown {
			a.handlePaneMoveMouse(x, y, buttons)
		}
		return
	}
	// Ignore input outside the server-rendered area (e.g. when this
	// terminal is bigger than the effective session size). A press there
	// can never start a gesture; a release ends one. While a selection
	// drag is active, clamp the pointer into the frame so the selection
	// can extend to the edge instead of being dropped.
	if a.frameCols > 0 && a.frameRows > 0 && a.outsideFrame(x, y) {
		if a.selecting && ev.Buttons()&tcell.ButtonPrimary != 0 {
			cx, cy := x, y
			if cx < 0 {
				cx = 0
			} else if cx >= a.frameCols {
				cx = a.frameCols - 1
			}
			if cy < 0 {
				cy = 0
			} else if cy >= a.frameRows {
				cy = a.frameRows - 1
			}
			_ = a.codec.Send(protocol.ActionSelectUpdate{X: cx, Y: cy})
			return
		}
		a.cancelTabGesture()
		a.clearClicks()
		primary := ev.Buttons()&tcell.ButtonPrimary != 0
		switch {
		case !primary:
			a.mouseDown = false
			a.selectArmed = false
			a.selecting = false
			if a.dragging {
				_ = a.codec.Send(protocol.ActionDragEnd{Splitter: a.dragID})
				a.dragging = false
			}
		case !a.dragging:
			// Fresh press outside the frame: don't arm a gesture.
			a.mouseDown = false
		}
		return
	}
	pressed := ev.Buttons()&tcell.ButtonPrimary != 0

	switch {
	case pressed && !a.mouseDown:
		// Button press.
		a.mouseDown = true
		a.selectArmed = false
		a.selecting = false
		a.cancelTabGesture()
		pane, onPane := a.paneAt(x, y)
		if onPane && a.isDoubleClick(x, y, pane.ID) {
			a.clearClicks()
			debugLog("double click pane=%d at %d,%d", pane.ID, x, y)
			_ = a.codec.Send(protocol.ActionTogglePaneZoom{PaneID: pane.ID})
			return
		}
		startedDrag := a.handlePress(x, y)
		if startedDrag || !onPane {
			a.clearClicks()
			return
		}
		a.selectArmed = true
		a.selectAnchorX, a.selectAnchorY = x, y
		a.pendingClick = paneClick{x: x, y: y, paneID: pane.ID, at: time.Now()}
	case pressed && a.mouseDown && a.newWindowArmed:
		// [+] press: swallow motion, never promote to a tab drag.
		// Release inside the button creates the window; elsewhere cancels.
		return
	case pressed && a.mouseDown && a.splitPaneArmed:
		// [⧉] press: swallow motion, never promote to a tab drag.
		// Release inside the button splits the active pane; elsewhere cancels.
		return
	case pressed && a.mouseDown && a.tabArmed:
		// A tab press becomes a reorder drag once the pointer leaves the
		// press cell. Leaving the status row cancels instead of selecting.
		if y != a.statusRow() || x < 0 || (a.frameCols > 0 && x >= a.frameCols) {
			a.cancelTabGesture()
			return
		}
		if x == a.tabAnchorX && y == a.tabAnchorY {
			return
		}
		slot := tabDropSlot(x, a.frame.Tabs)
		if !a.tabDragging {
			a.tabDragging = true
			a.tabSlot = slot
			debugLog("window drag start index=%d slot=%d at %d,%d", a.tabIndex, slot, x, y)
			_ = a.codec.Send(protocol.ActionWindowDragStart{Index: a.tabIndex, Slot: slot})
			return
		}
		if slot != a.tabSlot {
			a.tabSlot = slot
			debugLog("window drag update slot=%d at %d,%d", slot, x, y)
			_ = a.codec.Send(protocol.ActionWindowDragUpdate{Slot: slot})
		}
		return
	case pressed && a.mouseDown && a.selecting:
		// Selection drag in progress: extend it.
		_ = a.codec.Send(protocol.ActionSelectUpdate{X: x, Y: y})
		return
	case pressed && a.mouseDown && a.selectArmed:
		// A press inside a pane becomes a selection once the pointer
		// leaves the cell the press started in; until then it is a click.
		if x == a.selectAnchorX && y == a.selectAnchorY {
			return
		}
		a.selecting = true
		a.clearClicks()
		debugLog("selection start anchor %d,%d at %d,%d", a.selectAnchorX, a.selectAnchorY, x, y)
		_ = a.codec.Send(protocol.ActionSelectStart{X: a.selectAnchorX, Y: a.selectAnchorY})
		_ = a.codec.Send(protocol.ActionSelectUpdate{X: x, Y: y})
		return
	case pressed && a.mouseDown && a.dragging:
		// Drag in progress.
		axis := x
		if !a.dragVertical {
			axis = y
		}
		delta := axis - a.lastDragAxis
		if delta != 0 {
			debugLog("drag update splitter=%d delta=%d", a.dragID, delta)
			_ = a.codec.Send(protocol.ActionDragUpdate{Splitter: a.dragID, Delta: delta})
			a.lastDragAxis = axis
		}
		return
	case !pressed && a.mouseDown:
		// Release.
		a.mouseDown = false
		a.selectArmed = false
		a.selecting = false
		if a.newWindowArmed {
			if a.insideNewWindowButton(x, y) {
				debugLog("new window button click at %d,%d", x, y)
				_ = a.codec.Send(protocol.ActionNewWindow{})
			}
			a.clearTabPress()
			a.clearClicks()
			return
		}
		if a.splitPaneArmed {
			if a.insideSplitPaneButton(x, y) {
				debugLog("split pane button click at %d,%d", x, y)
				_ = a.codec.Send(protocol.ActionSplitAuto{})
			}
			a.clearTabPress()
			a.clearClicks()
			return
		}
		if a.tabArmed || a.tabDragging {
			onStatusRow := y == a.statusRow() && x >= 0 && (a.frameCols == 0 || x < a.frameCols)
			if a.tabDragging {
				if onStatusRow {
					a.tabSlot = tabDropSlot(x, a.frame.Tabs)
					debugLog("window drag end slot=%d at %d,%d", a.tabSlot, x, y)
					_ = a.codec.Send(protocol.ActionWindowDragEnd{Slot: a.tabSlot})
				} else {
					_ = a.codec.Send(protocol.ActionWindowDragCancel{})
				}
			} else if a.releaseInsideTab(x, y) {
				debugLog("status tab click index=%d", a.tabIndex)
				_ = a.codec.Send(protocol.ActionSelectWindow{Index: a.tabIndex})
			}
			a.clearTabPress()
			a.clearClicks()
			return
		} else if a.dragging {
			_ = a.codec.Send(protocol.ActionDragEnd{Splitter: a.dragID})
			a.dragging = false
			a.clearClicks()
		} else if !a.pendingClick.at.IsZero() {
			a.lastClick = a.pendingClick
			a.lastClick.at = time.Now()
			a.pendingClick = paneClick{}
		}
	}
}

func (a *attach) handlePaneMoveMouse(x, y int, buttons tcell.ButtonMask) {
	switch buttons {
	case tcell.ButtonSecondary:
		if !a.secondaryDown {
			a.secondaryDown = true
			a.clearClicks()
			if !a.outsideFrame(x, y) && y != a.statusRow() {
				if pane, ok := a.paneAt(x, y); ok {
					a.paneMove = &paneMoveGesture{paneID: pane.ID, anchorX: x, anchorY: y}
					// A floating overlay has overlapping rectangles. Only tab drops
					// are meaningful until the window returns to its split view.
					for _, tab := range a.frame.Tabs {
						if tab.Active && tab.Zoomed {
							return
						}
					}
					a.paneMove.panes = a.frame.Panes
				}
			}
			return
		}
		move := a.paneMove
		if move == nil || (!move.previewing && x == move.anchorX && y == move.anchorY) {
			return
		}
		target := a.paneMoveTarget(x, y)
		if !move.previewing || target != move.target {
			move.previewing, move.target = true, target
			debugLog("move pane preview pane=%d target=%v", move.paneID, target)
			_ = a.codec.Send(protocol.ActionMovePanePreview{PaneID: move.paneID, TargetWindow: target.window, TargetPane: target.pane})
		}
	case tcell.ButtonNone:
		a.secondaryDown = false
		if move := a.paneMove; move != nil && move.previewing {
			if target := a.paneMoveTarget(x, y); target.window != protocol.MoveTargetNone {
				a.paneMove = nil
				debugLog("move pane commit pane=%d target=%v", move.paneID, target)
				_ = a.codec.Send(protocol.ActionMovePaneCommit{PaneID: move.paneID, TargetWindow: target.window, TargetPane: target.pane})
				return
			}
		}
		a.cancelPaneMove()
	default:
		// A button chord interrupts the move. Wait for release before rearming.
		a.secondaryDown = true
		a.cancelPaneMove()
	}
}

func (a *attach) cancelPaneMove() {
	if move := a.paneMove; move != nil && move.previewing {
		debugLog("move pane cancel pane=%d", move.paneID)
		_ = a.codec.Send(protocol.ActionMovePaneCancel{})
	}
	a.paneMove = nil
}

func (a *attach) outsideFrame(x, y int) bool {
	return x < 0 || y < 0 || (a.frameCols > 0 && x >= a.frameCols) || (a.frameRows > 0 && y >= a.frameRows)
}

func (a *attach) paneMoveTarget(x, y int) dropTarget {
	if a.outsideFrame(x, y) {
		return dropTarget{window: protocol.MoveTargetNone}
	}
	if y == a.statusRow() {
		for _, tab := range a.frame.Tabs {
			if !tab.Active && !tab.Frozen && x >= tab.Start && x < tab.End {
				return dropTarget{window: tab.Index}
			}
		}
	} else {
		for _, p := range a.paneMove.panes {
			if p.ID != a.paneMove.paneID && paneRectContains(p, x, y) {
				return dropTarget{window: protocol.MoveTargetPane, pane: p.ID}
			}
		}
	}
	return dropTarget{window: protocol.MoveTargetNone}
}

func (a *attach) clearClicks() {
	a.pendingClick = paneClick{}
	a.lastClick = paneClick{}
}

// clearTabPress forgets a status-bar tab press (and any armed [+]/[⧉]
// button) without sending a message.
func (a *attach) clearTabPress() {
	a.tabArmed = false
	a.tabDragging = false
	a.tabIndex = 0
	a.tabAnchorX, a.tabAnchorY = 0, 0
	a.tabSlot = 0
	a.newWindowArmed = false
	a.newWindowAnchorX, a.newWindowAnchorY = 0, 0
	a.splitPaneArmed = false
	a.splitPaneAnchorX, a.splitPaneAnchorY = 0, 0
}

// cancelTabGesture abandons a status-bar tab press or drag. A promoted drag
// must tell the server to remove its insertion marker.
func (a *attach) cancelTabGesture() {
	if a.tabDragging {
		_ = a.codec.Send(protocol.ActionWindowDragCancel{})
	}
	a.clearTabPress()
}

// insideNewWindowButton reports whether the pointer is over the pinned-right
// [+] new-window button on the status row.
func (a *attach) insideNewWindowButton(x, y int) bool {
	if y != a.statusRow() {
		return false
	}
	if !a.frame.HasNewWindowButton {
		return false
	}
	return x >= a.frame.NewWindowStart && x < a.frame.NewWindowEnd
}

// insideSplitPaneButton reports whether the pointer is over the pinned-right
// [⧉] split-pane button on the status row, just left of the [+] button.
func (a *attach) insideSplitPaneButton(x, y int) bool {
	if y != a.statusRow() {
		return false
	}
	if !a.frame.HasSplitPaneButton {
		return false
	}
	return x >= a.frame.SplitPaneStart && x < a.frame.SplitPaneEnd
}

// releaseInsideTab reports whether the pointer ended over the tab that armed
// the press. A release elsewhere is a canceled click, not a window switch.
func (a *attach) releaseInsideTab(x, y int) bool {
	if y != a.statusRow() {
		return false
	}
	for _, tab := range a.frame.Tabs {
		if tab.Index == a.tabIndex && x >= tab.Start && x < tab.End {
			return true
		}
	}
	return false
}

// tabDropSlot maps a pointer x coordinate to an insertion boundary in the
// visible tab order. Dropping on the left half of a tab inserts before it;
// dropping on the right half inserts after it.
func tabDropSlot(x int, tabs []protocol.Tab) int {
	for i, tab := range tabs {
		mid := tab.Start + (tab.End-tab.Start)/2
		if x < mid {
			return i
		}
	}
	return len(tabs)
}

func (a *attach) isDoubleClick(x, y, paneID int) bool {
	c := a.lastClick
	if c.at.IsZero() || c.paneID != paneID || time.Since(c.at) > doubleClickInterval {
		return false
	}
	dx, dy := x-c.x, y-c.y
	if dx < 0 {
		dx = -dx
	}
	if dy < 0 {
		dy = -dy
	}
	return dx <= doubleClickSlop && dy <= doubleClickSlop
}

// paneAt returns the topmost pane hit target at (x, y). A zoomed pane's
// floating overlay takes priority over the split panes underneath it.
func (a *attach) paneAt(x, y int) (protocol.PaneRect, bool) {
	for _, p := range a.frame.Panes {
		if p.Zoomed && paneRectContains(p, x, y) {
			return p, true
		}
	}
	for _, p := range a.frame.Panes {
		if paneRectContains(p, x, y) {
			return p, true
		}
	}
	return protocol.PaneRect{}, false
}

func paneRectContains(p protocol.PaneRect, x, y int) bool {
	return x >= p.X && x < p.X+p.W && y >= p.Y && y < p.Y+p.H
}

// handlePress handles a fresh mouse press; reports whether it consumed the
// press or started a drag. A status-bar tab now arms a potential drag; the
// window is selected only on release if the pointer did not move. The
// pinned-right [+] button arms a click that creates a window on release.
// The pinned-right [⧉] button arms a click that splits the active pane on
// release.
func (a *attach) handlePress(x, y int) bool {
	// Status bar press: arm a click/reorder gesture on the tab under the
	// pointer. Do not switch windows yet; release decides between click and
	// drop. The [+] and [⧉] buttons are checked first and never arm a tab
	// drag.
	if y == a.statusRow() {
		if a.insideNewWindowButton(x, y) {
			a.newWindowArmed = true
			a.newWindowAnchorX, a.newWindowAnchorY = x, y
			return true
		}
		if a.insideSplitPaneButton(x, y) {
			a.splitPaneArmed = true
			a.splitPaneAnchorX, a.splitPaneAnchorY = x, y
			return true
		}
		for _, tab := range a.frame.Tabs {
			if x >= tab.Start && x < tab.End {
				a.tabArmed = true
				a.tabDragging = false
				a.tabIndex = tab.Index
				a.tabAnchorX, a.tabAnchorY = x, y
				a.tabSlot = tabDropSlot(x, a.frame.Tabs)
				return true
			}
		}
		return true
	}
	// Border drag: grab the splitter cell itself (clicking the adjacent pane
	// must focus it instead of starting a drag).
	debugLog("press at %d,%d; %d splitters", x, y, len(a.frame.Splitters))
	for _, sp := range a.frame.Splitters {
		var onBorder bool
		if sp.Vertical {
			onBorder = x == sp.X && y >= sp.Y && y < sp.Y+sp.Len
		} else {
			onBorder = y == sp.Y && x >= sp.X && x < sp.X+sp.Len
		}
		if !onBorder {
			continue
		}
		a.dragging = true
		a.dragID = sp.ID
		a.dragVertical = sp.Vertical
		if sp.Vertical {
			a.lastDragAxis = x
		} else {
			a.lastDragAxis = y
		}
		debugLog("drag start splitter=%d vertical=%v at %d", sp.ID, sp.Vertical, a.lastDragAxis)
		_ = a.codec.Send(protocol.ActionDragStart{Splitter: sp.ID})
		return true
	}
	// Otherwise: focus the pane under the cursor.
	_ = a.codec.Send(protocol.ActionFocus{X: x, Y: y})
	return false
}
