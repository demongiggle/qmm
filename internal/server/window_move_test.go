package server

import (
	"slices"
	"testing"

	"github.com/demongiggle/qmm/internal/protocol"
)

func windowMarkerCell(t *testing.T, s *Server, f protocol.Frame, slot int) protocol.Cell {
	t.Helper()
	reserve := 0
	if s.sess.opts().showClock() {
		reserve = displayPanesClockWidth + 2
	}
	x, ok := windowDragMarkerX(slot, f.Tabs, f.Cols, reserve)
	if !ok {
		t.Fatalf("no marker position for slot %d in tabs %+v", slot, f.Tabs)
	}
	return cellAt(f, x, f.Rows-1)
}

func TestWindowDragReordersDenselyAndPreservesIdentity(t *testing.T) {
	s, c := newHelpServer(80, 24)
	addTestWindow(t, s, 2)
	addTestWindow(t, s, 7)
	w0, w2, w7 := s.sess.windowAt(0), s.sess.windowAt(2), s.sess.windowAt(7)
	s.sess.windows.activate(w2)
	s.sess.windows.activate(w7)

	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionWindowDragStart{Index: 0, Slot: 1}})
	if c.windowDrag == nil || c.windowDrag.source != w0.id {
		t.Fatalf("drag source = %+v, want window 0", c.windowDrag)
	}
	c.windowGotoOpen = true
	c.windowGotoInput = "7"
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionWindowDragUpdate{Slot: 3}})
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionWindowDragEnd{Slot: 3}})

	if got := s.sess.windowOrder(); len(got) != 3 || got[0] != w2 || got[1] != w7 || got[2] != w0 {
		t.Fatalf("new window order = %v, want [w2 w7 w0]", got)
	}
	for i, w := range s.sess.windowOrder() {
		if w.number != i {
			t.Errorf("window %p index = %d, want %d", w, w.number, i)
		}
	}
	if s.sess.activeWindow().displayNumber() != 1 || s.sess.activeWindow() != w7 {
		t.Fatalf("active = %d/%p, want window 7 at index 1", s.sess.activeWindow().displayNumber(), s.sess.activeWindow())
	}
	if s.sess.windows.last.displayNumber() != 0 || s.sess.windows.last != w2 {
		t.Fatalf("last = %d/%p, want window 2 at index 0", s.sess.windows.last.displayNumber(), s.sess.windows.last)
	}
	if c.windowDrag != nil || c.windowGotoOpen {
		t.Fatalf("drag/goto state survived commit: drag=%+v goto=%v", c.windowDrag, c.windowGotoOpen)
	}
	if f := behaviorFrame(t, c); !f.Full {
		t.Fatal("committed reorder did not send a full frame")
	}
}

func TestWindowDragNoOpLeavesSparseOrderAlone(t *testing.T) {
	s, c := newHelpServer(80, 24)
	addTestWindow(t, s, 2)
	addTestWindow(t, s, 7)
	before := map[int]*window{0: s.sess.windowAt(0), 2: s.sess.windowAt(2), 7: s.sess.windowAt(7)}

	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionWindowDragStart{Index: 0, Slot: 0}})
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionWindowDragEnd{Slot: 0}})

	if len(s.sess.windows.ordered) != 3 {
		t.Fatalf("window count = %d, want 3", len(s.sess.windows.ordered))
	}
	for i, w := range before {
		if s.sess.windowAt(i) != w {
			t.Errorf("window %d changed after no-op drop", i)
		}
	}
	if c.windowDrag != nil {
		t.Fatal("preview survived no-op drop")
	}
}

func TestWindowDragInsertsAtBoundary(t *testing.T) {
	s, c := newHelpServer(80, 24)
	addTestWindow(t, s, 2)
	addTestWindow(t, s, 7)
	w0, w2, w7 := s.sess.windowAt(0), s.sess.windowAt(2), s.sess.windowAt(7)

	// Move window 0 between windows 2 and 7. The slot is in the original
	// three-tab order, so dropping before tab 2 shifts right by one after the
	// source is removed.
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionWindowDragStart{Index: 0, Slot: 0}})
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionWindowDragEnd{Slot: 2}})

	if got := s.sess.windowOrder(); len(got) != 3 || got[0] != w2 || got[1] != w0 || got[2] != w7 {
		t.Fatalf("insert order = %v, want [w2 w0 w7]", got)
	}
}

func TestWindowDragMarkerIsClientLocal(t *testing.T) {
	s, owner := newHelpServer(80, 24)
	peer := newHelpClient()
	s.clients[peer] = struct{}{}
	addTestWindow(t, s, 2)

	s.handleClientMessage(clientMsg{cli: owner, msg: protocol.ActionWindowDragStart{Index: 0, Slot: 1}})
	if owner.windowDrag == nil {
		t.Fatal("owner drag state missing")
	}
	if got := windowMarkerCell(t, s, behaviorFrame(t, owner), 1); got.Ch != '│' {
		t.Fatalf("owner marker = %q, want │", got.Ch)
	}
	if got := windowMarkerCell(t, s, behaviorFrame(t, peer), 1); got.Ch == '│' {
		t.Fatal("insertion marker leaked to peer")
	}

	reserve := 0
	if s.sess.opts().showClock() {
		reserve = displayPanesClockWidth + 2
	}
	oldX, _ := windowDragMarkerX(1, behaviorFrame(t, owner).Tabs, 80, reserve)
	s.handleClientMessage(clientMsg{cli: owner, msg: protocol.ActionWindowDragUpdate{Slot: 2}})
	if got := windowMarkerCell(t, s, behaviorFrame(t, owner), 2); got.Ch != '│' {
		t.Fatalf("moved marker = %q, want │", got.Ch)
	}
	if got := cellAt(behaviorFrame(t, owner), oldX, 23).Ch; got == '│' {
		t.Fatal("old insertion marker was not cleared")
	}
	if got := windowMarkerCell(t, s, behaviorFrame(t, peer), 2); got.Ch == '│' {
		t.Fatal("updated marker leaked to peer")
	}
}

func TestPrefixShiftArrowsMoveActiveWindow(t *testing.T) {
	s, c := newHelpServer(80, 24)
	addTestWindow(t, s, 1)
	addTestWindow(t, s, 2)
	old1 := s.sess.windowAt(1)
	s.sess.windows.activate(s.sess.windowAt(1))

	sendBehaviorInput(s, c, "\x01\x1b[1;2D")
	if s.sess.activeWindow().displayNumber() != 0 || s.sess.activeWindow() != old1 {
		t.Fatalf("after shift-left active=%d/%p, want window 1 at index 0", s.sess.activeWindow().displayNumber(), s.sess.activeWindow())
	}

	sendBehaviorInput(s, c, "\x01\x1b[2D")
	if s.sess.activeWindow().displayNumber() != 0 {
		t.Fatalf("shift-left at first tab moved active to %d", s.sess.activeWindow().displayNumber())
	}
	sendBehaviorInput(s, c, "\x01\x1b[2C")
	if s.sess.activeWindow().displayNumber() != 1 {
		t.Fatalf("after shift-right active = %d, want 1", s.sess.activeWindow().displayNumber())
	}
	sendBehaviorInput(s, c, "\x01\x1b[1;2C")
	if s.sess.activeWindow().displayNumber() != 2 {
		t.Fatalf("after second shift-right active = %d, want 2", s.sess.activeWindow().displayNumber())
	}
	sendBehaviorInput(s, c, "\x01\x1b[1;2C")
	if s.sess.activeWindow().displayNumber() != 2 {
		t.Fatalf("shift-right at last tab moved active to %d", s.sess.activeWindow().displayNumber())
	}
}

func TestWindowDragCancelsOnOtherInputAndStaleSource(t *testing.T) {
	s, c := newHelpServer(80, 24)
	addTestWindow(t, s, 2)
	order := s.sess.windowOrder()

	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionWindowDragStart{Index: 2, Slot: 1}})
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionFocus{X: 1, Y: 1}})
	if c.windowDrag != nil {
		t.Fatal("drag preview survived an unrelated action")
	}
	if got := s.sess.windowOrder(); !slices.Equal(got, order) {
		t.Fatalf("cancel changed window order: %v", got)
	}

	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionWindowDragStart{Index: 2, Slot: 1}})
	w := s.sess.windowAt(2)
	s.sess.windows.remove(s.sess.windowAt(2), nil)
	s.broadcast()
	if c.windowDrag != nil {
		t.Fatal("stale drag preview survived broadcast")
	}
	if s.sess.windows.byID(w.id) != nil {
		t.Fatal("test window was not removed")
	}
}

func TestWindowDragCancelClearsMarker(t *testing.T) {
	s, c := newHelpServer(80, 24)
	addTestWindow(t, s, 1)
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionWindowDragStart{Index: 0, Slot: 1}})
	if c.windowDrag == nil {
		t.Fatal("drag did not start")
	}
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionWindowDragCancel{}})
	if c.windowDrag != nil {
		t.Fatal("cancel did not clear drag state")
	}
	if f := behaviorFrame(t, c); f.Full == false {
		t.Fatal("cancel did not force a full frame to clear the marker")
	}
	for _, cell := range behaviorFrame(t, c).Cells {
		if cell.Row == 23 && cell.Ch == '│' {
			// Pane/chrome borders do not reach the status row; anything left
			// here is a stale insertion marker.
			t.Fatalf("status row still contains marker at %d", cell.Col)
		}
	}
}
