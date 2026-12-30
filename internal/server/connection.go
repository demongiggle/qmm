package server

import (
	"time"

	"github.com/demongiggle/qmm/internal/protocol"
)

const (
	connectionWriteTimeout = 2 * time.Second
	restartControlTimeout  = 5 * time.Second
)

type finalControl struct{ message any }

func (s *Server) startConnectionWorker(work func()) {
	s.connectionWorkers.Add(1)
	go func() {
		defer s.connectionWorkers.Done()
		work()
	}()
}

func (s *Server) acceptLoop() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		c := &clientConn{conn: conn, codec: protocol.NewCodec(conn), notify: make(chan struct{}, 1), done: make(chan struct{})}
		s.pendingMu.Lock()
		select {
		case <-s.stopping:
			s.pendingMu.Unlock()
			c.closeConnection()
			return
		default:
			s.pendingConns[c] = struct{}{}
			s.pendingMu.Unlock()
		}
		s.startConnectionWorker(func() {
			if !s.handshake(c) {
				c.closeConnection()
				s.forgetPending(c)
			}
		})
	}
}

func (s *Server) forgetPending(c *clientConn) {
	s.pendingMu.Lock()
	delete(s.pendingConns, c)
	s.pendingMu.Unlock()
}

// handshake returns true when the event loop takes ownership of the connection.
// Until then it stays in pendingConns so shutdown can interrupt socket I/O.
func (s *Server) handshake(c *clientConn) bool {
	_ = c.conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	msg, err := c.codec.Recv()
	if err != nil {
		return false
	}
	_ = c.conn.SetReadDeadline(time.Time{})
	switch msg := msg.(type) {
	case protocol.Shutdown:
		select {
		case s.shutdown <- struct{}{}:
		default:
		}
	case protocol.InfoRequest:
		s.sendSessionInfo(c)
	case protocol.Hello:
		if msg.Cols < 1 || msg.Rows < 1 || msg.Cols > 1000 || msg.Rows > 1000 {
			return false
		}
		c.welcome = protocol.Negotiate(msg)
		if c.welcome.ProtocolError != "" {
			_ = c.conn.SetWriteDeadline(time.Now().Add(connectionWriteTimeout))
			_ = c.codec.Send(c.welcome)
			return false
		}
		c.codec.SetCapabilities(c.welcome.Capabilities)
		if msg.Control {
			return s.handleControlHandshake(c, msg)
		}
		c.cols, c.rows = msg.Cols, msg.Rows
		select {
		case s.newConns <- c:
			return true
		case <-s.stopping:
		default:
		}
	}
	return false
}

// handleControlHandshake completes a control-only connection such as
// qmm restart. It never registers an attached client, changes the session
// size policy, or consumes startup config warnings. The caller closes the
// connection when this returns false.
func (s *Server) handleControlHandshake(c *clientConn, hello protocol.Hello) bool {
	if c.welcome.Capabilities&(protocol.CapRestart|protocol.CapRename|protocol.CapPaneControl) == 0 {
		return false
	}
	c.welcome.Cols, c.welcome.Rows = hello.Cols, hello.Rows
	_ = c.conn.SetWriteDeadline(time.Now().Add(connectionWriteTimeout))
	if err := c.codec.Send(c.welcome); err != nil {
		return false
	}
	_ = c.conn.SetReadDeadline(time.Now().Add(restartControlTimeout))
	msg, err := c.codec.Recv()
	if err != nil {
		return false
	}
	if req, ok := msg.(protocol.PaneRequest); ok && c.welcome.Capabilities&protocol.CapPaneControl != 0 {
		result := s.submitPaneRequest(req)
		_ = c.conn.SetWriteDeadline(time.Now().Add(connectionWriteTimeout))
		_ = c.codec.Send(result)
		return false
	}
	if req, ok := msg.(protocol.RenameRequest); ok && c.welcome.Capabilities&protocol.CapRename != 0 {
		s.forgetPending(c)
		result := s.submitRename(req)
		_ = c.conn.SetWriteDeadline(time.Now().Add(connectionWriteTimeout))
		_ = c.codec.Send(result)
		return false
	}
	if c.welcome.Capabilities&protocol.CapRestart == 0 {
		return false
	}
	if _, ok := msg.(protocol.RestartRequest); !ok {
		sendRestarting(c, "expected restart request")
		return false
	}
	_ = c.conn.SetReadDeadline(time.Time{})
	// The control connection stays in pendingConns while waiting for its
	// request so a stop can interrupt the read. Once the request is being
	// submitted, teardown must not close this connection before the worker
	// sends its Restarting result.
	s.forgetPending(c)
	if s.restartReqs == nil {
		sendRestarting(c, "session is not accepting restart requests")
		return false
	}

	reply := make(chan error, 1)
	timer := time.NewTimer(restartControlTimeout)
	defer timer.Stop()
	select {
	case s.restartReqs <- reply:
	case <-s.stopping:
		return false
	case <-timer.C:
		sendRestarting(c, "timed out submitting restart request")
		return false
	}
	select {
	case err := <-reply:
		sendRestarting(c, controlErrorText(err))
	case <-s.stopping:
		// The event loop replies before beginning teardown, so prefer a result
		// that is already waiting over reporting an unrelated stop.
		select {
		case err := <-reply:
			sendRestarting(c, controlErrorText(err))
		default:
			return false
		}
	case <-timer.C:
		sendRestarting(c, "timed out waiting for session to restart")
	}
	return false
}

func controlErrorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func sendRestarting(c *clientConn, errText string) {
	_ = c.conn.SetWriteDeadline(time.Now().Add(connectionWriteTimeout))
	_ = c.codec.Send(protocol.Restarting{Error: errText})
}

func (s *Server) sendSessionInfo(c *clientConn) {
	reply := make(chan protocol.SessionInfo, 1)
	timeout := time.NewTimer(connectionWriteTimeout)
	defer timeout.Stop()
	select {
	case s.infoReqs <- reply:
	case <-s.stopping:
		return
	case <-timeout.C:
		return
	}
	select {
	case info := <-reply:
		_ = c.conn.SetWriteDeadline(time.Now().Add(connectionWriteTimeout))
		_ = c.codec.Send(info)
	case <-s.stopping:
	case <-timeout.C:
	}
}

func (s *Server) registerClient(c *clientConn) {
	s.forgetPending(c)
	s.clients[c] = struct{}{}
	if s.recomputeSize() {
		s.relayout()
	}
	if s.pendingConfigWarning != nil {
		s.showConfigWarning(c, *s.pendingConfigWarning)
		s.pendingConfigWarning = nil
	}
	c.welcome.Cols, c.welcome.Rows = s.cols, s.rows
	_ = c.conn.SetWriteDeadline(time.Now().Add(connectionWriteTimeout))
	s.startConnectionWorker(func() { c.sendLoop(s) })
	s.needFull = true
	s.broadcast()
}

func (s *Server) reportDisconnect(c *clientConn) {
	if c.closeConnection() {
		select {
		case s.deadConns <- c:
		case <-s.stopping:
		}
	}
}

func (c *clientConn) closeConnection() bool {
	closed := false
	c.closeOnce.Do(func() {
		closed = true
		close(c.done)
		_ = c.conn.Close()
	})
	return closed
}

func (c *clientConn) beginDrain(msg any) {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if c.draining {
		return
	}
	c.draining = true
	// Bound any in-flight write and the final control message together.
	_ = c.conn.SetWriteDeadline(time.Now().Add(connectionWriteTimeout))
	c.queue = append(c.queue, finalControl{message: msg})
	c.frame = nil
	c.notifyWriter()
}

func (s *Server) readLoop(c *clientConn) {
	for {
		msg, err := c.codec.Recv()
		if err != nil {
			c.sendMu.Lock()
			draining := c.draining
			c.sendMu.Unlock()
			if !draining {
				s.reportDisconnect(c)
			}
			return
		}
		// Apply backpressure to terminal paste so keystrokes remain ordered.
		select {
		case s.msgs <- clientMsg{c, msg}:
		case <-c.done:
			return
		case <-s.stopping:
			return
		}
	}
}

// sendLoop writes Welcome before starting the reader, then sends controls and
// coalesced frames. The final control owns the connection until its write
// completes or the deadline expires.
func (c *clientConn) sendLoop(s *Server) {
	defer s.reportDisconnect(c)
	if err := c.codec.Send(c.welcome); err != nil {
		return
	}
	c.sendMu.Lock()
	if !c.draining {
		_ = c.conn.SetWriteDeadline(time.Time{})
	}
	c.sendMu.Unlock()
	s.startConnectionWorker(func() { s.readLoop(c) })
	for {
		select {
		case <-c.done:
			return
		default:
		}
		msg := c.nextMessage()
		switch msg := msg.(type) {
		case nil:
			select {
			case <-c.done:
				return
			case <-c.notify:
			}
		case finalControl:
			_ = c.codec.Send(msg.message)
			return
		default:
			if err := c.codec.Send(msg); err != nil {
				return
			}
		}
	}
}

func (c *clientConn) nextMessage() any {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if len(c.queue) != 0 {
		msg := c.queue[0]
		c.queue[0] = nil
		c.queue = c.queue[1:]
		return msg
	}
	if c.frame != nil {
		frame := c.frame
		c.frame = nil
		return frame
	}
	return nil
}

func (c *clientConn) notifyWriter() {
	select {
	case c.notify <- struct{}{}:
	default:
	}
}
