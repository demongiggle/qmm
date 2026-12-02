package server

import "github.com/demongiggle/qmm/internal/protocol"

// windowTabDrag tracks a status-bar tab drag for one client. The source window
// is kept by identity so a concurrent reorder cannot make a stale numeric index
// move the wrong window.
type windowTabDrag struct {
	source *window
	slot   int
}

// windowOrder returns the current windows in their displayed/numeric order.
func (s *session) windowOrder() []*window {
	idxs := s.sortedWindowIndices()
	order := make([]*window, 0, len(idxs))
	for _, idx := range idxs {
		if w := s.windows[idx]; w != nil {
			order = append(order, w)
		}
	}
	return order
}

// hasWindow reports whether w still belongs to the session.
func (s *session) hasWindow(w *window) bool {
	if w == nil {
		return false
	}
	for _, cur := range s.windows {
		if cur == w {
			return true
		}
	}
	return false
}

// sameWindowOrder compares two orders by window identity.
func sameWindowOrder(a, b []*window) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// setWindowOrder installs order as the dense 0..N-1 window numbering. It
// returns false for an invalid or unchanged order. Active and last window
// pointers are remapped by identity so a move does not change which window is
// selected.
func (s *session) setWindowOrder(order []*window) bool {
	if s == nil || len(order) != len(s.windows) || len(order) == 0 {
		return false
	}
	seen := make(map[*window]bool, len(order))
	for i, w := range order {
		if w == nil || seen[w] || (w.frozen && i != w.index) {
			return false
		}
		seen[w] = true
	}
	for _, w := range s.windows {
		if !seen[w] {
			return false
		}
	}

	old := s.windowOrder()
	if sameWindowOrder(old, order) {
		return false
	}

	oldActive := s.windows[s.active]
	oldLast := s.windows[s.last]

	windows := make(map[int]*window, len(order))
	for i, w := range order {
		windows[i] = w
		w.index = i
	}

	active := 0
	last := -1
	for i, w := range order {
		if w == oldActive {
			active = i
		}
		if w == oldLast {
			last = i
		}
	}

	s.windows = windows
	s.active = active
	s.last = last
	return true
}

// commitWindowOrder installs a changed order and resets state that depends on
// numeric window indices or the drag preview.
func (s *Server) commitWindowOrder(order []*window) bool {
	if s == nil || s.sess == nil || !s.sess.setWindowOrder(order) {
		return false
	}
	for c := range s.clients {
		s.closeWindowGoto(c)
		c.windowDrag = nil
	}
	s.needFull = true
	s.broadcast()
	return true
}

// moveActiveWindow swaps the active window with its neighbor. Edges are no-ops.
func (s *Server) moveActiveWindow(delta int) {
	if s == nil || s.sess == nil || delta == 0 {
		return
	}
	order := s.sess.windowOrder()
	pos := -1
	for i, w := range order {
		if w == s.sess.activeWindow() {
			pos = i
			break
		}
	}
	next := pos + delta
	if pos < 0 || next < 0 || next >= len(order) {
		return
	}
	order[pos], order[next] = order[next], order[pos]
	s.commitWindowOrder(order)
}

func clampWindowSlot(slot, n int) int {
	if slot < 0 {
		return 0
	}
	if slot > n {
		return n
	}
	return slot
}

// windowDragStart begins a client-local tab drag. Index is from the client's
// last frame; resolving it here keeps the server authoritative.
func (s *Server) windowDragStart(c *clientConn, index, slot int) {
	if c == nil || s.sess == nil || c.windowDrag != nil {
		return
	}
	w := s.sess.windows[index]
	if w == nil || w.frozen {
		return
	}
	c.windowDrag = &windowTabDrag{source: w, slot: clampWindowSlot(slot, len(s.sess.windows))}
	c.forceFull = true
	s.broadcast()
}

// windowDragUpdate moves only the initiating client's insertion marker.
func (s *Server) windowDragUpdate(c *clientConn, slot int) {
	if c == nil || c.windowDrag == nil || s.sess == nil {
		return
	}
	slot = clampWindowSlot(slot, len(s.sess.windows))
	if slot == c.windowDrag.slot {
		return
	}
	c.windowDrag.slot = slot
	c.forceFull = true
	s.broadcast()
}

// windowDragEnd inserts the source window at the drop boundary and commits the
// resulting dense order. The slot is in the pre-removal order, so it shifts by
// one when the source was to its left.
func (s *Server) windowDragEnd(c *clientConn, slot int) {
	if c == nil || s.sess == nil || c.windowDrag == nil {
		return
	}
	drag := c.windowDrag
	c.windowDrag = nil
	order := s.sess.windowOrder()
	sourcePos := -1
	for i, w := range order {
		if w == drag.source {
			sourcePos = i
			break
		}
	}
	if sourcePos < 0 {
		c.forceFull = true
		s.broadcast()
		return
	}
	slot = clampWindowSlot(slot, len(order))
	if sourcePos < slot {
		slot--
	}
	reordered := make([]*window, 0, len(order))
	for _, w := range order {
		if w != drag.source {
			reordered = append(reordered, w)
		}
	}
	reordered = append(reordered, nil)
	copy(reordered[slot+1:], reordered[slot:])
	reordered[slot] = drag.source
	if !s.commitWindowOrder(reordered) {
		c.forceFull = true
		s.broadcast()
	}
}

func (s *Server) windowDragCancel(c *clientConn) {
	if c == nil || c.windowDrag == nil {
		return
	}
	c.windowDrag = nil
	c.forceFull = true
	s.broadcast()
}

// cancelInterruptedWindowDrag runs before dispatch. Only the four drag messages
// keep the preview alive; any other input abandons it.
func (s *Server) cancelInterruptedWindowDrag(c *clientConn, msg any) {
	if c == nil || c.windowDrag == nil {
		return
	}
	switch msg.(type) {
	case protocol.ActionWindowDragStart, protocol.ActionWindowDragUpdate,
		protocol.ActionWindowDragEnd, protocol.ActionWindowDragCancel:
		return
	default:
		s.windowDragCancel(c)
	}
}
