package server

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/demongiggle/qmm/internal/layout"
	"github.com/demongiggle/qmm/internal/protocol"
)

const (
	colCopySelectionBG int32 = 24
	colCopySelectionFG int32 = 231
	colCopyCursorBG    int32 = 46
	colCopyCursorFG    int32 = 16
	// OSC 52 payloads are capped so a huge selection cannot flood the
	// client's terminal with an enormous escape sequence.
	clipboardLimit    = 64 * 1024
	pasteHistoryLimit = 20
	wheelStepLines    = 3
	// copyModeBadge marks unfocused panes that remain paused in copy mode.
	copyModeBadge = "[copy]"
)

// copyModeState is one attached client's view of a single pane's scrollback.
// It is per-client and per-pane: the pane keeps running for everyone else while
// this client browses and selects text, and its state persists across pane
// switches, window switches, and menus until closed while focused or until the
// pane exits. Mouse drags do not open copy mode; they use the non-modal
// selectionState instead.
type copyModeState struct {
	open   bool
	paneID int
	// rect is the pane's screen viewport while visible, or empty when hidden
	// in another window or a folded drop-down.
	rect layout.Rect
	// mouseDrag is true once a drag inside the copy view has re-anchored the
	// selection, so select-update messages extend it instead of moving the
	// keyboard cursor.
	mouseDrag bool
	lines     []copyLine

	top    int // first buffer line shown
	cursor copyPoint

	selKind selectionKind
	anchor  copyPoint

	count    int  // pending numeric prefix for a motion
	pendingG bool // awaiting the second 'g' of gg

	searchActive   bool
	searchBack     bool
	query          string
	lastQuery      string
	lastSearchBack bool
}

func (v *clientView) copyModeFor(paneID int) *copyModeState {
	if v == nil || v.copyModes == nil {
		return nil
	}
	st := v.copyModes[paneID]
	if st == nil || !st.open {
		return nil
	}
	return st
}

func (v *clientView) setCopyMode(st *copyModeState) {
	if v == nil || st == nil {
		return
	}
	if v.copyModes == nil {
		v.copyModes = make(map[int]*copyModeState)
	}
	st.open = true
	v.copyModes[st.paneID] = st
}

func (v *clientView) deleteCopyMode(paneID int) bool {
	if v == nil || v.copyModes == nil {
		return false
	}
	st, ok := v.copyModes[paneID]
	if !ok {
		return false
	}
	st.open = false
	delete(v.copyModes, paneID)
	return true
}

func (v *clientView) hasCopyMode() bool {
	return v != nil && len(v.copyModes) > 0
}

func (v *clientView) focusedCopyModeIn(s *session) *copyModeState {
	if v == nil || s == nil {
		return nil
	}
	p := s.focusedPane()
	if p == nil {
		return nil
	}
	return v.copyModeFor(p.id)
}

func (s *Server) focusedCopyMode(c *clientConn) *copyModeState {
	if s == nil || s.sess == nil || c == nil {
		return nil
	}
	return c.focusedCopyModeIn(s.sess)
}

// viewRows is how many scrollback lines the pane shows. The copy status line
// covers the session status bar instead of the pane's last row, so the view
// keeps the pane's full height.
func (st *copyModeState) viewRows() int {
	if st.rect.H < 1 {
		return 1
	}
	return st.rect.H
}

// covers reports whether the copy view is drawn at (x, y).
func (st *copyModeState) covers(x, y int) bool {
	return st.rect.Contains(x, y)
}

func (st *copyModeState) maxTop() int {
	n := len(st.lines) - st.viewRows()
	if n < 0 {
		return 0
	}
	return n
}

func (st *copyModeState) clampTop() {
	st.top = clampInt(st.top, 0, st.maxTop())
}

func (st *copyModeState) lineLen(line int) int {
	return lineLenAt(st.lines, line)
}

func (st *copyModeState) clampCursor() {
	if len(st.lines) == 0 {
		st.cursor = copyPoint{}
		return
	}
	st.cursor.line = clampInt(st.cursor.line, 0, len(st.lines)-1)
	st.cursor.col = clampInt(st.cursor.col, 0, st.lineLen(st.cursor.line)-1)
}

func (st *copyModeState) ensureVisible() {
	st.clampCursor()
	if st.cursor.line < st.top {
		st.top = st.cursor.line
	} else if st.cursor.line >= st.top+st.viewRows() {
		st.top = st.cursor.line - st.viewRows() + 1
	}
	st.clampTop()
}

func (st *copyModeState) takeCount(def int) int {
	if st.count < 1 {
		return def
	}
	n := st.count
	st.count = 0
	return n
}

func (st *copyModeState) clearCount() {
	st.count = 0
	st.pendingG = false
}

// scrollBy moves the viewport and the cursor together. Positive n goes
// towards newer lines, negative n towards older scrollback.
func (st *copyModeState) scrollBy(n int) {
	old := st.top
	st.top = clampInt(st.top+n, 0, st.maxTop())
	st.cursor.line = clampInt(st.cursor.line+(st.top-old), 0, len(st.lines)-1)
	st.clampCursor()
	st.ensureVisible()
}

// scrollViewport moves only the viewport, leaving the cursor and any active
// selection anchored in place. Positive n goes towards newer lines, negative
// n towards older scrollback.
func (st *copyModeState) scrollViewport(n int) {
	st.top = clampInt(st.top+n, 0, st.maxTop())
}

// wheelScroll scrolls copy mode in response to mouse wheel input. When a
// selection is active, only the viewport moves so scrolling does not adjust
// the selection; otherwise the cursor rides with the viewport.
func (st *copyModeState) wheelScroll(n int) {
	if st.selKind != selectionNone {
		st.scrollViewport(n)
		return
	}
	st.scrollBy(n)
}

func (st *copyModeState) move(dLine, dCol, count int) {
	st.cursor.line = clampInt(st.cursor.line+dLine*count, 0, len(st.lines)-1)
	st.cursor.col = clampInt(st.cursor.col+dCol*count, 0, st.lineLen(st.cursor.line)-1)
	st.ensureVisible()
}

func (st *copyModeState) gotoLine(n int) {
	st.cursor.line = clampInt(n, 0, len(st.lines)-1)
	st.cursor.col = 0
	st.ensureVisible()
}

func (st *copyModeState) lineEnd() int {
	line := st.lines[st.cursor.line]
	for i := len(line.cells) - 1; i >= 0; i-- {
		if line.cells[i].Ch != ' ' && line.cells[i].Ch != 0 {
			return i
		}
	}
	return 0
}

func (st *copyModeState) firstNonBlank() int {
	line := st.lines[st.cursor.line]
	for i, c := range line.cells {
		if c.Ch != ' ' && c.Ch != 0 {
			return i
		}
	}
	return 0
}

func (st *copyModeState) cellAt(p copyPoint) rune {
	if p.line < 0 || p.line >= len(st.lines) {
		return ' '
	}
	line := st.lines[p.line]
	if p.col < 0 || p.col >= len(line.cells) {
		return ' '
	}
	if line.cells[p.col].Ch == 0 {
		return ' '
	}
	return line.cells[p.col].Ch
}

func charClass(ch rune) int {
	switch {
	case unicode.IsSpace(ch):
		return 0
	case unicode.IsLetter(ch) || unicode.IsDigit(ch) || ch == '_':
		return 1
	default:
		return 2
	}
}

func (st *copyModeState) nextPos(p copyPoint) (copyPoint, bool) {
	if p.col+1 < st.lineLen(p.line) {
		return copyPoint{p.line, p.col + 1}, true
	}
	if p.line+1 < len(st.lines) {
		return copyPoint{p.line + 1, 0}, true
	}
	return p, false
}

func (st *copyModeState) prevPos(p copyPoint) (copyPoint, bool) {
	if p.col > 0 {
		return copyPoint{p.line, p.col - 1}, true
	}
	if p.line > 0 {
		return copyPoint{p.line - 1, st.lineLen(p.line-1) - 1}, true
	}
	return p, false
}

func (st *copyModeState) wordForward(count int) {
	p := st.cursor
	for i := 0; i < count; i++ {
		cls := charClass(st.cellAt(p))
		q, ok := st.nextPos(p)
		moved := false
		for ok {
			next := charClass(st.cellAt(q))
			if q.line != p.line || next != cls {
				if next != 0 || q.line != p.line {
					p = q
					moved = true
					break
				}
				cls = 0
			}
			p = q
			q, ok = st.nextPos(p)
		}
		if !moved {
			break
		}
	}
	st.cursor = p
	st.ensureVisible()
}

func (st *copyModeState) wordBackward(count int) {
	p := st.cursor
	for i := 0; i < count; i++ {
		q, ok := st.prevPos(p)
		for ok && charClass(st.cellAt(q)) == 0 {
			q, ok = st.prevPos(q)
		}
		if !ok {
			p = q
			break
		}
		cls := charClass(st.cellAt(q))
		p = q
		for {
			q, ok = st.prevPos(p)
			if !ok || q.line != p.line || charClass(st.cellAt(q)) != cls {
				break
			}
			p = q
		}
	}
	st.cursor = p
	st.ensureVisible()
}

func (st *copyModeState) wordEnd(count int) {
	p := st.cursor
	for i := 0; i < count; i++ {
		q, ok := st.nextPos(p)
		for ok && charClass(st.cellAt(q)) == 0 {
			q, ok = st.nextPos(q)
		}
		if !ok {
			break
		}
		cls := charClass(st.cellAt(q))
		p = q
		for {
			q, ok = st.nextPos(p)
			if !ok || q.line != p.line || charClass(st.cellAt(q)) != cls {
				break
			}
			p = q
		}
	}
	st.cursor = p
	st.ensureVisible()
}

func (st *copyModeState) startSelection(kind selectionKind) {
	st.selKind = kind
	st.anchor = st.cursor
}

func (st *copyModeState) inSelection(line, col int) bool {
	return pointSelected(st.selKind, st.anchor, st.cursor, line, col)
}

func (st *copyModeState) selectedText() string {
	if len(st.lines) == 0 {
		return ""
	}
	if st.selKind == selectionNone {
		return st.lines[clampInt(st.cursor.line, 0, len(st.lines)-1)].text()
	}
	return selectionText(st.lines, st.selKind, st.anchor, st.cursor)
}

func (st *copyModeState) findNext(reverse bool) {
	if st.lastQuery == "" || len(st.lines) == 0 {
		return
	}
	needle := strings.ToLower(st.lastQuery)
	dir := 1
	if st.lastSearchBack != reverse {
		dir = -1
	}
	n := len(st.lines)
	for step := 1; step <= n; step++ {
		idx := (st.cursor.line + dir*step + n*2) % n
		text := strings.ToLower(st.lines[idx].text())
		var at int
		if dir > 0 {
			at = strings.Index(text, needle)
		} else {
			at = strings.LastIndex(text, needle)
		}
		if at < 0 {
			continue
		}
		// The match offset is a rune index in the copy text, but cursor
		// columns are terminal columns; placeholders widen lines past the
		// runes text() returns, so convert before placing the cursor.
		col := st.lines[idx].colForRune(utf8.RuneCountInString(text[:at]))
		st.cursor = copyPoint{line: idx, col: clampInt(col, 0, st.lineLen(idx)-1)}
		st.ensureVisible()
		return
	}
}

// ---------------------------------------------------------------------------
// open/close and input
// ---------------------------------------------------------------------------

func (s *Server) openCopyMode(c *clientConn, scrollUp int) {
	if st := s.focusedCopyMode(c); st != nil {
		if scrollUp > 0 {
			st.wheelScroll(-scrollUp)
			c.forceFull = true
			s.broadcast()
		}
		return
	}
	p := s.sess.focusedPane()
	if p == nil {
		return
	}
	rect, ok := s.paneRects()[p.id]
	if !ok || rect.W < 1 || rect.H < 1 {
		return
	}
	lines, cursor := p.copyBufferAtCursor()
	if len(lines) == 0 {
		lines = []copyLine{blankCopyLine(rect.W)}
		cursor = copyPoint{}
	}
	st := &copyModeState{
		open:   true,
		paneID: p.id,
		lines:  lines,
		rect:   rect,
		cursor: cursor,
	}
	// Start where the pane's cursor is (tmux behavior), with the bottom of the
	// buffer in view so the live screen maps onto the pane as the user left it.
	st.top = st.maxTop()
	st.ensureVisible()
	if c.selection != nil && c.selection.paneID == p.id {
		c.selection = nil
	}
	c.setCopyMode(st)
	c.forceFull = true
	c.clearRepeat()
	if scrollUp > 0 {
		st.scrollBy(-scrollUp)
	}
	s.broadcast()
}

func (s *Server) closeCopyMode(c *clientConn) {
	st := s.focusedCopyMode(c)
	if st == nil {
		return
	}
	c.deleteCopyMode(st.paneID)
	if c.copyDragPaneID == st.paneID {
		c.copyDragPaneID = 0
	}
	c.forceFull = true
	c.clearRepeat()
	s.broadcast()
}

// scrToBuffer maps screen cell coordinates onto the copy-mode buffer. The copy
// view fills the pane rect line for line. Columns are clamped to the line
// length; points outside the pane clamp to its edges so a drag that leaves the
// pane keeps extending the selection.
func (st *copyModeState) scrToBuffer(x, y int) copyPoint {
	viewRows := st.viewRows()
	row := clampInt(y-st.rect.Y, 0, viewRows-1)
	line := st.top + row
	if len(st.lines) == 0 {
		line = 0
	} else {
		line = clampInt(line, 0, len(st.lines)-1)
	}
	maxCol := st.lineLen(line) - 1
	if maxCol < 0 {
		maxCol = 0
	}
	return copyPoint{line: line, col: clampInt(x-st.rect.X, 0, maxCol)}
}

// syncCopyModes keeps every client's per-pane copy views synced to their
// panes' current viewports. Off-screen panes (in another window or a folded
// drop-down) retain their cursor, scroll position, and selection until their
// pane exits or the user closes copy mode while focused on that pane.
func (s *Server) syncCopyModes() {
	if s.sess == nil {
		return
	}
	w := s.activeWindow()
	var splitRects map[int]layout.Rect
	var zoom *zoomViewport
	haveWindow := false
	dropOpen := s.dropdownOpen()
	var dropInner layout.Rect
	if dropOpen {
		_, dropInner = s.dropdownRects()
	}
	for c := range s.clients {
		if len(c.copyModes) == 0 {
			continue
		}
		if !haveWindow && w != nil {
			g := w.committedGeometry(s.contentRect())
			splitRects = g.splitRects()
			zoom = g.zoom
			haveWindow = true
		}
		for paneID, st := range c.copyModes {
			if st == nil || !st.open || s.sess.panes[paneID] == nil {
				if st != nil {
					st.open = false
				}
				delete(c.copyModes, paneID)
				if c.copyDragPaneID == paneID {
					c.copyDragPaneID = 0
				}
				c.forceFull = true
				continue
			}
			var r layout.Rect
			switch {
			case s.sess.isDropdownPane(paneID):
				if dropOpen {
					r = dropInner
				}
			case w != nil && w.tree.Has(paneID):
				if zoom != nil && zoom.paneID == paneID {
					r = zoom.inner
				} else {
					r = splitRects[paneID]
				}
			}
			if r != st.rect {
				st.rect = r
				if r.W > 0 && r.H > 0 {
					st.ensureVisible()
				}
				c.forceFull = true
			}
		}
	}
}

// handleWheel maps mouse wheel steps to copy-mode scrolling on the focused
// pane. Wheel-up enters copy mode (tmux behavior); wheel-down at the bottom of
// the buffer closes it.
func (s *Server) handleWheel(c *clientConn, delta int) {
	if delta == 0 {
		return
	}
	// A pending mouse selection owns the wheel: it scrolls the frozen snapshot
	// without adjusting the selection or entering copy mode.
	if c.selection != nil {
		s.wheelSelection(c, delta)
		return
	}
	st := s.focusedCopyMode(c)
	if st == nil {
		if delta < 0 {
			s.openCopyMode(c, clampInt(-delta, 0, 20)*wheelStepLines)
		}
		return
	}
	if st.rect.W == 0 {
		return
	}
	if delta < 0 {
		// Towards older scrollback lines.
		st.wheelScroll(-clampInt(-delta, 0, 20) * wheelStepLines)
	} else {
		before := st.top
		st.wheelScroll(clampInt(delta, 0, 20) * wheelStepLines)
		if st.top == before && st.top >= st.maxTop() {
			s.closeCopyMode(c)
			return
		}
	}
	c.forceFull = true
	s.broadcast()
}

// handleCopyModeClick handles a mouse click inside the focused pane's copy
// view: it clears any active selection and moves the copy cursor to the
// clicked cell. Clicks outside the copy view return false so focusing another
// pane preserves this pane's copy mode.
func (s *Server) handleCopyModeClick(c *clientConn, x, y int) bool {
	st := s.focusedCopyMode(c)
	if st == nil || !st.covers(x, y) {
		return false
	}
	p := st.scrToBuffer(x, y)
	changed := st.selKind != selectionNone || st.cursor != p
	st.selKind = selectionNone
	st.cursor = p
	st.clearCount()
	if changed {
		c.forceFull = true
		s.broadcast()
	}
	return true
}

func (s *Server) copySelection(c *clientConn) {
	st := s.focusedCopyMode(c)
	if st == nil {
		return
	}
	s.deliverClipboard(c, st.selectedText())
	s.closeCopyMode(c)
}

// deliverClipboard records a session copy and updates the copying client's clipboard.
func (s *Server) deliverClipboard(c *clientConn, text string) {
	text = clampClipboardText(text, clipboardLimit)
	if text == "" {
		return
	}
	history := make([]string, 1, min(len(s.pasteHistory)+1, pasteHistoryLimit))
	history[0] = text
	for _, previous := range s.pasteHistory {
		if previous != text {
			history = append(history, previous)
			if len(history) == pasteHistoryLimit {
				break
			}
		}
	}
	s.pasteHistory = history
	c.enqueue(protocol.Clipboard{Text: text})
}

// clampClipboardText caps a selection at limit bytes without cutting a
// multi-byte UTF-8 rune in half. The result is always valid UTF-8 for the
// rune-based text produced by copyLine.text().
func clampClipboardText(text string, limit int) string {
	if limit < 0 {
		limit = 0
	}
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	// History can outlive the selection. Release the oversized backing string.
	return strings.Clone(text[:cut])
}

func (s *Server) pasteClipboard(c *clientConn) {
	if len(s.pasteHistory) == 0 {
		c.enqueue(protocol.Notice{Text: emptyPasteNotice})
		return
	}
	s.writePanePaste(c, []byte(s.pasteHistory[0]))
}

// normalizeCopyKey folds xterm modifier variants of the arrow/Home/End keys
// back onto their plain sequences so copy mode sees one key per motion.
func normalizeCopyKey(seq string) string {
	if !strings.HasPrefix(seq, "\x1b[") || len(seq) < 4 {
		return seq
	}
	final := seq[len(seq)-1]
	switch final {
	case 'A', 'B', 'C', 'D', 'H', 'F':
		return "\x1b[" + string(final)
	default:
		return seq
	}
}

// handleCopyModeInput consumes vim-style keys for the focused pane's copy
// mode. Prefix chords are parsed upstream in handlePaneInput / handlePaneKeyEvent;
// unknown keys are swallowed so nothing can leak into the pane.
func (s *Server) handleCopyModeInput(c *clientConn, data []byte) {
	st := s.focusedCopyMode(c)
	if st == nil {
		return
	}
	seq := normalizeCopyKey(string(data))
	if st.rect.W == 0 {
		if seq == "q" || seq == "\x1b" || seq == "\x03" {
			s.closeCopyMode(c)
		}
		return
	}

	if st.searchActive {
		switch {
		case seq == "\r" || seq == "\n":
			st.lastQuery = st.query
			st.lastSearchBack = st.searchBack
			st.searchActive = false
			st.query = ""
			st.findNext(false)
		case seq == "\x1b" || seq == "\x03":
			st.searchActive = false
			st.query = ""
		case seq == "\x7f" || seq == "\x08":
			if st.query != "" {
				_, size := utf8.DecodeLastRuneInString(st.query)
				st.query = st.query[:len(st.query)-size]
			}
		default:
			if !strings.HasPrefix(seq, "\x1b") { // ignore arrow/function keys
				for _, ch := range seq {
					if ch >= 0x20 && ch != 0x7f {
						st.query += string(ch)
					}
				}
			}
		}
		c.forceFull = true
		s.broadcast()
		return
	}

	// The configured copy key behaves like y: copy the selection and leave
	// copy mode. y and Enter remain available as built-in fallbacks.
	if s.sess != nil && seq == copyKeySequence(s.sess.opts()) {
		s.copySelection(c)
		return
	}

	// A pending 'g' only means something when followed by another 'g'.
	if st.pendingG {
		st.pendingG = false
		if seq == "g" {
			n := st.takeCount(1)
			st.gotoLine(n - 1)
			c.forceFull = true
			s.broadcast()
		} else {
			st.clearCount()
		}
		return
	}

	if len(seq) == 1 && seq[0] >= '0' && seq[0] <= '9' && (st.count > 0 || seq[0] != '0') {
		st.count = clampInt(st.count*10+int(seq[0]-'0'), 0, 100000)
		return
	}

	up := seq == "k" || seq == "\x1b[A" || seq == "\x1bOA"
	down := seq == "j" || seq == "\x1b[B" || seq == "\x1bOB"
	left := seq == "h" || seq == "\x1b[D" || seq == "\x1bOD"
	right := seq == "l" || seq == "\x1b[C" || seq == "\x1bOC"

	switch {
	case up:
		st.move(-1, 0, st.takeCount(1))
	case down:
		st.move(1, 0, st.takeCount(1))
	case left:
		st.move(0, -1, st.takeCount(1))
	case right:
		st.move(0, 1, st.takeCount(1))
	case seq == "w":
		st.wordForward(st.takeCount(1))
	case seq == "b":
		st.wordBackward(st.takeCount(1))
	case seq == "e":
		st.wordEnd(st.takeCount(1))
	case seq == "0":
		st.cursor.col = 0
		st.ensureVisible()
	case seq == "^":
		st.cursor.col = st.firstNonBlank()
		st.ensureVisible()
	case seq == "$":
		st.cursor.col = st.lineEnd()
		st.ensureVisible()
	case seq == "g":
		st.pendingG = true
	case seq == "G":
		n := st.takeCount(0)
		if n == 0 {
			st.gotoLine(len(st.lines) - 1)
		} else {
			st.gotoLine(n - 1)
		}
	case seq == "H":
		st.gotoLine(st.top)
	case seq == "M":
		st.gotoLine(st.top + st.viewRows()/2)
	case seq == "L":
		st.gotoLine(st.top + st.viewRows() - 1)
	case seq == "\x15" || seq == "\x02" || seq == "\x1b[5~": // Ctrl-u / Ctrl-b / PgUp
		n := st.viewRows() / 2
		if seq == "\x02" || seq == "\x1b[5~" {
			n = st.viewRows()
		}
		if st.count > 0 {
			n = st.takeCount(n)
		} else {
			st.clearCount()
		}
		st.scrollBy(-n)
	case seq == "\x04" || seq == "\x06" || seq == "\x1b[6~": // Ctrl-d / Ctrl-f / PgDn
		n := st.viewRows() / 2
		if seq == "\x06" || seq == "\x1b[6~" {
			n = st.viewRows()
		}
		if st.count > 0 {
			n = st.takeCount(n)
		} else {
			st.clearCount()
		}
		st.scrollBy(n)
	case seq == "\x1b[H" || seq == "\x1bOH":
		st.cursor.col = 0
		st.ensureVisible()
	case seq == "\x1b[F" || seq == "\x1bOF":
		st.cursor.col = st.lineEnd()
		st.ensureVisible()
	case seq == "v":
		st.startSelection(selectionChar)
	case seq == "V":
		st.startSelection(selectionLine)
	case seq == "\x16": // Ctrl-v
		st.startSelection(selectionRect)
	case seq == "/":
		st.searchActive, st.searchBack, st.query = true, false, ""
	case seq == "?":
		st.searchActive, st.searchBack, st.query = true, true, ""
	case seq == "n":
		st.findNext(false)
	case seq == "N":
		st.findNext(true)
	case seq == "y" || seq == "\r" || seq == "\n":
		s.copySelection(c)
		return
	case seq == "q" || seq == "\x1b":
		s.closeCopyMode(c)
		return
	case seq == "\x03": // Ctrl-c
		// Plain Ctrl-C reaches the server even when the terminal grabs the
		// configured modified copy chord for its own clipboard. Copy when a
		// selection is active (mouse drag, v/V/Ctrl-v); otherwise leave
		// without copying so an empty copy mode still quits cleanly.
		if st.selKind != selectionNone {
			s.copySelection(c)
			return
		}
		s.closeCopyMode(c)
		return
	default:
		st.clearCount()
	}
	c.forceFull = true
	s.broadcast()
}

// ---------------------------------------------------------------------------
// overlay rendering
// ---------------------------------------------------------------------------

// drawCopyMode paints a pane's copy view into r. Everything outside r (other
// panes, borders, the bar row) stays as composed. Unfocused panes hide the
// active copy cursor and show a subtle top-left corner indicator instead.
func (c *compositor) drawCopyMode(setCell copyCellSetter, st *copyModeState, r layout.Rect, focused bool) {
	if r.W < 1 || r.H < 1 {
		return
	}
	for y := 0; y < r.H; y++ {
		idx := st.top + y
		line := copyLine{}
		if idx >= 0 && idx < len(st.lines) {
			line = st.lines[idx]
		}
		blitSnapshotLine(setCell, line, r.X, r.Y+y, r.W, func(col int) (int32, int32, uint8, bool) {
			if st.inSelection(idx, col) {
				return c.chrome.copySelFG, c.chrome.copySelBG, 0, true
			}
			if focused && idx == st.cursor.line && col == st.cursor.col {
				return c.chrome.copyCursorFG, c.chrome.copyCursorBG, protocol.StyleBold, true
			}
			return 0, 0, 0, false
		}, &c.chrome)
	}
	if !focused {
		style := c.chrome.modeStatus
		for i, ch := range []rune(copyModeBadge) {
			if i >= r.W {
				break
			}
			setCell(r.X+i, r.Y, copyCell{Ch: ch, FG: style.fg, BG: style.bg})
		}
	}
}

// drawCopyStatusBar paints the copy-mode status line over the session status
// bar for the focused pane's copy view. Covering the bar keeps the pane's last
// row for scrollback and makes the copy state obvious with a distinct style
// from the active theme.
func (c *compositor) drawCopyStatusBar(frame *protocol.Frame, setCell helpSetCell, s *session, st *copyModeState) {
	cols, rows := frame.Cols, frame.Rows
	if st == nil || cols < 1 || rows < 1 {
		return
	}
	style := c.chrome.modeStatus
	y := rows - 1
	for x := 0; x < cols; x++ {
		setCell(x, y, ' ', style.fg, style.bg, 0)
	}

	// Keep at least half the row for copy status and search input. Only
	// complete, visible tab labels get click targets.
	if len(s.windows.ordered) > 1 {
		limit := cols / 2
		width := 0
		for _, w := range s.windows.ordered {
			end := width + len(fmt.Sprintf("[%d]", w.number))
			if end > limit {
				break
			}
			frame.Tabs = append(frame.Tabs, protocol.Tab{
				Index: w.number, Name: w.name, Start: width, End: end,
				Active: w == s.activeWindow(), Zoomed: w.zoomed, Frozen: w.frozen,
			})
			width = end + 1
		}
		cols -= width
		for i := range frame.Tabs {
			tab := &frame.Tabs[i]
			tab.Start += cols
			tab.End += cols
			fg, bg := style.fg, style.bg
			if tab.Active {
				fg, bg = c.chrome.activeFG, c.chrome.activeBorder
			}
			putHelpText(setCell, tab.Start, y, tab.End-tab.Start, fmt.Sprintf("[%d]", tab.Index), fg, bg, protocol.StyleBold)
		}
	}

	var label string
	switch {
	case st.rect.W == 0:
		label = " [copy mode]  Ctrl-a o cycle panes  q quit"
	case st.searchActive:
		prefix := "/"
		if st.searchBack {
			prefix = "?"
		}
		label = fmt.Sprintf(" %s%s_   [Enter] find  [Esc] cancel", prefix, st.query)
	case st.selKind == selectionChar:
		label = fmt.Sprintf(" -- VISUAL --  line %d/%d  col %d", st.cursor.line+1, len(st.lines), st.cursor.col+1)
	case st.selKind == selectionLine:
		label = fmt.Sprintf(" -- VISUAL LINE --  line %d/%d", st.cursor.line+1, len(st.lines))
	case st.selKind == selectionRect:
		label = fmt.Sprintf(" -- VISUAL BLOCK --  line %d/%d  col %d", st.cursor.line+1, len(st.lines), st.cursor.col+1)
	default:
		label = fmt.Sprintf(" [copy mode]  line %d/%d  col %d", st.cursor.line+1, len(st.lines), st.cursor.col+1)
	}
	hint := "  q quit  y copy  v select  / search"
	if st.rect.W == 0 || len([]rune(label))+len([]rune(hint)) > cols {
		hint = ""
	}
	x := 0
	put := func(text string, fg int32) {
		for _, ch := range text {
			if x >= cols {
				return
			}
			setCell(x, y, ch, fg, style.bg, 0)
			x++
		}
	}
	put(label, style.accent)
	put(hint, style.fg)
}
