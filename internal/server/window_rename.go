package server

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/demongiggle/qmm/internal/protocol"
)

const (
	maxWindowNameLen        = 64
	windowRenamePromptFull  = " (rename-window) "
	windowRenamePromptShort = " rename: "
)

// windowRenameState holds one client's active inline status-bar prompt for
// renaming a window (prefix+,). Editing is per-client; committing updates the
// shared window name and pins it against automatic process renaming.
type windowRenameState struct {
	windowID windowID
	input    []rune
	cursor   int // rune index in [0, len(input)]
}

// openWindowRename starts an inline status-bar rename prompt for the active
// window, prefilled with its current name (matching tmux's prefix+,).
func (s *Server) openWindowRename(c *clientConn) {
	if s.sess == nil || c == nil {
		return
	}
	w := s.activeWindow()
	if w == nil || w.frozen {
		return
	}
	c.prefixArmed = false
	c.prefixBuf = nil
	c.clearRepeat()
	c.openOverlay(overlayWindowRename)
	runes := []rune(w.name)
	if len(runes) > maxWindowNameLen {
		runes = runes[:maxWindowNameLen]
	}
	c.windowRename = &windowRenameState{
		windowID: w.id,
		input:    runes,
		cursor:   len(runes),
	}
	c.forceFull = true
	s.broadcast()
}

func (s *Server) closeWindowRename(c *clientConn) {
	if c == nil || c.windowRename == nil {
		return
	}
	c.closeOverlay(overlayWindowRename)
	c.prefixArmed = false
	c.prefixBuf = nil
	c.clearRepeat()
	c.forceFull = true
	s.broadcast()
}

// syncWindowRenames closes any rename prompt whose target window disappeared,
// was frozen, or is no longer the active window.
func (s *Server) syncWindowRenames() {
	if s.sess == nil {
		return
	}
	active := s.activeWindow()
	for c := range s.clients {
		st := c.windowRename
		if st == nil {
			continue
		}
		w := s.sess.windows.byID(st.windowID)
		if w == nil || w.frozen || w != active {
			c.closeOverlay(overlayWindowRename)
		}
	}
}

func (s *Server) commitWindowRename(c *clientConn) {
	st := c.windowRename
	if st == nil {
		return
	}
	targetID := st.windowID
	name := strings.TrimSpace(string(st.input))
	c.closeOverlay(overlayWindowRename)
	c.prefixArmed = false
	c.prefixBuf = nil
	c.clearRepeat()

	if s.sess != nil {
		if w := s.sess.windows.byID(targetID); w != nil && !w.frozen {
			if name == "" {
				w.pinnedName = false
				w.name = fmt.Sprintf("window %d", w.number)
				if s.sess.opts().autoNameWindows() {
					if p := s.sess.panes[w.activePane]; p != nil {
						if n, _ := fgInfo(p); n != "" {
							w.name = n
						}
					}
				}
			} else {
				w.name = name
				w.pinnedName = true
			}
			s.needFull = true
		}
	}
	c.forceFull = true
	s.broadcast()
}

// handleWindowRenameInput processes editing keys while the rename prompt is
// active. It supports readline/tmux-style line editing (Ctrl-u/k/w/a/e/b/f/d,
// arrows, Home, End, Backspace, Delete) and UTF-8 input.
func (s *Server) handleWindowRenameInput(c *clientConn, data []byte) {
	st := c.windowRename
	if st == nil {
		return
	}
	changed := false
	for i := 0; i < len(data); {
		b := data[i]
		switch b {
		case '\r', '\n':
			s.commitWindowRename(c)
			return
		case 0x03: // Ctrl-c
			s.closeWindowRename(c)
			return
		case 0x1b:
			if i+1 >= len(data) {
				s.closeWindowRename(c)
				return
			}
			consumed, acted := handleWindowRenameEscape(st, data[i:])
			if acted {
				changed = true
			}
			i += consumed
		case 0x7f, 0x08: // Backspace / Ctrl-h
			if st.cursor > 0 {
				st.input = slices.Delete(st.input, st.cursor-1, st.cursor)
				st.cursor--
				changed = true
			}
			i++
		case 0x01: // Ctrl-a: Home
			if st.cursor != 0 {
				st.cursor = 0
				changed = true
			}
			i++
		case 0x05: // Ctrl-e: End
			if st.cursor != len(st.input) {
				st.cursor = len(st.input)
				changed = true
			}
			i++
		case 0x02: // Ctrl-b: Left
			if st.cursor > 0 {
				st.cursor--
				changed = true
			}
			i++
		case 0x06: // Ctrl-f: Right
			if st.cursor < len(st.input) {
				st.cursor++
				changed = true
			}
			i++
		case 0x04: // Ctrl-d: Delete at cursor
			if st.cursor < len(st.input) {
				st.input = slices.Delete(st.input, st.cursor, st.cursor+1)
				changed = true
			}
			i++
		case 0x15: // Ctrl-u: Kill to start of line
			if st.cursor > 0 {
				st.input = append([]rune(nil), st.input[st.cursor:]...)
				st.cursor = 0
				changed = true
			}
			i++
		case 0x0b: // Ctrl-k: Kill to end of line
			if st.cursor < len(st.input) {
				st.input = st.input[:st.cursor]
				changed = true
			}
			i++
		case 0x17: // Ctrl-w: Delete previous word
			if deletePrevWord(st) {
				changed = true
			}
			i++
		default:
			r, size := utf8.DecodeRune(data[i:])
			if r == utf8.RuneError && size == 1 {
				i++
				continue
			}
			if unicode.IsPrint(r) && len(st.input) < maxWindowNameLen {
				st.input = slices.Insert(st.input, st.cursor, r)
				st.cursor++
				changed = true
			}
			i += size
		}
	}
	if changed {
		c.forceFull = true
		s.broadcast()
	}
}

// handleWindowRenamePaste inserts single-line pasted text into the rename
// prompt, stopping at the first line break and skipping non-printable runes.
func (s *Server) handleWindowRenamePaste(c *clientConn, data []byte) {
	st := c.windowRename
	if st == nil || len(data) == 0 {
		return
	}
	changed := false
	for len(data) > 0 && len(st.input) < maxWindowNameLen {
		r, size := utf8.DecodeRune(data)
		data = data[size:]
		if r == '\r' || r == '\n' {
			break
		}
		if r == utf8.RuneError && size == 1 {
			continue
		}
		if unicode.IsPrint(r) {
			st.input = slices.Insert(st.input, st.cursor, r)
			st.cursor++
			changed = true
		}
	}
	if changed {
		c.forceFull = true
		s.broadcast()
	}
}

// handleWindowRenameEscape consumes one escape sequence starting at data[0]
// (which is 0x1b) and applies supported cursor/delete operations to st.
func handleWindowRenameEscape(st *windowRenameState, data []byte) (consumed int, changed bool) {
	if len(data) < 2 {
		return len(data), false
	}
	switch data[1] {
	case '[':
		// CSI sequence: ESC [ <params/intermediates 0x20..0x3f>* <final 0x40..0x7e>
		end := 2
		for end < len(data) && data[end] >= 0x20 && data[end] <= 0x3f {
			end++
		}
		if end >= len(data) {
			return len(data), false
		}
		final := data[end]
		params := string(data[2:end])
		consumed = end + 1
		switch final {
		case 'D': // Left
			if st.cursor > 0 {
				st.cursor--
				return consumed, true
			}
		case 'C': // Right
			if st.cursor < len(st.input) {
				st.cursor++
				return consumed, true
			}
		case 'H': // Home
			if st.cursor != 0 {
				st.cursor = 0
				return consumed, true
			}
		case 'F': // End
			if st.cursor != len(st.input) {
				st.cursor = len(st.input)
				return consumed, true
			}
		case '~':
			switch params {
			case "1", "7": // Home
				if st.cursor != 0 {
					st.cursor = 0
					return consumed, true
				}
			case "4", "8": // End
				if st.cursor != len(st.input) {
					st.cursor = len(st.input)
					return consumed, true
				}
			case "3": // Delete
				if st.cursor < len(st.input) {
					st.input = slices.Delete(st.input, st.cursor, st.cursor+1)
					return consumed, true
				}
			}
		}
		return consumed, false
	case 'O':
		// SS3 sequence: ESC O <final>
		if len(data) < 3 {
			return len(data), false
		}
		switch data[2] {
		case 'D':
			if st.cursor > 0 {
				st.cursor--
				return 3, true
			}
		case 'C':
			if st.cursor < len(st.input) {
				st.cursor++
				return 3, true
			}
		case 'H':
			if st.cursor != 0 {
				st.cursor = 0
				return 3, true
			}
		case 'F':
			if st.cursor != len(st.input) {
				st.cursor = len(st.input)
				return 3, true
			}
		}
		return 3, false
	case 0x7f, 0x08: // Alt+Backspace
		return 2, deletePrevWord(st)
	default:
		_, size := utf8.DecodeRune(data[1:])
		return 1 + size, false
	}
}

func deletePrevWord(st *windowRenameState) bool {
	if st.cursor == 0 {
		return false
	}
	end := st.cursor
	i := end
	for i > 0 && unicode.IsSpace(st.input[i-1]) {
		i--
	}
	for i > 0 && !unicode.IsSpace(st.input[i-1]) {
		i--
	}
	if i == end {
		return false
	}
	st.input = slices.Delete(st.input, i, end)
	st.cursor = i
	return true
}

// drawWindowRenameBar replaces the bottom status bar row with an inline
// tmux-style rename prompt and positions the terminal cursor at the edit caret.
func (c *compositor) drawWindowRenameBar(frame *protocol.Frame, setCell helpSetCell, cols, rows int) {
	st := c.windowRename
	if st == nil || cols < 1 || rows < 1 {
		return
	}
	frame.Tabs = nil
	frame.HasNewWindowButton = false
	frame.NewWindowStart, frame.NewWindowEnd = 0, 0
	frame.HasSplitPaneButton = false
	frame.SplitPaneStart, frame.SplitPaneEnd = 0, 0

	y := rows - 1
	bar := c.chrome.modeStatus
	for x := 0; x < cols; x++ {
		setCell(x, y, ' ', bar.fg, bar.bg, 0)
	}

	prompt := windowRenamePromptFull
	if cols < 28 {
		prompt = windowRenamePromptShort
	}
	x := putHelpText(setCell, 0, y, cols, prompt, bar.accent, bar.bg, protocol.StyleBold)

	// Right-aligned hint when it fits without crowding the input field.
	hint := " Enter save · Esc cancel "
	if len(st.input) == 0 {
		hint = " Enter auto-name · Esc cancel "
	}
	hintWidth := len([]rune(hint))
	inputWidth := 0
	for _, r := range st.input {
		inputWidth += helpRuneWidth(r)
	}
	fieldEnd := cols
	if cols-x >= hintWidth+max(12, inputWidth+2) {
		fieldEnd = cols - hintWidth
		putHelpText(setCell, fieldEnd, y, hintWidth, hint, bar.fg, bar.bg, 0)
	}

	fieldWidth := fieldEnd - x
	if fieldWidth <= 0 {
		frame.CursorVisible = false
		return
	}

	// Compute horizontal scroll offset (in runes) so the caret stays visible.
	start := windowRenameScrollStart(st.input, st.cursor, fieldWidth)
	pos := 0
	cursorX := x
	for i := start; i < len(st.input); i++ {
		r := st.input[i]
		rw := helpRuneWidth(r)
		if i == st.cursor {
			cursorX = x + pos
		}
		if pos+rw > fieldWidth {
			break
		}
		setCell(x+pos, y, r, bar.fg, bar.bg, 0)
		if rw == 2 && pos+1 < fieldWidth {
			setCell(x+pos+1, y, ' ', bar.fg, bar.bg, 0)
		}
		pos += rw
	}
	if st.cursor >= len(st.input) {
		cursorX = min(x+pos, cols-1)
	}
	frame.CursorX = clampInt(cursorX, 0, cols-1)
	frame.CursorY = y
	frame.CursorVisible = true
}

func windowRenameScrollStart(input []rune, cursor, fieldWidth int) int {
	if fieldWidth <= 1 {
		return min(cursor, len(input))
	}
	// Reserve 1 cell for the caret when it sits at the end (or on a rune).
	caretCellWidth := 1
	if cursor < len(input) {
		caretCellWidth = helpRuneWidth(input[cursor])
	}
	limit := max(0, fieldWidth-caretCellWidth)
	width := 0
	start := cursor
	for start > 0 {
		rw := helpRuneWidth(input[start-1])
		if width+rw > limit {
			break
		}
		width += rw
		start--
	}
	return start
}
