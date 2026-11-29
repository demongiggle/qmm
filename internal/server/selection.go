package server

import "strings"

// Keyboard copy mode and mouse drags both select terminal columns in a frozen pane snapshot.
type selectionKind uint8

const (
	selectionNone selectionKind = iota
	selectionChar
	selectionLine
	selectionRect
)

type copyPoint struct {
	line int
	col  int
}

// lineLenAt returns the cell count of a snapshot line, treating empty or
// out-of-range lines as a single blank cell.
func lineLenAt(lines []copyLine, line int) int {
	if line < 0 || line >= len(lines) {
		return 1
	}
	if n := len(lines[line].cells); n > 0 {
		return n
	}
	return 1
}

// orderedPoints returns the two selection endpoints in reading order.
func orderedPoints(a, b copyPoint) (copyPoint, copyPoint) {
	if b.line < a.line || (b.line == a.line && b.col < a.col) {
		return b, a
	}
	return a, b
}

// pointSelected reports whether (line, col) falls inside the selection that
// spans anchor..cursor. It is shared by copy mode and mouse selections.
func pointSelected(kind selectionKind, anchor, cursor copyPoint, line, col int) bool {
	if kind == selectionNone {
		return false
	}
	a, b := orderedPoints(anchor, cursor)
	if line < a.line || line > b.line {
		return false
	}
	switch kind {
	case selectionLine:
		return true
	case selectionRect:
		c0, c1 := anchor.col, cursor.col
		if c1 < c0 {
			c0, c1 = c1, c0
		}
		return col >= c0 && col <= c1
	default:
		if a.line == b.line {
			return col >= a.col && col <= b.col
		}
		if line == a.line {
			return col >= a.col
		}
		if line == b.line {
			return col <= b.col
		}
		return true
	}
}

// selectionText extracts the text covered by the selection. Line-wise and
// rectangle selections extend to line ends and column bounds respectively.
func selectionText(lines []copyLine, kind selectionKind, anchor, cursor copyPoint) string {
	if len(lines) == 0 || kind == selectionNone {
		return ""
	}
	a, b := orderedPoints(anchor, cursor)
	a.line = clampInt(a.line, 0, len(lines)-1)
	b.line = clampInt(b.line, 0, len(lines)-1)
	if kind == selectionLine {
		parts := make([]string, 0, b.line-a.line+1)
		for line := a.line; line <= b.line; line++ {
			parts = append(parts, lines[line].text())
		}
		return strings.Join(parts, "\n")
	}
	var parts []string
	for line := a.line; line <= b.line; line++ {
		cells := lines[line].cells
		lo, hi := 0, len(cells)-1
		switch kind {
		case selectionChar:
			if line == a.line {
				lo = a.col
			}
			if line == b.line {
				hi = b.col
			}
		case selectionRect:
			c0, c1 := anchor.col, cursor.col
			if c1 < c0 {
				c0, c1 = c1, c0
			}
			lo, hi = c0, c1
		}
		lo = clampInt(lo, 0, len(cells))
		hi = clampInt(hi, lo-1, len(cells)-1)
		if hi < lo {
			parts = append(parts, "")
			continue
		}
		parts = append(parts, copyLine{cells: cells[lo : hi+1]}.text())
	}
	return strings.Join(parts, "\n")
}
