package vt10x

import (
	"fmt"
	"strings"
	"testing"
)

type memScrollback struct {
	rows  []HistoryRow
	limit int
}

func (m *memScrollback) AppendRow(row HistoryRow) {
	m.rows = append(m.rows, row)
	if m.limit > 0 && len(m.rows) > m.limit {
		m.rows = m.rows[len(m.rows)-m.limit:]
	}
}

func (m *memScrollback) Clear() {
	m.rows = nil
}

func (m *memScrollback) Snapshot() []HistoryRow {
	return append([]HistoryRow(nil), m.rows...)
}

func (m *memScrollback) Replace(rows []HistoryRow) {
	if m.limit > 0 && len(rows) > m.limit {
		rows = rows[len(rows)-m.limit:]
	}
	m.rows = append([]HistoryRow(nil), rows...)
}

func screenRows(term Terminal) []string {
	cols, rows := term.Size()
	out := make([]string, rows)
	for y := 0; y < rows; y++ {
		out[y] = strings.TrimRight(extractStr(term, 0, cols-1, y), " ")
	}
	return out
}

func assertValidGrid(t *testing.T, term Terminal) {
	t.Helper()
	cols, rows := term.Size()
	for y := 0; y < rows; y++ {
		for x := 0; x < cols; x++ {
			c := term.Cell(x, y)
			if c.Mode&AttrWide != 0 {
				if x+1 >= cols || term.Cell(x+1, y).Mode&AttrWideDummy == 0 {
					t.Fatalf("orphaned AttrWide at (%d,%d): %+v", x, y, c)
				}
			}
			if c.Mode&AttrWideDummy != 0 {
				if x == 0 || term.Cell(x-1, y).Mode&AttrWide == 0 {
					t.Fatalf("orphaned AttrWideDummy at (%d,%d): %+v", x, y, c)
				}
			}
		}
	}
}

func TestReflowHorizontalShrinkAndGrowRoundTrip(t *testing.T) {
	sb := &memScrollback{limit: 500}
	term := New(WithSize(40, 10), WithScrollback(sb))

	lines := []string{
		"$ ls",
		"Makefile   assets  cmd     dist  docs",
		"README.md  go.mod  go.sum  internal",
		"scripts",
		"$ ",
	}
	_, _ = term.Write([]byte(strings.Join(lines, "\r\n")))

	// Shrink narrow enough that lines wrap and spill into scrollback.
	term.Resize(10, 10)
	assertValidGrid(t, term)
	if len(sb.rows) == 0 {
		t.Fatalf("expected overflow into scrollback when shrinking to 10 cols, got 0 history rows")
	}

	// Enlarge back to original 40x10: every line and cursor must return intact.
	term.Resize(40, 10)
	assertValidGrid(t, term)
	got := screenRows(term)
	want := []string{
		"$ ls",
		"Makefile   assets  cmd     dist  docs",
		"README.md  go.mod  go.sum  internal",
		"scripts",
		"$",
	}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("row %d = %q, want %q (all=%q)", i, got[i], w, got)
		}
	}
	if cur := term.Cursor(); cur.X != 2 || cur.Y != 4 {
		t.Errorf("cursor after round trip = (%d,%d), want (2,4)", cur.X, cur.Y)
	}
	if len(sb.rows) != 0 {
		t.Errorf("expected scrollback drained back onto screen, got %d rows", len(sb.rows))
	}
}

func TestReflowStraddlingScrollbackBoundaryRejoinsLogicalLine(t *testing.T) {
	sb := &memScrollback{limit: 500}
	term := New(WithSize(30, 3), WithScrollback(sb))

	line1 := "0123456789abcdefghij0123456789"
	line2 := "short"
	_, _ = term.Write([]byte(line1 + "\r\n" + line2))

	// At width 10, line1 wraps into 3 rows and line2 is 1 row (4 rows total > 3):
	// the first wrapped chunk of line1 spills into scrollback while chunks 2 & 3 stay on screen.
	term.Resize(10, 3)
	if len(sb.rows) != 1 || !sb.rows[0].Wrapped {
		t.Fatalf("scrollback after shrink = %+v, want 1 wrapped row", sb.rows)
	}

	// Widening back to 30 must rejoin line1 across the scrollback/screen boundary.
	term.Resize(30, 3)
	got := screenRows(term)
	if got[0] != line1 || got[1] != line2 {
		t.Fatalf("rows after widen = %q, want [%q, %q]", got, line1, line2)
	}
	if len(sb.rows) != 0 {
		t.Fatalf("scrollback after widen = %d rows, want 0", len(sb.rows))
	}
}

func TestReflowWideCharactersNoSpuriousSpaces(t *testing.T) {
	sb := &memScrollback{limit: 500}
	term := New(WithSize(10, 4), WithScrollback(sb))

	_, _ = term.Write([]byte("中文測試字"))

	// Odd width 5 forces a padding cell at column 4 when '測' wraps.
	term.Resize(5, 4)
	assertValidGrid(t, term)
	if got := screenRows(term); got[0] != "中文" || got[1] != "測試" || got[2] != "字" {
		t.Fatalf("rows at width 5 = %q, want [中文 測試 字]", got)
	}

	// Growing back to 10 must drop the synthetic padding cell and restore "中文測試字".
	term.Resize(10, 4)
	assertValidGrid(t, term)
	if got := screenRows(term); got[0] != "中文測試字" {
		t.Fatalf("row 0 after widen = %q, want 中文測試字", got[0])
	}
	if cur := term.Cursor(); cur.X != 9 || cur.Y != 0 {
		t.Fatalf("cursor = (%d,%d), want (9,0)", cur.X, cur.Y)
	}

	// Shrinking to width 1 must never leave orphaned AttrWide cells.
	term.Resize(1, 4)
	assertValidGrid(t, term)
}

func TestReflowPreservesCursorWrapNext(t *testing.T) {
	term := New(WithSize(10, 3))
	_, _ = term.Write([]byte("0123456789"))
	// Cursor is in pending-wrap state after filling column 9.
	term.Resize(20, 3)
	_, _ = term.Write([]byte("X"))
	if got := screenRows(term)[0]; got != "0123456789X" {
		t.Fatalf("row 0 after grow and write = %q, want 0123456789X", got)
	}
}

func TestReflowAfterClearDoesNotPullOldScrollback(t *testing.T) {
	sb := &memScrollback{limit: 500}
	term := New(WithSize(20, 4), WithScrollback(sb))

	for i := 1; i <= 8; i++ {
		_, _ = term.Write([]byte(fmt.Sprintf("old-%02d\r\n", i)))
	}
	// Clear screen and write two short lines (leaving empty rows below).
	_, _ = term.Write([]byte("\x1b[2J\x1b[Hfresh-1\r\nfresh-2"))
	histBefore := len(sb.rows)

	term.Resize(12, 4)
	term.Resize(20, 4)
	got := screenRows(term)
	if got[0] != "fresh-1" || got[1] != "fresh-2" || got[2] != "" || got[3] != "" {
		t.Fatalf("rows after clear+resize = %q, want [fresh-1 fresh-2 \"\" \"\"]", got)
	}
	if len(sb.rows) != histBefore {
		t.Fatalf("scrollback changed from %d to %d", histBefore, len(sb.rows))
	}
}

func TestReflowPreservesStylesHyperlinksAndTabStops(t *testing.T) {
	sb := &memScrollback{limit: 500}
	term := New(WithSize(30, 4), WithScrollback(sb))

	_, _ = term.Write([]byte("\x1b[1;31m\x1b]8;id=l1;https://example.com\x1b\\hello world link\x1b]8;;\x1b\\\x1b[0m"))
	term.Resize(8, 4)
	term.Resize(30, 4)

	if got := screenRows(term)[0]; got != "hello world link" {
		t.Fatalf("row 0 = %q, want hello world link", got)
	}
	cell := term.Cell(12, 0) // 'l' in "link"
	if cell.Char != 'l' || cell.FG != LightRed || cell.Mode&AttrBold == 0 || cell.URL != "https://example.com" || cell.URLID != "l1" {
		t.Fatalf("cell(12,0) = %+v, want bold bright-red 'l' with OSC 8 link", cell)
	}

	// Verify tab stops were restored past column 8 after growing from 8 to 30.
	_, _ = term.Write([]byte("\r\nA\tB\tC"))
	if got := screenRows(term)[1]; got != "A       B       C" {
		t.Fatalf("tabbed row after widen = %q, want %q", got, "A       B       C")
	}
}
