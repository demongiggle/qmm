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
	if got := extractStr(term, 0, 2, 0); got != "A界Z" {
		t.Fatalf("screen text = %q, want A界Z", got)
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
