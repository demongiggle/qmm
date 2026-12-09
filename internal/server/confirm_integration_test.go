package server

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/demongiggle/qmm/internal/protocol"
)

func TestPrefixAmpersandShutdownRequiresConfirmation(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir := filepath.Join(t.TempDir(), "sock")
	t.Setenv("QMM_CONFIG", dir+"/config.toml")
	cfg := Config{SocketDir: dir}
	sock := filepath.Join(dir, "default")

	t.Cleanup(func() {
		conn, err := net.DialTimeout("unix", sock, time.Second)
		if err != nil {
			return
		}
		_ = protocol.NewCodec(conn).Send(protocol.Shutdown{})
		_ = conn.Close()
	})

	runErr := make(chan error, 1)
	go func() { runErr <- Run(cfg) }()
	waitSocket(t, sock)

	c := dial(t, sock, 80, 24)
	defer c.conn.Close()

	// The chord opens a modal dialog but must not end the session yet.
	if err := c.codec.Send(protocol.Input{Data: []byte{0x01, '&'}}); err != nil {
		t.Fatalf("prefix &: %v", err)
	}
	dialog := c.waitForFrame(func(f protocol.Frame) bool {
		text := frameText(f)
		return strings.Contains(text, "SHUTDOWN SESSION") && strings.Contains(text, confirmQuestion)
	})
	if !strings.Contains(frameText(dialog), confirmHint) {
		t.Fatalf("dialog missing answer hint:\n%s", frameText(dialog))
	}
	select {
	case err := <-runErr:
		t.Fatalf("server exited before confirmation: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	// Cancelling returns control to the pane.
	if err := c.codec.Send(protocol.Input{Data: []byte("n")}); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	c.waitForFrame(func(f protocol.Frame) bool {
		return f.Full && !strings.Contains(frameText(f), confirmQuestion)
	})
	if err := c.codec.Send(protocol.Input{Data: []byte("echo confirm-cancel-marker\n")}); err != nil {
		t.Fatalf("type after cancel: %v", err)
	}
	c.waitForFrame(func(f protocol.Frame) bool {
		return strings.Contains(frameText(f), "confirm-cancel-marker")
	})

	// A second chord followed by y shuts down the server and all clients.
	if err := c.codec.Send(protocol.Input{Data: []byte{0x01, '&'}}); err != nil {
		t.Fatalf("prefix & again: %v", err)
	}
	c.waitForFrame(func(f protocol.Frame) bool {
		return strings.Contains(frameText(f), confirmQuestion)
	})
	if err := c.codec.Send(protocol.Input{Data: []byte("y")}); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	for {
		msg := c.recv()
		if goodbye, ok := msg.(protocol.Goodbye); ok {
			if goodbye.Reason != "session ended" {
				t.Fatalf("Goodbye reason = %q, want %q", goodbye.Reason, "session ended")
			}
			break
		}
	}

	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("Run returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not shut down after confirmation")
	}
	if _, err := os.Stat(sock); !os.IsNotExist(err) {
		t.Fatalf("socket still present after shutdown: %v", err)
	}
}

func TestPrefixXForegroundProcessConfirmation(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	dir := filepath.Join(t.TempDir(), "sock")
	t.Setenv("QMM_CONFIG", dir+"/config.toml")
	cfg := Config{SocketDir: dir}
	sock := filepath.Join(dir, "default")

	t.Cleanup(func() {
		conn, err := net.DialTimeout("unix", sock, time.Second)
		if err != nil {
			return
		}
		_ = protocol.NewCodec(conn).Send(protocol.Shutdown{})
		_ = conn.Close()
	})

	runErr := make(chan error, 1)
	go func() { runErr <- Run(cfg) }()
	waitSocket(t, sock)

	c := dial(t, sock, 80, 24)
	defer c.conn.Close()

	// Split so we have two panes; the new pane starts on an idle shell.
	if err := c.codec.Send(protocol.Input{Data: []byte{0x01, '|'}}); err != nil {
		t.Fatalf("split: %v", err)
	}
	c.waitForFrame(func(f protocol.Frame) bool {
		return len(f.Panes) == 2
	})
	// Wait until the new shell has initialized and executed a command at its prompt.
	if err := c.codec.Send(protocol.Input{Data: []byte("printf 'idle-%s\\n' ready\n")}); err != nil {
		t.Fatalf("probe idle pane: %v", err)
	}
	c.waitForFrame(func(f protocol.Frame) bool {
		return strings.Contains(frameText(f), "idle-ready")
	})

	// Closing an idle non-last pane skips confirmation and closes immediately.
	if err := c.codec.Send(protocol.Input{Data: []byte{0x01, 'x'}}); err != nil {
		t.Fatalf("prefix x idle: %v", err)
	}
	c.waitForFrame(func(f protocol.Frame) bool {
		return len(f.Panes) == 1 && !strings.Contains(frameText(f), "CLOSE PANE")
	})

	// Split again and start a foreground process in the active pane.
	if err := c.codec.Send(protocol.Input{Data: []byte{0x01, '|'}}); err != nil {
		t.Fatalf("split 2: %v", err)
	}
	c.waitForFrame(func(f protocol.Frame) bool {
		return len(f.Panes) == 2
	})
	if err := c.codec.Send(protocol.Input{Data: []byte("printf 'fg-%s\\n' start; sleep 30\n")}); err != nil {
		t.Fatalf("start foreground sleep: %v", err)
	}
	c.waitForFrame(func(f protocol.Frame) bool {
		return strings.Contains(frameText(f), "fg-start")
	})

	// Give the shell a moment to exec sleep into the PTY foreground group,
	// then press prefix+x and expect the pane-close confirmation modal.
	time.Sleep(150 * time.Millisecond)
	if err := c.codec.Send(protocol.Input{Data: []byte{0x01, 'x'}}); err != nil {
		t.Fatalf("prefix x busy: %v", err)
	}
	dialog := c.waitForFrame(func(f protocol.Frame) bool {
		text := frameText(f)
		return strings.Contains(text, "CLOSE PANE") && strings.Contains(text, confirmPaneQuestion)
	})
	dialogText := frameText(dialog)
	for _, want := range []string{"Detected foreground process", confirmPaneSettingsHint, confirmPaneHint} {
		if !strings.Contains(dialogText, want) {
			t.Fatalf("pane-close dialog missing %q:\n%s", want, dialogText)
		}
	}

	// Cancelling keeps both panes alive.
	if err := c.codec.Send(protocol.Input{Data: []byte("n")}); err != nil {
		t.Fatalf("cancel pane close: %v", err)
	}
	c.waitForFrame(func(f protocol.Frame) bool {
		return f.Full && len(f.Panes) == 2 && !strings.Contains(frameText(f), "CLOSE PANE")
	})

	// Confirming closes the busy pane and returns to the single remaining pane.
	if err := c.codec.Send(protocol.Input{Data: []byte{0x01, 'x'}}); err != nil {
		t.Fatalf("prefix x busy again: %v", err)
	}
	c.waitForFrame(func(f protocol.Frame) bool {
		return strings.Contains(frameText(f), "CLOSE PANE")
	})
	if err := c.codec.Send(protocol.Input{Data: []byte("y")}); err != nil {
		t.Fatalf("confirm pane close: %v", err)
	}
	c.waitForFrame(func(f protocol.Frame) bool {
		return len(f.Panes) == 1 && !strings.Contains(frameText(f), "CLOSE PANE")
	})

	// Only one idle pane remains: prefix+x falls back to the Ctrl-a & shutdown modal.
	if err := c.codec.Send(protocol.Input{Data: []byte{0x01, 'x'}}); err != nil {
		t.Fatalf("prefix x last idle pane: %v", err)
	}
	c.waitForFrame(func(f protocol.Frame) bool {
		text := frameText(f)
		return strings.Contains(text, "SHUTDOWN SESSION") && strings.Contains(text, confirmQuestion)
	})
	if err := c.codec.Send(protocol.Input{Data: []byte("y")}); err != nil {
		t.Fatalf("confirm shutdown: %v", err)
	}
	for {
		msg := c.recv()
		if goodbye, ok := msg.(protocol.Goodbye); ok {
			if goodbye.Reason != "session ended" {
				t.Fatalf("Goodbye reason = %q, want %q", goodbye.Reason, "session ended")
			}
			break
		}
	}

	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("Run returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not shut down after confirming last idle pane")
	}
}
