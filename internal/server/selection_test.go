package server

import (
	"io"
	"testing"

	"github.com/demongiggle/qmm/internal/protocol"
)

func TestCopyAcrossWrappedRows(t *testing.T) {
	p := &pane{}
	p.initTerminal(5, 2)
	// "one  " wraps into "two34". The full-width second row ends
	// with an explicit newline. Both rows eventually enter history.
	if _, err := io.WriteString(p.vt, "one  two34\r\n\r\nabcdef"); err != nil {
		t.Fatal(err)
	}
	lines := p.copyBuffer()
	for _, tc := range []struct {
		name       string
		kind       selectionKind
		start, end copyPoint
		want       string
	}{
		{"reverse character selection", selectionChar, copyPoint{4, 0}, copyPoint{0, 1}, "ne  two34\n\nabcdef"},
		{"whole rows", selectionLine, copyPoint{0, 1}, copyPoint{4, 0}, "one  two34\n\nabcdef"},
		{"rectangle", selectionRect, copyPoint{0, 0}, copyPoint{4, 2}, "one\ntwo\n\nabc\nf"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := selectionText(lines, tc.kind, tc.start, tc.end); got != tc.want {
				t.Errorf("copied %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReverseSelectionAcrossWideCharacter(t *testing.T) {
	for _, tc := range []struct {
		name        string
		selectCells func(*Server, *clientConn)
		copyKey     string
	}{
		{"keyboard", func(s *Server, c *clientConn) {
			sendBehaviorInput(s, c, "\x01[", "0", "3", "l", "v", "2", "h")
		}, "y"},
		{"mouse", func(s *Server, c *clientConn) {
			s.handleClientMessage(clientMsg{c, protocol.ActionSelectStart{X: 3, Y: 0}})
			s.handleClientMessage(clientMsg{c, protocol.ActionSelectUpdate{X: 1, Y: 0}})
		}, "\x19"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, c := newHelpServer(80, 24)
			writePaneText(t, s, 1, "A界BC")
			tc.selectCells(s, c)
			frame := behaviorFrame(t, c)
			// 界 occupies columns 1 and 2. B is at 3.
			for col := 0; col < 5; col++ {
				got := cellAt(frame, col, 0).BG == colCopySelectionBG
				if want := col >= 1 && col <= 3; got != want {
					t.Errorf("highlight at column %d = %t, want %t", col, got, want)
				}
			}
			sendBehaviorInput(s, c, tc.copyKey)
			if clip, ok := queuedClipboard(c); !ok || clip.Text != "界B" {
				t.Fatalf("clipboard = %#v, want 界B", clip)
			}
		})
	}
}
