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
