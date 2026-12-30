package server

import "github.com/demongiggle/qmm/internal/protocol"

func (s *Server) activeWindowFrozen() bool {
	if s.sess == nil {
		return false
	}
	w := s.activeWindow()
	return w != nil && w.frozen
}

func (s *Server) toggleWindowFreeze(_ *clientConn) {
	w := s.activeWindow()
	if w == nil {
		return
	}
	w.frozen = !w.frozen
	s.needFull = true
	s.broadcast()
}

// Session navigation, thaw, read-only copy/scrollback, and non-mutating menus
// remain available in a frozen window.
func frozenWindowBinding(seq string) bool {
	switch seq {
	case "f", "c", "n", "p", "l", "S", "L", "s", "[", "?", "d", "`":
		return true
	}
	return len(seq) == 1 && seq[0] >= '0' && seq[0] <= '9'
}

// Drop mutating pane-local modes before composing the frozen view. A peer may
// have frozen the window or navigated here while these interactions were open.
func (c *clientConn) cancelFrozenWindowInteractions() {
	c.drag = nil
	c.paneMove = nil
	c.windowDrag = nil
	for _, kind := range []overlayKind{overlayPaneNumbers, overlayConfirm, overlayWindowRename} {
		if overlayFor(kind).active(&c.clientView) {
			c.closeOverlay(kind)
		}
	}
	c.clearRepeat()
	switch c.menu {
	case menuNone, menuHelp, menuSessions, menuSettings, menuLayouts:
	default:
		c.closeOverlay(c.menu)
	}
}

func (s *Server) hasFrozenWindow() bool {
	if s == nil || s.sess == nil {
		return false
	}
	for _, w := range s.sess.windows.ordered {
		if w != nil && w.frozen {
			return true
		}
	}
	return false
}

const (
	frozenWarningTitle = " FROZEN WINDOWS "
	frozenWarningHint  = "q/Esc/Enter: dismiss"
)

// showFrozenWarning assigns a blocking, client-local warning dialog
// explaining that a session-wide operation cannot run while any window is
// frozen. The operation never runs from here; thawing manually is required.
func (s *Server) showFrozenWarning(c *clientConn, action string) {
	if c == nil {
		return
	}
	c.frozenWarningText = action
	c.openOverlay(overlayFrozenWarning)
	c.forceFull = true
	s.broadcast()
}

func (s *Server) closeFrozenWarning(c *clientConn) {
	if !c.frozenWarningOpen {
		return
	}
	c.closeOverlay(overlayFrozenWarning)
	c.forceFull = true
	s.broadcast()
}

func (s *Server) handleFrozenWarningInput(c *clientConn, data []byte) {
	switch string(data) {
	case "q", "Q", "\x1b", "\x03", "\r", "\n":
		s.closeFrozenWarning(c)
	default:
		c.enqueue(protocol.Notice{Text: "qmm: dismiss frozen-window warning"})
	}
}

func frozenWarningLines(action string) []string {
	if action == "" {
		action = "closing the session"
	}
	return []string{
		"Cannot " + action + ":",
		"thaw frozen windows before " + action + ".",
		"Press Ctrl-a f on the frozen window to thaw it.",
		frozenWarningHint,
	}
}

// drawFrozenWarning renders an opaque modal above every other overlay,
// mirroring drawConfigWarning. It clears pane/tab hit targets so mouse
// input cannot reach the session underneath while it is open.
func (c *compositor) drawFrozenWarning(frame *protocol.Frame, setCell helpSetCell, cols, rows int, action string) {
	frame.CursorVisible = false
	frame.CursorX, frame.CursorY = 0, 0
	frame.Panes = nil
	frame.Splitters = nil
	frame.Tabs = nil
	frame.HasNewWindowButton = false
	frame.NewWindowStart, frame.NewWindowEnd = 0, 0

	for y := 0; y < max(0, rows-statusRows); y++ {
		for x := 0; x < cols; x++ {
			setCell(x, y, ' ', c.chrome.help.muted, c.chrome.help.backdrop, 0)
		}
	}

	lines := frozenWarningLines(action)
	x0, y0, x1, y1 := confirmBox(cols, rows, len(lines))
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			setCell(x, y, ' ', c.chrome.help.fg, c.chrome.help.panelBG, 0)
		}
	}
	drawConfirmFrame(setCell, x0, y0, x1, y1, c.chrome.help.panelBG, c.chrome.tooSmall)

	titleWidth := max(0, x1-x0-3)
	putHelpText(setCell, x0+2, y0, titleWidth, frozenWarningTitle, c.chrome.tooSmall, c.chrome.help.panelBG, protocol.StyleBold)

	width := max(0, x1-x0-3)
	bodyY := y0 + 2
	if y1-y0 < 6 {
		bodyY = y0 + 1
	}
	for i, line := range lines {
		y := bodyY + i
		if y >= y1 {
			break
		}
		if i == len(lines)-1 {
			putHelpSpans(setCell, x0+2, y, width, []helpSpan{
				keySpan("q/Esc/Enter"),
				textSpan(": dismiss"),
			}, c.chrome.help)
			continue
		}
		fg, style := c.chrome.help.fg, uint8(0)
		if i == 0 {
			fg, style = c.chrome.tooSmall, protocol.StyleBold
		}
		putHelpText(setCell, x0+2, y, width, fitHelpText(line, width), fg, c.chrome.help.panelBG, style)
	}
}

// frozenSessionWarningAction maps a blocked binding in a frozen active
// window to the session-wide operation it would have run, if any. Only
// shutdown, restart, and killing the last pane warn; every other blocked
// chord stays silent.
func (s *Server) frozenSessionWarningAction(seq string) (string, bool) {
	switch seq {
	case "&":
		return "closing the session", true
	case "R":
		return "restarting the session", true
	case "x":
		if s == nil || s.sess == nil {
			return "", false
		}
		w := s.activeWindow()
		if w == nil {
			return "", false
		}
		if s.isLastPane(w.activePane) {
			return "closing the session", true
		}
	}
	return "", false
}

func (s *Server) blocksFrozenSessionAction(c *clientConn, action string) bool {
	if !s.hasFrozenWindow() {
		return false
	}
	if c != nil {
		s.showFrozenWarning(c, action)
	}
	return true
}

func (s *Server) blocksInteractiveShutdown(c *clientConn) bool {
	return s.blocksFrozenSessionAction(c, "closing the session")
}

func (s *Server) blocksInteractiveRestart(c *clientConn) bool {
	return s.blocksFrozenSessionAction(c, "restarting the session")
}
