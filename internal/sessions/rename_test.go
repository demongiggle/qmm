package sessions

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/demongiggle/qmm/internal/protocol"
)

func TestRenameRejectsMissingInvalidAndUnreachable(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sock")
	for _, names := range [][2]string{{"", "work"}, {"work", ""}, {"work", "bad/path"}, {".bad", "work"}} {
		if err := Rename(dir, names[0], names[1], 0); err == nil {
			t.Fatalf("accepted %q", names)
		}
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("invalid name reached socket lookup")
	}
	if err := Rename(dir, "missing", "missing", 0); err == nil || !strings.Contains(err.Error(), "no qmm session") {
		t.Fatalf("missing: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stale"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := Rename(dir, "stale", "work", 0); err == nil || !strings.Contains(err.Error(), "cannot reach") {
		t.Fatalf("unreachable: %v", err)
	}
}

func TestRenameChecksIdentityAndNegotiation(t *testing.T) {
	for _, tc := range []struct {
		name string
		info protocol.SessionInfo
		want string
	}{
		{"legacy", protocol.SessionInfo{Name: "old"}, "does not support"},
		{"replaced", protocol.SessionInfo{Name: "other", PID: 123}, "replaced"},
		{"missing capability", protocol.SessionInfo{Name: "old", PID: 123, Features: []string{protocol.FeatureRename}}, "missing rename capability"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "sock")
			sock, err := SocketPath(dir, "old")
			if err != nil {
				t.Fatal(err)
			}
			ln, err := net.Listen("unix", sock)
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			done := make(chan error, 1)
			go func() { done <- Rename(dir, "old", "new", 0) }()
			for i := 0; i < 2; i++ {
				_ = ln.(*net.UnixListener).SetDeadline(time.Now().Add(2 * time.Second))
				conn, err := ln.Accept()
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(time.Second))
				codec := protocol.NewCodec(conn)
				msg, err := codec.Recv()
				if err != nil {
					t.Fatal(err)
				}
				if i == 0 {
					if _, ok := msg.(protocol.InfoRequest); !ok {
						t.Fatalf("unexpected lookup: %T", msg)
					}
					if err := codec.Send(tc.info); err != nil {
						t.Fatal(err)
					}
					if len(tc.info.Features) == 0 {
						break
					}
				} else {
					hello, ok := msg.(protocol.Hello)
					if !ok || !hello.Control {
						t.Fatalf("unexpected hello: %+v", msg)
					}
					welcome := protocol.Negotiate(hello)
					welcome.Capabilities &^= protocol.CapRename
					if err := codec.Send(welcome); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := <-done; err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %s", err, tc.want)
			}
		})
	}
}
