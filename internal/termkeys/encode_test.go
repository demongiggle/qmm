package termkeys

import (
	"bytes"
	"testing"

	"github.com/demongiggle/qmm/internal/protocol"
)

func TestEncode(t *testing.T) {
	legacy := Mode{}
	legacyApp := Mode{AppCursor: true}
	mok1 := Mode{ModifyOtherKeys: 1}
	mok2 := Mode{ModifyOtherKeys: 2}
	kitty1 := Mode{KittyFlags: 1}
	kittyAll := Mode{KittyFlags: 9}      // disambiguate + report all keys
	kittyAllText := Mode{KittyFlags: 25} // disambiguate + report all keys + associated text
	kittyAndMOK := Mode{KittyFlags: 1, ModifyOtherKeys: 2}

	cases := []struct {
		name string
		ev   protocol.KeyEvent
		mode Mode
		want string
	}{
		// Plain text
		{"legacy rune", protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'a'}, legacy, "a"},
		{"legacy utf8", protocol.KeyEvent{Key: protocol.KeyRune, Rune: '€'}, legacy, "€"},
		{"kitty1 plain rune", protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'a'}, kitty1, "a"},
		{"kitty1 capital rune", protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'A'}, kitty1, "A"},
		{"kitty report-all rune", protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'a'}, kittyAll, "\x1b[97u"},
		{"kitty report-all capital", protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'A'}, kittyAll, "\x1b[97;2u"},
		{"kitty report-all+text", protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'a'}, kittyAllText, "\x1b[97;;97u"},
		{"kitty report-all+text capital", protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'A'}, kittyAllText, "\x1b[97;2;65u"},

		// Enter across modes
		{"legacy enter", protocol.KeyEvent{Key: protocol.KeyEnter}, legacy, "\r"},
		{"legacy alt-enter", protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModAlt}, legacy, "\x1b\r"},
		{"legacy shift-enter", protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModShift}, legacy, "\r"},
		{"legacy ctrl-enter", protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModCtrl}, legacy, "\r"},
		{"legacy alt-shift-enter", protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModAlt | protocol.ModShift}, legacy, "\x1b\r"},
		{"mok1 shift-enter", protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModShift}, mok1, "\x1b[27;2;13~"},
		{"mok1 alt-enter stays esc-cr", protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModAlt}, mok1, "\x1b\r"},
		{"mok2 alt-enter", protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModAlt}, mok2, "\x1b[27;3;13~"},
		{"mok2 ctrl-enter", protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModCtrl}, mok2, "\x1b[27;5;13~"},
		{"mok2 ctrl-shift-enter", protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModCtrl | protocol.ModShift}, mok2, "\x1b[27;6;13~"},
		{"kitty1 enter", protocol.KeyEvent{Key: protocol.KeyEnter}, kitty1, "\r"},
		{"kitty report-all enter", protocol.KeyEvent{Key: protocol.KeyEnter}, kittyAll, "\x1b[13u"},
		{"kitty1 shift-enter", protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModShift}, kitty1, "\x1b[13;2u"},
		{"kitty1 alt-enter", protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModAlt}, kitty1, "\x1b[13;3u"},
		{"kitty1 alt-shift-enter", protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModAlt | protocol.ModShift}, kitty1, "\x1b[13;4u"},
		{"kitty1 ctrl-enter", protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModCtrl}, kitty1, "\x1b[13;5u"},
		{"kitty1 ctrl-shift-enter", protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModCtrl | protocol.ModShift}, kitty1, "\x1b[13;6u"},
		{"kitty1 alt-ctrl-enter", protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModAlt | protocol.ModCtrl}, kitty1, "\x1b[13;7u"},
		{"kitty1 super-enter", protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModMeta}, kitty1, "\x1b[13;9u"},
		{"kitty overrides mok", protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModCtrl}, kittyAndMOK, "\x1b[13;5u"},

		// Tab across modes
		{"legacy tab", protocol.KeyEvent{Key: protocol.KeyTab}, legacy, "\t"},
		{"legacy shift-tab", protocol.KeyEvent{Key: protocol.KeyTab, Mods: protocol.ModShift}, legacy, "\x1b[Z"},
		{"legacy alt-shift-tab", protocol.KeyEvent{Key: protocol.KeyTab, Mods: protocol.ModAlt | protocol.ModShift}, legacy, "\x1b\x1b[Z"},
		{"mok1 shift-tab stays backtab", protocol.KeyEvent{Key: protocol.KeyTab, Mods: protocol.ModShift}, mok1, "\x1b[Z"},
		{"mok1 ctrl-tab", protocol.KeyEvent{Key: protocol.KeyTab, Mods: protocol.ModCtrl}, mok1, "\x1b[27;5;9~"},
		{"mok1 ctrl-shift-tab", protocol.KeyEvent{Key: protocol.KeyTab, Mods: protocol.ModCtrl | protocol.ModShift}, mok1, "\x1b[27;6;9~"},
		{"kitty1 tab", protocol.KeyEvent{Key: protocol.KeyTab}, kitty1, "\t"},
		{"kitty1 shift-tab", protocol.KeyEvent{Key: protocol.KeyTab, Mods: protocol.ModShift}, kitty1, "\x1b[9;2u"},
		{"kitty1 ctrl-tab", protocol.KeyEvent{Key: protocol.KeyTab, Mods: protocol.ModCtrl}, kitty1, "\x1b[9;5u"},
		{"kitty1 ctrl-shift-tab", protocol.KeyEvent{Key: protocol.KeyTab, Mods: protocol.ModCtrl | protocol.ModShift}, kitty1, "\x1b[9;6u"},

		// Backspace & Escape
		{"legacy backspace", protocol.KeyEvent{Key: protocol.KeyBackspace}, legacy, "\x7f"},
		{"legacy ctrl-backspace", protocol.KeyEvent{Key: protocol.KeyBackspace, Mods: protocol.ModCtrl}, legacy, "\x08"},
		{"mok1 shift-backspace", protocol.KeyEvent{Key: protocol.KeyBackspace, Mods: protocol.ModShift}, mok1, "\x1b[27;2;127~"},
		{"mok2 ctrl-backspace", protocol.KeyEvent{Key: protocol.KeyBackspace, Mods: protocol.ModCtrl}, mok2, "\x1b[27;5;127~"},
		{"kitty1 backspace", protocol.KeyEvent{Key: protocol.KeyBackspace}, kitty1, "\x7f"},
		{"kitty1 shift-backspace", protocol.KeyEvent{Key: protocol.KeyBackspace, Mods: protocol.ModShift}, kitty1, "\x1b[127;2u"},
		{"kitty1 ctrl-backspace", protocol.KeyEvent{Key: protocol.KeyBackspace, Mods: protocol.ModCtrl}, kitty1, "\x1b[127;5u"},
		{"legacy escape", protocol.KeyEvent{Key: protocol.KeyEscape}, legacy, "\x1b"},
		{"mok2 alt-escape", protocol.KeyEvent{Key: protocol.KeyEscape, Mods: protocol.ModAlt}, mok2, "\x1b[27;3;27~"},
		{"kitty1 escape", protocol.KeyEvent{Key: protocol.KeyEscape}, kitty1, "\x1b[27u"},
		{"kitty1 ctrl-escape", protocol.KeyEvent{Key: protocol.KeyEscape, Mods: protocol.ModCtrl}, kitty1, "\x1b[27;5u"},

		// Control punctuation, space, digits, and disambiguated Ctrl+I/M/H/[
		{"legacy ctrl-space", protocol.KeyEvent{Key: protocol.KeyRune, Rune: ' ', Mods: protocol.ModCtrl}, legacy, "\x00"},
		{"legacy ctrl-leftsq", protocol.KeyEvent{Key: protocol.KeyRune, Rune: '[', Mods: protocol.ModCtrl}, legacy, "\x1b"},
		{"legacy ctrl-backslash", protocol.KeyEvent{Key: protocol.KeyRune, Rune: '\\', Mods: protocol.ModCtrl}, legacy, "\x1c"},
		{"legacy ctrl-rightsq", protocol.KeyEvent{Key: protocol.KeyRune, Rune: ']', Mods: protocol.ModCtrl}, legacy, "\x1d"},
		{"legacy ctrl-carat", protocol.KeyEvent{Key: protocol.KeyRune, Rune: '^', Mods: protocol.ModCtrl}, legacy, "\x1e"},
		{"legacy ctrl-underscore", protocol.KeyEvent{Key: protocol.KeyRune, Rune: '_', Mods: protocol.ModCtrl}, legacy, "\x1f"},
		{"legacy ctrl-slash", protocol.KeyEvent{Key: protocol.KeyRune, Rune: '/', Mods: protocol.ModCtrl}, legacy, "\x1f"},
		{"legacy alt-shift-a", protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'a', Mods: protocol.ModAlt | protocol.ModShift}, legacy, "\x1bA"},
		{"mok1 shift-space", protocol.KeyEvent{Key: protocol.KeyRune, Rune: ' ', Mods: protocol.ModShift}, mok1, "\x1b[27;2;32~"},
		{"mok1 ctrl-slash", protocol.KeyEvent{Key: protocol.KeyRune, Rune: '/', Mods: protocol.ModCtrl}, mok1, "\x1b[27;5;47~"},
		{"mok1 ctrl-1", protocol.KeyEvent{Key: protocol.KeyRune, Rune: '1', Mods: protocol.ModCtrl}, mok1, "\x1b[27;5;49~"},
		{"mok1 ctrl-shift-c", protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'c', Mods: protocol.ModCtrl | protocol.ModShift}, mok1, "\x1b[27;6;99~"},
		{"mok2 ctrl-space", protocol.KeyEvent{Key: protocol.KeyRune, Rune: ' ', Mods: protocol.ModCtrl}, mok2, "\x1b[27;5;32~"},
		{"kitty1 shift-space stays space", protocol.KeyEvent{Key: protocol.KeyRune, Rune: ' ', Mods: protocol.ModShift}, kitty1, " "},
		{"kitty report-all shift-space", protocol.KeyEvent{Key: protocol.KeyRune, Rune: ' ', Mods: protocol.ModShift}, kittyAll, "\x1b[32;2u"},
		{"kitty1 ctrl-space", protocol.KeyEvent{Key: protocol.KeyRune, Rune: ' ', Mods: protocol.ModCtrl}, kitty1, "\x1b[32;5u"},
		{"kitty1 ctrl-i", protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'i', Mods: protocol.ModCtrl}, kitty1, "\x1b[105;5u"},
		{"kitty1 ctrl-m", protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'm', Mods: protocol.ModCtrl}, kitty1, "\x1b[109;5u"},
		{"kitty1 ctrl-leftsq", protocol.KeyEvent{Key: protocol.KeyRune, Rune: '[', Mods: protocol.ModCtrl}, kitty1, "\x1b[91;5u"},
		{"kitty1 ctrl-slash", protocol.KeyEvent{Key: protocol.KeyRune, Rune: '/', Mods: protocol.ModCtrl}, kitty1, "\x1b[47;5u"},
		{"kitty1 ctrl-shift-c", protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'c', Mods: protocol.ModCtrl | protocol.ModShift}, kitty1, "\x1b[99;6u"},
		{"kitty1 alt-shift-a", protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'a', Mods: protocol.ModAlt | protocol.ModShift}, kitty1, "\x1b[97;4u"},
		{"kitty1 hyper-k", protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'k', Mods: protocol.ModHyper}, kitty1, "\x1b[107;17u"},

		// Cursor & function keys (normal, DECCKM app mode, F13-F24)
		{"cursor normal", protocol.KeyEvent{Key: protocol.KeyUp}, legacy, "\x1b[A"},
		{"cursor app", protocol.KeyEvent{Key: protocol.KeyUp}, legacyApp, "\x1bOA"},
		{"home app", protocol.KeyEvent{Key: protocol.KeyHome}, legacyApp, "\x1bOH"},
		{"end app", protocol.KeyEvent{Key: protocol.KeyEnd}, legacyApp, "\x1bOF"},
		{"ctrl-up app stays CSI", protocol.KeyEvent{Key: protocol.KeyUp, Mods: protocol.ModCtrl}, legacyApp, "\x1b[1;5A"},
		{"f1", protocol.KeyEvent{Key: protocol.KeyF1}, legacy, "\x1bOP"},
		{"ctrl-f1", protocol.KeyEvent{Key: protocol.KeyF1, Mods: protocol.ModCtrl}, legacy, "\x1b[1;5P"},
		{"f13 legacy", protocol.KeyEvent{Key: protocol.KeyF13}, legacy, "\x1b[25~"},
		{"f20 legacy", protocol.KeyEvent{Key: protocol.KeyF20}, legacy, "\x1b[34~"},
		{"f24 legacy", protocol.KeyEvent{Key: protocol.KeyF24}, legacy, "\x1b[57387u"},
		{"f13 kitty", protocol.KeyEvent{Key: protocol.KeyF13}, kitty1, "\x1b[57376u"},
		{"ctrl-f13 kitty", protocol.KeyEvent{Key: protocol.KeyF13, Mods: protocol.ModCtrl}, kitty1, "\x1b[57376;5u"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Encode(tc.ev, tc.mode)
			if !bytes.Equal(got, []byte(tc.want)) {
				t.Fatalf("Encode(%+v, %+v) = %q, want %q", tc.ev, tc.mode, got, tc.want)
			}
		})
	}
}

func TestTranslateAppCursor(t *testing.T) {
	cases := []struct {
		name string
		in   string
		app  bool
		want string
	}{
		{"home normal", "\x1b[H", false, "\x1b[H"},
		{"home app", "\x1b[H", true, "\x1bOH"},
		{"end normal", "\x1b[F", false, "\x1b[F"},
		{"end app", "\x1b[F", true, "\x1bOF"},
		{"up app", "\x1b[A", true, "\x1bOA"},
		{"down app", "\x1b[B", true, "\x1bOB"},
		{"right app", "\x1b[C", true, "\x1bOC"},
		{"left app", "\x1b[D", true, "\x1bOD"},
		{"ctrl-home app stays CSI", "\x1b[1;5H", true, "\x1b[1;5H"},
		{"ctrl-up app stays CSI", "\x1b[1;5A", true, "\x1b[1;5A"},
		{"plain text untouched", "hello", true, "hello"},
		{"empty", "", true, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := string(TranslateAppCursor([]byte(tc.in), tc.app))
			if got != tc.want {
				t.Fatalf("TranslateAppCursor(%q, app=%v) = %q, want %q", tc.in, tc.app, got, tc.want)
			}
		})
	}
}

func TestTranslateExtendedKeys(t *testing.T) {
	cases := []struct {
		name  string
		in    string
		kitty int
		mok   int
		want  string
	}{
		{"legacy shift-enter", "\x1b[27;2;13~", 0, 0, "\r"},
		{"legacy ctrl-enter", "\x1b[27;5;13~", 0, 0, "\r"},
		{"legacy alt-shift-enter", "\x1b[27;4;13~", 0, 0, "\x1b\r"},
		{"legacy ctrl-shift-c untouched", "\x1b[27;6;99~", 0, 0, "\x1b[27;6;99~"},
		{"mok1 shift-enter", "\x1b[27;2;13~", 0, 1, "\x1b[27;2;13~"},
		{"mok2 ctrl-enter", "\x1b[27;5;13~", 0, 2, "\x1b[27;5;13~"},
		{"kitty shift-enter", "\x1b[27;2;13~", 1, 0, "\x1b[13;2u"},
		{"kitty ctrl-enter", "\x1b[27;5;13~", 1, 0, "\x1b[13;5u"},
		{"kitty ctrl-shift-a", "\x1b[27;6;97~", 1, 0, "\x1b[97;6u"},
		{"kitty overrides mok", "\x1b[27;5;13~", 1, 2, "\x1b[13;5u"},
		{"mixed batch kitty", "hi\x1b[27;2;13~there\x1b[1;5A", 1, 0, "hi\x1b[13;2uthere\x1b[1;5A"},
		{"malformed untouched", "\x1b[27;x;13~", 1, 0, "\x1b[27;x;13~"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := string(TranslateExtendedKeys([]byte(tc.in), tc.kitty, tc.mok))
			if got != tc.want {
				t.Fatalf("TranslateExtendedKeys(%q, kitty=%d, mok=%d) = %q, want %q", tc.in, tc.kitty, tc.mok, got, tc.want)
			}
		})
	}
}
