package server

import (
	"testing"

	"github.com/demongiggle/qmm/internal/protocol"
)

func TestServerPasteNormalizesNewlinesAndRespectsBracketedPasteMode(t *testing.T) {
	s, c := newHelpServer(80, 24)
	p := s.sess.activePane()
	input := capturePaneInput(t, p)

	// Without DEC mode 2004, CRLF and LF collapse to a single CR and prefix
	// bytes inside pasted text are forwarded literally instead of arming prefix.
	s.handleClientMessage(clientMsg{c, protocol.Paste{Data: []byte("one\r\ntwo\n\x01three")}})
	requirePaneInput(t, input, "one\rtwo\r\x01three")
	if c.prefixArmed {
		t.Fatal("pasted Ctrl-a must not arm the prefix state machine")
	}

	// Enable DEC mode 2004 on the pane; pastes should be wrapped and inner
	// bracketed-paste delimiters stripped.
	if _, err := p.vt.Write([]byte("\x1b[?2004h")); err != nil {
		t.Fatal(err)
	}
	s.handleClientMessage(clientMsg{c, protocol.Paste{Data: []byte("a\r\n\x1b[201~b\x1b[200~c")}})
	requirePaneInput(t, input, "one\rtwo\r\x01three\x1b[200~a\rbc\x1b[201~")
}

func TestServerPasteClearsSelectionAndDoesNotTriggerModalOverlays(t *testing.T) {
	s, c := newHelpServer(80, 24)
	input := capturePaneInput(t, s.sess.activePane())
	writePaneText(t, s, 1, "hello")

	// Pasting clears an active mouse selection and delivers to the pane.
	startMouseSelection(t, s, c, 0, 0)
	s.handleClientMessage(clientMsg{c, protocol.Paste{Data: []byte("pasted\r\nline")}})
	if c.selection != nil {
		t.Fatal("paste did not clear pending mouse selection")
	}
	requirePaneInput(t, input, "pasted\rline")

	// While a confirmation overlay is open, pasting "y" must neither confirm
	// shutdown nor leak into the pane.
	s.openShutdownConfirm(c)
	if s.handleClientMessage(clientMsg{c, protocol.Paste{Data: []byte("y\r")}}) {
		t.Fatal("paste confirmed shutdown modal")
	}
	if !c.confirmOpen {
		t.Fatal("paste closed shutdown modal")
	}
	requirePaneInput(t, input, "pasted\rline")
}

func TestInternalPasteBuffersWrapWhenPaneEnablesBracketedPaste(t *testing.T) {
	s, c := newHelpServer(80, 24)
	p := s.sess.activePane()
	input := capturePaneInput(t, p)

	s.deliverClipboard(c, "first\nsecond")
	if _, err := p.vt.Write([]byte("\x1b[?2004h")); err != nil {
		t.Fatal(err)
	}

	// Prefix+] pastes with bracketed-paste framing and CR line breaks.
	sendBehaviorInput(s, c, "\x01]")
	requirePaneInput(t, input, "\x1b[200~first\rsecond\x1b[201~")

	// Prefix+= picker also wraps when DEC mode 2004 is enabled.
	sendBehaviorInput(s, c, "\x01=", "\r")
	requirePaneInput(t, input, "\x1b[200~first\rsecond\x1b[201~\x1b[200~first\rsecond\x1b[201~")
}
