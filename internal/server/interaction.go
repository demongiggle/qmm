package server

import (
	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/termkeys"
)

// cancelInterruptedGestures runs even for resize, detach and shutdown.
func (s *Server) cancelInterruptedGestures(c *clientConn, msg any) {
	s.cancelInterruptedDrag(c, msg)
	s.cancelInterruptedPaneMove(c, msg)
	s.cancelInterruptedWindowDrag(c, msg)
	// A mouse selection is not modal: only the messages that extend it (drag
	// updates, wheel steps, and the input that may carry the copy key) keep it
	// alive. Anything else — focus, window switch, split, resize, detach —
	// cancels the selection first and then runs normally.
	if c.selection != nil && !selectionKeepsAlive(msg) {
		s.clearSelection(c)
	}
	if c.copyDragPaneID != 0 {
		switch msg.(type) {
		case protocol.ActionSelectStart, protocol.ActionSelectUpdate:
		default:
			if st := c.copyModeFor(c.copyDragPaneID); st != nil {
				st.mouseDrag = false
			}
			c.copyDragPaneID = 0
		}
	}
}

func (s *Server) handleInput(c *clientConn, data []byte) {
	// A pending mouse selection intercepts exactly one key: the configured
	// copy key. Every other key returns to the live pane first, so typing,
	// prefix chords and detach all keep working while a selection is visible.
	if c.selection != nil {
		if s.sess != nil && string(data) == copyKeySequence(s.sess.opts()) {
			// The copy key is a keystroke of its own: it consumes a pending
			// prefix instead of leaving the next key to continue the chord.
			c.prefixArmed = false
			c.prefixBuf = nil
			c.clearRepeat()
			s.copyMouseSelection(c)
			return
		}
		s.clearSelection(c)
	}
	if !s.routeOverlay(c, protocol.Input{Data: data}) {
		s.handlePaneInput(c, data)
	}
}

func (s *Server) handleKeyEvent(c *clientConn, ev protocol.KeyEvent) {
	if c.selection != nil {
		if s.sess != nil && ev == copyKeyEvent(s.sess.opts()) {
			c.prefixArmed = false
			c.prefixBuf = nil
			c.clearRepeat()
			s.copyMouseSelection(c)
			return
		}
		s.clearSelection(c)
	}
	if overlay := c.frontOverlay(); overlay != nil && overlay.key != nil {
		if s.routeOverlay(c, protocol.Input{Data: termkeys.EncodeWire(ev)}) {
			return
		}
	}
	s.handlePaneKeyEvent(c, ev)
}

func (s *Server) handlePaste(c *clientConn, data []byte) {
	if len(data) == 0 {
		return
	}
	for _, overlay := range overlays {
		if !overlay.active(&c.clientView) {
			continue
		}
		if overlay.expire != nil && overlay.expire(s, c) {
			continue
		}
		if overlay.key != nil {
			if overlay.kind == overlayWindowRename {
				s.handleWindowRenamePaste(c, data)
				return
			}
			// Swallow pastes while a modal overlay owns keyboard input so
			// pasted text cannot leak into hidden panes or confirm dialogs.
			return
		}
	}
	if s.focusedCopyMode(c) != nil {
		return
	}
	if c.windowGotoOpen {
		s.commitWindowGoto(c)
	}
	c.prefixArmed = false
	c.prefixBuf = nil
	c.clearRepeat()
	s.writePanePaste(c, normalizePasteNewlines(data))
}

func (s *Server) scrollHelpOverlay(c *clientConn, delta int) bool {
	_, maxTop := helpScrollMetrics(s.cols, s.rows)
	s.helpScroll(c, delta, maxTop)
	return false // helpScroll renders its own update.
}

func (s *Server) scrollSettingsOverlay(c *clientConn, delta int) bool {
	view := s.settingsSyncView(c)
	return scrollMenuRows(view.lines, view.contentRows, 0, delta, &c.settingsTop, &c.settingsCursor, func(line settingsLine) int {
		if line.option {
			return line.cursor
		}
		return -1
	})
}

func (s *Server) scrollSessionsOverlay(c *clientConn, delta int) bool {
	if c.sessionsNaming {
		return false
	}
	view := buildSessionsMenuView(s.cols, s.rows, c.sessionsCursor, c.sessionsTop, c.sessionsList, false, "")
	return scrollMenuRows(view.lines, view.contentRows, 0, delta, &c.sessionsTop, &c.sessionsCursor, func(line sessionsMenuLine) int {
		return line.itemIdx
	})
}

func (s *Server) scrollLayoutsOverlay(c *clientConn, delta int) bool {
	if c.layoutsPending || c.layoutsNaming || c.layoutsConfirmOverwrite != "" || c.layoutsConfirmDelete != "" {
		return false
	}
	view := buildLayoutsMenuView(s.cols, s.rows, c.layoutsCursor, c.layoutsTop, c.layoutsList, false, "", c.layoutsError, c.layoutsMessage)
	return scrollMenuRows(view.lines, view.contentRows, view.statusRows, delta, &c.layoutsTop, &c.layoutsCursor, func(line layoutsMenuLine) int {
		return line.itemIdx
	})
}

func (s *Server) scrollPasteHistoryOverlay(c *clientConn, delta int) bool {
	height := menuContentRows(s.cols, s.rows, compactMenuWidth, compactMenuHeight)
	top := clampInt(c.pasteTop+delta, 0, max(0, len(c.pasteEntries)-height))
	if top == c.pasteTop {
		return false
	}
	c.pasteTop = top
	c.pasteCursor = clampInt(c.pasteCursor, top, min(len(c.pasteEntries), top+height)-1)
	return true
}

// scrollMenuRows moves the viewport by display rows, including headings and
// spacers. If the selection scrolls out of view, select the nearest visible item.
func scrollMenuRows[Row any](lines []Row, height, statusRows, delta int, top, cursor *int, itemIndex func(Row) int) bool {
	nextTop := clampInt(*top+delta, 0, max(0, len(lines)-height))
	if nextTop == *top {
		return false
	}
	*top = nextTop
	// Leave room for the status rows that the layouts view tracks below its cursor.
	end := min(len(lines), nextTop+height-statusRows)
	nextCursor := *cursor
	for _, line := range lines[nextTop:end] {
		item := itemIndex(line)
		if item < 0 {
			continue
		}
		nextCursor = item
		if item >= *cursor {
			break
		}
	}
	*cursor = nextCursor
	return true
}
