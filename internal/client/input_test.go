package client

import (
	"bytes"
	"testing"

	"github.com/gdamore/tcell/v2"

	"github.com/demongiggle/qmm/internal/protocol"
)

func key(r rune, k tcell.Key, mods tcell.ModMask) *tcell.EventKey {
	return tcell.NewEventKey(k, r, mods)
}

func TestEncodeKey(t *testing.T) {
	cases := []struct {
		name string
		k    *tcell.EventKey
		want []byte
	}{
		{"rune", key('a', tcell.KeyRune, tcell.ModNone), []byte("a")},
		{"utf8 rune", key('€', tcell.KeyRune, tcell.ModNone), []byte("€")},
		{"shifted pipe", key('|', tcell.KeyRune, tcell.ModShift), []byte("|")},
		{"shifted ampersand", key('&', tcell.KeyRune, tcell.ModShift), []byte("&")},
		{"hyphen", key('-', tcell.KeyRune, tcell.ModNone), []byte("-")},
		{"ctrl-a (KeyRune)", key('a', tcell.KeyRune, tcell.ModCtrl), []byte{0x01}},
		{"ctrl-a (KeyCtrlA)", key(0, tcell.KeyCtrlA, tcell.ModCtrl), []byte{0x01}},
		{"ctrl-shift-a", key('A', tcell.KeyRune, tcell.ModCtrl|tcell.ModShift), []byte("\x1b[27;6;97~")},
		{"ctrl-shift-c", key('C', tcell.KeyRune, tcell.ModCtrl|tcell.ModShift), []byte("\x1b[27;6;99~")},
		{"ctrl-shift-c lowercase", key('c', tcell.KeyRune, tcell.ModCtrl|tcell.ModShift), []byte("\x1b[27;6;99~")},
		{"ctrl-shift-c (KeyCtrlC)", key(0, tcell.KeyCtrlC, tcell.ModCtrl|tcell.ModShift), []byte("\x1b[27;6;99~")},
		{"ctrl-c (KeyCtrlC) stays plain", key(0, tcell.KeyCtrlC, tcell.ModCtrl), []byte{0x03}},
		{"ctrl-shift-y", key('Y', tcell.KeyRune, tcell.ModCtrl|tcell.ModShift), []byte("\x1b[27;6;121~")},
		{"alt-a", key('a', tcell.KeyRune, tcell.ModAlt), []byte{0x1b, 'a'}},
		{"alt-ctrl-a", key('a', tcell.KeyRune, tcell.ModAlt|tcell.ModCtrl), []byte{0x1b, 0x01}},
		{"enter", key(0, tcell.KeyEnter, tcell.ModNone), []byte("\r")},
		{"alt-enter", key(0, tcell.KeyEnter, tcell.ModAlt), []byte{0x1b, '\r'}},
		{"shift-enter", key(0, tcell.KeyEnter, tcell.ModShift), []byte("\x1b[27;2;13~")},
		{"alt-shift-enter", key(0, tcell.KeyEnter, tcell.ModAlt|tcell.ModShift), []byte("\x1b[27;4;13~")},
		{"ctrl-enter", key(0, tcell.KeyEnter, tcell.ModCtrl), []byte("\x1b[27;5;13~")},
		{"ctrl-shift-enter", key(0, tcell.KeyEnter, tcell.ModCtrl|tcell.ModShift), []byte("\x1b[27;6;13~")},
		{"alt-ctrl-enter", key(0, tcell.KeyEnter, tcell.ModAlt|tcell.ModCtrl), []byte("\x1b[27;7;13~")},
		{"alt-ctrl-shift-enter", key(0, tcell.KeyEnter, tcell.ModAlt|tcell.ModCtrl|tcell.ModShift), []byte("\x1b[27;8;13~")},
		{"tab", key(0, tcell.KeyTab, tcell.ModNone), []byte("\t")},
		{"escape", key(0, tcell.KeyEscape, tcell.ModNone), []byte{0x1b}},
		{"alt-escape stays single esc", key(0, tcell.KeyEscape, tcell.ModAlt), []byte{0x1b}},
		{"backspace", key(0, tcell.KeyBackspace, tcell.ModNone), []byte{0x7f}},
		{"ctrl-backspace", key(0, tcell.KeyBackspace, tcell.ModCtrl), []byte{0x08}},
		{"alt-backspace", key(0, tcell.KeyBackspace, tcell.ModAlt), []byte{0x1b, 0x7f}},
		{"up", key(0, tcell.KeyUp, tcell.ModNone), []byte("\x1b[A")},
		{"ctrl-up", key(0, tcell.KeyUp, tcell.ModCtrl), []byte("\x1b[1;5A")},
		{"alt-up", key(0, tcell.KeyUp, tcell.ModAlt), []byte("\x1b[1;3A")},
		{"ctrl-alt-up", key(0, tcell.KeyUp, tcell.ModCtrl|tcell.ModAlt), []byte("\x1b[1;7A")},
		{"left", key(0, tcell.KeyLeft, tcell.ModNone), []byte("\x1b[D")},
		{"home", key(0, tcell.KeyHome, tcell.ModNone), []byte("\x1b[H")},
		{"ctrl-home", key(0, tcell.KeyHome, tcell.ModCtrl), []byte("\x1b[1;5H")},
		{"end", key(0, tcell.KeyEnd, tcell.ModNone), []byte("\x1b[F")},
		{"pgup", key(0, tcell.KeyPgUp, tcell.ModNone), []byte("\x1b[5~")},
		{"ctrl-pgup", key(0, tcell.KeyPgUp, tcell.ModCtrl), []byte("\x1b[5;5~")},
		{"alt-pgup", key(0, tcell.KeyPgUp, tcell.ModAlt), []byte("\x1b[5;3~")},
		{"pgdn", key(0, tcell.KeyPgDn, tcell.ModNone), []byte("\x1b[6~")},
		{"delete", key(0, tcell.KeyDelete, tcell.ModNone), []byte("\x1b[3~")},
		{"insert", key(0, tcell.KeyInsert, tcell.ModNone), []byte("\x1b[2~")},
		{"f1", key(0, tcell.KeyF1, tcell.ModNone), []byte("\x1bOP")},
		{"f2", key(0, tcell.KeyF2, tcell.ModNone), []byte("\x1bOQ")},
		{"ctrl-f1", key(0, tcell.KeyF1, tcell.ModCtrl), []byte("\x1b[1;5P")},
		{"backtab", key(0, tcell.KeyBacktab, tcell.ModShift), []byte("\x1b[Z")},
		{"alt-backtab", key(0, tcell.KeyBacktab, tcell.ModAlt), []byte("\x1b\x1b[Z")},
		{"shift-up", key(0, tcell.KeyUp, tcell.ModShift), []byte("\x1b[1;2A")},
		{"shift-left", key(0, tcell.KeyLeft, tcell.ModShift), []byte("\x1b[1;2D")},
		{"shift-right", key(0, tcell.KeyRight, tcell.ModShift), []byte("\x1b[1;2C")},
		{"ctrl+shift-up", key(0, tcell.KeyUp, tcell.ModCtrl|tcell.ModShift), []byte("\x1b[1;6A")},
		{"alt+shift-up", key(0, tcell.KeyUp, tcell.ModAlt|tcell.ModShift), []byte("\x1b[1;4A")},
		{"ctrl+alt+shift-up", key(0, tcell.KeyUp, tcell.ModCtrl|tcell.ModAlt|tcell.ModShift), []byte("\x1b[1;8A")},
		{"shift-f5", key(0, tcell.KeyF5, tcell.ModShift), []byte("\x1b[15;2~")},
		{"shift-pgup", key(0, tcell.KeyPgUp, tcell.ModShift), []byte("\x1b[5;2~")},
		{"shift-f1", key(0, tcell.KeyF1, tcell.ModShift), []byte("\x1b[1;2P")},
		{"shift+ctrl+f1", key(0, tcell.KeyF1, tcell.ModShift|tcell.ModCtrl), []byte("\x1b[1;6P")},
		{"f5", key(0, tcell.KeyF5, tcell.ModNone), []byte("\x1b[15~")},
		{"f12", key(0, tcell.KeyF12, tcell.ModNone), []byte("\x1b[24~")},
		{"ctrl-f5", key(0, tcell.KeyF5, tcell.ModCtrl), []byte("\x1b[15;5~")},
		{"ctrl-space", key(0, tcell.KeyCtrlSpace, tcell.ModCtrl), []byte{0x00}},
		{"ctrl-leftsq", key(0, tcell.KeyCtrlLeftSq, tcell.ModCtrl), []byte{0x1b}},
		{"ctrl-backslash", key(0, tcell.KeyCtrlBackslash, tcell.ModCtrl), []byte{0x1c}},
		{"ctrl-rightsq", key(0, tcell.KeyCtrlRightSq, tcell.ModCtrl), []byte{0x1d}},
		{"ctrl-carat", key(0, tcell.KeyCtrlCarat, tcell.ModCtrl), []byte{0x1e}},
		{"ctrl-underscore", key(0, tcell.KeyCtrlUnderscore, tcell.ModCtrl), []byte{0x1f}},
		{"ctrl-slash", key('/', tcell.KeyRune, tcell.ModCtrl), []byte{0x1f}},
		{"ctrl-tab", key(0, tcell.KeyTab, tcell.ModCtrl), []byte("\x1b[27;5;9~")},
		{"ctrl-shift-tab", key(0, tcell.KeyBacktab, tcell.ModCtrl), []byte("\x1b[27;6;9~")},
		{"shift-backspace", key(0, tcell.KeyBackspace, tcell.ModShift), []byte("\x1b[27;2;127~")},
		{"f13", key(0, tcell.KeyF13, tcell.ModNone), []byte("\x1b[25~")},
		{"f20", key(0, tcell.KeyF20, tcell.ModNone), []byte("\x1b[34~")},
		{"f24", key(0, tcell.KeyF24, tcell.ModNone), []byte("\x1b[57387u")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := encodeKey(tc.k)
			if !bytes.Equal(got, tc.want) {
				t.Fatalf("encodeKey = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestKeyEventFromTcell(t *testing.T) {
	cases := []struct {
		name string
		ev   *tcell.EventKey
		want protocol.KeyEvent
	}{
		{"shift-enter", key(0, tcell.KeyEnter, tcell.ModShift), protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModShift}},
		{"ctrl-enter", key(0, tcell.KeyEnter, tcell.ModCtrl), protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModCtrl}},
		{"ctrl-shift-tab via backtab", key(0, tcell.KeyBacktab, tcell.ModCtrl), protocol.KeyEvent{Key: protocol.KeyTab, Mods: protocol.ModCtrl | protocol.ModShift}},
		{"ctrl-shift-space preserved", key(' ', tcell.KeyRune, tcell.ModCtrl|tcell.ModShift), protocol.KeyEvent{Key: protocol.KeyRune, Rune: ' ', Mods: protocol.ModCtrl | protocol.ModShift}},
		{"shifted printable drops lone shift", key('|', tcell.KeyRune, tcell.ModShift), protocol.KeyEvent{Key: protocol.KeyRune, Rune: '|'}},
		{"ctrl-shift-c from KeyCtrlC", key(0, tcell.KeyCtrlC, tcell.ModCtrl|tcell.ModShift), protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'c', Mods: protocol.ModCtrl | protocol.ModShift}},
		{"ctrl-shift-c from KeyRune", key('C', tcell.KeyRune, tcell.ModCtrl|tcell.ModShift), protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'c', Mods: protocol.ModCtrl | protocol.ModShift}},
		{"alt-shift-a normalized", key('A', tcell.KeyRune, tcell.ModAlt), protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'a', Mods: protocol.ModAlt | protocol.ModShift}},
		{"ctrl-space", key(0, tcell.KeyCtrlSpace, tcell.ModCtrl), protocol.KeyEvent{Key: protocol.KeyRune, Rune: ' ', Mods: protocol.ModCtrl}},
		{"ctrl-rightsq", key(0, tcell.KeyCtrlRightSq, tcell.ModCtrl), protocol.KeyEvent{Key: protocol.KeyRune, Rune: ']', Mods: protocol.ModCtrl}},
		{"super-enter", key(0, tcell.KeyEnter, tcell.ModMeta), protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModMeta}},
		{"f13", key(0, tcell.KeyF13, tcell.ModCtrl), protocol.KeyEvent{Key: protocol.KeyF13, Mods: protocol.ModCtrl}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := keyEventFromTcell(tc.ev)
			if !ok {
				t.Fatal("keyEventFromTcell returned ok=false")
			}
			if got != tc.want {
				t.Fatalf("keyEventFromTcell = %+v, want %+v", got, tc.want)
			}
		})
	}
}
