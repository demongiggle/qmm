package server

import (
	"fmt"
	"strings"

	"github.com/rivo/uniseg"

	"github.com/demongiggle/qmm/internal/protocol"
)

// helpItem is one shortcut in the prefix-key cheatsheet. Keys are shown as
// the complete sequence where useful; mouse shortcuts intentionally omit the
// prefix. Shift and Ctrl arrow chords are spelled out; `S` and `L` remain the
// uppercase sessions and saved-layout keys. Descriptions wrap on narrow panels.
type helpItem struct {
	Key  string
	Desc string
}

type helpSection struct {
	Title string
	Items []helpItem
}

var helpSections = []helpSection{
	{
		Title: "Panes",
		Items: []helpItem{
			{"C-a |", "Split left/right"},
			{"C-a -", "Split top/bottom"},
			{"C-a o", "Next pane"},
			{"C-a q", "Show pane numbers / jump"},
			{"C-a m", "Move pane to window"},
			{"C-a x", "Close pane"},
		},
	},
	{
		Title: "Windows",
		Items: []helpItem{
			{"C-a c", "New window"},
			{"C-a ,", "Rename window"},
			{"C-a f", "Freeze / thaw window"},
			{"C-a 0-9", "Go to window number"},
			{"C-a n / p / l", "Next / previous / last"},
			{"C-a Shift+←/→", "Move left/right"},
		},
	},
	{
		Title: "Layout",
		Items: []helpItem{
			{"C-a L", "Saved layouts"},
			{"C-a z / C-a `", "Floating zoom / drop-down"},
			{"C-a Ctrl+←/→/↑/↓", "Resize pane (repeat)"},
		},
	},
	{
		Title: "Session",
		Items: []helpItem{
			{"C-a S", "Sessions (switch / new)"},
			{"C-a &", "Kill session (y/n)"},
			{"C-a R", "Restart session (y/n)"},
			{"C-a d", "Detach"},
			{"C-a Ctrl+a", "Send literal ^A"},
			{"C-a s", "Settings"},
			{"C-a ?", "Show this help"},
		},
	},
	{
		Title: "Copy mode",
		Items: []helpItem{
			{"C-a [", "Scrollback / copy"},
			{"C-a ] / C-a =", "Paste latest / open history"},
			{"Wheel up", "Scroll / enter copy"},
		},
	},
	{
		Title: "Mouse (no prefix)",
		Items: []helpItem{
			{"Click", "Focus pane"},
			{"Double-click", "Zoom / restore"},
			{"[+] / Tab drag", "New window / reorder+switch"},
			{"Drag", "Divider resize / text select"},
			{"Right-drag", "Swap panes or move to tab"},
		},
	},
}

const (
	helpBadgePadding        = 2
	helpDescriptionGap      = 2
	helpColumnGap           = 2
	minHelpDescriptionWidth = 10
	compactMenuWidth        = 78
	compactMenuHeight       = 22
	helpPanelPadding        = 4
	helpWrapAllowanceRows   = 4
)

type helpLine struct {
	header       string
	key          string
	desc         string
	blank        bool
	continuation bool
}

// helpView owns the physical layout of one frame. Continuation rows and the
// scrollbar reservation are included in its line count so input metrics and
// the renderer cannot disagree about how much text fits.
type helpView struct {
	columns           [][]helpLine
	contentRows       int
	width             int
	colWidth          int
	badgeWidth        int
	descWidth         int
	gap               int
	scrollbarReserved bool
	scrollable        bool
	top               int
	maxTop            int
	lineCount         int
}

type helpSetCell func(x, y int, ch rune, fg, bg int32, style uint8)

// openHelp, closeHelp and toggleHelp keep help local to one attached client.
func (s *Server) openHelp(c *clientConn) {
	if c.menu == menuHelp {
		return
	}
	c.openOverlay(menuHelp)
	c.forceFull = true
	c.clearRepeat()
	s.broadcast()
}

func (s *Server) closeHelp(c *clientConn) {
	if c.menu != menuHelp {
		return
	}
	c.closeOverlay(menuHelp)
	c.forceFull = true
	c.clearRepeat()
	s.broadcast()
}

func (s *Server) toggleHelp(c *clientConn) {
	if c.menu == menuHelp {
		s.closeHelp(c)
		return
	}
	s.openHelp(c)
}

// handleHelpInput consumes keys while the overlay is open. Navigation keys
// scroll when the physical help lines do not all fit in the panel; every
// other key closes the menu and is swallowed so it cannot reach the pane
// underneath.
func (s *Server) handleHelpInput(c *clientConn, data []byte) {
	if c.menu != menuHelp {
		s.handleInput(c, data)
		return
	}
	page, maxTop := helpScrollMetrics(s.cols, s.rows)
	if maxTop == 0 {
		s.closeHelp(c)
		return
	}
	seq := string(data)
	switch {
	case isHelpNav(seq, "A", "k"):
		s.helpScroll(c, -1, maxTop)
	case isHelpNav(seq, "B", "j"):
		s.helpScroll(c, 1, maxTop)
	case isHelpNav(seq, "5~", "b"), seq == "\x02":
		s.helpScroll(c, -page, maxTop)
	case isHelpNav(seq, "6~", "f"), seq == "\x06", seq == " ":
		s.helpScroll(c, page, maxTop)
	case isHelpNav(seq, "H", "g"):
		s.helpSetTop(c, 0, maxTop)
	case isHelpNav(seq, "F", "G"):
		s.helpSetTop(c, maxTop, maxTop)
	default:
		s.closeHelp(c)
	}
}

// isHelpNav matches plain and CSI-modified navigation keys. The final byte
// is enough because these sequences are only consumed in help mode.
func isHelpNav(seq, final, plain string) bool {
	if seq == plain {
		return true
	}
	if strings.HasPrefix(seq, "\x1b[") {
		return strings.HasSuffix(seq, final)
	}
	return seq == "\x1bO"+final
}

func (s *Server) helpScroll(c *clientConn, delta, maxTop int) {
	s.helpSetTop(c, c.helpTop+delta, maxTop)
}

func (s *Server) helpSetTop(c *clientConn, top, maxTop int) {
	top = max(0, min(top, maxTop))
	if top == c.helpTop {
		return
	}
	c.helpTop = top
	c.forceFull = true
	s.broadcast()
}

func helpScrollMetrics(cols, rows int) (page, maxTop int) {
	v := buildHelpView(cols, rows, 0)
	return max(1, v.contentRows), v.maxTop
}

// helpMenuDimensions returns the help panel's preferred outer size. It is wide
// enough for two complete columns and tall enough for wrapped rows, but stays
// centered with margins instead of filling the terminal.
func helpMenuDimensions() (width, height int) {
	width = helpTwoColumnMinWidth() + helpPanelPadding
	height = max(compactMenuHeight, helpPackedColumnRows()+2+helpWrapAllowanceRows)
	return width, height
}

// helpPackedColumnRows is the taller of the two balanced section columns.
func helpPackedColumnRows() int {
	blocks := helpBlocks()
	if columns, ok := packHelpBlocksOrdered(blocks, 1<<30); ok {
		rows := 0
		for _, column := range columns {
			rows = max(rows, len(column))
		}
		return rows
	}
	return len(flattenHelpBlocks(blocks))
}

// helpBox centers a menu panel of the requested width and height, clamps it
// to the terminal, and keeps the status row clear. Settings, sessions and
// layouts pass the original compact dimensions; help passes its larger,
// content-derived dimensions.
func helpBox(cols, rows, width, height int) (x0, y0, x1, y1 int) {
	w := min(cols-2, max(1, width))
	if w < 10 {
		w = cols
	}
	h := min(rows-3, max(1, height))
	if h < 3 {
		h = max(rows-1, 1)
	}
	x0 = max(0, (cols-w)/2)
	y0 = max(0, (rows-1-h)/2)
	x1 = min(cols-1, x0+w-1)
	y1 = min(rows-2, y0+h-1)
	if y1 < y0 {
		y1 = y0
	}
	return x0, y0, x1, y1
}

func menuContentRows(cols, rows, width, height int) int {
	_, y0, _, y1 := helpBox(cols, rows, width, height)
	return max(1, y1-y0-1)
}

// menuContentWidth is the drawable width after fixed panel padding and, when
// requested, the one-column reserved for the scrollbar. Menu renderers and
// layout calculations must use the same value.
func menuContentWidth(cols, rows, width, height int, scrollbar bool) int {
	x0, _, x1, _ := helpBox(cols, rows, width, height)
	inner := max(1, x1-x0-3)
	if scrollbar {
		inner = max(1, inner-1)
	}
	return inner
}

func helpMenuInnerWidth(cols, rows int) int {
	width, height := helpMenuDimensions()
	return menuContentWidth(cols, rows, width, height, false)
}

func helpFullBadgeWidth() int {
	return maxHelpKeyWidth() + helpBadgePadding
}

// helpTwoColumnMinWidth is the exact inner width needed for two columns to
// show every key and description on one line. It is derived from the content
// so editing a label or description automatically changes the breakpoint.
func helpTwoColumnMinWidth() int {
	column := helpFullBadgeWidth() + helpDescriptionGap + maxHelpDescWidth()
	return 2*column + helpColumnGap
}

func helpColumnWidth(totalWidth, columns int) int {
	if columns <= 1 {
		return max(1, totalWidth)
	}
	return max(1, (totalWidth-helpColumnGap*(columns-1))/columns)
}

func helpBadgeWidth(colWidth int) int {
	badgeWidth := helpFullBadgeWidth()
	if badgeWidth+minHelpDescriptionWidth > colWidth {
		badgeWidth = max(4, colWidth-minHelpDescriptionWidth)
	}
	return min(badgeWidth, max(1, colWidth-1))
}

func helpDescriptionWidth(colWidth, badgeWidth int) int {
	return max(0, colWidth-badgeWidth-helpDescriptionGap)
}

func helpBlocks() [][]helpLine {
	blocks := make([][]helpLine, 0, len(helpSections))
	for _, sec := range helpSections {
		lines := []helpLine{{header: strings.ToUpper(sec.Title)}}
		for _, item := range sec.Items {
			lines = append(lines, helpLine{key: item.Key, desc: item.Desc})
		}
		lines = append(lines, helpLine{blank: true})
		blocks = append(blocks, lines)
	}
	return blocks
}

func trimHelpBlock(lines []helpLine) []helpLine {
	for len(lines) > 0 && lines[len(lines)-1].blank {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// packHelpBlocksOrdered splits the sections at the most balanced boundary that
// fits, so both columns keep the natural reading order while using the extra
// height of a large terminal. A block's trailing blank is only a separator, so
// it is not reserved when the block lands last in its column (trimHelpBlock
// drops it there); reserving it would waste the final content row. When blank
// separators between sections would overflow the panel, the same packing is
// retried without them so every section still fits in two columns.
func packHelpBlocksOrdered(blocks [][]helpLine, maxRows int) ([][]helpLine, bool) {
	if columns, ok := packHelpBlocksOrderedWithSeparators(blocks, maxRows, true); ok {
		return columns, true
	}
	return packHelpBlocksOrderedWithSeparators(blocks, maxRows, false)
}

func packHelpBlocksOrderedWithSeparators(blocks [][]helpLine, maxRows int, separate bool) ([][]helpLine, bool) {
	sizes := make([]int, len(blocks))
	total := 0
	for i, block := range blocks {
		sizes[i] = len(trimHelpBlock(block))
		total += sizes[i]
	}
	gap := 0
	if separate {
		gap = 1
	}
	left := 0
	bestSplit := -1
	bestImbalance := 2*maxRows + len(blocks) + 1
	for split := 1; split < len(blocks); split++ {
		left += sizes[split-1]
		leftRows := left + (split-1)*gap
		rightRows := total - left + (len(blocks)-split-1)*gap
		if leftRows > maxRows || rightRows > maxRows {
			continue
		}
		imbalance := leftRows - rightRows
		if imbalance < 0 {
			imbalance = -imbalance
		}
		if imbalance < bestImbalance {
			bestSplit = split
			bestImbalance = imbalance
		}
	}
	if bestSplit < 0 {
		return nil, false
	}
	return [][]helpLine{
		appendHelpBlocksWithSeparators(nil, blocks[:bestSplit], separate),
		appendHelpBlocksWithSeparators(nil, blocks[bestSplit:], separate),
	}, true
}

func appendHelpBlocks(dst []helpLine, blocks [][]helpLine) []helpLine {
	return appendHelpBlocksWithSeparators(dst, blocks, true)
}

func appendHelpBlocksWithSeparators(dst []helpLine, blocks [][]helpLine, separate bool) []helpLine {
	for _, block := range blocks {
		if separate && len(dst) > 0 {
			dst = append(dst, helpLine{blank: true})
		}
		dst = append(dst, trimHelpBlock(block)...)
	}
	return dst
}

func flattenHelpBlocks(blocks [][]helpLine) []helpLine {
	var lines []helpLine
	for i, block := range blocks {
		if i > 0 {
			lines = append(lines, helpLine{blank: true})
		}
		lines = append(lines, trimHelpBlock(block)...)
	}
	return lines
}

// wrapHelpBlocks turns logical shortcut rows into physical rows. The first
// row keeps the key badge; later rows align under the description and carry
// no badge. Headers, blank separators and trailing section blanks stay intact.
func wrapHelpBlocks(blocks [][]helpLine, descWidth int) [][]helpLine {
	wrapped := make([][]helpLine, 0, len(blocks))
	for _, block := range blocks {
		lines := make([]helpLine, 0, len(block))
		for _, line := range block {
			if line.blank || line.header != "" || line.desc == "" {
				lines = append(lines, line)
				continue
			}
			for i, part := range wrapHelpText(line.desc, descWidth) {
				physical := helpLine{desc: part}
				if i == 0 {
					physical.key = line.key
				} else {
					physical.continuation = true
				}
				lines = append(lines, physical)
			}
		}
		wrapped = append(wrapped, lines)
	}
	return wrapped
}

// wrapHelpText breaks on word boundaries using display-cell widths. A single
// word longer than the available width is split on grapheme-cluster
// boundaries, so descriptions are never replaced with an ellipsis.
func wrapHelpText(text string, width int) []string {
	if width <= 0 {
		return []string{""}
	}
	if uniseg.StringWidth(text) <= width {
		return []string{text}
	}

	var lines []string
	var line strings.Builder
	lineWidth := 0
	flush := func() {
		lines = append(lines, line.String())
		line.Reset()
		lineWidth = 0
	}
	for _, word := range strings.Fields(text) {
		for _, chunk := range splitHelpWord(word, width) {
			chunkWidth := uniseg.StringWidth(chunk)
			if line.Len() > 0 && lineWidth+1+chunkWidth > width {
				flush()
			}
			if line.Len() > 0 {
				line.WriteByte(' ')
				lineWidth++
			}
			line.WriteString(chunk)
			lineWidth += chunkWidth
		}
	}
	if line.Len() > 0 || len(lines) == 0 {
		flush()
	}
	return lines
}

func splitHelpWord(word string, width int) []string {
	var chunks []string
	var chunk strings.Builder
	used := 0
	clusters := uniseg.NewGraphemes(word)
	for clusters.Next() {
		clusterWidth := clusters.Width()
		if clusterWidth <= 0 {
			clusterWidth = 1
		}
		if used > 0 && used+clusterWidth > width {
			chunks = append(chunks, chunk.String())
			chunk.Reset()
			used = 0
		}
		chunk.WriteString(clusters.Str())
		used += clusterWidth
		if used >= width {
			chunks = append(chunks, chunk.String())
			chunk.Reset()
			used = 0
		}
	}
	if chunk.Len() > 0 {
		chunks = append(chunks, chunk.String())
	}
	if len(chunks) == 0 {
		chunks = append(chunks, "")
	}
	return chunks
}

func buildHelpView(cols, rows, top int) helpView {
	blocks := helpBlocks()
	helpWidth, helpHeight := helpMenuDimensions()
	contentRows := menuContentRows(cols, rows, helpWidth, helpHeight)
	innerWidth := menuContentWidth(cols, rows, helpWidth, helpHeight, false)

	// Two columns are allowed only when a complete badge + description fits in
	// each column and every whole section fits vertically. Otherwise one column
	// gets the full width, reserves a scrollbar column, and wraps descriptions
	// into physical rows before scroll metrics are calculated.
	if innerWidth >= helpTwoColumnMinWidth() {
		colWidth := helpColumnWidth(innerWidth, 2)
		badgeWidth := helpBadgeWidth(colWidth)
		descWidth := helpDescriptionWidth(colWidth, badgeWidth)
		if badgeWidth >= helpFullBadgeWidth() && descWidth >= maxHelpDescWidth() {
			if columns, ok := packHelpBlocksOrdered(blocks, contentRows); ok {
				lineCount := 0
				for _, column := range columns {
					lineCount = max(lineCount, len(column))
				}
				return helpView{
					columns:     columns,
					contentRows: contentRows,
					width:       innerWidth,
					colWidth:    colWidth,
					badgeWidth:  badgeWidth,
					descWidth:   descWidth,
					gap:         helpColumnGap,
					lineCount:   lineCount,
				}
			}
		}
	}

	width := menuContentWidth(cols, rows, helpWidth, helpHeight, true)
	colWidth := helpColumnWidth(width, 1)
	badgeWidth := helpBadgeWidth(colWidth)
	descWidth := helpDescriptionWidth(colWidth, badgeWidth)
	lines := flattenHelpBlocks(wrapHelpBlocks(blocks, descWidth))
	maxTop := max(0, len(lines)-contentRows)
	top = max(0, min(top, maxTop))
	end := min(len(lines), top+contentRows)
	visible := append([]helpLine(nil), lines[top:end]...)
	return helpView{
		columns:           [][]helpLine{visible},
		contentRows:       contentRows,
		width:             width,
		colWidth:          colWidth,
		badgeWidth:        badgeWidth,
		descWidth:         descWidth,
		scrollbarReserved: true,
		scrollable:        maxTop > 0,
		top:               top,
		maxTop:            maxTop,
		lineCount:         len(lines),
	}
}

// drawHelp renders a modal, color-coded cheatsheet over the composed frame.
// The backdrop and panel are opaque, so underlying pane output cannot bleed
// through the highlighted shortcuts.
func (c *compositor) drawHelp(frame *protocol.Frame, setCell helpSetCell, cols, rows int) {
	view := buildHelpView(cols, rows, c.helpTop)
	c.helpTop = view.top
	frame.CursorVisible = false
	frame.CursorX, frame.CursorY = 0, 0
	frame.Panes = nil
	frame.Splitters = nil

	for y := 0; y < max(0, rows-statusRows); y++ {
		for x := 0; x < cols; x++ {
			setCell(x, y, ' ', c.chrome.help.muted, c.chrome.help.backdrop, 0)
		}
	}

	helpWidth, helpHeight := helpMenuDimensions()
	x0, y0, x1, y1 := helpBox(cols, rows, helpWidth, helpHeight)
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			setCell(x, y, ' ', c.chrome.help.fg, c.chrome.help.panelBG, 0)
		}
	}
	drawHelpFrame(setCell, x0, y0, x1, y1, c.chrome.help)

	titleWidth := max(0, x1-x0-3)
	putHelpText(setCell, x0+2, y0, titleWidth, " QMM HELP · PREFIX: Ctrl-a ", c.chrome.help.title, c.chrome.help.panelBG, protocol.StyleBold)
	putHelpSpans(setCell, x0+2, y1, titleWidth, helpFooterSpans(view), c.chrome.help)

	innerX := x0 + 2
	if view.scrollbarReserved {
		scrollX := innerX + view.width
		if view.scrollable {
			drawHelpScrollbar(setCell, scrollX, y0+1, view.contentRows, view, c.chrome.help)
		}
	}
	for i, lines := range view.columns {
		x := innerX + i*(view.colWidth+view.gap)
		for j, line := range lines {
			if j >= view.contentRows {
				break
			}
			drawHelpLine(setCell, x, y0+1+j, view.colWidth, line, view.badgeWidth, c.chrome.help)
		}
	}
}

// drawCompactMenuPanel prepares the opaque panel and disables mouse targets behind it.
func (c *compositor) drawCompactMenuPanel(frame *protocol.Frame, setCell helpSetCell, cols, rows int) (x0, y0, x1, y1 int) {
	frame.CursorVisible = false
	frame.CursorX, frame.CursorY = 0, 0
	frame.Panes = nil
	frame.Splitters = nil
	frame.Tabs = nil
	frame.HasNewWindowButton = false
	frame.NewWindowStart, frame.NewWindowEnd = 0, 0

	for y := 0; y < max(0, rows-statusRows); y++ {
		for x := 0; x < cols; x++ {
			setCell(x, y, ' ', c.chrome.help.muted, c.chrome.help.backdrop, 0)
		}
	}

	x0, y0, x1, y1 = helpBox(cols, rows, compactMenuWidth, compactMenuHeight)
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			setCell(x, y, ' ', c.chrome.help.fg, c.chrome.help.panelBG, 0)
		}
	}
	drawHelpFrame(setCell, x0, y0, x1, y1, c.chrome.help)

	return
}

func drawHelpFrame(setCell helpSetCell, x0, y0, x1, y1 int, h helpColors) {
	style := protocol.StyleBold
	for x := x0; x <= x1; x++ {
		setCell(x, y0, '─', h.border, h.panelBG, style)
		setCell(x, y1, '─', h.border, h.panelBG, style)
	}
	for y := y0; y <= y1; y++ {
		setCell(x0, y, '│', h.border, h.panelBG, style)
		setCell(x1, y, '│', h.border, h.panelBG, style)
	}
	setCell(x0, y0, '╭', h.border, h.panelBG, style)
	setCell(x1, y0, '╮', h.border, h.panelBG, style)
	setCell(x0, y1, '╰', h.border, h.panelBG, style)
	setCell(x1, y1, '╯', h.border, h.panelBG, style)
}

func helpFooterSpans(view helpView) []helpSpan {
	if !view.scrollable {
		return []helpSpan{
			textSpan(" "),
			keySpan("Esc/q"),
			textSpan(" close · any key closes "),
		}
	}
	first := view.top + 1
	last := min(view.lineCount, view.top+view.contentRows)
	return []helpSpan{
		textSpan(" "),
		keySpan("q/Esc"),
		textSpan(" close · "),
		keySpan("↑/↓"),
		textSpan(fmt.Sprintf(" · %d-%d/%d ", first, last, view.lineCount)),
	}
}

func helpFooter(view helpView) string {
	return helpSpansText(helpFooterSpans(view))
}

func drawHelpScrollbar(setCell helpSetCell, x, y, height int, view helpView, h helpColors) {
	if height < 1 {
		return
	}
	for i := 0; i < height; i++ {
		setCell(x, y+i, '│', h.muted, h.panelBG, 0)
	}
	thumbHeight := max(1, height*height/max(1, view.lineCount))
	if thumbHeight > height {
		thumbHeight = height
	}
	thumbY := y
	if view.maxTop > 0 && height > thumbHeight {
		thumbY += (height - thumbHeight) * view.top / view.maxTop
	}
	for i := 0; i < thumbHeight; i++ {
		setCell(x, thumbY+i, '█', h.title, h.panelBG, protocol.StyleBold)
	}
}

func drawHelpLine(setCell helpSetCell, x, y, width int, line helpLine, badgeWidth int, h helpColors) {
	if line.blank {
		return
	}
	if line.header != "" {
		used := putHelpText(setCell, x, y, width, "▸ "+line.header+" ", h.header, h.panelBG, protocol.StyleBold)
		for i := used + 1; i < width; i++ {
			setCell(x+i, y, '─', h.muted, h.panelBG, 0)
		}
		return
	}
	descWidth := helpDescriptionWidth(width, badgeWidth)
	if line.continuation {
		if descWidth > 0 {
			putHelpText(setCell, x+badgeWidth+helpDescriptionGap, y, descWidth, line.desc, h.fg, h.panelBG, 0)
		}
		return
	}
	for i := 0; i < badgeWidth; i++ {
		setCell(x+i, y, ' ', h.keyFG, h.keyBG, protocol.StyleBold)
	}
	putHelpText(setCell, x+1, y, max(1, badgeWidth-2), fitHelpText(line.key, max(1, badgeWidth-2)), h.keyFG, h.keyBG, protocol.StyleBold)
	if descWidth > 0 {
		putHelpText(setCell, x+badgeWidth+helpDescriptionGap, y, descWidth, line.desc, h.fg, h.panelBG, 0)
	}
}

func maxHelpKeyWidth() int {
	width := 0
	for _, sec := range helpSections {
		for _, item := range sec.Items {
			width = max(width, uniseg.StringWidth(item.Key))
		}
	}
	return width
}

func maxHelpDescWidth() int {
	width := 0
	for _, sec := range helpSections {
		for _, item := range sec.Items {
			width = max(width, uniseg.StringWidth(item.Desc))
		}
	}
	return width
}

func fitHelpText(text string, width int) string {
	if width <= 0 {
		return ""
	}
	if uniseg.StringWidth(text) <= width {
		return text
	}
	var b strings.Builder
	used := 0
	for _, r := range text {
		rw := uniseg.StringWidth(string(r))
		if used+rw > width-1 {
			break
		}
		b.WriteRune(r)
		used += rw
	}
	return b.String() + "…"
}

func putHelpText(setCell helpSetCell, x, y, width int, text string, fg, bg int32, style uint8) int {
	pos := 0
	for _, r := range text {
		rw := helpRuneWidth(r)
		if pos+rw > width {
			break
		}
		setCell(x+pos, y, r, fg, bg, style)
		if rw == 2 && pos+1 < width {
			setCell(x+pos+1, y, ' ', fg, bg, style)
		}
		pos += rw
	}
	return pos
}

// helpSpan is one segment of a menu footer or modal hint line. Key spans use a
// softly emphasized color so shortcuts stand out from their descriptions.
type helpSpan struct {
	text string
	key  bool
}

func keySpan(text string) helpSpan  { return helpSpan{text: text, key: true} }
func textSpan(text string) helpSpan { return helpSpan{text: text} }

func helpRuneWidth(r rune) int {
	if rw := uniseg.StringWidth(string(r)); rw > 0 {
		return rw
	}
	return 1
}

func helpSpansWidth(spans []helpSpan) int {
	width := 0
	for _, sp := range spans {
		for _, r := range sp.text {
			width += helpRuneWidth(r)
		}
	}
	return width
}

func helpSpansText(spans []helpSpan) string {
	var b strings.Builder
	for _, sp := range spans {
		b.WriteString(sp.text)
	}
	return b.String()
}

// putHelpSpans draws mixed key/description spans onto a menu panel row,
// truncating with an ellipsis when the spans exceed width.
func putHelpSpans(setCell helpSetCell, x, y, width int, spans []helpSpan, h helpColors) int {
	if width <= 0 {
		return 0
	}
	truncated := helpSpansWidth(spans) > width
	limit := width
	if truncated {
		limit = width - 1
	}
	pos := 0
	for _, sp := range spans {
		fg := h.muted
		if sp.key {
			fg = h.footerKey
		}
		for _, r := range sp.text {
			rw := helpRuneWidth(r)
			if pos+rw > limit {
				if truncated {
					setCell(x+pos, y, '…', h.muted, h.panelBG, 0)
					pos++
				}
				return pos
			}
			setCell(x+pos, y, r, fg, h.panelBG, 0)
			if rw == 2 && pos+1 < limit {
				setCell(x+pos+1, y, ' ', fg, h.panelBG, 0)
			}
			pos += rw
		}
	}
	if truncated && pos < width {
		setCell(x+pos, y, '…', h.muted, h.panelBG, 0)
		pos++
	}
	return pos
}
