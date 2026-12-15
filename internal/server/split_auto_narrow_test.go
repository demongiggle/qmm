package server

import (
	"testing"

	"github.com/demongiggle/qmm/internal/protocol"
)

func TestSplitAutoTallPaneInsideWideWindow(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	s, c := newHelpServer(80, 24)
	// Split the active pane vertically twice: the window starts as one pane,
	// and every split adds a side-by-side pane.
	s.handleClientMessage(clientMsg{c, protocol.ActionSplit{Vertical: true}})
	s.handleClientMessage(clientMsg{c, protocol.ActionSplit{Vertical: true}})
	w := s.activeWindow()
	rects := w.committedGeometry(s.contentRect()).splitRects()
	active := w.activePane
	ar := rects[active]
	t.Logf("active pane %d rect = %+v (panes: %v)", active, ar, len(rects))
	if ar.H <= ar.W {
		t.Fatalf("test setup: active pane should be taller than wide, got %+v", ar)
	}
	s.handleClientMessage(clientMsg{c, protocol.ActionSplitAuto{}})
	rects = w.committedGeometry(s.contentRect()).splitRects()
	newRect := rects[w.activePane]
	t.Logf("after split, active pane %d rect = %+v, all rects: %v", w.activePane, newRect, rects)
	// A stacked split keeps X and W identical between the two children.
	for id, r := range rects {
		if id != active && id != w.activePane {
			continue
		}
		_ = r
	}
	// Find sibling of the previously active pane: same X and W, distinct Y.
	stacked := false
	for id, r := range rects {
		if id == active {
			continue
		}
		if r.X == ar.X && r.W == ar.W {
			stacked = true
		}
	}
	if !stacked {
		t.Fatalf("expected a stacked (top/bottom) split for tall pane, rects: %v", rects)
	}
}
