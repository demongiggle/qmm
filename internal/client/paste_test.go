package client

import (
	"bytes"
	"fmt"
	"io"
	"testing"

	"github.com/gdamore/tcell/v2"

	"github.com/demongiggle/qmm/internal/protocol"
)

func TestBracketedPasteNormalizesLineEndings(t *testing.T) {
	cases := []struct {
		name   string
		events []*tcell.EventKey
		want   []byte
	}{
		{
			name: "crlf collapsed to single cr",
			events: []*tcell.EventKey{
				key('a', tcell.KeyRune, tcell.ModNone),
				key(0, tcell.KeyEnter, tcell.ModNone),
				key(0, tcell.KeyCtrlJ, tcell.ModCtrl),
				key('b', tcell.KeyRune, tcell.ModNone),
				key(0, tcell.KeyEnter, tcell.ModNone),
				key(0, tcell.KeyCtrlJ, tcell.ModCtrl),
			},
			want: []byte("a\rb\r"),
		},
		{
			name: "win32 rune crlf collapsed to single cr",
			events: []*tcell.EventKey{
				key('a', tcell.KeyRune, tcell.ModNone),
				key('\r', tcell.KeyRune, tcell.ModNone),
				key('\n', tcell.KeyRune, tcell.ModNone),
				key('b', tcell.KeyRune, tcell.ModNone),
			},
			want: []byte("a\rb"),
		},
		{
			name: "blank lines preserved",
			events: []*tcell.EventKey{
				key('a', tcell.KeyRune, tcell.ModNone),
				key(0, tcell.KeyEnter, tcell.ModNone),
				key(0, tcell.KeyCtrlJ, tcell.ModCtrl),
				key(0, tcell.KeyEnter, tcell.ModNone),
				key(0, tcell.KeyCtrlJ, tcell.ModCtrl),
				key('b', tcell.KeyRune, tcell.ModNone),
			},
			want: []byte("a\r\rb"),
		},
		{
			name: "standalone lf normalized to cr",
			events: []*tcell.EventKey{
				key('a', tcell.KeyRune, tcell.ModNone),
				key(0, tcell.KeyCtrlJ, tcell.ModCtrl),
				key('界', tcell.KeyRune, tcell.ModNone),
				key(0, tcell.KeyTab, tcell.ModNone),
				key('z', tcell.KeyRune, tcell.ModNone),
			},
			want: []byte("a\r界\tz"),
		},
		{
			name: "standalone NewEventKey rune lf normalized to cr",
			events: []*tcell.EventKey{
				key('a', tcell.KeyRune, tcell.ModNone),
				key('\n', tcell.KeyRune, tcell.ModNone),
				key('b', tcell.KeyRune, tcell.ModNone),
			},
			want: []byte("a\rb"),
		},
		{
			name: "conpty win32 ctrl-enter lf normalized to cr",
			events: []*tcell.EventKey{
				key('a', tcell.KeyRune, tcell.ModNone),
				key(0, tcell.KeyEnter, tcell.ModCtrl),
				key('b', tcell.KeyRune, tcell.ModNone),
				key(0, tcell.KeyEnter, tcell.ModCtrl),
				key(0, tcell.KeyEnter, tcell.ModCtrl),
				key('c', tcell.KeyRune, tcell.ModNone),
			},
			want: []byte("a\rb\r\rc"),
		},
		{
			name: "conpty win32 cr plus ctrl-enter lf collapsed to single cr",
			events: []*tcell.EventKey{
				key('a', tcell.KeyRune, tcell.ModNone),
				key(0, tcell.KeyEnter, tcell.ModNone),
				key(0, tcell.KeyEnter, tcell.ModCtrl),
				key('b', tcell.KeyRune, tcell.ModNone),
			},
			want: []byte("a\rb"),
		},
		{
			name: "modified special keys never emit modifyOtherKeys escapes",
			events: []*tcell.EventKey{
				key('x', tcell.KeyRune, tcell.ModNone),
				key(0, tcell.KeyEnter, tcell.ModShift),
				key(0, tcell.KeyTab, tcell.ModCtrl),
				key(0, tcell.KeyBackspace, tcell.ModShift),
				key('y', tcell.KeyRune, tcell.ModNone),
			},
			want: []byte("x\r\t\x7fy"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newMouseFixture(t, 80, 24, testFrame(80, 24))
			f.attach.codec.SetCapabilities(protocol.CapKeyEvent | protocol.CapPaste)
			f.server.SetCapabilities(protocol.CapKeyEvent | protocol.CapPaste)

			f.attach.handlePaste(tcell.NewEventPaste(true))
			for _, ev := range tc.events {
				f.attach.handleKey(ev)
			}
			f.attach.handlePaste(tcell.NewEventPaste(false))

			msg, ok := f.nextAction().(protocol.Paste)
			if !ok {
				t.Fatalf("expected protocol.Paste, got %T", msg)
			}
			if !bytes.Equal(msg.Data, tc.want) {
				t.Fatalf("paste data = %q, want %q", msg.Data, tc.want)
			}
		})
	}
}

func TestBracketedPasteFallsBackToNormalizedInputForLegacyServer(t *testing.T) {
	f := newMouseFixture(t, 80, 24, testFrame(80, 24))

	f.attach.handlePaste(tcell.NewEventPaste(true))
	f.attach.handleKey(key('x', tcell.KeyRune, tcell.ModNone))
	f.attach.handleKey(key(0, tcell.KeyEnter, tcell.ModNone))
	f.attach.handleKey(key(0, tcell.KeyCtrlJ, tcell.ModCtrl))
	f.attach.handleKey(key('y', tcell.KeyRune, tcell.ModNone))
	f.attach.handlePaste(tcell.NewEventPaste(false))

	msg, ok := f.nextAction().(protocol.Input)
	if !ok {
		t.Fatalf("expected protocol.Input fallback, got %T", msg)
	}
	if !bytes.Equal(msg.Data, []byte("x\ry")) {
		t.Fatalf("fallback input = %q, want %q", msg.Data, "x\ry")
	}
}

type pipeTty struct {
	*fakeTty
	r *io.PipeReader
	w *io.PipeWriter
}

func newPipeTty(cols, rows int) *pipeTty {
	r, w := io.Pipe()
	return &pipeTty{fakeTty: newFakeTty(cols, rows), r: r, w: w}
}

func (p *pipeTty) Read(b []byte) (int, error) { return p.r.Read(b) }
func (p *pipeTty) Drain() error {
	_ = p.w.Close()
	_ = p.r.Close()
	return p.fakeTty.Drain()
}
func (p *pipeTty) Close() error { return p.Drain() }

func win32ASCIIBytes(s string) []byte {
	var out bytes.Buffer
	for i := 0; i < len(s); i++ {
		fmt.Fprintf(&out, "\x1b[0;0;%d;1;0;1_", s[i])
	}
	return out.Bytes()
}

// conptyWin32PasteBytes mirrors how Windows ConPTY encodes pasted ASCII under
// win32-input-mode: bracketed-paste delimiters pass through as Vk=0/Sc=0, CR
// uses VK_RETURN (13), and LF uses VkKeyScanW('\n') = VK_RETURN + Ctrl
// (13;28;10;1;8;1_).
func conptyWin32PasteBytes(s string) []byte {
	var out bytes.Buffer
	out.Write(win32ASCIIBytes("\x1b[200~"))
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\r':
			out.WriteString("\x1b[13;28;13;1;0;1_")
		case '\n':
			out.WriteString("\x1b[13;28;10;1;8;1_")
		default:
			fmt.Fprintf(&out, "\x1b[0;0;%d;1;0;1_", s[i])
		}
	}
	out.Write(win32ASCIIBytes("\x1b[201~"))
	return out.Bytes()
}

func TestBracketedPasteEndToEndThroughTcell(t *testing.T) {
	ti, err := tcell.LookupTerminfo("xterm-256color")
	if err != nil {
		t.Fatalf("LookupTerminfo: %v", err)
	}
	tty := newPipeTty(80, 24)
	screen, err := tcell.NewTerminfoScreenFromTtyTerminfo(newSteadyCursorTty(tty, ti), ti)
	if err != nil {
		t.Fatalf("NewTerminfoScreenFromTtyTerminfo: %v", err)
	}
	if err := screen.Init(); err != nil {
		t.Fatalf("screen.Init: %v", err)
	}
	screen.EnablePaste()
	defer screen.Fini()

	if out := tty.take(); !bytes.Contains(out, []byte("\x1b[?2004h")) {
		t.Fatalf("EnablePaste did not emit DEC mode 2004 enable: %q", out)
	}

	f := newMouseFixture(t, 80, 24, testFrame(80, 24))
	f.attach.codec.SetCapabilities(protocol.CapKeyEvent | protocol.CapPaste)
	f.server.SetCapabilities(protocol.CapKeyEvent | protocol.CapPaste)

	cases := []struct {
		name string
		wire []byte
		want []byte
	}{
		{
			name: "raw utf8 bracketed paste with crlf",
			wire: []byte("\x1b[200~line1\r\nline2\r\nline3\x1b[201~"),
			want: []byte("line1\rline2\rline3"),
		},
		{
			name: "win32-input-mode bracketed paste with crlf",
			wire: win32ASCIIBytes("\x1b[200~first\r\nsecond\r\n\x1b[201~"),
			want: []byte("first\rsecond\r"),
		},
		{
			name: "conpty win32-input-mode bracketed paste with lf",
			wire: conptyWin32PasteBytes("line1\nline2\n\nline3"),
			want: []byte("line1\rline2\r\rline3"),
		},
		{
			name: "conpty win32-input-mode bracketed paste with crlf",
			wire: conptyWin32PasteBytes("first\r\nsecond\r\n"),
			want: []byte("first\rsecond\r"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			go func() {
				_, _ = tty.w.Write(tc.wire)
			}()
			for {
				ev := screen.PollEvent()
				switch ev := ev.(type) {
				case *tcell.EventPaste:
					f.attach.handlePaste(ev)
					if ev.End() {
						msg, ok := f.nextAction().(protocol.Paste)
						if !ok {
							t.Fatalf("expected protocol.Paste, got %T", msg)
						}
						if !bytes.Equal(msg.Data, tc.want) {
							t.Fatalf("paste data = %q, want %q", msg.Data, tc.want)
						}
						return
					}
				case *tcell.EventKey:
					f.attach.handleKey(ev)
				}
			}
		})
	}
}
