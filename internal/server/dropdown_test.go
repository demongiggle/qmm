package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/demongiggle/qmm/internal/layout"
	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/vt10x"
)

func attachTestDropdownPane(t *testing.T, s *Server, content string) (*pane, *os.File) {
	t.Helper()
	_, inner := s.dropdownRects()
	f, err := os.CreateTemp(t.TempDir(), "dropdown-ptmx")
	if err != nil {
		t.Fatalf("create temp ptmx: %v", err)
	}
	t.Cleanup(func() { _ = f.Close() })
	id := s.sess.nextPaneID
	s.sess.nextPaneID++
	p := &pane{
		id:   id,
		ptmx: f,
	}
	p.initTerminal(max(1, inner.W), max(1, inner.H))
	if content != "" {
		_, _ = p.vt.Write([]byte(content))
	}
	s.sess.panes[id] = p
	s.sess.dropdown.pane = p
	return p, f
}

func readFileString(t *testing.T, f *os.File) string {
	t.Helper()
	raw, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatalf("read %s: %v", f.Name(), err)
	}
	return string(raw)
}

func TestDropdownRects(t *testing.T) {
	cases := []struct {
		name           string
		cols, rows     int
		height, margin int
		wantOuter      layout.Rect
		wantInner      layout.Rect
	}{
		{
			name: "80x23 default 30% height 10% margin",
			cols: 80, rows: 23, height: 30, margin: 10,
			wantOuter: layout.Rect{X: 8, Y: 0, W: 64, H: 7},
			wantInner: layout.Rect{X: 9, Y: 0, W: 62, H: 6},
		},
		{
			name: "120x39 default 30% height 10% margin",
			cols: 120, rows: 39, height: 30, margin: 10,
			wantOuter: layout.Rect{X: 12, Y: 0, W: 96, H: 12},
			wantInner: layout.Rect{X: 13, Y: 0, W: 94, H: 11},
		},
		{
			name: "40x9 minimum terminal",
			cols: 40, rows: 9, height: 30, margin: 10,
			wantOuter: layout.Rect{X: 4, Y: 0, W: 32, H: 3},
			wantInner: layout.Rect{X: 5, Y: 0, W: 30, H: 2},
		},
		{
			name: "zero margin full width",
			cols: 80, rows: 23, height: 20, margin: 0,
			wantOuter: layout.Rect{X: 0, Y: 0, W: 80, H: 5},
			wantInner: layout.Rect{X: 1, Y: 0, W: 78, H: 4},
		},
		{
			name: "max presets 70% height 25% margin",
			cols: 80, rows: 23, height: 70, margin: 25,
			wantOuter: layout.Rect{X: 20, Y: 0, W: 40, H: 16},
			wantInner: layout.Rect{X: 21, Y: 0, W: 38, H: 15},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outer, inner := dropdownRects(tc.cols, tc.rows, tc.height, tc.margin)
			if outer != tc.wantOuter || inner != tc.wantInner {
				t.Fatalf("dropdownRects(%d,%d,%d%%,%d%%) = outer:%+v inner:%+v, want outer:%+v inner:%+v",
					tc.cols, tc.rows, tc.height, tc.margin, outer, inner, tc.wantOuter, tc.wantInner)
			}
		})
	}
}

func TestDropdownComposeCoversLayoutAndZoom(t *testing.T) {
	s, c := newHelpServer(80, 24)
	s.sess.activeWindow().zoomed = true
	p, _ := attachTestDropdownPane(t, s, "DROP-DOWN-HELLO")
	s.sess.dropdown.open = true
	s.broadcast()

	if c.frame == nil {
		t.Fatal("expected frame after broadcast")
	}
	f := *c.frame
	outer, inner := s.dropdownRects()

	// 3-sided top-attached drawer: left & right borders start at Y=0, bottom corners at Y=outer.Bottom()-1.
	if got := cellAt(f, outer.X, 0).Ch; got != '│' {
		t.Fatalf("left border at (%d,0) = %q, want '│'", outer.X, got)
	}
	if got := cellAt(f, outer.Right()-1, 0).Ch; got != '│' {
		t.Fatalf("right border at (%d,0) = %q, want '│'", outer.Right()-1, got)
	}
	if got := cellAt(f, outer.X, outer.Bottom()-1).Ch; got != '└' {
		t.Fatalf("bottom-left corner = %q, want '└'", got)
	}
	if got := cellAt(f, outer.Right()-1, outer.Bottom()-1).Ch; got != '┘' {
		t.Fatalf("bottom-right corner = %q, want '┘'", got)
	}
	if text := frameText(f); !strings.Contains(text, "DROP-DOWN-HELLO") || !strings.Contains(text, "Drop-down") {
		t.Fatalf("frame missing drop-down content or label:\n%s", text)
	}

	// Hit targets must expose ONLY the drop-down inner rect and hide splitters/[+],
	// while preserving status-bar window tabs so mouse tab clicks can switch windows.
	if len(f.Panes) != 1 || f.Panes[0].ID != p.id ||
		f.Panes[0].X != inner.X || f.Panes[0].Y != inner.Y || f.Panes[0].W != inner.W || f.Panes[0].H != inner.H {
		t.Fatalf("frame.Panes = %+v, want single dropdown inner rect %+v", f.Panes, inner)
	}
	if len(f.Splitters) != 0 || f.HasNewWindowButton {
		t.Fatalf("dropdown frame leaked background hit targets: splitters=%d newWin=%v",
			len(f.Splitters), f.HasNewWindowButton)
	}
	if len(f.Tabs) != len(s.sess.windows.ordered) {
		t.Fatalf("dropdown frame tabs = %d, want %d", len(f.Tabs), len(s.sess.windows.ordered))
	}
	if !f.CursorVisible || f.CursorX < inner.X || f.CursorX >= inner.Right() || f.CursorY < inner.Y || f.CursorY >= inner.Bottom() {
		t.Fatalf("cursor (%d,%d, visible=%v) outside dropdown inner rect %+v", f.CursorX, f.CursorY, f.CursorVisible, inner)
	}
}

func TestDropdownModalFocusIsolation(t *testing.T) {
	s, c := newHelpServer(80, 24)
	// Wire a second window so window switching would be observable if not blocked.
	w1Pane := &pane{id: 99, vt: vt10x.New(vt10x.WithSize(80, 23))}
	s.sess.panes[99] = w1Pane
	s.sess.windows.insert(1, &window{tree: layout.New(99), activePane: 99, name: "win1"})

	basePtmx, err := os.CreateTemp(t.TempDir(), "base-ptmx")
	if err != nil {
		t.Fatal(err)
	}
	defer basePtmx.Close()
	s.sess.activePane().ptmx = basePtmx

	_, dropPtmx := attachTestDropdownPane(t, s, "line one\r\nline two\r\nline three")
	s.sess.dropdown.open = true
	s.broadcast()

	// Typing and bracketed paste go to the drop-down pane, never the underlying pane.
	s.handleInput(c, []byte("hello"))
	s.handlePaste(c, []byte(" pasted"))
	// Literal Ctrl-a (prefix + Ctrl-a) goes to the drop-down pane.
	s.handleInput(c, []byte{0x01, 0x01})

	if got := readFileString(t, basePtmx); got != "" {
		t.Fatalf("underlying pane received input while dropdown open: %q", got)
	}
	if got := readFileString(t, dropPtmx); got != "hello pasted\x01" {
		t.Fatalf("dropdown pane received %q, want %q", got, "hello pasted\x01")
	}

	// Non-switching window/pane/layout prefix commands are blocked while open.
	origWin := s.activeWindow()
	origActivePane := origWin.activePane
	origPaneCount := origWin.tree.Len()
	for _, seq := range []string{"c", "|", "-", "q", "m", "x", "z", "f", "L", "S", "\x1b[1;2C", "\x1b[1;2D"} {
		fireBinding(s, c, seq)
	}
	if s.activeWindow() != origWin || origWin.activePane != origActivePane || origWin.tree.Len() != origPaneCount {
		t.Fatalf("blocked prefix command modified underlying window state")
	}
	if origWin.zoomed || origWin.frozen || c.displayPanesOpen || c.paneMove != nil || c.menu != menuNone {
		t.Fatalf("blocked prefix command mutated zoom/freeze/overlays: zoom=%v freeze=%v panes=%v move=%v menu=%v",
			origWin.zoomed, origWin.frozen, c.displayPanesOpen, c.paneMove != nil, c.menu)
	}

	// Non-switching pointer actions targeting underlying panes/splitters/tabs are swallowed,
	// and clicking inside the drop-down panel (inner or border) keeps it open.
	outer, inner := s.dropdownRects()
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionFocus{X: inner.X, Y: inner.Y}})
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionFocus{X: outer.X, Y: outer.Bottom() - 1}})
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionNewWindow{}})
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionTogglePaneZoom{PaneID: 1}})
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionDragStart{Splitter: 0}})
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionWindowDragStart{Index: 0, Slot: 1}})
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionSelectStart{X: 0, Y: 15}}) // outside dropdown
	if !s.dropdownOpen() || s.activeWindow() != origWin || origWin.activePane != origActivePane || origWin.zoomed || c.drag != nil || c.windowDrag != nil || c.selection != nil {
		t.Fatalf("pointer actions affected underlying state or started out-of-bounds selection")
	}

	// Mouse selection INSIDE the drop-down panel works, and hiding drops it.
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionSelectStart{X: inner.X, Y: inner.Y}})
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionSelectUpdate{X: inner.X + 3, Y: inner.Y}})
	if c.selection == nil || c.selection.paneID != s.sess.dropdown.pane.id {
		t.Fatalf("expected mouse selection on dropdown pane, got %+v", c.selection)
	}
	// Copy selected text with Ctrl-Y, then paste into dropdown with Ctrl-a ].
	s.handleInput(c, []byte{0x19})
	if c.selection != nil {
		t.Fatal("copy key did not clear dropdown selection")
	}
	if len(s.pasteHistory) == 0 || s.pasteHistory[0] != "line" {
		t.Fatalf("pasteHistory = %q, want [\"line\"]", s.pasteHistory)
	}
	fireBinding(s, c, "]")
	if got := readFileString(t, dropPtmx); !strings.HasSuffix(got, "line") {
		t.Fatalf("prefix+] did not paste into dropdown pane, got %q", got)
	}

	// Wheel-up enters copy mode scoped to the dropdown pane; clicks inside the dropdown panel
	// (including its border) keep dropdown copy mode open.
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionWheel{Delta: -1}})
	if st := s.focusedCopyMode(c); st == nil || st.paneID != s.sess.dropdown.pane.id {
		t.Fatalf("wheel-up did not open copy mode on dropdown pane: %+v", st)
	}
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionFocus{X: inner.X, Y: inner.Y}})
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionFocus{X: outer.X, Y: outer.Bottom() - 1}})
	if s.focusedCopyMode(c) == nil || !s.dropdownOpen() {
		t.Fatal("click inside dropdown panel should not dismiss dropdown copy mode")
	}
	// Leave copy mode, then verify allowed menus (help, settings) open and close cleanly.
	s.handleInput(c, []byte("q"))
	if s.focusedCopyMode(c) != nil {
		t.Fatal("q did not close copy mode")
	}
	fireBinding(s, c, "?")
	if c.menu != menuHelp {
		t.Fatal("prefix+? should work while dropdown is open")
	}
	s.handleInput(c, []byte("q"))
	fireBinding(s, c, "s")
	if c.menu != menuSettings {
		t.Fatal("prefix+s should work while dropdown is open")
	}
	s.handleInput(c, []byte("q"))

	// Toggle back to hide; dropdown stays alive and typing returns to underlying pane.
	fireBinding(s, c, "`")
	if s.dropdownOpen() {
		t.Fatal("prefix+` did not hide dropdown")
	}
	if s.sess.dropdown.pane == nil {
		t.Fatal("hiding dropdown should keep its pane alive")
	}
	s.handleInput(c, []byte("back"))
	if got := readFileString(t, basePtmx); got != "back" {
		t.Fatalf("underlying pane got %q after hide, want %q", got, "back")
	}
}

func TestDropdownWindowSwitchHidesPanel(t *testing.T) {
	s, c := newHelpServer(80, 24)
	peer := newHelpClient()
	s.clients[peer] = struct{}{}

	w0 := s.activeWindow()
	w0Ptmx, err := os.CreateTemp(t.TempDir(), "w0-ptmx")
	if err != nil {
		t.Fatal(err)
	}
	defer w0Ptmx.Close()
	s.sess.panes[w0.activePane].ptmx = w0Ptmx

	w1Ptmx, err := os.CreateTemp(t.TempDir(), "w1-ptmx")
	if err != nil {
		t.Fatal(err)
	}
	defer w1Ptmx.Close()
	w1Pane := &pane{id: 99, ptmx: w1Ptmx, vt: vt10x.New(vt10x.WithSize(80, 23))}
	s.sess.panes[99] = w1Pane
	w1 := &window{tree: layout.New(99), activePane: 99, name: "win1"}
	s.sess.windows.insert(1, w1)

	dropPane, _ := attachTestDropdownPane(t, s, "drop-content")
	reopen := func() {
		t.Helper()
		s.sess.dropdown.open = true
		s.needFull = true
		s.broadcast()
		if !s.dropdownOpen() {
			t.Fatal("expected dropdown to be open")
		}
	}

	// Keyboard: Ctrl-a n (structured KeyEvent) switches to window 1, hides dropdown,
	// keeps pane alive, and routes subsequent typing to window 1.
	reopen()
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'a', Mods: protocol.ModCtrl}})
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'n'}})
	if s.dropdownOpen() {
		t.Fatal("Ctrl-a n should hide dropdown after switching window")
	}
	if s.activeWindow() != w1 {
		t.Fatalf("active window after Ctrl-a n = %v, want win1", s.activeWindow())
	}
	if s.sess.dropdown.pane != dropPane {
		t.Fatal("switching window must keep dropdown pane alive")
	}
	if strings.Contains(frameText(*c.frame), "Drop-down") || strings.Contains(frameText(*peer.frame), "Drop-down") {
		t.Fatal("dropdown still rendered on client or peer after window switch")
	}
	s.handleInput(c, []byte("to-w1"))
	if got := readFileString(t, w1Ptmx); got != "to-w1" {
		t.Fatalf("win1 got %q after switch, want %q", got, "to-w1")
	}

	// Keyboard: Ctrl-a p switches back to window 0 and hides dropdown.
	reopen()
	s.handleInput(c, []byte{0x01, 'p'})
	if s.dropdownOpen() || s.activeWindow() != w0 {
		t.Fatalf("Ctrl-a p: open=%v win=%v, want closed + win0", s.dropdownOpen(), s.activeWindow())
	}

	// Keyboard: Ctrl-a l switches to last window (window 1) and hides dropdown.
	reopen()
	s.handleInput(c, []byte{0x01, 'l'})
	if s.dropdownOpen() || s.activeWindow() != w1 {
		t.Fatalf("Ctrl-a l: open=%v win=%v, want closed + win1", s.dropdownOpen(), s.activeWindow())
	}

	// Keyboard: Ctrl-a 0 jumps to window 0 and hides dropdown.
	reopen()
	s.handleInput(c, []byte{0x01, '0'})
	if s.dropdownOpen() || s.activeWindow() != w0 {
		t.Fatalf("Ctrl-a 0: open=%v win=%v, want closed + win0", s.dropdownOpen(), s.activeWindow())
	}

	// Keyboard: Ctrl-a 0 on already-active window 0 hides dropdown and returns focus to window 0.
	reopen()
	s.handleInput(c, []byte{0x01, '0'})
	if s.dropdownOpen() || s.activeWindow() != w0 {
		t.Fatalf("Ctrl-a 0 on active window: open=%v win=%v, want closed + win0", s.dropdownOpen(), s.activeWindow())
	}

	// Keyboard: invalid window number keeps dropdown open.
	reopen()
	s.handleInput(c, []byte{0x01, '9'})
	if !s.dropdownOpen() || s.activeWindow() != w0 {
		t.Fatalf("Ctrl-a 9 (invalid): open=%v win=%v, want open + win0", s.dropdownOpen(), s.activeWindow())
	}

	// Mouse tab click (ActionSelectWindow) switches window, hides dropdown, and
	// clears dropdown mouse selection while preserving peer dropdown copy mode
	// for when the dropdown reopens.
	_, inner := s.dropdownRects()
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionSelectStart{X: inner.X, Y: inner.Y}})
	s.handleClientMessage(clientMsg{cli: peer, msg: protocol.ActionWheel{Delta: -1}})
	if c.selection == nil || s.focusedCopyMode(peer) == nil {
		t.Fatalf("expected active selection and peer copy mode before switch")
	}
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionSelectWindow{Index: 1}})
	if s.dropdownOpen() || s.activeWindow() != w1 {
		t.Fatalf("ActionSelectWindow(1): open=%v win=%v, want closed + win1", s.dropdownOpen(), s.activeWindow())
	}
	if c.selection != nil {
		t.Fatal("dropdown selection was not cleared on window switch")
	}
	if peer.copyModeFor(dropPane.id) == nil || s.focusedCopyMode(peer) != nil {
		t.Fatal("peer dropdown copy mode should stay suspended while dropdown is folded")
	}

	// Mouse tab click on already-active window also hides dropdown; invalid index does not.
	reopen()
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionSelectWindow{Index: 99}})
	if !s.dropdownOpen() || s.activeWindow() != w1 {
		t.Fatalf("ActionSelectWindow(99): open=%v win=%v, want open + win1", s.dropdownOpen(), s.activeWindow())
	}
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionSelectWindow{Index: 1}})
	if s.dropdownOpen() || s.activeWindow() != w1 {
		t.Fatalf("ActionSelectWindow(1) on active window: open=%v win=%v, want closed + win1", s.dropdownOpen(), s.activeWindow())
	}

	// Protocol ActionNextWindow / ActionPrevWindow also switch and hide dropdown.
	reopen()
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionPrevWindow{}})
	if s.dropdownOpen() || s.activeWindow() != w0 {
		t.Fatalf("ActionPrevWindow: open=%v win=%v, want closed + win0", s.dropdownOpen(), s.activeWindow())
	}
	reopen()
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionNextWindow{}})
	if s.dropdownOpen() || s.activeWindow() != w1 {
		t.Fatalf("ActionNextWindow: open=%v win=%v, want closed + win1", s.dropdownOpen(), s.activeWindow())
	}

	// Multi-digit window goto: add window 10 so "1" is ambiguous; Esc keeps
	// dropdown open, while "1" then "0" switches to window 10 and hides dropdown.
	w10Pane := &pane{id: 100, vt: vt10x.New(vt10x.WithSize(80, 23))}
	s.sess.panes[100] = w10Pane
	w10 := &window{tree: layout.New(100), activePane: 100, name: "win10"}
	s.sess.windows.insert(10, w10)
	s.selectWindow(0)
	reopen()
	s.handleInput(c, []byte{0x01, '1'})
	if !c.windowGotoOpen || !s.dropdownOpen() {
		t.Fatalf("ambiguous Ctrl-a 1 should stay open awaiting second digit: goto=%v dropdown=%v", c.windowGotoOpen, s.dropdownOpen())
	}
	s.handleInput(c, []byte{0x1b})
	if c.windowGotoOpen || !s.dropdownOpen() || s.activeWindow() != w0 {
		t.Fatalf("Esc during window goto should cancel without hiding dropdown: goto=%v dropdown=%v win=%v", c.windowGotoOpen, s.dropdownOpen(), s.activeWindow())
	}
	s.handleInput(c, []byte{0x01, '1'})
	s.handleInput(c, []byte{'0'})
	if s.dropdownOpen() || s.activeWindow() != w10 {
		t.Fatalf("Ctrl-a 1 0: open=%v win=%v, want closed + win10", s.dropdownOpen(), s.activeWindow())
	}

	// Frozen windows: switching away from a frozen window or onto a frozen window
	// hides the dropdown cleanly.
	w0.frozen = true
	s.selectWindow(0)
	reopen()
	s.handleInput(c, []byte{0x01, 'n'})
	if s.dropdownOpen() || s.activeWindow() != w1 || !w0.frozen {
		t.Fatalf("switch off frozen window: open=%v win=%v w0.frozen=%v", s.dropdownOpen(), s.activeWindow(), w0.frozen)
	}
	reopen()
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionSelectWindow{Index: 0}})
	if s.dropdownOpen() || s.activeWindow() != w0 || !w0.frozen {
		t.Fatalf("switch onto frozen window: open=%v win=%v w0.frozen=%v", s.dropdownOpen(), s.activeWindow(), w0.frozen)
	}
}

func TestDropdownNoOpWindowSwitchKeepsPanelOpen(t *testing.T) {
	s, c := newHelpServer(80, 24)
	attachTestDropdownPane(t, s, "only-one-window")
	s.sess.dropdown.open = true
	s.broadcast()

	// With only one window and no last window, n / p / l cannot switch and must
	// leave the drop-down panel open.
	for _, seq := range []string{"n", "p", "l"} {
		fireBinding(s, c, seq)
		if !s.dropdownOpen() {
			t.Fatalf("prefix+%s with single window should not hide dropdown", seq)
		}
	}
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionNextWindow{}})
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionPrevWindow{}})
	if !s.dropdownOpen() {
		t.Fatal("ActionNextWindow/ActionPrevWindow with single window should not hide dropdown")
	}
}

func TestDropdownSettingsResizeLive(t *testing.T) {
	s, c := newHelpServer(100, 40)
	p, _ := attachTestDropdownPane(t, s, "resize-check")
	s.sess.dropdown.open = true
	s.relayout()
	s.broadcast()

	origOuter, origInner := s.dropdownRects()
	if origOuter.H != 12 || origOuter.X != 10 {
		t.Fatalf("default 100x40 dropdown outer = %+v, want X=10 H=12", origOuter)
	}

	// Open settings, jump to Height, increase from 30% -> 40%, then Side margin 10% -> 15%.
	fireBinding(s, c, "s")
	c.settingsCursor = settingCursorIndex(t, settingDropdownHeight)
	s.settingsAdjust(c, 1) // 30% -> 40%
	c.settingsCursor = settingCursorIndex(t, settingDropdownMargin)
	s.settingsAdjust(c, 1) // 10% -> 15%
	s.closeSettings(c)

	newOuter, newInner := s.dropdownRects()
	if newOuter.H <= origOuter.H || newOuter.X <= origOuter.X {
		t.Fatalf("expected larger height and margin after settings adjust: before=%+v after=%+v", origOuter, newOuter)
	}
	cols, rows := p.vt.Size()
	if cols != newInner.W || rows != newInner.H {
		t.Fatalf("dropdown VT size = %dx%d, want %dx%d (was %dx%d)", cols, rows, newInner.W, newInner.H, origInner.W, origInner.H)
	}
}

func TestDropdownOverFrozenWindow(t *testing.T) {
	s, c := newHelpServer(80, 24)
	s.activeWindow().frozen = true
	_, dropPtmx := attachTestDropdownPane(t, s, "dropdown-over-frozen")

	// prefix+` is allowed on a frozen window.
	fireBinding(s, c, "`")
	if !s.dropdownOpen() {
		t.Fatal("prefix+` did not open dropdown over frozen window")
	}
	// Typing, paste, wheel copy mode, and mouse selection all work on the dropdown pane.
	s.handleInput(c, []byte("ok"))
	s.handlePaste(c, []byte("!"))
	if got := readFileString(t, dropPtmx); got != "ok!" {
		t.Fatalf("dropdown over frozen window received %q, want %q", got, "ok!")
	}
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionWheel{Delta: -1}})
	if s.focusedCopyMode(c) == nil {
		t.Fatal("wheel-up did not open copy mode on dropdown over frozen window")
	}
	// Underlying window remains frozen.
	if !s.activeWindow().frozen {
		t.Fatal("opening dropdown thawed underlying frozen window")
	}
}

func TestDropdownMultiClientSessionWide(t *testing.T) {
	s, c1 := newHelpServer(80, 24)
	c2 := newHelpClient()
	s.clients[c2] = struct{}{}
	c2.openOverlay(overlayPaneNumbers)
	attachTestDropdownPane(t, s, "shared-dropdown")

	fireBinding(s, c1, "`")
	if !s.dropdownOpen() {
		t.Fatal("client 1 failed to open dropdown")
	}
	if c2.displayPanesOpen {
		t.Fatal("opening dropdown should clear peer client's transient overlays")
	}
	if c1.frame == nil || c2.frame == nil {
		t.Fatal("broadcast did not render frames for both clients")
	}
	if !strings.Contains(frameText(*c1.frame), "shared-dropdown") || !strings.Contains(frameText(*c2.frame), "shared-dropdown") {
		t.Fatal("dropdown visibility should be shared across attached clients")
	}

	fireBinding(s, c2, "`")
	if s.dropdownOpen() {
		t.Fatal("client 2 failed to hide shared dropdown")
	}
	if strings.Contains(frameText(*c1.frame), "shared-dropdown") {
		t.Fatal("hiding dropdown from client 2 did not hide it on client 1")
	}
}

func TestDropdownShellExitHidesWithoutShutdown(t *testing.T) {
	s, _ := newHelpServer(80, 24)
	p, _ := attachTestDropdownPane(t, s, "bye")
	s.sess.dropdown.open = true
	s.broadcast()

	if shutdown := s.handlePaneExit(p.id); shutdown {
		t.Fatal("dropdown pane exit must not shut down the session")
	}
	if s.dropdownOpen() || s.sess.dropdown.pane != nil {
		t.Fatalf("dropdown state not cleared on pane exit: open=%v pane=%v", s.sess.dropdown.open, s.sess.dropdown.pane)
	}
	if _, exists := s.sess.panes[p.id]; exists {
		t.Fatal("exited dropdown pane still in session.panes")
	}
}

func TestDropdownPaneSwitchHidesPanel(t *testing.T) {
	s, c := newHelpServer(80, 24)
	peer := newHelpClient()
	s.clients[peer] = struct{}{}

	w := s.activeWindow()
	p1ID, p2ID := 1, 2
	p1Ptmx, err := os.CreateTemp(t.TempDir(), "p1-ptmx")
	if err != nil {
		t.Fatal(err)
	}
	defer p1Ptmx.Close()
	s.sess.panes[p1ID].ptmx = p1Ptmx

	p2Ptmx, err := os.CreateTemp(t.TempDir(), "p2-ptmx")
	if err != nil {
		t.Fatal(err)
	}
	defer p2Ptmx.Close()
	p2 := s.sess.panes[p2ID]
	p2.ptmx = p2Ptmx
	w.activePane = p1ID
	s.relayout()

	dropPane, _ := attachTestDropdownPane(t, s, "drop-content")
	reopen := func() {
		t.Helper()
		s.sess.dropdown.open = true
		s.needFull = true
		s.broadcast()
		if !s.dropdownOpen() {
			t.Fatal("expected dropdown to be open")
		}
	}

	// Single-pane window: Ctrl-a o folds the drop-down (acting like Ctrl-a `) and returns focus to its pane.
	soloPtmx, err := os.CreateTemp(t.TempDir(), "solo-ptmx")
	if err != nil {
		t.Fatal(err)
	}
	defer soloPtmx.Close()
	soloID := 99
	soloPane := &pane{id: soloID, ptmx: soloPtmx, vt: vt10x.New(vt10x.WithSize(80, 23))}
	s.sess.panes[soloID] = soloPane
	soloWin := &window{tree: layout.New(soloID), activePane: soloID, name: "solo"}
	s.sess.windows.insert(1, soloWin)
	s.sess.windows.activate(soloWin)
	reopen()
	s.handleInput(c, []byte{0x01, 'o'})
	if s.dropdownOpen() || soloWin.activePane != soloID || s.sess.dropdown.pane != dropPane {
		t.Fatalf("Ctrl-a o on single pane: open=%v active=%d dropdownPane=%v", s.dropdownOpen(), soloWin.activePane, s.sess.dropdown.pane)
	}
	s.handleInput(c, []byte("solo"))
	if got := readFileString(t, soloPtmx); got != "solo" {
		t.Fatalf("solo pane got %q after single-pane Ctrl-a o, want %q", got, "solo")
	}

	// Switch back to the 2-pane window (pane 1 and pane 2).
	s.sess.windows.activate(w)
	w.activePane = p1ID

	// Structured KeyEvent Ctrl-a o folds dropdown, switches to pane 2, hides dropdown on peer,
	// clears dropdown selection, keeps peer dropdown copy mode suspended, and routes typing to pane 2.
	reopen()
	_, inner := s.dropdownRects()
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionSelectStart{X: inner.X, Y: inner.Y}})
	s.handleClientMessage(clientMsg{cli: peer, msg: protocol.ActionWheel{Delta: -1}})
	if c.selection == nil || s.focusedCopyMode(peer) == nil {
		t.Fatal("expected dropdown selection and peer copy mode before pane switch")
	}
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'a', Mods: protocol.ModCtrl}})
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'o'}})
	if s.dropdownOpen() {
		t.Fatal("Ctrl-a o did not fold dropdown")
	}
	if w.activePane != p2ID {
		t.Fatalf("activePane after Ctrl-a o = %d, want %d", w.activePane, p2ID)
	}
	if s.sess.dropdown.pane != dropPane {
		t.Fatal("Ctrl-a o must keep dropdown shell alive")
	}
	if c.selection != nil {
		t.Fatalf("dropdown selection survived Ctrl-a o: sel=%v", c.selection)
	}
	if peer.copyModeFor(dropPane.id) == nil || s.focusedCopyMode(peer) != nil {
		t.Fatalf("peer dropdown copy mode should stay suspended after Ctrl-a o: %+v", peer.copyModes)
	}
	if strings.Contains(frameText(*c.frame), "Drop-down") || strings.Contains(frameText(*peer.frame), "Drop-down") {
		t.Fatal("dropdown still rendered on client or peer after Ctrl-a o")
	}
	s.handleInput(c, []byte("to-p2"))
	if got := readFileString(t, p2Ptmx); got != "to-p2" {
		t.Fatalf("pane 2 got %q after Ctrl-a o, want %q", got, "to-p2")
	}

	// Protocol ActionCyclePane also folds dropdown and switches back to pane 1.
	reopen()
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionCyclePane{}})
	if s.dropdownOpen() || w.activePane != p1ID {
		t.Fatalf("ActionCyclePane: open=%v active=%d, want closed + %d", s.dropdownOpen(), w.activePane, p1ID)
	}

	// Zoomed window: Ctrl-a o folds dropdown, switches to pane 2, and resizes zoomed pane 2.
	w.zoomed = true
	s.relayout()
	reopen()
	s.handleInput(c, []byte{0x01, 'o'})
	if s.dropdownOpen() || w.activePane != p2ID || !w.zoomed {
		t.Fatalf("Ctrl-a o on zoomed window: open=%v active=%d zoomed=%v", s.dropdownOpen(), w.activePane, w.zoomed)
	}
	_, zoomInner := zoomRects(80, 23)
	if cols, rows := p2.vt.Size(); cols != zoomInner.W || rows != zoomInner.H {
		t.Fatalf("zoomed pane 2 size = %dx%d, want %dx%d", cols, rows, zoomInner.W, zoomInner.H)
	}
	w.zoomed = false
	s.relayout()

	// Frozen window: Ctrl-a o and ActionCyclePane do not mutate the frozen window.
	w.frozen = true
	reopen()
	s.handleInput(c, []byte{0x01, 'o'})
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionCyclePane{}})
	if !s.dropdownOpen() || w.activePane != p2ID || !w.frozen {
		t.Fatalf("frozen window mutated by pane switch: open=%v active=%d frozen=%v", s.dropdownOpen(), w.activePane, w.frozen)
	}
}

func TestDropdownMouseClickPaneFoldsAndFocuses(t *testing.T) {
	s, c := newHelpServer(80, 24)
	peer := newHelpClient()
	s.clients[peer] = struct{}{}

	w := s.activeWindow()
	p1ID, p2ID := 1, 2
	p1Ptmx, err := os.CreateTemp(t.TempDir(), "p1-ptmx")
	if err != nil {
		t.Fatal(err)
	}
	defer p1Ptmx.Close()
	s.sess.panes[p1ID].ptmx = p1Ptmx

	p2Ptmx, err := os.CreateTemp(t.TempDir(), "p2-ptmx")
	if err != nil {
		t.Fatal(err)
	}
	defer p2Ptmx.Close()
	s.sess.panes[p2ID].ptmx = p2Ptmx
	w.activePane = p1ID
	s.relayout()

	dropPane, _ := attachTestDropdownPane(t, s, "drop-click")
	reopen := func() {
		t.Helper()
		s.sess.dropdown.open = true
		s.needFull = true
		s.broadcast()
		if !s.dropdownOpen() {
			t.Fatal("expected dropdown to be open")
		}
	}

	outer, inner := s.dropdownRects()
	rects := s.windowPaneRects()
	r1, r2 := rects[p1ID], rects[p2ID]
	splitterX := r1.Right()
	belowY := outer.Bottom() + 2

	// Clicking inside dropdown inner, on its border, or on the exposed splitter keeps dropdown open.
	reopen()
	for _, pt := range [][2]int{
		{inner.X + 1, inner.Y + 1},
		{outer.X, outer.Y},
		{outer.Right() - 1, outer.Bottom() - 1},
		{outer.X + 2, outer.Bottom() - 1},
		{splitterX, belowY},
	} {
		s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionFocus{X: pt[0], Y: pt[1]}})
		if !s.dropdownOpen() || w.activePane != p1ID {
			t.Fatalf("click at %v should keep dropdown open and activePane=%d: open=%v active=%d",
				pt, p1ID, s.dropdownOpen(), w.activePane)
		}
	}

	// Clicking exposed inactive pane 2 folds dropdown, focuses pane 2, keeps dropdown alive,
	// clears dropdown selection and peer copy mode, and routes typing to pane 2.
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionSelectStart{X: inner.X, Y: inner.Y}})
	s.handleClientMessage(clientMsg{cli: peer, msg: protocol.ActionWheel{Delta: -1}})
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionFocus{X: r2.X + 2, Y: belowY}})
	if s.dropdownOpen() || w.activePane != p2ID || s.sess.dropdown.pane != dropPane {
		t.Fatalf("click pane 2: open=%v active=%d dropPane=%v", s.dropdownOpen(), w.activePane, s.sess.dropdown.pane)
	}
	if c.selection != nil {
		t.Fatalf("dropdown selection survived click on pane 2: sel=%v", c.selection)
	}
	if peer.copyModeFor(dropPane.id) == nil || s.focusedCopyMode(peer) != nil {
		t.Fatalf("peer dropdown copy mode should stay suspended after click on pane 2: %+v", peer.copyModes)
	}
	if strings.Contains(frameText(*c.frame), "Drop-down") || strings.Contains(frameText(*peer.frame), "Drop-down") {
		t.Fatal("dropdown still rendered after mouse click on pane 2")
	}
	s.handleInput(c, []byte("click-p2"))
	if got := readFileString(t, p2Ptmx); got != "click-p2" {
		t.Fatalf("pane 2 got %q after click, want %q", got, "click-p2")
	}

	// Clicking exposed already-active pane 2 also folds dropdown and returns focus to pane 2.
	reopen()
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionFocus{X: r2.X + 2, Y: belowY}})
	if s.dropdownOpen() || w.activePane != p2ID {
		t.Fatalf("click already-active pane 2: open=%v active=%d", s.dropdownOpen(), w.activePane)
	}
	s.handleInput(c, []byte("!"))
	if got := readFileString(t, p2Ptmx); got != "click-p2!" {
		t.Fatalf("pane 2 got %q after re-click, want %q", got, "click-p2!")
	}

	// Clicking exposed pane 1 while local client is in dropdown copy mode folds
	// dropdown, focuses pane 1 live, and keeps dropdown copy mode suspended until
	// the dropdown is reopened.
	reopen()
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionWheel{Delta: -1}})
	if s.focusedCopyMode(c) == nil {
		t.Fatal("expected dropdown copy mode to be open")
	}
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionFocus{X: r1.X + 2, Y: belowY}})
	if s.dropdownOpen() || w.activePane != p1ID || s.focusedCopyMode(c) != nil || c.copyModeFor(dropPane.id) == nil {
		t.Fatalf("click pane 1 from dropdown copy mode: open=%v active=%d focusedCopy=%v dropCopy=%v",
			s.dropdownOpen(), w.activePane, s.focusedCopyMode(c), c.copyModeFor(dropPane.id))
	}
	s.handleInput(c, []byte("from-copy"))
	if got := readFileString(t, p1Ptmx); got != "from-copy" {
		t.Fatalf("pane 1 got %q after click from copy mode, want %q", got, "from-copy")
	}
	reopen()
	if s.focusedCopyMode(c) == nil || s.focusedCopyMode(c).paneID != dropPane.id {
		t.Fatal("reopening dropdown did not resume its copy mode")
	}
	s.handleInput(c, []byte("q"))
	if c.copyModeFor(dropPane.id) != nil {
		t.Fatal("q while focused on dropdown did not close dropdown copy mode")
	}

	// Zoomed window: clicking inside the exposed zoomed pane folds dropdown and keeps zoom;
	// clicking the 2% margin outside the zoomed pane keeps dropdown open.
	w.zoomed = true
	s.relayout()
	reopen()
	_, zoomInner := zoomRects(80, 23)
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionFocus{X: 0, Y: belowY}})
	if !s.dropdownOpen() || w.activePane != p1ID || !w.zoomed {
		t.Fatalf("click outside zoomed inner rect should keep dropdown open: open=%v active=%d zoomed=%v", s.dropdownOpen(), w.activePane, w.zoomed)
	}
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionFocus{X: zoomInner.X + 5, Y: belowY}})
	if s.dropdownOpen() || w.activePane != p1ID || !w.zoomed {
		t.Fatalf("click exposed zoomed pane: open=%v active=%d zoomed=%v", s.dropdownOpen(), w.activePane, w.zoomed)
	}
	w.zoomed = false
	s.relayout()

	// Frozen window: clicking exposed pane 2 does not fold or change activePane.
	w.frozen = true
	reopen()
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionFocus{X: r2.X + 2, Y: belowY}})
	if !s.dropdownOpen() || w.activePane != p1ID || !w.frozen {
		t.Fatalf("click on frozen window mutated state: open=%v active=%d frozen=%v", s.dropdownOpen(), w.activePane, w.frozen)
	}
}

func TestDropdownPersistsAcrossWindowsAndIgnoresShutdown(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("/bin/sh unavailable")
	}
	t.Setenv("SHELL", "/bin/sh")
	dir := filepath.Join(t.TempDir(), "sock")
	t.Setenv("QMM_CONFIG", filepath.Join(dir, "config.toml"))
	sock := filepath.Join(dir, "default")

	errCh := make(chan error, 1)
	go func() {
		errCh <- Run(Config{SocketDir: dir})
	}()
	waitSocket(t, sock)

	tc := dial(t, sock, 80, 24)
	defer tc.conn.Close()
	_ = tc.recv() // Welcome
	_ = tc.recvFrame()

	// Open drop-down panel on window 0 and echo a unique marker into its shell.
	_ = tc.codec.Send(protocol.Input{Data: []byte{0x01, '`'}})
	tc.waitForFrame(func(f protocol.Frame) bool {
		return strings.Contains(frameText(f), "Drop-down")
	})
	_ = tc.codec.Send(protocol.Input{Data: []byte("echo DROPDOWN_PERSIST_OK\n")})
	tc.waitForFrame(func(f protocol.Frame) bool {
		return strings.Contains(frameText(f), "DROPDOWN_PERSIST_OK")
	})

	// Hide, create window 1, reopen drop-down -> previous output must still be there.
	_ = tc.codec.Send(protocol.Input{Data: []byte{0x01, '`'}})
	tc.waitForFrame(func(f protocol.Frame) bool {
		return !strings.Contains(frameText(f), "Drop-down")
	})
	_ = tc.codec.Send(protocol.Input{Data: []byte{0x01, 'c'}})
	tc.waitForFrame(func(f protocol.Frame) bool {
		return len(f.Tabs) == 2
	})
	_ = tc.codec.Send(protocol.Input{Data: []byte{0x01, '`'}})
	tc.waitForFrame(func(f protocol.Frame) bool {
		txt := frameText(f)
		return strings.Contains(txt, "Drop-down") && strings.Contains(txt, "DROPDOWN_PERSIST_OK") && len(f.Tabs) == 2
	})

	// Switching windows via keyboard while drop-down is open hides the panel and switches to window 0.
	_ = tc.codec.Send(protocol.Input{Data: []byte{0x01, 'p'}})
	tc.waitForFrame(func(f protocol.Frame) bool {
		return !strings.Contains(frameText(f), "Drop-down") && len(f.Tabs) == 2 && f.Tabs[0].Active
	})

	// Reopen drop-down on window 0, then switch to window 1 via mouse tab click (ActionSelectWindow).
	_ = tc.codec.Send(protocol.Input{Data: []byte{0x01, '`'}})
	tc.waitForFrame(func(f protocol.Frame) bool {
		txt := frameText(f)
		return strings.Contains(txt, "Drop-down") && strings.Contains(txt, "DROPDOWN_PERSIST_OK") && len(f.Tabs) == 2
	})
	_ = tc.codec.Send(protocol.ActionSelectWindow{Index: 1})
	tc.waitForFrame(func(f protocol.Frame) bool {
		return !strings.Contains(frameText(f), "Drop-down") && len(f.Tabs) == 2 && f.Tabs[1].Active
	})

	// Split window 1 into 2 panes, reopen drop-down, then press Ctrl-a o to fold and switch panes,
	// and reopen again to fold and focus the other pane via mouse click (ActionFocus).
	_ = tc.codec.Send(protocol.Input{Data: []byte{0x01, '|'}})
	splitFrame := tc.waitForFrame(func(f protocol.Frame) bool {
		return len(f.Panes) == 2
	})
	var leftPane, rightPane protocol.PaneRect
	if splitFrame.Panes[0].X < splitFrame.Panes[1].X {
		leftPane, rightPane = splitFrame.Panes[0], splitFrame.Panes[1]
	} else {
		leftPane, rightPane = splitFrame.Panes[1], splitFrame.Panes[0]
	}
	_ = tc.codec.Send(protocol.Input{Data: []byte{0x01, '`'}})
	tc.waitForFrame(func(f protocol.Frame) bool {
		return strings.Contains(frameText(f), "Drop-down")
	})
	_ = tc.codec.Send(protocol.Input{Data: []byte{0x01, 'o'}})
	tc.waitForFrame(func(f protocol.Frame) bool {
		if strings.Contains(frameText(f), "Drop-down") || len(f.Panes) != 2 {
			return false
		}
		for _, p := range f.Panes {
			if p.ID == leftPane.ID && p.Active {
				return true
			}
		}
		return false
	})
	_ = tc.codec.Send(protocol.Input{Data: []byte{0x01, '`'}})
	tc.waitForFrame(func(f protocol.Frame) bool {
		return strings.Contains(frameText(f), "Drop-down")
	})
	_ = tc.codec.Send(protocol.ActionFocus{X: rightPane.X + 2, Y: 15})
	tc.waitForFrame(func(f protocol.Frame) bool {
		if strings.Contains(frameText(f), "Drop-down") || len(f.Panes) != 2 {
			return false
		}
		for _, p := range f.Panes {
			if p.ID == rightPane.ID && p.Active {
				return true
			}
		}
		return false
	})
	// Exit the extra split pane on window 1 before the shutdown check below.
	_ = tc.codec.Send(protocol.Input{Data: []byte("exit\n")})
	tc.waitForFrame(func(f protocol.Frame) bool {
		return len(f.Panes) == 1
	})

	// Reopen drop-down, start a foreground process inside it, hide it, and exit both regular windows.
	// Server must exit cleanly without blocking on the drop-down process.
	_ = tc.codec.Send(protocol.Input{Data: []byte{0x01, '`'}})
	tc.waitForFrame(func(f protocol.Frame) bool {
		return strings.Contains(frameText(f), "Drop-down")
	})
	_ = tc.codec.Send(protocol.Input{Data: []byte("sleep 300\n")})
	time.Sleep(100 * time.Millisecond)
	_ = tc.codec.Send(protocol.Input{Data: []byte{0x01, '`'}})
	tc.waitForFrame(func(f protocol.Frame) bool {
		return !strings.Contains(frameText(f), "Drop-down")
	})

	// Exit window 1, then exit window 0.
	_ = tc.codec.Send(protocol.Input{Data: []byte("exit\n")})
	tc.waitForFrame(func(f protocol.Frame) bool {
		return len(f.Tabs) == 1
	})
	_ = tc.codec.Send(protocol.Input{Data: []byte("exit\n")})

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("server returned error on shutdown: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not shut down cleanly while drop-down panel was running a process")
	}
}
