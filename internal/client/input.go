package client

import (
	"unicode"

	"github.com/gdamore/tcell/v2"

	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/termkeys"
)

// encodeKey converts a tcell key event into the legacy xterm wire byte
// sequence used when connected to a server without CapKeyEvent.
func encodeKey(ev *tcell.EventKey) []byte {
	ke, ok := keyEventFromTcell(ev)
	if !ok {
		return nil
	}
	return termkeys.EncodeWire(ke)
}

// keyEventFromTcell normalizes a tcell key event into a canonical,
// tcell-independent protocol.KeyEvent so the server can match bindings and
// encode keys for each pane's negotiated terminal protocol in one place.
func keyEventFromTcell(ev *tcell.EventKey) (protocol.KeyEvent, bool) {
	if ev == nil {
		return protocol.KeyEvent{}, false
	}
	mods := keyModsFromTcell(ev.Modifiers())
	key := ev.Key()

	switch key {
	case tcell.KeyEnter:
		return protocol.KeyEvent{Key: protocol.KeyEnter, Mods: mods}, true
	case tcell.KeyTab:
		return protocol.KeyEvent{Key: protocol.KeyTab, Mods: mods}, true
	case tcell.KeyBacktab:
		// tcell strips ModShift when folding Shift-Tab into KeyBacktab;
		// restore it so Shift/Ctrl/Alt combinations on Tab stay uniform.
		return protocol.KeyEvent{Key: protocol.KeyTab, Mods: mods | protocol.ModShift}, true
	case tcell.KeyEscape:
		return protocol.KeyEvent{Key: protocol.KeyEscape, Mods: mods}, true
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		return protocol.KeyEvent{Key: protocol.KeyBackspace, Mods: mods}, true
	case tcell.KeyUp:
		return protocol.KeyEvent{Key: protocol.KeyUp, Mods: mods}, true
	case tcell.KeyDown:
		return protocol.KeyEvent{Key: protocol.KeyDown, Mods: mods}, true
	case tcell.KeyRight:
		return protocol.KeyEvent{Key: protocol.KeyRight, Mods: mods}, true
	case tcell.KeyLeft:
		return protocol.KeyEvent{Key: protocol.KeyLeft, Mods: mods}, true
	case tcell.KeyHome:
		return protocol.KeyEvent{Key: protocol.KeyHome, Mods: mods}, true
	case tcell.KeyEnd:
		return protocol.KeyEvent{Key: protocol.KeyEnd, Mods: mods}, true
	case tcell.KeyPgUp:
		return protocol.KeyEvent{Key: protocol.KeyPgUp, Mods: mods}, true
	case tcell.KeyPgDn:
		return protocol.KeyEvent{Key: protocol.KeyPgDn, Mods: mods}, true
	case tcell.KeyInsert:
		return protocol.KeyEvent{Key: protocol.KeyInsert, Mods: mods}, true
	case tcell.KeyDelete:
		return protocol.KeyEvent{Key: protocol.KeyDelete, Mods: mods}, true
	case tcell.KeyF1:
		return protocol.KeyEvent{Key: protocol.KeyF1, Mods: mods}, true
	case tcell.KeyF2:
		return protocol.KeyEvent{Key: protocol.KeyF2, Mods: mods}, true
	case tcell.KeyF3:
		return protocol.KeyEvent{Key: protocol.KeyF3, Mods: mods}, true
	case tcell.KeyF4:
		return protocol.KeyEvent{Key: protocol.KeyF4, Mods: mods}, true
	case tcell.KeyF5:
		return protocol.KeyEvent{Key: protocol.KeyF5, Mods: mods}, true
	case tcell.KeyF6:
		return protocol.KeyEvent{Key: protocol.KeyF6, Mods: mods}, true
	case tcell.KeyF7:
		return protocol.KeyEvent{Key: protocol.KeyF7, Mods: mods}, true
	case tcell.KeyF8:
		return protocol.KeyEvent{Key: protocol.KeyF8, Mods: mods}, true
	case tcell.KeyF9:
		return protocol.KeyEvent{Key: protocol.KeyF9, Mods: mods}, true
	case tcell.KeyF10:
		return protocol.KeyEvent{Key: protocol.KeyF10, Mods: mods}, true
	case tcell.KeyF11:
		return protocol.KeyEvent{Key: protocol.KeyF11, Mods: mods}, true
	case tcell.KeyF12:
		return protocol.KeyEvent{Key: protocol.KeyF12, Mods: mods}, true
	case tcell.KeyF13:
		return protocol.KeyEvent{Key: protocol.KeyF13, Mods: mods}, true
	case tcell.KeyF14:
		return protocol.KeyEvent{Key: protocol.KeyF14, Mods: mods}, true
	case tcell.KeyF15:
		return protocol.KeyEvent{Key: protocol.KeyF15, Mods: mods}, true
	case tcell.KeyF16:
		return protocol.KeyEvent{Key: protocol.KeyF16, Mods: mods}, true
	case tcell.KeyF17:
		return protocol.KeyEvent{Key: protocol.KeyF17, Mods: mods}, true
	case tcell.KeyF18:
		return protocol.KeyEvent{Key: protocol.KeyF18, Mods: mods}, true
	case tcell.KeyF19:
		return protocol.KeyEvent{Key: protocol.KeyF19, Mods: mods}, true
	case tcell.KeyF20:
		return protocol.KeyEvent{Key: protocol.KeyF20, Mods: mods}, true
	case tcell.KeyF21:
		return protocol.KeyEvent{Key: protocol.KeyF21, Mods: mods}, true
	case tcell.KeyF22:
		return protocol.KeyEvent{Key: protocol.KeyF22, Mods: mods}, true
	case tcell.KeyF23:
		return protocol.KeyEvent{Key: protocol.KeyF23, Mods: mods}, true
	case tcell.KeyF24:
		return protocol.KeyEvent{Key: protocol.KeyF24, Mods: mods}, true
	case tcell.KeyCtrlSpace:
		return protocol.KeyEvent{Key: protocol.KeyRune, Rune: ' ', Mods: mods | protocol.ModCtrl}, true
	case tcell.KeyCtrlLeftSq:
		return protocol.KeyEvent{Key: protocol.KeyRune, Rune: '[', Mods: mods | protocol.ModCtrl}, true
	case tcell.KeyCtrlBackslash:
		return protocol.KeyEvent{Key: protocol.KeyRune, Rune: '\\', Mods: mods | protocol.ModCtrl}, true
	case tcell.KeyCtrlRightSq:
		return protocol.KeyEvent{Key: protocol.KeyRune, Rune: ']', Mods: mods | protocol.ModCtrl}, true
	case tcell.KeyCtrlCarat:
		return protocol.KeyEvent{Key: protocol.KeyRune, Rune: '^', Mods: mods | protocol.ModCtrl}, true
	case tcell.KeyCtrlUnderscore:
		return protocol.KeyEvent{Key: protocol.KeyRune, Rune: '_', Mods: mods | protocol.ModCtrl}, true
	}

	switch {
	case key >= tcell.KeyCtrlA && key <= tcell.KeyCtrlZ:
		letter := ev.Rune()
		if letter == 0 {
			letter = rune('a' + (key - tcell.KeyCtrlA))
		}
		return protocol.KeyEvent{
			Key:  protocol.KeyRune,
			Rune: unicode.ToLower(letter),
			Mods: mods | protocol.ModCtrl,
		}, true
	case key == tcell.KeyRune:
		r := ev.Rune()
		if r == 0 {
			return protocol.KeyEvent{}, false
		}
		if mods == protocol.ModShift && r > ' ' {
			mods = 0
		}
		if mods&^protocol.ModShift != 0 && r >= 'A' && r <= 'Z' {
			r = unicode.ToLower(r)
			mods |= protocol.ModShift
		}
		return protocol.KeyEvent{Key: protocol.KeyRune, Rune: r, Mods: mods}, true
	}
	return protocol.KeyEvent{}, false
}

func keyModsFromTcell(mods tcell.ModMask) protocol.KeyMod {
	var out protocol.KeyMod
	if mods&tcell.ModShift != 0 {
		out |= protocol.ModShift
	}
	if mods&tcell.ModAlt != 0 {
		out |= protocol.ModAlt
	}
	if mods&tcell.ModCtrl != 0 {
		out |= protocol.ModCtrl
	}
	if mods&tcell.ModMeta != 0 {
		out |= protocol.ModMeta
	}
	if mods&tcell.ModHyper != 0 {
		out |= protocol.ModHyper
	}
	return out
}
