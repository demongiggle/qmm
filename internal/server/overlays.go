package server

import (
	"time"

	"github.com/demongiggle/qmm/internal/protocol"
)

type overlayDefinition struct {
	kind    overlayKind
	active  func(*clientView) bool
	enter   func(*clientView)
	leave   func(*clientView)
	key     func(*Server, *clientConn, []byte)
	expire  func(*Server, *clientConn) bool
	pointer func(*Server, *clientConn, any) bool
	dismiss func(*Server, *clientConn)
	draw    func(overlayFrame)
	scroll  func(*Server, *clientConn, int) bool
	suspend func(overlayKind) bool
	panel   bool
}

type overlayFrame struct {
	view    compositor
	session *session
	frame   *protocol.Frame
	canvas  *cellCanvas
}

var overlays []overlayDefinition

func init() {
	// Highest precedence first. Input and composition choose from this list.
	overlays = []overlayDefinition{
		{
			kind:   overlayCopy,
			active: func(v *clientView) bool { return v.copyMode != nil && v.copyMode.open },
			leave: func(v *clientView) {
				if v.copyMode != nil {
					v.copyMode.open = false
					v.copyMode = nil
					if v.windowGotoOpen {
						v.closeOverlay(overlayWindowGoto)
					}
					if v.displayPanesOpen {
						v.closeOverlay(overlayPaneNumbers)
					}
				}
			},
			key: (*Server).handleCopyModeInput,
			pointer: func(s *Server, c *clientConn, msg any) bool {
				// Recovery warnings keep blocking gestures beneath the copy view.
				return c.configWarningOpen || s.copyModeConsumesAction(c, msg)
			},
			draw:    func(f overlayFrame) { f.view.drawCopyMode(f.canvas.setCell, f.view.copyMode) },
			suspend: func(kind overlayKind) bool { return kind == menuSessions },
		},
		{
			kind:   overlayWarning,
			active: func(v *clientView) bool { return v.configWarningOpen },
			enter:  func(v *clientView) { v.configWarningOpen = true },
			leave: func(v *clientView) {
				v.configWarningOpen = false
				v.configWarning = configWarning{}
			},
			key:   (*Server).handleConfigWarningInput,
			panel: true,
			draw: func(f overlayFrame) {
				f.view.drawConfigWarning(f.frame, f.canvas.set, f.frame.Cols, f.frame.Rows, f.view.configWarning)
			},
			suspend: func(kind overlayKind) bool { return kind != menuLayouts && kind != overlayWindowGoto },
		},
		{
			kind:   overlayFrozenWarning,
			active: func(v *clientView) bool { return v.frozenWarningOpen },
			enter:  func(v *clientView) { v.frozenWarningOpen = true },
			leave: func(v *clientView) {
				v.frozenWarningOpen = false
				v.frozenWarningText = ""
			},
			key:   (*Server).handleFrozenWarningInput,
			panel: true,
			draw: func(f overlayFrame) {
				f.view.drawFrozenWarning(f.frame, f.canvas.set, f.frame.Cols, f.frame.Rows, f.view.frozenWarningText)
			},
		},
		{
			kind:   overlayConfirm,
			active: func(v *clientView) bool { return v.confirmOpen },
			enter:  func(v *clientView) { v.confirmOpen = true },
			leave: func(v *clientView) {
				v.confirmOpen = false
				v.confirmMode = confirmShutdown
				v.confirmPaneID = 0
				v.confirmProcessName = ""
			},
			key:   (*Server).handleConfirmInput,
			panel: true,
			draw: func(f overlayFrame) {
				f.view.drawConfirm(f.frame, f.canvas.set, f.frame.Cols, f.frame.Rows)
			},
		},
		menuOverlay(menuHelp, (*Server).handleHelpInput, (*Server).closeHelp, (*Server).scrollHelpOverlay, func(f overlayFrame) {
			f.view.drawHelp(f.frame, f.canvas.set, f.frame.Cols, f.frame.Rows)
		}),
		menuOverlay(menuSessions, (*Server).handleSessionsMenuInput, (*Server).closeSessionsMenu, (*Server).scrollSessionsOverlay, func(f overlayFrame) {
			f.view.drawSessionsMenu(f.frame, f.canvas.set, f.frame.Cols, f.frame.Rows, f.session.sessionName())
		}),
		menuOverlay(menuLayouts, (*Server).handleLayoutsMenuInput, (*Server).closeLayoutsMenu, (*Server).scrollLayoutsOverlay, func(f overlayFrame) {
			f.view.drawLayoutsMenu(f.frame, f.canvas.set, f.frame.Cols, f.frame.Rows, nextLayoutName(f.view.layoutsList))
		}),
		menuOverlay(menuPasteHistory, (*Server).handlePasteHistoryInput, (*Server).closePasteHistory, (*Server).scrollPasteHistoryOverlay, func(f overlayFrame) {
			f.view.drawPasteHistory(f.frame, f.canvas.set, f.frame.Cols, f.frame.Rows)
		}),
		menuOverlay(menuSettings, (*Server).handleSettingsInput, (*Server).closeSettings, (*Server).scrollSettingsOverlay, func(f overlayFrame) {
			f.view.drawSettings(f.frame, f.canvas.set, f.frame.Cols, f.frame.Rows, f.session.opts())
		}),
		{
			kind:    overlayPaneNumbers,
			suspend: func(kind overlayKind) bool { return kind == overlayCopy },
			active:  func(v *clientView) bool { return v.displayPanesOpen },
			enter:   func(v *clientView) { v.displayPanesOpen = true },
			leave: func(v *clientView) {
				v.displayPanesOpen = false
				v.displayPanesInput = ""
				v.displayPanesDeadline = time.Time{}
			},
			key: (*Server).handleDisplayPanesInput,
			expire: func(s *Server, c *clientConn) bool {
				if !s.displayPanesExpired(c) {
					return false
				}
				s.expireDisplayPanesFor(c)
				return true
			},
			dismiss: (*Server).closeDisplayPanes,
			draw: func(f overlayFrame) {
				f.view.drawDisplayPanes(f.frame, f.canvas.set, f.frame.Cols, f.frame.Rows, f.session.opts().showClock())
			},
		},
		{
			// The move preview changes the base frame's geometry.
			kind:    overlayMovePane,
			active:  func(v *clientView) bool { return v.paneMove != nil && v.paneMove.mode == paneMoveKeyboard },
			leave:   func(v *clientView) { v.paneMove = nil },
			key:     (*Server).handleMovePaneInput,
			dismiss: (*Server).closeMovePane,
		},
		{
			// Numeric jumps consume a byte stream in the normal key parser.
			kind:   overlayWindowGoto,
			active: func(v *clientView) bool { return v.windowGotoOpen },
			// Keep the snapshot until the jump actually changes windows.
			suspend: func(kind overlayKind) bool { return kind == overlayCopy },
			enter: func(v *clientView) {
				v.windowGotoOpen = true
				v.windowGotoInput = ""
				v.windowGotoDeadline = time.Time{}
			},
			leave: func(v *clientView) {
				v.windowGotoOpen = false
				v.windowGotoInput = ""
				v.windowGotoDeadline = time.Time{}
			},
			dismiss: (*Server).closeWindowGoto,
		},
	}
}

func menuOverlay(kind overlayKind, key func(*Server, *clientConn, []byte), dismiss func(*Server, *clientConn), scroll func(*Server, *clientConn, int) bool, draw func(overlayFrame)) overlayDefinition {
	return overlayDefinition{
		kind:    kind,
		active:  func(v *clientView) bool { return v.menu == kind },
		enter:   func(v *clientView) { v.setMenu(kind) },
		leave:   func(v *clientView) { v.setMenu(menuNone) },
		key:     key,
		dismiss: dismiss,
		draw:    draw,
		scroll:  scroll,
		panel:   true,
	}
}

func overlayFor(kind overlayKind) *overlayDefinition {
	for i := range overlays {
		if overlays[i].kind == kind {
			return &overlays[i]
		}
	}
	panic("unregistered overlay")
}

func (v *clientView) frontOverlay() *overlayDefinition {
	for i := range overlays {
		// The pane picker temporarily covers copy mode without discarding it.
		if overlays[i].kind == overlayCopy && v.displayPanesOpen {
			continue
		}
		if overlays[i].active(v) {
			return &overlays[i]
		}
	}
	return nil
}

func (v *clientView) hasOverlayPanel() bool {
	for _, overlay := range overlays {
		if overlay.panel && overlay.active(v) {
			return true
		}
	}
	return false
}

func (v *clientView) openOverlay(kind overlayKind) {
	next := overlayFor(kind)
	for _, other := range overlays {
		if other.kind == kind || other.kind == overlayWarning || !other.active(v) {
			continue
		}
		if next.suspend == nil || !next.suspend(other.kind) {
			other.leave(v)
		}
	}
	if next.enter != nil {
		next.enter(v)
	}
	v.forceFull = true
}

func (v *clientView) closeOverlay(kind overlayKind) {
	overlayFor(kind).leave(v)
	v.forceFull = true
}

// routeOverlay consumes keys and pointer actions for the frontmost overlay.
// Lifecycle and internal events are handled before reaching this path.
func (s *Server) routeOverlay(c *clientConn, msg any) bool {
	input, keyboard := msg.(protocol.Input)
	// Expiring the picker can reveal a copy view that owns this same key.
	for overlay := c.frontOverlay(); overlay != nil; overlay = c.frontOverlay() {
		if keyboard {
			if overlay.expire != nil && overlay.expire(s, c) {
				continue
			}
			if overlay.key == nil {
				return false
			}
			c.clearRepeat()
			overlay.key(s, c, input.Data)
		} else if overlay.pointer != nil {
			return overlay.pointer(s, c, msg)
		} else if wheel, ok := msg.(protocol.ActionWheel); ok && overlay.scroll != nil {
			delta := clampInt(wheel.Delta, -20, 20) * wheelStepLines
			if delta != 0 && s.cols >= minCols && s.rows >= minRows && overlay.scroll(s, c, delta) {
				c.forceFull = true
				s.broadcast()
			}
		} else if overlay.dismiss != nil {
			overlay.dismiss(s, c)
		}
		return true
	}
	return false
}
