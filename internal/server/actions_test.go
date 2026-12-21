package server

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/demongiggle/qmm/internal/layout"
	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/termkeys"
	"github.com/demongiggle/qmm/internal/vt10x"
)

func TestTranslateAppCursor(t *testing.T) {
	cases := []struct {
		name string
		in   string
		app  bool
		want string
	}{
		{"home normal", "\x1b[H", false, "\x1b[H"},
		{"home app", "\x1b[H", true, "\x1bOH"},
		{"end normal", "\x1b[F", false, "\x1b[F"},
		{"end app", "\x1b[F", true, "\x1bOF"},
		{"up app", "\x1b[A", true, "\x1bOA"},
		{"down app", "\x1b[B", true, "\x1bOB"},
		{"right app", "\x1b[C", true, "\x1bOC"},
		{"left app", "\x1b[D", true, "\x1bOD"},
		{"up normal", "\x1b[A", false, "\x1b[A"},
		{"ctrl-home app stays CSI", "\x1b[1;5H", true, "\x1b[1;5H"},
		{"ctrl-end app stays CSI", "\x1b[1;5F", true, "\x1b[1;5F"},
		{"ctrl-up app stays CSI", "\x1b[1;5A", true, "\x1b[1;5A"},
		{"shift-home app stays CSI", "\x1b[1;2H", true, "\x1b[1;2H"},
		{"plain text untouched", "hello", true, "hello"},
		{"insert untouched", "\x1b[2~", true, "\x1b[2~"},
		{"delete untouched", "\x1b[3~", true, "\x1b[3~"},
		{"pgup untouched", "\x1b[5~", true, "\x1b[5~"},
		{"empty", "", true, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := string(termkeys.TranslateAppCursor([]byte(tc.in), tc.app))
			if got != tc.want {
				t.Fatalf("TranslateAppCursor(%q, app=%v) = %q, want %q", tc.in, tc.app, got, tc.want)
			}
		})
	}
}

func TestHomeEndForwardingRespectsAppCursorMode(t *testing.T) {
	readPane := func(f *os.File) string {
		t.Helper()
		raw, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatalf("read pane input: %v", err)
		}
		return string(raw)
	}

	// Normal mode: CSI passes through untouched.
	s, c := newHelpServer(80, 24)
	f, err := os.CreateTemp(t.TempDir(), "pane-input")
	if err != nil {
		t.Fatalf("temp pane input: %v", err)
	}
	defer f.Close()
	s.sess.activePane().ptmx = f
	s.handleInput(c, []byte("\x1b[H"))
	s.handleInput(c, []byte("\x1b[F"))
	s.handleInput(c, []byte("\x1b[A"))
	if got, want := readPane(f), "\x1b[H\x1b[F\x1b[A"; got != want {
		t.Fatalf("normal-mode pane input = %q, want %q", got, want)
	}

	// Application cursor mode (smkx/DECCKM): unmodified cursor keys become SS3.
	s2, c2 := newHelpServer(80, 24)
	f2, err := os.CreateTemp(t.TempDir(), "pane-input-app")
	if err != nil {
		t.Fatalf("temp pane input: %v", err)
	}
	defer f2.Close()
	s2.sess.activePane().ptmx = f2
	if _, err := s2.sess.activePane().vt.Write([]byte("\x1b[?1h")); err != nil {
		t.Fatalf("enable DECCKM: %v", err)
	}
	if !s2.paneAppCursor() {
		t.Fatal("paneAppCursor = false after DECCKM set, want true")
	}
	s2.handleInput(c2, []byte("\x1b[H"))
	s2.handleInput(c2, []byte("\x1b[F"))
	s2.handleInput(c2, []byte("\x1b[A"))
	s2.handleInput(c2, []byte("\x1b[B"))
	s2.handleInput(c2, []byte("\x1b[C"))
	s2.handleInput(c2, []byte("\x1b[D"))
	if got, want := readPane(f2), "\x1bOH\x1bOF\x1bOA\x1bOB\x1bOC\x1bOD"; got != want {
		t.Fatalf("app-mode pane input = %q, want %q", got, want)
	}

	// Modified keys stay CSI even in application mode.
	s3, c3 := newHelpServer(80, 24)
	f3, err := os.CreateTemp(t.TempDir(), "pane-input-mod")
	if err != nil {
		t.Fatalf("temp pane input: %v", err)
	}
	defer f3.Close()
	s3.sess.activePane().ptmx = f3
	if _, err := s3.sess.activePane().vt.Write([]byte("\x1b[?1h")); err != nil {
		t.Fatalf("enable DECCKM: %v", err)
	}
	s3.handleInput(c3, []byte("\x1b[1;5H"))
	s3.handleInput(c3, []byte("\x1b[1;5A"))
	if got, want := readPane(f3), "\x1b[1;5H\x1b[1;5A"; got != want {
		t.Fatalf("modified pane input = %q, want %q", got, want)
	}
}

func TestTranslateExtendedKeys(t *testing.T) {
	cases := []struct {
		name  string
		in    string
		kitty int
		mok   int
		want  string
	}{
		// Legacy mode: modified Enter collapses to CR (or ESC+CR with Alt).
		{"legacy shift-enter", "\x1b[27;2;13~", 0, 0, "\r"},
		{"legacy ctrl-enter", "\x1b[27;5;13~", 0, 0, "\r"},
		{"legacy ctrl-shift-enter", "\x1b[27;6;13~", 0, 0, "\r"},
		{"legacy alt-shift-enter", "\x1b[27;4;13~", 0, 0, "\x1b\r"},
		{"legacy alt-ctrl-enter", "\x1b[27;7;13~", 0, 0, "\x1b\r"},
		{"legacy alt-ctrl-shift-enter", "\x1b[27;8;13~", 0, 0, "\x1b\r"},
		{"legacy ctrl-shift-c untouched", "\x1b[27;6;99~", 0, 0, "\x1b[27;6;99~"},

		// xterm modifyOtherKeys (level 1 and 2): pass through unchanged.
		{"mok1 shift-enter", "\x1b[27;2;13~", 0, 1, "\x1b[27;2;13~"},
		{"mok2 ctrl-enter", "\x1b[27;5;13~", 0, 2, "\x1b[27;5;13~"},
		{"mok2 ctrl-shift-enter", "\x1b[27;6;13~", 0, 2, "\x1b[27;6;13~"},
		{"mok2 ctrl-shift-a", "\x1b[27;6;97~", 0, 2, "\x1b[27;6;97~"},

		// Kitty keyboard protocol: rewrite modifyOtherKeys to CSI-u.
		{"kitty shift-enter", "\x1b[27;2;13~", 1, 0, "\x1b[13;2u"},
		{"kitty ctrl-enter", "\x1b[27;5;13~", 1, 0, "\x1b[13;5u"},
		{"kitty ctrl-shift-enter", "\x1b[27;6;13~", 1, 0, "\x1b[13;6u"},
		{"kitty alt-shift-enter", "\x1b[27;4;13~", 1, 0, "\x1b[13;4u"},
		{"kitty alt-ctrl-enter", "\x1b[27;7;13~", 1, 0, "\x1b[13;7u"},
		{"kitty ctrl-shift-a", "\x1b[27;6;97~", 1, 0, "\x1b[97;6u"},
		{"kitty takes precedence over mok", "\x1b[27;5;13~", 1, 2, "\x1b[13;5u"},

		// Mixed stream and non-modifyOtherKeys CSI sequences.
		{"mixed batch kitty", "hi\x1b[27;2;13~there\x1b[1;5A", 1, 0, "hi\x1b[13;2uthere\x1b[1;5A"},
		{"plain enter untouched", "\r", 1, 0, "\r"},
		{"malformed untouched", "\x1b[27;x;13~", 1, 0, "\x1b[27;x;13~"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := string(termkeys.TranslateExtendedKeys([]byte(tc.in), tc.kitty, tc.mok))
			if got != tc.want {
				t.Fatalf("TranslateExtendedKeys(%q, kitty=%d, mok=%d) = %q, want %q", tc.in, tc.kitty, tc.mok, got, tc.want)
			}
		})
	}
}

func TestKeyEventForwardingAndInterception(t *testing.T) {
	s, c := newHelpServer(80, 24)
	var vtReply bytes.Buffer
	p := s.sess.activePane()
	p.vt = vt10x.New(vt10x.WithSize(40, 23), vt10x.WithWriter(&vtReply))

	f, err := os.CreateTemp(t.TempDir(), "pane-keyevent")
	if err != nil {
		t.Fatalf("temp pane input: %v", err)
	}
	defer f.Close()
	p.ptmx = f

	readAndTruncate := func() string {
		t.Helper()
		raw, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatalf("read pane input: %v", err)
		}
		if err := f.Truncate(0); err != nil {
			t.Fatalf("truncate pane input: %v", err)
		}
		if _, err := f.Seek(0, 0); err != nil {
			t.Fatalf("seek pane input: %v", err)
		}
		return string(raw)
	}
	send := func(ev protocol.KeyEvent) {
		s.handleClientMessage(clientMsg{cli: c, msg: ev})
	}

	// 1. Legacy shell: Shift+Enter/Ctrl+Enter collapse to CR, Ctrl+Space/Ctrl+]/Ctrl+/ pass through.
	send(protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModShift})
	send(protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModCtrl})
	send(protocol.KeyEvent{Key: protocol.KeyRune, Rune: ' ', Mods: protocol.ModCtrl})
	send(protocol.KeyEvent{Key: protocol.KeyRune, Rune: ']', Mods: protocol.ModCtrl})
	send(protocol.KeyEvent{Key: protocol.KeyRune, Rune: '/', Mods: protocol.ModCtrl})
	if got, want := readAndTruncate(), "\r\r\x00\x1d\x1f"; got != want {
		t.Fatalf("legacy KeyEvent bytes = %q, want %q", got, want)
	}

	// 2. Kitty mode: probe + enable flag 1, verify direct CSI-u encoding including prefix+Ctrl+A.
	if _, err := p.vt.Write([]byte("\x1b[?u\x1b[c\x1b[>1u")); err != nil {
		t.Fatalf("enable Kitty: %v", err)
	}
	if got, want := vtReply.String(), "\x1b[?0u\x1b[?1;2c"; got != want {
		t.Fatalf("Kitty probe reply = %q, want %q", got, want)
	}
	send(protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModShift})
	send(protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModCtrl})
	send(protocol.KeyEvent{Key: protocol.KeyTab, Mods: protocol.ModCtrl})
	send(protocol.KeyEvent{Key: protocol.KeyRune, Rune: ' ', Mods: protocol.ModCtrl})
	send(protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'i', Mods: protocol.ModCtrl})
	send(protocol.KeyEvent{Key: protocol.KeyEscape})
	// Ctrl+Shift+A must NOT arm the Ctrl+A prefix.
	send(protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'a', Mods: protocol.ModCtrl | protocol.ModShift})
	// Ctrl+A twice sends Ctrl+A in the pane's active Kitty encoding.
	send(protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'a', Mods: protocol.ModCtrl})
	send(protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'a', Mods: protocol.ModCtrl})
	wantKitty := "\x1b[13;2u\x1b[13;5u\x1b[9;5u\x1b[32;5u\x1b[105;5u\x1b[27u\x1b[97;6u\x1b[97;5u"
	if got := readAndTruncate(); got != wantKitty {
		t.Fatalf("Kitty KeyEvent bytes = %q, want %q", got, wantKitty)
	}

	// 3. xterm modifyOtherKeys=2 + DECCKM app-cursor.
	if _, err := p.vt.Write([]byte("\x1b[<u\x1b[>4;2m\x1b[?1h")); err != nil {
		t.Fatalf("enable modifyOtherKeys+DECCKM: %v", err)
	}
	send(protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModShift})
	send(protocol.KeyEvent{Key: protocol.KeyEnter, Mods: protocol.ModCtrl})
	send(protocol.KeyEvent{Key: protocol.KeyRune, Rune: ' ', Mods: protocol.ModShift})
	send(protocol.KeyEvent{Key: protocol.KeyHome})
	send(protocol.KeyEvent{Key: protocol.KeyUp, Mods: protocol.ModCtrl})
	wantMOK := "\x1b[27;2;13~\x1b[27;5;13~\x1b[27;2;32~\x1bOH\x1b[1;5A"
	if got := readAndTruncate(); got != wantMOK {
		t.Fatalf("modifyOtherKeys+DECCKM KeyEvent bytes = %q, want %q", got, wantMOK)
	}

	// 4. Repeatable prefix + Ctrl+Right resizes pane via KeyEvent without leaking bytes.
	s.broadcast()
	startX := repeatWindowFrameSplitterX(t, c)
	send(protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'a', Mods: protocol.ModCtrl})
	send(protocol.KeyEvent{Key: protocol.KeyRight, Mods: protocol.ModCtrl})
	send(protocol.KeyEvent{Key: protocol.KeyRight, Mods: protocol.ModCtrl})
	if got := repeatWindowFrameSplitterX(t, c); got != startX+4 {
		t.Fatalf("KeyEvent repeatable resize = X:%d, want X:%d", got, startX+4)
	}
	if got := readAndTruncate(); got != "" {
		t.Fatalf("prefix/repeat leaked bytes to pane: %q", got)
	}

	// 5. Mouse selection intercepts configured copy key via KeyEvent and clears selection.
	writePaneText(t, s, 1, "copy me")
	if !s.sess.opts().setByID(settingCopyKey, 2) { // Ctrl-Shift-C
		t.Fatal("failed to select Ctrl-Shift-C copy key")
	}
	startMouseSelection(t, s, c, 0, 0)
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionSelectUpdate{X: 6, Y: 0}})
	send(protocol.KeyEvent{Key: protocol.KeyRune, Rune: 'c', Mods: protocol.ModCtrl | protocol.ModShift})
	if c.selection != nil {
		t.Fatal("KeyEvent copy key did not clear mouse selection")
	}
	if clip, ok := queuedClipboard(c); !ok || clip.Text != "copy me" {
		t.Fatalf("clipboard = %#v, want %q", clip, "copy me")
	}
	if got := readAndTruncate(); got != "" {
		t.Fatalf("copy key leaked bytes to pane: %q", got)
	}
}

func TestModifiedEnterForwardingRespectsKeyboardProtocol(t *testing.T) {
	s, c := newHelpServer(80, 24)
	var vtReply bytes.Buffer
	p := s.sess.activePane()
	p.vt = vt10x.New(vt10x.WithSize(40, 23), vt10x.WithWriter(&vtReply))

	f, err := os.CreateTemp(t.TempDir(), "pane-extkeys")
	if err != nil {
		t.Fatalf("temp pane input: %v", err)
	}
	defer f.Close()
	p.ptmx = f

	readAndTruncate := func() string {
		t.Helper()
		raw, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatalf("read pane input: %v", err)
		}
		if err := f.Truncate(0); err != nil {
			t.Fatalf("truncate pane input: %v", err)
		}
		if _, err := f.Seek(0, 0); err != nil {
			t.Fatalf("seek pane input: %v", err)
		}
		return string(raw)
	}

	// 1. Legacy shell (neither protocol enabled): Shift+Enter and Ctrl+Enter become CR.
	s.handleInput(c, []byte("\x1b[27;2;13~"))
	s.handleInput(c, []byte("\x1b[27;5;13~"))
	if got, want := readAndTruncate(), "\r\r"; got != want {
		t.Fatalf("legacy modified Enter = %q, want %q", got, want)
	}

	// 2. App probes Kitty support with CSI ? u + CSI c, gets both replies, then pushes flag 1.
	if _, err := p.vt.Write([]byte("\x1b[?u\x1b[c\x1b[>1u")); err != nil {
		t.Fatalf("enable Kitty: %v", err)
	}
	if got, want := vtReply.String(), "\x1b[?0u\x1b[?1;2c"; got != want {
		t.Fatalf("Kitty probe reply = %q, want %q", got, want)
	}
	s.handleInput(c, []byte("\x1b[27;2;13~"))
	s.handleInput(c, []byte("\x1b[27;5;13~"))
	if got, want := readAndTruncate(), "\x1b[13;2u\x1b[13;5u"; got != want {
		t.Fatalf("Kitty modified Enter = %q, want %q", got, want)
	}

	// 3. App pops Kitty and enables xterm modifyOtherKeys=2.
	if _, err := p.vt.Write([]byte("\x1b[<u\x1b[>4;2m")); err != nil {
		t.Fatalf("enable modifyOtherKeys: %v", err)
	}
	s.handleInput(c, []byte("\x1b[27;2;13~"))
	s.handleInput(c, []byte("\x1b[27;5;13~"))
	if got, want := readAndTruncate(), "\x1b[27;2;13~\x1b[27;5;13~"; got != want {
		t.Fatalf("modifyOtherKeys modified Enter = %q, want %q", got, want)
	}

	// 4. App disables modifyOtherKeys -> back to legacy CR.
	if _, err := p.vt.Write([]byte("\x1b[>4;0m")); err != nil {
		t.Fatalf("disable modifyOtherKeys: %v", err)
	}
	s.handleInput(c, []byte("\x1b[27;2;13~"))
	if got, want := readAndTruncate(), "\r"; got != want {
		t.Fatalf("post-disable Shift+Enter = %q, want %q", got, want)
	}
}

// TestLastWindowBindingTogglesBack covers prefix+l (tmux last-window): the
// previous window is recorded on every switch, the chord toggles between the
// two windows, and a deleted last window degrades to a no-op.
func TestLastWindowBindingTogglesBack(t *testing.T) {
	if !isExactBinding("l") {
		t.Fatal("prefix l is not registered")
	}
	s, c := newHelpServer(80, 24)
	// A second window with its own pane, the way prefix+c would create it.
	s.sess.windows.insert(1, &window{tree: layout.New(3), activePane: 3, name: "other"})
	s.sess.panes[3] = &pane{id: 3, vt: vt10x.New(vt10x.WithSize(39, 23))}

	// Selecting it records window 0 as the last window.
	s.selectWindow(1)
	if got := (sessionPos{s.sess.activeWindow().displayNumber(), s.sess.windows.last.displayNumber()}); got != (sessionPos{1, 0}) {
		t.Fatalf("after select: active=%d last=%d, want 1/0", got.active, got.last)
	}

	// prefix+l switches back, and pressing it again returns to window 1.
	s.handleInput(c, []byte("\x01l"))
	if got := (sessionPos{s.sess.activeWindow().displayNumber(), s.sess.windows.last.displayNumber()}); got != (sessionPos{0, 1}) {
		t.Fatalf("after last-window: active=%d last=%d, want 0/1", got.active, got.last)
	}
	s.handleInput(c, []byte("\x01l"))
	if got := (sessionPos{s.sess.activeWindow().displayNumber(), s.sess.windows.last.displayNumber()}); got != (sessionPos{1, 0}) {
		t.Fatalf("after second last-window: active=%d last=%d, want 1/0", got.active, got.last)
	}

	// Once the last window is gone the chord is a no-op and clears the
	// stale pointer instead of switching to a dead window.
	s.sess.windows.remove(s.sess.windowAt(0), nil)
	s.handleInput(c, []byte("\x01l"))
	if got := (sessionPos{s.sess.activeWindow().displayNumber(), s.sess.windows.last.displayNumber()}); got != (sessionPos{1, -1}) {
		t.Fatalf("after stale last-window: active=%d last=%d, want 1/-1", got.active, got.last)
	}
}

// sessionPos compares active/last pairs in TestLastWindowBindingTogglesBack.
type sessionPos struct{ active, last int }

func TestSplitPrefixBindings(t *testing.T) {
	// "|" and "-" replace the tmux-style "%" and "\"" split keys.
	for _, seq := range []string{"|", "-"} {
		if !isExactBinding(seq) {
			t.Errorf("prefix %q is not bound", seq)
		}
	}
	for _, legacy := range []string{"%", "\""} {
		if isExactBinding(legacy) {
			t.Errorf("legacy split key %q is still bound", legacy)
		}
	}
}

func TestTogglePaneZoomActionFocusesAndRestores(t *testing.T) {
	s, c := newHelpServer(80, 24)
	w := s.activeWindow()
	_, inner := zoomRects(80, 23)

	// A double-click on the inactive pane focuses and floats it.
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionTogglePaneZoom{PaneID: 2}})
	if !w.zoomed || w.activePane != 2 {
		t.Fatalf("double-click zoom = zoomed:%v active:%d, want true/2", w.zoomed, w.activePane)
	}
	if cols, rows := s.sess.panes[2].vt.Size(); cols != inner.W || rows != inner.H {
		t.Fatalf("zoomed pane size = %dx%d, want %dx%d", cols, rows, inner.W, inner.H)
	}

	// Double-clicking a different exposed pane moves the overlay to it.
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionTogglePaneZoom{PaneID: 1}})
	if !w.zoomed || w.activePane != 1 {
		t.Fatalf("double-click switch = zoomed:%v active:%d, want true/1", w.zoomed, w.activePane)
	}
	if cols, rows := s.sess.panes[1].vt.Size(); cols != inner.W || rows != inner.H {
		t.Fatalf("switched zoom pane size = %dx%d, want %dx%d", cols, rows, inner.W, inner.H)
	}
	if cols, rows := s.sess.panes[2].vt.Size(); cols != 39 || rows != 23 {
		t.Fatalf("old zoom pane size = %dx%d, want normal 39x23", cols, rows)
	}

	// Double-clicking the floating pane restores the split.
	s.handleClientMessage(clientMsg{cli: c, msg: protocol.ActionTogglePaneZoom{PaneID: 1}})
	if w.zoomed {
		t.Fatal("double-click on floating pane did not restore the split")
	}
	if cols, rows := s.sess.panes[1].vt.Size(); cols != 40 || rows != 23 {
		t.Fatalf("restored pane size = %dx%d, want normal 40x23", cols, rows)
	}
}

func TestCyclePaneResizesZoomedOverlay(t *testing.T) {
	s, _ := newHelpServer(80, 24)
	w := s.activeWindow()
	w.zoomed = true
	s.relayout()
	_, inner := zoomRects(80, 23)

	s.cyclePane()
	if w.activePane != 2 {
		t.Fatalf("cycle pane active = %d, want 2", w.activePane)
	}
	if cols, rows := s.sess.panes[2].vt.Size(); cols != inner.W || rows != inner.H {
		t.Fatalf("new zoomed pane size = %dx%d, want %dx%d", cols, rows, inner.W, inner.H)
	}
	if cols, rows := s.sess.panes[1].vt.Size(); cols != 40 || rows != 23 {
		t.Fatalf("old zoomed pane size = %dx%d, want normal 40x23", cols, rows)
	}
}

func repeatWindowFrameSplitterX(t *testing.T, c *clientConn) int {
	t.Helper()
	if c.frame == nil || len(c.frame.Splitters) != 1 {
		t.Fatalf("frame splitters = %+v, want exactly one", c.frame)
	}
	return c.frame.Splitters[0].X
}

func TestPrefixStateMachineRepeatsCtrlArrowResize(t *testing.T) {
	s, c := newHelpServer(80, 24)
	s.broadcast()
	startX := repeatWindowFrameSplitterX(t, c)

	// One prefix, then three Ctrl-Right presses. Both key-event layouts are
	// regression-covered: several sequences in one Input and one per Input.
	s.handleInput(c, []byte("\x01"+strings.Repeat("\x1b[1;5C", 2)))
	if got := repeatWindowFrameSplitterX(t, c); got != startX+4 {
		t.Fatalf("two Ctrl-Right presses = X:%d, want X:%d", got, startX+4)
	}
	if !c.repeatArmed {
		t.Fatal("repeatable resize binding did not open a repeat window")
	}

	s.handleInput(c, []byte("\x1b[1;5C"))
	if got := repeatWindowFrameSplitterX(t, c); got != startX+6 {
		t.Fatalf("third Ctrl-Right press = X:%d, want X:%d", got, startX+6)
	}

	// A different direction is also repeatable, including the rxvt encoding.
	s.handleInput(c, []byte("\x1b[5D"))
	if got := repeatWindowFrameSplitterX(t, c); got != startX+4 {
		t.Fatalf("rxvt Ctrl-Left repeat = X:%d, want X:%d", got, startX+4)
	}

	// A fresh prefix chord still works while the repeat window is active.
	s.handleInput(c, []byte("\x01\x1b[1;5D"))
	if got := repeatWindowFrameSplitterX(t, c); got != startX+2 {
		t.Fatalf("prefix Ctrl-Left after repeat = X:%d, want X:%d", got, startX+2)
	}
}

func TestPrefixStateMachineEndsCtrlArrowRepeat(t *testing.T) {
	for _, tc := range []struct {
		name       string
		endRepeat  func(*clientConn)
		otherInput []byte
	}{
		{
			name:       "other key",
			otherInput: []byte("x"),
		},
		{
			name:       "partial escape sequence",
			otherInput: []byte("\x1b[1;5"),
		},
		{
			name: "timeout",
			endRepeat: func(c *clientConn) {
				c.repeatAt = time.Now().Add(-repeatTimeout - time.Millisecond)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, c := newHelpServer(80, 24)
			f, err := os.CreateTemp(t.TempDir(), "pane-input")
			if err != nil {
				t.Fatalf("temp pane input: %v", err)
			}
			defer f.Close()
			s.sess.activePane().ptmx = f
			s.broadcast()
			startX := repeatWindowFrameSplitterX(t, c)

			s.handleInput(c, []byte("\x01\x1b[1;5C"))
			if got := repeatWindowFrameSplitterX(t, c); got != startX+2 {
				t.Fatalf("first resize = X:%d, want X:%d", got, startX+2)
			}
			if tc.otherInput != nil {
				s.handleInput(c, tc.otherInput)
			}
			if tc.endRepeat != nil {
				tc.endRepeat(c)
			}

			s.handleInput(c, []byte("\x1b[1;5C"))
			if got := repeatWindowFrameSplitterX(t, c); got != startX+2 {
				t.Fatalf("Ctrl-Right after repeat ended = X:%d, want X:%d", got, startX+2)
			}
			if c.repeatArmed {
				t.Fatal("repeat window stayed active")
			}
			wantRaw := "\x1b[1;5C"
			if tc.otherInput != nil {
				wantRaw = string(tc.otherInput) + wantRaw
			}
			raw, err := os.ReadFile(f.Name())
			if err != nil {
				t.Fatalf("read pane input: %v", err)
			}
			if string(raw) != wantRaw {
				t.Fatalf("pane input = %q, want %q", raw, wantRaw)
			}
		})
	}
}

func TestForceKillPaneWithoutClientKeepsOtherPanes(t *testing.T) {
	s, _ := newHelpServer(80, 24)
	dir := t.TempDir()
	target, err := os.CreateTemp(dir, "target")
	if err != nil {
		t.Fatalf("temp target pty: %v", err)
	}
	other, err := os.CreateTemp(dir, "other")
	if err != nil {
		t.Fatalf("temp other pty: %v", err)
	}
	defer other.Close()
	s.sess.panes[1].ptmx = target
	s.sess.panes[2].ptmx = other

	now := time.Now()
	s.paneKillDeadlines = map[int]time.Time{1: now, 99: now}
	s.expirePaneKills(now)
	if s.shutdownRequested || len(s.paneKillDeadlines) != 0 {
		t.Fatal("escalation changed shutdown state or retained expired kills")
	}
	if _, err := target.Write([]byte("x")); err == nil {
		t.Fatal("target pane's pty is still open")
	}
	if _, err := other.Write([]byte("x")); err != nil {
		t.Fatalf("unrelated pane's pty was closed: %v", err)
	}
	if _, ok := s.sess.panes[1]; !ok {
		t.Fatal("forceKillPane removed the pane instead of waiting for its exit event")
	}

}

func newThreePaneCreationOrderServer() *Server {
	s, _ := newHelpServer(80, 24)
	w := s.activeWindow()
	// newHelpServer starts with panes 1 and 2 (DFS [1, 2]). Splitting pane 1
	// yields DFS [1, 3, 2] while creation / prefix+q order is [1, 2, 3].
	p3 := &pane{id: 3}
	p3.initTerminal(39, 11)
	s.sess.panes[3] = p3
	w.tree.Split(1, 3, layout.Horizontal)
	s.relayout()
	return s
}

func TestPaneExitFocusesPreviousInCreationOrderUnlessFirst(t *testing.T) {
	// Closing active pane 3 (#2) selects previous pane 2 (#1), not DFS neighbor 1.
	s := newThreePaneCreationOrderServer()
	w := s.activeWindow()
	w.activePane = 3
	if s.handlePaneExit(3) {
		t.Fatal("closing pane 3 ended the session")
	}
	if w.activePane != 2 {
		t.Fatalf("after closing pane 3, activePane = %d, want previous pane 2", w.activePane)
	}
	// Closing active pane 2 (#1) selects previous pane 1 (#0).
	if s.handlePaneExit(2) {
		t.Fatal("closing pane 2 ended the session")
	}
	if w.activePane != 1 {
		t.Fatalf("after closing pane 2, activePane = %d, want previous pane 1", w.activePane)
	}

	// Closing the first pane (#0, ID 1) selects the new first pane (ID 2, not DFS neighbor 3).
	s = newThreePaneCreationOrderServer()
	w = s.activeWindow()
	w.activePane = 1
	if s.handlePaneExit(1) {
		t.Fatal("closing first pane ended the session")
	}
	if w.activePane != 2 {
		t.Fatalf("after closing first pane 1, activePane = %d, want new first pane 2", w.activePane)
	}

	// Closing an inactive pane leaves focus unchanged.
	s = newThreePaneCreationOrderServer()
	w = s.activeWindow()
	w.activePane = 3
	if s.handlePaneExit(2) {
		t.Fatal("closing inactive pane ended the session")
	}
	if w.activePane != 3 {
		t.Fatalf("after closing inactive pane 2, activePane = %d, want unchanged 3", w.activePane)
	}

	// Real sessions start pane IDs at 0; closing pane 1 must focus pane 0.
	s0, _ := newHelpServer(80, 24)
	p0 := &pane{id: 0}
	p0.initTerminal(39, 23)
	p1 := &pane{id: 1}
	p1.initTerminal(39, 23)
	s0.sess.panes = map[int]*pane{0: p0, 1: p1}
	w0 := s0.activeWindow()
	w0.tree = layout.New(0)
	w0.tree.Split(0, 1, layout.Vertical)
	w0.activePane = 1
	if s0.handlePaneExit(1) {
		t.Fatal("closing pane 1 ended the session")
	}
	if w0.activePane != 0 {
		t.Fatalf("after closing pane 1, activePane = %d, want pane 0", w0.activePane)
	}
}

func TestMovePaneUpdatesSourceActivePaneToPrevious(t *testing.T) {
	s := newThreePaneCreationOrderServer()
	w0 := s.activeWindow()
	w0.activePane = 3
	if !s.sess.movePaneToWindow(3, protocol.MoveTargetNew, s.contentRect()) {
		t.Fatal("movePaneToWindow to new window failed")
	}
	if w0.activePane != 2 {
		t.Fatalf("source window activePane after moving pane 3 = %d, want previous pane 2", w0.activePane)
	}

	s = newThreePaneCreationOrderServer()
	w0 = s.activeWindow()
	p4 := &pane{id: 4}
	p4.initTerminal(80, 23)
	s.sess.panes[4] = p4
	s.sess.windows.insert(1, &window{tree: layout.New(4), activePane: 4, name: "win1"})
	w0.activePane = 3
	if !s.sess.movePaneToWindow(3, 1, s.contentRect()) {
		t.Fatal("movePaneToWindow to existing window failed")
	}
	if w0.activePane != 2 {
		t.Fatalf("source window activePane after moving pane 3 to win1 = %d, want previous pane 2", w0.activePane)
	}
}
