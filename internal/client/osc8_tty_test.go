package client

import (
	"bytes"
	"testing"

	"github.com/gdamore/tcell/v2"

	"github.com/demongiggle/qmm/internal/protocol"
)

func TestOSC8GuardTty(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "plain text unchanged",
			in:   "hello world",
			want: "hello world",
		},
		{
			name: "already closed with ST unchanged",
			in:   "\x1b]8;;https://example.com\x1b\\hi\x1b]8;;\x1b\\",
			want: "\x1b]8;;https://example.com\x1b\\hi\x1b]8;;\x1b\\",
		},
		{
			name: "already closed with BEL unchanged",
			in:   "\x1b]8;;https://example.com\ahi\x1b]8;;\a",
			want: "\x1b]8;;https://example.com\ahi\x1b]8;;\a",
		},
		{
			name: "dangling link gets closed",
			in:   "\x1b]8;;https://example.com\x1b\\hi",
			want: "\x1b]8;;https://example.com\x1b\\hi\x1b]8;;\x1b\\",
		},
		{
			name: "closed then reopened link gets closed",
			in:   "\x1b]8;;https://a.example\x1b\\a\x1b]8;;\x1b\\ \x1b]8;id=1;https://b.example\x1b\\b",
			want: "\x1b]8;;https://a.example\x1b\\a\x1b]8;;\x1b\\ \x1b]8;id=1;https://b.example\x1b\\b\x1b]8;;\x1b\\",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := newFakeTty(10, 2)
			guard := newOSC8GuardTty(raw)
			n, err := guard.Write([]byte(tc.in))
			if err != nil {
				t.Fatalf("Write: %v", err)
			}
			if n != len(tc.in) {
				t.Fatalf("Write returned n=%d, want %d", n, len(tc.in))
			}
			if got := string(raw.take()); got != tc.want {
				t.Fatalf("output = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestApplyFrameEmitsOSC8Hyperlinks(t *testing.T) {
	ti, err := tcell.LookupTerminfo("xterm-256color")
	if err != nil {
		t.Fatalf("LookupTerminfo(xterm-256color): %v", err)
	}
	raw := newFakeTty(12, 2)
	tty := newSteadyCursorTty(newOSC8GuardTty(raw), ti)
	screen, err := tcell.NewTerminfoScreenFromTtyTerminfo(tty, ti)
	if err != nil {
		t.Fatalf("NewTerminfoScreenFromTtyTerminfo: %v", err)
	}
	if err := screen.Init(); err != nil {
		t.Fatalf("screen.Init: %v", err)
	}
	defer screen.Fini()
	screen.Clear()
	screen.Show()
	raw.take()

	a := &attach{screen: screen}
	a.applyFrame(protocol.Frame{
		Full: true, Cols: 12, Rows: 2,
		Cells: []protocol.Cell{
			{Row: 0, Col: 0, Ch: 'a', FG: protocol.ColorDefault, BG: protocol.ColorDefault, URL: "https://example.com"},
			{Row: 0, Col: 1, Ch: 'b', FG: protocol.ColorDefault, BG: protocol.ColorDefault, URL: "https://example.com"},
			{Row: 0, Col: 2, Ch: '-', FG: protocol.ColorDefault, BG: protocol.ColorDefault},
			{Row: 0, Col: 3, Ch: 'c', FG: protocol.ColorDefault, BG: protocol.ColorDefault, URL: "https://example.org", URLID: "lnk1"},
			{Row: 0, Col: 4, Ch: '!', FG: protocol.ColorDefault, BG: protocol.ColorDefault},
		},
	})
	screen.Show()
	out := raw.take()

	// Link without ID must not emit a bogus "id=" parameter, and closes on the next plain cell.
	if !bytes.Contains(out, []byte("\x1b]8;;https://example.com\x1b\\ab")) {
		t.Errorf("missing OSC 8 open sequence without ID in output: %q", out)
	}
	if !bytes.Contains(out, []byte("\x1b]8;;\x1b\\-")) {
		t.Errorf("missing OSC 8 close sequence before '-' in output: %q", out)
	}
	// Link with ID emits "id=lnk1" and closes before '!'.
	if !bytes.Contains(out, []byte("\x1b]8;id=lnk1;https://example.org\x1b\\c")) {
		t.Errorf("missing OSC 8 open sequence with ID in output: %q", out)
	}
	if !bytes.Contains(out, []byte("\x1b]8;;\x1b\\!")) {
		t.Errorf("missing OSC 8 close sequence before '!' in output: %q", out)
	}

	// A link on the last dirty cell of a frame must still be closed at the end
	// of the frame so plain cells drawn in the next frame do not inherit it.
	a.applyFrame(protocol.Frame{
		Full: false, Cols: 12, Rows: 2,
		Cells: []protocol.Cell{
			{Row: 1, Col: 0, Ch: 'L', FG: protocol.ColorDefault, BG: protocol.ColorDefault, URL: "https://end.example"},
			{Row: 1, Col: 1, Ch: 'k', FG: protocol.ColorDefault, BG: protocol.ColorDefault, URL: "https://end.example"},
		},
	})
	screen.Show()
	out = raw.take()
	if !bytes.Contains(out, []byte("\x1b]8;;https://end.example\x1b\\Lk")) || !bytes.HasSuffix(out, osc8CloseST) {
		t.Errorf("dangling OSC 8 link at end of frame was not closed: %q", out)
	}
}
