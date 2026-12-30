package server

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/demongiggle/qmm/internal/layout"
	"github.com/demongiggle/qmm/internal/protocol"
)

type paneCall struct {
	req   protocol.PaneRequest
	reply chan protocol.PaneResult
}

func (s *Server) submitPaneRequest(req protocol.PaneRequest) protocol.PaneResult {
	call := paneCall{req, make(chan protocol.PaneResult, 1)}
	timer := time.NewTimer(restartControlTimeout)
	defer timer.Stop()
	select {
	case s.paneReqs <- call:
	case <-s.stopping:
		return protocol.PaneResult{Error: "session stopping"}
	case <-timer.C:
		return protocol.PaneResult{Error: "timed out submitting pane request"}
	}
	select {
	case result := <-call.reply:
		return result
	case <-s.stopping:
		return protocol.PaneResult{Error: "session stopping"}
	case <-timer.C:
		return protocol.PaneResult{Error: "timed out waiting for pane response"}
	}
}

func (s *Server) resolvePane(req protocol.PaneRequest) (*window, *pane, error) {
	if req.Name != s.sessionName() || req.PID != os.Getpid() {
		return nil, nil, errors.New("session was renamed or replaced")
	}
	w := s.activeWindow()
	if req.Window != -1 {
		w = s.sess.windowAt(req.Window)
	}
	if w == nil {
		return nil, nil, fmt.Errorf("no window %d", req.Window)
	}
	id := w.activePane
	if req.Pane != -1 {
		ids := paneIDsInScreenOrder(w.committedGeometry(s.contentRect()).splitRects())
		if req.Pane < 0 || req.Pane >= len(ids) {
			return nil, nil, fmt.Errorf("no pane %d in window %d", req.Pane, w.number)
		}
		id = ids[req.Pane]
	}
	p := s.sess.panes[id]
	if p == nil {
		return nil, nil, errors.New("pane has exited")
	}
	return w, p, nil
}

// Resolve and mutate state on the event loop, without registering a client.
func (s *Server) handlePaneCall(call paneCall) {
	req := call.req
	w, p, err := s.resolvePane(req)
	if err != nil {
		call.reply <- protocol.PaneResult{Error: err.Error()}
		return
	}
	area := s.contentRect()
	switch req.Action {
	case "capture-pane":
		call.reply <- protocol.PaneResult{Output: p.capture(req.Start)}
		return
	case "send-keys":
		if w.frozen {
			err = errors.New("window is frozen")
			break
		}
		if !p.controlWriting.CompareAndSwap(false, true) {
			err = errors.New("pane input busy")
			break
		}
		// A full PTY input queue must not stall the daemon. Only one control
		// write per pane may be pending, even if the caller times out.
		go func() {
			_, err := p.ptmx.Write(req.Input)
			p.controlWriting.Store(false)
			call.reply <- protocol.PaneResult{Error: controlErrorText(err)}
		}()
		return
	case "split":
		if w.frozen {
			err = errors.New("window is frozen")
			break
		}
		dir := layout.Horizontal
		if req.SideBySide {
			dir = layout.Vertical
		}
		_, err = s.sess.splitPane(w, p.id, area.W, area.H, dir)
		if err == nil {
			s.sess.windows.activate(w)
			w.zoomed = false
		}
	case "new-window":
		if len(req.WindowName) > 128 || !utf8.ValidString(req.WindowName) || strings.IndexFunc(req.WindowName, unicode.IsControl) >= 0 {
			err = errors.New("invalid window name")
			break
		}
		_, cwd := fgInfo(p)
		var win *window
		win, err = s.sess.newWindowIn(cwd, area.W, area.H)
		if err == nil && req.WindowName != "" {
			win.name = req.WindowName
			win.pinnedName = true
		}
	default:
		err = fmt.Errorf("unknown pane action %q", req.Action)
	}
	if err == nil {
		s.hideDropdown()
		s.relayout()
		s.needFull = true
		s.broadcast()
	}
	call.reply <- protocol.PaneResult{Error: controlErrorText(err)}
}

func (p *pane) capture(start int) string {
	p.vt.Lock()
	defer p.vt.Unlock()
	var out strings.Builder
	if start < 0 {
		history := p.sb.Snapshot()
		for _, line := range history[max(0, len(history)+start):] {
			writeCopyCells(&out, copyLineFromGlyphs(line).cells, true)
			out.WriteByte('\n')
		}
	}
	cols, rows := p.vt.Size()
	for y := max(0, start); y < rows; y++ {
		writeCopyCells(&out, snapshotRow(p.vt, y, cols).cells, true)
		out.WriteByte('\n')
	}
	return out.String()
}
