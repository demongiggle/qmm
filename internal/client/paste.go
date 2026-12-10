package client

import (
	"bytes"

	"github.com/gdamore/tcell/v2"

	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/termkeys"
)

// pasteBuffer collects tcell key events emitted between bracketed-paste start
// and end markers, normalizing CRLF and LF line breaks to a single CR so
// pasting from Windows/CRLF clipboards never produces duplicate newlines.
type pasteBuffer struct {
	active    bool
	buf       bytes.Buffer
	lastWasCR bool
}

func (p *pasteBuffer) start() {
	if p.active {
		return
	}
	p.active = true
	p.buf.Reset()
	p.lastWasCR = false
}

func (p *pasteBuffer) end() ([]byte, bool) {
	if !p.active {
		return nil, false
	}
	p.active = false
	p.lastWasCR = false
	if p.buf.Len() == 0 {
		return nil, true
	}
	data := append([]byte(nil), p.buf.Bytes()...)
	p.buf.Reset()
	return data, true
}

func (p *pasteBuffer) appendKey(ev *tcell.EventKey) {
	if !p.active || ev == nil {
		return
	}
	key := ev.Key()
	mods := ev.Modifiers()

	// CR (\r) arrives as KeyEnter, KeyCtrlM, or KeyRune('\r').
	if (key == tcell.KeyEnter && mods == tcell.ModNone) ||
		(key == tcell.KeyCtrlM && mods == tcell.ModCtrl) ||
		(key == tcell.KeyRune && ev.Rune() == '\r' && mods == tcell.ModNone) {
		p.buf.WriteByte('\r')
		p.lastWasCR = true
		return
	}

	// LF (\n) arrives as KeyCtrlJ (raw 0x0a), KeyLF (from NewEventKey with
	// '\n'), KeyEnter with Ctrl (ConPTY/Windows Terminal/WezTerm encode '\n'
	// in win32-input-mode via VkKeyScanW as VK_RETURN + Ctrl, CSI 13;28;10;1;8;1_),
	// or KeyRune('\n'). Collapse CRLF to a single CR and normalize standalone
	// LF to CR to match Unix terminal paste conventions.
	if (key == tcell.KeyCtrlJ && mods == tcell.ModCtrl) ||
		(key == tcell.KeyLF && mods&^tcell.ModCtrl == 0) ||
		(key == tcell.KeyEnter && mods&tcell.ModCtrl != 0 && mods&^(tcell.ModCtrl|tcell.ModShift) == 0) ||
		(key == tcell.KeyRune && ev.Rune() == '\n' && mods == tcell.ModNone) {
		if p.lastWasCR {
			p.lastWasCR = false
			return
		}
		p.buf.WriteByte('\r')
		return
	}

	p.lastWasCR = false

	if key == tcell.KeyTab && mods == tcell.ModNone {
		p.buf.WriteByte('\t')
		return
	}
	if key == tcell.KeyRune && ev.Rune() != 0 && mods&^tcell.ModShift == 0 {
		p.buf.WriteRune(ev.Rune())
		return
	}
	// Reconstruct raw legacy bytes for any remaining keys instead of calling
	// EncodeWire so pasted text never synthesizes xterm modifyOtherKeys
	// escape sequences (e.g. ESC[27;5;13~).
	if ke, ok := keyEventFromTcell(ev); ok {
		if b := termkeys.Encode(ke, termkeys.Mode{}); len(b) > 0 {
			p.buf.Write(b)
		}
	}
}

func (a *attach) handlePaste(ev *tcell.EventPaste) {
	if ev == nil {
		return
	}
	if ev.Start() {
		a.paste.start()
		return
	}
	data, ok := a.paste.end()
	if !ok || len(data) == 0 {
		return
	}
	a.cancelPaneMove()
	if a.codec.Capabilities()&protocol.CapPaste != 0 {
		debugLog("send Paste: %d bytes", len(data))
		_ = a.codec.Send(protocol.Paste{Data: data})
		return
	}
	debugLog("send Input (paste fallback): %d bytes", len(data))
	_ = a.codec.Send(protocol.Input{Data: data})
}

func (a *attach) handleKey(ev *tcell.EventKey) {
	if ev == nil {
		return
	}
	if a.paste.active {
		a.paste.appendKey(ev)
		return
	}
	if ke, ok := keyEventFromTcell(ev); ok {
		a.cancelPaneMove()
		if a.codec.Capabilities()&protocol.CapKeyEvent != 0 {
			debugLog("send KeyEvent: %+v", ke)
			_ = a.codec.Send(ke)
		} else if b := termkeys.EncodeWire(ke); len(b) > 0 {
			debugLog("send Input: % x", b)
			_ = a.codec.Send(protocol.Input{Data: b})
		}
	}
}
