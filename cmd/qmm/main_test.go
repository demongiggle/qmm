package main

import (
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/demongiggle/qmm/internal/client"
	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/server"
)

func TestRunUpdateHelp(t *testing.T) {
	var stdout, stderr strings.Builder
	if err := runUpdate([]string{"--help"}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("unexpected stdout for --help: %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "Usage: qmm update") || !strings.Contains(stderr.String(), "--pre") {
		t.Fatalf("help output = %q", stderr.String())
	}
}

func TestRunUpdateRejectsPositionalArguments(t *testing.T) {
	var stdout, stderr strings.Builder
	err := runUpdate([]string{"latest"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "positional arguments") {
		t.Fatalf("error = %v, want positional-argument error", err)
	}
}

func TestFormatSessionLine(t *testing.T) {
	got := formatSessionLine(protocol.SessionInfo{
		Name:    "default",
		Windows: 2,
		Panes:   3,
		Clients: 1,
		Version: "v0.2.0",
	})
	want := "default: 2 windows (3 panes, 1 attached) [v0.2.0]"
	if got != want {
		t.Fatalf("formatSessionLine = %q, want %q", got, want)
	}

	gotSingle := formatSessionLine(protocol.SessionInfo{
		Name:    "work",
		Windows: 1,
		Panes:   1,
	})
	wantSingle := "work: 1 window (1 pane)"
	if gotSingle != wantSingle {
		t.Fatalf("formatSessionLine = %q, want %q", gotSingle, wantSingle)
	}
}

func TestExecArgsForSwitch(t *testing.T) {
	tests := []struct {
		req  *client.SwitchRequest
		want []string
	}{
		{&client.SwitchRequest{Name: "work", Create: false}, []string{"qmm", "attach", "work"}},
		{&client.SwitchRequest{Name: "1", Create: true}, []string{"qmm", "new", "1"}},
		{&client.SwitchRequest{Name: "", Create: true}, []string{"qmm", "new"}},
		{&client.SwitchRequest{Name: "", Create: false}, []string{"qmm", "attach"}},
		{&client.SwitchRequest{Name: "work", Restart: true}, []string{"qmm", "attach", "work"}},
		{&client.SwitchRequest{Restart: true}, []string{"qmm", "attach"}},
	}
	for _, tc := range tests {
		got := execArgsForSwitch(tc.req)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("execArgsForSwitch(%+v) = %v, want %v", tc.req, got, tc.want)
		}
	}
}

func TestNestedAttachError(t *testing.T) {
	tests := []struct {
		name      string
		inside    string
		allow     string
		sock      string
		wantError bool
	}{
		{name: "outside any qmm pane", inside: "", sock: "/run/qmm/dev"},
		{name: "other session", inside: "dev", sock: "/run/qmm/work"},
		{name: "same session", inside: "dev", sock: "/run/qmm/dev", wantError: true},
		{name: "override", inside: "dev", allow: "1", sock: "/run/qmm/dev"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("QMM_SESSION", tc.inside)
			t.Setenv("QMM_ALLOW_NESTED", tc.allow)
			err := nestedAttachError(tc.sock)
			if tc.wantError {
				if err == nil {
					t.Fatal("expected a nested-attach error")
				}
				if !strings.Contains(err.Error(), `"dev"`) || !strings.Contains(err.Error(), "nest") {
					t.Fatalf("error = %v, want the session name and nesting hint", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("nestedAttachError(%q) = %v, want nil", tc.sock, err)
			}
		})
	}
}

func TestStartAndAttachRefusesNestedBeforeSpawning(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sock")
	t.Setenv("QMM_SOCKET_DIR", dir)
	t.Setenv("QMM_SESSION", "dev")
	t.Setenv("QMM_DAEMON_PID", "")
	t.Setenv("QMM_ALLOW_NESTED", "")

	err := startAndAttach("dev")
	if err == nil || !strings.Contains(err.Error(), `"dev"`) {
		t.Fatalf("startAndAttach = %v, want a nested-attach refusal", err)
	}
	// The refusal must happen before spawnServer: no socket, log, or lock file.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("socket dir has %d entries after the refusal, want 0", len(entries))
	}
}

func TestRunListEmptyDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := runList(nil, dir, &out); err != nil {
		t.Fatalf("runList: %v", err)
	}
	if !strings.Contains(out.String(), "no qmm sessions running") {
		t.Fatalf("output = %q, want no sessions message", out.String())
	}
}

func TestRunKillSessionValidatesArgs(t *testing.T) {
	var out strings.Builder
	if err := runKillSession(nil, t.TempDir(), &out); err == nil {
		t.Fatal("expected error for missing session name")
	}
	if err := runKillSession([]string{"bad/name"}, t.TempDir(), &out); err == nil {
		t.Fatal("expected error for invalid session name")
	}
}

func TestRunRestartArgumentValidationAndNestedRefusal(t *testing.T) {
	var out strings.Builder
	if err := runRestart([]string{"bad/name"}, t.TempDir(), &out); err == nil {
		t.Fatal("expected error for invalid session name")
	}
	if err := runRestart([]string{"one", "two"}, t.TempDir(), &out); err == nil || !strings.Contains(err.Error(), "usage: qmm restart") {
		t.Fatalf("two-argument error = %v, want usage error", err)
	}

	dir := t.TempDir()
	t.Setenv("QMM_SESSION", "dev")
	t.Setenv("QMM_DAEMON_PID", "")
	t.Setenv("QMM_ALLOW_NESTED", "")
	err := runRestart([]string{"dev"}, dir, &out)
	if err == nil || !strings.Contains(err.Error(), `"dev"`) || !strings.Contains(err.Error(), "another terminal") {
		t.Fatalf("nested restart error = %v, want refusal naming dev and another terminal", err)
	}
	entries, readErr := os.ReadDir(dir)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("nested refusal created side effects: %v", entries)
	}
}

func TestRunRestartRejectsSessionWithoutFeature(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "work")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	accepted := make(chan struct{}, 4)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			accepted <- struct{}{}
			go func(conn net.Conn) {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
				codec := protocol.NewCodec(conn)
				msg, err := codec.Recv()
				if err != nil {
					return
				}
				if _, ok := msg.(protocol.InfoRequest); ok {
					_ = codec.Send(protocol.SessionInfo{Name: "work", Windows: 1, Panes: 1})
				}
			}(conn)
		}
	}()

	t.Setenv("QMM_SESSION", "")
	var out strings.Builder
	err = runRestart([]string{"work"}, dir, &out)
	if err == nil || !strings.Contains(err.Error(), "does not support restart") {
		t.Fatalf("runRestart error = %v, want unsupported-session error", err)
	}
	select {
	case <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("fake session was not queried")
	}
	// The CLI must refuse before opening a control connection.
	select {
	case <-accepted:
		t.Fatal("CLI opened a control connection to an unsupported server")
	case <-time.After(150 * time.Millisecond):
	}
}

func TestRunRestartMultipleSessionsSuggestsRestartCommand(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	startInfoServer := func(name string, created int64) {
		sock := filepath.Join(dir, name)
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatalf("listen %s: %v", name, err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				go func(conn net.Conn) {
					defer conn.Close()
					_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
					codec := protocol.NewCodec(conn)
					msg, err := codec.Recv()
					if err != nil {
						return
					}
					if _, ok := msg.(protocol.InfoRequest); ok {
						_ = codec.Send(protocol.SessionInfo{
							Name:      name,
							Windows:   1,
							Panes:     1,
							CreatedAt: created,
							Features:  []string{protocol.FeatureRestart},
						})
					}
				}(conn)
			}
		}()
	}
	startInfoServer("alpha", 100)
	startInfoServer("beta", 200)

	var out strings.Builder
	err := runRestart(nil, dir, &out)
	if err == nil || !strings.Contains(err.Error(), "`qmm restart <name>`") {
		t.Fatalf("runRestart error = %v, want suggestion for `qmm restart <name>`", err)
	}
}

func fakeControlServer(t *testing.T, dir, name string, result protocol.Restarting) (helloCh chan protocol.Hello, requestCh chan struct{}) {
	t.Helper()
	sock := filepath.Join(dir, name)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	helloCh = make(chan protocol.Hello, 4)
	requestCh = make(chan struct{}, 4)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
				codec := protocol.NewCodec(conn)
				msg, err := codec.Recv()
				if err != nil {
					return
				}
				hello, ok := msg.(protocol.Hello)
				if !ok {
					return
				}
				helloCh <- hello
				welcome := protocol.Negotiate(hello)
				welcome.Cols, welcome.Rows = hello.Cols, hello.Rows
				if err := codec.Send(welcome); err != nil {
					return
				}
				caps, err := hello.AcceptWelcome(welcome)
				if err != nil {
					return
				}
				codec.SetCapabilities(caps)
				msg, err = codec.Recv()
				if err != nil {
					return
				}
				if _, ok := msg.(protocol.RestartRequest); !ok {
					return
				}
				requestCh <- struct{}{}
				_ = codec.Send(result)
			}(conn)
		}
	}()
	return helloCh, requestCh
}

func TestRequestRestartControlSuccessAndFailure(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		dir := t.TempDir()
		helloCh, requestCh := fakeControlServer(t, dir, "work", protocol.Restarting{})
		sock := filepath.Join(dir, "work")
		if err := requestRestartControl(sock, time.Second); err != nil {
			t.Fatalf("requestRestartControl: %v", err)
		}
		select {
		case hello := <-helloCh:
			if !hello.Control || hello.ProtocolVersion != protocol.CurrentVersion || hello.Capabilities&protocol.CapRestart == 0 {
				t.Fatalf("control hello = %+v, want Control/current version/CapRestart", hello)
			}
		case <-time.After(time.Second):
			t.Fatal("server did not receive control Hello")
		}
		select {
		case <-requestCh:
		case <-time.After(time.Second):
			t.Fatal("server did not receive RestartRequest")
		}
	})

	t.Run("server error", func(t *testing.T) {
		dir := t.TempDir()
		fakeControlServer(t, dir, "work", protocol.Restarting{Error: "thaw frozen windows before restarting the session"})
		sock := filepath.Join(dir, "work")
		err := requestRestartControl(sock, time.Second)
		if err == nil || !strings.Contains(err.Error(), "thaw frozen windows") {
			t.Fatalf("requestRestartControl error = %v, want server error", err)
		}
	})

	t.Run("missing capability", func(t *testing.T) {
		dir := t.TempDir()
		sock := filepath.Join(dir, "work")
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			codec := protocol.NewCodec(conn)
			if _, err := codec.Recv(); err != nil {
				return
			}
			_ = codec.Send(protocol.Welcome{Cols: 80, Rows: 24, ProtocolVersion: protocol.CurrentVersion})
		}()
		err = requestRestartControl(sock, time.Second)
		if err == nil || !strings.Contains(err.Error(), "does not support restart") {
			t.Fatalf("requestRestartControl error = %v, want capability refusal", err)
		}
	})
}

func TestWaitForServerExitAndReady(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "default")
	lockPath := sock + ".lock"
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if err := waitForServerExit(sock, 80*time.Millisecond); err == nil {
		t.Fatal("waitForServerExit succeeded while the lock was held")
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	_ = lock.Close()
	if err := waitForServerExit(sock, time.Second); err != nil {
		t.Fatalf("waitForServerExit after unlock: %v", err)
	}

	if err := waitForServerReady(sock, 80*time.Millisecond); err == nil {
		t.Fatal("waitForServerReady succeeded without a listener")
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	if err := waitForServerReady(sock, time.Second); err != nil {
		t.Fatalf("waitForServerReady with listener: %v", err)
	}
}

func TestRenameSessionCLIAndPaneSafety(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sock")
	t.Setenv("QMM_SOCKET_DIR", dir)
	t.Setenv("QMM_CONFIG", filepath.Join(dir, "config.toml"))
	t.Setenv("SHELL", "/bin/sh")
	var out strings.Builder
	for _, args := range [][]string{nil, {"default"}, {"a", "b", "c"}, {"", "b"}, {"a", ""}} {
		if err := runRenameSession(args, dir, &out); err == nil {
			t.Fatalf("accepted %q", args)
		}
	}
	done := make(chan error, 1)
	go func() { done <- server.Run(server.Config{SocketDir: dir}) }()
	old, work := filepath.Join(dir, "default"), filepath.Join(dir, "work")
	if err := waitForServerReady(old, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := runRenameSession([]string{"default", "work"}, "", &out); err != nil || !strings.Contains(out.String(), "work") {
		t.Fatalf("rename output %q, err %v", out.String(), err)
	}
	out.Reset()
	if err := runList(nil, dir, &out); err != nil || strings.Count(out.String(), "work") != 1 || strings.Contains(out.String(), "default") {
		t.Fatalf("ls output %q, err %v", out.String(), err)
	}
	t.Setenv("QMM_ALLOW_NESTED", "")
	t.Setenv("QMM_SESSION", "default")
	t.Setenv("QMM_DAEMON_PID", strconv.Itoa(os.Getpid()))
	if err := nestedAttachError(work); err == nil {
		t.Fatal("nested attach allowed after rename")
	}
	if err := runRestart([]string{"work"}, dir, &out); err == nil || !strings.Contains(err.Error(), "another terminal") {
		t.Fatalf("nested restart: %v", err)
	}
	t.Setenv("QMM_ALLOW_NESTED", "1")
	if err := nestedAttachError(work); err != nil {
		t.Fatal(err)
	}
	if insideSession("default", os.Getpid()+1) {
		t.Fatal("blocked reuse by a different daemon")
	}
	if err := requestRestartControl(work, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("restart timeout")
	}
	if _, err := os.Stat(work + ".restart.toml"); err != nil {
		t.Fatal(err)
	}
}
