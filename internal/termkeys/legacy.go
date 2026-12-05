package termkeys

import (
	"bytes"
	"strconv"
)

// TranslateLegacyInput adapts a pre-encoded Input byte stream (from a legacy
// client that does not negotiate CapKeyEvent, or from raw byte callers) to the
// active pane's terminal mode.
func TranslateLegacyInput(data []byte, mode Mode) []byte {
	out := TranslateAppCursor(data, mode.AppCursor)
	return TranslateExtendedKeys(out, mode.KittyFlags, mode.ModifyOtherKeys)
}

// TranslateAppCursor rewrites unmodified CSI cursor-key sequences to their
// SS3 application-mode equivalents (ESC O X). Parameterized (modified)
// sequences pass through unchanged.
func TranslateAppCursor(data []byte, app bool) []byte {
	if !app || len(data) == 0 {
		return data
	}
	if bytes.IndexByte(data, 0x1b) < 0 {
		return data
	}
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); i++ {
		if i+2 < len(data) && data[i] == 0x1b && data[i+1] == '[' {
			switch data[i+2] {
			case 'A', 'B', 'C', 'D', 'H', 'F':
				out = append(out, 0x1b, 'O', data[i+2])
				i += 2
				continue
			}
		}
		out = append(out, data[i])
	}
	return out
}

// TranslateExtendedKeys adapts xterm modifyOtherKeys sequences
// (ESC[27;<mod>;<cp>~) in a legacy byte stream to the pane's negotiated
// keyboard protocol:
//   - Kitty active (kittyFlags != 0): rewrite to CSI-u (ESC[<cp>;<mod>u).
//   - xterm modifyOtherKeys active (modifyOtherKeys > 0): pass through as-is.
//   - Legacy mode: downgrade modified Enter (cp == 13) to CR (or ESC+CR with
//     Alt) so shells and legacy programs do not receive raw escape sequences.
func TranslateExtendedKeys(data []byte, kittyFlags, modifyOtherKeys int) []byte {
	if len(data) == 0 || (kittyFlags == 0 && modifyOtherKeys > 0) {
		return data
	}
	if !bytes.Contains(data, []byte("\x1b[27;")) {
		return data
	}
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); {
		mod, cp, consumed, ok := parseModifyOtherKeys(data[i:])
		if !ok {
			out = append(out, data[i])
			i++
			continue
		}
		if kittyFlags != 0 {
			out = append(out, 0x1b, '[')
			out = strconv.AppendInt(out, int64(cp), 10)
			out = append(out, ';')
			out = strconv.AppendInt(out, int64(mod), 10)
			out = append(out, 'u')
		} else if cp == 13 {
			if (mod-1)&2 != 0 {
				out = append(out, 0x1b)
			}
			out = append(out, '\r')
		} else {
			out = append(out, data[i:i+consumed]...)
		}
		i += consumed
	}
	return out
}

func parseModifyOtherKeys(b []byte) (mod, cp, consumed int, ok bool) {
	const prefix = "\x1b[27;"
	if len(b) < len(prefix)+4 || !bytes.HasPrefix(b, []byte(prefix)) {
		return 0, 0, 0, false
	}
	i := len(prefix)
	modStart := i
	for i < len(b) && b[i] >= '0' && b[i] <= '9' {
		i++
	}
	if i == modStart || i >= len(b) || b[i] != ';' {
		return 0, 0, 0, false
	}
	m, err := strconv.Atoi(string(b[modStart:i]))
	if err != nil || m < 2 {
		return 0, 0, 0, false
	}
	i++ // skip ';'
	cpStart := i
	for i < len(b) && b[i] >= '0' && b[i] <= '9' {
		i++
	}
	if i == cpStart || i >= len(b) || b[i] != '~' {
		return 0, 0, 0, false
	}
	codepoint, err := strconv.Atoi(string(b[cpStart:i]))
	if err != nil || codepoint <= 0 {
		return 0, 0, 0, false
	}
	return m, codepoint, i + 1, true
}
