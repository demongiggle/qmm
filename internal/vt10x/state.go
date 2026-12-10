package vt10x

import (
	"io"
	"log"
	"sync"
)

const (
	tabspaces = 8
)

// Visual attributes exposed through Glyph.Mode.
const (
	AttrReverse = 1 << iota
	AttrUnderline
	AttrBold
	attrGfx
	AttrItalic
	AttrBlink
	attrWrap
	AttrWide
	AttrWideDummy
	attrWrapPad
)

const (
	cursorDefault = 1 << iota
	cursorWrapNext
	cursorOrigin
)

// ModeFlag represents various terminal mode states.
type ModeFlag uint32

// Terminal modes
const (
	ModeWrap ModeFlag = 1 << iota
	ModeInsert
	ModeAppKeypad
	ModeAltScreen
	ModeCRLF
	ModeMouseButton
	ModeMouseMotion
	ModeReverse
	ModeKeyboardLock
	ModeHide
	ModeEcho
	ModeAppCursor
	ModeMouseSgr
	Mode8bit
	ModeBlink
	ModeFBlink
	ModeFocus
	ModeMouseX10
	ModeMouseMany
	ModeBracketedPaste
	ModeMouseMask = ModeMouseButton | ModeMouseMotion | ModeMouseX10 | ModeMouseMany
)

// ChangeFlag represents possible state changes of the terminal.
type ChangeFlag uint32

// Terminal changes to occur in VT.ReadState
const (
	ChangedScreen ChangeFlag = 1 << iota
	ChangedTitle
)

type Glyph struct {
	Char   rune
	Mode   int16
	FG, BG Color
	URL    string
	URLID  string
}

type line []Glyph

type Cursor struct {
	Attr  Glyph
	X, Y  int
	State uint8
}

type parseState func(c rune)

// State represents the terminal emulation state. Use Lock/Unlock
// methods to synchronize data access with VT.
type State struct {
	DebugLogger *log.Logger

	history         Scrollback
	w               io.Writer
	mu              sync.Mutex
	changed         ChangeFlag
	cols, rows      int
	lines           []line
	altLines        []line
	dirty           []bool // line dirtiness
	anydirty        bool
	cur, curSaved   Cursor
	top, bottom     int // scroll limits
	mode            ModeFlag
	state           parseState
	str             strEscape
	csi             csiEscape
	numlock         bool
	tabs            []bool
	title           string
	colorOverride   map[Color]Color
	colorQuery      func(Color) (int32, bool)
	kittyStack      []int
	altKittyStack   []int
	modifyOtherKeys int
}

func newState(info TerminalInfo) *State {
	return &State{
		w:             info.w,
		history:       info.history,
		colorOverride: make(map[Color]Color),
		colorQuery:    info.colorQuery,
	}
}

func (t *State) logf(format string, args ...interface{}) {
	if t.DebugLogger != nil {
		t.DebugLogger.Printf(format, args...)
	}
}

func (t *State) logln(s string) {
	if t.DebugLogger != nil {
		t.DebugLogger.Println(s)
	}
}

func (t *State) lock() {
	t.mu.Lock()
}

func (t *State) unlock() {
	t.mu.Unlock()
}

// Lock locks the state object's mutex.
func (t *State) Lock() {
	t.mu.Lock()
}

// Unlock resets change flags and unlocks the state object's mutex.
func (t *State) Unlock() {
	t.resetChanges()
	t.mu.Unlock()
}

// Cell returns the glyph containing the character code, foreground color, and
// background color at position (x, y) relative to the top left of the terminal.
func (t *State) Cell(x, y int) Glyph {
	cell := t.lines[y][x]
	fg, ok := t.colorOverride[cell.FG]
	if ok {
		cell.FG = fg
	}
	bg, ok := t.colorOverride[cell.BG]
	if ok {
		cell.BG = bg
	}
	return cell
}

func (t *State) RowWrapped(y int) bool {
	return t.lines[y][t.cols-1].Mode&attrWrap != 0
}

// Cursor returns the current position of the cursor.
func (t *State) Cursor() Cursor {
	return t.cur
}

// CursorVisible returns the visible state of the cursor.
func (t *State) CursorVisible() bool {
	return t.mode&ModeHide == 0
}

// Mode returns the current terminal mode.
func (t *State) Mode() ModeFlag {
	return t.mode
}

const (
	maxKittyKeyboardStack = 64
	kittyKeyboardFlagMask = 0x1f
)

func (t *State) activeKittyStack() *[]int {
	if t.mode&ModeAltScreen != 0 {
		return &t.altKittyStack
	}
	return &t.kittyStack
}

// KittyKeyboardFlags returns the active screen's Kitty keyboard protocol flags.
func (t *State) KittyKeyboardFlags() int {
	stack := *t.activeKittyStack()
	if len(stack) == 0 {
		return 0
	}
	return stack[len(stack)-1]
}

// ModifyOtherKeys returns the active xterm modifyOtherKeys level (0, 1, or 2).
func (t *State) ModifyOtherKeys() int {
	return t.modifyOtherKeys
}

func (t *State) pushKittyKeyboardFlags(flags int) {
	if flags < 0 {
		flags = 0
	}
	flags &= kittyKeyboardFlagMask
	stack := t.activeKittyStack()
	if len(*stack) >= maxKittyKeyboardStack {
		copy(*stack, (*stack)[1:])
		(*stack)[len(*stack)-1] = flags
		return
	}
	*stack = append(*stack, flags)
}

func (t *State) popKittyKeyboardFlags(n int) {
	if n <= 0 {
		return
	}
	stack := t.activeKittyStack()
	if n >= len(*stack) {
		*stack = (*stack)[:0]
		return
	}
	*stack = (*stack)[:len(*stack)-n]
}

func (t *State) setKittyKeyboardFlags(flags, mode int) {
	if flags < 0 {
		flags = 0
	}
	flags &= kittyKeyboardFlagMask
	stack := t.activeKittyStack()
	switch mode {
	case 1:
		if len(*stack) == 0 {
			*stack = append(*stack, flags)
		} else {
			(*stack)[len(*stack)-1] = flags
		}
	case 2:
		if len(*stack) == 0 {
			*stack = append(*stack, flags)
		} else {
			(*stack)[len(*stack)-1] |= flags
		}
	case 3:
		if len(*stack) == 0 {
			*stack = append(*stack, 0)
		} else {
			(*stack)[len(*stack)-1] &^= flags
		}
	}
}

func (t *State) setModifyOtherKeys(args []int) {
	if len(args) == 0 {
		t.modifyOtherKeys = 0
		return
	}
	if args[0] != 4 {
		return
	}
	if len(args) < 2 {
		t.modifyOtherKeys = 0
		return
	}
	if args[1] >= 0 && args[1] <= 2 {
		t.modifyOtherKeys = args[1]
	}
}

// Title returns the current title set via the tty.
func (t *State) Title() string {
	return t.title
}

/*
// ChangeMask returns a bitfield of changes that have occured by VT.
func (t *State) ChangeMask() ChangeFlag {
	return t.changed
}
*/

// Changed returns true if change has occured.
func (t *State) Changed(change ChangeFlag) bool {
	return t.changed&change != 0
}

// resetChanges resets the change mask and dirtiness.
func (t *State) resetChanges() {
	for i := range t.dirty {
		t.dirty[i] = false
	}
	t.anydirty = false
	t.changed = 0
}

func (t *State) saveCursor() {
	t.curSaved = t.cur
}

func (t *State) restoreCursor() {
	t.cur = t.curSaved
	t.moveTo(t.cur.X, t.cur.Y)
}

func (t *State) put(c rune) {
	t.state(c)
}

func (t *State) putTab(forward bool) {
	x := t.cur.X
	if forward {
		if x == t.cols {
			return
		}
		for x++; x < t.cols && !t.tabs[x]; x++ {
		}
	} else {
		if x == 0 {
			return
		}
		for x--; x > 0 && !t.tabs[x]; x-- {
		}
	}
	t.moveTo(x, t.cur.Y)
}

func (t *State) newline(firstCol bool) {
	y := t.cur.Y
	if y == t.bottom {
		t.scrollUp(1)
	} else {
		y++
	}
	if firstCol {
		t.moveTo(0, y)
	} else {
		t.moveTo(t.cur.X, y)
	}
}

// table from st, which in turn is from rxvt :)
var gfxCharTable = [62]rune{
	'↑', '↓', '→', '←', '█', '▚', '☃', // A - G
	0, 0, 0, 0, 0, 0, 0, 0, // H - O
	0, 0, 0, 0, 0, 0, 0, 0, // P - W
	0, 0, 0, 0, 0, 0, 0, ' ', // X - _
	'◆', '▒', '␉', '␌', '␍', '␊', '°', '±', // ` - g
	'␤', '␋', '┘', '┐', '┌', '└', '┼', '⎺', // h - o
	'⎻', '─', '⎼', '⎽', '├', '┤', '┴', '┬', // p - w
	'│', '≤', '≥', 'π', '≠', '£', '·', // x - ~
}

func (t *State) clearWideAt(x, y int) {
	if y < 0 || y >= t.rows || x < 0 || x >= t.cols {
		return
	}
	mode := t.lines[y][x].Mode
	if mode&AttrWide != 0 && x+1 < t.cols && t.lines[y][x+1].Mode&AttrWideDummy != 0 {
		t.lines[y][x+1].Char = ' '
		t.lines[y][x+1].Mode &^= AttrWide | AttrWideDummy | attrWrap | attrWrapPad
	} else if mode&AttrWideDummy != 0 && x > 0 && t.lines[y][x-1].Mode&AttrWide != 0 {
		t.lines[y][x-1].Char = ' '
		t.lines[y][x-1].Mode &^= AttrWide | AttrWideDummy | attrWrap | attrWrapPad
	}
}

func (t *State) setChar(c rune, attr *Glyph, x, y, width int) {
	if attr.Mode&attrGfx != 0 {
		if c >= 0x41 && c <= 0x7e && gfxCharTable[c-0x41] != 0 {
			c = gfxCharTable[c-0x41]
			width = 1
		}
	}
	t.changed |= ChangedScreen
	t.dirty[y] = true

	t.clearWideAt(x, y)
	if width == 2 && x+1 < t.cols {
		t.clearWideAt(x+1, y)
	}

	g := *attr
	g.Char = c
	g.Mode &^= AttrWide | AttrWideDummy | attrWrap | attrWrapPad
	//if t.options.BrightBold && attr.Mode&AttrBold != 0 && attr.FG < 8 {
	if attr.Mode&AttrBold != 0 && attr.FG < 8 {
		g.FG = attr.FG + 8
	}
	if width == 2 && x+1 < t.cols {
		g.Mode |= AttrWide
		t.lines[y][x] = g

		dummy := g
		dummy.Char = 0
		dummy.Mode = (g.Mode &^ AttrWide) | AttrWideDummy
		t.lines[y][x+1] = dummy
		return
	}
	t.lines[y][x] = g
}

func (t *State) defaultCursor() Cursor {
	c := Cursor{}
	c.Attr.FG = DefaultFG
	c.Attr.BG = DefaultBG
	return c
}

func (t *State) reset() {
	t.cur = t.defaultCursor()
	t.saveCursor()
	for i := range t.tabs {
		t.tabs[i] = false
	}
	for i := tabspaces; i < len(t.tabs); i += tabspaces {
		t.tabs[i] = true
	}
	t.top = 0
	t.bottom = t.rows - 1
	t.mode = ModeWrap
	t.kittyStack = nil
	t.altKittyStack = nil
	t.modifyOtherKeys = 0
	t.clearAll()
	t.moveTo(0, 0)
}

func (t *State) resize(cols, rows int) bool {
	if cols == t.cols && rows == t.rows {
		return false
	}
	if cols < 1 || rows < 1 {
		return false
	}

	// First-time initialization from zero dimensions: just allocate blank grids.
	if t.cols == 0 || t.rows == 0 {
		t.lines = makeBlankLines(cols, rows, DefaultBG)
		t.altLines = makeBlankLines(cols, rows, DefaultBG)
		t.dirty = make([]bool, rows)
		for i := range t.dirty {
			t.dirty[i] = true
		}
		t.tabs = make([]bool, cols)
		for i := tabspaces; i < cols; i += tabspaces {
			t.tabs[i] = true
		}
		t.cols = cols
		t.rows = rows
		t.changed |= ChangedScreen
		t.setScroll(0, rows-1)
		t.moveTo(t.cur.X, t.cur.Y)
		return false
	}

	altActive := t.mode&ModeAltScreen != 0
	oldMain, oldAlt := t.lines, t.altLines
	if altActive {
		oldMain, oldAlt = t.altLines, t.lines
	}

	altSlide := 0
	if altActive {
		altSlide = t.cur.Y - rows + 1
	}
	newAlt := resizeFixed(oldAlt, t.cols, t.rows, cols, rows, altSlide, t.cur.Attr.BG)
	newMain := t.reflowMainScreen(oldMain, cols, rows, altActive)

	if altActive {
		t.lines = newAlt
		t.altLines = newMain
	} else {
		t.lines = newMain
		t.altLines = newAlt
	}

	newTabs := make([]bool, cols)
	copy(newTabs, t.tabs)
	if cols > t.cols {
		i := t.cols - 1
		for i > 0 && !newTabs[i] {
			i--
		}
		for i += tabspaces; i < len(newTabs); i += tabspaces {
			newTabs[i] = true
		}
	}
	t.tabs = newTabs

	t.dirty = make([]bool, rows)
	for i := range t.dirty {
		t.dirty[i] = true
	}
	t.changed |= ChangedScreen
	t.cols = cols
	t.rows = rows
	t.setScroll(0, rows-1)
	if altActive {
		t.moveTo(t.cur.X, t.cur.Y)
	}
	return altSlide > 0
}

func (t *State) clear(x0, y0, x1, y1 int) {
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	x0 = clamp(x0, 0, t.cols-1)
	x1 = clamp(x1, 0, t.cols-1)
	y0 = clamp(y0, 0, t.rows-1)
	y1 = clamp(y1, 0, t.rows-1)
	t.changed |= ChangedScreen
	for y := y0; y <= y1; y++ {
		t.dirty[y] = true
		if x0 > 0 && t.lines[y][x0].Mode&AttrWideDummy != 0 && t.lines[y][x0-1].Mode&AttrWide != 0 {
			t.lines[y][x0-1].Char = ' '
			t.lines[y][x0-1].Mode &^= AttrWide | AttrWideDummy | attrWrap | attrWrapPad
		}
		if x1+1 < t.cols && t.lines[y][x1].Mode&AttrWide != 0 && t.lines[y][x1+1].Mode&AttrWideDummy != 0 {
			t.lines[y][x1+1].Char = ' '
			t.lines[y][x1+1].Mode &^= AttrWide | AttrWideDummy | attrWrap | attrWrapPad
		}
		for x := x0; x <= x1; x++ {
			t.lines[y][x] = Glyph{
				Char: ' ',
				FG:   DefaultFG,
				BG:   t.cur.Attr.BG,
			}
		}
	}
}

func (t *State) clearAll() {
	t.clear(0, 0, t.cols-1, t.rows-1)
}

func (t *State) moveAbsTo(x, y int) {
	if t.cur.State&cursorOrigin != 0 {
		y += t.top
	}
	t.moveTo(x, y)
}

func (t *State) moveTo(x, y int) {
	var miny, maxy int
	if t.cur.State&cursorOrigin != 0 {
		miny = t.top
		maxy = t.bottom
	} else {
		miny = 0
		maxy = t.rows - 1
	}
	x = clamp(x, 0, t.cols-1)
	y = clamp(y, miny, maxy)
	t.changed |= ChangedScreen
	t.cur.State &^= cursorWrapNext
	t.cur.X = x
	t.cur.Y = y
}

func (t *State) swapScreen() {
	t.lines, t.altLines = t.altLines, t.lines
	t.mode ^= ModeAltScreen
	t.dirtyAll()
}

func (t *State) dirtyAll() {
	t.changed |= ChangedScreen
	for y := 0; y < t.rows; y++ {
		t.dirty[y] = true
	}
}

func (t *State) setScroll(top, bottom int) {
	top = clamp(top, 0, t.rows-1)
	bottom = clamp(bottom, 0, t.rows-1)
	if top > bottom {
		top, bottom = bottom, top
	}
	t.top = top
	t.bottom = bottom
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func clamp(val, min, max int) int {
	if val < min {
		return min
	} else if val > max {
		return max
	}
	return val
}

func between(val, min, max int) bool {
	if val < min || val > max {
		return false
	}
	return true
}

func (t *State) scrollDown(orig, n int) {
	n = clamp(n, 0, t.bottom-orig+1)
	t.clear(0, t.bottom-n+1, t.cols-1, t.bottom)
	t.changed |= ChangedScreen
	for i := t.bottom; i >= orig+n; i-- {
		t.lines[i], t.lines[i-n] = t.lines[i-n], t.lines[i]
		t.dirty[i] = true
		t.dirty[i-n] = true
	}

	// TODO: selection scroll
}

func (t *State) scrollUp(n int) {
	n = clamp(n, 0, t.bottom-t.top+1)
	if t.history != nil && t.top == 0 && t.mode&ModeAltScreen == 0 {
		for y := 0; y < n; y++ {
			t.history.AppendRow(t.snapshotHistoryRow(y))
		}
	}
	t.moveLinesUp(t.top, n)
}

// moveLinesUp shifts screen storage for both scrolling and line deletion.
func (t *State) moveLinesUp(orig, n int) {
	t.clear(0, orig, t.cols-1, orig+n-1)
	t.changed |= ChangedScreen
	for i := orig; i <= t.bottom-n; i++ {
		t.lines[i], t.lines[i+n] = t.lines[i+n], t.lines[i]
		t.dirty[i] = true
		t.dirty[i+n] = true
	}

	// TODO: selection scroll
}

func (t *State) modMode(set bool, bit ModeFlag) {
	if set {
		t.mode |= bit
	} else {
		t.mode &^= bit
	}
}

func (t *State) setMode(priv bool, set bool, args []int) {
	if priv {
		for _, a := range args {
			switch a {
			case 1: // DECCKM - cursor key
				t.modMode(set, ModeAppCursor)
			case 5: // DECSCNM - reverse video
				mode := t.mode
				t.modMode(set, ModeReverse)
				if mode != t.mode {
					// TODO: redraw
				}
			case 6: // DECOM - origin
				if set {
					t.cur.State |= cursorOrigin
				} else {
					t.cur.State &^= cursorOrigin
				}
				t.moveAbsTo(0, 0)
			case 7: // DECAWM - auto wrap
				t.modMode(set, ModeWrap)
			// IGNORED:
			case 0, // error
				2,  // DECANM - ANSI/VT52
				3,  // DECCOLM - column
				4,  // DECSCLM - scroll
				8,  // DECARM - auto repeat
				18, // DECPFF - printer feed
				19, // DECPEX - printer extent
				42, // DECNRCM - national characters
				12: // att610 - start blinking cursor
				break
			case 25: // DECTCEM - text cursor enable mode
				t.modMode(!set, ModeHide)
			case 9: // X10 mouse compatibility mode
				t.modMode(false, ModeMouseMask)
				t.modMode(set, ModeMouseX10)
			case 1000: // report button press
				t.modMode(false, ModeMouseMask)
				t.modMode(set, ModeMouseButton)
			case 1002: // report motion on button press
				t.modMode(false, ModeMouseMask)
				t.modMode(set, ModeMouseMotion)
			case 1003: // enable all mouse motions
				t.modMode(false, ModeMouseMask)
				t.modMode(set, ModeMouseMany)
			case 1004: // send focus events to tty
				t.modMode(set, ModeFocus)
			case 1006: // extended reporting mode
				t.modMode(set, ModeMouseSgr)
			case 1034:
				t.modMode(set, Mode8bit)
			case 1049, // = 1047 and 1048
				47, 1047:
				alt := t.mode&ModeAltScreen != 0
				if alt {
					t.clear(0, 0, t.cols-1, t.rows-1)
				}
				if set && !alt {
					t.altKittyStack = nil
				}
				if !set || !alt {
					t.swapScreen()
				}
				if a != 1049 {
					break
				}
				fallthrough
			case 1048:
				if set {
					t.saveCursor()
				} else {
					t.restoreCursor()
				}
			case 1001:
				// mouse highlight mode; can hang the terminal by design when
				// implemented
			case 1005:
				// utf8 mouse mode; will confuse applications not supporting
				// utf8 and luit
			case 1015:
				// urxvt mangled mouse mode; incompatiblt and can be mistaken
				// for other control codes
			case 2004: // bracketed paste mode
				t.modMode(set, ModeBracketedPaste)
			default:
				t.logf("unknown private set/reset mode %d\n", a)
			}
		}
	} else {
		for _, a := range args {
			switch a {
			case 0: // Error (ignored)
			case 2: // KAM - keyboard action
				t.modMode(set, ModeKeyboardLock)
			case 4: // IRM - insertion-replacement
				t.modMode(set, ModeInsert)
			case 12: // SRM - send/receive
				t.modMode(set, ModeEcho)
			case 20: // LNM - linefeed/newline
				t.modMode(set, ModeCRLF)
			case 34:
				t.logln("right-to-left mode not implemented")
			case 96:
				t.logln("right-to-left copy mode not implemented")
			default:
				t.logf("unknown set/reset mode %d\n", a)
			}
		}
	}
}

func (t *State) setAttr(attr []int) {
	if len(attr) == 0 {
		attr = []int{0}
	}
	for i := 0; i < len(attr); i++ {
		a := attr[i]
		switch a {
		case 0:
			t.cur.Attr.Mode &^= AttrReverse | AttrUnderline | AttrBold | AttrItalic | AttrBlink
			t.cur.Attr.FG = DefaultFG
			t.cur.Attr.BG = DefaultBG
		case 1:
			t.cur.Attr.Mode |= AttrBold
		case 3:
			t.cur.Attr.Mode |= AttrItalic
		case 4:
			t.cur.Attr.Mode |= AttrUnderline
		case 5, 6: // slow, rapid blink
			t.cur.Attr.Mode |= AttrBlink
		case 7:
			t.cur.Attr.Mode |= AttrReverse
		case 21, 22:
			t.cur.Attr.Mode &^= AttrBold
		case 23:
			t.cur.Attr.Mode &^= AttrItalic
		case 24:
			t.cur.Attr.Mode &^= AttrUnderline
		case 25, 26:
			t.cur.Attr.Mode &^= AttrBlink
		case 27:
			t.cur.Attr.Mode &^= AttrReverse
		case 38:
			if i+2 < len(attr) && attr[i+1] == 5 {
				i += 2
				if between(attr[i], 0, 255) {
					t.cur.Attr.FG = Color(attr[i])
				} else {
					t.logf("bad fgcolor %d\n", attr[i])
				}
			} else if i+4 < len(attr) && attr[i+1] == 2 {
				i += 4
				r, g, b := attr[i-2], attr[i-1], attr[i]
				if !between(r, 0, 255) || !between(g, 0, 255) || !between(b, 0, 255) {
					t.logf("bad fg rgb color (%d,%d,%d)\n", r, g, b)
				} else {
					t.cur.Attr.FG = rgbColor(r, g, b)
				}
			} else {
				t.logf("gfx attr %d unknown\n", a)
			}
		case 39:
			t.cur.Attr.FG = DefaultFG
		case 48:
			if i+2 < len(attr) && attr[i+1] == 5 {
				i += 2
				if between(attr[i], 0, 255) {
					t.cur.Attr.BG = Color(attr[i])
				} else {
					t.logf("bad bgcolor %d\n", attr[i])
				}
			} else if i+4 < len(attr) && attr[i+1] == 2 {
				i += 4
				r, g, b := attr[i-2], attr[i-1], attr[i]
				if !between(r, 0, 255) || !between(g, 0, 255) || !between(b, 0, 255) {
					t.logf("bad bg rgb color (%d,%d,%d)\n", r, g, b)
				} else {
					t.cur.Attr.BG = rgbColor(r, g, b)
				}
			} else {
				t.logf("gfx attr %d unknown\n", a)
			}
		case 49:
			t.cur.Attr.BG = DefaultBG
		default:
			if between(a, 30, 37) {
				t.cur.Attr.FG = Color(a - 30)
			} else if between(a, 40, 47) {
				t.cur.Attr.BG = Color(a - 40)
			} else if between(a, 90, 97) {
				t.cur.Attr.FG = Color(a - 90 + 8)
			} else if between(a, 100, 107) {
				t.cur.Attr.BG = Color(a - 100 + 8)
			} else {
				t.logf("gfx attr %d unknown\n", a)
			}
		}
	}
}

func (t *State) insertBlanks(n int) {
	if n <= 0 {
		return
	}
	src := t.cur.X
	dst := src + n
	size := t.cols - dst
	t.changed |= ChangedScreen
	t.dirty[t.cur.Y] = true

	if dst >= t.cols {
		t.clear(t.cur.X, t.cur.Y, t.cols-1, t.cur.Y)
		return
	}
	if src > 0 && t.lines[t.cur.Y][src].Mode&AttrWideDummy != 0 && t.lines[t.cur.Y][src-1].Mode&AttrWide != 0 {
		t.lines[t.cur.Y][src-1].Char = ' '
		t.lines[t.cur.Y][src-1].Mode &^= AttrWide | AttrWideDummy | attrWrap | attrWrapPad
		t.lines[t.cur.Y][src].Char = ' '
		t.lines[t.cur.Y][src].Mode &^= AttrWide | AttrWideDummy | attrWrap | attrWrapPad
	}
	copy(t.lines[t.cur.Y][dst:dst+size], t.lines[t.cur.Y][src:src+size])
	if t.lines[t.cur.Y][t.cols-1].Mode&AttrWide != 0 {
		t.lines[t.cur.Y][t.cols-1].Char = ' '
		t.lines[t.cur.Y][t.cols-1].Mode &^= AttrWide | AttrWideDummy | attrWrap | attrWrapPad
	}
	for x := src; x < dst; x++ {
		t.lines[t.cur.Y][x] = Glyph{
			Char: ' ',
			FG:   DefaultFG,
			BG:   t.cur.Attr.BG,
		}
	}
}

func (t *State) insertBlankLines(n int) {
	if t.cur.Y < t.top || t.cur.Y > t.bottom {
		return
	}
	t.scrollDown(t.cur.Y, n)
}

func (t *State) deleteLines(n int) {
	if t.cur.Y < t.top || t.cur.Y > t.bottom {
		return
	}
	t.moveLinesUp(t.cur.Y, clamp(n, 0, t.bottom-t.cur.Y+1))
}

func (t *State) deleteChars(n int) {
	if n <= 0 {
		return
	}
	dst := t.cur.X
	src := dst + n
	size := t.cols - src
	t.changed |= ChangedScreen
	t.dirty[t.cur.Y] = true

	if src >= t.cols {
		t.clear(t.cur.X, t.cur.Y, t.cols-1, t.cur.Y)
		return
	}
	if dst > 0 && t.lines[t.cur.Y][dst].Mode&AttrWideDummy != 0 && t.lines[t.cur.Y][dst-1].Mode&AttrWide != 0 {
		t.lines[t.cur.Y][dst-1].Char = ' '
		t.lines[t.cur.Y][dst-1].Mode &^= AttrWide | AttrWideDummy | attrWrap | attrWrapPad
	}
	if t.lines[t.cur.Y][src].Mode&AttrWideDummy != 0 {
		t.lines[t.cur.Y][src].Char = ' '
		t.lines[t.cur.Y][src].Mode &^= AttrWide | AttrWideDummy | attrWrap | attrWrapPad
	}
	copy(t.lines[t.cur.Y][dst:dst+size], t.lines[t.cur.Y][src:src+size])
	for x := dst; x < dst+size; x++ {
		t.lines[t.cur.Y][x].Mode &^= attrWrap | attrWrapPad
	}
	for x := t.cols - n; x < t.cols; x++ {
		t.lines[t.cur.Y][x] = Glyph{
			Char: ' ',
			FG:   DefaultFG,
			BG:   t.cur.Attr.BG,
		}
	}
}

func (t *State) setTitle(title string) {
	t.changed |= ChangedTitle
	t.title = title
}

func (t *State) Size() (cols, rows int) {
	return t.cols, t.rows
}

func (t *State) String() string {
	t.Lock()
	defer t.Unlock()

	var view []rune
	for y := 0; y < t.rows; y++ {
		for x := 0; x < t.cols; x++ {
			attr := t.Cell(x, y)
			if attr.Mode&AttrWideDummy != 0 {
				continue
			}
			view = append(view, attr.Char)
		}
		view = append(view, '\n')
	}

	return string(view)
}
