package server

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/demongiggle/qmm/internal/layout"
	"github.com/demongiggle/qmm/internal/protocol"
)

func newRestartUnitServer(t *testing.T) (*Server, string) {
	t.Helper()
	t.Setenv("SHELL", "/bin/sh")
	dir := t.TempDir()
	s := &Server{
		sess:          newSession(),
		cols:          80,
		rows:          24,
		sock:          filepath.Join(dir, "default"),
		configLogPath: filepath.Join(dir, "server.log"),
	}
	s.sess.name = "default"
	s.sess.exitCh = make(chan int, 64)
	s.sess.stopping = make(chan struct{})
	t.Cleanup(func() {
		for _, p := range s.sess.panes {
			if p.ptmx != nil {
				p.kill()
			}
		}
	})
	return s, dir
}

func addRestartStubPane(s *Server, id int) {
	s.sess.panes[id] = &pane{id: id}
	if id >= s.sess.nextPaneID {
		s.sess.nextPaneID = id + 1
	}
}

func takeClientQueue(c *clientConn) []interface{} {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	queue := c.queue
	c.queue = nil
	return queue
}

func hasNotice(c *clientConn, substr string) bool {
	for _, msg := range takeClientQueue(c) {
		if notice, ok := msg.(protocol.Notice); ok && strings.Contains(notice.Text, substr) {
			return true
		}
	}
	return false
}

func validRestartFile(dir string) restartFile {
	return restartFile{
		Version:      restartFileVersion,
		ActiveWindow: 0,
		Windows: []restartWindow{{
			Name:       "dev",
			PinnedName: true,
			ActivePane: 1,
			Zoomed:     true,
			Tree:       testTwoPaneSpec(),
			Panes: []savedPane{
				{CWD: dir},
				{CWD: dir, Command: []string{"sleep", "5"}},
			},
		}},
	}
}

func TestCaptureRestartStatePreservesOrderAndFocus(t *testing.T) {
	s, _ := newRestartUnitServer(t)
	t1 := layout.New(10)
	t1.Split(10, 11, layout.Vertical)
	t2 := layout.New(20)
	t2.Split(20, 21, layout.Horizontal)
	for _, id := range []int{10, 11, 20, 21} {
		addRestartStubPane(s, id)
	}
	w0 := &window{name: "alpha", pinnedName: true, activePane: 11, zoomed: true, tree: t1}
	w1 := &window{name: "beta", activePane: 20, tree: t2}
	s.sess.windows.add(w0)
	s.sess.windows.add(w1)
	s.sess.windows.activate(w0)

	rf, err := s.captureRestartState()
	if err != nil {
		t.Fatalf("captureRestartState: %v", err)
	}
	if rf.Version != restartFileVersion || rf.ActiveWindow != 0 {
		t.Fatalf("snapshot header = version:%d active:%d, want %d/0", rf.Version, rf.ActiveWindow, restartFileVersion)
	}
	if len(rf.Windows) != 2 {
		t.Fatalf("windows = %d, want 2", len(rf.Windows))
	}
	if rf.Windows[0].Name != "alpha" || !rf.Windows[0].PinnedName || !rf.Windows[0].Zoomed {
		t.Fatalf("window 0 = %+v, want pinned zoomed alpha", rf.Windows[0])
	}
	if rf.Windows[0].ActivePane != 1 {
		t.Fatalf("window 0 active pane = %d, want 1", rf.Windows[0].ActivePane)
	}
	if !reflect.DeepEqual(rf.Windows[0].Tree, t1.Spec()) {
		t.Fatalf("window 0 tree = %+v, want %+v", rf.Windows[0].Tree, t1.Spec())
	}
	if len(rf.Windows[0].Panes) != 2 || len(rf.Windows[1].Panes) != 2 {
		t.Fatalf("pane counts = %d/%d, want 2/2", len(rf.Windows[0].Panes), len(rf.Windows[1].Panes))
	}
	if rf.Windows[1].Name != "beta" || rf.Windows[1].PinnedName || rf.Windows[1].Zoomed {
		t.Fatalf("window 1 = %+v, want unpinned beta", rf.Windows[1])
	}
	if rf.Windows[1].ActivePane != 0 {
		t.Fatalf("window 1 active pane = %d, want 0", rf.Windows[1].ActivePane)
	}
	if !reflect.DeepEqual(rf.Windows[1].Tree, t2.Spec()) {
		t.Fatalf("window 1 tree = %+v, want %+v", rf.Windows[1].Tree, t2.Spec())
	}
}

func TestRestartSnapshotRoundTripPermissionsAndValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "default.restart.toml")
	rf := validRestartFile(dir)
	if err := writeRestartSnapshot(path, rf); err != nil {
		t.Fatalf("writeRestartSnapshot: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("snapshot permissions = %o, want 600", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != filepath.Base(path) {
		t.Fatalf("snapshot dir entries = %v, want only the snapshot", entries)
	}
	got, err := loadRestartSnapshot(path)
	if err != nil {
		t.Fatalf("loadRestartSnapshot: %v", err)
	}
	if !reflect.DeepEqual(got, &rf) {
		t.Fatalf("round trip = %+v, want %+v", got, &rf)
	}

	invalid := []struct {
		name string
		edit func(*restartFile)
	}{
		{"no windows", func(f *restartFile) { f.Windows = nil }},
		{"active window out of range", func(f *restartFile) { f.ActiveWindow = 1 }},
		{"active pane out of range", func(f *restartFile) { f.Windows[0].ActivePane = 2 }},
		{"tree pane count mismatch", func(f *restartFile) { f.Windows[0].Panes = append(f.Windows[0].Panes, savedPane{}) }},
		{"invalid command", func(f *restartFile) { f.Windows[0].Panes[1].Command = []string{"", "x"} }},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			bad := validRestartFile(dir)
			tc.edit(&bad)
			if err := writeRestartSnapshot(path, bad); err != nil {
				t.Fatalf("write invalid snapshot: %v", err)
			}
			if _, err := loadRestartSnapshot(path); err == nil {
				t.Fatal("loadRestartSnapshot accepted an invalid snapshot")
			}
		})
	}

	t.Run("malformed", func(t *testing.T) {
		if err := os.WriteFile(path, []byte("not toml"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadRestartSnapshot(path); err == nil {
			t.Fatal("loadRestartSnapshot accepted invalid TOML")
		}
	})
	t.Run("newer version", func(t *testing.T) {
		if err := os.WriteFile(path, []byte("version = 2\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := loadRestartSnapshot(path)
		if err == nil || !strings.Contains(err.Error(), "newer") {
			t.Fatalf("newer version error = %v, want newer-version error", err)
		}
	})
	t.Run("non-positive version", func(t *testing.T) {
		for _, ver := range []int{0, -1} {
			bad := validRestartFile(dir)
			bad.Version = ver
			if err := writeRestartSnapshot(path, bad); err != nil {
				t.Fatalf("write version %d snapshot: %v", ver, err)
			}
			_, err := loadRestartSnapshot(path)
			if err == nil || !strings.Contains(err.Error(), "invalid") {
				t.Fatalf("version %d error = %v, want invalid-version error", ver, err)
			}
		}
	})
	t.Run("invalid UTF-8", func(t *testing.T) {
		bad := validRestartFile(dir)
		bad.Windows[0].Name = string([]byte{0xff})
		if err := validateRestartFile(&bad); err == nil {
			t.Fatal("validateRestartFile accepted an invalid UTF-8 name")
		}
		bad = validRestartFile(dir)
		bad.Windows[0].Panes[0].CWD = string([]byte{0xff})
		if err := validateRestartFile(&bad); err == nil {
			t.Fatal("validateRestartFile accepted an invalid UTF-8 cwd")
		}
	})
}

func TestRestoreRestartStateOrdersWindowsAndConsumesSnapshot(t *testing.T) {
	s, _ := newRestartUnitServer(t)
	dir := t.TempDir()
	rf := restartFile{
		Version:      restartFileVersion,
		ActiveWindow: 1,
		Windows: []restartWindow{
			{
				Name: "first", PinnedName: true, ActivePane: 1,
				Tree:  testTwoPaneSpec(),
				Panes: []savedPane{{CWD: dir}, {CWD: dir}},
			},
			{
				Name: "second", ActivePane: 1, Zoomed: true,
				Tree:  testTwoPaneSpec(),
				Panes: []savedPane{{CWD: dir}, {CWD: dir}},
			},
		},
	}
	path := s.restartSnapshotPath()
	if err := writeRestartSnapshot(path, rf); err != nil {
		t.Fatalf("writeRestartSnapshot: %v", err)
	}
	if !s.restoreRestartState() {
		t.Fatal("restoreRestartState reported no restored windows")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("snapshot still present after restore: %v", err)
	}
	if got := len(s.sess.windows.ordered); got != 2 {
		t.Fatalf("restored windows = %d, want 2", got)
	}
	w0, w1 := s.sess.windows.ordered[0], s.sess.windows.ordered[1]
	if w0.name != "first" || !w0.pinnedName || w0.zoomed {
		t.Fatalf("window 0 = %+v", w0)
	}
	if w1.name != "second" || w1.pinnedName || !w1.zoomed {
		t.Fatalf("window 1 = %+v", w1)
	}
	if s.sess.activeWindow() != w1 {
		t.Fatal("active window was not restored")
	}
	if s.sess.windows.last != nil {
		t.Fatal("last-window pointer was restored")
	}
	for i, w := range []*window{w0, w1} {
		ids := w.tree.Panes()
		if len(ids) != 2 || w.activePane != ids[rf.Windows[i].ActivePane] {
			t.Fatalf("window %d active pane = %d, want leaf %d (%d)", i, w.activePane, rf.Windows[i].ActivePane, ids[rf.Windows[i].ActivePane])
		}
		if w.frozen {
			t.Fatalf("window %d unexpectedly restored frozen", i)
		}
		for _, id := range ids {
			p := s.sess.panes[id]
			if p == nil {
				t.Fatalf("window %d pane %d missing", i, id)
			}
			if p.cmd == nil || p.cmd.Dir != dir {
				t.Fatalf("window %d pane %d cwd = %v, want %q", i, id, p.cmd, dir)
			}
		}
	}
	outer, inner := zoomRects(s.contentRect().W, s.contentRect().H)
	_ = outer
	if gotW, gotH := s.sess.panes[w1.activePane].vt.Size(); gotW != inner.W || gotH != inner.H {
		t.Fatalf("zoomed pane size = %dx%d, want %dx%d", gotW, gotH, inner.W, inner.H)
	}
	if s.restoreRestartState() {
		t.Fatal("restart snapshot was restored a second time")
	}
	if len(s.sess.windows.ordered) != 2 {
		t.Fatal("second restore attempt changed windows")
	}
}

func TestRestoreRestartStateDiscardsInvalidSnapshot(t *testing.T) {
	cases := []struct {
		name    string
		content string
		wantLog string
	}{
		{"malformed", "not toml", "could not parse"},
		{"newer", "version = 2\n", "newer than supported"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newRestartUnitServer(t)
			path := s.restartSnapshotPath()
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			if s.restoreRestartState() {
				t.Fatal("invalid snapshot reported restored")
			}
			if len(s.sess.windows.ordered) != 0 {
				t.Fatal("invalid snapshot created windows")
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("invalid snapshot was not removed: %v", err)
			}
			logData, err := os.ReadFile(s.configLogPath)
			if err != nil || !strings.Contains(string(logData), tc.wantLog) || !strings.Contains(string(logData), "restart warning") {
				t.Fatalf("server log = %q, err=%v; want %q", logData, err, tc.wantLog)
			}
		})
	}
}

func TestSpawnSavedWindowFallsBackOnBadCommand(t *testing.T) {
	s, _ := newRestartUnitServer(t)
	dir := t.TempDir()
	w, warnings, err := s.spawnSavedWindow(layout.New(1).Spec(), []savedPane{{CWD: dir, Command: []string{"\x00"}}}, "restart window 1")
	if err != nil {
		t.Fatalf("spawnSavedWindow fallback failed: %v", err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "restart window 1 pane 1") {
		t.Fatalf("warnings = %v, want one prefixed fallback warning", warnings)
	}
	ids := w.tree.Panes()
	p := s.sess.panes[ids[0]]
	if p == nil || p.cmd == nil || p.cmd.Dir != dir {
		t.Fatalf("fallback pane = %+v, want idle shell in %q", p, dir)
	}
}

func TestRestoreRestartStateWarnsAndFallsBackOnBadCommand(t *testing.T) {
	s, _ := newRestartUnitServer(t)
	dir := t.TempDir()
	rf := restartFile{
		Version:      restartFileVersion,
		ActiveWindow: 0,
		Windows: []restartWindow{{
			Name:       "fallback",
			ActivePane: 0,
			Tree:       layout.New(1).Spec(),
			Panes:      []savedPane{{CWD: dir, Command: []string{"\x00"}}},
		}},
	}
	path := s.restartSnapshotPath()
	if err := writeRestartSnapshot(path, rf); err != nil {
		t.Fatalf("writeRestartSnapshot: %v", err)
	}
	if !s.restoreRestartState() {
		t.Fatal("restoreRestartState failed on fallback command")
	}
	if got := len(s.sess.windows.ordered); got != 1 {
		t.Fatalf("restored windows = %d, want 1", got)
	}
	w := s.sess.windows.ordered[0]
	if w.name != "fallback" {
		t.Fatalf("restored window name = %q, want fallback", w.name)
	}
	ids := w.tree.Panes()
	p := s.sess.panes[ids[0]]
	if p == nil || p.cmd == nil || p.cmd.Dir != dir {
		t.Fatalf("fallback pane = %+v, want idle shell in %q", p, dir)
	}
	logData, err := os.ReadFile(s.configLogPath)
	if err != nil || !strings.Contains(string(logData), "restart warning") ||
		!strings.Contains(string(logData), "restart window 1 pane 1") {
		t.Fatalf("server.log = %q, err=%v; want fallback warning", logData, err)
	}
}

func TestRestoreRestartStateReturnsFalseWhenSpawnFails(t *testing.T) {
	s, _ := newRestartUnitServer(t)
	path := s.restartSnapshotPath()
	rf := validRestartFile(t.TempDir())
	if err := writeRestartSnapshot(path, rf); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", filepath.Join(t.TempDir(), "missing-shell"))
	if s.restoreRestartState() {
		t.Fatal("restoreRestartState succeeded with a missing shell")
	}
	if len(s.sess.windows.ordered) != 0 || len(s.sess.panes) != 0 {
		t.Fatalf("failed restore left session state: windows=%d panes=%d", len(s.sess.windows.ordered), len(s.sess.panes))
	}
	logData, err := os.ReadFile(s.configLogPath)
	if err != nil || !strings.Contains(string(logData), "could not restore window") {
		t.Fatalf("server log = %q, err=%v; want restore failure warning", logData, err)
	}
}

func TestPrefixROpensRestartConfirmationAndCancels(t *testing.T) {
	if !isExactBinding("R") {
		t.Fatal("prefix R is not registered")
	}
	s, c := newHelpServer(80, 24)
	s.sock = filepath.Join(t.TempDir(), "default")
	fireBinding(s, c, "R")
	if !c.confirmOpen || c.confirmMode != confirmRestart {
		t.Fatalf("prefix R confirmation = open:%v mode:%d, want restart modal", c.confirmOpen, c.confirmMode)
	}
	if s.restartRequested {
		t.Fatal("opening the restart dialog armed a restart")
	}
	if c.frame == nil {
		t.Fatal("restart confirmation binding did not render a frame")
	}
	f := *c.frame
	text := frameText(f)
	for _, want := range []string{
		"RESTART SESSION", confirmRestartQuestion, confirmRestartDetail,
		"y/Enter: restart", "n/Esc: cancel",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("restart confirmation missing %q:\n%s", want, text)
		}
	}
	if f.CursorVisible || len(f.Panes) != 0 || len(f.Tabs) != 0 {
		t.Error("restart confirmation should hide pane interaction")
	}

	// Ordinary typing is swallowed with a notice.
	s.handleInput(c, []byte("x"))
	if !c.confirmOpen || s.restartRequested {
		t.Fatal("typing changed the pending restart")
	}
	if !hasNotice(c, "answer y or n") {
		t.Fatal("swallowed key did not enqueue an answer y/n notice")
	}

	// Cancel keys dismiss without writing a snapshot.
	for _, cancel := range []string{"n", "N", "q", "Q", "\x1b", "\x03"} {
		s, c := newHelpServer(80, 24)
		dir := t.TempDir()
		s.sock = filepath.Join(dir, "default")
		fireBinding(s, c, "R")
		s.handleInput(c, []byte(cancel))
		if c.confirmOpen || s.restartRequested {
			t.Errorf("cancel key %q = open:%v restart:%v", cancel, c.confirmOpen, s.restartRequested)
		}
		if _, err := os.Stat(s.restartSnapshotPath()); !os.IsNotExist(err) {
			t.Errorf("cancel key %q wrote a restart snapshot", cancel)
		}
	}
}

func TestPrefixRConfirmWritesRestartSnapshot(t *testing.T) {
	for _, confirm := range []string{"y", "Y", "\r", "\n"} {
		s, c := newHelpServer(80, 24)
		s.sock = filepath.Join(t.TempDir(), "default")
		fireBinding(s, c, "R")
		if shutdown := s.handleClientMessage(clientMsg{cli: c, msg: protocol.Input{Data: []byte(confirm)}}); shutdown {
			t.Errorf("confirm key %q requested shutdown", confirm)
		}
		if c.confirmOpen {
			t.Errorf("confirm key %q left restart dialog open", confirm)
		}
		if !s.restartRequested || s.restartRequester != c {
			t.Errorf("confirm key %q = requested:%v requester:%p", confirm, s.restartRequested, s.restartRequester)
		}
		rf, err := loadRestartSnapshot(s.restartSnapshotPath())
		if err != nil || rf == nil || len(rf.Windows) != 1 {
			t.Errorf("confirm key %q snapshot = %+v, err=%v", confirm, rf, err)
		}
	}
}

func TestRestartBlocksOnFrozenWindows(t *testing.T) {
	t.Run("active frozen binding", func(t *testing.T) {
		s, c := newHelpServer(80, 24)
		s.sock = filepath.Join(t.TempDir(), "default")
		s.activeWindow().frozen = true
		fireBinding(s, c, "R")
		if c.confirmOpen || s.restartRequested {
			t.Fatal("frozen active window opened restart confirmation")
		}
		if !c.frozenWarningOpen {
			t.Fatal("frozen active window did not show the frozen warning")
		}
		if c.frame == nil {
			t.Fatal("frozen warning did not render a frame")
		}
		if got := frameText(*c.frame); !strings.Contains(got, "thaw frozen windows before restarting the session") {
			t.Fatalf("frozen warning missing restarting wording:\n%s", got)
		}
	})

	t.Run("inactive frozen window warning", func(t *testing.T) {
		s, c := newMovePaneTestServer(80, 24)
		s.sock = filepath.Join(t.TempDir(), "default")
		s.sess.windowAt(1).frozen = true
		fireBinding(s, c, "R")
		if c.confirmOpen || s.restartRequested {
			t.Fatal("inactive frozen window opened restart confirmation")
		}
		if !c.frozenWarningOpen {
			t.Fatal("inactive frozen window did not show the frozen warning")
		}
		if c.frame == nil {
			t.Fatal("frozen warning did not render a frame")
		}
		if got := frameText(*c.frame); !strings.Contains(got, "thaw frozen windows before restarting the session") {
			t.Fatalf("frozen warning missing restarting wording:\n%s", got)
		}
	})

	t.Run("prepare restart rejects frozen window", func(t *testing.T) {
		s, _ := newRestartUnitServer(t)
		w, err := s.sess.newWindow(80, 23)
		if err != nil {
			t.Fatalf("newWindow: %v", err)
		}
		w.frozen = true
		if err := s.prepareRestart(); err == nil || !strings.Contains(err.Error(), "frozen") {
			t.Fatalf("prepareRestart error = %v, want frozen-window refusal", err)
		}
		if _, err := os.Stat(s.restartSnapshotPath()); !os.IsNotExist(err) {
			t.Fatal("frozen refusal wrote a restart snapshot")
		}
	})
}

func TestRestartBindingDropdownAllowlistAndHelp(t *testing.T) {
	if !dropdownAllowedBinding("R") {
		t.Fatal("restart chord is not allowed while the drop-down panel is open")
	}
	if frozenWindowBinding("R") {
		t.Fatal("restart chord must not be allowed in frozen windows")
	}
	s, c := newHelpServer(80, 24)
	attachTestDropdownPane(t, s, "drop")
	s.sess.dropdown.open = true
	fireBinding(s, c, "R")
	if !c.confirmOpen || c.confirmMode != confirmRestart {
		t.Fatalf("prefix R with dropdown open = open:%v mode:%d, want restart confirmation", c.confirmOpen, c.confirmMode)
	}

	found := false
	for _, sec := range helpSections {
		for _, item := range sec.Items {
			if item.Key == "C-a R" && item.Desc == "Restart session (y/n)" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("helpSections missing the restart row")
	}
	comp := &clientView{menuView: menuView{menu: menuHelp}}
	text := frameText(comp.compose(newTestSession(), 120, 24, true))
	if !strings.Contains(text, "C-a R") || !strings.Contains(text, "Restart session (y/n)") {
		t.Fatalf("help frame missing restart row:\n%s", text)
	}
}

func TestStartRestartGuardsDuplicateRequests(t *testing.T) {
	s, _ := newRestartUnitServer(t)
	if _, err := s.sess.newWindow(80, 23); err != nil {
		t.Fatalf("newWindow: %v", err)
	}
	if err := s.prepareRestart(); err != nil {
		t.Fatalf("prepareRestart: %v", err)
	}
	s.restartRequested = true
	if err := s.prepareRestart(); err == nil || !strings.Contains(err.Error(), "already restarting") {
		t.Fatalf("duplicate prepareRestart error = %v, want already-restarting refusal", err)
	}
	// startRestart is a no-op once an earlier restart has been armed.
	requester := &clientConn{}
	s.startRestart(requester)
	if s.restartRequester == requester {
		t.Fatal("duplicate startRestart replaced the armed restart requester")
	}
}

func TestRestartSnapshotWriteFailureKeepsSession(t *testing.T) {
	s, c := newHelpServer(80, 24)
	dir := t.TempDir()
	s.sock = filepath.Join(dir, "default")
	// Make the snapshot destination a directory so the atomic rename fails.
	if err := os.Mkdir(s.restartSnapshotPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	fireBinding(s, c, "R")
	s.handleInput(c, []byte("y"))
	if c.confirmOpen {
		t.Fatal("failed restart left the confirmation open")
	}
	if s.restartRequested {
		t.Fatal("failed snapshot write armed a restart")
	}
	if !hasNotice(c, "could not restart session") {
		t.Fatal("write failure did not enqueue a notice")
	}
}

func TestInteractiveRestartRefusesClientWithoutCapability(t *testing.T) {
	s, c := newHelpServer(80, 24)
	s.sock = filepath.Join(t.TempDir(), "default")
	c.codec = protocol.NewCodec(nil)
	c.codec.SetCapabilities(protocol.CapKeyEvent | protocol.CapPaste)

	fireBinding(s, c, "R")
	if c.confirmOpen || s.restartRequested {
		t.Fatalf("legacy client prefix R = confirm:%v restart:%v, want refused", c.confirmOpen, s.restartRequested)
	}
	if !hasNotice(c, "does not support restart") {
		t.Fatal("legacy client prefix R did not enqueue a notice")
	}

	s.startRestart(c)
	if s.restartRequested || s.restartRequester != nil {
		t.Fatalf("startRestart armed restart for legacy client: requested:%v requester:%p", s.restartRequested, s.restartRequester)
	}
	if _, err := os.Stat(s.restartSnapshotPath()); !os.IsNotExist(err) {
		t.Fatal("legacy client refusal wrote a restart snapshot")
	}
	if !hasNotice(c, "does not support restart") {
		t.Fatal("legacy client startRestart did not enqueue a notice")
	}
}
