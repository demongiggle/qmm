package server

import (
	"bytes"
	"strings"
	"time"

	"github.com/demongiggle/qmm/internal/layout"
	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/termkeys"
	"github.com/demongiggle/qmm/internal/vt10x"
)

const (
	prefixTimeout = 2 * time.Second
	// repeatTimeout is the tmux-style window in which a repeatable binding
	// can be fired again without pressing the prefix. It is long enough for
	// terminal key auto-repeat, but short enough to return Ctrl-arrow to the
	// pane soon after the user releases the chord.
	repeatTimeout = 500 * time.Millisecond
	prefixByte    = 0x01
)

var prefixKeyEvent = protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'a', Mods: protocol.ModCtrl}

// handleClientMessage dispatches one client message. It returns true when the
// server should shut down (confirmed prefix+&, qmm kill-server, or a
// session-ending pane exit).
func (s *Server) handleClientMessage(in clientMsg) bool {
	c := in.cli
	if result, ok := in.msg.(sessionListResult); ok {
		s.handleSessionListResult(c, result)
		return false
	}
	if result, ok := in.msg.(sessionRenameResult); ok {
		s.handleSessionRenameResult(c, result)
		return false
	}
	s.cancelInterruptedGestures(c, in.msg)
	switch msg := in.msg.(type) {
	case protocol.Input:
		s.handleInput(c, msg.Data)
	case protocol.KeyEvent:
		s.handleKeyEvent(c, msg)
	case protocol.Paste:
		s.handlePaste(c, msg.Data)
	case protocol.Resize:
		cols, rows := msg.Cols, msg.Rows
		if cols < 1 {
			cols = 1
		}
		if rows < 1 {
			rows = 1
		}
		c.cols, c.rows = cols, rows
		if s.recomputeSize() {
			s.relayout()
			s.needFull = true
			// Snapshotted selections no longer match the layout.
			s.dropSelections()
		}
		s.broadcast()
	case protocol.Detach:
		s.detachClient(c, "detached")
	case protocol.Shutdown:
		if s.blocksInteractiveShutdown(c) {
			return false
		}
		s.requestShutdown()
		return true
	default:
		if s.routeOverlay(c, in.msg) {
			return false
		}
		if focus, ok := in.msg.(protocol.ActionFocus); ok && s.handleCopyModeClick(c, focus.X, focus.Y) {
			return false
		}
		if s.dropdownConsumesAction(c, in.msg) {
			return false
		}
		s.handleAction(c, in.msg)
	}
	return s.shutdownRequested
}

// handleAction applies a message that passed the client-local interaction rules.
func (s *Server) handleAction(c *clientConn, action any) {
	frozen := s.activeWindowFrozen() && !s.dropdownOpen()
	protocol.DispatchAction(actionTarget{s: s, c: c}, action, frozen)
}

// killPaneNow escalates a pane that ignored SIGHUP to SIGKILL. It runs in the
// event loop; the pane may already have exited, in which case there is nothing
// left to do.
func (s *Server) killPaneNow(paneID int) {
	p, ok := s.sess.panes[paneID]
	if !ok {
		return
	}
	if p.ptmx != nil {
		_ = p.ptmx.Close()
	}
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
}

func (s *Server) detachClient(c *clientConn, reason string) {
	s.finishClient(c, protocol.Goodbye{Reason: reason})
}

// switchClientSession leaves the current session running while the peer
// detaches and connects to the requested session.
func (s *Server) switchClientSession(c *clientConn, targetName string, create bool) {
	s.finishClient(c, protocol.SwitchSession{Name: targetName, Create: create})
}

func (s *Server) removeClient(c *clientConn) {
	s.finishClient(c, nil)
}

func (s *Server) finishClient(c *clientConn, final any) {
	if _, ok := s.clients[c]; !ok {
		return
	}
	delete(s.clients, c)
	if final == nil {
		c.closeConnection()
	} else {
		c.beginDrain(final)
	}
	if s.recomputeSize() {
		s.relayout()
		s.needFull = true
	}
	s.broadcast()
}

func (s *Server) activeWindow() *window { return s.sess.activeWindow() }

func (s *Server) focusAt(x, y int) {
	w := s.activeWindow()
	if w == nil || w.frozen {
		return
	}
	if s.dropdownOpen() {
		id, ok := s.dropdownFocusTarget(x, y)
		if !ok {
			return
		}
		s.hideDropdown()
		w.activePane = id
		s.broadcast()
		return
	}
	if w.zoomed {
		return
	}
	for id, r := range s.paneRects() {
		if r.Contains(x, y) {
			if id != w.activePane {
				w.activePane = id
				s.broadcast()
			}
			return
		}
	}
}

func (s *Server) selectWindow(number int) {
	if s.sess == nil {
		return
	}
	win := s.sess.windowAt(number)
	if win == nil {
		return
	}
	changed := s.sess.windows.activate(win)
	hidden := s.hideDropdown()
	if changed || hidden {
		s.broadcast()
	}
}

func (s *Server) newWindow() {
	area := s.contentRect()
	if _, err := s.sess.newWindow(area.W, area.H); err != nil {
		return
	}
	s.relayout()
	s.broadcast()
}

// splitAuto splits the active pane, choosing the divider direction from the
// pane's committed geometry. Terminal cells are about twice as tall as they
// are wide, so like autoSplitDirection the pane must be at least twice as
// wide as it is tall before side-by-side panes make sense; anything taller
// than that splits into stacked panes (horizontal divider, like Ctrl-a -).
// The zoomed overlay is ignored on purpose — the split applies to the
// underlying tree, so the direction comes from the pane's real rect.
func (s *Server) splitAuto() {
	w := s.activeWindow()
	if w == nil {
		return
	}
	rect, ok := w.committedGeometry(s.contentRect()).splitRects()[w.activePane]
	if !ok {
		return
	}
	s.splitActive(autoSplitDirection(rect))
}

func (s *Server) splitActive(dir layout.Direction) {
	area := s.contentRect()
	if _, err := s.sess.splitActivePane(area.W, area.H, dir); err != nil {
		return
	}
	s.relayout()
	s.needFull = true // borders moved everywhere
	s.broadcast()
}

func (s *Server) killPane(p *pane) {
	if p == nil {
		return
	}
	p.kill()
	// The event loop escalates SIGHUP if the shell has not exited in time.
	if s.paneKillDeadlines == nil {
		s.paneKillDeadlines = make(map[int]time.Time)
	}
	s.paneKillDeadlines[p.id] = time.Now().Add(2 * time.Second)
}

func (s *Server) inspectPaneForeground(p *pane) (string, bool) {
	if s.paneForeground != nil {
		return s.paneForeground(p)
	}
	return paneForegroundProcess(p)
}

func (s *Server) isLastPane(paneID int) bool {
	if s.sess == nil || len(s.sess.windows.ordered) != 1 {
		return false
	}
	w := s.sess.windows.ordered[0]
	return w != nil && w.tree != nil && w.tree.Len() == 1 && w.tree.Has(paneID)
}

func (s *Server) requestInteractiveShutdown(c *clientConn) {
	if s.blocksInteractiveShutdown(c) {
		return
	}
	if s.sess != nil && !s.sess.opts().confirmShutdown() {
		s.requestShutdown()
		return
	}
	s.openShutdownConfirm(c)
}

func (s *Server) requestKillActivePane(c *clientConn) {
	w := s.activeWindow()
	if w == nil {
		return
	}
	p := s.sess.panes[w.activePane]
	if p == nil {
		return
	}
	procName, busy := s.inspectPaneForeground(p)
	if busy && (s.sess == nil || s.sess.opts().confirmClosePane()) {
		if c != nil {
			s.openPaneCloseConfirm(c, p.id, procName)
			return
		}
	}
	if s.isLastPane(p.id) && c != nil {
		s.requestInteractiveShutdown(c)
		return
	}
	s.killPane(p)
}

func (s *Server) expirePaneKills(now time.Time) {
	for id, deadline := range s.paneKillDeadlines {
		if !now.Before(deadline) {
			delete(s.paneKillDeadlines, id)
			s.killPaneNow(id)
		}
	}
}

func (s *Server) cyclePane() {
	w := s.activeWindow()
	if w == nil || w.frozen {
		return
	}
	s.hideDropdown()
	next := w.tree.Next(w.activePane)
	if next == w.activePane {
		s.broadcast()
		return
	}
	w.activePane = next
	// The new active pane must own the floating overlay's PTY size.
	if w.zoomed {
		s.relayout()
		s.needFull = true
	}
	s.broadcast()
}

func (s *Server) toggleZoom() {
	w := s.activeWindow()
	if w == nil {
		return
	}
	w.zoomed = !w.zoomed
	s.relayout()
	s.needFull = true
	s.broadcast()
}

// togglePaneZoom handles a mouse double-click. Double-clicking the floating
// pane restores the split; double-clicking an exposed pane zooms that pane.
func (s *Server) togglePaneZoom(paneID int) {
	if s.sess != nil && !s.sess.opts().doubleClickZoom() {
		return
	}
	w := s.activeWindow()
	if w == nil || !w.tree.Has(paneID) || s.sess.panes[paneID] == nil {
		return
	}
	if w.zoomed && w.activePane == paneID {
		w.zoomed = false
	} else {
		w.zoomed = true
		w.activePane = paneID
	}
	s.relayout()
	s.needFull = true
	s.broadcast()
}

func (s *Server) cycleWindow(delta int) {
	if s.sess.windows.cycle(delta) {
		s.hideDropdown()
		s.broadcast()
	}
}

func (s *Server) lastWindow() {
	if s.sess.windows.activate(s.sess.windows.last) {
		s.hideDropdown()
		s.broadcast()
	}
}

func (s *Server) resizePane(direction uint8, delta int) {
	w := s.activeWindow()
	if w == nil {
		return
	}
	var dir string
	switch direction {
	case protocol.DirUp:
		dir = layout.Up
	case protocol.DirDown:
		dir = layout.Down
	case protocol.DirLeft:
		dir = layout.Left
	case protocol.DirRight:
		dir = layout.Right
	default:
		return
	}
	if delta == 0 {
		delta = 2
		if s.sess != nil {
			delta = s.sess.opts().resizeStepCells()
		}
	}
	if w.tree.Resize(w.activePane, dir, delta, s.contentRect()) {
		s.relayout()
		s.needFull = true
		s.broadcast()
	}
}

// --- input byte stream and prefix machine ---------------------------------

type prefixBinding struct {
	seq    string
	act    func(s *Server, c *clientConn)
	repeat bool
}

func prefixBind(seq string, act func(s *Server, c *clientConn)) prefixBinding {
	return prefixBinding{seq: seq, act: act}
}

func repeatableBind(seq string, act func(s *Server, c *clientConn)) prefixBinding {
	return prefixBinding{seq: seq, act: act, repeat: true}
}

func repeatableResizeBind(seq string, direction uint8) prefixBinding {
	return repeatableBind(seq, func(s *Server, _ *clientConn) {
		s.resizePane(direction, 0)
	})
}

// Split keys mirror the divider they create: "|" puts a vertical divider
// between left/right panes, "-" a horizontal divider between top/bottom ones.
var prefixBindings = []prefixBinding{
	prefixBind("f", (*Server).toggleWindowFreeze),
	prefixBind("|", func(s *Server, c *clientConn) { s.splitActive(layout.Vertical) }),
	prefixBind("-", func(s *Server, c *clientConn) { s.splitActive(layout.Horizontal) }),
	prefixBind("c", func(s *Server, c *clientConn) { s.newWindow() }),
	// tmux-style rename-window: inline status-bar prompt for the active window.
	prefixBind(",", (*Server).openWindowRename),
	prefixBind("n", func(s *Server, c *clientConn) { s.cycleWindow(1) }),
	prefixBind("p", func(s *Server, c *clientConn) { s.cycleWindow(-1) }),
	// tmux-style last-window: toggle back to the previously active window.
	prefixBind("l", func(s *Server, c *clientConn) { s.lastWindow() }),
	prefixBind("x", func(s *Server, c *clientConn) { s.requestKillActivePane(c) }),
	// tmux uses prefix+& for a confirmed destructive close. qmm has one
	// session, so the chord normally asks before shutting down the whole
	// server; the settings page can turn that confirmation off.
	prefixBind("&", func(s *Server, c *clientConn) { s.requestInteractiveShutdown(c) }),
	// Restart snapshots every window and exits; the client relaunches the
	// server from the on-disk binary and reattaches.
	prefixBind("R", func(s *Server, c *clientConn) { s.requestInteractiveRestart(c) }),
	prefixBind("o", func(s *Server, c *clientConn) { s.cyclePane() }),
	// Move the active pane to another window with live target preview.
	prefixBind("m", func(s *Server, c *clientConn) { s.openMovePane(c) }),
	// tmux-style display-panes: number every pane, then accept the number.
	prefixBind("q", func(s *Server, c *clientConn) { s.openDisplayPanes(c) }),
	// tmux-style copy mode: prefix+[ enters a vim-keyed scrollback view;
	// prefix+] writes the last copied selection into the active pane.
	prefixBind("[", func(s *Server, c *clientConn) { s.openCopyMode(c, 0) }),
	prefixBind("]", func(s *Server, c *clientConn) { s.pasteClipboard(c) }),
	prefixBind("=", (*Server).openPasteHistory),
	// Categorized, scrollable session settings.
	prefixBind("s", func(s *Server, c *clientConn) { s.openSettings(c) }),
	// Multi-session switcher and creator (Shift-S pairs with lowercase s).
	prefixBind("S", func(s *Server, c *clientConn) { s.openSessionsMenu(c) }),
	// Saved per-window layouts: restore into a new window, save, or delete.
	prefixBind("L", func(s *Server, c *clientConn) { s.openLayoutsMenu(c) }),
	prefixBind("z", func(s *Server, c *clientConn) { s.toggleZoom() }),
	prefixBind("`", func(s *Server, c *clientConn) { s.toggleDropdown(c) }),
	prefixBind("d", func(s *Server, c *clientConn) { s.detachClient(c, "detached") }),
	prefixBind("?", func(s *Server, c *clientConn) { s.toggleHelp(c) }),
	prefixBind("\x01", func(s *Server, c *clientConn) { s.writeRaw(c, []byte{0x01}) }),
	// Ctrl+Arrow (xterm encoding 1;5, rxvt-style 5). These are repeatable so
	// holding Ctrl and pressing an arrow again resizes without another prefix.
	repeatableResizeBind("\x1b[1;5A", protocol.DirUp),
	repeatableResizeBind("\x1b[1;5B", protocol.DirDown),
	repeatableResizeBind("\x1b[1;5C", protocol.DirRight),
	repeatableResizeBind("\x1b[1;5D", protocol.DirLeft),
	repeatableResizeBind("\x1b[5A", protocol.DirUp),
	repeatableResizeBind("\x1b[5B", protocol.DirDown),
	repeatableResizeBind("\x1b[5C", protocol.DirRight),
	repeatableResizeBind("\x1b[5D", protocol.DirLeft),
	// Shift-arrows move the active window one slot. Accept the standard xterm
	// modified form and the common rxvt-style variant. These are deliberately
	// not repeatable: plain Shift-arrows must remain pane input.
	prefixBind("\x1b[1;2D", func(s *Server, _ *clientConn) { s.moveActiveWindow(-1) }),
	prefixBind("\x1b[1;2C", func(s *Server, _ *clientConn) { s.moveActiveWindow(1) }),
	prefixBind("\x1b[2D", func(s *Server, _ *clientConn) { s.moveActiveWindow(-1) }),
	prefixBind("\x1b[2C", func(s *Server, _ *clientConn) { s.moveActiveWindow(1) }),
}

// Digits jump to a window by its status-bar number. When the digit could start
// a longer existing index, the jump waits for the next digit or a short timeout
// (see window_goto.go), mirroring prefix+q's pane-number input.
func init() {
	for d := '0'; d <= '9'; d++ {
		digit := int(d - '0')
		prefixBindings = append(prefixBindings, prefixBind(string(d), func(s *Server, c *clientConn) {
			s.openWindowGoto(c, digit)
		}))
	}
}

func (s *Server) writeRaw(c *clientConn, data []byte) {
	if !s.dropdownOpen() && s.activeWindowFrozen() {
		return
	}
	if s.focusedCopyMode(c) != nil {
		return
	}
	p := s.sess.focusedPane()
	if p == nil {
		return
	}
	_, _ = p.ptmx.Write(data)
}

var (
	bracketedPasteStart = []byte("\x1b[200~")
	bracketedPasteEnd   = []byte("\x1b[201~")
)

// normalizePasteNewlines collapses CRLF and LF line endings in pasted data to
// a single CR so Windows clipboards never produce duplicate newlines on the
// pane's PTY.
func normalizePasteNewlines(data []byte) []byte {
	if !bytes.ContainsAny(data, "\r\n") {
		return data
	}
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); i++ {
		switch data[i] {
		case '\r':
			out = append(out, '\r')
			if i+1 < len(data) && data[i+1] == '\n' {
				i++
			}
		case '\n':
			out = append(out, '\r')
		default:
			out = append(out, data[i])
		}
	}
	return out
}

// sanitizeBracketedPaste removes embedded bracketed-paste delimiters so pasted
// bytes cannot break out of the DEC mode 2004 envelope.
func sanitizeBracketedPaste(data []byte) []byte {
	if !bytes.Contains(data, bracketedPasteStart) && !bytes.Contains(data, bracketedPasteEnd) {
		return data
	}
	clean := bytes.ReplaceAll(data, bracketedPasteStart, nil)
	return bytes.ReplaceAll(clean, bracketedPasteEnd, nil)
}

// writePanePaste writes pasted bytes to the active pane, wrapping them in
// DEC mode 2004 bracketed-paste escapes when the pane has requested them.
func (s *Server) writePanePaste(c *clientConn, data []byte) {
	if len(data) == 0 || (!s.dropdownOpen() && s.activeWindowFrozen()) || s.sess == nil {
		return
	}
	p := s.sess.focusedPane()
	if p == nil || p.ptmx == nil {
		return
	}
	bracketed := false
	if p.vt != nil {
		p.vt.Lock()
		bracketed = p.vt.Mode()&vt10x.ModeBracketedPaste != 0
		p.vt.Unlock()
	}
	if !bracketed {
		_, _ = p.ptmx.Write(data)
		return
	}
	clean := sanitizeBracketedPaste(normalizePasteNewlines(data))
	out := make([]byte, 0, len(bracketedPasteStart)+len(clean)+len(bracketedPasteEnd))
	out = append(out, bracketedPasteStart...)
	out = append(out, clean...)
	out = append(out, bracketedPasteEnd...)
	_, _ = p.ptmx.Write(out)
}

// paneTerminalMode returns the active pane's tracked VT input modes under a
// single VT lock.
func (s *Server) paneTerminalMode() termkeys.Mode {
	if s.sess == nil {
		return termkeys.Mode{}
	}
	p := s.sess.focusedPane()
	if p == nil || p.vt == nil {
		return termkeys.Mode{}
	}
	p.vt.Lock()
	mode := termkeys.Mode{
		AppCursor:       p.vt.Mode()&vt10x.ModeAppCursor != 0,
		KittyFlags:      p.vt.KittyKeyboardFlags(),
		ModifyOtherKeys: p.vt.ModifyOtherKeys(),
	}
	p.vt.Unlock()
	return mode
}

// paneAppCursor reports whether the active pane's application wants cursor
// keys (arrows, Home, End) in SS3 application form (ESC O X) instead of the
// normal CSI form (ESC [ X).
func (s *Server) paneAppCursor() bool {
	return s.paneTerminalMode().AppCursor
}

// handlePaneKeyEvent processes one structured KeyEvent after client-local
// overlays and mouse-selection copy handling. Only qmm's own prefix, repeat,
// and numeric window-jump bindings are intercepted; every other key is encoded
// directly for the active pane's negotiated terminal mode.
func (s *Server) handlePaneKeyEvent(c *clientConn, ev protocol.KeyEvent) {
	if c.windowGotoOpen && s.windowGotoExpired(c) {
		s.commitWindowGoto(c)
	}
	if c.repeatExpired() {
		c.clearRepeat()
	}
	if c.windowGotoOpen {
		if s.consumeWindowGotoInput(c, termkeys.EncodeWire(ev)) {
			return
		}
	}
	if c.prefixArmed {
		if time.Since(c.prefixAt) > prefixTimeout {
			c.prefixArmed = false
			c.prefixBuf = nil
		} else {
			c.prefixArmed = false
			c.prefixBuf = nil
			if ev == prefixKeyEvent {
				c.clearRepeat()
				if out := termkeys.Encode(ev, s.paneTerminalMode()); len(out) > 0 {
					s.writeRaw(c, out)
				}
				return
			}
			seq := string(termkeys.EncodeWire(ev))
			if seq != "" && isExactBinding(seq) {
				fireBinding(s, c, seq)
			} else {
				c.clearRepeat()
				c.enqueue(protocol.Notice{Text: "qmm: unbound prefix key"})
			}
			return
		}
	}
	if c.repeatArmed {
		seq := string(termkeys.EncodeWire(ev))
		if seq != "" && repeatableBindingAt([]byte(seq)) == seq {
			fireBinding(s, c, seq)
			return
		}
		c.clearRepeat()
	}
	if ev == prefixKeyEvent {
		c.clearRepeat()
		c.prefixArmed = true
		c.prefixAt = time.Now()
		c.prefixBuf = c.prefixBuf[:0]
		return
	}
	if s.focusedCopyMode(c) != nil {
		if wire := termkeys.EncodeWire(ev); len(wire) > 0 {
			s.handleCopyModeInput(c, wire)
		}
		return
	}
	if out := termkeys.Encode(ev, s.paneTerminalMode()); len(out) > 0 {
		s.writeRaw(c, out)
	}
}

// handlePaneInput processes a legacy Input byte stream after client-local
// overlays.
func (s *Server) handlePaneInput(c *clientConn, data []byte) {
	// A pending numeric window jump owns the next digits; a stale one commits
	// before ordinary input resumes.
	if c.windowGotoOpen && s.windowGotoExpired(c) {
		s.commitWindowGoto(c)
	}
	if c.repeatExpired() {
		c.clearRepeat()
	}
	var pending bytes.Buffer
	flush := func() {
		if pending.Len() == 0 {
			return
		}
		raw := append([]byte(nil), pending.Bytes()...)
		pending.Reset()
		if s.focusedCopyMode(c) != nil {
			s.handleCopyModeInput(c, raw)
			return
		}
		s.writeRaw(c, termkeys.TranslateLegacyInput(raw, s.paneTerminalMode()))
	}
	for i := 0; i < len(data); i++ {
		b := data[i]
		if c.windowGotoOpen {
			if s.windowGotoExpired(c) {
				s.commitWindowGoto(c)
				// fall through: the byte is ordinary input after the commit
			} else if s.consumeWindowGotoInput(c, data[i:]) {
				continue
			}
		}
		if c.prefixArmed {
			if time.Since(c.prefixAt) > prefixTimeout {
				c.prefixArmed = false
				c.prefixBuf = nil
				// fall through: handle b as ordinary input
			} else {
				c.prefixBuf = append(c.prefixBuf, b)
				seq := string(c.prefixBuf)
				switch {
				case isExactBinding(seq):
					pending.Reset()
					fireBinding(s, c, seq)
					c.prefixArmed = false
					c.prefixBuf = nil
					if i+1 < len(data) && data[i+1] != prefixByte {
						if ov := c.frontOverlay(); ov != nil && ov.key != nil {
							s.routeOverlay(c, protocol.Input{Data: data[i+1:]})
							return
						}
					}
				case isPrefixOfBinding(seq):
					// wait for more bytes
				default:
					c.clearRepeat()
					c.enqueue(protocol.Notice{Text: "qmm: unbound prefix key"})
					c.prefixArmed = false
					c.prefixBuf = nil
				}
				continue
			}
		}
		if c.repeatArmed {
			seq := repeatableBindingAt(data[i:])
			switch {
			case c.repeatExpired():
				c.clearRepeat()
			case seq != "":
				flush()
				fireBinding(s, c, seq)
				i += len(seq) - 1
				continue
			case b != prefixByte && isPrefixOfRepeatableBinding(data[i:]):
				// A partial escape sequence is ordinary pane input. Client
				// key events arrive as one complete sequence per message.
				_, _ = pending.Write(data[i:])
				c.clearRepeat()
				i = len(data)
				continue
			default:
				// A new prefix or any other key leaves repeat mode.
				c.clearRepeat()
			}
		}
		if b == prefixByte {
			flush()
			c.clearRepeat()
			c.prefixArmed = true
			c.prefixAt = time.Now()
			c.prefixBuf = c.prefixBuf[:0]
			continue
		}
		_ = pending.WriteByte(b)
	}
	flush()
}

// repeatableBindingAt returns the longest repeatable sequence starting at
// data. An empty string means no repeatable key begins there.
func repeatableBindingAt(data []byte) string {
	longest := ""
	for _, b := range prefixBindings {
		if !b.repeat || len(b.seq) > len(data) || len(b.seq) <= len(longest) {
			continue
		}
		if string(data[:len(b.seq)]) == b.seq {
			longest = b.seq
		}
	}
	return longest
}

func isPrefixOfRepeatableBinding(data []byte) bool {
	seq := string(data)
	for _, b := range prefixBindings {
		if b.repeat && strings.HasPrefix(b.seq, seq) {
			return true
		}
	}
	return false
}

func (c *clientConn) repeatExpired() bool {
	return c.repeatArmed && time.Since(c.repeatAt) > repeatTimeout
}

func (c *clientConn) clearRepeat() {
	c.repeatArmed = false
	c.repeatAt = time.Time{}
}

func isExactBinding(seq string) bool {
	for _, b := range prefixBindings {
		if b.seq == seq {
			return true
		}
	}
	return false
}

func isPrefixOfBinding(seq string) bool {
	for _, b := range prefixBindings {
		if strings.HasPrefix(b.seq, seq) {
			return true
		}
	}
	return false
}

func fireBinding(s *Server, c *clientConn, seq string) {
	if s.dropdownOpen() {
		if !dropdownAllowedBinding(seq) {
			c.clearRepeat()
			return
		}
	} else if s.activeWindowFrozen() && !frozenWindowBinding(seq) {
		if action, ok := s.frozenSessionWarningAction(seq); ok {
			c.clearRepeat()
			s.showFrozenWarning(c, action)
			return
		}
		c.clearRepeat()
		return
	}
	for _, b := range prefixBindings {
		if b.seq == seq {
			b.act(s, c)
			if b.repeat {
				c.repeatArmed = true
				c.repeatAt = time.Now()
			} else {
				c.clearRepeat()
			}
			return
		}
	}
}
