package server

import (
	"fmt"
	"time"

	"github.com/rivo/uniseg"

	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/termkeys"
	"github.com/demongiggle/qmm/internal/theme"
)

const (
	colSettingsSelectedBG int32 = 238
	colSettingsSelectedFG int32 = 255
)

// settingID identifies one session option. String IDs make it easy to add
// future categories without renumbering existing values.
type settingID string

const (
	settingTheme            settingID = "theme"
	settingStatusClock      settingID = "status_clock"
	settingCursorShape      settingID = "cursor_shape"
	settingCursorBlink      settingID = "cursor_blink"
	settingPaneNumberTime   settingID = "pane_number_time"
	settingDoubleClickZoom  settingID = "double_click_zoom"
	settingConfirmClosePane settingID = "confirm_close_pane"
	settingResizeStep       settingID = "resize_step"
	settingAutoNameWindows  settingID = "auto_name_windows"
	settingConfirmShutdown  settingID = "confirm_shutdown"
	settingCopyKey          settingID = "copy_key"
	settingDropdownHeight   settingID = "dropdown_height"
	settingDropdownMargin   settingID = "dropdown_margin"
)

var (
	onOffValues = []settingValue{
		{ID: "on", Legacy: "On"},
		{ID: "off", Legacy: "Off"},
	}
	cursorShapeValues = []settingValue{
		{ID: "block", Legacy: "Block"},
		{ID: "underline", Legacy: "Underline"},
		{ID: "bar", Legacy: "Bar"},
	}
	cursorShapeCodes = []uint8{
		protocol.CursorShapeBlock,
		protocol.CursorShapeUnderline,
		protocol.CursorShapeBar,
	}

	paneTimeoutValues    = []settingValue{{ID: "2s"}, {ID: "1s"}, {ID: "5s"}}
	paneTimeoutDurations = []time.Duration{displayPanesTimeout, time.Second, 5 * time.Second}

	resizeStepChoices = []settingValue{
		{ID: "1", Legacy: "1 cell"},
		{ID: "2", Legacy: "2 cells"},
		{ID: "4", Legacy: "4 cells"},
	}
	resizeStepValues = []int{1, 2, 4}

	// Ctrl-Y is first and therefore the default. Terminals forward its control
	// byte (0x19) even when they intercept modified-letter clipboard chords.
	copyKeyValues = []settingValue{
		{ID: "ctrl-y", Legacy: "Ctrl-Y"},
		{ID: "ctrl-shift-x", Legacy: "Ctrl-Shift-X"},
		{ID: "ctrl-shift-c", Legacy: "Ctrl-Shift-C"},
		{ID: "ctrl-insert", Legacy: "Ctrl-Insert"},
	}

	dropdownHeightChoices = []settingValue{
		{ID: "20%"},
		{ID: "30%"},
		{ID: "40%"},
		{ID: "50%"},
		{ID: "60%"},
		{ID: "70%"},
	}
	dropdownHeightValues = []int{20, 30, 40, 50, 60, 70}

	dropdownMarginChoices = []settingValue{
		{ID: "0%"},
		{ID: "5%"},
		{ID: "10%"},
		{ID: "15%"},
		{ID: "20%"},
		{ID: "25%"},
	}
	dropdownMarginValues = []int{0, 5, 10, 15, 20, 25}
)

type settingValue struct {
	ID     string // canonical TOML value
	Legacy string // value written by older releases
	Label  string // optional display override
}

func (v settingValue) label() string {
	if v.Label != "" {
		return v.Label
	}
	if v.Legacy != "" {
		return v.Legacy
	}
	return v.ID
}

func themeSettingValues() []settingValue {
	ids, labels := theme.IDs(), theme.Labels()
	values := make([]settingValue, len(ids))
	for i, id := range ids {
		values[i] = settingValue{ID: id, Label: labels[i]}
	}
	return values
}

// settingDef is one adjustable row. Default indexes its choices.
type settingDef struct {
	ID      settingID
	TOMLKey string
	Label   string
	Values  []settingValue
	Default int
}

type settingsSection struct {
	TOMLTable string
	Title     string
	Options   []settingDef
}

var settingsSections = []settingsSection{
	{
		TOMLTable: "appearance",
		Title:     "Appearance",
		Options: []settingDef{
			{ID: settingTheme, TOMLKey: "theme", Label: "Theme", Values: themeSettingValues(), Default: 0},
			{ID: settingStatusClock, TOMLKey: "status_bar_clock", Label: "Status bar clock", Values: onOffValues, Default: 0},
			{ID: settingCursorShape, TOMLKey: "cursor_shape", Label: "Cursor shape", Values: cursorShapeValues, Default: 0},
			{ID: settingCursorBlink, TOMLKey: "cursor_blink", Label: "Cursor blink", Values: onOffValues, Default: 1},
		},
	},
	{
		TOMLTable: "panes",
		Title:     "Panes",
		Options: []settingDef{
			{ID: settingPaneNumberTime, TOMLKey: "pane_number_timeout", Label: "Pane number timeout", Values: paneTimeoutValues, Default: 0},
			{ID: settingDoubleClickZoom, TOMLKey: "double_click_zoom", Label: "Double-click zoom", Values: onOffValues, Default: 0},
			{ID: settingConfirmClosePane, TOMLKey: "confirm_close_pane", Label: "Confirm close pane", Values: onOffValues, Default: 0},
		},
	},
	{
		TOMLTable: "layout",
		Title:     "Layout",
		Options: []settingDef{
			{ID: settingResizeStep, TOMLKey: "keyboard_resize_step", Label: "Keyboard resize step", Values: resizeStepChoices, Default: 1},
			{ID: settingAutoNameWindows, TOMLKey: "automatic_window_names", Label: "Automatic window names", Values: onOffValues, Default: 0},
		},
	},
	{
		TOMLTable: "session",
		Title:     "Session",
		Options: []settingDef{
			{ID: settingConfirmShutdown, TOMLKey: "confirm_shutdown", Label: "Confirm shutdown", Values: onOffValues, Default: 0},
		},
	},
	{
		TOMLTable: "copy",
		Title:     "Copy mode",
		Options: []settingDef{
			{ID: settingCopyKey, TOMLKey: "copy_key", Label: "Copy selection key", Values: copyKeyValues, Default: 0},
		},
	},
	{
		TOMLTable: "dropdown",
		Title:     "Drop-down panel",
		Options: []settingDef{
			{ID: settingDropdownHeight, TOMLKey: "height", Label: "Height", Values: dropdownHeightChoices, Default: 1},
			{ID: settingDropdownMargin, TOMLKey: "side_margin", Label: "Side margin", Values: dropdownMarginChoices, Default: 2},
		},
	},
}

// settingsState holds session-wide option values. The view (open, cursor,
// scroll position) lives on each client, but changing a value affects every
// attached client. Values are kept in memory while the server runs and are
// mirrored to the persisted TOML config file.
type settingsState struct {
	values map[settingID]int
}

func defaultSettings() settingsState {
	st := settingsState{values: make(map[settingID]int)}
	for _, section := range settingsSections {
		for _, def := range section.Options {
			st.values[def.ID] = clampSettingDefault(def)
		}
	}
	return st
}

func clampSettingDefault(def settingDef) int {
	if def.Default < 0 || def.Default >= len(def.Values) {
		return 0
	}
	return def.Default
}

// ensure fills in defaults, including options appended after the session
// started. It never overwrites a value the user has already changed.
func (st *settingsState) ensure() {
	if st.values == nil {
		st.values = make(map[settingID]int)
	}
	for id, idx := range defaultSettings().values {
		if _, ok := st.values[id]; !ok {
			st.values[id] = idx
		}
	}
}

// opts returns the session's settings, initializing defaults on first use.
func (s *session) opts() *settingsState {
	if s == nil {
		return &settingsState{}
	}
	s.settings.ensure()
	return &s.settings
}

func settingByID(id settingID) (settingDef, bool) {
	for _, section := range settingsSections {
		for _, def := range section.Options {
			if def.ID == id {
				return def, true
			}
		}
	}
	return settingDef{}, false
}

func (st *settingsState) index(def settingDef) int {
	st.ensure()
	if len(def.Values) == 0 {
		return 0
	}
	idx, ok := st.values[def.ID]
	if !ok {
		idx = clampSettingDefault(def)
	}
	if idx < 0 || idx >= len(def.Values) {
		idx = 0
	}
	return idx
}

func (st *settingsState) setIndex(def settingDef, idx int) {
	st.ensure()
	if len(def.Values) == 0 {
		return
	}
	n := len(def.Values)
	idx = ((idx % n) + n) % n
	st.values[def.ID] = idx
}

func (st *settingsState) adjust(def settingDef, delta int) {
	st.setIndex(def, st.index(def)+delta)
}

func (st *settingsState) valueID(def settingDef) string {
	if len(def.Values) == 0 {
		return ""
	}
	return def.Values[st.index(def)].ID
}

func (st *settingsState) label(def settingDef) string {
	if len(def.Values) == 0 {
		return ""
	}
	return def.Values[st.index(def)].label()
}

func (st *settingsState) setByID(id settingID, idx int) bool {
	def, ok := settingByID(id)
	if !ok {
		return false
	}
	st.setIndex(def, idx)
	return true
}

func (st *settingsState) boolSetting(id settingID, fallback bool) bool {
	def, ok := settingByID(id)
	if !ok {
		return fallback
	}
	return st.index(def) == 0
}

func (st *settingsState) showClock() bool {
	return st.boolSetting(settingStatusClock, true)
}

// themePalette returns the selected theme. Missing or invalid values fall
// back to the terminal-default palette.
func (st *settingsState) themePalette() theme.Palette {
	def, ok := settingByID(settingTheme)
	if !ok {
		return theme.Default()
	}
	p, ok := theme.Lookup(st.valueID(def))
	if !ok {
		return theme.Default()
	}
	return p
}

// chrome resolves the theme colors for one frame.
func (st *settingsState) chrome() chrome {
	return chromeForPalette(st.themePalette())
}

func (st *settingsState) cursorShape() uint8 {
	def, ok := settingByID(settingCursorShape)
	if !ok {
		return protocol.CursorShapeBlock
	}
	idx := st.index(def)
	if idx < 0 || idx >= len(cursorShapeCodes) {
		return protocol.CursorShapeBlock
	}
	return cursorShapeCodes[idx]
}

func (st *settingsState) cursorBlink() bool {
	def, ok := settingByID(settingCursorBlink)
	if !ok {
		return false
	}
	// Values are On, Off; only the first index blinks.
	return st.index(def) == 0
}

func (st *settingsState) paneNumberTimeoutDuration() time.Duration {
	def, ok := settingByID(settingPaneNumberTime)
	if !ok {
		return displayPanesTimeout
	}
	idx := st.index(def)
	if idx < 0 || idx >= len(paneTimeoutDurations) {
		return displayPanesTimeout
	}
	return paneTimeoutDurations[idx]
}

func (st *settingsState) doubleClickZoom() bool {
	return st.boolSetting(settingDoubleClickZoom, true)
}

func (st *settingsState) confirmClosePane() bool {
	return st.boolSetting(settingConfirmClosePane, true)
}

func (st *settingsState) resizeStepCells() int {
	def, ok := settingByID(settingResizeStep)
	if !ok {
		return 2
	}
	idx := st.index(def)
	if idx < 0 || idx >= len(resizeStepValues) {
		return 2
	}
	return resizeStepValues[idx]
}

func (st *settingsState) autoNameWindows() bool {
	return st.boolSetting(settingAutoNameWindows, true)
}

func (st *settingsState) confirmShutdown() bool {
	return st.boolSetting(settingConfirmShutdown, true)
}

func (st *settingsState) dropdownHeightPercent() int {
	def, ok := settingByID(settingDropdownHeight)
	if !ok {
		return 30
	}
	idx := st.index(def)
	if idx < 0 || idx >= len(dropdownHeightValues) {
		return 30
	}
	return dropdownHeightValues[idx]
}

func (st *settingsState) dropdownMarginPercent() int {
	def, ok := settingByID(settingDropdownMargin)
	if !ok {
		return 10
	}
	idx := st.index(def)
	if idx < 0 || idx >= len(dropdownMarginValues) {
		return 10
	}
	return dropdownMarginValues[idx]
}

func settingsOptionCount() int {
	count := 0
	for _, section := range settingsSections {
		count += len(section.Options)
	}
	return count
}

func settingDefAt(cursor int) (settingDef, bool) {
	if cursor < 0 {
		return settingDef{}, false
	}
	for _, section := range settingsSections {
		for _, def := range section.Options {
			if cursor == 0 {
				return def, true
			}
			cursor--
		}
	}
	return settingDef{}, false
}

type settingsLine struct {
	header string
	def    settingDef
	option bool
	cursor int
	blank  bool
}

func settingsLines() []settingsLine {
	lines := make([]settingsLine, 0)
	cursor := 0
	for i, section := range settingsSections {
		lines = append(lines, settingsLine{header: section.Title})
		for _, def := range section.Options {
			lines = append(lines, settingsLine{def: def, option: true, cursor: cursor})
			cursor++
		}
		if i < len(settingsSections)-1 {
			lines = append(lines, settingsLine{blank: true})
		}
	}
	return lines
}

type settingsView struct {
	lines       []settingsLine
	contentRows int
	top         int
	maxTop      int
	scrollable  bool
	lineCount   int
	cursor      int
}

func buildSettingsView(cols, rows, cursor, top int) settingsView {
	lines := settingsLines()
	optionCount := 0
	for _, line := range lines {
		if line.option {
			optionCount++
		}
	}
	cursor = max(0, min(cursor, max(0, optionCount-1)))
	selectedLine := 0
	for i, line := range lines {
		if line.option && line.cursor == cursor {
			selectedLine = i
			break
		}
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
	return settingsView{
		lines:       lines,
		contentRows: contentRows,
		top:         top,
		maxTop:      maxTop,
		scrollable:  maxTop > 0,
		lineCount:   len(lines),
		cursor:      cursor,
	}
}

func settingsScrollMetrics(cols, rows int) (page, maxTop int) {
	v := buildSettingsView(cols, rows, 0, 0)
	return max(1, v.contentRows), v.maxTop
}

func (s *Server) settingsSyncView(c *clientConn) settingsView {
	v := buildSettingsView(s.cols, s.rows, c.settingsCursor, c.settingsTop)
	c.settingsCursor, c.settingsTop = v.cursor, v.top
	return v
}

// openSettings shows the categorized settings page on one client. Like help
// and confirmation, the view is local; option values are session-wide.
func (s *Server) openSettings(c *clientConn) {
	c.openOverlay(menuSettings)
	c.prefixArmed = false
	c.prefixBuf = nil
	c.clearRepeat()
	s.settingsSyncView(c)
	c.forceFull = true
	s.sess.opts().ensure()
	s.broadcast()
}

func (s *Server) closeSettings(c *clientConn) {
	if c.menu != menuSettings {
		return
	}
	c.closeOverlay(menuSettings)
	c.prefixArmed = false
	c.prefixBuf = nil
	c.clearRepeat()
	c.forceFull = true
	s.broadcast()
}

// handleSettingsInput consumes keys while the settings page is open.
// Navigation follows the help menu; left/right, Enter, Space and Tab change
// the selected option. r/Ctrl-r reloads the config file. Unknown keys are
// swallowed, not sent to a pane.
func (s *Server) handleSettingsInput(c *clientConn, data []byte) {
	seq := string(data)
	view := buildSettingsView(s.cols, s.rows, c.settingsCursor, c.settingsTop)
	switch {
	case isHelpNav(seq, "A", "k"):
		s.settingsMoveCursor(c, -1)
	case isHelpNav(seq, "B", "j"):
		s.settingsMoveCursor(c, 1)
	case isHelpNav(seq, "5~", "b"), seq == "\x02":
		s.settingsMoveCursor(c, -view.contentRows)
	case isHelpNav(seq, "6~", "f"), seq == "\x06":
		s.settingsMoveCursor(c, view.contentRows)
	case isHelpNav(seq, "H", "g"):
		s.settingsMoveCursor(c, -settingsOptionCount())
	case isHelpNav(seq, "F", "G"):
		s.settingsMoveCursor(c, settingsOptionCount())
	case isHelpNav(seq, "C", "l"), seq == "\t", seq == "\r", seq == "\n", seq == " ":
		s.settingsAdjust(c, 1)
	case isHelpNav(seq, "D", "h"), seq == "\x1b[Z":
		s.settingsAdjust(c, -1)
	case seq == "r", seq == "R", seq == "\x12":
		s.reloadConfig(c)
	case seq == "\x1b", seq == "\x03", seq == "q", seq == "Q", seq == "s", seq == "S", seq == "\x01s":
		s.closeSettings(c)
	default:
		// Keep the page open; a stray key must not reach the shell.
	}
}

func (s *Server) settingsMoveCursor(c *clientConn, delta int) {
	count := settingsOptionCount()
	if count == 0 {
		return
	}
	c.settingsCursor = max(0, min(c.settingsCursor+delta, count-1))
	s.settingsSyncView(c)
	c.forceFull = true
	s.broadcast()
}

func (s *Server) settingsAdjust(c *clientConn, delta int) {
	def, ok := settingDefAt(c.settingsCursor)
	if !ok {
		return
	}
	s.sess.opts().adjust(def, delta)
	if def.ID == settingTheme {
		s.sess.updatePanePalette()
	}
	if def.ID == settingDropdownHeight || def.ID == settingDropdownMargin {
		s.relayoutDropdown()
	}
	s.persistSettings(c, def.ID)
	s.settingsSyncView(c)
	// Chrome-wide settings (clock, colors, tab width) need a full repaint.
	s.needFull = true
	c.forceFull = true
	s.broadcast()
}

func settingsFooter(view settingsView) []helpSpan {
	if view.scrollable {
		first := view.top + 1
		last := min(view.lineCount, view.top+view.contentRows)
		return []helpSpan{
			textSpan(" "),
			keySpan("↑/↓"), textSpan(" "),
			keySpan("←/→"), textSpan(" "),
			keySpan("r"), textSpan(fmt.Sprintf(" reload %d-%d/%d ", first, last, view.lineCount)),
			keySpan("q"), textSpan(" close "),
		}
	}
	return []helpSpan{
		textSpan(" "),
		keySpan("↑/↓"), textSpan(" "),
		keySpan("←/→/Enter"), textSpan(" "),
		keySpan("r"), textSpan(" reload "),
		keySpan("q/Esc"), textSpan(" close "),
	}
}

// drawSettings renders an opaque, categorized, scrollable settings page.
func (c *compositor) drawSettings(frame *protocol.Frame, setCell helpSetCell, cols, rows int, opts *settingsState) {
	if cols < minCols || rows < minRows {
		return
	}
	if opts == nil {
		opts = &settingsState{}
	}
	view := buildSettingsView(cols, rows, c.settingsCursor, c.settingsTop)
	c.settingsCursor, c.settingsTop = view.cursor, view.top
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

	x0, y0, x1, y1 := helpBox(cols, rows, compactMenuWidth, compactMenuHeight)
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			setCell(x, y, ' ', c.chrome.help.fg, c.chrome.help.panelBG, 0)
		}
	}
	drawHelpFrame(setCell, x0, y0, x1, y1, c.chrome.help)

	titleWidth := max(0, x1-x0-3)
	putHelpText(setCell, x0+2, y0, titleWidth, " QMM SETTINGS · PREFIX: Ctrl-a ", c.chrome.help.title, c.chrome.help.panelBG, protocol.StyleBold)
	putHelpSpans(setCell, x0+2, y1, titleWidth, settingsFooter(view), c.chrome.help)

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
	for i := 0; i < view.contentRows; i++ {
		idx := view.top + i
		if idx >= len(view.lines) {
			break
		}
		c.drawSettingsLine(setCell, innerX, y0+1+i, width, view.lines[idx], view.cursor, opts)
	}
}

func (c *compositor) drawSettingsLine(setCell helpSetCell, x, y, width int, line settingsLine, cursor int, opts *settingsState) {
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
	if !line.option {
		return
	}

	selected := line.cursor == cursor
	fg, bg := c.chrome.help.fg, c.chrome.help.panelBG
	if selected {
		fg, bg = c.chrome.settingsFG, c.chrome.settingsBG
	}
	for i := 0; i < width; i++ {
		setCell(x+i, y, ' ', fg, bg, 0)
	}

	value := "[" + opts.label(line.def) + "]"
	valueWidth := uniseg.StringWidth(value)
	if valueWidth+4 > width {
		valueWidth = max(1, width-2)
		value = fitHelpText(value, valueWidth)
	}
	labelWidth := max(1, width-valueWidth-4)
	prefix := "  "
	if selected {
		prefix = "▸ "
	}
	var style uint8
	if selected {
		style = protocol.StyleBold
	}
	putHelpText(setCell, x+1, y, labelWidth, fitHelpText(prefix+line.def.Label, labelWidth), fg, bg, style)

	valueX := x + width - valueWidth - 1
	vfg, vbg := c.chrome.help.keyFG, c.chrome.help.keyBG
	if line.def.ID == settingTheme {
		vfg, vbg = c.chrome.statusBar.fg, c.chrome.statusBar.bg
	} else if selected {
		vfg, vbg = c.chrome.activeFG, c.chrome.activeBorder
	}
	for i := 0; i < valueWidth; i++ {
		setCell(valueX+i, y, ' ', vfg, vbg, protocol.StyleBold)
	}
	putHelpText(setCell, valueX, y, valueWidth, value, vfg, vbg, protocol.StyleBold)
}

// copyKeySequence maps the configured copy-selection key to the byte
// copyKeyEvent maps the configured copy key to its canonical KeyEvent.
// Unknown or nil settings fall back to the default, Ctrl-Y.
func copyKeyEvent(st *settingsState) protocol.KeyEvent {
	def, ok := settingByID(settingCopyKey)
	if !ok || st == nil {
		return protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'y', Mods: protocol.ModCtrl}
	}
	switch st.valueID(def) {
	case "ctrl-y":
		return protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'y', Mods: protocol.ModCtrl}
	case "ctrl-shift-x":
		return protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'x', Mods: protocol.ModCtrl | protocol.ModShift}
	case "ctrl-shift-c":
		return protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'c', Mods: protocol.ModCtrl | protocol.ModShift}
	case "ctrl-insert":
		return protocol.KeyEvent{Key: protocol.KeyInsert, Mods: protocol.ModCtrl}
	default: // unknown value: keep the safest key
		return protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'y', Mods: protocol.ModCtrl}
	}
}

// copyKeySequence returns the legacy wire byte sequence for the configured
// copy key, derived from copyKeyEvent so both paths stay in sync.
func copyKeySequence(st *settingsState) string {
	return string(termkeys.EncodeWire(copyKeyEvent(st)))
}
