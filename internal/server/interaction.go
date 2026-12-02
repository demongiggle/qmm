package server

import "github.com/demongiggle/qmm/internal/protocol"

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

// routeOverlay applies input precedence for one attachment. A handled action
// is consumed even if it dismisses a menu. Lifecycle messages bypass this path.
func (s *Server) routeOverlay(c *clientConn, msg any) bool {
	input, keyboard := msg.(protocol.Input)
	wheel, scrolling := msg.(protocol.ActionWheel)
	route := func(key func(*clientConn, []byte), dismiss func(*clientConn)) bool {
		if keyboard {
			c.clearRepeat()
			key(c, input.Data)
		} else if dismiss != nil {
			dismiss(c)
		}
		return true
	}
	routeMenu := func(key func(*clientConn, []byte), dismiss func(*clientConn)) bool {
		if scrolling {
			s.scrollMenu(c, clampInt(wheel.Delta, -20, 20)*wheelStepLines)
			return true
		}
		return route(key, dismiss)
	}

	// Copy mode owns its pane's keys; a recovery warning blocks all gestures,
	// including a click that would otherwise leave copy mode.
	if !keyboard && c.configWarningOpen {
		return true
	}
	if st := c.copyMode; st != nil && st.open {
		if keyboard {
			return route(s.handleCopyModeInput, nil)
		}
		if s.copyModeConsumesAction(c, msg) {
			return true
		}
		if scrolling {
			return false // scroll the copy view above any pending menu
		}
	}
	if c.configWarningOpen {
		return route(s.handleConfigWarningInput, nil)
	}
	if c.confirmOpen {
		return route(s.handleShutdownConfirmInput, nil)
	}
	_, sessionRefresh := msg.(sessionListResult)
	if c.menu == menuSessions && !sessionRefresh {
		return routeMenu(s.handleSessionsMenuInput, s.closeSessionsMenu)
	}
	if c.menu == menuLayouts {
		return routeMenu(s.handleLayoutsMenuInput, s.closeLayoutsMenu)
	}
	if c.menu == menuPasteHistory && !sessionRefresh {
		return routeMenu(s.handlePasteHistoryInput, s.closePasteHistory)
	}
	if c.menu == menuSettings {
		return routeMenu(s.handleSettingsInput, s.closeSettings)
	}
	if keyboard && s.displayPanesExpired(c) {
		s.expireDisplayPanesFor(c)
	}
	if c.displayPanesOpen {
		return route(s.handleDisplayPanesInput, s.closeDisplayPanes)
	}
	if c.paneMove != nil && c.paneMove.mode == paneMoveKeyboard {
		return route(s.handleMovePaneInput, s.closeMovePane)
	}
	// Numeric window jumps consume individual digits in handlePaneInput.
	if !keyboard && c.windowGotoOpen {
		s.closeWindowGoto(c)
		return true
	}
	if c.menu == menuHelp {
		return routeMenu(s.handleHelpInput, s.closeHelp)
	}
	return false
}

func (s *Server) scrollMenu(c *clientConn, delta int) {
	if delta == 0 || s.cols < minCols || s.rows < minRows {
		return
	}
	var moved bool
	switch c.menu {
	case menuHelp:
		_, maxTop := helpScrollMetrics(s.cols, s.rows)
		s.helpScroll(c, delta, maxTop)
		return
	case menuSettings:
		view := s.settingsSyncView(c)
		moved = scrollMenuRows(view.lines, view.contentRows, 0, delta, &c.settingsTop, &c.settingsCursor, func(line settingsLine) int {
			if line.option {
				return line.cursor
			}
			return -1
		})
	case menuSessions:
		if c.sessionsNaming {
			return
		}
		view := buildSessionsMenuView(s.cols, s.rows, c.sessionsCursor, c.sessionsTop, c.sessionsList, false, "")
		moved = scrollMenuRows(view.lines, view.contentRows, 0, delta, &c.sessionsTop, &c.sessionsCursor, func(line sessionsMenuLine) int {
			return line.itemIdx
		})
	case menuLayouts:
		if c.layoutsNaming || c.layoutsConfirmOverwrite != "" || c.layoutsConfirmDelete != "" {
			return
		}
		view := buildLayoutsMenuView(s.cols, s.rows, c.layoutsCursor, c.layoutsTop, c.layoutsList, false, "", c.layoutsError, c.layoutsMessage)
		moved = scrollMenuRows(view.lines, view.contentRows, view.statusRows, delta, &c.layoutsTop, &c.layoutsCursor, func(line layoutsMenuLine) int {
			return line.itemIdx
		})
	case menuPasteHistory:
		height := menuContentRows(s.cols, s.rows, compactMenuWidth, compactMenuHeight)
		top := clampInt(c.pasteTop+delta, 0, max(0, len(c.pasteEntries)-height))
		if top != c.pasteTop {
			c.pasteTop = top
			c.pasteCursor = clampInt(c.pasteCursor, top, min(len(c.pasteEntries), top+height)-1)
			moved = true
		}
	}
	if moved {
		c.forceFull = true
		s.broadcast()
	}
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
