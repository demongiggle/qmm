package server

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/sessions"
)

func renameSocketDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "sock")
	t.Setenv("QMM_SOCKET_DIR", dir)
	t.Setenv("QMM_CONFIG", filepath.Join(dir, "config.toml"))
	t.Setenv("SHELL", "/bin/sh")
	t.Cleanup(func() {
		list, _ := sessions.List(dir)
		for _, info := range list {
			conn, err := net.DialTimeout("unix", filepath.Join(dir, info.Name), time.Second)
			if err == nil {
				_ = protocol.NewCodec(conn).Send(protocol.Shutdown{})
				conn.Close()
			}
		}
	})
	return dir
}

func startRenameServer(t *testing.T, dir, name string) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- Run(Config{SocketDir: dir, SessionName: name}) }()
	waitSocket(t, filepath.Join(dir, name))
	return done
}

func renameInput(t *testing.T, c *testClient, data string) {
	t.Helper()
	if err := c.codec.Send(protocol.Input{Data: []byte(data)}); err != nil {
		t.Fatal(err)
	}
}

func waitRenameText(t *testing.T, c *testClient, text string) {
	t.Helper()
	c.waitForFrame(func(f protocol.Frame) bool { return strings.Contains(frameText(f), text) })
}

func TestLiveSessionRename(t *testing.T) {
	dir := renameSocketDir(t)
	done := startRenameServer(t, dir, "default")
	old, work := filepath.Join(dir, "default"), filepath.Join(dir, "work")
	c := dialNegotiated(t, old, 90, 25)
	defer c.conn.Close()
	c.recvFrame()
	renameInput(t, c, "export BEFORE=survived; echo ready-$BEFORE\r")
	waitRenameText(t, c, "ready-survived")
	before, err := sessions.QueryInfo(old, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"default", "default"}, {"default", "work"}, {"work", "default"}, {"default", "work"}} {
		if err := sessions.Rename("", pair[0], pair[1], before.PID); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{old, old + ".pid"} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("old path still present: %s", path)
		}
	}
	list, err := sessions.List("")
	if err != nil || len(list) != 1 || list[0].Name != "work" || list[0].PID != before.PID || list[0].CreatedAt != before.CreatedAt || list[0].Panes != before.Panes || list[0].Clients != 1 {
		t.Fatalf("after rename: %+v %v", list, err)
	}
	renameInput(t, c, "echo $BEFORE-$QMM_SESSION-$QMM_DAEMON_PID\r")
	waitRenameText(t, c, fmt.Sprintf("survived-default-%d", before.PID))
	renameInput(t, c, "\x01c")
	c.waitForFrame(func(f protocol.Frame) bool { return len(f.Tabs) == 2 })
	renameInput(t, c, "echo new-$QMM_SESSION\r")
	waitRenameText(t, c, "new-work")
	peer := dialNegotiated(t, work, 90, 25)
	peer.recvFrame()
	peer.conn.Close()
	replacement := startRenameServer(t, dir, "default")
	if err := sessions.Rename(dir, "work", "default", 0); err == nil {
		t.Fatal("live destination accepted")
	}
	renameInput(t, c, "\x01R")
	waitRenameText(t, c, "RESTART SESSION")
	renameInput(t, c, "y")
	for {
		if result, ok := c.recv().(protocol.Restarting); ok {
			if result.Name != "work" || result.Error != "" {
				t.Fatalf("restart: %+v", result)
			}
			break
		}
	}
	waitServerRun(t, done)
	for _, path := range []string{work, work + ".pid"} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("not cleaned: %s", path)
		}
	}
	if _, err := os.Stat(work + restartSnapshotSuffix); err != nil {
		t.Fatal(err)
	}
	if info, err := sessions.QueryInfo(old, time.Second); err != nil || info.Name != "default" {
		t.Fatalf("replacement lost: %+v %v", info, err)
	}
	shutdownTestSession(t, old, replacement)
}

func TestRenameRefusalsAndContention(t *testing.T) {
	dir := renameSocketDir(t)
	one := startRenameServer(t, dir, "one")
	two := startRenameServer(t, dir, "two")
	source := filepath.Join(dir, "one")
	for _, suffix := range []string{".lock", "", ".pid", ".restart.toml", ".log"} {
		path := filepath.Join(dir, "blocked"+suffix)
		if err := os.Symlink(source, path); err != nil {
			t.Fatal(err)
		}
		if err := sessions.Rename(dir, "one", "blocked", 0); err == nil {
			t.Fatalf("accepted occupied %s", path)
		}
		if link, err := os.Readlink(path); err != nil || link != source {
			t.Fatalf("damaged destination %q", path)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if _, err := sessions.QueryInfo(source, time.Second); err != nil {
			t.Fatal(err)
		}
	}
	lock, err := lockSession(filepath.Join(dir, "busy"))
	if err != nil {
		t.Fatal(err)
	}
	if err := sessions.Rename(dir, "one", "busy", 0); err == nil {
		t.Fatal("accepted held lock")
	}
	lock.Close()
	if err := sessions.Rename(dir, "one", strings.Repeat("x", 64), 0); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("long path: %v", err)
	}
	if err := sessions.Rename(dir, "one", "one", os.Getpid()+1); err == nil {
		t.Fatal("stale PID accepted")
	}
	results := make(chan error, 2)
	for _, name := range []string{"one", "two"} {
		go func() { results <- sessions.Rename(dir, name, "winner", 0) }()
	}
	a, b := <-results, <-results
	if (a == nil) == (b == nil) {
		t.Fatalf("want one winner: %v %v", a, b)
	}
	list, err := sessions.List(dir)
	if err != nil || len(list) != 2 {
		t.Fatalf("lost session: %+v %v", list, err)
	}
	if _, err := sessions.QueryInfo(source, time.Second); err == nil {
		shutdownTestSession(t, source, one)
		shutdownTestSession(t, filepath.Join(dir, "winner"), two)
	} else {
		shutdownTestSession(t, filepath.Join(dir, "two"), two)
		shutdownTestSession(t, filepath.Join(dir, "winner"), one)
	}
}

func TestRenameLegacyRestartGuard(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	c := &clientConn{codec: protocol.NewCodec(a)}
	c.codec.SetCapabilities(protocol.CapRestart)
	if c.lacksRestartCapability() {
		t.Fatal("legacy restart refused before rename")
	}
	c.renamedSinceAttach = true
	if !c.lacksRestartCapability() || !strings.Contains(restartUnsupportedClientNotice, "reattach") {
		t.Fatal("unsafe restart after rename")
	}
}

func TestRenameRechecksControlIdentity(t *testing.T) {
	s := &Server{name: "work"}
	for _, req := range []protocol.RenameRequest{
		{OldName: "old", NewName: "old", PID: os.Getpid()},
		{OldName: "work", NewName: "work", PID: os.Getpid() + 1},
		{OldName: "work", NewName: "", PID: os.Getpid()},
	} {
		if err := s.renameSession(req); err == nil {
			t.Fatalf("accepted invalid request %+v", req)
		}
	}
}
