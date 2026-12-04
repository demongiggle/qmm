package server

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/demongiggle/qmm/internal/protocol"
)

func TestServerNegotiatesAttachProtocol(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	path := filepath.Join(t.TempDir(), "config.toml")
	t.Setenv("QMM_CONFIG", path)
	sock, runErr := startConfigServer(t, path)
	dialPeer := func(t *testing.T) *testClient {
		t.Helper()
		conn, err := net.DialTimeout("unix", sock, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return &testClient{t: t, conn: conn, codec: protocol.NewCodec(conn)}
	}
	t.Cleanup(func() { shutdownConfigServer(t, dialPeer(t), runErr) })

	t.Run("legacy client", func(t *testing.T) {
		c := dialPeer(t)
		old, err := os.ReadFile(filepath.Join("..", "protocol", "testdata", "legacy-client.gob"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.conn.Write(old); err != nil {
			t.Fatal(err)
		}
		if got := c.recv(); got != (protocol.Welcome{Cols: 80, Rows: 24}) {
			t.Fatalf("legacy welcome = %#v", got)
		}
		c.waitForFrame(func(f protocol.Frame) bool { return strings.Contains(frameText(f), "\nlegacy\n") })
	})

	t.Run("current client", func(t *testing.T) {
		c := dialPeer(t)
		if err := c.codec.Send(protocol.Hello{Cols: 80, Rows: 24, ProtocolVersion: protocol.CurrentVersion, Capabilities: 1 << 63}); err != nil {
			t.Fatal(err)
		}
		if got := c.recv(); got != (protocol.Welcome{Cols: 80, Rows: 24, ProtocolVersion: protocol.CurrentVersion}) {
			t.Fatalf("negotiated welcome = %#v", got)
		}
		if f := c.recvFrame(); !f.Full {
			t.Fatal("attach did not start with a full frame")
		}
		if err := c.codec.Send(protocol.Input{Data: []byte("echo $((60+17))\n")}); err != nil {
			t.Fatal(err)
		}
		c.waitForFrame(func(f protocol.Frame) bool { return strings.Contains(frameText(f), "77") })
	})

	t.Run("incompatible client", func(t *testing.T) {
		c := dialPeer(t)
		if err := c.codec.Send(protocol.Hello{Cols: 80, Rows: 24, ProtocolVersion: protocol.CurrentVersion + 1}); err != nil {
			t.Fatal(err)
		}
		msg := c.recv()
		welcome, ok := msg.(protocol.Welcome)
		if !ok || !strings.Contains(welcome.ProtocolError, "protocol version") || !strings.Contains(welcome.ProtocolError, "update qmm") {
			t.Fatalf("rejection = %#v", msg)
		}
		if msg, err := c.codec.Recv(); !errors.Is(err, io.EOF) {
			t.Fatalf("message after rejection = %#v, %v; want EOF", msg, err)
		}
	})
}
