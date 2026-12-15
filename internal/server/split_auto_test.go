package server

import (
	"testing"

	"github.com/demongiggle/qmm/internal/layout"
	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/vt10x"
)

func newSinglePaneSession() *session {
	s := &session{
		panes:      map[int]*pane{},
		nextPaneID: 2,
		settings:   defaultSettings(),
	}
	s.windows.insert(0, &window{tree: layout.New(1), activePane: 1, name: "zsh"})
	s.windows.activate(s.windowAt(0))
	s.panes[1] = &pane{id: 1, vt: vt10x.New(vt10x.WithSize(4, 4))}
	return s
}

func TestSplitAutoIgnoresZoomOverlayAspect(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	// Narrow window with two side-by-side panes: the active (left) pane is
	// taller than wide, but the zoomed overlay covers nearly the whole
	// window and is wider than tall. The split must follow the underlying
	// pane (stacked), not the overlay (side-by-side).
	sess := &session{
		panes:      map[int]*pane{},
		nextPaneID: 3,
		settings:   defaultSettings(),
	}
	tree := layout.New(1)
	tree.Split(1, 2, layout.Vertical)
	s := &Server{
		sess:    sess,
		cols:    30,
		rows:    24,
		clients: map[*clientConn]struct{}{},
	}
	w := &window{tree: tree, activePane: 1, name: "zsh", zoomed: true}
	sess.windows.insert(0, w)
	sess.windows.activate(w)
	sess.panes[1] = &pane{id: 1, vt: vt10x.New(vt10x.WithSize(14, 23))}
	sess.panes[2] = &pane{id: 2, vt: vt10x.New(vt10x.WithSize(14, 23))}
	s.splitAuto()
	if got := w.tree.Len(); got != 3 {
		t.Fatalf("pane count = %d, want 3", got)
	}
	rects := w.committedGeometry(s.contentRect()).splitRects()
	left, okL := rects[1]
	top, okT := rects[3]
	if !okL || !okT {
		t.Fatalf("missing rects for split panes: %v", rects)
	}
	if left.X != top.X || left.W != top.W || left.Y == top.Y {
		t.Fatalf("zoomed split should stack the active pane, got %v and %v", left, top)
	}
}

func TestSplitAutoDirection(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	// Cells are ~2x taller than wide, so a pane splits side-by-side only
	// when at least twice as wide as it is tall; otherwise it stacks.
	cases := []struct {
		name    string
		cols    int
		rows    int
		horizon bool // true: stacked top/bottom (horizontal divider)
	}{
		{"tall pane splits top/bottom", 20, 40, true},
		{"wide pane splits left/right", 80, 24, false},
		{"square pane splits top/bottom", 24, 25, true},
		{"mildly wide pane splits top/bottom", 44, 24, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{
				sess:    newSinglePaneSession(),
				cols:    tc.cols,
				rows:    tc.rows,
				clients: map[*clientConn]struct{}{},
			}
			w := s.activeWindow()
			s.splitAuto()
			if got := w.tree.Len(); got != 2 {
				t.Fatalf("pane count = %d, want 2", got)
			}
			if w.activePane != 2 {
				t.Fatalf("active pane = %d, want new pane 2", w.activePane)
			}
			rects := w.committedGeometry(s.contentRect()).splitRects()
			r1, ok1 := rects[1]
			r2, ok2 := rects[2]
			if !ok1 || !ok2 {
				t.Fatalf("missing split rects: %v", rects)
			}
			stacked := r1.X == r2.X && r1.W == r2.W && r1.Y != r2.Y
			sided := r1.Y == r2.Y && r1.H == r2.H && r1.X != r2.X
			switch {
			case tc.horizon && !stacked:
				t.Fatalf("tall pane: rects %+v and %+v are not stacked", r1, r2)
			case !tc.horizon && !sided:
				t.Fatalf("wide pane: rects %+v and %+v are not side by side", r1, r2)
			}
		})
	}
}

func TestSplitAutoDispatchesThroughClientMessage(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	s, c := newHelpServer(80, 24)
	w := s.activeWindow()
	before := w.tree.Len()
	s.handleClientMessage(clientMsg{c, protocol.ActionSplitAuto{}})
	if got := w.tree.Len(); got != before+1 {
		t.Fatalf("pane count after ActionSplitAuto = %d, want %d", got, before+1)
	}
}

func TestSplitAutoBlockedWhenFrozen(t *testing.T) {
	s, c := newHelpServer(80, 24)
	w := s.activeWindow()
	w.frozen = true
	before := w.tree.Len()
	s.handleClientMessage(clientMsg{c, protocol.ActionSplitAuto{}})
	if got := w.tree.Len(); got != before {
		t.Fatalf("frozen window split: pane count = %d, want %d", got, before)
	}
}
