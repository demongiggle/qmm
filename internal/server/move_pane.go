package server

import (
	"fmt"
	"time"

	"github.com/demongiggle/qmm/internal/layout"
	"github.com/demongiggle/qmm/internal/protocol"
)

type paneMoveMode uint8

const (
	paneMoveKeyboard paneMoveMode = iota + 1
	paneMoveMouse
)

// paneMoveState holds one attached client's live preview of moving a pane to
// another window. Session layouts and PTY sizes stay untouched until commit.
type paneMoveState struct {
	mode         paneMoveMode
	sourceWindow int
	paneID       int
	targetWindow int
	targetPane   int
	hasTarget    bool
}

// autoSplitDirection picks Vertical (side-by-side) when the target pane is
// visually wider than tall, or Horizontal (stacked) when taller. Terminal cells
// are roughly twice as tall as they are wide, so width is compared to 2*height.
// When only one axis can satisfy minimum pane dimensions, that axis wins.
func autoSplitDirection(r layout.Rect) layout.Direction {
	canVert := r.W >= 2*layout.MinPaneWidth+1
	canHoriz := r.H >= 2*layout.MinPaneHeight+1
	if canVert && !canHoriz {
		return layout.Vertical
	}
	if canHoriz && !canVert {
		return layout.Horizontal
	}
	if r.W >= r.H*2 {
		return layout.Vertical
	}
	return layout.Horizontal
}

func (s *session) otherWindowIndices(exclude int) []int {
	if s == nil {
		return nil
	}
	idxs := s.sortedWindowIndices()
	out := make([]int, 0, max(0, len(idxs)-1))
	for _, idx := range idxs {
		if idx != exclude && !s.windows[idx].frozen {
			out = append(out, idx)
		}
	}
	return out
}

func (s *session) initialMoveTarget(srcIdx int) (int, bool) {
	if s == nil {
		return protocol.MoveTargetNone, false
	}
	others := s.otherWindowIndices(srcIdx)
	if len(others) > 0 {
		for _, idx := range others {
			if idx > srcIdx {
				return idx, true
			}
		}
		return others[0], true
	}
	if src := s.windows[srcIdx]; src != nil && src.tree != nil && src.tree.Len() > 1 {
		return protocol.MoveTargetNew, true
	}
	return protocol.MoveTargetNone, false
}

func (s *session) validMoveTarget(paneID, srcIdx, targetIdx int) bool {
	if s == nil || s.panes[paneID] == nil {
		return false
	}
	srcWin := s.windows[srcIdx]
	if srcWin == nil || srcWin.frozen || srcWin.tree == nil || !srcWin.tree.Has(paneID) {
		return false
	}
	if targetIdx == protocol.MoveTargetNew {
		return srcWin.tree.Len() > 1
	}
	if targetIdx < 0 || targetIdx == srcIdx {
		return false
	}
	dstWin := s.windows[targetIdx]
	return dstWin != nil && !dstWin.frozen && dstWin.tree != nil && dstWin.tree.Len() > 0 && !dstWin.tree.Has(paneID)
}

func (s *session) validDrop(paneID, srcIdx, targetIdx, targetPane int) bool {
	if targetIdx != protocol.MoveTargetPane {
		return s.validMoveTarget(paneID, srcIdx, targetIdx)
	}
	w := s.windows[srcIdx]
	return w != nil && !w.frozen && !w.zoomed && w.tree != nil && paneID != targetPane && w.tree.Has(paneID) && w.tree.Has(targetPane)
}

func targetAnchorPane(w *window) (int, bool) {
	if w == nil || w.tree == nil {
		return 0, false
	}
	if w.tree.Has(w.activePane) {
		return w.activePane, true
	}
	ids := w.tree.Panes()
	if len(ids) == 0 {
		return 0, false
	}
	return ids[0], true
}

// buildMovePreviewTree constructs a cloned layout tree showing paneID placed
// inside targetIdx (or standalone for protocol.MoveTargetNew) without mutating
// session state.
func (s *session) buildMovePreviewTree(paneID, srcIdx, targetIdx int, area layout.Rect) *layout.Tree {
	if !s.validMoveTarget(paneID, srcIdx, targetIdx) {
		return nil
	}
	if targetIdx == protocol.MoveTargetNew {
		return layout.New(paneID)
	}
	dstWin := s.windows[targetIdx]
	anchorID, ok := targetAnchorPane(dstWin)
	if !ok {
		return nil
	}
	anchorRect := dstWin.tree.Compute(area)[anchorID]
	dir := autoSplitDirection(anchorRect)
	preview := dstWin.tree.Clone()
	if !preview.Split(anchorID, paneID, dir) {
		return nil
	}
	return preview
}

// movePaneToWindow transfers paneID from its current window to targetIdx (or a
// newly created window when targetIdx == protocol.MoveTargetNew). Focus moves
// to the destination window and pane; an empty source window is closed.
func (s *session) movePaneToWindow(paneID, targetIdx int, area layout.Rect) bool {
	if s == nil || s.panes[paneID] == nil {
		return false
	}
	var srcWin *window
	srcIdx := -1
	for idx, w := range s.windows {
		if w.tree != nil && w.tree.Has(paneID) {
			srcWin, srcIdx = w, idx
			break
		}
	}
	if srcWin == nil || !s.validMoveTarget(paneID, srcIdx, targetIdx) {
		return false
	}

	if targetIdx == protocol.MoveTargetNew {
		srcWin.tree.Remove(paneID)
		if srcWin.zoomed && srcWin.activePane == paneID {
			srcWin.zoomed = false
		}
		if srcWin.activePane == paneID {
			if ids := srcWin.tree.Panes(); len(ids) > 0 {
				srcWin.activePane = ids[0]
			}
		}
		newIdx := s.lowestFreeIndex()
		w := &window{
			index:      newIdx,
			tree:       layout.New(paneID),
			activePane: paneID,
			name:       fmt.Sprintf("window %d", newIdx),
		}
		if s.opts().autoNameWindows() {
			if n, _ := fgInfo(s.panes[paneID]); n != "" {
				w.name = n
			}
		}
		s.windows[newIdx] = w
		s.setActiveWindow(newIdx)
		return true
	}

	dstWin := s.windows[targetIdx]
	anchorID, ok := targetAnchorPane(dstWin)
	if !ok {
		return false
	}
	anchorRect := dstWin.tree.Compute(area)[anchorID]
	dir := autoSplitDirection(anchorRect)
	if !dstWin.tree.Split(anchorID, paneID, dir) {
		return false
	}
	dstWin.zoomed = false
	dstWin.activePane = paneID

	srcWin.tree.Remove(paneID)
	if srcWin.tree.Len() == 0 {
		delete(s.windows, srcIdx)
		if s.last == srcIdx {
			s.last = -1
		}
		// Keep s.last intact rather than recording the deleted window.
		s.active = targetIdx
	} else {
		if srcWin.zoomed && srcWin.activePane == paneID {
			srcWin.zoomed = false
		}
		if srcWin.activePane == paneID {
			if ids := srcWin.tree.Panes(); len(ids) > 0 {
				srcWin.activePane = ids[0]
			}
		}
		s.setActiveWindow(targetIdx)
	}
	return true
}

// openMovePane enters keyboard move-pane preview mode (prefix+m) for the active
// pane on one attached client.
func (s *Server) openMovePane(c *clientConn) {
	if s.sess == nil {
		return
	}
	w := s.activeWindow()
	if w == nil || w.tree == nil || !w.tree.Has(w.activePane) || s.sess.panes[w.activePane] == nil {
		return
	}
	target, ok := s.sess.initialMoveTarget(w.index)
	if !ok {
		c.enqueue(protocol.Notice{Text: "qmm: no other window to move pane to"})
		return
	}
	c.setMenu(menuNone)
	c.confirmOpen = false
	c.displayPanesOpen = false
	c.displayPanesInput = ""
	c.displayPanesDeadline = time.Time{}
	c.selection = nil
	c.prefixArmed = false
	c.prefixBuf = nil
	c.clearRepeat()
	c.paneMove = &paneMoveState{
		mode:         paneMoveKeyboard,
		sourceWindow: w.index,
		paneID:       w.activePane,
		targetWindow: target,
		hasTarget:    true,
	}
	c.forceFull = true
	s.broadcast()
}

func (s *Server) closeMovePane(c *clientConn) {
	if c.paneMove == nil {
		return
	}
	c.paneMove = nil
	c.prefixArmed = false
	c.prefixBuf = nil
	c.clearRepeat()
	c.forceFull = true
	s.broadcast()
}

// handleMovePaneInput consumes keys while keyboard move-pane mode is open.
func (s *Server) handleMovePaneInput(c *clientConn, data []byte) {
	mv := c.paneMove
	if mv == nil || mv.mode != paneMoveKeyboard || s.sess == nil {
		s.closeMovePane(c)
		return
	}
	seq := string(data)
	switch {
	case isHelpNav(seq, "C", "l"), seq == "n", seq == "\t":
		s.stepMovePaneTarget(c, 1)
	case isHelpNav(seq, "D", "h"), seq == "p", seq == "\x1b[Z":
		s.stepMovePaneTarget(c, -1)
	case seq == "c", seq == "C":
		s.selectMovePaneNewWindow(c)
	case seq == "\r", seq == "\n":
		if mv.hasTarget {
			s.commitPaneMove(mv.paneID, mv.targetWindow)
		} else {
			s.closeMovePane(c)
		}
	case seq == "\x1b", seq == "\x03", seq == "q", seq == "Q", seq == "m":
		s.closeMovePane(c)
	case len(seq) == 1 && seq[0] >= '0' && seq[0] <= '9':
		s.jumpMovePaneTarget(c, int(seq[0]-'0'))
	}
}

func (s *Server) stepMovePaneTarget(c *clientConn, delta int) {
	mv := c.paneMove
	if mv == nil || s.sess == nil {
		return
	}
	others := s.sess.otherWindowIndices(mv.sourceWindow)
	if len(others) == 0 {
		return
	}
	pos := -1
	for i, idx := range others {
		if idx == mv.targetWindow {
			pos = i
			break
		}
	}
	var next int
	if pos < 0 {
		if delta > 0 {
			next = others[0]
		} else {
			next = others[len(others)-1]
		}
	} else {
		next = others[(pos+delta+len(others))%len(others)]
	}
	if mv.hasTarget && mv.targetWindow == next {
		return
	}
	mv.targetWindow = next
	mv.hasTarget = true
	c.forceFull = true
	s.broadcast()
}

func (s *Server) selectMovePaneNewWindow(c *clientConn) {
	mv := c.paneMove
	if mv == nil || s.sess == nil {
		return
	}
	if !s.sess.validMoveTarget(mv.paneID, mv.sourceWindow, protocol.MoveTargetNew) {
		c.enqueue(protocol.Notice{Text: "qmm: pane is already alone in this window"})
		return
	}
	if mv.hasTarget && mv.targetWindow == protocol.MoveTargetNew {
		return
	}
	mv.targetWindow = protocol.MoveTargetNew
	mv.hasTarget = true
	c.forceFull = true
	s.broadcast()
}

func (s *Server) jumpMovePaneTarget(c *clientConn, idx int) {
	mv := c.paneMove
	if mv == nil || s.sess == nil {
		return
	}
	if !s.sess.validMoveTarget(mv.paneID, mv.sourceWindow, idx) {
		c.enqueue(protocol.Notice{Text: "qmm: invalid target window"})
		return
	}
	if mv.hasTarget && mv.targetWindow == idx {
		return
	}
	mv.targetWindow = idx
	mv.hasTarget = true
	c.forceFull = true
	s.broadcast()
}

// handleMovePanePreview updates the per-client mouse drag-to-tab preview.
func (s *Server) handleMovePanePreview(c *clientConn, paneID, targetIdx, targetPane int) {
	if s.sess == nil {
		return
	}
	w := s.activeWindow()
	if w == nil || w.tree == nil || !w.tree.Has(paneID) || s.sess.panes[paneID] == nil {
		s.handleMovePaneCancel(c)
		return
	}
	hasTarget := s.sess.validDrop(paneID, w.index, targetIdx, targetPane)
	if !hasTarget {
		targetIdx = protocol.MoveTargetNone
	}
	if mv := c.paneMove; mv != nil && mv.mode == paneMoveMouse &&
		mv.sourceWindow == w.index && mv.paneID == paneID &&
		mv.targetWindow == targetIdx && mv.targetPane == targetPane && mv.hasTarget == hasTarget {
		return
	}
	c.paneMove = &paneMoveState{
		mode:         paneMoveMouse,
		sourceWindow: w.index,
		paneID:       paneID,
		targetWindow: targetIdx,
		targetPane:   targetPane,
		hasTarget:    hasTarget,
	}
	c.forceFull = true
	s.broadcast()
}

func (s *Server) handleMovePaneCommit(c *clientConn, paneID, targetIdx, targetPane int) {
	mv := c.paneMove
	if mv == nil || mv.mode != paneMoveMouse || mv.paneID != paneID {
		return
	}
	if s.sess == nil {
		s.handleMovePaneCancel(c)
		return
	}
	w := s.activeWindow()
	if w == nil || w.index != mv.sourceWindow || !s.sess.validDrop(paneID, w.index, targetIdx, targetPane) {
		s.handleMovePaneCancel(c)
		return
	}
	if targetIdx == protocol.MoveTargetPane {
		w.tree.Swap(paneID, targetPane)
		w.activePane = paneID
		s.finishPaneMove()
	} else if !s.commitPaneMove(paneID, targetIdx) {
		s.handleMovePaneCancel(c)
	}
}

func (s *Server) handleMovePaneCancel(c *clientConn) {
	if c.paneMove == nil || c.paneMove.mode != paneMoveMouse {
		return
	}
	c.paneMove = nil
	c.forceFull = true
	s.broadcast()
}

func (s *Server) cancelInterruptedPaneMove(c *clientConn, msg any) {
	if c.paneMove == nil || c.paneMove.mode != paneMoveMouse {
		return
	}
	switch msg.(type) {
	case protocol.ActionMovePanePreview, protocol.ActionMovePaneCommit, protocol.ActionMovePaneCancel:
		return
	}
	c.paneMove = nil
	c.forceFull = true
	switch msg.(type) {
	case protocol.Detach, protocol.Shutdown:
		return
	}
	s.broadcast()
}

func (s *Server) commitPaneMove(paneID, targetIdx int) bool {
	if s.sess == nil {
		return false
	}
	if !s.sess.movePaneToWindow(paneID, targetIdx, s.contentRect()) {
		return false
	}
	s.finishPaneMove()
	return true
}

func (s *Server) finishPaneMove() {
	for cli := range s.clients {
		if cli.paneMove != nil {
			cli.paneMove = nil
			cli.forceFull = true
		}
	}
	s.dropSelections()
	s.relayout()
	s.needFull = true
	s.broadcast()
}

// syncPaneMoves validates every client's active pane-move preview against live
// session state before frames are composed.
func (s *Server) syncPaneMoves() {
	if s.sess == nil {
		return
	}
	w := s.activeWindow()
	for c := range s.clients {
		mv := c.paneMove
		if mv == nil {
			continue
		}
		if w == nil || w.index != mv.sourceWindow || w.tree == nil || !w.tree.Has(mv.paneID) || s.sess.panes[mv.paneID] == nil {
			c.paneMove = nil
			c.forceFull = true
			continue
		}
		if mv.hasTarget && !s.sess.validDrop(mv.paneID, mv.sourceWindow, mv.targetWindow, mv.targetPane) {
			if mv.mode == paneMoveKeyboard {
				if next, ok := s.sess.initialMoveTarget(mv.sourceWindow); ok {
					mv.targetWindow = next
					mv.hasTarget = true
				} else {
					c.paneMove = nil
				}
			} else {
				mv.targetWindow = protocol.MoveTargetNone
				mv.hasTarget = false
			}
			c.forceFull = true
		}
	}
}

func (c *compositor) paneMovePreview(s *session, area layout.Rect) (*layout.Tree, int, bool) {
	mv := c.paneMove
	if mv == nil || !mv.hasTarget {
		return nil, 0, false
	}
	if (c.copyMode != nil && c.copyMode.open) || c.configWarningOpen || c.confirmOpen || c.menu != menuNone || c.displayPanesOpen {
		return nil, 0, false
	}
	if mv.targetWindow == protocol.MoveTargetPane && s.validDrop(mv.paneID, mv.sourceWindow, mv.targetWindow, mv.targetPane) {
		tree := s.windows[mv.sourceWindow].tree.Clone()
		tree.Swap(mv.paneID, mv.targetPane)
		return tree, mv.paneID, true
	}
	tree := s.buildMovePreviewTree(mv.paneID, mv.sourceWindow, mv.targetWindow, area)
	if tree == nil {
		return nil, 0, false
	}
	return tree, mv.paneID, true
}

func movePaneTargetLabel(s *session, targetIdx int) string {
	if targetIdx == protocol.MoveTargetNew {
		return "+new"
	}
	if s != nil {
		if w := s.windows[targetIdx]; w != nil {
			return fmt.Sprintf("%d:%s", targetIdx, w.name)
		}
	}
	return fmt.Sprintf("%d", targetIdx)
}

func drawMovePaneBanner(setCell helpSetCell, r layout.Rect, label string, fg, bg int32) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	text := fitHelpText(" ⇄ "+label+" ", r.W)
	putHelpText(setCell, r.X, r.Y, r.W, text, fg, bg, protocol.StyleBold)
}

func drawMovePaneStatusHint(frame *protocol.Frame, setCell helpSetCell, cols, rows int, mv *paneMoveState, s *session, showClock bool, bar statusBarStyle) {
	if mv == nil {
		return
	}
	y := rows - 1
	start := 0
	for _, tab := range frame.Tabs {
		start = max(start, tab.End)
	}
	if start < cols {
		start++
	}
	end := cols - 1
	if showClock {
		end = cols - displayPanesClockWidth - 1
	}
	width := end - start
	if width <= 0 {
		return
	}
	var hint string
	if mv.mode == paneMoveMouse {
		if mv.hasTarget && mv.targetWindow == protocol.MoveTargetPane {
			hint = " release to swap "
		} else if mv.hasTarget {
			target := movePaneTargetLabel(s, mv.targetWindow)
			hint = fmt.Sprintf(" drop to move → %s ", target)
			if len([]rune(hint)) > width {
				hint = fmt.Sprintf(" → %s ", target)
			}
		} else {
			hint = " pane to swap · tab to move "
			if len([]rune(hint)) > width {
				hint = " pane/tab "
			}
		}
	} else {
		target := movePaneTargetLabel(s, mv.targetWindow)
		canNew := s != nil && s.validMoveTarget(mv.paneID, mv.sourceWindow, protocol.MoveTargetNew)
		if canNew && mv.targetWindow != protocol.MoveTargetNew {
			hint = fmt.Sprintf(" move → %s · ←/→ switch · c new · Enter confirm · Esc cancel ", target)
		} else {
			hint = fmt.Sprintf(" move → %s · ←/→ switch · Enter confirm · Esc cancel ", target)
		}
		if len([]rune(hint)) > width {
			hint = fmt.Sprintf(" move → %s · ←/→ · Enter · Esc ", target)
		}
		if len([]rune(hint)) > width {
			hint = fmt.Sprintf(" → %s · Enter ", target)
		}
	}
	putHelpText(setCell, start, y, width, fitHelpText(hint, width), bar.accent, bar.bg, protocol.StyleBold)
}
