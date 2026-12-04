package client

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/demongiggle/qmm/internal/protocol"
)

func TestAttachHandshakeWithLegacyServer(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join("..", "protocol", "testdata", "legacy-server.gob"))
	if err != nil {
		t.Fatal(err)
	}
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	if err := server.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	type exchange struct {
		hello, input any
		err          error
	}
	received := make(chan exchange, 1)
	go func() {
		defer server.Close()
		codec := protocol.NewCodec(server)
		hello, err := codec.Recv()
		if err != nil {
			received <- exchange{err: err}
			return
		}
		if _, err := server.Write(fixture); err != nil {
			received <- exchange{err: err}
			return
		}
		input, err := codec.Recv()
		received <- exchange{hello: hello, input: input, err: err}
	}()
	codec := protocol.NewCodec(client)
	welcome, err := attachHandshake(client, codec, protocol.Hello{Term: "xterm", Cols: 80, Rows: 24})
	if err != nil || welcome.ProtocolVersion != 0 || welcome.Cols != 80 || welcome.Rows != 24 {
		t.Fatalf("legacy welcome = %+v, %v", welcome, err)
	}
	if caps := codec.Capabilities(); caps != 0 {
		t.Fatalf("legacy capabilities = %#x, want zero", caps)
	}
	msg, err := codec.Recv()
	if frame, ok := msg.(protocol.Frame); err != nil || !ok || !frame.Full {
		t.Fatalf("legacy frame = %#v, %v", msg, err)
	}
	if err := codec.Send(protocol.Input{Data: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	got := <-received
	hello, helloOK := got.hello.(protocol.Hello)
	input, inputOK := got.input.(protocol.Input)
	if got.err != nil || !helloOK || hello.ProtocolVersion != protocol.CurrentVersion || !inputOK || string(input.Data) != "x" {
		t.Fatalf("legacy peer received %#v", got)
	}
}

func TestAttachHandshakeSurfacesServerRejection(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	go func() {
		defer server.Close()
		codec := protocol.NewCodec(server)
		if _, err := codec.Recv(); err == nil {
			_ = codec.Send(protocol.Welcome{ProtocolVersion: protocol.CurrentVersion + 1})
		}
	}()
	_, err := attachHandshake(client, protocol.NewCodec(client), protocol.Hello{Cols: 80, Rows: 24})
	if err == nil || !strings.Contains(err.Error(), "protocol version") || !strings.Contains(err.Error(), "update qmm") {
		t.Fatalf("incompatible attach error = %v", err)
	}
}
