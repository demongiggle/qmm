package client

import (
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/demongiggle/qmm/internal/protocol"
)

func (f *mouseFixture) rightDown(x, y int) {
	f.attach.handleMouse(tcell.NewEventMouse(x, y, tcell.ButtonSecondary, tcell.ModNone))
}

func multiTabFrame(cols, rows int) protocol.Frame {
	return protocol.Frame{
		Full: true, Cols: cols, Rows: rows,
		Tabs: []protocol.Tab{
			{Index: 0, Start: 0, End: 7, Name: "bash", Active: true},
			{Index: 3, Start: 8, End: 14, Name: "vim", Active: false},
			{Index: 5, Start: 15, End: 21, Name: "logs", Active: false},
		},
		Splitters: []protocol.Splitter{
			{ID: 42, X: 40, Y: 0, Len: rows - 1, Vertical: true},
		},
		Panes: []protocol.PaneRect{
			{ID: 1, X: 0, Y: 0, W: 40, H: rows - 1, Active: true},
			{ID: 2, X: 41, Y: 0, W: cols - 41, H: rows - 1},
		},
	}
}

func TestRightDragPaneOntoNonActiveTabPreviewsAndCommits(t *testing.T) {
	f := newMouseFixture(t, 80, 24, multiTabFrame(80, 24))

	f.rightDown(50, 5) // unfocused pane 2
	f.rightDown(52, 8)
	if msg, ok := f.nextAction().(protocol.ActionMovePanePreview); !ok || msg.PaneID != 2 || msg.TargetWindow != protocol.MoveTargetNone {
		t.Fatalf("in-pane drag = %#v, want ActionMovePanePreview{2, MoveTargetNone}", msg)
	}

	f.rightDown(10, 23)
	if msg, ok := f.nextAction().(protocol.ActionMovePanePreview); !ok || msg.PaneID != 2 || msg.TargetWindow != 3 {
		t.Fatalf("hover tab 3 = %#v, want ActionMovePanePreview{2, 3}", msg)
	}
	// Moving within the same tab does not spam redundant previews.
	f.rightDown(12, 23)
	f.expectNoMessage(30 * time.Millisecond)

	// Slide to tab 5: updates preview target.
	f.rightDown(17, 23)
	if msg, ok := f.nextAction().(protocol.ActionMovePanePreview); !ok || msg.PaneID != 2 || msg.TargetWindow != 5 {
		t.Fatalf("hover tab 5 = %#v, want ActionMovePanePreview{2, 5}", msg)
	}

	// Release on tab 3 without an intervening motion report.
	f.release(10, 23)
	if msg, ok := f.nextAction().(protocol.ActionMovePaneCommit); !ok || msg.PaneID != 2 || msg.TargetWindow != 3 {
		t.Fatalf("release tab 3 = %#v, want ActionMovePaneCommit{2, 3}", msg)
	}
	f.expectNoMessage(30 * time.Millisecond)
}

func TestRightDragPaneDirectFromBottomRowToTab(t *testing.T) {
	f := newMouseFixture(t, 80, 24, multiTabFrame(80, 24))

	f.rightDown(10, 22)
	// Move directly onto tab 3 without moving inside the pane first.
	f.rightDown(10, 23)
	if msg, ok := f.nextAction().(protocol.ActionMovePanePreview); !ok || msg.PaneID != 1 || msg.TargetWindow != 3 {
		t.Fatalf("direct drag to tab = %#v, want ActionMovePanePreview{1, 3}", msg)
	}
	f.release(10, 23)
	if msg, ok := f.nextAction().(protocol.ActionMovePaneCommit); !ok || msg.PaneID != 1 || msg.TargetWindow != 3 {
		t.Fatalf("release = %#v, want ActionMovePaneCommit{1, 3}", msg)
	}
}

func TestRightDragPaneOffTabsAndReleaseCancels(t *testing.T) {
	f := newMouseFixture(t, 80, 24, multiTabFrame(80, 24))

	f.rightDown(50, 10) // right pane (ID 2)
	f.rightDown(10, 23) // tab 3
	if msg, ok := f.nextAction().(protocol.ActionMovePanePreview); !ok || msg.PaneID != 2 || msg.TargetWindow != 3 {
		t.Fatalf("hover tab 3 = %#v, want ActionMovePanePreview{2, 3}", msg)
	}

	// Slide onto the active tab (source window): clears target.
	f.rightDown(2, 23)
	if msg, ok := f.nextAction().(protocol.ActionMovePanePreview); !ok || msg.PaneID != 2 || msg.TargetWindow != protocol.MoveTargetNone {
		t.Fatalf("hover active tab = %#v, want ActionMovePanePreview{2, MoveTargetNone}", msg)
	}

	// Drag back into the pane area: still MoveTargetNone (no redundant send).
	f.rightDown(50, 10)
	f.expectNoMessage(30 * time.Millisecond)

	// Release inside pane area: cancels cleanly.
	f.release(50, 10)
	if _, ok := f.nextAction().(protocol.ActionMovePaneCancel); !ok {
		t.Fatal("expected ActionMovePaneCancel on release off tabs")
	}
}

func TestLeftDragSelectionStaysActiveAcrossTabs(t *testing.T) {
	f := newMouseFixture(t, 80, 24, multiTabFrame(80, 24))

	f.press(10, 20)
	_ = f.nextAction() // ActionFocus
	f.dragTo(10, 23)   // first motion lands on an inactive tab
	if msg, ok := f.nextAction().(protocol.ActionSelectStart); !ok || msg.X != 10 || msg.Y != 20 {
		t.Fatalf("selection anchor = %#v, want ActionSelectStart{10, 20}", msg)
	}
	if msg, ok := f.nextAction().(protocol.ActionSelectUpdate); !ok || msg.X != 10 || msg.Y != 23 {
		t.Fatalf("inactive tab drag = %#v, want ActionSelectUpdate{10, 23}", msg)
	}

	// Overshoot onto empty status bar space: keeps text selection.
	f.dragTo(50, 23)
	if msg, ok := f.nextAction().(protocol.ActionSelectUpdate); !ok || msg.X != 50 || msg.Y != 23 {
		t.Fatalf("empty bar drag = %#v, want ActionSelectUpdate{50, 23}", msg)
	}

	// Overshoot onto active tab: keeps text selection.
	f.dragTo(2, 23)
	if msg, ok := f.nextAction().(protocol.ActionSelectUpdate); !ok || msg.X != 2 || msg.Y != 23 {
		t.Fatalf("active tab drag = %#v, want ActionSelectUpdate{2, 23}", msg)
	}

	f.dragTo(17, 23)
	if msg, ok := f.nextAction().(protocol.ActionSelectUpdate); !ok || msg.X != 17 || msg.Y != 23 {
		t.Fatalf("next inactive tab drag = %#v, want ActionSelectUpdate{17, 23}", msg)
	}
	f.release(17, 23)
	f.expectNoMessage(30 * time.Millisecond)
}

func TestRightDragPaneOutsideFrameClearsTargetAndCancelsOnRelease(t *testing.T) {
	f := newMouseFixture(t, 100, 30, multiTabFrame(80, 24))

	f.rightDown(10, 5)
	f.rightDown(10, 23)
	if msg, ok := f.nextAction().(protocol.ActionMovePanePreview); !ok || msg.TargetWindow != 3 {
		t.Fatalf("hover tab 3 = %#v", msg)
	}

	// Drag outside the 80x24 frame.
	f.rightDown(90, 28)
	if msg, ok := f.nextAction().(protocol.ActionMovePanePreview); !ok || msg.TargetWindow != protocol.MoveTargetNone {
		t.Fatalf("outside frame drag = %#v, want MoveTargetNone", msg)
	}

	f.release(90, 28)
	if _, ok := f.nextAction().(protocol.ActionMovePaneCancel); !ok {
		t.Fatal("expected ActionMovePaneCancel on outside release")
	}
}

func TestRightClickAndRightDragFromOutsidePaneHaveNoAction(t *testing.T) {
	f := newMouseFixture(t, 100, 30, multiTabFrame(80, 24))
	f.rightDown(10, 5)
	f.rightDown(10, 5)
	f.release(10, 5)
	for _, start := range [][2]int{{40, 5}, {10, 23}, {90, 28}} {
		f.rightDown(start[0], start[1])
		f.rightDown(50, 5)
		f.rightDown(17, 23)
		f.release(17, 23)
	}
	f.expectNoMessage(30 * time.Millisecond)
}

func TestWheelInterruptsRightDragUntilRelease(t *testing.T) {
	f := newMouseFixture(t, 80, 24, multiTabFrame(80, 24))
	f.rightDown(10, 5)
	f.rightDown(10, 23)
	if msg, ok := f.nextAction().(protocol.ActionMovePanePreview); !ok || msg.TargetWindow != 3 {
		t.Fatalf("hover tab 3 = %#v, want ActionMovePanePreview", msg)
	}
	f.attach.handleMouse(tcell.NewEventMouse(10, 23, tcell.WheelUp, tcell.ModNone))
	if msg := f.nextAction(); msg != (protocol.ActionMovePaneCancel{}) {
		t.Fatalf("wheel during drag = %#v, want ActionMovePaneCancel", msg)
	}
	if msg := f.nextAction(); msg != (protocol.ActionWheel{Delta: -1}) {
		t.Fatalf("wheel action = %#v, want ActionWheel{-1}", msg)
	}
	f.rightDown(50, 5)
	f.rightDown(17, 23)
	f.release(17, 23)
	f.expectNoMessage(30 * time.Millisecond)
}

func TestRightDragSwapHitsOriginalPaneAfterPreview(t *testing.T) {
	frame := multiTabFrame(80, 24)
	f := newMouseFixture(t, 80, 24, frame)
	f.rightDown(10, 5)
	f.rightDown(50, 5)
	if got := f.nextAction(); got != (protocol.ActionMovePanePreview{PaneID: 1, TargetWindow: protocol.MoveTargetPane, TargetPane: 2}) {
		t.Fatalf("preview = %#v", got)
	}
	swapped := multiTabFrame(80, 24)
	swapped.Panes[0].ID, swapped.Panes[1].ID = 2, 1
	f.attach.frame = swapped
	f.rightDown(51, 5)
	f.release(51, 5)
	if got := f.nextAction(); got != (protocol.ActionMovePaneCommit{PaneID: 1, TargetWindow: protocol.MoveTargetPane, TargetPane: 2}) {
		t.Fatalf("drop = %#v", got)
	}
}

func TestZoomedRightDragOffersOnlyTabDrops(t *testing.T) {
	frame := multiTabFrame(80, 24)
	frame.Tabs[0].Zoomed = true
	f := newMouseFixture(t, 80, 24, frame)
	f.rightDown(10, 5)
	f.rightDown(50, 5)
	if got := f.nextAction(); got != (protocol.ActionMovePanePreview{PaneID: 1, TargetWindow: protocol.MoveTargetNone}) {
		t.Fatalf("zoomed drop target = %#v", got)
	}
}
