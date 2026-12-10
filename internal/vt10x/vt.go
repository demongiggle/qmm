package vt10x

import (
	"bufio"
	"fmt"
	"io"
	"io/ioutil"
)

// Terminal represents the virtual terminal emulator.
type Terminal interface {
	// View displays the virtual terminal.
	View

	// Write parses input and writes terminal changes to state.
	io.Writer

	// Parse blocks on read on pty or io.Reader, then parses sequences until
	// buffer empties. State is locked as soon as first rune is read, and unlocked
	// when buffer is empty.
	Parse(bf *bufio.Reader) error
}

// CellGrid gives read access to the current screen.
type CellGrid interface {
	// Size returns the size of the virtual terminal.
	Size() (cols, rows int)

	// Cell returns the glyph containing the character code, foreground color, and
	// background color at position (x, y) relative to the top left of the terminal.
	Cell(x, y int) Glyph

	// RowWrapped reports whether output continued past the right margin onto the next row.
	RowWrapped(y int) bool
}

// HistoryRow is one row stored in scrollback, containing raw terminal glyphs
// and whether the row soft-wrapped onto the following row.
type HistoryRow struct {
	Cells   []Glyph
	Wrapped bool
}

// Scrollback stores history rows scrolled off the top of the main screen.
// All methods are called while the VT lock is held.
type Scrollback interface {
	AppendRow(row HistoryRow)
	Clear()
	Snapshot() []HistoryRow
	Replace(rows []HistoryRow)
}

// View represents the view of the virtual terminal emulator.
type View interface {
	CellGrid
	// String dumps the virtual terminal contents.
	fmt.Stringer

	// Resize changes the size of the virtual terminal.
	Resize(cols, rows int)

	// Mode returns the current terminal mode.//
	Mode() ModeFlag

	// KittyKeyboardFlags returns the active screen's Kitty keyboard protocol flags.
	KittyKeyboardFlags() int

	// ModifyOtherKeys returns the active xterm modifyOtherKeys level (0, 1, or 2).
	ModifyOtherKeys() int

	// Title represents the title of the console window.
	Title() string

	// Cursor returns the current position of the cursor.
	Cursor() Cursor

	// CursorVisible returns the visible state of the cursor.
	CursorVisible() bool

	// Lock locks the state object's mutex.
	Lock()

	// Unlock resets change flags and unlocks the state object's mutex.
	Unlock()
}

type TerminalOption func(*TerminalInfo)

type TerminalInfo struct {
	history    Scrollback
	w          io.Writer
	colorQuery func(Color) (int32, bool)
	cols, rows int
}

func WithScrollback(history Scrollback) TerminalOption {
	return func(info *TerminalInfo) { info.history = history }
}

func WithWriter(w io.Writer) TerminalOption {
	return func(info *TerminalInfo) {
		info.w = w
	}
}

// WithColorQuery supplies packed RGB values for palette and default color queries.
// It is called with a palette index, DefaultFG, or DefaultBG under the VT lock.
func WithColorQuery(query func(Color) (int32, bool)) TerminalOption {
	return func(info *TerminalInfo) { info.colorQuery = query }
}

func WithSize(cols, rows int) TerminalOption {
	return func(info *TerminalInfo) {
		info.cols = cols
		info.rows = rows
	}
}

// New returns a new virtual terminal emulator.
func New(opts ...TerminalOption) Terminal {
	info := TerminalInfo{
		w:    ioutil.Discard,
		cols: 80,
		rows: 24,
	}
	for _, opt := range opts {
		opt(&info)
	}
	return newTerminal(info)
}
