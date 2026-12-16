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

// Only session navigation and the thaw command are available in a frozen window.
func frozenWindowBinding(seq string) bool {
	switch seq {
	case "f", "c", "n", "p", "l", "S", "?", "d", "`":
		return true
	}
	return len(seq) == 1 && seq[0] >= '0' && seq[0] <= '9'
}

// Drop pane-local modes before composing the frozen view. A peer may have
// frozen the window or navigated here while these interactions were open.
func (c *clientConn) cancelFrozenWindowInteractions() {
	c.drag = nil
	c.paneMove = nil
	c.windowDrag = nil
	c.selection = nil
	for _, kind := range []overlayKind{overlayCopy, overlayPaneNumbers, overlayConfirm} {
		if overlayFor(kind).active(&c.clientView) {
			c.closeOverlay(kind)
		}
	}
	c.clearRepeat()
	if c.menu != menuNone && c.menu != menuHelp && c.menu != menuSessions {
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

func (s *Server) blocksFrozenSessionAction(c *clientConn, action string) bool {
	if !s.hasFrozenWindow() {
		return false
	}
	if c != nil {
		c.enqueue(protocol.Notice{Text: "qmm: thaw frozen windows before " + action})
	}
	return true
}

func (s *Server) blocksInteractiveShutdown(c *clientConn) bool {
	return s.blocksFrozenSessionAction(c, "closing the session")
}

func (s *Server) blocksInteractiveRestart(c *clientConn) bool {
	return s.blocksFrozenSessionAction(c, "restarting the session")
}
