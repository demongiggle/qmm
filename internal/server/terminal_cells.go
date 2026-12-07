package server

import (
	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/vt10x"
)

// projectVTRow translates one locked VT row into terminal columns. The VT grid
// is already laid out in terminal columns (wide glyphs occupy two adjacent
// cells with AttrWide and AttrWideDummy). A drag preview can be narrower or
// wider than the VT, so source and destination widths are independent. A wide
// glyph clipped by a narrower destination becomes a styled space; a wide
// glyph's continuation has Ch == 0.
func projectVTRow(vt vt10x.CellGrid, y, sourceCols, width int, emit func(int, copyCell)) {
	n := sourceCols
	if width < n {
		n = width
	}
	for x := 0; x < n; x++ {
		g := vt.Cell(x, y)
		cell := copyCell{Ch: g.Char, FG: vtColor(g.FG), BG: vtColor(g.BG), Style: vtStyle(g.Mode), URL: g.URL, URLID: g.URLID}
		switch {
		case g.Mode&vt10x.AttrWideDummy != 0:
			cell.Ch = 0
		case g.Mode&vt10x.AttrWide != 0 && x+1 >= width:
			cell.Ch = ' '
		case cell.Ch == 0:
			cell.Ch = ' '
		}
		emit(x, cell)
	}
}

func vtStyle(mode int16) uint8 {
	var style uint8
	if mode&vt10x.AttrReverse != 0 {
		style |= protocol.StyleReverse
	}
	if mode&vt10x.AttrUnderline != 0 {
		style |= protocol.StyleUnderline
	}
	if mode&vt10x.AttrBold != 0 {
		style |= protocol.StyleBold
	}
	if mode&vt10x.AttrItalic != 0 {
		style |= protocol.StyleItalic
	}
	if mode&vt10x.AttrBlink != 0 {
		style |= protocol.StyleBlink
	}
	return style
}

type vtCursor struct {
	x, y    int
	visible bool
}

func (p *pane) vtCursor() vtCursor {
	p.vt.Lock()
	defer p.vt.Unlock()
	cols, _ := p.vt.Size()
	cur := p.vt.Cursor()
	vis := p.vt.CursorVisible()
	return vtCursor{x: clampInt(cur.X, 0, max(0, cols-1)), y: cur.Y, visible: vis}
}

// vtColor translates a vt10x color into the protocol's color encoding.
func vtColor(c vt10x.Color) int32 {
	if value, ok := c.RGB(); ok {
		return protocolRGB(value)
	}
	if c <= 0xff {
		return int32(c)
	}
	return protocol.ColorDefault
}

// vtSnapshot copies the pane's current vt10x screen and cursor position.
// Lines are expressed in terminal columns, the same space the scrollback
// ring uses: a double-width rune owns two cells and a zero-rune
// placeholder marks its second half. The whole copy buffer then shares one
// coordinate system, so a screen column maps 1:1 onto a buffer column.
func (p *pane) vtSnapshot() ([]copyLine, int, int) {
	p.vt.Lock()
	defer p.vt.Unlock()
	return p.snapshotLocked()
}

func snapshotRow(grid vt10x.CellGrid, y, cols int) copyLine {
	cells := make([]copyCell, cols)
	projectVTRow(grid, y, cols, cols, func(x int, cell copyCell) { cells[x] = cell })
	return copyLine{cells: cells, wrapped: grid.RowWrapped(y)}
}

func (p *pane) snapshotLocked() ([]copyLine, int, int) {
	cols, rows := p.vt.Size()
	cur := p.vt.Cursor()
	out := make([]copyLine, rows)
	for y := 0; y < rows; y++ {
		out[y] = snapshotRow(p.vt, y, cols)
	}
	return out, clampInt(cur.X, 0, max(0, cols-1)), cur.Y
}
