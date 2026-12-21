package server

import "testing"

func TestWindowListTracksIdentityThroughReorderAndClose(t *testing.T) {
	var windows windowList
	first, second, third := &window{}, &window{}, &window{}
	windows.add(first)
	windows.add(second)
	windows.add(third)
	if !windows.reorder([]*window{third, first, second}) {
		t.Fatal("valid reorder failed")
	}
	if windows.active != third || windows.last != second || windows.at(0) != third || windows.at(2) != second {
		t.Fatal("reorder changed focus identity or failed to update display numbers")
	}
	id := second.id
	windows.remove(second, nil)
	if windows.last != nil || windows.byID(id) != nil || windows.at(2) != nil {
		t.Fatal("removed window retained membership, a display number, or last-window history")
	}
	replacement := &window{}
	windows.add(replacement)
	if replacement.id == id || windows.at(2) != replacement || windows.active != replacement || windows.last != third {
		t.Fatal("adding a window did not reuse only the vacant display number")
	}
	for _, win := range []*window{first, third, replacement} {
		windows.remove(win, nil)
	}
	if len(windows.ordered) != 0 || windows.active != nil || windows.last != nil || windows.cycle(1) {
		t.Fatal("empty session retained windows or navigable focus")
	}
}

func TestWindowListRemoveFocusesPreviousUnlessFirst(t *testing.T) {
	var windows windowList
	w0, w1, w2, w3 := &window{}, &window{}, &window{}, &window{}
	windows.add(w0)
	windows.add(w1)
	windows.add(w2)
	windows.add(w3)

	// Closing an inactive window keeps the current active window focused.
	windows.remove(w1, nil)
	if windows.active != w3 {
		t.Fatalf("closing inactive window changed active to %v, want w3", windows.active)
	}

	// Closing the last active window moves back to the previous window (w2).
	windows.remove(w3, nil)
	if windows.active != w2 {
		t.Fatalf("closing last window focused %v, want previous w2", windows.active)
	}

	// Reorder so w2 is first and w0 is second, then close the first window.
	if !windows.reorder([]*window{w2, w0}) {
		t.Fatal("reorder failed")
	}
	windows.remove(w2, nil)
	if windows.active != w0 {
		t.Fatalf("closing first window focused %v, want next w0", windows.active)
	}
}
