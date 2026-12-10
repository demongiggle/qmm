package vt10x

import (
	"bufio"
	"bytes"
	"io"
	"strings"
	"testing"
)

func extractStr(term Terminal, x0, x1, row int) string {
	var s []rune
	for i := x0; i <= x1; i++ {
		attr := term.Cell(i, row)
		if attr.Mode&AttrWideDummy != 0 {
			continue
		}
		s = append(s, attr.Char)
	}
	return string(s)
}

func TestPlainChars(t *testing.T) {
	term := New()
	expected := "Hello world!"
	_, err := term.Write([]byte(expected))
	if err != nil && err != io.EOF {
		t.Fatal(err)
	}
	actual := extractStr(term, 0, len(expected)-1, 0)
	if expected != actual {
		t.Fatal(actual)
	}
}

func TestParseRetainsUTF8AcrossReadBoundaries(t *testing.T) {
	term := New(WithSize(10, 2))
	// MultiReader supplies each part in a separate read.
	input := bufio.NewReader(io.MultiReader(
		strings.NewReader("A\xe7"),
		strings.NewReader("\x95"),
		strings.NewReader("\x8cZ"),
	))
	for {
		err := term.Parse(input)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := extractStr(term, 0, 3, 0); got != "A界Z" {
		t.Fatalf("screen text = %q, want A界Z", got)
	}
	if cell := term.Cell(1, 0); cell.Char != '界' || cell.Mode&AttrWide == 0 {
		t.Fatalf("cell(1,0) = %+v, want wide '界'", cell)
	}
	if cell := term.Cell(2, 0); cell.Char != 0 || cell.Mode&AttrWideDummy == 0 {
		t.Fatalf("cell(2,0) = %+v, want wide dummy", cell)
	}
	if cell := term.Cell(3, 0); cell.Char != 'Z' || cell.Mode&(AttrWide|AttrWideDummy) != 0 {
		t.Fatalf("cell(3,0) = %+v, want 'Z'", cell)
	}
	if cur := term.Cursor(); cur.X != 4 || cur.Y != 0 {
		t.Fatalf("cursor = (%d,%d), want (4,0)", cur.X, cur.Y)
	}
}

func TestNewline(t *testing.T) {
	term := New()
	expected := "Hello world!\n...and more."
	_, err := term.Write([]byte("\033[20h")) // set CRLF mode
	if err != nil && err != io.EOF {
		t.Fatal(err)
	}
	_, err = term.Write([]byte(expected))
	if err != nil && err != io.EOF {
		t.Fatal(err)
	}

	split := strings.Split(expected, "\n")
	actual := extractStr(term, 0, len(split[0])-1, 0)
	actual += "\n"
	actual += extractStr(term, 0, len(split[1])-1, 1)
	if expected != actual {
		t.Fatal(actual)
	}

	// A newline with a color set should not make the next line that color,
	// which used to happen if it caused a scroll event.
	st := (term.(*terminal))
	st.moveTo(0, st.rows-1)
	_, err = term.Write([]byte("\033[1;37m\n$ \033[m"))
	if err != nil && err != io.EOF {
		t.Fatal(err)
	}
	cur := term.Cursor()
	attr := term.Cell(cur.X, cur.Y)
	if attr.FG != DefaultFG {
		t.Fatal(st.cur.X, st.cur.Y, attr.FG, attr.BG)
	}
}

func TestEraseAboveSecondLineClearsFirstLine(t *testing.T) {
	term := New(WithSize(5, 3))
	// Fill the screen with background 235 so the erase result is visible.
	seq := "\033[m\033[48;5;235m\033[2J" +
		"AAAA\r\nBBBB\r\nCCCC"
	if _, err := term.Write([]byte(seq)); err != nil {
		t.Fatal(err)
	}

	// Switch to background 17 and erase from the start of the screen through
	// the cursor, which sits on the second line. The first line must be erased
	// too, not only the current line's prefix.
	if _, err := term.Write([]byte("\033[48;5;17m\033[2;2H\033[1J")); err != nil {
		t.Fatal(err)
	}

	for x := 0; x < 5; x++ {
		cell := term.Cell(x, 0)
		if cell.Char != ' ' || cell.BG != Color(17) {
			t.Fatalf("cell(%d,0) = %+v, want blank with BG 17", x, cell)
		}
	}
	for x := 0; x < 2; x++ {
		cell := term.Cell(x, 1)
		if cell.Char != ' ' || cell.BG != Color(17) {
			t.Fatalf("cell(%d,1) = %+v, want erased prefix with BG 17", x, cell)
		}
	}
	// Cells after the cursor and rows below the cursor are untouched.
	if cell := term.Cell(2, 1); cell.Char != 'B' || cell.BG != Color(235) {
		t.Fatalf("cell(2,1) = %+v, want untouched B with BG 235", cell)
	}
	if cell := term.Cell(0, 2); cell.Char != 'C' || cell.BG != Color(235) {
		t.Fatalf("cell(0,2) = %+v, want untouched C with BG 235", cell)
	}
}

func TestNewlineScrollBCE(t *testing.T) {
	term := New(WithSize(20, 5))
	// Set 256-color background 235 and clear screen, then scroll down one line
	// inside a scrolling region via LF (matching vim's line-by-line scroll).
	seq := "\033[m\033[38;5;252m\033[48;5;235m\033[H\033[2J" +
		"\033[1;4r\033[4;1H\r\n\033[1;5r\033[4;1Habc"
	if _, err := term.Write([]byte(seq)); err != nil {
		t.Fatal(err)
	}
	for x := 0; x < 20; x++ {
		cell := term.Cell(x, 3)
		if cell.BG != Color(235) {
			t.Fatalf("cell(%d,3) BG = %d, want 235", x, cell.BG)
		}
		if cell.Mode != 0 {
			t.Fatalf("cell(%d,3) Mode = %d, want 0", x, cell.Mode)
		}
	}
}

func TestKittyKeyboardProtocolAndDeviceAttributes(t *testing.T) {
	var reply bytes.Buffer
	term := New(WithSize(20, 5), WithWriter(&reply))

	// Standard Kitty detection probe: CSI ? u followed by Primary DA1 (CSI c).
	if _, err := term.Write([]byte("\x1b[?u\x1b[c")); err != nil {
		t.Fatal(err)
	}
	if got, want := reply.String(), "\x1b[?0u\x1b[?1;2c"; got != want {
		t.Fatalf("probe reply = %q, want %q", got, want)
	}
	reply.Reset()

	// Secondary DA2 (CSI > c) reports an xterm-compatible version.
	if _, err := term.Write([]byte("\x1b[>c")); err != nil {
		t.Fatal(err)
	}
	if got, want := reply.String(), "\x1b[>0;276;0c"; got != want {
		t.Fatalf("DA2 reply = %q, want %q", got, want)
	}
	reply.Reset()

	// Move cursor away from saved position and verify Kitty sequences do not
	// trigger DECRC (restore cursor).
	if _, err := term.Write([]byte("\x1b[1;1H\x1b[s\x1b[3;6H\x1b[>1u\x1b[?u")); err != nil {
		t.Fatal(err)
	}
	cur := term.Cursor()
	if cur.X != 5 || cur.Y != 2 {
		t.Fatalf("cursor after Kitty sequences = (%d,%d), want (5,2)", cur.X, cur.Y)
	}
	if got := term.KittyKeyboardFlags(); got != 1 {
		t.Fatalf("KittyKeyboardFlags = %d, want 1", got)
	}
	if got, want := reply.String(), "\x1b[?1u"; got != want {
		t.Fatalf("query reply after push = %q, want %q", got, want)
	}
	reply.Reset()

	// Set/OR/unset via CSI = flags ; mode u.
	if _, err := term.Write([]byte("\x1b[=4;2u")); err != nil {
		t.Fatal(err)
	}
	if got := term.KittyKeyboardFlags(); got != 5 {
		t.Fatalf("flags after OR 4 = %d, want 5", got)
	}
	if _, err := term.Write([]byte("\x1b[=1;3u")); err != nil {
		t.Fatal(err)
	}
	if got := term.KittyKeyboardFlags(); got != 4 {
		t.Fatalf("flags after unset 1 = %d, want 4", got)
	}
	if _, err := term.Write([]byte("\x1b[=3u")); err != nil {
		t.Fatal(err)
	}
	if got := term.KittyKeyboardFlags(); got != 3 {
		t.Fatalf("flags after replace 3 = %d, want 3", got)
	}

	// Main and alternate screens maintain separate stacks.
	if _, err := term.Write([]byte("\x1b[?1049h\x1b[?u")); err != nil {
		t.Fatal(err)
	}
	if got, want := reply.String(), "\x1b[?0u"; got != want {
		t.Fatalf("alt screen initial flags reply = %q, want %q", got, want)
	}
	reply.Reset()
	if _, err := term.Write([]byte("\x1b[>9u")); err != nil {
		t.Fatal(err)
	}
	if got := term.KittyKeyboardFlags(); got != 9 {
		t.Fatalf("alt screen flags = %d, want 9", got)
	}
	if _, err := term.Write([]byte("\x1b[?1049l")); err != nil {
		t.Fatal(err)
	}
	if got := term.KittyKeyboardFlags(); got != 3 {
		t.Fatalf("main screen flags after leaving alt = %d, want 3", got)
	}

	// Pop restores empty stack (0), and plain CSI u still restores cursor.
	if _, err := term.Write([]byte("\x1b[1;1H\x1b[s\x1b[4;7H\x1b[<u\x1b[u")); err != nil {
		t.Fatal(err)
	}
	if got := term.KittyKeyboardFlags(); got != 0 {
		t.Fatalf("flags after pop = %d, want 0", got)
	}
	cur = term.Cursor()
	if cur.X != 0 || cur.Y != 0 {
		t.Fatalf("cursor after plain CSI u = (%d,%d), want (0,0)", cur.X, cur.Y)
	}
}

func TestModifyOtherKeysDoesNotClobberSGR(t *testing.T) {
	var reply bytes.Buffer
	term := New(WithSize(20, 5), WithWriter(&reply))

	// Set bold red, then enable modifyOtherKeys=2; SGR attributes must survive.
	if _, err := term.Write([]byte("\x1b[1;31m\x1b[>4;2mA\x1b[?4m")); err != nil {
		t.Fatal(err)
	}
	if got := term.ModifyOtherKeys(); got != 2 {
		t.Fatalf("ModifyOtherKeys = %d, want 2", got)
	}
	if got, want := reply.String(), "\x1b[>4;2m"; got != want {
		t.Fatalf("XTQMODKEYS reply = %q, want %q", got, want)
	}
	cell := term.Cell(0, 0)
	if cell.Char != 'A' || cell.Mode&AttrBold == 0 || cell.FG != 9 {
		t.Fatalf("cell after XTMODKEYS = %+v, want bold bright red 'A'", cell)
	}

	// Level 1, reset via CSI > 4 m, and reset via RIS.
	if _, err := term.Write([]byte("\x1b[>4;1m")); err != nil {
		t.Fatal(err)
	}
	if got := term.ModifyOtherKeys(); got != 1 {
		t.Fatalf("ModifyOtherKeys = %d, want 1", got)
	}
	if _, err := term.Write([]byte("\x1b[>4m")); err != nil {
		t.Fatal(err)
	}
	if got := term.ModifyOtherKeys(); got != 0 {
		t.Fatalf("ModifyOtherKeys after CSI > 4 m = %d, want 0", got)
	}
	if _, err := term.Write([]byte("\x1b[>4;2m\x1bc")); err != nil {
		t.Fatal(err)
	}
	if got := term.ModifyOtherKeys(); got != 0 {
		t.Fatalf("ModifyOtherKeys after RIS = %d, want 0", got)
	}
}

func TestWideCharCursorMovementAndEditing(t *testing.T) {
	var reply bytes.Buffer
	term := New(WithSize(20, 4), WithWriter(&reply))

	// Sequential Chinese characters occupy 2 columns each and advance cursor by 2.
	if _, err := term.Write([]byte("$ 中文測試\x1b[6n")); err != nil {
		t.Fatal(err)
	}
	if got := extractStr(term, 0, 9, 0); got != "$ 中文測試" {
		t.Fatalf("row 0 = %q, want %q", got, "$ 中文測試")
	}
	if cur := term.Cursor(); cur.X != 10 || cur.Y != 0 {
		t.Fatalf("cursor after '$ 中文測試' = (%d,%d), want (10,0)", cur.X, cur.Y)
	}
	if got, want := reply.String(), "\x1b[1;11R"; got != want {
		t.Fatalf("CPR reply = %q, want %q", got, want)
	}

	// Moving left by 2 columns (\b\b or CSI 2 D) steps one Chinese character at a time.
	for _, wantX := range []int{8, 6, 4, 2} {
		if _, err := term.Write([]byte("\b\b")); err != nil {
			t.Fatal(err)
		}
		if cur := term.Cursor(); cur.X != wantX {
			t.Fatalf("cursor after \\b\\b = %d, want %d", cur.X, wantX)
		}
	}
	// Moving right by 2 columns (CSI 2 C) steps forward one Chinese character at a time.
	if _, err := term.Write([]byte("\x1b[2C")); err != nil {
		t.Fatal(err)
	}
	if cur := term.Cursor(); cur.X != 4 {
		t.Fatalf("cursor after CSI 2 C = %d, want 4", cur.X)
	}

	// Insert a Chinese character in the middle using ICH (CSI 2 @): no stray space.
	if _, err := term.Write([]byte("\x1b[2@新")); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimRight(extractStr(term, 0, 19, 0), " "); got != "$ 中新文測試" {
		t.Fatalf("row after ICH insert = %q, want %q", got, "$ 中新文測試")
	}
	if cur := term.Cursor(); cur.X != 6 {
		t.Fatalf("cursor after ICH insert = %d, want 6", cur.X)
	}

	// Insert a Chinese character using IRM (CSI 4 h ... CSI 4 l): no stray space.
	if _, err := term.Write([]byte("\x1b[4h字\x1b[4l")); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimRight(extractStr(term, 0, 19, 0), " "); got != "$ 中新字文測試" {
		t.Fatalf("row after IRM insert = %q, want %q", got, "$ 中新字文測試")
	}
	if cur := term.Cursor(); cur.X != 8 {
		t.Fatalf("cursor after IRM insert = %d, want 8", cur.X)
	}

	// Delete a Chinese character using DCH (CSI 2 P).
	if _, err := term.Write([]byte("\x1b[2P")); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimRight(extractStr(term, 0, 19, 0), " "); got != "$ 中新字測試" {
		t.Fatalf("row after DCH 2 = %q, want %q", got, "$ 中新字測試")
	}

	// Positioning with CHA (CSI G) places the next Chinese char right after the previous one.
	if _, err := term.Write([]byte("\x1b[2;1H你\x1b[3G好")); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimRight(extractStr(term, 0, 19, 1), " "); got != "你好" {
		t.Fatalf("row 1 after CHA = %q, want %q", got, "你好")
	}
	if cur := term.Cursor(); cur.X != 4 || cur.Y != 1 {
		t.Fatalf("cursor after CHA = (%d,%d), want (4,1)", cur.X, cur.Y)
	}

	// Backspacing a Chinese character via \b\b  \b\b erases only that character.
	if _, err := term.Write([]byte("\b\b  \b\b")); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimRight(extractStr(term, 0, 19, 1), " "); got != "你" {
		t.Fatalf("row 1 after backspace = %q, want %q", got, "你")
	}
	if cur := term.Cursor(); cur.X != 2 || cur.Y != 1 {
		t.Fatalf("cursor after backspace = (%d,%d), want (2,1)", cur.X, cur.Y)
	}
}

func TestWideCharOverwriteAndEraseKeepGridValid(t *testing.T) {
	assertValidRow := func(term Terminal, cols, row int) {
		t.Helper()
		for x := 0; x < cols; x++ {
			c := term.Cell(x, row)
			if c.Mode&AttrWide != 0 {
				if x+1 >= cols || term.Cell(x+1, row).Mode&AttrWideDummy == 0 {
					t.Fatalf("orphaned AttrWide at (%d,%d): %+v", x, row, c)
				}
			}
			if c.Mode&AttrWideDummy != 0 {
				if x == 0 || term.Cell(x-1, row).Mode&AttrWide == 0 {
					t.Fatalf("orphaned AttrWideDummy at (%d,%d): %+v", x, row, c)
				}
			}
		}
	}

	term := New(WithSize(10, 2))
	// Overwrite left half of '中' with 'a'.
	_, _ = term.Write([]byte("中文\x1b[1Ga"))
	assertValidRow(term, 10, 0)
	if got := strings.TrimRight(extractStr(term, 0, 9, 0), " "); got != "a 文" {
		t.Fatalf("after left overwrite = %q, want %q", got, "a 文")
	}

	// Overwrite right half of '文' (col 3) with 'b'.
	_, _ = term.Write([]byte("\x1b[4Gb"))
	assertValidRow(term, 10, 0)
	if got := strings.TrimRight(extractStr(term, 0, 9, 0), " "); got != "a  b" {
		t.Fatalf("after right overwrite = %q, want %q", got, "a  b")
	}

	// Overwrite spanning two wide chars: '中文' at 0..3, write '新' at col 1..2.
	_, _ = term.Write([]byte("\x1b[2;1H中文\x1b[2;2H新"))
	assertValidRow(term, 10, 1)
	if got := strings.TrimRight(extractStr(term, 0, 9, 1), " "); got != " 新" {
		t.Fatalf("after straddling wide overwrite = %q, want %q", got, " 新")
	}

	// Erase to end of line starting on dummy half (col 2).
	_, _ = term.Write([]byte("\x1b[2;3H\x1b[K"))
	assertValidRow(term, 10, 1)
	if got := strings.TrimRight(extractStr(term, 0, 9, 1), " "); got != "" {
		t.Fatalf("after EL on dummy half = %q, want empty", got)
	}

	// Shrinking horizontally through a wide char leaves no orphaned AttrWide.
	_, _ = term.Write([]byte("\x1b[1;1H中文測試"))
	term.Resize(5, 2)
	assertValidRow(term, 5, 0)
	if got := strings.TrimRight(extractStr(term, 0, 4, 0), " "); got != "中文" {
		t.Fatalf("after shrink = %q, want %q", got, "中文")
	}
}

func TestWideCharWrapAndZeroWidthCombining(t *testing.T) {
	// Odd width (5): '中文' fills cols 0..3, '字' cannot fit in col 4 so it wraps.
	term := New(WithSize(5, 3))
	_, _ = term.Write([]byte("\x1b[48;5;235m中文字"))
	if got := strings.TrimRight(extractStr(term, 0, 4, 0), " "); got != "中文" {
		t.Fatalf("row 0 = %q, want 中文", got)
	}
	if cell := term.Cell(4, 0); cell.Char != ' ' || cell.BG != Color(235) {
		t.Fatalf("trailing pad cell(4,0) = %+v, want space with BG 235", cell)
	}
	if !term.RowWrapped(0) {
		t.Fatal("row 0 should be marked wrapped when wide char wraps from last column")
	}
	if got := strings.TrimRight(extractStr(term, 0, 4, 1), " "); got != "字" {
		t.Fatalf("row 1 = %q, want 字", got)
	}
	if cur := term.Cursor(); cur.X != 2 || cur.Y != 1 {
		t.Fatalf("cursor = (%d,%d), want (2,1)", cur.X, cur.Y)
	}

	// Even width (4): '中文' fills cols 0..3 exactly, next char wraps and sets RowWrapped.
	term2 := New(WithSize(4, 2))
	_, _ = term2.Write([]byte("中文A"))
	if !term2.RowWrapped(0) {
		t.Fatal("row 0 should be marked wrapped after exact wide-char fill")
	}
	if got := extractStr(term2, 0, 3, 0); got != "中文" {
		t.Fatalf("row 0 = %q, want 中文", got)
	}
	if got := term2.Cell(0, 1).Char; got != 'A' {
		t.Fatalf("cell(0,1) = %q, want A", got)
	}

	// Zero-width combining mark does not advance cursor column.
	term3 := New(WithSize(10, 2))
	_, _ = term3.Write([]byte("e\u0301x"))
	if cur := term3.Cursor(); cur.X != 2 {
		t.Fatalf("cursor after combining mark = %d, want 2", cur.X)
	}
	if got := extractStr(term3, 0, 1, 0); got != "ex" {
		t.Fatalf("row after combining mark = %q, want ex", got)
	}
}

func TestBracketedPasteMode(t *testing.T) {
	term := New(WithSize(10, 2))
	if term.Mode()&ModeBracketedPaste != 0 {
		t.Fatal("bracketed paste mode should be off initially")
	}
	_, _ = term.Write([]byte("\x1b[?2004h"))
	if term.Mode()&ModeBracketedPaste == 0 {
		t.Fatal("CSI ?2004h should enable ModeBracketedPaste")
	}
	_, _ = term.Write([]byte("\x1b[?2004l"))
	if term.Mode()&ModeBracketedPaste != 0 {
		t.Fatal("CSI ?2004l should disable ModeBracketedPaste")
	}
	_, _ = term.Write([]byte("\x1b[?2004h\x1bc"))
	if term.Mode()&ModeBracketedPaste != 0 {
		t.Fatal("RIS should clear ModeBracketedPaste")
	}
}
