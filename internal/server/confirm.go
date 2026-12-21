package server

import (
	"github.com/rivo/uniseg"

	"github.com/demongiggle/qmm/internal/protocol"
)

// Confirmation modals guard destructive chords: prefix+& shuts down the whole
// session, and prefix+x closes a pane with a detected foreground process.
const (
	confirmTitle    = " SHUTDOWN SESSION "
	confirmQuestion = "Kill session? (y/n)"
	confirmDetail   = "All windows and panes will close."
	confirmHint     = "y/Enter: shut down  n/Esc: cancel"

	confirmPaneTitle        = " CLOSE PANE "
	confirmPaneQuestion     = "Close pane? (y/n)"
	confirmPaneDetail       = "Detected foreground process."
	confirmPaneDetailPrefix = "Detected foreground process: "
	confirmPaneSettingsHint = "Disable in Settings (Ctrl-a s)"
	confirmPaneHint         = "y/Enter: close  n/Esc: cancel"

	confirmRestartTitle    = " RESTART SESSION "
	confirmRestartQuestion = "Restart session? (y/n)"
	confirmRestartDetail   = "Windows and panes reopen; foreground commands rerun."
	confirmRestartHint     = "y/Enter: restart  n/Esc: cancel"
)

// setupConfirm prepares a per-client confirmation modal without rendering it
// yet, so callers that need modal-specific fields can set them before one
// broadcast.
func (s *Server) setupConfirm(c *clientConn, mode confirmKind) bool {
	if c == nil || c.confirmOpen {
		return false
	}
	c.prefixArmed = false
	c.prefixBuf = nil
	c.clearRepeat()
	c.openOverlay(overlayConfirm)
	c.confirmMode = mode
	c.confirmPaneID = 0
	c.confirmProcessName = ""
	c.forceFull = true
	return true
}

// openShutdownConfirm shows a modal dialog on the client that pressed the
// chord. Like help, the dialog is local so one attached user cannot cover
// another user's screen.
func (s *Server) openShutdownConfirm(c *clientConn) {
	if s.setupConfirm(c, confirmShutdown) {
		s.broadcast()
	}
}

// openPaneCloseConfirm asks for confirmation before closing a pane whose PTY
// foreground belongs to a running process rather than an idle shell.
func (s *Server) openPaneCloseConfirm(c *clientConn, paneID int, procName string) {
	if !s.setupConfirm(c, confirmClosePane) {
		return
	}
	c.confirmPaneID = paneID
	c.confirmProcessName = procName
	s.broadcast()
}

// openRestartConfirm asks the initiating client to confirm restarting the
// session. Restart always asks; it has no settings toggle.
func (s *Server) openRestartConfirm(c *clientConn) {
	if s.setupConfirm(c, confirmRestart) {
		s.broadcast()
	}
}

func (s *Server) closeConfirm(c *clientConn) {
	if !c.confirmOpen {
		return
	}
	c.closeOverlay(overlayConfirm)
	c.forceFull = true
	c.clearRepeat()
	s.broadcast()
}

// syncPaneCloseConfirms dismisses any pane-close modal whose target pane has
// already exited.
func (s *Server) syncPaneCloseConfirms() {
	for c := range s.clients {
		if c.confirmOpen && c.confirmMode == confirmClosePane && s.sess.panes[c.confirmPaneID] == nil {
			c.closeOverlay(overlayConfirm)
			c.clearRepeat()
		}
	}
}

// requestShutdown asks the event loop to tear the session down. Teardown is
// performed centrally by Run, after the current message has been handled.
func (s *Server) requestShutdown() {
	s.shutdownRequested = true
}

// handleConfirmInput consumes every key while a confirmation dialog is open.
// Yes performs the pending action; familiar cancel keys dismiss it. Any other
// key is swallowed with a notice rather than reaching the pane below.
func (s *Server) handleConfirmInput(c *clientConn, data []byte) {
	switch string(data) {
	case "y", "Y", "\r", "\n":
		switch c.confirmMode {
		case confirmClosePane:
			paneID := c.confirmPaneID
			p := s.sess.panes[paneID]
			w := s.sess.windowWithPane(paneID)
			if p != nil && (w == nil || !w.frozen) {
				s.killPane(p)
			}
			s.closeConfirm(c)
		case confirmRestart:
			if s.blocksInteractiveRestart(c) {
				s.closeConfirm(c)
				return
			}
			s.closeConfirm(c)
			s.startRestart(c)
		default:
			if s.blocksInteractiveShutdown(c) {
				s.closeConfirm(c)
				return
			}
			s.requestShutdown()
		}
	case "n", "N", "q", "Q", "\x1b", "\x03":
		s.closeConfirm(c)
	default:
		c.enqueue(protocol.Notice{Text: "qmm: answer y or n"})
	}
}

// confirmBox centers a compact dialog above the status bar. It stays readable
// at the smallest supported 40x10 terminal.
func confirmBox(cols, rows, bodyLines int) (x0, y0, x1, y1 int) {
	w := min(cols-2, 58)
	if w < 10 {
		w = cols
	}
	h := min(rows-3, bodyLines+4)
	if h < 3 {
		h = max(rows-1, 1)
	}
	x0 = max(0, (cols-w)/2)
	y0 = max(0, (rows-1-h)/2)
	x1 = min(cols-1, x0+w-1)
	y1 = min(rows-2, y0+h-1)
	if y1 < y0 {
		y1 = y0
	}
	return x0, y0, x1, y1
}

type confirmLine struct {
	text  string
	spans []helpSpan
	fg    int32
	style uint8
}

// drawConfirm renders an opaque modal over the composed frame. Pane hit
// targets and tabs are cleared so mouse input cannot change the session while
// the confirmation is pending.
func (c *compositor) drawConfirm(frame *protocol.Frame, setCell helpSetCell, cols, rows int) {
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

	title := confirmTitle
	lines := []confirmLine{
		{text: confirmQuestion, fg: c.chrome.help.fg, style: protocol.StyleBold},
		{text: confirmDetail, fg: c.chrome.help.fg},
		{spans: confirmActionHintSpans("shut down")},
	}
	if c.confirmMode == confirmClosePane {
		title = confirmPaneTitle
		detail := confirmPaneDetail
		if c.confirmProcessName != "" {
			detail = confirmPaneDetailPrefix + c.confirmProcessName
		}
		lines = []confirmLine{
			{text: confirmPaneQuestion, fg: c.chrome.help.fg, style: protocol.StyleBold},
			{text: detail, fg: c.chrome.help.fg},
			{spans: []helpSpan{textSpan("Disable in Settings ("), keySpan("Ctrl-a s"), textSpan(")")}},
			{spans: confirmActionHintSpans("close")},
		}
	} else if c.confirmMode == confirmRestart {
		title = confirmRestartTitle
		lines = []confirmLine{
			{text: confirmRestartQuestion, fg: c.chrome.help.fg, style: protocol.StyleBold},
			{text: confirmRestartDetail, fg: c.chrome.help.fg},
			{spans: confirmActionHintSpans("restart")},
		}
	}

	x0, y0, x1, y1 := confirmBox(cols, rows, len(lines))
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			setCell(x, y, ' ', c.chrome.help.fg, c.chrome.help.panelBG, 0)
		}
	}
	drawConfirmFrame(setCell, x0, y0, x1, y1, c.chrome.help.panelBG, c.chrome.tooSmall)
	titleWidth := max(0, x1-x0-3)
	putHelpText(setCell, x0+2, y0, titleWidth, title, c.chrome.tooSmall, c.chrome.help.panelBG, protocol.StyleBold)

	innerH := max(0, y1-y0-1)
	bodyY := y0 + 1 + max(0, (innerH-len(lines))/2)
	for i, line := range lines {
		y := bodyY + i
		if y >= y1 {
			break
		}
		if len(line.spans) > 0 {
			putConfirmSpans(setCell, x0, x1, y, line.spans, c.chrome.help)
		} else {
			putConfirmLine(setCell, x0, x1, y, line.text, line.fg, line.style, c.chrome.help.panelBG)
		}
	}
}

func drawConfirmFrame(setCell helpSetCell, x0, y0, x1, y1 int, panelBG, border int32) {
	style := protocol.StyleBold
	for x := x0; x <= x1; x++ {
		setCell(x, y0, '─', border, panelBG, style)
		setCell(x, y1, '─', border, panelBG, style)
	}
	for y := y0; y <= y1; y++ {
		setCell(x0, y, '│', border, panelBG, style)
		setCell(x1, y, '│', border, panelBG, style)
	}
	setCell(x0, y0, '╭', border, panelBG, style)
	setCell(x1, y0, '╮', border, panelBG, style)
	setCell(x0, y1, '╰', border, panelBG, style)
	setCell(x1, y1, '╯', border, panelBG, style)
}

func putConfirmLine(setCell helpSetCell, x0, x1, y int, text string, fg int32, style uint8, panelBG int32) {
	width := max(0, x1-x0-3)
	text = fitHelpText(text, width)
	textWidth := uniseg.StringWidth(text)
	offset := min(width, max(0, (width-textWidth)/2))
	putHelpText(setCell, x0+2+offset, y, width-offset, text, fg, panelBG, style)
}

func putConfirmSpans(setCell helpSetCell, x0, x1, y int, spans []helpSpan, h helpColors) {
	width := max(0, x1-x0-3)
	textWidth := min(width, helpSpansWidth(spans))
	offset := min(width, max(0, (width-textWidth)/2))
	putHelpSpans(setCell, x0+2+offset, y, width-offset, spans, h)
}

func confirmActionHintSpans(action string) []helpSpan {
	return []helpSpan{
		keySpan("y/Enter"), textSpan(": " + action + "  "),
		keySpan("n/Esc"), textSpan(": cancel"),
	}
}
