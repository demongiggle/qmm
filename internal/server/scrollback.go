package server

import (
	"strings"

	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/vt10x"
)

// scrollbackLimit is the number of scrolled-off lines kept per pane. Lines
// with hard endings are trimmed of trailing blank cells, so the
// memory cost is proportional to the text actually on screen.
const scrollbackLimit = 2000

// copyCell is one character in the copy-mode buffer. It deliberately mirrors
// protocol.Cell's visual fields without the screen coordinates.
type copyCell struct {
	Ch    rune
	FG    int32
	BG    int32
	Style uint8
	URL   string
	URLID string
}

type copyLine struct {
	cells   []copyCell
	wrapped bool // continues onto the next row
}

func blankCopyCell() copyCell {
	return copyCell{Ch: ' ', FG: protocol.ColorDefault, BG: protocol.ColorDefault}
}

func blankCopyLine(cols int) copyLine {
	if cols < 1 {
		cols = 1
	}
	cells := make([]copyCell, cols)
	for i := range cells {
		cells[i] = blankCopyCell()
	}
	return copyLine{cells: cells}
}

// text returns the line's copyable text: placeholder cells for wide runes are
// skipped and trailing whitespace is removed, like tmux's copy-selection.
func (l copyLine) text() string {
	var sb strings.Builder
	writeCopyCells(&sb, l.cells, true)
	return sb.String()
}

func writeCopyCells(sb *strings.Builder, cells []copyCell, trimEnd bool) {
	if trimEnd {
		for len(cells) > 0 {
			ch := cells[len(cells)-1].Ch
			if ch != ' ' && ch != 0 {
				break
			}
			cells = cells[:len(cells)-1]
		}
	}
	for _, c := range cells {
		if c.Ch != 0 {
			sb.WriteRune(c.Ch)
		}
	}
}

// colForRune maps a rune index in text() back to the buffer column that rune
// occupies. Placeholder cells widen lines past their copyable runes, so a
// rune offset (as returned by a search in the copy text) must be converted
// into a terminal column to position the cursor. Values past the last rune
// map to len(cells); callers clamp.
func (l copyLine) colForRune(n int) int {
	if n < 0 {
		return 0
	}
	count := 0
	for i, c := range l.cells {
		if c.Ch == 0 {
			continue
		}
		if count == n {
			return i
		}
		count++
	}
	return len(l.cells)
}

// trimmedCopyLine removes trailing blank cells but keeps at least one cell so
// the line still has a defined width.
func trimmedCopyLine(l copyLine) copyLine {
	if l.wrapped {
		return l
	}
	width := len(l.cells)
	for width > 1 {
		c := l.cells[width-1]
		if c != blankCopyCell() {
			break
		}
		width--
	}
	if width == len(l.cells) {
		return l
	}
	return copyLine{cells: append([]copyCell(nil), l.cells[:width]...)}
}

// scrollback is a bounded ring of immutable rows. The pane VT lock protects
// appends, clears, reflow replacements, and snapshots together with the live screen.
type scrollback struct {
	lines  []vt10x.HistoryRow
	oldest int
}

func (r *scrollback) AppendRow(row vt10x.HistoryRow) {
	if len(r.lines) < scrollbackLimit {
		r.lines = append(r.lines, row)
		return
	}
	r.lines[r.oldest] = row
	r.oldest = (r.oldest + 1) % scrollbackLimit
}

func (r *scrollback) Clear() {
	r.lines = nil
	r.oldest = 0
}

// Snapshot returns the stored history rows in chronological order (oldest first).
func (r *scrollback) Snapshot() []vt10x.HistoryRow {
	if len(r.lines) == 0 {
		return nil
	}
	out := make([]vt10x.HistoryRow, 0, len(r.lines))
	out = append(out, r.lines[r.oldest:]...)
	return append(out, r.lines[:r.oldest]...)
}

// Replace installs rows as the ring's full contents, keeping the newest
// scrollbackLimit entries if rows exceeds the cap.
func (r *scrollback) Replace(rows []vt10x.HistoryRow) {
	if len(rows) == 0 {
		r.Clear()
		return
	}
	if len(rows) > scrollbackLimit {
		rows = rows[len(rows)-scrollbackLimit:]
	}
	r.lines = append([]vt10x.HistoryRow(nil), rows...)
	r.oldest = 0
}

// History returns immutable copyLines in chronological order. Their cells remain
// valid after the VT evicts rows, reflows, or clears history.
func (r *scrollback) History() []copyLine {
	rows := r.Snapshot()
	lines := make([]copyLine, len(rows))
	for i, row := range rows {
		lines[i] = copyLineFromGlyphs(row)
	}
	return lines
}

func copyLineFromGlyphs(row vt10x.HistoryRow) copyLine {
	if len(row.Cells) == 0 {
		return blankCopyLine(1)
	}
	cells := make([]copyCell, len(row.Cells))
	for x, g := range row.Cells {
		cell := copyCell{
			Ch:    g.Char,
			FG:    vtColor(g.FG),
			BG:    vtColor(g.BG),
			Style: vtStyle(g.Mode),
			URL:   g.URL,
			URLID: g.URLID,
		}
		switch {
		case g.Mode&vt10x.AttrWideDummy != 0:
			cell.Ch = 0
		case g.Mode&vt10x.AttrWide != 0 && x+1 >= len(row.Cells):
			cell.Ch = ' '
		case cell.Ch == 0:
			cell.Ch = ' '
		}
		cells[x] = cell
	}
	return copyLine{cells: cells, wrapped: row.Wrapped}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
