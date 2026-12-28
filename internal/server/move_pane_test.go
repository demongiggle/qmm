package server

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/demongiggle/qmm/internal/layout"
	"github.com/demongiggle/qmm/internal/protocol"
)

func newMovePaneTestServer(cols, rows int) (*Server, *clientConn) {
	s, c := newHelpServer(cols, rows)
	// Add window 1 (pane 3) and window 2 (pane 4) alongside window 0 (panes 1, 2).
	p3 := &pane{id: 3}
	p3.initTerminal(cols, rows-statusRows)
	p4 := &pane{id: 4}
	p4.initTerminal(cols, rows-statusRows)
	s.sess.panes[3] = p3
	s.sess.panes[4] = p4
	s.sess.nextPaneID = 5

	s.sess.windowAt(0).name = "win0"
	s.sess.windows.insert(1, &window{tree: layout.New(3), activePane: 3, name: "win1"})
	s.sess.windows.insert(2, &window{tree: layout.New(4), activePane: 4, name: "win2"})
	s.relayout()
	return s, c
}

func TestAutoSplitDirection(t *testing.T) {
	cases := []struct {
		name string
		rect layout.Rect
		want layout.Direction
	}{
		{"80x23 full screen splits left/right", layout.Rect{W: 80, H: 23}, layout.Vertical},
		{"39x23 half screen splits top/bottom", layout.Rect{W: 39, H: 23}, layout.Horizontal},
		{"39x11 quarter screen splits left/right", layout.Rect{W: 39, H: 11}, layout.Vertical},
		{"exact 2:1 boundary splits left/right", layout.Rect{W: 40, H: 20}, layout.Vertical},
		{"narrow tall falls back to horizontal", layout.Rect{W: 18, H: 10}, layout.Horizontal},
		{"wide short falls back to vertical", layout.Rect{W: 40, H: 6}, layout.Vertical},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := autoSplitDirection(tc.rect); got != tc.want {
				t.Fatalf("autoSplitDirection(%+v) = %v, want %v", tc.rect, got, tc.want)
			}
		})
	}
}

func TestPrefixMoveModeCyclesPreviewsAndCommits(t *testing.T) {
	if !isExactBinding("m") {
		t.Fatal("prefix m is not registered")
	}
	s, c := newMovePaneTestServer(80, 24)
	viewer := newHelpClient()
	s.clients[viewer] = struct{}{}

	writePaneText(t, s, 1, "PANE-ONE-MOVING")
	writePaneText(t, s, 2, "PANE-TWO-STAY")
	writePaneText(t, s, 3, "WIN1-ORIGINAL")
	writePaneText(t, s, 4, "WIN2-ORIGINAL")
	s.sess.windowAt(0).activePane = 1
	s.broadcast()

	// Enter move mode: previews next window (win 1) with pane 1 inserted.
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte{prefixByte, 'm'}}})
	if c.paneMove == nil || c.paneMove.mode != paneMoveKeyboard || c.paneMove.targetWindow != 1 {
		t.Fatalf("paneMove = %+v, want keyboard targeting window 1", c.paneMove)
	}
	if s.sess.activeWindow().displayNumber() != 0 || !s.sess.windowAt(0).tree.Has(1) || s.sess.windowAt(1).tree.Has(1) {
		t.Fatal("entering move mode mutated session state before confirm")
	}
	// Preview shows win1's original pane + moving pane 1, with banner and status hint.
	text := frameText(*c.frame)
	if !strings.Contains(text, "WIN1-ORIGINAL") || !strings.Contains(text, "Move → 1:win1") {
		t.Fatalf("win1 preview missing expected content:\n%s", text)
	}
	if c.frame.CursorVisible || len(c.frame.Splitters) != 0 {
		t.Error("move preview should hide cursor and splitters")
	}
	// Other attached client stays on unmodified window 0.
	viewerText := frameText(*viewer.frame)
	if !strings.Contains(viewerText, "PANE-TWO-STAY") || strings.Contains(viewerText, "WIN1-ORIGINAL") {
		t.Fatalf("preview leaked to peer client:\n%s", viewerText)
	}

	// Right arrow cycles to window 2.
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("\x1b[C")}})
	if c.paneMove.targetWindow != 2 {
		t.Fatalf("after right arrow target = %d, want 2", c.paneMove.targetWindow)
	}
	text = frameText(*c.frame)
	if !strings.Contains(text, "WIN2-ORIGINAL") || !strings.Contains(text, "Move → 2:win2") {
		t.Fatalf("win2 preview missing expected content:\n%s", text)
	}

	// Left arrow cycles back to window 1.
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("\x1b[D")}})
	if c.paneMove.targetWindow != 1 {
		t.Fatalf("after left arrow target = %d, want 1", c.paneMove.targetWindow)
	}

	// Digit '2' jumps directly to window 2.
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("2")}})
	if c.paneMove.targetWindow != 2 {
		t.Fatalf("after digit 2 target = %d, want 2", c.paneMove.targetWindow)
	}

	// Enter commits the move into window 2.
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("\r")}})
	if c.paneMove != nil {
		t.Fatal("paneMove remained open after Enter")
	}
	if s.sess.activeWindow().displayNumber() != 2 || s.sess.windows.last.displayNumber() != 0 {
		t.Fatalf("active=%d last=%d, want active=2 last=0", s.sess.activeWindow().displayNumber(), s.sess.windows.last.displayNumber())
	}
	if s.sess.windowAt(0).tree.Has(1) || s.sess.windowAt(0).activePane != 2 {
		t.Fatalf("source window 0 state wrong: has1=%v active=%d", s.sess.windowAt(0).tree.Has(1), s.sess.windowAt(0).activePane)
	}
	if !s.sess.windowAt(2).tree.Has(1) || !s.sess.windowAt(2).tree.Has(4) || s.sess.windowAt(2).activePane != 1 {
		t.Fatalf("target window 2 state wrong: panes=%v active=%d", s.sess.windowAt(2).tree.Panes(), s.sess.windowAt(2).activePane)
	}
	// Window 2 was 80x23 (wide), so auto-split chose vertical (side-by-side).
	borders := s.sess.windowAt(2).tree.Borders(s.contentRect())
	if len(borders) != 1 || !borders[0].Vertical {
		t.Fatalf("expected vertical auto-split in 80x23 window, got borders %+v", borders)
	}
}

func TestPrefixMoveAutoSplitHorizontalOnTallPane(t *testing.T) {
	s, c := newMovePaneTestServer(80, 24)
	// Window 1 already has a vertical split (39x23 active pane), so moving pane 1
	// into window 1 should auto-split horizontally (top/bottom).
	p5 := &pane{id: 5}
	p5.initTerminal(39, 23)
	s.sess.panes[5] = p5
	s.sess.windowAt(1).tree.Split(3, 5, layout.Vertical)
	s.sess.windowAt(1).activePane = 5
	s.sess.windowAt(1).zoomed = true // should unzoom on commit
	s.relayout()

	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte{prefixByte, 'm'}}})
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("\r")}})

	w1 := s.sess.windowAt(1)
	if w1.zoomed {
		t.Fatal("target window should be unzoomed after moving a pane into it")
	}
	if w1.activePane != 1 {
		t.Fatalf("target activePane = %d, want 1", w1.activePane)
	}
	rects := w1.tree.Compute(s.contentRect())
	r5, r1 := rects[5], rects[1]
	if r5.X != r1.X || r1.Y <= r5.Y {
		t.Fatalf("expected horizontal split stacking pane 1 below pane 5, got r5=%+v r1=%+v", r5, r1)
	}
}

func TestMoveLastPaneClosesEmptySourceWindow(t *testing.T) {
	s, c := newMovePaneTestServer(80, 24)
	// Switch to window 1 (sole pane 3) and move it to window 2.
	s.selectWindow(1)

	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte{prefixByte, 'm'}}})
	if c.paneMove == nil || c.paneMove.targetWindow != 2 {
		t.Fatalf("expected initial target 2 from window 1, got %+v", c.paneMove)
	}
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("\r")}})

	if s.sess.windowAt(1) != nil {
		t.Fatal("empty source window 1 was not removed")
	}
	if s.sess.activeWindow().displayNumber() != 2 {
		t.Fatalf("active window = %d, want 2", s.sess.activeWindow().displayNumber())
	}
	if s.sess.windows.last.displayNumber() == 1 {
		t.Fatal("session.last should not point to deleted window 1")
	}
	if !s.sess.windowAt(2).tree.Has(3) || s.sess.windowAt(2).activePane != 3 {
		t.Fatalf("window 2 panes = %v active = %d, want pane 3 active", s.sess.windowAt(2).tree.Panes(), s.sess.windowAt(2).activePane)
	}
}

func TestPrefixMoveCancelRestoresView(t *testing.T) {
	s, c := newMovePaneTestServer(80, 24)
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte{prefixByte, 'm'}}})
	if c.paneMove == nil {
		t.Fatal("expected paneMove to open")
	}
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte{0x1b}}})
	if c.paneMove != nil {
		t.Fatal("Esc did not cancel move mode")
	}
	if s.sess.activeWindow().displayNumber() != 0 || !s.sess.windowAt(0).tree.Has(1) {
		t.Fatal("cancelled move modified session state")
	}
}

func TestPrefixMoveToNewWindow(t *testing.T) {
	// Single window with 2 panes: prefix+m previews +new directly.
	s, c := newHelpServer(80, 24)
	s.sess.windowAt(0).activePane = 2
	s.relayout()

	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte{prefixByte, 'm'}}})
	if c.paneMove == nil || c.paneMove.targetWindow != protocol.MoveTargetNew {
		t.Fatalf("single-window split paneMove = %+v, want MoveTargetNew", c.paneMove)
	}
	if !strings.Contains(frameText(*c.frame), "+new") {
		t.Fatalf("preview missing +new indicator:\n%s", frameText(*c.frame))
	}

	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("\r")}})
	if len(s.sess.windows.ordered) != 2 || s.sess.activeWindow().displayNumber() != 1 {
		t.Fatalf("windows=%d active=%d, want 2 windows with active=1", len(s.sess.windows.ordered), s.sess.activeWindow().displayNumber())
	}
	if !s.sess.windowAt(1).tree.Has(2) || s.sess.windowAt(0).tree.Has(2) {
		t.Fatalf("pane 2 not moved cleanly: w0=%v w1=%v", s.sess.windowAt(0).tree.Panes(), s.sess.windowAt(1).tree.Panes())
	}

	// Now window 1 has 1 pane; remove window 0 so only 1 window with 1 pane exists.
	s.sess.windows.remove(s.sess.windowAt(0), nil)
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte{prefixByte, 'm'}}})
	if c.paneMove != nil {
		t.Fatal("prefix+m should not open when only one window with one pane exists")
	}
}

func TestMouseMovePreviewClearsSelectionKeepsTabPositionsAndCommits(t *testing.T) {
	s, c := newMovePaneTestServer(80, 24)
	writePaneText(t, s, 1, "MOUSE-SRC")
	writePaneText(t, s, 3, "MOUSE-DST")
	s.broadcast()
	initialTabs := append([]protocol.Tab(nil), c.frame.Tabs...)

	// Start a text selection inside pane 1 first.
	s.handleClientMessage(clientMsg{c, protocol.ActionSelectStart{X: 2, Y: 0}})
	s.handleClientMessage(clientMsg{c, protocol.ActionSelectUpdate{X: 6, Y: 0}})
	if c.selection == nil {
		t.Fatal("expected mouse selection to start")
	}

	// Hover tab 1: clears text selection, enters mouse preview, preserves tab bounds.
	s.handleClientMessage(clientMsg{c, protocol.ActionMovePanePreview{PaneID: 1, TargetWindow: 1}})
	if c.selection != nil {
		t.Fatal("mouse pane-move preview did not clear active text selection")
	}
	if c.paneMove == nil || c.paneMove.mode != paneMoveMouse || !c.paneMove.hasTarget || c.paneMove.targetWindow != 1 {
		t.Fatalf("mouse paneMove = %+v", c.paneMove)
	}
	if len(c.frame.Tabs) != len(initialTabs) {
		t.Fatalf("tab count changed during preview: %+v vs %+v", c.frame.Tabs, initialTabs)
	}
	for i := range initialTabs {
		if c.frame.Tabs[i].Start != initialTabs[i].Start || c.frame.Tabs[i].End != initialTabs[i].End {
			t.Fatalf("tab %d shifted during preview: got %+v want %+v", i, c.frame.Tabs[i], initialTabs[i])
		}
	}
	// Target tab (index 1) should be highlighted with active accent background.
	tab1Cell := cellAt(*c.frame, c.frame.Tabs[1].Start, 23)
	if tab1Cell.BG != s.sess.opts().chrome().activeBorder {
		t.Fatalf("target tab BG = %d, want %d", tab1Cell.BG, s.sess.opts().chrome().activeBorder)
	}

	// Slide off tabs (MoveTargetNone): preview clears target but stays in mouse mode.
	s.handleClientMessage(clientMsg{c, protocol.ActionMovePanePreview{PaneID: 1, TargetWindow: protocol.MoveTargetNone}})
	if c.paneMove == nil || c.paneMove.hasTarget {
		t.Fatalf("expected hasTarget=false, got %+v", c.paneMove)
	}

	// Re-hover tab 1 and commit.
	s.handleClientMessage(clientMsg{c, protocol.ActionMovePanePreview{PaneID: 1, TargetWindow: 1}})
	s.handleClientMessage(clientMsg{c, protocol.ActionMovePaneCommit{PaneID: 1, TargetWindow: 1}})
	if c.paneMove != nil {
		t.Fatal("paneMove remained open after mouse commit")
	}
	if s.sess.activeWindow().displayNumber() != 1 || !s.sess.windowAt(1).tree.Has(1) || s.sess.windowAt(0).tree.Has(1) {
		t.Fatalf("commit state wrong: active=%d w0=%v w1=%v", s.sess.activeWindow().displayNumber(), s.sess.windowAt(0).tree.Panes(), s.sess.windowAt(1).tree.Panes())
	}
}

func TestMouseMoveCancelAndInterruption(t *testing.T) {
	s, c := newMovePaneTestServer(80, 24)
	preview := protocol.ActionMovePanePreview{PaneID: 1, TargetWindow: 1}
	drop := protocol.ActionMovePaneCommit{PaneID: 1, TargetWindow: 1}
	s.handleClientMessage(clientMsg{c, preview})
	if c.paneMove == nil {
		t.Fatal("expected preview")
	}
	s.handleClientMessage(clientMsg{c, protocol.ActionMovePaneCancel{}})
	if c.paneMove != nil {
		t.Fatal("cancel did not clear preview")
	}

	// Keyboard input interrupts an active mouse drag preview.
	s.handleClientMessage(clientMsg{c, preview})
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("a")}})
	if c.paneMove != nil {
		t.Fatal("keyboard input did not interrupt mouse pane-move preview")
	}
	s.handleClientMessage(clientMsg{c, drop})
	if s.sess.activeWindow().displayNumber() != 0 || !s.sess.windowAt(0).tree.Has(1) {
		t.Fatal("drop committed after the preview was interrupted")
	}
}

func TestMouseMoveDragPreservesCopyMode(t *testing.T) {
	s, c := newMovePaneTestServer(80, 24)
	s.openCopyMode(c, 0)
	if s.focusedCopyMode(c) == nil {
		t.Fatal("expected copy mode to open")
	}
	s.handleClientMessage(clientMsg{c, protocol.ActionMovePanePreview{PaneID: 1, TargetWindow: protocol.MoveTargetNone}})
	if c.copyModeFor(1) == nil || c.paneMove == nil || c.paneMove.hasTarget {
		t.Fatalf("initial mouse preview: copy mode = %+v, pane move = %+v", c.copyModeFor(1), c.paneMove)
	}
	s.handleClientMessage(clientMsg{c, protocol.ActionMovePaneCommit{PaneID: 1, TargetWindow: 1}})
	if s.sess.activeWindow().displayNumber() != 1 || !s.sess.windowAt(1).tree.Has(1) {
		t.Fatal("drop did not move the pane into window 1")
	}
	if s.focusedCopyMode(c) == nil || s.focusedCopyMode(c).paneID != 1 {
		t.Fatalf("moved pane lost its copy mode: %+v", c.copyModes)
	}
}

func TestMovePaneEndToEndLivePTY(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir := filepath.Join(t.TempDir(), "sock")
	t.Setenv("QMM_CONFIG", filepath.Join(dir, "config.toml"))
	cfg := Config{SocketDir: dir, SessionName: "default"}
	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(cfg)
	}()
	realSock, err := cfg.SocketPath()
	if err != nil {
		t.Fatal(err)
	}
	waitSocket(t, realSock)

	c := dial(t, realSock, 80, 24)
	defer c.conn.Close()
	if _, ok := c.recv().(protocol.Welcome); !ok {
		t.Fatal("expected Welcome")
	}
	c.waitForFrame(func(f protocol.Frame) bool { return len(f.Panes) == 1 && len(f.Tabs) == 1 })

	// Split window 0 so it has 2 panes, then create window 1.
	_ = c.codec.Send(protocol.Input{Data: []byte{prefixByte, '|'}})
	c.waitForFrame(func(f protocol.Frame) bool { return len(f.Panes) == 2 && len(f.Tabs) == 1 })

	_ = c.codec.Send(protocol.Input{Data: []byte{prefixByte, 'c'}})
	c.waitForFrame(func(f protocol.Frame) bool { return len(f.Tabs) == 2 && f.Tabs[1].Active && len(f.Panes) == 1 })

	// Go back to window 0, stamp a marker in the active pane, then move it to window 1 with prefix+m + Enter.
	_ = c.codec.Send(protocol.ActionSelectWindow{Index: 0})
	c.waitForFrame(func(f protocol.Frame) bool { return len(f.Tabs) == 2 && f.Tabs[0].Active && len(f.Panes) == 2 })

	_ = c.codec.Send(protocol.Input{Data: []byte("echo MOVED_MARKER_OK\n")})
	c.waitForFrame(func(f protocol.Frame) bool { return strings.Contains(frameText(f), "MOVED_MARKER_OK") })

	_ = c.codec.Send(protocol.Input{Data: []byte{prefixByte, 'm'}})
	c.waitForFrame(func(f protocol.Frame) bool { return strings.Contains(frameText(f), "Move → 1:") })

	_ = c.codec.Send(protocol.Input{Data: []byte("\r")})
	f := c.waitForFrame(func(f protocol.Frame) bool {
		return len(f.Tabs) == 2 && f.Tabs[1].Active && len(f.Panes) == 2 && strings.Contains(frameText(f), "MOVED_MARKER_OK")
	})
	if len(f.Panes) != 2 {
		t.Fatalf("expected 2 panes in window 1 after move, got %d", len(f.Panes))
	}

	// Verify the moved PTY is still live and responsive in window 1.
	_ = c.codec.Send(protocol.Input{Data: []byte("echo STILL_ALIVE_AFTER_MOVE\n")})
	c.waitForFrame(func(f protocol.Frame) bool { return strings.Contains(frameText(f), "STILL_ALIVE_AFTER_MOVE") })

	_ = c.codec.Send(protocol.Shutdown{})
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("server exit error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not shut down")
	}
}

func TestSwapPreviewIsPrivateUntilDrop(t *testing.T) {
	s, c := newMovePaneTestServer(80, 24)
	peer := newHelpClient()
	s.clients[peer] = struct{}{}
	w := s.activeWindow()
	before := w.tree.Compute(s.contentRect())
	preview := protocol.ActionMovePanePreview{PaneID: 2, TargetWindow: protocol.MoveTargetPane, TargetPane: 1}
	drop := protocol.ActionMovePaneCommit{PaneID: 2, TargetWindow: protocol.MoveTargetPane, TargetPane: 1}
	s.handleClientMessage(clientMsg{c, preview})
	for _, client := range []*clientConn{c, peer} {
		for _, p := range client.frame.Panes {
			expected := before[p.ID]
			if client == c {
				expected = before[3-p.ID]
			}
			if p.X != expected.X || p.Y != expected.Y {
				t.Fatalf("wrong preview rect %+v", p)
			}
		}
	}
	s.handleClientMessage(clientMsg{c, protocol.ActionMovePaneCancel{}})
	if w.tree.Compute(s.contentRect())[2] != before[2] {
		t.Fatal("cancel changed layout")
	}
	s.handleClientMessage(clientMsg{c, preview})
	s.handleClientMessage(clientMsg{c, drop})
	if w.tree.Compute(s.contentRect())[2] != before[1] || w.activePane != 2 {
		t.Fatal("swap did not commit with focus")
	}
}
