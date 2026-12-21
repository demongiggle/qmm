package server

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

type windowID uint64

func (win *window) displayNumber() int {
	if win == nil {
		return -1
	}
	return win.number
}

// windowList owns window membership, display order, and both focus references.
// Slots are sorted by number. Removing a window leaves a gap, while an
// explicit reorder assigns dense numbers. IDs are never reassigned.
type windowList struct {
	ordered []*window
	nextID  windowID
	active  *window
	last    *window
}

func (w *windowList) at(number int) *window {
	i, found := w.position(number)
	if !found {
		return nil
	}
	return w.ordered[i]
}

func (w *windowList) byID(id windowID) *window {
	for _, win := range w.ordered {
		if win.id == id {
			return win
		}
	}
	return nil
}

func (w *windowList) position(number int) (int, bool) {
	return slices.BinarySearchFunc(w.ordered, number, func(win *window, number int) int {
		return cmp.Compare(win.number, number)
	})
}

func (w *windowList) add(win *window) {
	number := 0
	for _, existing := range w.ordered {
		if existing.number != number {
			break
		}
		number++
	}
	w.insert(number, win)
	w.activate(win)
}

func (w *windowList) insert(number int, win *window) {
	i, exists := w.position(number)
	if exists || number < 0 || win.id != 0 {
		panic("invalid window insertion")
	}
	w.nextID++
	win.id, win.number = w.nextID, number
	w.ordered = slices.Insert(w.ordered, i, win)
}

func (w *windowList) activate(win *window) bool {
	if win == nil || win == w.active || w.at(win.number) != win {
		return false
	}
	w.last, w.active = w.active, win
	return true
}

// remove selects the requested destination after a pane transfer. A normal
// close of the active window selects the previous window in tab order, or the
// new first window when the first window closes; closing an inactive window
// leaves focus unchanged. A removed identity is also cleared from last-window
// history.
func (w *windowList) remove(win, destination *window) {
	i, found := w.position(win.number)
	if !found || w.ordered[i] != win {
		return
	}
	w.ordered = slices.Delete(w.ordered, i, i+1)
	if destination != nil && w.at(destination.number) == destination {
		w.active = destination
	} else if w.active == win || w.active == nil {
		if len(w.ordered) == 0 {
			w.active = nil
		} else if i > 0 {
			w.active = w.ordered[i-1]
		} else {
			w.active = w.ordered[0]
		}
	}
	if w.last == win || w.last == w.active {
		w.last = nil
	}
}

func (w *windowList) cycle(delta int) bool {
	if w.active == nil || len(w.ordered) < 2 {
		return false
	}
	pos, _ := w.position(w.active.number)
	n := len(w.ordered)
	next := ((pos+delta)%n + n) % n
	return w.activate(w.ordered[next])
}

func (w *windowList) reorder(order []*window) bool {
	if len(order) != len(w.ordered) || slices.Equal(order, w.ordered) {
		return false
	}
	seen := make(map[windowID]bool, len(order))
	for i, win := range order {
		if win == nil || seen[win.id] || w.at(win.number) != win || (win.frozen && i != win.number) {
			return false
		}
		seen[win.id] = true
	}
	for i, win := range order {
		win.number = i
	}
	w.ordered = slices.Clone(order)
	return true
}

func (s *session) windowAt(number int) *window { return s.windows.at(number) }
func (s *session) activeWindow() *window       { return s.windows.active }
func (s *session) windowOrder() []*window      { return slices.Clone(s.windows.ordered) }
func (s *session) setWindowOrder(order []*window) bool {
	return s != nil && s.windows.reorder(order)
}

func (s *session) windowWithPane(paneID int) *window {
	for _, win := range s.windows.ordered {
		if win.tree != nil && win.tree.Has(paneID) {
			return win
		}
	}
	return nil
}

func (s *session) windowNumberHasPrefix(prefix string, longer bool) bool {
	for _, win := range s.windows.ordered {
		number := strconv.Itoa(win.number)
		if strings.HasPrefix(number, prefix) && (!longer || len(number) > len(prefix)) {
			return true
		}
	}
	return false
}
