package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/demongiggle/qmm/internal/layout"
	"github.com/demongiggle/qmm/internal/protocol"
)

func TestFrozenWindowBlocksInputAndLayoutAcrossClients(t *testing.T) {
	s, c := newMovePaneTestServer(80, 24)
	peer := newHelpClient()
	s.clients[peer] = struct{}{}
	w := s.activeWindow()
	id := w.activePane
	path := filepath.Join(t.TempDir(), "pane-input")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s.sess.panes[id].ptmx = f
	w.zoomed = true
	peer.displayPanesOpen = true
	input := func(c *clientConn, data string) {
		s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte(data)}})
	}
	input(c, "\x01f")
	if !w.frozen || peer.displayPanesOpen || !strings.Contains(frameText(*peer.frame), "Ctrl-A f to thaw") {
		t.Fatal("freeze did not reach peer")
	}
	input(peer, "ignored\x01o\x01z\x01|\x01x\x01]\x01=\x01\x01")
	for _, action := range []any{
		protocol.ActionFocus{X: 50, Y: 1},
		protocol.ActionCyclePane{},
		protocol.ActionToggleZoom{},
		protocol.ActionKillPane{},
		protocol.ActionSplit{},
		protocol.ActionSplitAuto{},
		protocol.ActionResizePane{Direction: protocol.DirRight, Delta: 2},
	} {
		s.handleClientMessage(clientMsg{peer, action})
	}
	if w.activePane != id || !w.zoomed || w.tree.Len() != 2 || peer.menu == menuPasteHistory {
		t.Fatal("frozen window accepted a mutating operation")
	}
	input(peer, "\x01n")
	if s.sess.activeWindow().displayNumber() != 1 {
		t.Fatal("navigation blocked")
	}
	found := false
	for _, tab := range peer.frame.Tabs {
		if tab.Index == 0 && tab.Frozen {
			found = true
		}
	}
	if !found {
		t.Fatal("inactive frozen tab missing")
	}
	if s.sess.movePaneToWindow(3, 0, s.contentRect()) || s.sess.setWindowOrder([]*window{s.activeWindow(), w, s.sess.windowAt(2)}) {
		t.Fatal("inactive frozen window mutated")
	}
	input(peer, "\x01&")
	if peer.confirmOpen || s.shutdownRequested {
		t.Fatal("shutdown accepted while a window was frozen")
	}
	if !peer.frozenWarningOpen {
		t.Fatal("shutdown while a window was frozen did not show the frozen warning")
	}
	if got := frameText(*peer.frame); !strings.Contains(got, "FROZEN WINDOWS") || !strings.Contains(got, "thaw frozen windows before closing the session") {
		t.Fatalf("frozen warning dialog missing shutdown wording:\n%s", got)
	}
	input(peer, "q")
	if peer.frozenWarningOpen {
		t.Fatal("q did not dismiss the frozen warning")
	}
	input(peer, "\x01l")
	input(peer, "\x01fresumed")
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "resumed" || w.frozen {
		t.Fatalf("thawed input = %q, err %v", data, err)
	}
}

func TestFreezeHintFitsNarrowWindow(t *testing.T) {
	s, c := newMovePaneTestServer(minCols, minRows)
	s.activeWindow().name = strings.Repeat("w", 100)
	fireBinding(s, c, "f")
	if got := frameText(*c.frame); !strings.Contains(got, "[F]") || !strings.Contains(got, "Frozen · Ctrl-A f to thaw") {
		t.Fatalf("frozen status at minimum width:\n%s", got)
	}
}

func TestFrozenWindowKeepsSessionBadge(t *testing.T) {
	t.Run("standard width shows full session badge", func(t *testing.T) {
		s, c := newMovePaneTestServer(80, 24)
		s.sess.name = "work"
		fireBinding(s, c, "f")
		got := frameText(*c.frame)
		for _, want := range []string{"[work]", "[F]", "Frozen · Ctrl-A f to thaw"} {
			if !strings.Contains(got, want) {
				t.Fatalf("frozen status missing %q:\n%s", want, got)
			}
		}
	})

	t.Run("long session name truncates without hiding frozen tab indicator", func(t *testing.T) {
		s, c := newMovePaneTestServer(80, 24)
		s.sess.name = strings.Repeat("s", 64)
		fireBinding(s, c, "f")
		got := frameText(*c.frame)
		for _, want := range []string{"[sss", "…", "[F]", "Frozen · Ctrl-A f to thaw"} {
			if !strings.Contains(got, want) {
				t.Fatalf("frozen status missing %q:\n%s", want, got)
			}
		}
	})
}

func TestFreezeCancelsPeerSwapBeforeRelease(t *testing.T) {
	s, c := newMovePaneTestServer(80, 24)
	peer := newHelpClient()
	s.clients[peer] = struct{}{}
	w := s.activeWindow()
	before := w.tree.Compute(s.contentRect())[1]
	preview := protocol.ActionMovePanePreview{PaneID: 1, TargetWindow: protocol.MoveTargetPane, TargetPane: 2}
	s.handleClientMessage(clientMsg{peer, preview})
	if peer.paneMove == nil || !peer.paneMove.hasTarget {
		t.Fatal("missing swap preview")
	}
	fireBinding(s, c, "f")
	s.handleClientMessage(clientMsg{peer, protocol.ActionMovePaneCommit(preview)})
	if peer.paneMove != nil || w.tree.Compute(s.contentRect())[1] != before {
		t.Fatal("peer release changed frozen window")
	}
}

func assertFrozenWarningDialog(t *testing.T, c *clientConn, phrase string) {
	t.Helper()
	if !c.frozenWarningOpen {
		t.Fatal("frozen warning dialog is not open")
	}
	if c.frame == nil {
		t.Fatal("frozen warning dialog did not render a frame")
	}
	f := *c.frame
	text := frameText(f)
	for _, want := range []string{
		"FROZEN WINDOWS",
		"thaw frozen windows before " + phrase,
		"Press Ctrl-a f on the frozen window to thaw it.",
		"q/Esc/Enter: dismiss",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("frozen warning frame missing %q:\n%s", want, text)
		}
	}
	if f.CursorVisible || len(f.Panes) != 0 || len(f.Splitters) != 0 || len(f.Tabs) != 0 || f.HasNewWindowButton {
		t.Error("frozen warning modal should hide session interaction")
	}
}

func TestFrozenWindowSessionActionsShowWarning(t *testing.T) {
	cases := []struct {
		binding string
		phrase  string
	}{
		{"&", "closing the session"},
		{"R", "restarting the session"},
	}
	for _, tc := range cases {
		for _, key := range []string{"q", "Q", "\x1b", "\x03", "\r", "\n"} {
			t.Run(tc.binding+"/"+keyName(key), func(t *testing.T) {
				s, c := newHelpServer(80, 24)
				s.sock = filepath.Join(t.TempDir(), "default")
				s.activeWindow().frozen = true
				fireBinding(s, c, tc.binding)
				if c.confirmOpen || s.shutdownRequested || s.restartRequested {
					t.Fatal("session-wide operation accepted while the active window was frozen")
				}
				assertFrozenWarningDialog(t, c, tc.phrase)

				s.handleInput(c, []byte("x"))
				if !c.frozenWarningOpen {
					t.Fatal("unknown key dismissed the frozen warning")
				}
				if !hasNotice(c, "dismiss frozen-window warning") {
					t.Fatal("unknown key did not enqueue a dismiss notice")
				}

				s.handleInput(c, []byte(key))
				if c.frozenWarningOpen {
					t.Fatalf("dismiss key %q did not close the frozen warning", key)
				}
				if c.frame == nil || strings.Contains(frameText(*c.frame), "FROZEN WINDOWS") {
					t.Fatal("frozen warning survived dismissal")
				}
				if !s.activeWindow().frozen {
					t.Fatal("dismissing the warning thawed the window")
				}
				if got := frameText(*c.frame); !strings.Contains(got, "Ctrl-A f to thaw") {
					t.Fatalf("dismissal did not return to the still-frozen view:\n%s", got)
				}
				if s.shutdownRequested || s.restartRequested {
					t.Fatal("dismissal ran the blocked operation")
				}
			})
		}
	}
}

func TestFrozenWarningFromUnfrozenActiveWindow(t *testing.T) {
	cases := []struct {
		binding string
		phrase  string
	}{
		{"&", "closing the session"},
		{"R", "restarting the session"},
	}
	for _, tc := range cases {
		t.Run(tc.binding, func(t *testing.T) {
			s, c := newMovePaneTestServer(80, 24)
			s.sock = filepath.Join(t.TempDir(), "default")
			s.sess.windowAt(1).frozen = true
			if s.activeWindowFrozen() {
				t.Fatal("test setup froze the active window")
			}
			fireBinding(s, c, tc.binding)
			if c.confirmOpen || s.shutdownRequested || s.restartRequested {
				t.Fatal("session-wide operation accepted while another window was frozen")
			}
			assertFrozenWarningDialog(t, c, tc.phrase)
			s.handleInput(c, []byte("\x1b"))
			if c.frozenWarningOpen {
				t.Fatal("Esc did not dismiss the frozen warning")
			}
		})
	}
}

func TestFrozenWarningOnlyForLastPaneKill(t *testing.T) {
	t.Run("single pane x warns and pane survives", func(t *testing.T) {
		s, c := newHelpServer(80, 24)
		w := s.activeWindow()
		w.tree = layout.New(1)
		w.frozen = true
		fireBinding(s, c, "x")
		if c.confirmOpen || s.shutdownRequested {
			t.Fatal("last-pane kill accepted while frozen")
		}
		assertFrozenWarningDialog(t, c, "closing the session")
		if s.sess.panes[w.activePane] == nil || w.tree.Len() != 1 {
			t.Fatal("last pane was killed while frozen")
		}
	})

	t.Run("two pane x stays silent", func(t *testing.T) {
		s, c := newHelpServer(80, 24)
		w := s.activeWindow()
		w.frozen = true
		fireBinding(s, c, "x")
		if c.frozenWarningOpen || c.confirmOpen || s.shutdownRequested {
			t.Fatal("non-last-pane kill showed a dialog or ran while frozen")
		}
		if w.tree.Len() != 2 || s.sess.panes[w.activePane] == nil {
			t.Fatal("non-last pane was killed while frozen")
		}
	})

	t.Run("split and zoom stay silent", func(t *testing.T) {
		s, c := newHelpServer(80, 24)
		w := s.activeWindow()
		w.frozen = true
		before := w.tree.Len()
		fireBinding(s, c, "|")
		fireBinding(s, c, "z")
		if c.frozenWarningOpen {
			t.Fatal("split/zoom while frozen showed a dialog")
		}
		if w.tree.Len() != before || w.zoomed {
			t.Fatal("split/zoom while frozen changed the layout")
		}
	})
}

func TestFrozenWarningBlocksInputAndSurvivesBroadcasts(t *testing.T) {
	s, c := newHelpServer(80, 24)
	peer := newHelpClient()
	s.clients[peer] = struct{}{}
	w := s.activeWindow()
	id := w.activePane
	path := filepath.Join(t.TempDir(), "pane-input")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s.sess.panes[id].ptmx = f
	w.frozen = true
	fireBinding(s, c, "&")
	assertFrozenWarningDialog(t, c, "closing the session")

	// Typing (including a full line) and paste must not reach the pane.
	s.handleInput(c, []byte("echo should-not-run\n"))
	s.handleClientMessage(clientMsg{c, protocol.Paste{Data: []byte("pasted")}})
	if !c.frozenWarningOpen {
		t.Fatal("typing or paste dismissed the frozen warning")
	}
	if data, err := os.ReadFile(path); err != nil || len(data) != 0 {
		t.Fatalf("input leaked to the pane while the dialog was open: %q, err %v", data, err)
	}

	// Mouse focus must not leak either.
	w.activePane = 2
	if s.handleClientMessage(clientMsg{c, protocol.ActionFocus{X: 0, Y: 0}}) {
		t.Fatal("mouse action requested shutdown through the frozen warning")
	}
	if w.activePane != 2 {
		t.Error("mouse focus leaked through the frozen warning")
	}

	// Repeated broadcasts while frozen keep the dialog.
	s.broadcast()
	s.broadcast()
	if !c.frozenWarningOpen {
		t.Fatal("broadcast dismissed the frozen warning")
	}
	assertFrozenWarningDialog(t, c, "closing the session")

	// A peer thawing the window does not dismiss it either; only an
	// explicit dismiss key does.
	fireBinding(s, peer, "f")
	if w.frozen {
		t.Fatal("peer thaw binding did not thaw the window")
	}
	s.broadcast()
	if !c.frozenWarningOpen {
		t.Fatal("peer thaw dismissed the frozen warning")
	}
	s.handleInput(c, []byte("q"))
	if c.frozenWarningOpen {
		t.Fatal("q did not dismiss the frozen warning after thaw")
	}
	if s.shutdownRequested {
		t.Fatal("dismissal shut the session down")
	}
}

func TestFrozenWarningRendersAtMinimumSize(t *testing.T) {
	s, c := newHelpServer(minCols, minRows)
	s.activeWindow().frozen = true
	fireBinding(s, c, "&")
	if !c.frozenWarningOpen {
		t.Fatal("frozen warning did not open at minimum size")
	}
	if c.frame == nil {
		t.Fatal("frozen warning did not render at minimum size")
	}
	if got := frameText(*c.frame); !strings.Contains(got, "FROZEN WINDOWS") {
		t.Fatalf("frozen warning missing at minimum size:\n%s", got)
	}
	if len(c.frame.Panes) != 0 || len(c.frame.Tabs) != 0 {
		t.Error("frozen warning at minimum size should clear pane/tab targets")
	}
}

func TestFrozenWarningWithDropdownOpen(t *testing.T) {
	s, c := newHelpServer(80, 24)
	attachTestDropdownPane(t, s, "drop-marker")
	s.activeWindow().frozen = true
	s.sess.dropdown.open = true
	fireBinding(s, c, "&")
	if c.confirmOpen || s.shutdownRequested {
		t.Fatal("shutdown accepted while frozen with the drop-down open")
	}
	assertFrozenWarningDialog(t, c, "closing the session")
	if !s.dropdownOpen() {
		t.Fatal("drop-down closed when the frozen warning opened")
	}

	s.handleInput(c, []byte("\x1b"))
	if c.frozenWarningOpen {
		t.Fatal("Esc did not dismiss the frozen warning")
	}
	if !s.dropdownOpen() {
		t.Fatal("drop-down did not survive frozen-warning dismissal")
	}
	if c.frame == nil {
		t.Fatal("dismissal did not render a frame")
	}
	if got := frameText(*c.frame); strings.Contains(got, "FROZEN WINDOWS") || !strings.Contains(got, "drop-marker") {
		t.Fatalf("dismissal did not return to the still-open drop-down:\n%s", got)
	}
}

func TestConfirmYesRacesWithFrozenWindowShowWarning(t *testing.T) {
	cases := []struct {
		name    string
		binding string
		mode    confirmKind
		phrase  string
	}{
		{"shutdown", "&", confirmShutdown, "closing the session"},
		{"restart", "R", confirmRestart, "restarting the session"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, c := newMovePaneTestServer(80, 24)
			s.sock = filepath.Join(t.TempDir(), "default")
			fireBinding(s, c, tc.binding)
			if !c.confirmOpen || c.confirmMode != tc.mode {
				t.Fatalf("binding did not open its confirmation: open=%v mode=%v", c.confirmOpen, c.confirmMode)
			}
			// A peer freezes another window after the confirm opened.
			s.sess.windowAt(1).frozen = true
			s.handleInput(c, []byte("y"))
			if c.confirmOpen {
				t.Fatal("confirmation stayed open after the frozen warning took over")
			}
			if s.shutdownRequested || s.restartRequested {
				t.Fatal("confirmation ran while a window was frozen")
			}
			assertFrozenWarningDialog(t, c, tc.phrase)
		})
	}
}

func TestFrozenWindowAllowsCopyModeAndSearch(t *testing.T) {
	s, c := newHelpServer(80, 24)
	peer := newHelpClient()
	s.clients[peer] = struct{}{}
	w := s.activeWindow()
	writePaneText(t, s, w.activePane, "alpha line\r\nfindme token\r\nomega line")
	path := filepath.Join(t.TempDir(), "pane-input")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s.sess.panes[w.activePane].ptmx = f

	fireBinding(s, c, "f")
	if !w.frozen {
		t.Fatal("window did not freeze")
	}

	// Ctrl-a [ opens copy mode on the frozen window.
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("\x01[")}})
	if c.copyMode == nil || !c.copyMode.open {
		t.Fatal("Ctrl-a [ did not open copy mode in a frozen window")
	}
	// Search forward and yank the matching line.
	for _, seq := range []string{"g", "g", "/", "f", "i", "n", "d", "m", "e", "\r", "y"} {
		s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte(seq)}})
	}
	if c.copyMode != nil && c.copyMode.open {
		t.Fatal("yank did not close copy mode in a frozen window")
	}
	clip, ok := queuedClipboard(c)
	if !ok || clip.Text != "findme token" {
		t.Fatalf("clipboard = %+v (ok=%v), want %q", clip, ok, "findme token")
	}
	if len(s.pasteHistory) == 0 || s.pasteHistory[0] != "findme token" {
		t.Fatalf("pasteHistory = %v, want %q at head", s.pasteHistory, "findme token")
	}
	if !w.frozen {
		t.Fatal("copy mode thawed the frozen window")
	}
	if c.frame == nil || !strings.Contains(frameText(*c.frame), "Frozen · Ctrl-A f to thaw") {
		t.Fatalf("closing copy mode did not restore frozen status bar:\n%s", frameText(*c.frame))
	}

	// Copy mode opened before a peer freezes the window stays open.
	fireBinding(s, peer, "f") // thaw
	fireBinding(s, c, "[")
	if c.copyMode == nil || !c.copyMode.open {
		t.Fatal("copy mode did not open")
	}
	fireBinding(s, peer, "f") // peer freezes again
	if !w.frozen || c.copyMode == nil || !c.copyMode.open {
		t.Fatal("peer freeze closed an active copy mode")
	}
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("q")}})
	if c.copyMode != nil && c.copyMode.open {
		t.Fatal("q did not close copy mode")
	}

	if data, err := os.ReadFile(path); err != nil || len(data) != 0 {
		t.Fatalf("input leaked to frozen pane: %q, err %v", data, err)
	}
}

func TestFrozenWindowAllowsMouseSelectionAndWheel(t *testing.T) {
	s, c := newHelpServer(80, 24)
	w := s.activeWindow()
	writePaneText(t, s, 1, "left pane hello")
	writePaneText(t, s, 2, "right pane world")
	path := filepath.Join(t.TempDir(), "pane-input")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s.sess.panes[1].ptmx = f
	s.sess.panes[2].ptmx = f

	w.frozen = true
	s.broadcast()

	// Left-drag select on the inactive pane (pane 2, x>=41) without changing focus.
	r2 := s.paneRects()[2]
	s.handleClientMessage(clientMsg{c, protocol.ActionSelectStart{X: r2.X, Y: r2.Y}})
	s.handleClientMessage(clientMsg{c, protocol.ActionSelectUpdate{X: r2.X + 9, Y: r2.Y}})
	if c.selection == nil || c.selection.paneID != 2 {
		t.Fatalf("selection = %+v, want pane 2", c.selection)
	}
	if w.activePane != 1 {
		t.Fatalf("activePane = %d, want 1", w.activePane)
	}
	// Copy with configured copy key (Ctrl-Y via KeyEvent).
	s.handleClientMessage(clientMsg{c, protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'y', Mods: protocol.ModCtrl}})
	if c.selection != nil {
		t.Fatal("copy key did not clear mouse selection")
	}
	clip, ok := queuedClipboard(c)
	if !ok || clip.Text != "right pane" {
		t.Fatalf("clipboard = %+v (ok=%v), want %q", clip, ok, "right pane")
	}

	// Non-copy key clears selection without leaking bytes to the frozen pane.
	s.handleClientMessage(clientMsg{c, protocol.ActionSelectStart{X: 0, Y: 0}})
	s.handleClientMessage(clientMsg{c, protocol.ActionSelectUpdate{X: 3, Y: 0}})
	if c.selection == nil {
		t.Fatal("selection did not start on active frozen pane")
	}
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("z")}})
	if c.selection != nil {
		t.Fatal("non-copy key did not clear selection")
	}

	// Wheel-up enters copy mode on the frozen pane; wheel-down at bottom exits.
	s.handleClientMessage(clientMsg{c, protocol.ActionWheel{Delta: -1}})
	if c.copyMode == nil || !c.copyMode.open {
		t.Fatal("wheel-up did not open copy mode on frozen window")
	}
	s.handleClientMessage(clientMsg{c, protocol.ActionWheel{Delta: 1}})
	if c.copyMode != nil && c.copyMode.open {
		t.Fatal("wheel-down at bottom did not close copy mode on frozen window")
	}

	if data, err := os.ReadFile(path); err != nil || len(data) != 0 {
		t.Fatalf("input leaked to frozen panes: %q, err %v", data, err)
	}
}

func TestFrozenWindowAllowsSettingsAndLayoutsMenus(t *testing.T) {
	s, c := newHelpServer(80, 24)
	peer := newHelpClient()
	s.clients[peer] = struct{}{}
	s.layoutsPath = filepath.Join(t.TempDir(), "layouts.toml")
	w := s.activeWindow()
	w.frozen = true
	s.broadcast()

	// Ctrl-a s opens settings and allows changing options without thawing.
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("\x01s")}})
	if c.menu != menuSettings {
		t.Fatal("Ctrl-a s did not open settings in a frozen window")
	}
	beforeClock := s.sess.opts().showClock()
	// Move to Status clock (second option) and toggle it.
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("j")}})
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte(" ")}})
	if s.sess.opts().showClock() == beforeClock {
		t.Fatal("settings option did not toggle while window was frozen")
	}
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("q")}})
	if c.menu != menuNone || !w.frozen {
		t.Fatalf("after closing settings: menu=%v frozen=%v", c.menu, w.frozen)
	}

	// Ctrl-a L opens saved layouts and allows saving the frozen window's layout.
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("\x01L")}})
	if c.menu != menuLayouts {
		t.Fatal("Ctrl-a L did not open saved layouts in a frozen window")
	}
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("s")}})
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("frozen-snap\r")}})
	if layoutIndex(s.layouts, "frozen-snap") < 0 {
		t.Fatalf("saving layout from frozen window failed: layouts=%+v err=%q", s.layouts, c.layoutsError)
	}
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("q")}})
	if c.menu != menuNone || !w.frozen {
		t.Fatalf("after closing layouts: menu=%v frozen=%v", c.menu, w.frozen)
	}

	// Paste history remains blocked in a frozen window and closes if a peer freezes.
	s.pasteHistory = []string{"hello"}
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("\x01=" )}})
	if c.menu == menuPasteHistory {
		t.Fatal("Ctrl-a = opened paste history in a frozen window")
	}
	fireBinding(s, peer, "f") // thaw
	fireBinding(s, c, "=")
	if c.menu != menuPasteHistory {
		t.Fatal("Ctrl-a = did not open paste history when thawed")
	}
	fireBinding(s, peer, "f") // freeze again
	if c.menu == menuPasteHistory {
		t.Fatal("peer freeze did not close paste history")
	}
}
