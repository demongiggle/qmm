package server

import (
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/rivo/uniseg"

	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/sessions"
)

// sessionListResult carries an asynchronous session-directory scan back into
// the server's single event loop so socket probing never blocks PTY I/O.
type sessionListResult struct {
	list    []protocol.SessionInfo
	scan    uint64
	menuGen uint64
}

// sessionRenameResult carries the outcome of an asynchronous rename request.
type sessionRenameResult struct {
	target *protocol.SessionInfo
	name   string
	err    error
}

func (s *Server) sessionName() string {
	if s != nil && s.name != "" {
		return s.name
	}
	if s != nil && s.sess != nil && s.sess.name != "" {
		return s.sess.name
	}
	return sessions.DefaultName
}

func (s *Server) sessionInfo() protocol.SessionInfo {
	var wins, panes int
	if s.sess != nil {
		wins = len(s.sess.windows.ordered)
		panes = len(s.sess.panes)
		if s.sess.dropdown.pane != nil && panes > 0 {
			panes--
		}
	}
	created := s.createdAt.Unix()
	if s.createdAt.IsZero() {
		created = time.Now().Unix()
	}
	return protocol.SessionInfo{
		Name:      s.sessionName(),
		Windows:   wins,
		Panes:     panes,
		Clients:   len(s.clients),
		CreatedAt: created,
		Version:   s.version,
		PID:       os.Getpid(),
		Features:  []string{protocol.FeatureRestart, protocol.FeatureRename, protocol.FeaturePaneControl},
	}
}

// openSessionsMenu opens the per-client session switcher/creator overlay
// (prefix+S). It renders immediately with the current session and kicks off
// an asynchronous scan of the socket directory to populate all live sessions.
func (s *Server) openSessionsMenu(c *clientConn) {
	c.openOverlay(menuSessions)
	c.prefixArmed = false
	c.prefixBuf = nil
	c.clearRepeat()

	c.sessionsLoading = true
	c.sessionsList = []protocol.SessionInfo{s.sessionInfo()}
	c.forceFull = true
	s.broadcast()

	s.refreshSessionsMenuAsync(c)
}

func (s *Server) refreshSessionsMenuAsync(c *clientConn) {
	if c == nil {
		return
	}
	// Incrementing the scan token invalidates any scan already in flight so a
	// late result cannot overwrite a rename or a newer refresh.
	c.sessionsScan++
	scan := c.sessionsScan
	menuGen := c.menuGeneration
	if s.msgs == nil {
		return
	}
	dir := s.cfg.SocketDir
	go func() {
		list, _ := sessions.List(dir)
		select {
		case s.msgs <- clientMsg{cli: c, msg: sessionListResult{list: list, scan: scan, menuGen: menuGen}}:
		case <-c.done:
		case <-s.stopping:
		}
	}()
}

func (s *Server) handleSessionListResult(c *clientConn, res sessionListResult) {
	if c == nil || c.menu != menuSessions || c.sessionsRename != nil || !s.clientAttached(c) {
		return
	}
	if res.scan != 0 && res.scan != c.sessionsScan {
		return
	}
	if res.menuGen != 0 && res.menuGen != c.menuGeneration {
		return
	}
	// Remember what the cursor pointed to before refreshing so the highlight
	// stays on the same session when new entries appear.
	prevOnNew := c.sessionsCursor == len(c.sessionsList)
	prevName := ""
	if !prevOnNew && c.sessionsCursor >= 0 && c.sessionsCursor < len(c.sessionsList) {
		prevName = c.sessionsList[c.sessionsCursor].Name
	}

	cur := s.sessionInfo()
	list := make([]protocol.SessionInfo, 0, len(res.list)+1)
	foundSelf := false
	for _, item := range res.list {
		if item.Name == cur.Name {
			list = append(list, cur)
			foundSelf = true
		} else {
			list = append(list, item)
		}
	}
	if !foundSelf {
		list = append([]protocol.SessionInfo{cur}, list...)
	}

	c.sessionsList = list
	c.sessionsLoading = false
	if prevOnNew {
		c.sessionsCursor = len(list)
	} else {
		target := prevName
		if target == "" {
			target = cur.Name
		}
		c.sessionsCursor = 0
		for i, item := range list {
			if item.Name == target {
				c.sessionsCursor = i
				break
			}
		}
	}
	c.forceFull = true
	s.broadcast()
}

func (s *Server) closeSessionsMenu(c *clientConn) {
	if c.menu != menuSessions {
		return
	}
	c.closeOverlay(menuSessions)
	c.prefixArmed = false
	c.prefixBuf = nil
	c.clearRepeat()
	c.forceFull = true
	s.broadcast()
}

func (s *Server) handleSessionsMenuInput(c *clientConn, data []byte) {
	if c.sessionsNaming {
		s.handleSessionsNamingInput(c, data)
		return
	}
	seq := string(data)
	totalItems := len(c.sessionsList) + 1 // sessions + "+ New session"
	page := max(1, menuContentRows(s.cols, s.rows, compactMenuWidth, compactMenuHeight))

	switch {
	case isHelpNav(seq, "A", "k"):
		s.sessionsMoveCursor(c, -1, totalItems)
	case isHelpNav(seq, "B", "j"):
		s.sessionsMoveCursor(c, 1, totalItems)
	case isHelpNav(seq, "5~", "b"), seq == "\x02":
		s.sessionsMoveCursor(c, -page, totalItems)
	case isHelpNav(seq, "6~", "f"), seq == "\x06":
		s.sessionsMoveCursor(c, page, totalItems)
	case isHelpNav(seq, "H", "g"):
		s.sessionsMoveCursor(c, -totalItems, totalItems)
	case isHelpNav(seq, "F", "G"):
		s.sessionsMoveCursor(c, totalItems, totalItems)
	case seq == "\r", seq == "\n":
		if c.sessionsCursor == len(c.sessionsList) {
			s.startSessionsNaming(c)
			return
		}
		if c.sessionsCursor >= 0 && c.sessionsCursor < len(c.sessionsList) {
			target := c.sessionsList[c.sessionsCursor]
			if target.Name == s.sessionName() {
				s.closeSessionsMenu(c)
				return
			}
			s.switchClientSession(c, target.Name, false)
		}
	case seq == "n", seq == "N":
		s.startSessionsNaming(c)
	case seq == "e":
		s.startSessionsRename(c)
	case seq == "r", seq == "R", seq == "\x12":
		c.sessionsLoading = true
		c.forceFull = true
		s.broadcast()
		s.refreshSessionsMenuAsync(c)
	case seq == "\x1b", seq == "\x03", seq == "q", seq == "Q", seq == "S", seq == "\x01S":
		s.closeSessionsMenu(c)
	}
}

func (s *Server) sessionsMoveCursor(c *clientConn, delta, total int) {
	if total <= 0 {
		return
	}
	c.sessionsCursor = max(0, min(c.sessionsCursor+delta, total-1))
	c.sessionsError = ""
	c.forceFull = true
	s.broadcast()
}

func (s *Server) startSessionsNaming(c *clientConn) {
	c.sessionsNaming = true
	c.sessionsCursor = len(c.sessionsList)
	c.sessionsInput = ""
	c.sessionsError = ""
	c.forceFull = true
	s.broadcast()
}

func (s *Server) startSessionsRename(c *clientConn) {
	if c.sessionsCursor < 0 || c.sessionsCursor >= len(c.sessionsList) {
		return
	}
	target := c.sessionsList[c.sessionsCursor]
	if target.PID <= 0 || !slices.Contains(target.Features, protocol.FeatureRename) {
		c.sessionsError = fmt.Sprintf("session %q does not support rename", target.Name)
	} else {
		c.sessionsNaming = true
		c.sessionsRename = &target
		c.sessionsInput = target.Name
		c.sessionsError = ""
	}
	c.forceFull = true
	s.broadcast()
}

func (s *Server) handleSessionsNamingInput(c *clientConn, data []byte) {
	if c.sessionsPending && string(data) != "\x1b" && string(data) != "\x03" {
		return
	}
	changed := false
	for i := 0; i < len(data); i++ {
		ch := data[i]
		switch ch {
		case 0x1b, 0x03:
			if c.sessionsRename != nil {
				c.sessionsRename = nil
				c.sessionsPending = false
				s.refreshSessionsMenuAsync(c)
			}
			c.sessionsNaming = false
			c.sessionsInput = ""
			c.sessionsError = ""
			c.forceFull = true
			s.broadcast()
			return
		case '\r', '\n':
			name := c.sessionsInput
			if name == "" && c.sessionsRename == nil {
				name = sessions.NextName(c.sessionsList)
			} else {
				if err := sessions.ValidateName(name); err != nil {
					c.sessionsError = err.Error()
					c.forceFull = true
					s.broadcast()
					return
				}
				if c.sessionsRename != nil {
					s.submitMenuRename(c, name)
					return
				}
				for _, existing := range c.sessionsList {
					if existing.Name == name {
						c.sessionsError = fmt.Sprintf("session %q already exists", name)
						c.forceFull = true
						s.broadcast()
						return
					}
				}
			}
			s.switchClientSession(c, name, true)
			return
		case 0x7f, 0x08:
			if len(c.sessionsInput) > 0 {
				c.sessionsInput = c.sessionsInput[:len(c.sessionsInput)-1]
				c.sessionsError = ""
				changed = true
			}
		default:
			ok := (ch >= 'a' && ch <= 'z') ||
				(ch >= 'A' && ch <= 'Z') ||
				(ch >= '0' && ch <= '9') ||
				ch == '.' || ch == '_' || ch == '-'
			if !ok || len(c.sessionsInput) >= 64 {
				continue
			}
			c.sessionsInput += string(ch)
			c.sessionsError = ""
			changed = true
		}
	}
	if changed {
		c.forceFull = true
		s.broadcast()
	}
}

func (s *Server) submitMenuRename(c *clientConn, name string) {
	target, dir := c.sessionsRename, s.cfg.SocketDir
	c.sessionsPending = true
	c.sessionsError = ""
	c.forceFull = true
	s.broadcast()
	go func() {
		err := sessions.Rename(dir, target.Name, name, target.PID)
		select {
		case s.msgs <- clientMsg{cli: c, msg: sessionRenameResult{target, name, err}}:
		case <-c.done:
		case <-s.stopping:
		}
	}()
}

func (s *Server) handleSessionRenameResult(c *clientConn, res sessionRenameResult) {
	// Each prompt owns a distinct target copy, even when reopened on the same row.
	if c == nil || !s.clientAttached(c) || c.menu != menuSessions || !c.sessionsPending || c.sessionsRename != res.target {
		return
	}
	c.sessionsPending = false
	if res.err != nil {
		c.sessionsError = res.err.Error()
	} else {
		c.sessionsNaming = false
		c.sessionsRename = nil
		c.sessionsInput = ""
		c.sessionsList[c.sessionsCursor].Name = res.name
		s.refreshSessionsMenuAsync(c)
	}
	c.forceFull = true
	s.broadcast()
}

type sessionsMenuLine struct {
	header   string
	info     *protocol.SessionInfo
	isNew    bool
	isRename bool
	isErr    bool
	errText  string
	blank    bool
	itemIdx  int // -1 for non-selectable rows
}

type sessionsMenuView struct {
	lines       []sessionsMenuLine
	contentRows int
	top         int
	maxTop      int
	scrollable  bool
	lineCount   int
	cursor      int
}

func buildSessionsMenuView(cols, rows, cursor, top int, list []protocol.SessionInfo, renaming bool, errText string) sessionsMenuView {
	lines := make([]sessionsMenuLine, 0, len(list)+5)
	lines = append(lines, sessionsMenuLine{header: "Active Sessions", itemIdx: -1})
	for i := range list {
		info := list[i]
		line := sessionsMenuLine{info: &info, itemIdx: i}
		if renaming && i == cursor {
			line.isRename = true
		}
		lines = append(lines, line)
	}
	lines = append(lines, sessionsMenuLine{blank: true, itemIdx: -1})
	lines = append(lines, sessionsMenuLine{isNew: true, itemIdx: len(list)})

	totalItems := len(list) + 1
	cursor = max(0, min(cursor, totalItems-1))
	selectedLine := 0
	for i, line := range lines {
		if line.itemIdx == cursor {
			selectedLine = i
			break
		}
	}
	if errText != "" {
		selectedLine++
		lines = slices.Insert(lines, selectedLine, sessionsMenuLine{isErr: true, errText: errText, itemIdx: -1})
	}

	contentRows := menuContentRows(cols, rows, compactMenuWidth, compactMenuHeight)
	maxTop := max(0, len(lines)-contentRows)
	if selectedLine < top {
		top = selectedLine
	}
	if selectedLine >= top+contentRows {
		top = selectedLine - contentRows + 1
	}
	top = max(0, min(top, maxTop))

	return sessionsMenuView{
		lines:       lines,
		contentRows: contentRows,
		top:         top,
		maxTop:      maxTop,
		scrollable:  maxTop > 0,
		lineCount:   len(lines),
		cursor:      cursor,
	}
}

func sessionsMenuFooter(view sessionsMenuView, loading, naming, renaming bool) []helpSpan {
	if renaming {
		return []helpSpan{
			textSpan(" Type name · "),
			keySpan("Enter"), textSpan(" rename · "),
			keySpan("Esc"), textSpan(" cancel "),
		}
	}
	if naming {
		return []helpSpan{
			textSpan(" Type name · "),
			keySpan("Enter"), textSpan(" create · "),
			keySpan("Esc"), textSpan(" back "),
		}
	}
	if loading {
		return []helpSpan{
			textSpan(" Scanning sessions… · "),
			keySpan("q/Esc"), textSpan(" close "),
		}
	}
	if view.scrollable {
		first := view.top + 1
		last := min(view.lineCount, view.top+view.contentRows)
		return []helpSpan{
			textSpan(" "),
			keySpan("↑/↓"), textSpan(" "),
			keySpan("Enter"), textSpan(" switch · "),
			keySpan("e"), textSpan(" rename · "),
			keySpan("n"), textSpan(" new · "),
			keySpan("r"), textSpan(fmt.Sprintf(" refresh · %d-%d/%d · ", first, last, view.lineCount)),
			keySpan("q"), textSpan(" close "),
		}
	}
	return []helpSpan{
		textSpan(" "),
		keySpan("↑/↓"), textSpan(" "),
		keySpan("Enter"), textSpan(" switch · "),
		keySpan("e"), textSpan(" rename · "),
		keySpan("n"), textSpan(" new · "),
		keySpan("r"), textSpan(" refresh · "),
		keySpan("q/Esc"), textSpan(" close "),
	}
}

func (c *compositor) drawSessionsMenu(frame *protocol.Frame, setCell helpSetCell, cols, rows int, currentName string) {
	if cols < minCols || rows < minRows {
		return
	}
	view := buildSessionsMenuView(cols, rows, c.sessionsCursor, c.sessionsTop, c.sessionsList, c.sessionsRename != nil, c.sessionsError)
	c.sessionsCursor, c.sessionsTop = view.cursor, view.top

	x0, y0, x1, y1 := c.drawCompactMenuPanel(frame, setCell, cols, rows)

	titleWidth := max(0, x1-x0-3)
	title := fmt.Sprintf(" QMM SESSIONS · CURRENT: %s ", currentName)
	putHelpText(setCell, x0+2, y0, titleWidth, fitHelpText(title, titleWidth), c.chrome.help.title, c.chrome.help.panelBG, protocol.StyleBold)
	footer := sessionsMenuFooter(view, c.sessionsLoading, c.sessionsNaming, c.sessionsRename != nil)
	if c.sessionsPending {
		footer = []helpSpan{textSpan(" Renaming… · "), keySpan("Esc"), textSpan(" dismiss ")}
	}
	putHelpSpans(setCell, x0+2, y1, titleWidth, footer, c.chrome.help)

	innerX := x0 + 2
	width := menuContentWidth(cols, rows, compactMenuWidth, compactMenuHeight, view.scrollable)
	if view.scrollable {
		drawHelpScrollbar(setCell, innerX+width, y0+1, view.contentRows, helpView{
			contentRows: view.contentRows,
			scrollable:  view.scrollable,
			top:         view.top,
			maxTop:      view.maxTop,
			lineCount:   view.lineCount,
		}, c.chrome.help)
	}

	nextAuto := sessions.NextName(c.sessionsList)
	for i := 0; i < view.contentRows; i++ {
		idx := view.top + i
		if idx >= len(view.lines) {
			break
		}
		c.drawSessionsMenuLine(setCell, innerX, y0+1+i, width, view.lines[idx], view.cursor, currentName, c.sessionsNaming && c.sessionsRename == nil, c.sessionsInput, nextAuto)
	}
}

func (c *compositor) drawSessionsMenuLine(
	setCell helpSetCell,
	x, y, width int,
	line sessionsMenuLine,
	cursor int,
	currentName string,
	naming bool,
	input string,
	nextAuto string,
) {
	if line.blank {
		return
	}
	if line.header != "" {
		used := putHelpText(setCell, x, y, width, "▸ "+line.header+" ", c.chrome.help.header, c.chrome.help.panelBG, protocol.StyleBold)
		for i := used + 1; i < width; i++ {
			setCell(x+i, y, '─', c.chrome.help.muted, c.chrome.help.panelBG, 0)
		}
		return
	}
	if line.isErr {
		putHelpText(setCell, x+2, y, max(1, width-2), fitHelpText("Error: "+line.errText, max(1, width-2)), c.chrome.tooSmall, c.chrome.help.panelBG, protocol.StyleBold)
		return
	}

	selected := line.itemIdx == cursor
	fg, bg := c.chrome.help.fg, c.chrome.help.panelBG
	if selected {
		fg, bg = c.chrome.settingsFG, c.chrome.settingsBG
	}
	for i := 0; i < width; i++ {
		setCell(x+i, y, ' ', fg, bg, 0)
	}

	prefix := "  "
	var style uint8
	if selected {
		prefix = "▸ "
		style = protocol.StyleBold
	}

	if line.isNew {
		if naming {
			prompt := fmt.Sprintf("New session: %s█", input)
			if input == "" {
				prompt = fmt.Sprintf("New session: █ (Enter: auto %q)", nextAuto)
			}
			putHelpText(setCell, x+1, y, max(1, width-2), fitHelpText(prefix+prompt, max(1, width-2)), c.chrome.help.title, bg, protocol.StyleBold)
			return
		}
		putHelpText(setCell, x+1, y, max(1, width-2), fitHelpText(prefix+"+ New session", max(1, width-2)), c.chrome.help.title, bg, style)
		return
	}

	if line.isRename {
		prompt := fmt.Sprintf("Rename session: %s█", input)
		putHelpText(setCell, x+1, y, max(1, width-2), fitHelpText(prefix+prompt, max(1, width-2)), c.chrome.help.title, bg, protocol.StyleBold)
		return
	}

	if line.info == nil {
		return
	}
	info := *line.info
	isCurrent := info.Name == currentName

	meta := fmt.Sprintf("%d win · %d pane", info.Windows, info.Panes)
	if info.Panes != 1 {
		meta += "s"
	}
	if info.Clients > 0 {
		meta += fmt.Sprintf(" · %d att", info.Clients)
	}
	if info.Version != "" {
		meta += " · " + info.Version
	}

	badge := ""
	if isCurrent {
		badge = " [current] "
	}

	rightWidth := uniseg.StringWidth(meta) + uniseg.StringWidth(badge)
	if rightWidth+6 > width {
		meta = ""
		rightWidth = uniseg.StringWidth(badge)
	}
	labelWidth := max(1, width-rightWidth-3)
	putHelpText(setCell, x+1, y, labelWidth, fitHelpText(prefix+info.Name, labelWidth), fg, bg, style)

	rx := x + width - 1
	if badge != "" {
		bw := uniseg.StringWidth(badge)
		rx -= bw
		bfg, bbg := c.chrome.activeFG, c.chrome.activeBorder
		for i := 0; i < bw; i++ {
			setCell(rx+i, y, ' ', bfg, bbg, protocol.StyleBold)
		}
		putHelpText(setCell, rx, y, bw, badge, bfg, bbg, protocol.StyleBold)
		rx--
	}
	if meta != "" {
		mw := uniseg.StringWidth(meta)
		rx -= mw
		if rx > x+1 {
			putHelpText(setCell, rx, y, mw, meta, c.chrome.help.muted, bg, 0)
		}
	}
}
