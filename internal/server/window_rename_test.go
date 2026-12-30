package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/demongiggle/qmm/internal/layout"
	"github.com/demongiggle/qmm/internal/protocol"
)

func statusBarRow(f protocol.Frame) string {
	var b strings.Builder
	y := f.Rows - 1
	for x := 0; x < f.Cols; x++ {
		b.WriteRune(cellAt(f, x, y).Ch)
	}
	return b.String()
}

func TestPrefixCommaRenamesWindowAndPinsName(t *testing.T) {
	if !isExactBinding(",") {
		t.Fatal("prefix , is not registered")
	}
	s, c := newHelpServer(80, 24)
	peer := newHelpClient()
	s.clients[peer] = struct{}{}

	w := s.activeWindow()
	w.name = "zsh"
	w.pinnedName = false

	// Open with Ctrl-a , (legacy byte stream).
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("\x01,")}})
	if c.windowRename == nil {
		t.Fatal("prefix , did not open window rename prompt")
	}
	if got := string(c.windowRename.input); got != "zsh" || c.windowRename.cursor != 3 {
		t.Fatalf("prefill = %q cursor=%d, want %q cursor=3", got, c.windowRename.cursor, "zsh")
	}
	if c.frame == nil || peer.frame == nil {
		t.Fatal("expected frames for both clients")
	}
	// Prompt is per-client: initiating client sees prompt with cursor on status
	// row; peer still sees the normal status bar with tabs.
	bar := statusBarRow(*c.frame)
	if !strings.Contains(bar, "(rename-window) zsh") {
		t.Fatalf("rename prompt missing on status bar: %q", bar)
	}
	if !c.frame.CursorVisible || c.frame.CursorY != 23 {
		t.Fatalf("cursor = visible:%v (%d,%d), want visible on row 23", c.frame.CursorVisible, c.frame.CursorX, c.frame.CursorY)
	}
	if len(c.frame.Tabs) != 0 || c.frame.HasNewWindowButton || c.frame.HasSplitPaneButton {
		t.Fatalf("rename prompt should clear status-bar hit targets: tabs=%d new=%v split=%v",
			len(c.frame.Tabs), c.frame.HasNewWindowButton, c.frame.HasSplitPaneButton)
	}
	if strings.Contains(statusBarRow(*peer.frame), "(rename-window)") {
		t.Fatalf("rename prompt leaked to peer client: %q", statusBarRow(*peer.frame))
	}

	// Ctrl-u clears prefilled name, type new name, Enter commits.
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("\x15api server\r")}})
	if c.windowRename != nil {
		t.Fatal("Enter did not close rename prompt")
	}
	if w.name != "api server" || !w.pinnedName {
		t.Fatalf("window = name:%q pinned:%v, want %q pinned:true", w.name, w.pinnedName, "api server")
	}
	// Both clients see the renamed tab immediately.
	for _, cli := range []*clientConn{c, peer} {
		if len(cli.frame.Tabs) == 0 || cli.frame.Tabs[0].Name != "api server" {
			t.Fatalf("client tab = %+v, want name %q", cli.frame.Tabs, "api server")
		}
		if !strings.Contains(statusBarRow(*cli.frame), "0:api server*") {
			t.Fatalf("status bar missing renamed tab: %q", statusBarRow(*cli.frame))
		}
	}
}

func TestWindowRenameKeyEventPath(t *testing.T) {
	s, c := newHelpServer(80, 24)
	w := s.activeWindow()
	w.name = "bash"

	send := func(ev protocol.KeyEvent) {
		s.handleClientMessage(clientMsg{c, ev})
	}
	send(prefixKeyEvent)
	send(protocol.KeyEvent{Key: protocol.KeyRune, Rune: ','})
	if c.windowRename == nil {
		t.Fatal("KeyEvent prefix+, did not open rename prompt")
	}
	send(protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'u', Mods: protocol.ModCtrl})
	for _, r := range "logs" {
		send(protocol.KeyEvent{Key: protocol.KeyRune, Rune: r})
	}
	send(protocol.KeyEvent{Key: protocol.KeyEnter})

	if c.windowRename != nil {
		t.Fatal("KeyEvent Enter did not close rename prompt")
	}
	if w.name != "logs" || !w.pinnedName {
		t.Fatalf("window = name:%q pinned:%v, want logs/true", w.name, w.pinnedName)
	}
}

func TestWindowRenameLineEditingAndPaste(t *testing.T) {
	s, c := newHelpServer(80, 24)
	w := s.activeWindow()
	w.name = "alpha beta"

	fireBinding(s, c, ",")

	send := func(seq string) {
		s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte(seq)}})
	}

	// Ctrl-w deletes "beta", leaving "alpha ".
	send("\x17")
	if got := string(c.windowRename.input); got != "alpha " {
		t.Fatalf("after Ctrl-w: %q, want %q", got, "alpha ")
	}
	// Backspace removes trailing space -> "alpha".
	send("\x7f")
	if got := string(c.windowRename.input); got != "alpha" {
		t.Fatalf("after Backspace: %q, want %q", got, "alpha")
	}
	// Home + Right + Delete removes 'l' -> "apha".
	send("\x1b[H\x1b[C\x1b[3~")
	if got := string(c.windowRename.input); got != "apha" || c.windowRename.cursor != 1 {
		t.Fatalf("after Home/Right/Delete: %q cursor=%d, want %q cursor=1", got, c.windowRename.cursor, "apha")
	}
	// Insert 'l' back via Ctrl-f / typing -> "alpha".
	send("l")
	if got := string(c.windowRename.input); got != "alpha" {
		t.Fatalf("after insert: %q, want %q", got, "alpha")
	}
	// End + paste multiline text (only first line inserted).
	send("\x05")
	s.handleClientMessage(clientMsg{c, protocol.Paste{Data: []byte("-prod\r\nignored")}})
	if got := string(c.windowRename.input); got != "alpha-prod" {
		t.Fatalf("after paste: %q, want %q", got, "alpha-prod")
	}
	// Left 4 + Ctrl-k kills "prod" -> "alpha-".
	send("\x1b[D\x1b[D\x1b[D\x1b[D\x0b")
	if got := string(c.windowRename.input); got != "alpha-" {
		t.Fatalf("after Ctrl-k: %q, want %q", got, "alpha-")
	}
	// Unknown CSI sequences (e.g. Up arrow) are ignored rather than inserted.
	send("\x1b[A\x1b[B")
	if got := string(c.windowRename.input); got != "alpha-" {
		t.Fatalf("unknown arrows modified input: %q", got)
	}
	send("dev\r")
	if w.name != "alpha-dev" || !w.pinnedName {
		t.Fatalf("final window = name:%q pinned:%v, want alpha-dev/true", w.name, w.pinnedName)
	}
}

func TestWindowRenameCancelAndEmptyUnpin(t *testing.T) {
	s, c := newHelpServer(80, 24)
	w := s.activeWindow()
	w.name = "custom"
	w.pinnedName = true

	// Esc cancels without modifying name or pin.
	fireBinding(s, c, ",")
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("\x15changed")}})
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte{0x1b}}})
	if c.windowRename != nil {
		t.Fatal("Esc did not cancel rename")
	}
	if w.name != "custom" || !w.pinnedName {
		t.Fatalf("Esc altered window: name=%q pinned=%v", w.name, w.pinnedName)
	}

	// Ctrl-c also cancels without modifying name or pin.
	fireBinding(s, c, ",")
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("\x15changed\x03")}})
	if c.windowRename != nil || w.name != "custom" || !w.pinnedName {
		t.Fatalf("Ctrl-c failed to cancel cleanly: open=%v name=%q pinned=%v", c.windowRename != nil, w.name, w.pinnedName)
	}

	// Submitting empty (or whitespace-only) name clears pinnedName and resets to window N.
	fireBinding(s, c, ",")
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("\x15   \r")}})
	if c.windowRename != nil {
		t.Fatal("Enter did not close rename")
	}
	if w.pinnedName {
		t.Fatal("empty rename should clear pinnedName")
	}
	if w.name != "window 0" {
		t.Fatalf("empty rename name = %q, want %q", w.name, "window 0")
	}
}

func TestWindowRenameWideCharactersAndHorizontalScroll(t *testing.T) {
	s, c := newHelpServer(minCols, minRows)
	w := s.activeWindow()
	w.name = "zsh"

	fireBinding(s, c, ",")
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("\x15前端服務器-long-tab-name-0123456789")}})
	if c.frame == nil {
		t.Fatal("expected frame during rename")
	}
	if !c.frame.CursorVisible || c.frame.CursorY != minRows-1 || c.frame.CursorX < 0 || c.frame.CursorX >= minCols {
		t.Fatalf("cursor out of bounds on narrow terminal: visible=%v (%d,%d)", c.frame.CursorVisible, c.frame.CursorX, c.frame.CursorY)
	}

	// Commit a CJK name and verify status bar cells and tab hit zone widths.
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("\x15前端\r")}})
	if w.name != "前端" || !w.pinnedName {
		t.Fatalf("window = name:%q pinned:%v, want 前端/true", w.name, w.pinnedName)
	}
	if len(c.frame.Tabs) != 1 {
		t.Fatalf("tabs = %+v, want 1 tab", c.frame.Tabs)
	}
	tab := c.frame.Tabs[0]
	// " 0:前端* " has display width: 1 + 1 + 1 + 2 + 2 + 1 + 1 = 9 cells.
	if got := tab.End - tab.Start; got != 9 {
		t.Fatalf("wide tab display width = %d (start=%d end=%d), want 9", got, tab.Start, tab.End)
	}
}

func TestWindowRenameRespectsFreezeDropdownMouseAndPeerChanges(t *testing.T) {
	s, c := newMovePaneTestServer(80, 24)
	peer := newHelpClient()
	s.clients[peer] = struct{}{}
	w := s.activeWindow()

	// Do not leak typed keys to pane PTY while prompt is open.
	paneLog := filepath.Join(t.TempDir(), "pane-ptmx")
	f, err := os.Create(paneLog)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s.sess.panes[w.activePane].ptmx = f

	fireBinding(s, c, ",")
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("abc")}})
	if leaked, _ := os.ReadFile(paneLog); len(leaked) != 0 {
		t.Fatalf("rename prompt leaked %q to pane PTY", leaked)
	}

	// Mouse click dismisses rename prompt cleanly.
	s.handleClientMessage(clientMsg{c, protocol.ActionFocus{X: 1, Y: 1}})
	if c.windowRename != nil {
		t.Fatal("pointer action did not dismiss rename prompt")
	}

	// Peer freezing the window cancels an active rename prompt, and frozen
	// windows reject prefix+,.
	fireBinding(s, c, ",")
	if c.windowRename == nil {
		t.Fatal("expected rename prompt open")
	}
	fireBinding(s, peer, "f")
	if !w.frozen || c.windowRename != nil {
		t.Fatalf("peer freeze did not cancel rename: frozen=%v open=%v", w.frozen, c.windowRename != nil)
	}
	fireBinding(s, c, ",")
	if c.windowRename != nil {
		t.Fatal("frozen window allowed opening rename prompt")
	}
	fireBinding(s, peer, "f") // thaw

	// Peer switching windows cancels an active rename prompt.
	fireBinding(s, c, ",")
	if c.windowRename == nil {
		t.Fatal("expected rename prompt open after thaw")
	}
	fireBinding(s, peer, "n")
	if c.windowRename != nil {
		t.Fatal("peer window switch did not cancel rename prompt")
	}

	// Drop-down panel cancels rename prompt and blocks prefix+,.
	attachTestDropdownPane(t, s, "")
	fireBinding(s, c, ",")
	if c.windowRename == nil {
		t.Fatal("expected rename prompt open before dropdown")
	}
	fireBinding(s, peer, "`")
	if !s.dropdownOpen() || c.windowRename != nil {
		t.Fatalf("opening dropdown did not cancel rename: dropdown=%v open=%v", s.dropdownOpen(), c.windowRename != nil)
	}
	fireBinding(s, c, ",")
	if c.windowRename != nil {
		t.Fatal("dropdown allowed opening rename prompt")
	}
}

func TestWindowRenameSurvivesRestartSnapshot(t *testing.T) {
	s, c := newHelpServer(80, 24)
	s.sess.windows.ordered[0].tree = layout.New(1)
	s.sess.windows.ordered[0].activePane = 1

	fireBinding(s, c, ",")
	s.handleClientMessage(clientMsg{c, protocol.Input{Data: []byte("\x15deploy\r")}})

	rf, err := s.captureRestartState()
	if err != nil {
		t.Fatalf("captureRestartState: %v", err)
	}
	if len(rf.Windows) != 1 || rf.Windows[0].Name != "deploy" || !rf.Windows[0].PinnedName {
		t.Fatalf("restart snapshot window = %+v, want Name:deploy PinnedName:true", rf.Windows)
	}
}
