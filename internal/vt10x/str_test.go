package vt10x

import (
	"bytes"
	"strings"
	"testing"
)

func TestOSCColorRepliesUsePaletteAndOverrides(t *testing.T) {
	var replies bytes.Buffer
	term := New(WithWriter(&replies), WithColorQuery(func(color Color) (int32, bool) {
		switch color {
		case DefaultFG:
			return 0xcdd6f4, true
		case DefaultBG:
			return 0x1e1e2e, true
		case Blue:
			return 0x89b4fa, true
		default:
			return 0, false
		}
	}))
	input := "\x1b]10;?\a\x1b]11;?\x1b\\\x1b]4;4;?\a\x1b]4;999;?\a" +
		"\x1b]11;#000001\a\x1b]11;?\a\x1b]4;4;#123456\a\x1b]4;4;?\a" +
		"\x1b]104;4\a\x1b]4;4;?\a"
	if _, err := term.Write([]byte(input)); err != nil {
		t.Fatal(err)
	}
	want := "\x1b]10;rgb:cdcd/d6d6/f4f4\a\x1b]11;rgb:1e1e/1e1e/2e2e\a" +
		"\x1b]4;4;rgb:8989/b4b4/fafa\a\x1b]11;rgb:0000/0000/0101\a" +
		"\x1b]4;4;rgb:1212/3434/5656\a\x1b]4;4;rgb:8989/b4b4/fafa\a"
	if got := replies.String(); got != want {
		t.Fatalf("color replies = %q, want %q", got, want)
	}
	if bg, ok := term.Cell(0, 0).BG.RGB(); !ok || bg != 1 {
		t.Errorf("OSC background = %#06x, explicit RGB = %t", bg, ok)
	}

	replies.Reset()
	term = New(WithWriter(&replies))
	if _, err := term.Write([]byte("\x1b]10;?\a\x1b]11;?\a\x1b]4;4;?\a")); err != nil {
		t.Fatal(err)
	}
	if replies.Len() != 0 {
		t.Errorf("unknown colors produced replies %q", replies.String())
	}
}

func TestSTRParse(t *testing.T) {
	var str strEscape
	str.reset()
	str.buf = []rune("0;some text")
	str.parse()
	if str.arg(0, 17) != 0 || str.argString(1, "") != "some text" {
		t.Fatal("STR parse mismatch")
	}
}

func TestParseColor(t *testing.T) {
	type testCase struct {
		name    string
		input   string
		r, g, b int
	}

	for _, tc := range []testCase{
		{
			"rgb 4 bit zero",
			"rgb:0/0/0",
			0, 0, 0,
		},
		{
			"rgb 4 bit max",
			"rgb:f/f/f",
			255, 255, 255,
		},
		{
			"rgb 4 bit values",
			"rgb:1/2/3",
			17, 34, 51,
		},
		{
			"rgb 8 bit zero",
			"rgb:00/00/00",
			0, 0, 0,
		},
		{
			"rgb 8 bit max",
			"rgb:ff/ff/ff",
			255, 255, 255,
		},
		{
			"rgb 8 bit values",
			"rgb:11/22/33",
			17, 34, 51,
		},
		{
			"rgb 12 bit zero",
			"rgb:000/000/000",
			0, 0, 0,
		},
		{
			"rgb 12 bit max",
			"rgb:fff/fff/fff",
			255, 255, 255,
		},
		{
			"rgb 12 bit values",
			"rgb:111/222/333",
			17, 34, 51,
		},
		{
			"rgb 16 bit zero",
			"rgb:0000/0000/0000",
			0, 0, 0,
		},
		{
			"rgb 16 bit max",
			"rgb:ffff/ffff/ffff",
			255, 255, 255,
		},
		{
			"rgb 16 bit values",
			"rgb:1111/2222/3333",
			17, 34, 51,
		},
		{
			"rgb 16 bit values",
			"rgb:1111/2222/3333",
			17, 34, 51,
		},
		{
			"hash 4 bit zero",
			"#000",
			0, 0, 0,
		},
		{
			"hash 4 bit max",
			"#fff",
			240, 240, 240,
		},
		{
			"hash 4 bit values",
			"#123",
			16, 32, 48,
		},
		{
			"hash 8 bit zero",
			"#000000",
			0, 0, 0,
		},
		{
			"hash 8 bit max",
			"#ffffff",
			255, 255, 255,
		},
		{
			"hash 8 bit values",
			"#112233",
			17, 34, 51,
		},
		{
			"hash 12 bit zero",
			"#000000000",
			0, 0, 0,
		},
		{
			"hash 12 bit max",
			"#fffffffff",
			255, 255, 255,
		},
		{
			"hash 12 bit values",
			"#111222333",
			17, 34, 51,
		},
		{
			"hash 16 bit zero",
			"#000000000000",
			0, 0, 0,
		},
		{
			"hash 16 bit max",
			"#ffffffffffff",
			255, 255, 255,
		},
		{
			"hash 16 bit values",
			"#111122223333",
			17, 34, 51,
		},
		{
			"rgb upper case",
			"RGB:0/A/F",
			0, 170, 255,
		},
		{
			"hash upper case",
			"#FFF",
			240, 240, 240,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, g, b, err := parseColor(tc.input)
			if err != nil {
				t.Fatalf("failed to parse color: %s", err)
			}

			if r != tc.r || g != tc.g || b != tc.b {
				t.Fatalf("expected (%d, %d, %d), got (%d, %d, %d)", tc.r, tc.g, tc.b, r, g, b)
			}
		})
	}
}

func TestOSC8Hyperlinks(t *testing.T) {
	vt := New(WithSize(80, 4))

	// Basic ST-terminated hyperlink, SGR 0 inside link must not clear it, then close.
	_, _ = vt.Write([]byte("A\x1b]8;;https://example.com/a;b=1\x1b\\B\x1b[0mC\x1b]8;;\x1b\\D"))
	if got := vt.Cell(0, 0); got.Char != 'A' || got.URL != "" || got.URLID != "" {
		t.Fatalf("cell 0 = %+v, want plain 'A'", got)
	}
	for _, col := range []int{1, 2} {
		got := vt.Cell(col, 0)
		if got.URL != "https://example.com/a;b=1" || got.URLID != "" {
			t.Fatalf("cell %d = %+v, want URL https://example.com/a;b=1 with empty URLID", col, got)
		}
	}
	if got := vt.Cell(3, 0); got.Char != 'D' || got.URL != "" || got.URLID != "" {
		t.Fatalf("cell 3 = %+v, want plain 'D' after close", got)
	}

	// BEL-terminated hyperlink with params including id=.
	_, _ = vt.Write([]byte("\r\n\x1b]8;foo=1:id=lnk42:bar=2;https://example.org\aXY\x1b]8;;\aZ"))
	for _, col := range []int{0, 1} {
		got := vt.Cell(col, 1)
		if got.URL != "https://example.org" || got.URLID != "lnk42" {
			t.Fatalf("row 1 col %d = %+v, want URL https://example.org id=lnk42", col, got)
		}
	}
	if got := vt.Cell(2, 1); got.Char != 'Z' || got.URL != "" || got.URLID != "" {
		t.Fatalf("row 1 col 2 = %+v, want plain 'Z'", got)
	}

	// Long URL (> 256 bytes, within maxStrLen).
	longURL := "https://example.com/" + strings.Repeat("a", 500)
	_, _ = vt.Write([]byte("\r\n\x1b]8;;" + longURL + "\x1b\\L\x1b]8;;\x1b\\"))
	if got := vt.Cell(0, 2); got.Char != 'L' || got.URL != longURL {
		t.Fatalf("long URL cell = %+v (len %d), want len %d", got, len(got.URL), len(longURL))
	}

	// Oversized URL (> maxStrLen) is dropped rather than stored truncated.
	tooLong := "https://example.com/" + strings.Repeat("b", maxStrLen+100)
	_, _ = vt.Write([]byte("\r\n\x1b]8;;" + tooLong + "\x1b\\O\x1b]8;;\x1b\\"))
	if got := vt.Cell(0, 3); got.Char != 'O' || got.URL != "" {
		t.Fatalf("overflow URL cell = %+v, want empty URL", got)
	}

	// RIS resets active hyperlink; clear produces empty URL cells.
	_, _ = vt.Write([]byte("\x1b]8;;https://example.com\x1b\\\x1bcR"))
	if got := vt.Cell(0, 0); got.Char != 'R' || got.URL != "" {
		t.Fatalf("after RIS cell = %+v, want plain 'R'", got)
	}
}
