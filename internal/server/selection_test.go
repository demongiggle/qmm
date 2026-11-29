package server

import (
	"testing"

	"github.com/demongiggle/qmm/internal/protocol"
)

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
