package server

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"

	"github.com/demongiggle/qmm/internal/protocol"
)

const emptyPasteNotice = "qmm: paste buffer is empty"

func (s *Server) openPasteHistory(c *clientConn) {
	if len(s.pasteHistory) == 0 {
		c.enqueue(protocol.Notice{Text: emptyPasteNotice})
		return
	}
	c.openOverlay(menuPasteHistory)
	c.pasteEntries = s.pasteHistory
	c.forceFull = true
	s.broadcast()
}

func (s *Server) closePasteHistory(c *clientConn) {
	c.closeOverlay(menuPasteHistory)
	c.forceFull = true
	s.broadcast()
}

func (s *Server) handlePasteHistoryInput(c *clientConn, data []byte) {
	seq := string(data)
	cursor := c.pasteCursor
	switch {
	case isHelpNav(seq, "A", "k"):
		cursor--
	case isHelpNav(seq, "B", "j"):
		cursor++
	case seq == "\r", seq == "\n":
		s.writePanePaste(c, []byte(c.pasteEntries[cursor]))
		s.closePasteHistory(c)
		return
	case seq == "\x1b", seq == "\x03", seq == "q":
		s.closePasteHistory(c)
		return
	default:
		return
	}
	cursor = clampInt(cursor, 0, len(c.pasteEntries)-1)
	if cursor != c.pasteCursor {
		c.pasteCursor = cursor
		c.forceFull = true
		s.broadcast()
	}
}

func (c *compositor) drawPasteHistory(frame *protocol.Frame, setCell helpSetCell, cols, rows int) {
	if cols < minCols || rows < minRows {
		return
	}
	x0, y0, x1, y1 := c.drawCompactMenuPanel(frame, setCell, cols, rows)
	x := x0 + 2
	h := c.chrome.help
	panelWidth := x1 - x0 - 3
	putHelpText(setCell, x, y0, panelWidth, " Paste history ", h.title, h.panelBG, protocol.StyleBold)
	putHelpSpans(setCell, x, y1, panelWidth, []helpSpan{
		textSpan(" "),
		keySpan("↑/↓"), textSpan(" · "),
		keySpan("Enter"), textSpan(" paste · "),
		keySpan("Esc/q"), textSpan(" close "),
	}, h)

	height := menuContentRows(cols, rows, compactMenuWidth, compactMenuHeight)
	maxTop := max(0, len(c.pasteEntries)-height)
	c.pasteTop = clampInt(c.pasteTop, max(0, c.pasteCursor-height+1), min(maxTop, c.pasteCursor))
	width := menuContentWidth(cols, rows, compactMenuWidth, compactMenuHeight, maxTop > 0)
	if maxTop > 0 {
		drawHelpScrollbar(setCell, x+width, y0+1, height, helpView{
			top: c.pasteTop, maxTop: maxTop, lineCount: len(c.pasteEntries),
		}, h)
	}
	for i := c.pasteTop; i < min(len(c.pasteEntries), c.pasteTop+height); i++ {
		y := y0 + 1 + i - c.pasteTop
		fg, bg := h.fg, h.panelBG
		if i == c.pasteCursor {
			fg, bg = c.chrome.settingsFG, c.chrome.settingsBG
			for col := 0; col < width; col++ {
				setCell(x+col, y, ' ', fg, bg, 0)
			}
			setCell(x, y, '▸', fg, bg, protocol.StyleBold)
		}
		preview := pastePreview(c.pasteEntries[i], width-2)
		putHelpText(setCell, x+2, y, width-2, preview, fg, bg, 0)
	}
}

// pastePreview visits only the runes that can fit on the menu row. Match
// putHelpText's cell widths and leave room for an ellipsis when text remains.
func pastePreview(text string, width int) string {
	if width < 1 {
		return ""
	}
	var preview strings.Builder
	used := 0
	for len(text) > 0 {
		r, size := utf8.DecodeRuneInString(text)
		text = text[size:]
		switch {
		case r == '\n':
			r = '↵'
		case r == '\t':
			r = '⇥'
		case unicode.IsControl(r):
			r = '�'
		}
		used += max(1, uniseg.StringWidth(string(r)))
		if used > width || (used == width && len(text) > 0) {
			preview.WriteRune('…')
			break
		}
		preview.WriteRune(r)
	}
	return preview.String()
}
