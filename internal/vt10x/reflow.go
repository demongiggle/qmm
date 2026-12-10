package vt10x

type reflowAnchor struct {
	rowIdx    int
	col       int
	wrapNext  bool
	logOffset int
	outRow    int
	outCol    int
	outWrap   bool
	resolved  bool
}

func isDefaultBlank(g Glyph) bool {
	if g.Mode&AttrWideDummy != 0 {
		return false
	}
	return (g.Char == ' ' || g.Char == 0) &&
		g.Mode&^(attrWrap|attrWrapPad) == 0 &&
		g.FG == DefaultFG &&
		g.BG == DefaultBG &&
		g.URL == "" &&
		g.URLID == ""
}

func trimTrailingDefaultBlanks(cells []Glyph) []Glyph {
	end := len(cells)
	for end > 0 && isDefaultBlank(cells[end-1]) {
		end--
	}
	if end == 0 {
		return nil
	}
	return cells[:end]
}

func rowHasContent(r line) bool {
	if len(r) == 0 {
		return false
	}
	if r[len(r)-1].Mode&attrWrap != 0 {
		return true
	}
	for _, g := range r {
		if !isDefaultBlank(g) {
			return true
		}
	}
	return false
}

func (t *State) snapshotHistoryRow(y int) HistoryRow {
	wrapped := t.RowWrapped(y)
	cells := make([]Glyph, t.cols)
	for x := 0; x < t.cols; x++ {
		cells[x] = t.Cell(x, y)
	}
	if !wrapped {
		cells = trimTrailingDefaultBlanks(cells)
		if len(cells) > 0 {
			cp := make([]Glyph, len(cells))
			copy(cp, cells)
			cells = cp
		}
	}
	return HistoryRow{Cells: cells, Wrapped: wrapped}
}

func makeBlankLines(cols, rows int, bg Color) []line {
	out := make([]line, rows)
	for y := 0; y < rows; y++ {
		r := make(line, cols)
		for x := 0; x < cols; x++ {
			r[x] = Glyph{Char: ' ', FG: DefaultFG, BG: bg}
		}
		out[y] = r
	}
	return out
}

// resizeFixed resizes a screen grid without line reflow (used for the alternate
// screen, which full-screen applications redraw themselves on SIGWINCH).
func resizeFixed(src []line, oldCols, oldRows, cols, rows, slide int, bg Color) []line {
	if slide > 0 && slide < len(src) {
		shifted := make([]line, len(src))
		copy(shifted, src[slide:])
		src = shifted
	}
	dst := makeBlankLines(cols, rows, bg)
	minRows := min(rows, oldRows)
	for y := 0; y < minRows && y < len(src); y++ {
		copy(dst[y], src[y])
		if cols < oldCols && cols > 0 {
			if dst[y][cols-1].Mode&AttrWide != 0 {
				dst[y][cols-1].Char = ' '
				dst[y][cols-1].Mode &^= AttrWide | AttrWideDummy | attrWrap | attrWrapPad
			}
		}
	}
	return dst
}

// reflowMainScreen reflows scrollback history and the main screen together to
// the new dimensions (cols, rows), preserving soft-wrapped logical lines, wide
// characters, and cursor positions.
func (t *State) reflowMainScreen(mainLines []line, cols, rows int, altActive bool) []line {
	var mainCur *Cursor
	if !altActive {
		mainCur = &t.cur
	}
	savedCur := &t.curSaved

	// Determine the active prefix of the main screen: everything through the
	// last non-blank row and the active main-screen cursor.
	lastUsed := -1
	for y := t.rows - 1; y >= 0; y-- {
		if rowHasContent(mainLines[y]) {
			lastUsed = y
			break
		}
	}
	activeRows := lastUsed + 1
	if mainCur != nil && mainCur.Y+1 > activeRows {
		activeRows = mainCur.Y + 1
	}
	if activeRows > t.rows {
		activeRows = t.rows
	}
	oldEmptyBelow := t.rows - activeRows

	var histRows []HistoryRow
	if t.history != nil {
		histRows = t.history.Snapshot()
	}
	histLen := len(histRows)

	if histLen == 0 && activeRows == 0 {
		if savedCur != nil {
			savedCur.X = clamp(savedCur.X, 0, cols-1)
			savedCur.Y = clamp(savedCur.Y, 0, rows-1)
			savedCur.State &^= cursorWrapNext
		}
		return makeBlankLines(cols, rows, DefaultBG)
	}

	allRows := make([]HistoryRow, 0, histLen+activeRows)
	allRows = append(allRows, histRows...)
	for y := 0; y < activeRows; y++ {
		wrapped := t.cols > 0 && mainLines[y][t.cols-1].Mode&attrWrap != 0
		allRows = append(allRows, HistoryRow{Cells: mainLines[y], Wrapped: wrapped})
	}

	screenStart := histLen
	var anchors []*reflowAnchor

	var screenAnchor *reflowAnchor
	if activeRows > 0 {
		screenAnchor = &reflowAnchor{rowIdx: screenStart, col: 0}
		anchors = append(anchors, screenAnchor)
	}

	var mainCurAnchor *reflowAnchor
	if mainCur != nil {
		wrapNext := mainCur.State&cursorWrapNext != 0
		col := clamp(mainCur.X, 0, t.cols-1)
		mainCurAnchor = &reflowAnchor{
			rowIdx:   histLen + clamp(mainCur.Y, 0, activeRows-1),
			col:      col,
			wrapNext: wrapNext,
		}
		anchors = append(anchors, mainCurAnchor)
	}

	var savedCurAnchor *reflowAnchor
	savedBelowDelta := -1
	if savedCur != nil {
		savedIdx := histLen + savedCur.Y
		if savedIdx >= 0 && savedIdx < len(allRows) {
			col := savedCur.X
			if maxCol := len(allRows[savedIdx].Cells); maxCol > 0 && col >= maxCol {
				col = maxCol - 1
			}
			if col < 0 {
				col = 0
			}
			savedCurAnchor = &reflowAnchor{
				rowIdx:   savedIdx,
				col:      col,
				wrapNext: savedCur.State&cursorWrapNext != 0,
			}
			anchors = append(anchors, savedCurAnchor)
		} else if savedCur.Y >= activeRows {
			savedBelowDelta = savedCur.Y - activeRows
		} else {
			savedCur.Y = 0
		}
	}

	// Group physical rows into logical lines and re-wrap each logical line to cols.
	outRows := make([]HistoryRow, 0, len(allRows))
	for start := 0; start < len(allRows); {
		end := start
		for end+1 < len(allRows) && allRows[end].Wrapped {
			end++
		}
		reflowLogicalLine(allRows[start:end+1], start, cols, anchors, mainCurAnchor, savedCurAnchor, altActive, &outRows)
		start = end + 1
	}

	// Choose the top row of the visible screen within outRows.
	n := len(outRows)
	newScreenStart := n
	if screenAnchor != nil && screenAnchor.resolved {
		newScreenStart = clamp(screenAnchor.outRow, 0, n)
	}

	var viewStart int
	if oldEmptyBelow == 0 {
		// Screen was full: anchor viewport to the bottom so lines pushed into
		// scrollback on a previous shrink pull back onto the screen on grow.
		viewStart = max(0, n-rows)
	} else {
		// Screen had empty rows below content: preserve that boundary unless
		// reflowing caused the screen content to overflow the new height.
		screenReflowed := n - newScreenStart
		if screenReflowed <= rows {
			viewStart = newScreenStart
		} else {
			viewStart = max(0, n-rows)
		}
	}

	// Update scrollback with rows above viewStart.
	if t.history != nil {
		newHist := make([]HistoryRow, viewStart)
		for i := 0; i < viewStart; i++ {
			r := outRows[i]
			if !r.Wrapped {
				trimmed := trimTrailingDefaultBlanks(r.Cells)
				if len(trimmed) > 0 {
					cp := make([]Glyph, len(trimmed))
					copy(cp, trimmed)
					r.Cells = cp
				} else {
					r.Cells = nil
				}
			}
			newHist[i] = r
		}
		t.history.Replace(newHist)
	}

	// Populate the new main screen from outRows[viewStart:].
	newMain := makeBlankLines(cols, rows, DefaultBG)
	visible := n - viewStart
	if visible > rows {
		visible = rows
	}
	for y := 0; y < visible; y++ {
		r := outRows[viewStart+y]
		copy(newMain[y], r.Cells)
		if r.Wrapped && cols > 0 {
			newMain[y][cols-1].Mode |= attrWrap
		}
	}

	// Apply mapped cursor positions.
	if mainCur != nil && mainCurAnchor != nil && mainCurAnchor.resolved {
		relY := mainCurAnchor.outRow - viewStart
		mainCur.X = clamp(mainCurAnchor.outCol, 0, cols-1)
		mainCur.Y = clamp(relY, 0, rows-1)
		if mainCurAnchor.outWrap && relY >= 0 && relY < rows {
			mainCur.State |= cursorWrapNext
		} else {
			mainCur.State &^= cursorWrapNext
		}
	}
	if savedCur != nil {
		if savedCurAnchor != nil && savedCurAnchor.resolved {
			relY := savedCurAnchor.outRow - viewStart
			savedCur.X = clamp(savedCurAnchor.outCol, 0, cols-1)
			if relY >= rows {
				savedCur.Y = rows - 1
			} else if relY < 0 && t.history == nil {
				savedCur.Y = 0
			} else {
				savedCur.Y = relY
			}
			if savedCurAnchor.outWrap && relY >= 0 && relY < rows {
				savedCur.State |= cursorWrapNext
			} else {
				savedCur.State &^= cursorWrapNext
			}
		} else if savedBelowDelta >= 0 {
			savedCur.X = clamp(savedCur.X, 0, cols-1)
			savedCur.Y = clamp(visible+savedBelowDelta, 0, rows-1)
			savedCur.State &^= cursorWrapNext
		}
	}

	return newMain
}

func reflowLogicalLine(
	rows []HistoryRow,
	baseIdx int,
	cols int,
	allAnchors []*reflowAnchor,
	mainCurAnchor *reflowAnchor,
	savedCurAnchor *reflowAnchor,
	altActive bool,
	outRows *[]HistoryRow,
) {
	endIdx := baseIdx + len(rows) - 1
	var lineAnchors []*reflowAnchor
	for _, a := range allAnchors {
		if a.rowIdx >= baseIdx && a.rowIdx <= endIdx {
			lineAnchors = append(lineAnchors, a)
		}
	}

	totalCap := 0
	for _, r := range rows {
		totalCap += len(r.Cells)
	}
	logical := make([]Glyph, 0, totalCap)

	for offset, r := range rows {
		rowIdx := baseIdx + offset
		cells := r.Cells
		// Drop synthetic wide-char wrap padding at the end of soft-wrapped rows.
		if offset < len(rows)-1 && len(cells) > 0 && cells[len(cells)-1].Mode&attrWrapPad != 0 {
			cells = cells[:len(cells)-1]
		}
		for _, a := range lineAnchors {
			if a.rowIdx == rowIdx {
				if a.wrapNext {
					a.logOffset = len(logical) + len(cells)
				} else {
					a.logOffset = len(logical) + min(a.col, len(cells))
				}
			}
		}
		for _, g := range cells {
			g.Mode &^= attrWrap | attrWrapPad
			logical = append(logical, g)
		}
	}

	keepLen := len(trimTrailingDefaultBlanks(logical))
	// Keep trailing spaces preceding the live cursor (e.g., shell prompt "$ ").
	preserveAnchor := mainCurAnchor
	if altActive {
		preserveAnchor = savedCurAnchor
	}
	if preserveAnchor != nil && preserveAnchor.rowIdx >= baseIdx && preserveAnchor.rowIdx <= endIdx {
		if preserveAnchor.logOffset > keepLen {
			keepLen = min(preserveAnchor.logOffset, len(logical))
		}
	}
	// Never split a wide glyph pair at the end of logical.
	if keepLen > 0 && keepLen < len(logical) && logical[keepLen-1].Mode&AttrWide != 0 {
		keepLen++
	}
	logical = logical[:keepLen]

	if len(logical) == 0 {
		outIdx := len(*outRows)
		*outRows = append(*outRows, HistoryRow{Cells: nil, Wrapped: false})
		for _, a := range lineAnchors {
			a.outRow = outIdx
			a.outCol = 0
			a.outWrap = false
			a.resolved = true
		}
		return
	}

	curRow := make([]Glyph, 0, cols)
	outIdx := len(*outRows)

	for i := 0; i < len(logical); {
		unitLen := 1
		unitWidth := 1
		if logical[i].Mode&AttrWide != 0 && i+1 < len(logical) && logical[i+1].Mode&AttrWideDummy != 0 {
			unitLen = 2
			unitWidth = 2
		}

		// A 2-column glyph cannot fit in a 1-column terminal: substitute a
		// styled space so the grid never holds an orphaned AttrWide cell.
		if unitWidth == 2 && cols == 1 {
			if len(curRow) == 1 {
				curRow[0].Mode |= attrWrap
				*outRows = append(*outRows, HistoryRow{Cells: curRow, Wrapped: true})
				curRow = make([]Glyph, 0, cols)
				outIdx = len(*outRows)
			}
			for _, a := range lineAnchors {
				if !a.resolved && (a.logOffset == i || a.logOffset == i+1) {
					a.outRow = outIdx
					a.outCol = 0
					a.outWrap = false
					a.resolved = true
				}
			}
			g := logical[i]
			g.Char = ' '
			g.Mode &^= AttrWide | AttrWideDummy | attrWrap | attrWrapPad
			curRow = append(curRow, g)
			i += 2
			continue
		}

		if len(curRow)+unitWidth > cols {
			if len(curRow) < cols {
				pad := Glyph{
					Char: ' ',
					FG:   DefaultFG,
					BG:   logical[i].BG,
					Mode: attrWrap | attrWrapPad,
				}
				curRow = append(curRow, pad)
			}
			curRow[len(curRow)-1].Mode |= attrWrap
			*outRows = append(*outRows, HistoryRow{Cells: curRow, Wrapped: true})
			curRow = make([]Glyph, 0, cols)
			outIdx = len(*outRows)
		}

		for _, a := range lineAnchors {
			if a.resolved {
				continue
			}
			if a.logOffset == i {
				a.outRow = outIdx
				a.outCol = len(curRow)
				a.outWrap = false
				a.resolved = true
			} else if unitLen == 2 && a.logOffset == i+1 {
				a.outRow = outIdx
				a.outCol = len(curRow) + 1
				a.outWrap = false
				a.resolved = true
			}
		}

		if unitLen == 2 {
			curRow = append(curRow, logical[i], logical[i+1])
		} else {
			g := logical[i]
			if g.Mode&(AttrWide|AttrWideDummy) != 0 {
				g.Char = ' '
				g.Mode &^= AttrWide | AttrWideDummy
			}
			curRow = append(curRow, g)
		}
		i += unitLen
	}

	// Resolve any anchors at or past the end of the logical line.
	for _, a := range lineAnchors {
		if a.resolved {
			continue
		}
		a.outRow = outIdx
		if len(curRow) < cols {
			a.outCol = len(curRow)
			a.outWrap = false
		} else {
			a.outCol = cols - 1
			a.outWrap = true
		}
		a.resolved = true
	}

	*outRows = append(*outRows, HistoryRow{Cells: curRow, Wrapped: false})
}
