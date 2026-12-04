package server

import (
	"net"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/demongiggle/qmm/internal/protocol"
)

func TestPaneIORemainsResponsiveDuringPersistence(t *testing.T) {
	for _, operation := range []string{"config read", "config write", "layout read", "layout write"} {
		t.Run(operation, func(t *testing.T) {
			t.Setenv("SHELL", "/bin/sh")
			dir := t.TempDir()
			t.Setenv("QMM_CONFIG", filepath.Join(dir, "config.toml"))
			var armed atomic.Bool
			started, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			block := func() {
				if armed.Swap(false) {
					close(started)
					<-release
				}
			}

			files := defaultPersistenceFiles()
			switch operation {
			case "config read":
				files.loadConfig = func(path string) (settingsState, *configWarning) {
					block()
					return loadConfig(path)
				}
			case "config write":
				files.writeConfig = func(path string, settings *settingsState) error {
					block()
					return writeConfig(path, settings)
				}
			case "layout read":
				files.loadLayouts = func(path string) ([]savedLayout, *configWarning, bool) {
					block()
					return loadLayouts(path)
				}
			case "layout write":
				files.writeLayouts = func(path string, layouts []savedLayout) error {
					block()
					return writeLayouts(path, layouts)
				}
			}
			cfg := Config{SocketDir: filepath.Join(dir, "sock"), persistenceFiles: &files}
			runErr := make(chan error, 1)
			go func() { runErr <- Run(cfg) }()
			sock := filepath.Join(cfg.SocketDir, "default")
			waitSocket(t, sock)
			t.Cleanup(func() {
				unblock()
				conn, err := net.DialTimeout("unix", sock, time.Second)
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				if err := protocol.NewCodec(conn).Send(protocol.Shutdown{}); err != nil {
					t.Fatal(err)
				}
				if err := waitConnectionEvent(t, runErr); err != nil {
					t.Fatal(err)
				}
			})

			owner, peer := dial(t, sock, 80, 24), dial(t, sock, 80, 24)
			defer owner.conn.Close()
			defer peer.conn.Close()
			_ = owner.recvFrame()
			_ = peer.recvFrame()
			send := func(c *testClient, keys string) {
				t.Helper()
				if err := c.codec.Send(protocol.Input{Data: []byte(keys)}); err != nil {
					t.Fatal(err)
				}
			}
			waitText := func(c *testClient, text string) {
				t.Helper()
				c.waitForFrame(func(f protocol.Frame) bool { return strings.Contains(frameText(f), text) })
			}
			switch operation {
			case "config read", "config write":
				send(owner, "\x01s")
				waitText(owner, "QMM SETTINGS")
			case "layout write":
				send(owner, "\x01L")
				owner.waitForFrame(layoutMenuReady)
			}

			armed.Store(true)
			switch operation {
			case "config read":
				send(owner, "r")
			case "config write":
				send(owner, "\t")
			case "layout read":
				send(owner, "\x01L")
			case "layout write":
				send(owner, "s")
				send(owner, "regression\r")
			}
			waitConnectionEvent(t, started)
			send(peer, "echo $((1700+29))\n")
			waitText(peer, "1729")
			unblock()
		})
	}
}
