package server

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/demongiggle/qmm/internal/protocol"
)

func TestPasteHistoryKeyboardAndMouseCopies(t *testing.T) {
	s, owner := newHelpServer(80, 24)
	peer := newHelpClient()
	s.clients[peer] = struct{}{}
	input := capturePaneInput(t, s.sess.activePane())

	const path = "/src/qmm"
	const command = "go test ./..."
	writePaneText(t, s, 1, path)
	sendBehaviorInput(s, owner, "\x01[", "y")
	writePaneText(t, s, 1, "\r\n"+command)
	startMouseSelection(t, s, owner, 0, 1)
	s.handleClientMessage(clientMsg{owner, protocol.ActionSelectUpdate{X: len(command) - 1, Y: 1}})
	sendBehaviorInput(s, owner, "\x19")

	sendBehaviorInput(s, peer, "\x01=", "j", "\r", "\x01]")
	requirePaneInput(t, input, path+command)
	sendBehaviorInput(s, peer, "\x01=", "\x1b[B")
	frame := behaviorFrame(t, peer)
	for _, want := range []string{"Paste history", "▸ " + path, command} {
		if !strings.Contains(frameText(frame), want) {
			t.Fatalf("picker missing %q:\n%s", want, frameText(frame))
		}
	}
	if frame.CursorVisible || len(frame.Panes)+len(frame.Splitters)+len(frame.Tabs) != 0 || owner.menu != menuNone {
		t.Fatal("expected a modal picker on the requesting client only")
	}

	// Another client adds an entry while the peer has the path highlighted.
	writePaneText(t, s, 1, "\r\nfirst\r\nsecond")
	sendBehaviorInput(s, owner, "\x01[", "V", "k", "y")
	sendBehaviorInput(s, peer, "\r")
	requirePaneInput(t, input, path+command+path)
	sendBehaviorInput(s, peer, "\x01=")
	if text := frameText(behaviorFrame(t, peer)); !strings.Contains(text, "▸ first↵second") {
		t.Fatalf("reopened picker missing latest preview:\n%s", text)
	}
	sendBehaviorInput(s, peer, "\r")
	requirePaneInput(t, input, path+command+path+"first\nsecond")
	if _, ok := queuedClipboard(peer); ok {
		t.Fatal("browsing and pasting sent a clipboard update to the peer")
	}
}

func TestPasteHistoryLimitAndPromotion(t *testing.T) {
	s, c := newHelpServer(80, 24)
	for i := 0; i <= pasteHistoryLimit; i++ {
		s.deliverClipboard(c, fmt.Sprint(i))
	}
	s.deliverClipboard(c, "1")
	s.deliverClipboard(c, "")
	want := []string{"1"}
	for i := pasteHistoryLimit; i >= 2; i-- {
		want = append(want, fmt.Sprint(i))
	}
	if !slices.Equal(s.pasteHistory, want) {
		t.Fatalf("history = %q, want %q", s.pasteHistory, want)
	}
}

func TestPasteHistoryEmptyScrollAndCancel(t *testing.T) {
	s, c := newHelpServer(minCols, minRows)
	input := capturePaneInput(t, s.sess.activePane())
	sendBehaviorInput(s, c, "\x01=")
	if c.menu != menuNone || len(c.queue) != 1 || c.queue[0] != (protocol.Notice{Text: emptyPasteNotice}) {
		t.Fatalf("empty picker opened or missing notice: menu=%v queue=%v", c.menu, c.queue)
	}
	for i := 0; i < pasteHistoryLimit; i++ {
		s.deliverClipboard(c, fmt.Sprintf("copy %02d", i))
	}
	sendBehaviorInput(s, c, "\x01=")
	for range pasteHistoryLimit {
		sendBehaviorInput(s, c, "j")
	}
	if text := frameText(behaviorFrame(t, c)); !strings.Contains(text, "▸ copy 00") {
		t.Fatalf("oldest entry did not scroll into view:\n%s", text)
	}
	sendBehaviorInput(s, c, "\x1b[A", "x", "q", "\x01=", "\x1b")
	if c.menu != menuNone {
		t.Fatal("cancel left picker open")
	}
	requirePaneInput(t, input, "")
}

func TestPastePreviewUsesTerminalColumns(t *testing.T) {
	for _, tc := range []struct {
		text  string
		width int
		want  string
	}{
		{"界\n字", 5, "界↵字"},
		{"界\n字", 4, "界↵…"},
		{"界\n字", 3, "界…"},
		{"界", 1, "…"},
		{"a\tb", 3, "a⇥b"},
	} {
		if got := pastePreview(tc.text, tc.width); got != tc.want {
			t.Errorf("pastePreview(%q, %d) = %q, want %q", tc.text, tc.width, got, tc.want)
		}
	}
}
