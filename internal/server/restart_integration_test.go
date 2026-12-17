package server

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/sessions"
)

func dialNegotiated(t *testing.T, sock string, cols, rows int) *testClient {
	t.Helper()
	conn, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	codec := protocol.NewCodec(conn)
	hello := protocol.ClientHello(protocol.Hello{Term: "xterm-256color", Cols: cols, Rows: rows})
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := codec.Send(hello); err != nil {
		t.Fatalf("hello: %v", err)
	}
	msg, err := codec.Recv()
	if err != nil {
		t.Fatalf("welcome: %v", err)
	}
	welcome, ok := msg.(protocol.Welcome)
	if !ok {
		t.Fatalf("first message = `%T`, want Welcome", msg)
	}
	caps, err := hello.AcceptWelcome(welcome)
	if err != nil {
		t.Fatalf("AcceptWelcome: %v", err)
	}
	codec.SetCapabilities(caps)
	_ = conn.SetDeadline(time.Time{})
	t.Cleanup(func() { _ = conn.Close() })
	return &testClient{t: t, conn: conn, codec: codec}
}

func sendControlRestart(t *testing.T, sock string) (protocol.Restarting, error) {
	t.Helper()
	conn, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		return protocol.Restarting{}, err
	}
	defer conn.Close()
	codec := protocol.NewCodec(conn)
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	hello := protocol.ClientHello(protocol.Hello{Term: "xterm-256color", Control: true, Cols: 80, Rows: 24})
	if err := codec.Send(hello); err != nil {
		return protocol.Restarting{}, err
	}
	msg, err := codec.Recv()
	if err != nil {
		return protocol.Restarting{}, err
	}
	welcome, ok := msg.(protocol.Welcome)
	if !ok {
		t.Fatalf("control handshake reply = %T, want Welcome", msg)
	}
	caps, err := hello.AcceptWelcome(welcome)
	if err != nil {
		return protocol.Restarting{}, err
	}
	codec.SetCapabilities(caps)
	if caps&protocol.CapRestart == 0 {
		t.Fatalf("control capabilities = %#x, missing CapRestart", caps)
	}
	if err := codec.Send(protocol.RestartRequest{}); err != nil {
		return protocol.Restarting{}, err
	}
	for {
		msg, err := codec.Recv()
		if err != nil {
			return protocol.Restarting{}, err
		}
		if restarting, ok := msg.(protocol.Restarting); ok {
			return restarting, nil
		}
	}
}

func activeTabIndex(f protocol.Frame) int {
	for _, tab := range f.Tabs {
		if tab.Active {
			return tab.Index
		}
	}
	return -1
}

func tabZoomed(f protocol.Frame, index int) bool {
	for _, tab := range f.Tabs {
		if tab.Index == index {
			return tab.Zoomed
		}
	}
	return false
}

func waitServerRun(t *testing.T, runErr <-chan error) {
	t.Helper()
	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("Run returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not exit")
	}
}

func shutdownTestSession(t *testing.T, sock string, runErr <-chan error) {
	t.Helper()
	conn, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil {
		t.Fatalf("dial for shutdown: %v", err)
	}
	if err := protocol.NewCodec(conn).Send(protocol.Shutdown{}); err != nil {
		_ = conn.Close()
		t.Fatalf("shutdown: %v", err)
	}
	_ = conn.Close()
	waitServerRun(t, runErr)
}

func compareFrameGeometry(t *testing.T, got, want protocol.Frame) {
	t.Helper()
	if len(got.Splitters) != len(want.Splitters) {
		t.Fatalf("restored splitters = %d, want %d", len(got.Splitters), len(want.Splitters))
	}
	for i := range want.Splitters {
		g, w := got.Splitters[i], want.Splitters[i]
		if g.X != w.X || g.Y != w.Y || g.Len != w.Len || g.Vertical != w.Vertical {
			t.Fatalf("restored splitter %d = %+v, want %+v (ignoring IDs)", i, g, w)
		}
	}
	if len(got.Panes) != len(want.Panes) {
		t.Fatalf("restored panes = %d, want %d", len(got.Panes), len(want.Panes))
	}
	byNumber := func(f protocol.Frame) map[int]protocol.PaneRect {
		out := make(map[int]protocol.PaneRect, len(f.Panes))
		for _, p := range f.Panes {
			out[p.Number] = p
		}
		return out
	}
	gotPanes, wantPanes := byNumber(got), byNumber(want)
	for num, w := range wantPanes {
		g, ok := gotPanes[num]
		if !ok {
			t.Fatalf("restored frame missing pane number %d", num)
		}
		if g.X != w.X || g.Y != w.Y || g.W != w.W || g.H != w.H || g.Active != w.Active || g.Zoomed != w.Zoomed {
			t.Fatalf("restored pane %d = %+v, want %+v (ignoring ID)", num, g, w)
		}
	}
}

func TestInAppRestartRestoresSessionState(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir := filepath.Join(t.TempDir(), "sock")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, "config.toml")
	t.Setenv("QMM_CONFIG", configPath)
	if err := os.WriteFile(configPath, []byte("[layout]\nautomatic_window_names = \"Off\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := Config{SocketDir: dir, Version: "v1"}
	sock := filepath.Join(dir, "default")
	snapshotPath := sock + ".restart.toml"

	runErr := make(chan error, 1)
	go func() { runErr <- Run(cfg) }()
	waitSocket(t, sock)
	t.Cleanup(func() {
		conn, err := net.DialTimeout("unix", sock, 200*time.Millisecond)
		if err != nil {
			return
		}
		_ = protocol.NewCodec(conn).Send(protocol.Shutdown{})
		_ = conn.Close()
	})

	c := dialNegotiated(t, sock, 80, 24)
	if f := c.recvFrame(); !f.Full {
		t.Fatal("initial frame was not full")
	}
	peer := dial(t, sock, 80, 24)
	_ = peer.recv() // Welcome
	_ = peer.recvFrame()

	idleDir := t.TempDir()
	markerDir := t.TempDir()
	scriptPath := filepath.Join(markerDir, "qmm-restart-cmd")
	script := "#!/bin/sh\nprintf 'qmm-restart-marker\\n'\nsleep 60\n:\n"
	if err := os.WriteFile(scriptPath, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	// Window 0: vertical split with a resized ratio, then zoom.
	if err := c.codec.Send(protocol.ActionSplit{Vertical: true}); err != nil {
		t.Fatal(err)
	}
	splitFrame := c.waitForFrame(func(f protocol.Frame) bool { return len(f.Panes) == 2 && len(f.Splitters) == 1 })
	splitX := splitFrame.Splitters[0].X
	if err := c.codec.Send(protocol.ActionResizePane{Direction: protocol.DirRight, Delta: 5}); err != nil {
		t.Fatal(err)
	}
	c.waitForFrame(func(f protocol.Frame) bool {
		return len(f.Splitters) == 1 && f.Splitters[0].X > splitX
	})
	if err := c.codec.Send(protocol.ActionNewWindow{}); err != nil {
		t.Fatal(err)
	}
	c.waitForFrame(func(f protocol.Frame) bool { return len(f.Tabs) == 2 })

	// Window 1: an idle shell cd's into idleDir, then a horizontal split runs
	// a foreground command that prints a marker and stays busy.
	if err := c.codec.Send(protocol.Input{Data: []byte("cd " + idleDir + " && printf 'cwd-ready\\n'\n")}); err != nil {
		t.Fatal(err)
	}
	c.waitForFrame(func(f protocol.Frame) bool { return strings.Contains(frameText(f), "cwd-ready") })
	if err := c.codec.Send(protocol.ActionSplit{Vertical: false}); err != nil {
		t.Fatal(err)
	}
	c.waitForFrame(func(f protocol.Frame) bool { return len(f.Panes) == 2 && len(f.Splitters) == 1 })
	if err := c.codec.Send(protocol.Input{Data: []byte(scriptPath + "\n")}); err != nil {
		t.Fatal(err)
	}
	c.waitForFrame(func(f protocol.Frame) bool { return strings.Contains(frameText(f), "qmm-restart-marker") })
	time.Sleep(150 * time.Millisecond)

	// Window 2: single idle shell; move it to slot 0, then make window 0 active
	// and zoom it.
	if err := c.codec.Send(protocol.ActionNewWindow{}); err != nil {
		t.Fatal(err)
	}
	c.waitForFrame(func(f protocol.Frame) bool { return len(f.Tabs) == 3 })
	if err := c.codec.Send(protocol.ActionWindowDragStart{Index: 2, Slot: 0}); err != nil {
		t.Fatal(err)
	}
	if err := c.codec.Send(protocol.ActionWindowDragEnd{Slot: 0}); err != nil {
		t.Fatal(err)
	}
	c.waitForFrame(func(f protocol.Frame) bool { return len(f.Tabs) == 3 && activeTabIndex(f) == 0 })
	if err := c.codec.Send(protocol.ActionSelectWindow{Index: 1}); err != nil {
		t.Fatal(err)
	}
	c.waitForFrame(func(f protocol.Frame) bool { return activeTabIndex(f) == 1 })
	if err := c.codec.Send(protocol.ActionToggleZoom{}); err != nil {
		t.Fatal(err)
	}
	preRestart := c.waitForFrame(func(f protocol.Frame) bool {
		return activeTabIndex(f) == 1 && tabZoomed(f, 1)
	})
	if got := len(preRestart.Tabs); got != 3 {
		t.Fatalf("pre-restart tabs = %d, want 3", got)
	}
	wantNames := make([]string, len(preRestart.Tabs))
	for i, tab := range preRestart.Tabs {
		wantNames[i] = tab.Name
	}

	// Open the drop-down panel; it must not be captured or restored.
	if err := c.codec.Send(protocol.Input{Data: []byte{0x01, '`'}}); err != nil {
		t.Fatal(err)
	}
	c.waitForFrame(func(f protocol.Frame) bool { return strings.Contains(frameText(f), "Drop-down") })

	// Trigger restart through the in-app chord and confirmation.
	if err := c.codec.Send(protocol.Input{Data: []byte{0x01, 'R'}}); err != nil {
		t.Fatal(err)
	}
	c.waitForFrame(func(f protocol.Frame) bool {
		text := frameText(f)
		return strings.Contains(text, "RESTART SESSION") && strings.Contains(text, confirmRestartQuestion)
	})
	if err := c.codec.Send(protocol.Input{Data: []byte("y")}); err != nil {
		t.Fatal(err)
	}
	for {
		msg := c.recv()
		if restarting, ok := msg.(protocol.Restarting); ok {
			if restarting.Error != "" {
				t.Fatalf("requester Restarting error = %q", restarting.Error)
			}
			break
		}
		if goodbye, ok := msg.(protocol.Goodbye); ok {
			t.Fatalf("requester received Goodbye(%q), want Restarting", goodbye.Reason)
		}
	}
	for {
		msg := peer.recv()
		if goodbye, ok := msg.(protocol.Goodbye); ok {
			if goodbye.Reason != "session restarting" {
				t.Fatalf("peer Goodbye reason = %q, want %q", goodbye.Reason, "session restarting")
			}
			break
		}
	}
	waitServerRun(t, runErr)
	_ = c.conn.Close()
	_ = peer.conn.Close()

	info, err := os.Stat(snapshotPath)
	if err != nil {
		t.Fatalf("restart snapshot missing after exit: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("restart snapshot permissions = %o, want 600", got)
	}
	rf, err := loadRestartSnapshot(snapshotPath)
	if err != nil || rf == nil {
		t.Fatalf("loadRestartSnapshot = %+v, %v", rf, err)
	}
	if rf.Version != 1 || len(rf.Windows) != 3 || rf.ActiveWindow != 1 {
		t.Fatalf("snapshot header = version:%d windows:%d active:%d, want 1/3/1", rf.Version, len(rf.Windows), rf.ActiveWindow)
	}
	for i, want := range wantNames {
		if rf.Windows[i].Name != want {
			t.Fatalf("snapshot window %d name = %q, want %q", i, rf.Windows[i].Name, want)
		}
	}
	if got := rf.Windows[0]; got.Zoomed || got.PinnedName || len(got.Panes) != 1 || got.ActivePane != 0 {
		t.Fatalf("snapshot window 0 = %+v", got)
	}
	if got := rf.Windows[1]; !got.Zoomed || got.ActivePane != 1 || len(got.Panes) != 2 || got.Tree.Split != "vertical" || got.Tree.Ratio == 0.5 {
		t.Fatalf("snapshot window 1 = %+v, want zoomed vertical split with resized ratio", got)
	}
	if got := rf.Windows[2]; got.Zoomed || got.ActivePane != 1 || len(got.Panes) != 2 || got.Tree.Split != "horizontal" {
		t.Fatalf("snapshot window 2 = %+v, want horizontal split with second pane active", got)
	}
	if got := rf.Windows[2].Panes[0]; got.CWD != idleDir || len(got.Command) != 0 {
		t.Fatalf("snapshot idle pane = %+v, want idle shell in %q", got, idleDir)
	}
	if got := rf.Windows[2].Panes[1]; len(got.Command) == 0 || !strings.Contains(strings.Join(got.Command, " "), scriptPath) {
		t.Fatalf("snapshot busy pane command = %v, want the marker script", got.Command)
	}

	cfg2 := Config{SocketDir: dir, Version: "v2"}
	runErr2 := make(chan error, 1)
	go func() { runErr2 <- Run(cfg2) }()
	waitSocket(t, sock)
	if _, err := os.Stat(snapshotPath); !os.IsNotExist(err) {
		t.Fatalf("snapshot was not consumed by the next server start: %v", err)
	}

	c2 := dialNegotiated(t, sock, 80, 24)
	restored := c2.recvFrame()
	if !restored.Full || len(restored.Tabs) != 3 {
		t.Fatalf("restored frame full=%v tabs=%d, want full/3", restored.Full, len(restored.Tabs))
	}
	for i, tab := range restored.Tabs {
		if tab.Name != wantNames[i] {
			t.Fatalf("restored tab %d name = %q, want %q", i, tab.Name, wantNames[i])
		}
	}
	if activeTabIndex(restored) != 1 || !tabZoomed(restored, 1) {
		t.Fatalf("restored active/zoom = tab:%d zoom:%v, want tab 1 zoomed", activeTabIndex(restored), tabZoomed(restored, 1))
	}
	if strings.Contains(frameText(restored), "Drop-down") {
		t.Fatal("drop-down panel was restored across restart")
	}
	compareFrameGeometry(t, restored, preRestart)

	// Switch to window 1 (now tab 2): the foreground command must rerun and
	// print its marker; the idle shell must reopen in idleDir.
	if err := c2.codec.Send(protocol.ActionSelectWindow{Index: 2}); err != nil {
		t.Fatal(err)
	}
	c2.waitForFrame(func(f protocol.Frame) bool {
		return activeTabIndex(f) == 2 && len(f.Panes) == 2 &&
			strings.Contains(frameText(f), "qmm-restart-marker")
	})
	if err := c2.codec.Send(protocol.ActionCyclePane{}); err != nil {
		t.Fatal(err)
	}
	c2.waitForFrame(func(f protocol.Frame) bool {
		for _, p := range f.Panes {
			if p.Active && p.Number == 0 {
				return true
			}
		}
		return false
	})
	if err := c2.codec.Send(protocol.Input{Data: []byte("printf 'qmm-cwd-marker:%s\\n' \"$PWD\"\n")}); err != nil {
		t.Fatal(err)
	}
	c2.waitForFrame(func(f protocol.Frame) bool {
		return strings.Contains(frameText(f), "qmm-cwd-marker:"+idleDir)
	})

	if err := c2.codec.Send(protocol.Shutdown{}); err != nil {
		t.Fatal(err)
	}
	waitServerRun(t, runErr2)
}

func TestControlRestartHandshakeAndLifecycle(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir := filepath.Join(t.TempDir(), "sock")
	t.Setenv("QMM_CONFIG", filepath.Join(dir, "config.toml"))
	cfg := Config{SocketDir: dir, Version: "v1"}
	sock := filepath.Join(dir, "default")
	snapshotPath := sock + ".restart.toml"

	runErr := make(chan error, 1)
	go func() { runErr <- Run(cfg) }()
	waitSocket(t, sock)
	t.Cleanup(func() {
		conn, err := net.DialTimeout("unix", sock, 200*time.Millisecond)
		if err != nil {
			return
		}
		_ = protocol.NewCodec(conn).Send(protocol.Shutdown{})
		_ = conn.Close()
	})

	attached := dial(t, sock, 80, 24)
	_ = attached.recv() // Welcome
	_ = attached.recvFrame()

	restarting, err := sendControlRestart(t, sock)
	if err != nil {
		t.Fatalf("control restart: %v", err)
	}
	if restarting.Error != "" {
		t.Fatalf("control restart error = %q, want success", restarting.Error)
	}
	for {
		msg := attached.recv()
		if goodbye, ok := msg.(protocol.Goodbye); ok {
			if goodbye.Reason != "session restarting" {
				t.Fatalf("attached Goodbye reason = %q, want %q", goodbye.Reason, "session restarting")
			}
			break
		}
	}
	waitServerRun(t, runErr)
	_ = attached.conn.Close()

	if _, err := os.Stat(snapshotPath); err != nil {
		t.Fatalf("snapshot after control restart: %v", err)
	}

	// A second server consumes the snapshot and restores the single window.
	runErr2 := make(chan error, 1)
	go func() { runErr2 <- Run(cfg) }()
	waitSocket(t, sock)
	if _, err := os.Stat(snapshotPath); !os.IsNotExist(err) {
		t.Fatalf("snapshot not consumed: %v", err)
	}
	c := dial(t, sock, 80, 24)
	_ = c.recv() // Welcome
	f := c.recvFrame()
	if len(f.Tabs) != 1 || len(f.Panes) != 1 {
		t.Fatalf("restored session tabs=%d panes=%d, want 1/1", len(f.Tabs), len(f.Panes))
	}
	_ = c.conn.Close()
	shutdownTestSession(t, sock, runErr2)
}

func TestControlHandshakeDoesNotRegisterOrConsumeConfigWarning(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir := filepath.Join(t.TempDir(), "sock")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, "config.toml")
	t.Setenv("QMM_CONFIG", configPath)
	if err := os.WriteFile(configPath, []byte("[appearance\ncursor_shape = \"block\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := Config{SocketDir: dir}
	sock := filepath.Join(dir, "default")
	runErr := make(chan error, 1)
	go func() { runErr <- Run(cfg) }()
	waitSocket(t, sock)
	t.Cleanup(func() {
		conn, err := net.DialTimeout("unix", sock, 200*time.Millisecond)
		if err != nil {
			return
		}
		_ = protocol.NewCodec(conn).Send(protocol.Shutdown{})
		_ = conn.Close()
	})

	// A control Hello lacking CapRestart is rejected without a Welcome.
	bad, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = bad.SetDeadline(time.Now().Add(2 * time.Second))
	badCodec := protocol.NewCodec(bad)
	if err := badCodec.Send(protocol.Hello{Term: "xterm-256color", Control: true, Cols: 80, Rows: 24, ProtocolVersion: protocol.CurrentVersion}); err != nil {
		t.Fatal(err)
	}
	if msg, err := badCodec.Recv(); err == nil {
		t.Fatalf("control Hello without CapRestart returned %#v, want rejected/EOF", msg)
	}
	_ = bad.Close()

	// An open control connection receives a Welcome but does not count as an
	// attached client and does not consume the startup config warning.
	control, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	_ = control.SetDeadline(time.Now().Add(2 * time.Second))
	controlCodec := protocol.NewCodec(control)
	hello := protocol.ClientHello(protocol.Hello{Term: "xterm-256color", Control: true, Cols: 80, Rows: 24})
	if err := controlCodec.Send(hello); err != nil {
		t.Fatal(err)
	}
	msg, err := controlCodec.Recv()
	if err != nil {
		t.Fatalf("control welcome: %v", err)
	}
	welcome, ok := msg.(protocol.Welcome)
	if !ok {
		t.Fatalf("control reply = %T, want Welcome", msg)
	}
	caps, err := hello.AcceptWelcome(welcome)
	if err != nil {
		t.Fatal(err)
	}
	if caps&protocol.CapRestart == 0 {
		t.Fatalf("control capabilities = %#x, missing CapRestart", caps)
	}
	controlCodec.SetCapabilities(caps)

	info, err := sessions.QueryInfo(sock, time.Second)
	if err != nil {
		t.Fatalf("QueryInfo: %v", err)
	}
	if info.Clients != 0 {
		t.Fatalf("control connection counted as attached client: Clients=%d", info.Clients)
	}
	if !strings.Contains(strings.Join(info.Features, ","), protocol.FeatureRestart) {
		t.Fatalf("SessionInfo features = %v, want %q", info.Features, protocol.FeatureRestart)
	}

	// The first normal client still receives the pending configuration warning.
	c := dial(t, sock, 80, 24)
	_ = c.recv() // Welcome
	f := c.waitForFrame(func(f protocol.Frame) bool {
		return strings.Contains(frameText(f), "CONFIGURATION WARNING")
	})
	if f.CursorVisible || len(f.Panes) != 0 || len(f.Tabs) != 0 {
		t.Fatal("startup config warning should hide session interaction")
	}
	_ = c.conn.Close()
	_ = control.Close()
	shutdownTestSession(t, sock, runErr)
}

func TestRestartControlErrorsKeepSessionRunning(t *testing.T) {
	t.Run("frozen window", func(t *testing.T) {
		t.Setenv("SHELL", "/bin/sh")
		dir := filepath.Join(t.TempDir(), "sock")
		t.Setenv("QMM_CONFIG", filepath.Join(dir, "config.toml"))
		cfg := Config{SocketDir: dir}
		sock := filepath.Join(dir, "default")
		runErr := make(chan error, 1)
		go func() { runErr <- Run(cfg) }()
		waitSocket(t, sock)
		t.Cleanup(func() {
			conn, err := net.DialTimeout("unix", sock, 200*time.Millisecond)
			if err != nil {
				return
			}
			_ = protocol.NewCodec(conn).Send(protocol.Shutdown{})
			_ = conn.Close()
		})

		c := dial(t, sock, 80, 24)
		_ = c.recv()
		_ = c.recvFrame()
		if err := c.codec.Send(protocol.Input{Data: []byte{0x01, 'f'}}); err != nil {
			t.Fatal(err)
		}
		c.waitForFrame(func(f protocol.Frame) bool {
			for _, tab := range f.Tabs {
				if tab.Frozen {
					return true
				}
			}
			return false
		})
		restarting, err := sendControlRestart(t, sock)
		if err != nil {
			t.Fatalf("control restart: %v", err)
		}
		if restarting.Error == "" || !strings.Contains(restarting.Error, "frozen") {
			t.Fatalf("frozen restart error = %q, want frozen refusal", restarting.Error)
		}
		if _, err := os.Stat(sock + ".restart.toml"); !os.IsNotExist(err) {
			t.Fatal("frozen refusal wrote a snapshot")
		}
		if _, err := sessions.QueryInfo(sock, time.Second); err != nil {
			t.Fatalf("session stopped after refused restart: %v", err)
		}
		// A raw kill-server-style Shutdown bypasses the frozen-window
		// interactive guard so the test can clean up.
		shutdownTestSession(t, sock, runErr)
	})

	t.Run("snapshot write failure", func(t *testing.T) {
		t.Setenv("SHELL", "/bin/sh")
		dir := filepath.Join(t.TempDir(), "sock")
		t.Setenv("QMM_CONFIG", filepath.Join(dir, "config.toml"))
		cfg := Config{SocketDir: dir}
		sock := filepath.Join(dir, "default")
		runErr := make(chan error, 1)
		go func() { runErr <- Run(cfg) }()
		waitSocket(t, sock)
		t.Cleanup(func() {
			conn, err := net.DialTimeout("unix", sock, 200*time.Millisecond)
			if err != nil {
				return
			}
			_ = protocol.NewCodec(conn).Send(protocol.Shutdown{})
			_ = conn.Close()
		})

		attached := dial(t, sock, 80, 24)
		_ = attached.recv()
		_ = attached.recvFrame()
		// Make the atomic rename fail by occupying the snapshot path with a
		// directory after the server has started.
		snapshotPath := sock + ".restart.toml"
		if err := os.Mkdir(snapshotPath, 0o700); err != nil {
			t.Fatal(err)
		}
		restarting, err := sendControlRestart(t, sock)
		if err != nil {
			t.Fatalf("control restart: %v", err)
		}
		if restarting.Error == "" {
			t.Fatal("snapshot write failure reported success")
		}
		if _, err := sessions.QueryInfo(sock, time.Second); err != nil {
			t.Fatalf("session stopped after failed restart: %v", err)
		}
		if info, err := os.Stat(snapshotPath); err != nil || !info.IsDir() {
			t.Fatalf("snapshot destination changed unexpectedly: %v", err)
		}
		if err := attached.codec.Send(protocol.Shutdown{}); err != nil {
			t.Fatal(err)
		}
		waitServerRun(t, runErr)
		_ = os.RemoveAll(snapshotPath)
	})

	t.Run("legacy attached client", func(t *testing.T) {
		t.Setenv("SHELL", "/bin/sh")
		dir := filepath.Join(t.TempDir(), "sock")
		t.Setenv("QMM_CONFIG", filepath.Join(dir, "config.toml"))
		cfg := Config{SocketDir: dir}
		sock := filepath.Join(dir, "default")
		runErr := make(chan error, 1)
		go func() { runErr <- Run(cfg) }()
		waitSocket(t, sock)
		t.Cleanup(func() {
			conn, err := net.DialTimeout("unix", sock, 200*time.Millisecond)
			if err != nil {
				return
			}
			_ = protocol.NewCodec(conn).Send(protocol.Shutdown{})
			_ = conn.Close()
		})

		// dial() sends a legacy Hello without CapRestart.
		legacy := dial(t, sock, 80, 24)
		_ = legacy.recv()
		_ = legacy.recvFrame()
		if err := legacy.codec.Send(protocol.Input{Data: []byte{0x01, 'R'}}); err != nil {
			t.Fatal(err)
		}
		for {
			msg := legacy.recv()
			if notice, ok := msg.(protocol.Notice); ok {
				if !strings.Contains(notice.Text, "does not support restart") {
					t.Fatalf("legacy client notice = %q, want unsupported-client notice", notice.Text)
				}
				break
			}
		}
		if _, err := os.Stat(sock + ".restart.toml"); !os.IsNotExist(err) {
			t.Fatal("legacy client refusal wrote a restart snapshot")
		}
		if _, err := sessions.QueryInfo(sock, time.Second); err != nil {
			t.Fatalf("session stopped after legacy client prefix R: %v", err)
		}
		shutdownTestSession(t, sock, runErr)
	})
}

func TestMalformedRestartSnapshotFallsBackToFreshWindow(t *testing.T) {
	cases := []struct {
		name    string
		content string
		wantLog string
	}{
		{"malformed", "not toml", "could not parse restart snapshot"},
		{"newer", "version = 2\n", "newer than supported"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SHELL", "/bin/sh")
			dir := filepath.Join(t.TempDir(), "sock")
			t.Setenv("QMM_CONFIG", filepath.Join(dir, "config.toml"))
			cfg := Config{SocketDir: dir}
			sock := filepath.Join(dir, "default")
			snapshotPath := sock + ".restart.toml"
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(snapshotPath, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			runErr := make(chan error, 1)
			go func() { runErr <- Run(cfg) }()
			waitSocket(t, sock)
			t.Cleanup(func() {
				conn, err := net.DialTimeout("unix", sock, 200*time.Millisecond)
				if err != nil {
					return
				}
				_ = protocol.NewCodec(conn).Send(protocol.Shutdown{})
				_ = conn.Close()
			})

			if _, err := os.Stat(snapshotPath); !os.IsNotExist(err) {
				t.Fatalf("invalid snapshot not removed: %v", err)
			}
			logData, err := os.ReadFile(filepath.Join(dir, "server.log"))
			if err != nil || !strings.Contains(string(logData), tc.wantLog) {
				t.Fatalf("server.log = %q, err=%v; want %q", logData, err, tc.wantLog)
			}

			c := dial(t, sock, 80, 24)
			if _, ok := c.recv().(protocol.Welcome); !ok {
				t.Fatal("expected Welcome")
			}
			f := c.recvFrame()
			if len(f.Tabs) != 1 || len(f.Panes) != 1 {
				t.Fatalf("fallback session tabs=%d panes=%d, want 1/1", len(f.Tabs), len(f.Panes))
			}
			_ = c.conn.Close()
			shutdownTestSession(t, sock, runErr)
		})
	}
}
