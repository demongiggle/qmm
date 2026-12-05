// Package termkeys encodes canonical protocol.KeyEvent values into terminal
// byte sequences for a target pane's negotiated keyboard and cursor modes.
package termkeys

import (
	"strconv"
	"unicode"
	"unicode/utf8"

	"github.com/demongiggle/qmm/internal/protocol"
)

// Mode describes the input-encoding modes negotiated by a pane's virtual
// terminal.
type Mode struct {
	AppCursor       bool
	KittyFlags      int
	ModifyOtherKeys int
}

const (
	kittyFlagDisambiguate   = 1 << 0
	kittyFlagReportAllKeys  = 1 << 3
	kittyFlagAssociatedText = 1 << 4
)

// Encode converts a canonical KeyEvent into the byte sequence expected by a
// pane running in mode.
func Encode(ev protocol.KeyEvent, mode Mode) []byte {
	if seq, ok := encodeNavOrFunc(ev, mode); ok {
		return seq
	}
	if mode.KittyFlags != 0 {
		return encodeKitty(ev, mode.KittyFlags)
	}
	if mode.ModifyOtherKeys > 0 {
		return encodeModifyOtherKeys(ev, mode.ModifyOtherKeys)
	}
	return encodeLegacy(ev)
}

// EncodeWire produces the canonical xterm-style byte sequence used for
// client-to-legacy-server fallback, overlay navigation, and prefix/copy-key
// byte matching.
func EncodeWire(ev protocol.KeyEvent) []byte {
	if seq, ok := encodeNavOrFunc(ev, Mode{}); ok {
		return seq
	}
	shift := ev.Mods&protocol.ModShift != 0
	ctrl := ev.Mods&protocol.ModCtrl != 0
	alt := ev.Mods&protocol.ModAlt != 0
	extMod := ev.Mods&(protocol.ModMeta|protocol.ModHyper) != 0

	switch ev.Key {
	case protocol.KeyEnter:
		if shift || ctrl || extMod {
			return modifyOtherKeysSeq(13, ev.Mods)
		}
		return withAlt([]byte{'\r'}, alt)
	case protocol.KeyTab:
		if ctrl || extMod {
			return modifyOtherKeysSeq(9, ev.Mods)
		}
		if shift {
			return withAlt([]byte("\x1b[Z"), alt)
		}
		return withAlt([]byte{'\t'}, alt)
	case protocol.KeyEscape:
		return []byte{0x1b}
	case protocol.KeyBackspace:
		if shift || extMod {
			return modifyOtherKeysSeq(127, ev.Mods)
		}
		if ctrl {
			return withAlt([]byte{0x08}, alt)
		}
		return withAlt([]byte{0x7f}, alt)
	case protocol.KeyRune:
		r := ev.Rune
		if r == 0 {
			return nil
		}
		if ctrl && shift && isASCIILetterOrDigit(r) {
			return modifyOtherKeysSeq(int(unicode.ToLower(r)), ev.Mods)
		}
		if extMod {
			return modifyOtherKeysSeq(int(unicode.ToLower(r)), ev.Mods)
		}
		if ctrl {
			if b, ok := legacyCtrlByte(r); ok {
				return withAlt([]byte{b}, alt)
			}
		}
		if shift && alt && r >= 'a' && r <= 'z' {
			r = unicode.ToUpper(r)
		}
		return withAlt(encodeRune(r), alt)
	}
	return nil
}

func encodeKitty(ev protocol.KeyEvent, flags int) []byte {
	reportAll := flags&kittyFlagReportAllKeys != 0
	reportText := flags&kittyFlagAssociatedText != 0

	switch ev.Key {
	case protocol.KeyEscape:
		return csiU(27, ev.Mods)
	case protocol.KeyEnter:
		if ev.Mods != 0 || reportAll {
			return csiU(13, ev.Mods)
		}
		return []byte{'\r'}
	case protocol.KeyTab:
		if ev.Mods != 0 || reportAll {
			return csiU(9, ev.Mods)
		}
		return []byte{'\t'}
	case protocol.KeyBackspace:
		if ev.Mods != 0 || reportAll {
			return csiU(127, ev.Mods)
		}
		return []byte{0x7f}
	case protocol.KeyRune:
		r := ev.Rune
		if r == 0 {
			return nil
		}
		hasNonShift := ev.Mods&^protocol.ModShift != 0
		if hasNonShift {
			mods := ev.Mods
			if r >= 'A' && r <= 'Z' {
				r = unicode.ToLower(r)
				mods |= protocol.ModShift
			}
			return csiU(int(r), mods)
		}
		if reportAll {
			cp := r
			mods := ev.Mods
			if cp >= 'A' && cp <= 'Z' {
				cp = unicode.ToLower(cp)
				mods |= protocol.ModShift
			}
			if reportText {
				return csiUWithText(int(cp), mods, int(r))
			}
			return csiU(int(cp), mods)
		}
		return encodeRune(r)
	}
	return nil
}

func encodeModifyOtherKeys(ev protocol.KeyEvent, level int) []byte {
	level2 := level >= 2
	shift := ev.Mods&protocol.ModShift != 0
	ctrl := ev.Mods&protocol.ModCtrl != 0
	alt := ev.Mods&protocol.ModAlt != 0
	extMod := ev.Mods&(protocol.ModMeta|protocol.ModHyper) != 0

	switch ev.Key {
	case protocol.KeyEnter:
		if shift || ctrl || extMod || (level2 && alt) {
			return modifyOtherKeysSeq(13, ev.Mods)
		}
		return withAlt([]byte{'\r'}, alt)
	case protocol.KeyTab:
		if ctrl || extMod || (shift && alt) || (level2 && alt) {
			return modifyOtherKeysSeq(9, ev.Mods)
		}
		if shift {
			return withAlt([]byte("\x1b[Z"), alt)
		}
		return withAlt([]byte{'\t'}, alt)
	case protocol.KeyBackspace:
		if shift || ctrl || extMod || (level2 && alt) {
			return modifyOtherKeysSeq(127, ev.Mods)
		}
		return withAlt([]byte{0x7f}, alt)
	case protocol.KeyEscape:
		if level2 && ev.Mods != 0 {
			return modifyOtherKeysSeq(27, ev.Mods)
		}
		return []byte{0x1b}
	case protocol.KeyRune:
		r := ev.Rune
		if r == 0 {
			return nil
		}
		hasNonShift := ev.Mods&^protocol.ModShift != 0
		if r == ' ' && shift && !hasNonShift {
			return modifyOtherKeysSeq(' ', ev.Mods)
		}
		if hasNonShift {
			cp := r
			mods := ev.Mods
			if cp >= 'A' && cp <= 'Z' {
				cp = unicode.ToLower(cp)
				mods |= protocol.ModShift
			}
			if level2 || extMod || (ctrl && shift) {
				return modifyOtherKeysSeq(int(cp), mods)
			}
			if ctrl {
				if b, ok := legacyCtrlByte(cp); ok && cp != '/' {
					return withAlt([]byte{b}, alt)
				}
				return modifyOtherKeysSeq(int(cp), mods)
			}
			// Level 1 plain Alt+<char>: keep ESC+<char>.
			outRune := r
			if shift && alt && outRune >= 'a' && outRune <= 'z' {
				outRune = unicode.ToUpper(outRune)
			}
			return withAlt(encodeRune(outRune), alt)
		}
		return encodeRune(r)
	}
	return nil
}

func encodeLegacy(ev protocol.KeyEvent) []byte {
	shift := ev.Mods&protocol.ModShift != 0
	ctrl := ev.Mods&protocol.ModCtrl != 0
	alt := ev.Mods&protocol.ModAlt != 0

	switch ev.Key {
	case protocol.KeyEnter:
		return withAlt([]byte{'\r'}, alt)
	case protocol.KeyTab:
		if shift {
			return withAlt([]byte("\x1b[Z"), alt)
		}
		return withAlt([]byte{'\t'}, alt)
	case protocol.KeyEscape:
		return []byte{0x1b}
	case protocol.KeyBackspace:
		if ctrl {
			return withAlt([]byte{0x08}, alt)
		}
		return withAlt([]byte{0x7f}, alt)
	case protocol.KeyRune:
		r := ev.Rune
		if r == 0 {
			return nil
		}
		if ctrl {
			if b, ok := legacyCtrlByte(r); ok {
				return withAlt([]byte{b}, alt)
			}
		}
		if shift && alt && r >= 'a' && r <= 'z' {
			r = unicode.ToUpper(r)
		}
		return withAlt(encodeRune(r), alt)
	}
	return nil
}

func encodeNavOrFunc(ev protocol.KeyEvent, mode Mode) ([]byte, bool) {
	switch ev.Key {
	case protocol.KeyUp:
		return csiCursor('A', ev.Mods, mode.AppCursor), true
	case protocol.KeyDown:
		return csiCursor('B', ev.Mods, mode.AppCursor), true
	case protocol.KeyRight:
		return csiCursor('C', ev.Mods, mode.AppCursor), true
	case protocol.KeyLeft:
		return csiCursor('D', ev.Mods, mode.AppCursor), true
	case protocol.KeyHome:
		return csiCursor('H', ev.Mods, mode.AppCursor), true
	case protocol.KeyEnd:
		return csiCursor('F', ev.Mods, mode.AppCursor), true
	case protocol.KeyPgUp:
		return csiTilde(5, ev.Mods), true
	case protocol.KeyPgDn:
		return csiTilde(6, ev.Mods), true
	case protocol.KeyInsert:
		return csiTilde(2, ev.Mods), true
	case protocol.KeyDelete:
		return csiTilde(3, ev.Mods), true
	case protocol.KeyF1:
		return ss3('P', ev.Mods), true
	case protocol.KeyF2:
		return ss3('Q', ev.Mods), true
	case protocol.KeyF3:
		return ss3('R', ev.Mods), true
	case protocol.KeyF4:
		return ss3('S', ev.Mods), true
	case protocol.KeyF5:
		return csiTilde(15, ev.Mods), true
	case protocol.KeyF6:
		return csiTilde(17, ev.Mods), true
	case protocol.KeyF7:
		return csiTilde(18, ev.Mods), true
	case protocol.KeyF8:
		return csiTilde(19, ev.Mods), true
	case protocol.KeyF9:
		return csiTilde(20, ev.Mods), true
	case protocol.KeyF10:
		return csiTilde(21, ev.Mods), true
	case protocol.KeyF11:
		return csiTilde(23, ev.Mods), true
	case protocol.KeyF12:
		return csiTilde(24, ev.Mods), true
	case protocol.KeyF13, protocol.KeyF14, protocol.KeyF15, protocol.KeyF16,
		protocol.KeyF17, protocol.KeyF18, protocol.KeyF19, protocol.KeyF20,
		protocol.KeyF21, protocol.KeyF22, protocol.KeyF23, protocol.KeyF24:
		return encodeExtendedFunc(ev.Key, ev.Mods, mode.KittyFlags != 0), true
	}
	return nil, false
}

var extendedFuncTilde = [...]int{
	25, // F13
	26, // F14
	28, // F15
	29, // F16
	31, // F17
	32, // F18
	33, // F19
	34, // F20
}

func encodeExtendedFunc(key protocol.KeyCode, mods protocol.KeyMod, kitty bool) []byte {
	idx := int(key - protocol.KeyF13)
	if !kitty && idx >= 0 && idx < len(extendedFuncTilde) {
		return csiTilde(extendedFuncTilde[idx], mods)
	}
	// Kitty PUA codepoints for F13..F24 are 57376..57387.
	return csiU(57376+idx, mods)
}

// modParam returns the xterm/Kitty modifier parameter:
// 1 + (Shift:1) + (Alt:2) + (Ctrl:4) + (Meta/Super:8) + (Hyper:16).
func modParam(mods protocol.KeyMod) int {
	m := 1
	if mods&protocol.ModShift != 0 {
		m += 1
	}
	if mods&protocol.ModAlt != 0 {
		m += 2
	}
	if mods&protocol.ModCtrl != 0 {
		m += 4
	}
	if mods&protocol.ModMeta != 0 {
		m += 8
	}
	if mods&protocol.ModHyper != 0 {
		m += 16
	}
	return m
}

func csiCursor(final byte, mods protocol.KeyMod, appCursor bool) []byte {
	m := modParam(mods)
	if m == 1 {
		if appCursor {
			return []byte{0x1b, 'O', final}
		}
		return []byte{0x1b, '[', final}
	}
	return appendCSI1(m, final)
}

func ss3(letter byte, mods protocol.KeyMod) []byte {
	m := modParam(mods)
	if m == 1 {
		return []byte{0x1b, 'O', letter}
	}
	return appendCSI1(m, letter)
}

func appendCSI1(m int, final byte) []byte {
	out := make([]byte, 0, 8)
	out = append(out, 0x1b, '[', '1', ';')
	out = strconv.AppendInt(out, int64(m), 10)
	return append(out, final)
}

func csiTilde(n int, mods protocol.KeyMod) []byte {
	m := modParam(mods)
	out := make([]byte, 0, 10)
	out = append(out, 0x1b, '[')
	out = strconv.AppendInt(out, int64(n), 10)
	if m != 1 {
		out = append(out, ';')
		out = strconv.AppendInt(out, int64(m), 10)
	}
	return append(out, '~')
}

func csiU(cp int, mods protocol.KeyMod) []byte {
	m := modParam(mods)
	out := make([]byte, 0, 14)
	out = append(out, 0x1b, '[')
	out = strconv.AppendInt(out, int64(cp), 10)
	if m != 1 {
		out = append(out, ';')
		out = strconv.AppendInt(out, int64(m), 10)
	}
	return append(out, 'u')
}

func csiUWithText(cp int, mods protocol.KeyMod, textCP int) []byte {
	m := modParam(mods)
	out := make([]byte, 0, 20)
	out = append(out, 0x1b, '[')
	out = strconv.AppendInt(out, int64(cp), 10)
	out = append(out, ';')
	if m != 1 {
		out = strconv.AppendInt(out, int64(m), 10)
	}
	out = append(out, ';')
	out = strconv.AppendInt(out, int64(textCP), 10)
	return append(out, 'u')
}

func modifyOtherKeysSeq(cp int, mods protocol.KeyMod) []byte {
	m := modParam(mods)
	out := make([]byte, 0, 16)
	out = append(out, 0x1b, '[', '2', '7', ';')
	out = strconv.AppendInt(out, int64(m), 10)
	out = append(out, ';')
	out = strconv.AppendInt(out, int64(cp), 10)
	return append(out, '~')
}

func legacyCtrlByte(r rune) (byte, bool) {
	switch {
	case r == ' ' || r == '@':
		return 0x00, true
	case r >= 'a' && r <= 'z':
		return byte(r-'a') + 1, true
	case r >= 'A' && r <= 'Z':
		return byte(r-'A') + 1, true
	case r == '[':
		return 0x1b, true
	case r == '\\':
		return 0x1c, true
	case r == ']':
		return 0x1d, true
	case r == '^':
		return 0x1e, true
	case r == '_' || r == '/':
		return 0x1f, true
	default:
		return 0, false
	}
}

func isASCIILetterOrDigit(r rune) bool {
	lower := unicode.ToLower(r)
	return (lower >= 'a' && lower <= 'z') || (lower >= '0' && lower <= '9')
}

func encodeRune(r rune) []byte {
	b := make([]byte, utf8.RuneLen(r))
	utf8.EncodeRune(b, r)
	return b
}

func withAlt(seq []byte, alt bool) []byte {
	if !alt {
		return seq
	}
	out := make([]byte, 0, len(seq)+1)
	out = append(out, 0x1b)
	return append(out, seq...)
}
