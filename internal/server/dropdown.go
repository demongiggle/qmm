package server

import (
	"github.com/demongiggle/qmm/internal/layout"
	"github.com/demongiggle/qmm/internal/protocol"
)

// dropdownState owns the session's global drop-down terminal panel. The pane
// lives independently of windows so its shell, cwd, output, and scrollback
// persist across window switches and hide/show toggles.
type dropdownState struct {
	pane *pane
	open bool
}

// dropdownRects computes the top-attached 3-sided drawer's outer border
// rectangle and inner terminal content rectangle within the pane content area.
// Left and right sides leave marginPct% of cols; height occupies heightPct% of
// rows (the content area above the status bar).
func dropdownRects(cols, rows, heightPct, marginPct int) (outer, inner layout.Rect) {
	if cols < 1 || rows < 1 {
		return layout.Rect{}, layout.Rect{}
	}
	margin := (cols*marginPct + 50) / 100
	if margin < 0 {
		margin = 0
	}
	// Reserve at least 4 columns (2 border + 2 content) when space allows.
	if maxMargin := (cols - 4) / 2; maxMargin >= 0 && margin > maxMargin {
		margin = maxMargin
	} else if maxMargin < 0 {
		margin = 0
	}
	outerW := max(1, cols-2*margin)

	outerH := (rows*heightPct + 50) / 100
	minH := min(rows, 3)
	outerH = clampInt(outerH, minH, rows)

	outer = layout.Rect{X: margin, Y: 0, W: outerW, H: outerH}
	inner = outer
	if outer.W > 2 {
		inner.X = outer.X + 1
		inner.W = outer.W - 2
	}
	if outer.H > 1 {
		inner.H = outer.H - 1
	}
	return outer, inner
}

func (s *Server) dropdownOpen() bool {
	return s != nil && s.sess != nil && s.sess.dropdown.open && s.sess.dropdown.pane != nil
}

func (s *Server) dropdownRects() (outer, inner layout.Rect) {
	area := s.contentRect()
	opts := s.sess.opts()
	return dropdownRects(area.W, area.H, opts.dropdownHeightPercent(), opts.dropdownMarginPercent())
}

func (s *Server) isStopping() bool {
	if s == nil || s.stopping == nil {
		return false
	}
	select {
	case <-s.stopping:
		return true
	default:
		return false
	}
}

func (s *Server) relayoutDropdown() {
	if s.sess == nil || s.sess.dropdown.pane == nil || s.isStopping() {
		return
	}
	_, inner := s.dropdownRects()
	resizePane(s.sess.dropdown.pane, max(1, inner.W), max(1, inner.H))
}

// hideDropdown hides the drop-down panel while keeping its shell alive. It
// reports whether the panel was open.
func (s *Server) hideDropdown() bool {
	if s == nil || s.sess == nil || !s.sess.dropdown.open {
		return false
	}
	s.sess.dropdown.open = false
	s.needFull = true
	return true
}

// toggleDropdown shows or hides the session-wide drop-down panel. The panel's
// shell is lazily spawned on first open and kept alive while hidden.
func (s *Server) toggleDropdown(c *clientConn) {
	if s.sess == nil {
		return
	}
	if s.hideDropdown() {
		s.broadcast()
		return
	}
	_, inner := s.dropdownRects()
	if s.sess.dropdown.pane == nil {
		p, err := s.sess.spawnPane(s.sess.activePaneCWD(), max(1, inner.W), max(1, inner.H))
		if err != nil {
			if c != nil {
				c.enqueue(protocol.Notice{Text: "qmm: could not open drop-down panel"})
			}
			return
		}
		s.sess.dropdown.pane = p
	}
	s.sess.dropdown.open = true
	for cli := range s.clients {
		cli.cancelDropdownBackgroundInteractions()
	}
	s.relayout()
	s.needFull = true
	s.broadcast()
}

// cancelDropdownBackgroundInteractions clears transient gestures and
// window-scoped overlays that must not stay active underneath the drop-down
// panel.
func (c *clientConn) cancelDropdownBackgroundInteractions() {
	c.drag = nil
	c.paneMove = nil
	c.windowDrag = nil
	c.selection = nil
	c.clearRepeat()
	for _, kind := range []overlayKind{overlayPaneNumbers, overlayMovePane, overlayWindowGoto, overlayWindowRename} {
		if overlayFor(kind).active(&c.clientView) {
			c.closeOverlay(kind)
		}
	}
	if c.confirmOpen && c.confirmMode == confirmClosePane {
		c.closeOverlay(overlayConfirm)
	}
	if c.menu == menuLayouts || c.menu == menuSessions {
		c.closeOverlay(c.menu)
	}
	c.forceFull = true
}

// dropdownAllowedBinding reports which prefix chords remain active while the
// drop-down panel has focus. Window- and pane-switching bindings pass through
// (and fold the panel on switch); split, creation, and layout-editing commands
// remain blocked until the panel is hidden.
func dropdownAllowedBinding(seq string) bool {
	switch seq {
	case "`", "\x01", "[", "]", "=", "s", "?", "d", "&", "R", "n", "p", "l", "o":
		return true
	}
	return len(seq) == 1 && seq[0] >= '0' && seq[0] <= '9'
}

// dropdownFocusTarget reports the underlying pane ID at screen cell (x, y)
// when the drop-down panel is open and (x, y) lies outside the panel's outer
// border on an editable (non-frozen) window.
func (s *Server) dropdownFocusTarget(x, y int) (int, bool) {
	if !s.dropdownOpen() {
		return 0, false
	}
	w := s.activeWindow()
	if w == nil || w.frozen {
		return 0, false
	}
	outer, _ := s.dropdownRects()
	if outer.Contains(x, y) {
		return 0, false
	}
	for id, r := range s.windowPaneRects() {
		if r.Contains(x, y) {
			return id, true
		}
	}
	return 0, false
}

// dropdownConsumesAction blocks pointer and multiplexer actions that would act
// on underlying panes or edit layouts while the drop-down panel is open. Wheel
// scrolling, mouse text selection inside the panel, window switching, pane
// cycling, and clicking an exposed underlying pane pass through.
func (s *Server) dropdownConsumesAction(c *clientConn, action any) bool {
	if !s.dropdownOpen() {
		return false
	}
	switch msg := action.(type) {
	case protocol.ActionWheel, protocol.ActionSelectWindow, protocol.ActionNextWindow, protocol.ActionPrevWindow, protocol.ActionCyclePane:
		return false
	case protocol.ActionFocus:
		_, ok := s.dropdownFocusTarget(msg.X, msg.Y)
		return !ok
	case protocol.ActionSelectStart:
		_, inner := s.dropdownRects()
		return !inner.Contains(msg.X, msg.Y)
	case protocol.ActionSelectUpdate:
		return c.selection == nil && c.copyDragPaneID == 0 && s.focusedCopyMode(c) == nil
	default:
		return true
	}
}

// drawDropdown paints the 3-sided top-attached drop-down panel over the base
// layout and restricts pane hit targets to the panel while keeping status-bar
// window tabs clickable for switching windows.
func (c *compositor) drawDropdown(frame *protocol.Frame, setCell func(x, y int, ch rune, fg, bg int32, style uint8), setPaneCell copyCellSetter, s *session, opts *settingsState, area layout.Rect) {
	p := s.dropdown.pane
	if !s.dropdown.open || p == nil {
		return
	}
	outer, inner := dropdownRects(area.W, area.H, opts.dropdownHeightPercent(), opts.dropdownMarginPercent())
	if outer.W < 1 || outer.H < 1 {
		return
	}
	bg := c.chrome.background
	activeColor := c.chrome.activeBorder

	for y := outer.Y; y < outer.Bottom(); y++ {
		for x := outer.X; x < outer.Right(); x++ {
			setCell(x, y, ' ', c.chrome.text, bg, 0)
		}
	}

	selected := c.selection != nil && c.selection.paneID == p.id && c.selection.rect == inner
	copySt := c.copyModeFor(p.id)
	if copySt != nil {
		c.drawCopyMode(setPaneCell, copySt, inner, true)
	} else if selected {
		c.drawSelection(setPaneCell, c.selection, inner)
	} else {
		blitPane(setPaneCell, p, inner, &c.chrome)
	}
	cur := p.vtCursor()
	frame.CursorX = inner.X + clampInt(cur.x, 0, max(0, inner.W-1))
	frame.CursorY = inner.Y + clampInt(cur.y, 0, max(0, inner.H-1))
	frame.CursorVisible = cur.visible && !selected && copySt == nil

	x0, y0 := outer.X, outer.Y
	x1, y1 := outer.Right()-1, outer.Bottom()-1
	if outer.W > 2 {
		for y := y0; y < y1; y++ {
			setCell(x0, y, '│', activeColor, bg, 0)
			setCell(x1, y, '│', activeColor, bg, 0)
		}
	}
	if outer.H > 1 {
		for x := x0; x <= x1; x++ {
			setCell(x, y1, boxChar(x, x0, x1, '└', '─', '┘'), activeColor, bg, 0)
		}
		if labelWidth := x1 - x0 - 3; labelWidth > 0 {
			const label = " Drop-down · C-a ` "
			putHelpText(setCell, x0+2, y1, labelWidth, fitHelpText(label, labelWidth), activeColor, bg, protocol.StyleBold)
		}
	}

	frame.Splitters = nil
	frame.HasNewWindowButton = false
	frame.NewWindowStart, frame.NewWindowEnd = 0, 0
	frame.Panes = []protocol.PaneRect{{
		ID: p.id, Number: 0,
		X: inner.X, Y: inner.Y, W: inner.W, H: inner.H,
		Active: true, Zoomed: true,
	}}
}
