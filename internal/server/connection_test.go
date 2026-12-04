package server

import (
	"errors"
	"io"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/demongiggle/qmm/internal/protocol"
)

// pipeWriteProbe reports when the server reaches its next write. net.Pipe
// keeps that write blocked until the test client reads or closes its end.
type pipeWriteProbe struct {
	net.Conn
	nextWrite chan chan struct{}
}

func (p *pipeWriteProbe) Write(b []byte) (int, error) {
	select {
	case started := <-p.nextWrite:
		close(started)
	default:
	}
	return p.Conn.Write(b)
}

func newConnectionTestServer(queueSize int) *Server {
	return &Server{
		sess:         newTestSession(),
		cols:         80,
		rows:         24,
		clients:      make(map[*clientConn]struct{}),
		msgs:         make(chan clientMsg, queueSize),
		deadConns:    make(chan *clientConn, 4),
		stopping:     make(chan struct{}),
		pendingConns: make(map[*clientConn]struct{}),
	}
}

func attachPipeClient(t *testing.T, s *Server, cols, rows int) (*clientConn, *testClient, *pipeWriteProbe) {
	t.Helper()
	server, peer := net.Pipe()
	probe := &pipeWriteProbe{Conn: server, nextWrite: make(chan chan struct{}, 1)}
	c := newHelpClient()
	c.conn, c.codec = probe, protocol.NewCodec(probe)
	c.cols, c.rows = cols, rows
	client := &testClient{t: t, conn: peer, codec: protocol.NewCodec(peer)}
	registered := make(chan struct{})
	t.Cleanup(func() {
		_ = peer.Close()
		_ = server.Close()
		waitConnectionEvent(t, registered)
		s.removeClient(c)
	})
	go func() {
		s.registerClient(c)
		close(registered)
	}()
	// Bound a stalled test even if the server starts blocking on an outgoing
	// frame while the peer is paused.
	deadline := time.Now().Add(5 * time.Second)
	if err := server.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if err := peer.SetWriteDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	msg := client.recv()
	welcome, ok := msg.(protocol.Welcome)
	if !ok {
		t.Fatalf("first message = %#v, want Welcome", msg)
	}
	waitConnectionEvent(t, registered)
	if f := client.recvFrame(); !f.Full || f.Cols != welcome.Cols || f.Rows != welcome.Rows {
		t.Fatalf("first frame = %dx%d, full=%t; want a full frame matching Welcome %+v", f.Cols, f.Rows, f.Full, welcome)
	}
	return c, client, probe
}

func waitConnectionEvent[T any](t *testing.T, events <-chan T) T {
	t.Helper()
	select {
	case event := <-events:
		return event
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for connection event")
		var zero T
		return zero
	}
}

func sendPipeClientMessage(t *testing.T, s *Server, c *clientConn, client *testClient, msg any) {
	t.Helper()
	if err := client.codec.Send(msg); err != nil {
		t.Fatal(err)
	}
	in := waitConnectionEvent(t, s.msgs)
	if in.cli != c {
		t.Fatal("server attributed the input to the wrong client")
	}
	if s.handleClientMessage(in) {
		t.Fatal("client input requested an unexpected shutdown")
	}
}

func TestConnectionSlowClientKeepsDeltasAndDoesNotBlockPeer(t *testing.T) {
	s := newConnectionTestServer(8)
	fast, fastPeer, _ := attachPipeClient(t, s, 80, 24)
	slow, slowPeer, probe := attachPipeClient(t, s, 80, 24)
	_ = fastPeer.recvFrame() // attaching slow broadcasts a new full frame

	started := make(chan struct{})
	probe.nextWrite <- started
	notice := protocol.Notice{Text: "pause the writer"}
	slow.enqueue(notice)
	waitConnectionEvent(t, started)

	writePaneText(t, s, 1, "AX")
	s.broadcast()
	first := fastPeer.recvFrame()
	if first.Full || !hasCell(first, 0, 0, 'A') || !hasCell(first, 1, 0, 'X') {
		t.Fatal("the fast client did not receive the first incremental update")
	}

	writePaneText(t, s, 1, "\x1b[1;2HY")
	writePaneText(t, s, 2, "\x1b[3;4HB")
	sendPipeClientMessage(t, s, fast, fastPeer, protocol.ActionFocus{X: 42, Y: 2})
	latest := fastPeer.recvFrame()
	if latest.Full || !hasCell(latest, 1, 0, 'Y') || !hasCell(latest, 44, 2, 'B') {
		t.Fatal("the fast client did not receive the second incremental update during the stall")
	}
	if !latest.CursorVisible || latest.CursorX != 45 || latest.CursorY != 2 || len(latest.Panes) != 2 || !latest.Panes[1].Active {
		t.Fatalf("the fast client's focus/cursor update did not take effect: panes=%+v cursor=(%d,%d)", latest.Panes, latest.CursorX, latest.CursorY)
	}

	clipboard := protocol.Clipboard{Text: "queued control message"}
	slow.enqueue(clipboard)
	if got := slowPeer.recv(); got != notice {
		t.Fatalf("first message after resuming = %#v, want notice", got)
	}
	if got := slowPeer.recv(); got != clipboard {
		t.Fatalf("message after notice = %#v, want clipboard before the pending frame", got)
	}
	merged := slowPeer.recvFrame()
	if !hasCell(merged, 0, 0, 'A') || !hasCell(merged, 1, 0, 'Y') || !hasCell(merged, 44, 2, 'B') {
		t.Errorf("coalesced frame lost an old cell or failed to replace it: %+v", merged.Cells)
	}
	if merged.CursorVisible != latest.CursorVisible || merged.CursorX != latest.CursorX || merged.CursorY != latest.CursorY ||
		!slices.Equal(merged.Panes, latest.Panes) || !slices.Equal(merged.Splitters, latest.Splitters) {
		t.Error("coalesced frame lost the latest cursor or pane geometry")
	}
}

func TestWelcomeWriteDoesNotBlockClientRegistration(t *testing.T) {
	s := newConnectionTestServer(8)
	server, peer := net.Pipe()
	defer server.Close()
	defer peer.Close()
	probe := &pipeWriteProbe{Conn: server, nextWrite: make(chan chan struct{}, 1)}
	started, registered := make(chan struct{}), make(chan struct{})
	probe.nextWrite <- started
	c := newHelpClient()
	c.conn, c.codec = probe, protocol.NewCodec(probe)
	c.cols, c.rows = 80, 24
	go func() {
		s.registerClient(c)
		close(registered)
	}()
	t.Cleanup(func() {
		waitConnectionEvent(t, registered)
		s.removeClient(c)
	})

	waitConnectionEvent(t, started)
	// No one reads from the peer, so returning from registerClient proves
	// the event loop can continue while the writer is blocked.
	waitConnectionEvent(t, registered)
	if err := peer.Close(); err != nil {
		t.Fatal(err)
	}
	if got := waitConnectionEvent(t, s.deadConns); got != c {
		t.Fatal("failed Welcome was attributed to the wrong client")
	}
	s.removeClient(c)
	s.connectionWorkers.Wait()
	if len(s.clients) != 0 {
		t.Fatal("failed Welcome left an attached client behind")
	}
}

func TestConnectionReaderAndWriterDisconnectRemoveClientOnce(t *testing.T) {
	s := newConnectionTestServer(8)
	steady, steadyPeer, _ := attachPipeClient(t, s, 100, 30)
	small, smallPeer, probe := attachPipeClient(t, s, 80, 24)
	if f := steadyPeer.recvFrame(); f.Cols != 80 || f.Rows != 24 {
		t.Fatalf("shared frame = %dx%d, want 80x24", f.Cols, f.Rows)
	}
	writePaneText(t, s, 1, "session survives")
	started := make(chan struct{})
	probe.nextWrite <- started
	small.enqueue(protocol.Notice{Text: "pending during disconnect"})
	waitConnectionEvent(t, started)
	if err := smallPeer.conn.Close(); err != nil {
		t.Fatal(err)
	}

	// Closing the peer breaks both the blocking write and concurrent read.
	// They use the same close path and report just one disconnect.
	if got := waitConnectionEvent(t, s.deadConns); got != small {
		t.Fatal("a disconnect was attributed to the surviving client")
	}
	s.removeClient(small)
	if len(s.clients) != 1 {
		t.Fatalf("attached clients = %d, want just the survivor", len(s.clients))
	}
	if f := steadyPeer.recvFrame(); !f.Full || f.Cols != 100 || f.Rows != 30 || !hasCell(f, 0, 0, 's') {
		t.Fatalf("survivor did not receive its resized live pane: full=%t size=%dx%d", f.Full, f.Cols, f.Rows)
	}
	sendPipeClientMessage(t, s, steady, steadyPeer, protocol.ActionFocus{X: 60, Y: 2})
	if f := steadyPeer.recvFrame(); len(f.Panes) != 2 || !f.Panes[1].Active {
		t.Fatal("surviving client could not focus the other pane")
	}
	s.removeClient(steady)
	s.connectionWorkers.Wait()
	select {
	case <-s.deadConns:
		t.Fatal("closing the reader and writer reported a duplicate disconnect")
	default:
	}
}

func TestConnectionDeliversPasteInOrderWhenInputQueueIsFull(t *testing.T) {
	s := newConnectionTestServer(1)
	c, peer, _ := attachPipeClient(t, s, 80, 24)
	// The terminal client forwards pasted text one key event at a time.
	// Pause the event loop until the reader has received the second key.
	for _, key := range []string{"a", "界"} {
		if err := peer.codec.Send(protocol.Input{Data: []byte(key)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"a", "界"} {
		select {
		case in := <-s.msgs:
			input, ok := in.msg.(protocol.Input)
			if in.cli != c || !ok || string(input.Data) != key {
				t.Fatalf("received %#v, want key %q from the attached client", in, key)
			}
		case <-s.deadConns:
			t.Fatal("paste disconnected the client")
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for key %q", key)
		}
	}
	sendPipeClientMessage(t, s, c, peer, protocol.ActionFocus{X: 42, Y: 2})
	if frame := peer.recvFrame(); len(frame.Panes) != 2 || !frame.Panes[1].Active {
		t.Fatal("client could not focus the other pane after the paste")
	}
}

func TestConnectionReaderStopsWhenDetachedWhileWaitingForQueueSpace(t *testing.T) {
	s := newConnectionTestServer(0)
	server, peer := net.Pipe()
	defer server.Close()
	defer peer.Close()
	c := &clientConn{codec: protocol.NewCodec(server), done: make(chan struct{})}
	stopped := make(chan struct{})
	go func() {
		s.readLoop(c)
		close(stopped)
	}()

	if err := peer.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := protocol.NewCodec(peer).Send(protocol.Input{Data: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	// Nothing consumes s.msgs. Detaching must release the reader on its own.
	close(c.done)
	waitConnectionEvent(t, stopped)
}

func TestDetachDeliversQueuedControlsBeforeEOF(t *testing.T) {
	s := newConnectionTestServer(8)
	c, peer, _ := attachPipeClient(t, s, 80, 24)
	notice := protocol.Notice{Text: "queued before detach"}
	c.enqueue(notice)
	s.detachClient(c, "detached")

	if got := peer.recv(); got != notice {
		t.Fatalf("first message = %#v, want queued notice", got)
	}
	if got := peer.recv(); got != (protocol.Goodbye{Reason: "detached"}) {
		t.Fatalf("final message = %#v, want Goodbye", got)
	}
	if err := peer.conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := peer.codec.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("connection after Goodbye = %v, want EOF", err)
	}
}

type handshakeReadProbe struct {
	net.Conn
	reading chan struct{}
}

func (p *handshakeReadProbe) Read(b []byte) (int, error) {
	select {
	case p.reading <- struct{}{}:
	default:
	}
	return p.Conn.Read(b)
}

func TestTeardownInterruptsPendingHandshake(t *testing.T) {
	s := newConnectionTestServer(8)
	server, peer := net.Pipe()
	defer peer.Close()
	probe := &handshakeReadProbe{Conn: server, reading: make(chan struct{}, 1)}
	c := &clientConn{conn: probe, codec: protocol.NewCodec(probe), done: make(chan struct{})}
	s.pendingConns[c] = struct{}{}
	s.startConnectionWorker(func() { s.handshake(c) })
	waitConnectionEvent(t, probe.reading)

	stopped := make(chan struct{})
	go func() {
		s.teardown("session ended")
		close(stopped)
	}()
	waitConnectionEvent(t, stopped)
	waitConnectionEvent(t, c.done)
}

func TestTeardownDrainsResponsiveClientWithAnotherWriterBlocked(t *testing.T) {
	s := newConnectionTestServer(8)
	_, steady, _ := attachPipeClient(t, s, 80, 24)
	slow, _, probe := attachPipeClient(t, s, 80, 24)
	_ = steady.recvFrame()
	started := make(chan struct{})
	probe.nextWrite <- started
	slow.enqueue(protocol.Notice{Text: "blocked write"})
	waitConnectionEvent(t, started)

	stopped := make(chan struct{})
	go func() {
		s.teardown("session ended")
		close(stopped)
	}()
	if got := steady.recv(); got != (protocol.Goodbye{Reason: "session ended"}) {
		t.Fatalf("final message = %#v, want Goodbye", got)
	}
	waitConnectionEvent(t, stopped)
	waitConnectionEvent(t, slow.done)
}
