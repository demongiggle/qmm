package client

import (
	"testing"
	"time"

	"github.com/demongiggle/qmm/internal/protocol"
)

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

func TestDragPaneOntoNonActiveTabPreviewsAndCommits(t *testing.T) {
	f := newMouseFixture(t, 80, 24, multiTabFrame(80, 24))

	f.press(10, 5)
	if msg, ok := f.nextAction().(protocol.ActionFocus); !ok || msg.X != 10 || msg.Y != 5 {
		t.Fatalf("press = %#v, want ActionFocus{10,5}", msg)
	}
	f.dragTo(12, 8)
	if msg, ok := f.nextAction().(protocol.ActionSelectStart); !ok {
		t.Fatalf("in-pane drag = %#v, want ActionSelectStart", msg)
	}
	if msg, ok := f.nextAction().(protocol.ActionSelectUpdate); !ok {
		t.Fatalf("in-pane drag update = %#v, want ActionSelectUpdate", msg)
	}

	// Hover tab 3: transitions from text selection to pane-move preview.
	f.dragTo(10, 23)
	if msg, ok := f.nextAction().(protocol.ActionMovePanePreview); !ok || msg.PaneID != 1 || msg.TargetWindow != 3 {
		t.Fatalf("hover tab 3 = %#v, want ActionMovePanePreview{1, 3}", msg)
	}
	// Moving within the same tab does not spam redundant previews.
	f.dragTo(12, 23)
	f.expectNoMessage(30 * time.Millisecond)

	// Slide to tab 5: updates preview target.
	f.dragTo(17, 23)
	if msg, ok := f.nextAction().(protocol.ActionMovePanePreview); !ok || msg.PaneID != 1 || msg.TargetWindow != 5 {
		t.Fatalf("hover tab 5 = %#v, want ActionMovePanePreview{1, 5}", msg)
	}

	// Release on tab 5: commits the move.
	f.release(17, 23)
	if msg, ok := f.nextAction().(protocol.ActionMovePaneCommit); !ok || msg.PaneID != 1 || msg.TargetWindow != 5 {
		t.Fatalf("release tab 5 = %#v, want ActionMovePaneCommit{1, 5}", msg)
	}
	f.expectNoMessage(30 * time.Millisecond)
}

func TestDragPaneDirectFromBottomRowToTabSkipsSelection(t *testing.T) {
	f := newMouseFixture(t, 80, 24, multiTabFrame(80, 24))

	f.press(10, 22)
	if _, ok := f.nextAction().(protocol.ActionFocus); !ok {
		t.Fatal("expected ActionFocus")
	}
	// Move directly onto tab 3 without moving inside the pane first.
	f.dragTo(10, 23)
	if msg, ok := f.nextAction().(protocol.ActionMovePanePreview); !ok || msg.PaneID != 1 || msg.TargetWindow != 3 {
		t.Fatalf("direct drag to tab = %#v, want ActionMovePanePreview{1, 3}", msg)
	}
	f.release(10, 23)
	if msg, ok := f.nextAction().(protocol.ActionMovePaneCommit); !ok || msg.PaneID != 1 || msg.TargetWindow != 3 {
		t.Fatalf("release = %#v, want ActionMovePaneCommit{1, 3}", msg)
	}
}

func TestDragPaneOffTabsAndReleaseCancels(t *testing.T) {
	f := newMouseFixture(t, 80, 24, multiTabFrame(80, 24))

	f.press(50, 10) // right pane (ID 2)
	_ = f.nextAction()
	f.dragTo(10, 23) // tab 3
	if msg, ok := f.nextAction().(protocol.ActionMovePanePreview); !ok || msg.PaneID != 2 || msg.TargetWindow != 3 {
		t.Fatalf("hover tab 3 = %#v, want ActionMovePanePreview{2, 3}", msg)
	}

	// Slide onto the active tab (source window): clears target.
	f.dragTo(2, 23)
	if msg, ok := f.nextAction().(protocol.ActionMovePanePreview); !ok || msg.PaneID != 2 || msg.TargetWindow != protocol.MoveTargetNone {
		t.Fatalf("hover active tab = %#v, want ActionMovePanePreview{2, MoveTargetNone}", msg)
	}

	// Drag back into the pane area: still MoveTargetNone (no redundant send).
	f.dragTo(50, 10)
	f.expectNoMessage(30 * time.Millisecond)

	// Release inside pane area: cancels cleanly.
	f.release(50, 10)
	if _, ok := f.nextAction().(protocol.ActionMovePaneCancel); !ok {
		t.Fatal("expected ActionMovePaneCancel on release off tabs")
	}
}

func TestDragSelectionOvershootOntoEmptyBarOrActiveTabDoesNotMovePane(t *testing.T) {
	f := newMouseFixture(t, 80, 24, multiTabFrame(80, 24))

	f.press(10, 20)
	_ = f.nextAction() // ActionFocus
	f.dragTo(20, 22)
	_ = f.nextAction() // ActionSelectStart
	_ = f.nextAction() // ActionSelectUpdate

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

	f.release(2, 23)
	f.expectNoMessage(30 * time.Millisecond)
}

func TestDragPaneOutsideFrameClearsTargetAndCancelsOnRelease(t *testing.T) {
	f := newMouseFixture(t, 100, 30, multiTabFrame(80, 24))

	f.press(10, 5)
	_ = f.nextAction()
	f.dragTo(10, 23)
	if msg, ok := f.nextAction().(protocol.ActionMovePanePreview); !ok || msg.TargetWindow != 3 {
		t.Fatalf("hover tab 3 = %#v", msg)
	}

	// Drag outside the 80x24 frame.
	f.dragTo(90, 28)
	if msg, ok := f.nextAction().(protocol.ActionMovePanePreview); !ok || msg.TargetWindow != protocol.MoveTargetNone {
		t.Fatalf("outside frame drag = %#v, want MoveTargetNone", msg)
	}

	f.release(90, 28)
	if _, ok := f.nextAction().(protocol.ActionMovePaneCancel); !ok {
		t.Fatal("expected ActionMovePaneCancel on outside release")
	}
}
