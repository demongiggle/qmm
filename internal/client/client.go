// Package client implements the qmm terminal client: it renders frames
// from the server with tcell and forwards input.
package client

import (
	"fmt"
	"net"
	"os"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/demongiggle/qmm/internal/protocol"
)

// debugLog, when QMM_DEBUG_LOG is set, appends a line per event/byte for
// troubleshooting (best effort; failures are ignored).
func debugLog(format string, args ...interface{}) {
	path := os.Getenv("QMM_DEBUG_LOG")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, format+"\n", args...)
}

// SwitchRequest is returned by AttachWithSwitch when the server instructs the
// client to disconnect and switch to another session, create a new one, or
// reattach after a session restart.
type SwitchRequest struct {
	Name    string
	Create  bool
	Restart bool
}

// Attach connects to the qmm server at socketPath, renders its screen and
// blocks until the user detaches, the session ends, or the connection breaks.
// The terminal is restored before returning.
func Attach(socketPath string) error {
	_, err := AttachWithSwitch(socketPath)
	return err
}

// AttachWithSwitch behaves like Attach, returning a non-nil SwitchRequest
// instead of exiting when the user picks or creates another session from the
// in-app session menu.
func AttachWithSwitch(socketPath string) (*SwitchRequest, error) {
	conn, err := net.DialTimeout("unix", socketPath, 2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("qmm: cannot reach server at %s (%w) — is a qmm session running?", socketPath, err)
	}
	defer conn.Close()

	codec := protocol.NewCodec(conn)

	screen, err := newScreen()
	if err != nil {
		return nil, fmt.Errorf("qmm: init screen: %w", err)
	}
	if err := screen.Init(); err != nil {
		return nil, fmt.Errorf("qmm: init screen: %w", err)
	}
	screen.EnableMouse()
	screen.EnablePaste()
	// Hide the host cursor until the first frame supplies a pane cursor
	// position. applyFrame and blinkCaret own its shape and visibility.
	screen.HideCursor()
	screen.Clear()
	screen.Show()

	cols, rows := screen.Size()
	defer screen.Fini() // always restore the terminal

	welcome, err := attachHandshake(conn, codec, protocol.Hello{Term: os.Getenv("TERM"), Cols: cols, Rows: rows})
	if err != nil {
		return nil, err
	}

	msgs := make(chan interface{}, 64)
	readErr := make(chan error, 1)
	go func() {
		for {
			m, err := codec.Recv()
			if err != nil {
				select {
				case readErr <- err:
				default:
				}
				close(msgs)
				return
			}
			msgs <- m
		}
	}()

	events := make(chan tcell.Event, 64)
	go func() {
		for {
			events <- screen.PollEvent()
		}
	}()

	c := &attach{
		screen:    screen,
		codec:     codec,
		cols:      cols,
		rows:      rows,
		frameCols: welcome.Cols,
		frameRows: welcome.Rows,
	}

	caretTicker := time.NewTicker(caretBlinkInterval)
	defer caretTicker.Stop()

	reason := ""
	var switchReq *SwitchRequest
	for reason == "" && switchReq == nil {
		select {
		case m, ok := <-msgs:
			if !ok {
				select {
				case err := <-readErr:
					reason = fmt.Sprintf("connection lost: %v", err)
				default:
					reason = "connection lost"
				}
				continue
			}
			if req, newReason, ok := handleServerControl(m); ok {
				switchReq, reason = req, newReason
				continue
			}
			switch m := m.(type) {
			case protocol.Frame:
				if c.applyFrame(m) {
					screen.Show()
				}
			case protocol.Notice:
				screen.Beep()
			case protocol.Clipboard:
				// Best effort: an unsupported OSC 52 terminal simply keeps its
				// old clipboard. qmm's internal paste buffer is set server-side.
				_ = screen.writeClipboard(m.Text)
			}
		case <-caretTicker.C:
			if c.blinkCaret() {
				screen.Show()
			}
		case ev := <-events:
			switch ev := ev.(type) {
			case *tcell.EventResize:
				c.cancelPaneMove()
				c.cols, c.rows = ev.Size()
				screen.Sync()
				_ = c.codec.Send(protocol.Resize{Cols: c.cols, Rows: c.rows})
			case *tcell.EventPaste:
				debugLog("paste: start=%v end=%v", ev.Start(), ev.End())
				c.handlePaste(ev)
			case *tcell.EventKey:
				debugLog("key: key=%v rune=%q mods=%v", ev.Key(), ev.Rune(), ev.Modifiers())
				c.handleKey(ev)
			case *tcell.EventMouse:
				debugLog("mouse: %v", ev)
				c.handleMouse(ev)
			}
		}
	}

	if switchReq != nil {
		return switchReq, nil
	}
	if reason != "" {
		fmt.Fprintf(os.Stderr, "qmm: %s\n", reason)
	}
	return nil, nil
}

// handleServerControl handles connection-level messages that end or redirect
// the attachment. It reports whether m was consumed.
func handleServerControl(m interface{}) (switchReq *SwitchRequest, reason string, handled bool) {
	switch m := m.(type) {
	case protocol.Goodbye:
		return nil, m.Reason, true
	case protocol.SwitchSession:
		return &SwitchRequest{Name: m.Name, Create: m.Create}, "", true
	case protocol.Restarting:
		if m.Error != "" {
			return nil, "restart failed: " + m.Error, true
		}
		return &SwitchRequest{Restart: true, Name: m.Name}, "", true
	default:
		return nil, "", false
	}
}

func attachHandshake(conn net.Conn, codec *protocol.Codec, size protocol.Hello) (protocol.Welcome, error) {
	hello := protocol.ClientHello(size)
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	defer conn.SetDeadline(time.Time{})
	if err := codec.Send(hello); err != nil {
		return protocol.Welcome{}, fmt.Errorf("qmm: handshake: %w", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	msg, err := codec.Recv()
	if err != nil {
		return protocol.Welcome{}, fmt.Errorf("qmm: handshake: %w", err)
	}
	welcome, ok := msg.(protocol.Welcome)
	if !ok {
		return protocol.Welcome{}, fmt.Errorf("qmm: unexpected handshake reply from server")
	}
	caps, err := hello.AcceptWelcome(welcome)
	if err != nil {
		return protocol.Welcome{}, fmt.Errorf("qmm: %w", err)
	}
	codec.SetCapabilities(caps)
	return welcome, nil
}
