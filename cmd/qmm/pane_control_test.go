package main

import (
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/demongiggle/qmm/internal/server"
	"github.com/demongiggle/qmm/internal/sessions"
)

func TestPaneTargetsAndKeys(t *testing.T) {
	for _, tc := range []struct {
		target    string
		win, pane int
	}{
		{"dev.one", -1, -1}, {"dev.one:0", 0, -1}, {"dev.one:10.12", 10, 12},
	} {
		req, err := parseTarget(tc.target)
		if err != nil || req.Name != "dev.one" || req.Window != tc.win || req.Pane != tc.pane {
			t.Errorf("%q: %+v, %v", tc.target, req, err)
		}
	}
	for _, bad := range []string{"", ":0", "work:", "work:0.", "work:-1", "work:0.-1", "work:0.1.2", "work:a", "work:1:2"} {
		if _, err := parseTarget(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	keys := []string{"echo hello", "Enter", "C-c", "Tab", "Up"}
	if got := string(keyBytes(keys, false)); got != "echo hello\r\x03\t\x1b[A" {
		t.Errorf("keys = %q", got)
	}
	if got := string(keyBytes(keys, true)); got != strings.Join(keys, "") {
		t.Errorf("literal = %q", got)
	}
}

func TestHeadlessPaneCommands(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sock")
	t.Setenv("QMM_SOCKET_DIR", dir)
	t.Setenv("QMM_CONFIG", filepath.Join(dir, "config.toml"))
	t.Setenv("SHELL", "/bin/sh")
	done := make(chan error, 1)
	go func() { done <- server.Run(server.Config{SessionName: "work", SocketDir: dir}) }()
	sock := filepath.Join(dir, "work")
	if err := waitForServerReady(sock, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := runKillSession([]string{"work"}, dir, io.Discard); err != nil {
			t.Error(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("session did not exit")
		}
	})
	run := func(action, target string, args ...string) string {
		t.Helper()
		var out strings.Builder
		if err := runPaneCommand(action, append([]string{"-t", target}, args...), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	waitFor := func(target, marker string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			text := run("capture-pane", target)
			if strings.Contains(text, marker) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s missing %q in %q", target, marker, text)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	run("split", "work", "-h")
	run("split", "work:0.1", "-v")
	run("new-window", "work", "-n", "logs")
	run("send-keys", "work", `printf '\n%d\n' $((7*6))`, "Enter")
	waitFor("work:1.0", "\n42\n")
	run("send-keys", "work:0.1", "echo; seq 100", "Enter")
	waitFor("work:0.1", "\n100\n")
	if got := run("capture-pane", "work:0.1", "-S", "-100"); !strings.Contains(got, "\n1\n2\n") {
		t.Errorf("missing history in %q", got)
	}
	if got := run("capture-pane", "work"); !strings.Contains(got, "\n42\n") {
		t.Errorf("lost focus: %q", got)
	}
	for _, target := range []string{"work:0.3", "work:2"} {
		if err := runPaneCommand("capture-pane", []string{"-t", target}, io.Discard); err == nil {
			t.Errorf("accepted %s", target)
		}
	}
	info, err := sessions.QueryInfo(sock, time.Second)
	if err != nil || info.Clients != 0 || info.Windows != 2 || info.Panes != 4 {
		t.Fatalf("session %+v, %v", info, err)
	}
}
