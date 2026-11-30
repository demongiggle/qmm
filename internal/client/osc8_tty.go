package client

import (
	"bytes"

	"github.com/gdamore/tcell/v2"
)

var (
	osc8Prefix   = []byte("\x1b]8;")
	osc8CloseST  = []byte("\x1b]8;;\x1b\\")
	osc8CloseBEL = []byte("\x1b]8;;\x07")
)

// osc8GuardTty wraps a tcell.Tty and ensures no Write leaves an OSC 8
// hyperlink open. tcell resets its internal curstyle.url to "" on every draw()
// without closing a link opened on the last dirty cell of the previous frame,
// which otherwise leaks the hyperlink onto plain cells drawn in later frames.
type osc8GuardTty struct {
	tcell.Tty
}

func newOSC8GuardTty(tty tcell.Tty) *osc8GuardTty {
	return &osc8GuardTty{Tty: tty}
}

func (w *osc8GuardTty) Write(p []byte) (int, error) {
	if !hasDanglingOSC8(p) {
		return w.Tty.Write(p)
	}
	out := make([]byte, len(p)+len(osc8CloseST))
	copy(out, p)
	copy(out[len(p):], osc8CloseST)
	if _, err := w.Tty.Write(out); err != nil {
		return 0, err
	}
	return len(p), nil
}

func hasDanglingOSC8(p []byte) bool {
	idx := bytes.LastIndex(p, osc8Prefix)
	if idx < 0 {
		return false
	}
	tail := p[idx:]
	return !bytes.HasPrefix(tail, osc8CloseST) && !bytes.HasPrefix(tail, osc8CloseBEL)
}
