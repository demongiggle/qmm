// Package server implements the qmm session daemon: it owns the PTYs,
// the session state, and the composition of the screen; clients are thin.
package server

import (
	"fmt"
	"net"
	"os"
	"sync"
	"time"

	"github.com/demongiggle/qmm/internal/layout"
	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/sessions"
)

// Config controls socket placement and session identity.
type Config struct {
	// SocketDir overrides the socket directory; empty uses the default
	// resolution ($QMM_SOCKET_DIR, then $XDG_RUNTIME_DIR/qmm-<uid>,
	// then /tmp/qmm-<uid>).
	SocketDir string
	// SessionName selects the session name (socket filename). Empty defaults
	// to sessions.DefaultName ("default").
	SessionName string
	// Version is the build version reported in SessionInfo queries.
	Version string
	// InitialDir sets the first shell directory for detached sessions.
	InitialDir string

	persistenceFiles *persistenceFiles
}

func (c Config) sessionName() string {
	if c.SessionName == "" {
		return sessions.DefaultName
	}
	return c.SessionName
}

// SocketPath resolves the socket path and ensures the directory exists.
func (c Config) SocketPath() (string, error) {
	return sessions.SocketPath(c.SocketDir, c.sessionName())
}

func (c Config) socketDir() string {
	return sessions.ResolveDir(c.SocketDir)
}

// Server is the session daemon. All session state is confined to the
// event loop goroutine; pane goroutines only notify it via channels.
type Server struct {
	cfg        Config
	name       string
	version    string
	createdAt  time.Time
	ln         net.Listener
	socketInfo os.FileInfo
	pidInfo    os.FileInfo
	lock       *os.File
	sock       string
	pid        string

	configPath           string
	configLogPath        string
	pendingConfigWarning *configWarning
	persistence          *persistenceQueue
	configRevision       uint64
	configEdits          map[settingID]uint64

	sess *session
	cols int
	rows int

	clients     map[*clientConn]struct{}
	paneExit    chan int
	msgs        chan clientMsg
	newConns    chan *clientConn
	deadConns   chan *clientConn
	infoReqs    chan chan protocol.SessionInfo
	paneReqs    chan paneCall
	renameReqs  chan renameCall
	restartReqs chan chan error
	renderCh    chan struct{}
	shutdown    chan struct{}
	stopping    chan struct{}

	connectionWorkers sync.WaitGroup
	pendingMu         sync.Mutex
	pendingConns      map[*clientConn]struct{}

	needFull          bool
	paneKillDeadlines map[int]time.Time
	paneForeground    func(*pane) (string, bool)

	// Copying replaces the list so open pickers can keep their own snapshot.
	pasteHistory []string // newest first, shared by all clients of this session

	// shutdownRequested is set by the confirmed prefix+& chord; Run performs
	// the actual teardown after the current message is handled.
	shutdownRequested bool

	// restartRequested is set after a restart snapshot is safely on disk.
	// restartRequester is the attached client that initiated an in-app
	// restart and receives protocol.Restarting; a control-only restart leaves
	// it nil so every attached client receives Goodbye.
	restartRequested bool
	restartRequester *clientConn

	// Saved window layouts. layouts is replaced only after a successful read
	// or write; layoutsReadOnly protects a file that could not be recovered.
	layoutsPath     string
	layouts         []savedLayout
	layoutsErr      string
	layoutsReadOnly bool
}

type clientMsg struct {
	cli *clientConn
	msg interface{}
}

type clientConn struct {
	conn               net.Conn
	codec              *protocol.Codec
	cols               int
	rows               int
	welcome            protocol.Welcome
	renamedSinceAttach bool

	done      chan struct{}
	closeOnce sync.Once

	sendMu   sync.Mutex
	draining bool
	queue    []interface{}
	frame    *protocol.Frame
	notify   chan struct{}

	clientView

	// Prefix-key state machine.
	prefixArmed bool
	prefixAt    time.Time
	prefixBuf   []byte

	// Repeatable bindings stay active for a short window, allowing held
	// Ctrl-arrow keys to resize without pressing the prefix again.
	repeatArmed bool
	repeatAt    time.Time
}

// Run starts the server and blocks until shutdown (prefix+&, qmm
// kill-server, or the last pane exiting).
func Run(cfg Config) error {
	name := cfg.sessionName()
	s := &Server{
		cfg:          cfg,
		name:         name,
		version:      cfg.Version,
		createdAt:    time.Now(),
		sess:         newSession(),
		cols:         80,
		rows:         24,
		clients:      map[*clientConn]struct{}{},
		paneExit:     make(chan int, 64),
		msgs:         make(chan clientMsg, 128),
		newConns:     make(chan *clientConn, 16),
		deadConns:    make(chan *clientConn, 16),
		infoReqs:     make(chan chan protocol.SessionInfo, 16),
		paneReqs:     make(chan paneCall),
		renameReqs:   make(chan renameCall, 16),
		restartReqs:  make(chan chan error, 16),
		renderCh:     make(chan struct{}, 1),
		shutdown:     make(chan struct{}, 1),
		stopping:     make(chan struct{}),
		pendingConns: make(map[*clientConn]struct{}),
	}
	s.sess.name = name
	s.sess.exitCh = s.paneExit
	s.sess.stopping = s.stopping
	s.sess.onOutput = s.scheduleRender
	sock, err := cfg.SocketPath()
	if err != nil {
		return err
	}
	s.sock = sock
	s.initConfig(sessions.LogPath(s.sock, s.name))
	s.initLayouts()

	s.lock, err = lockSession(s.sock)
	if err != nil {
		return err
	}
	defer func() { _ = s.lock.Close() }()

	// The lock is held, so a leftover socket file is stale: only remove it
	// when nothing answers a dial.
	if conn, err := net.DialTimeout("unix", s.sock, 300*time.Millisecond); err == nil {
		_ = conn.Close()
		return fmt.Errorf("server already running at %s", s.sock)
	}
	if err := os.Remove(s.sock); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove stale socket: %w", err)
	}
	ln, err := net.Listen("unix", s.sock)
	if err != nil {
		return fmt.Errorf("listen %s: %w", s.sock, err)
	}
	if err := os.Chmod(s.sock, 0o600); err != nil {
		_ = ln.Close()
		return fmt.Errorf("set socket permissions: %w", err)
	}
	s.socketInfo, err = os.Lstat(s.sock)
	if err != nil {
		ln.Close()
		return err
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	s.ln = ln
	defer ln.Close()
	s.pid = s.sock + ".pid"
	defer func() {
		if sameFile(s.sock, s.socketInfo) {
			_ = os.Remove(s.sock)
		}
		if sameFile(s.pid, s.pidInfo) {
			_ = os.Remove(s.pid)
		}
	}()
	// Replace only an ordinary stale PID file, never follow a symlink.
	if info, err := os.Lstat(s.pid); err == nil && safeAuxiliary(info) {
		_ = os.Remove(s.pid)
	}
	s.pidInfo, err = stagePID(s.pid)
	if err != nil {
		return fmt.Errorf("create session PID: %w", err)
	}

	area := s.contentRect()
	if !s.restoreRestartState() {
		if _, err := s.sess.newWindowIn(cfg.InitialDir, area.W, area.H); err != nil {
			return fmt.Errorf("create initial window: %w", err)
		}
	}

	s.persistence = newPersistenceQueue()
	s.startConnectionWorker(s.acceptLoop)

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	expireTicker := time.NewTicker(displayPanesExpireInterval)
	defer expireTicker.Stop()

	for {
		var shutdown bool
		select {
		case c := <-s.newConns:
			s.registerClient(c)
		case c := <-s.deadConns:
			s.removeClient(c)
		case reply := <-s.infoReqs:
			reply <- s.sessionInfo()
		case call := <-s.paneReqs:
			s.handlePaneCall(call)
		case call := <-s.renameReqs:
			if time.Now().After(call.deadline) {
				continue
			}
			err := s.renameSession(call.request)
			call.reply <- protocol.RenameResult{Name: s.name, Error: controlErrorText(err)}
		case reply := <-s.restartReqs:
			err := s.prepareRestart()
			reply <- err
			if err == nil {
				s.restartRequested = true
				s.restartRequester = nil
			}
		case in := <-s.msgs:
			if _, attached := s.clients[in.cli]; attached {
				shutdown = s.handleClientMessage(in)
			}
		case paneID := <-s.paneExit:
			shutdown = s.handlePaneExit(paneID)
		case apply := <-s.persistence.results:
			s.persistence.complete(apply)
		case <-s.renderCh:
			s.broadcast()
		case <-s.shutdown:
			shutdown = true
		case <-ticker.C:
			s.refreshWindowNames()
			s.broadcast()
		case now := <-expireTicker.C:
			s.expirePaneKills(now)
			s.expireDisplayPanes()
			s.expireWindowGoto()
		}
		if shutdown {
			s.teardown("session ended")
			return nil
		}
		if s.restartRequested {
			s.teardownRestart()
			return nil
		}
	}
}

func (c *clientConn) enqueue(msg interface{}) {
	c.sendMu.Lock()
	c.queue = append(c.queue, msg)
	c.sendMu.Unlock()
	c.notifyWriter()
}

// enqueueFrame stores the newest frame for sendLoop. Incremental frames are
// merged with any still-pending frame: the compositor has already advanced
// its diff baseline, so dropping an older frame would lose cells that later
// diffs do not repeat.
func (c *clientConn) enqueueFrame(f protocol.Frame) {
	c.sendMu.Lock()
	if pending := c.frame; pending != nil {
		f = mergeFrames(*pending, f)
	}
	fc := f // copy header; Cells slice is not mutated after handoff
	c.frame = &fc
	c.sendMu.Unlock()
	c.notifyWriter()
}

// mergeFrames overlays the newer frame's cells and metadata on an older,
// not-yet-sent frame. A full newer frame supersedes everything before it.
func mergeFrames(old, next protocol.Frame) protocol.Frame {
	if next.Full || old.Cols != next.Cols || old.Rows != next.Rows {
		return next
	}
	merged := next
	merged.Full = old.Full || next.Full
	merged.Cells = make([]protocol.Cell, len(old.Cells), len(old.Cells)+len(next.Cells))
	index := make(map[[2]int]int, len(old.Cells))
	for i, cell := range old.Cells {
		merged.Cells[i] = cell
		index[[2]int{cell.Row, cell.Col}] = i
	}
	for _, cell := range next.Cells {
		key := [2]int{cell.Row, cell.Col}
		if i, ok := index[key]; ok {
			merged.Cells[i] = cell
			continue
		}
		index[key] = len(merged.Cells)
		merged.Cells = append(merged.Cells, cell)
	}
	return merged
}

// recomputeSize applies the min-of-clients size policy. Reports whether the
// size changed.
func (s *Server) recomputeSize() bool {
	if len(s.clients) == 0 {
		return false
	}
	cols, rows := -1, -1
	for c := range s.clients {
		if cols < 0 || c.cols < cols {
			cols = c.cols
		}
		if rows < 0 || c.rows < rows {
			rows = c.rows
		}
	}
	if cols == s.cols && rows == s.rows {
		return false
	}
	s.cols, s.rows = cols, rows
	return true
}

// scheduleRender asks the event loop to recompose+send. Non-blocking.
func (s *Server) scheduleRender() {
	select {
	case s.renderCh <- struct{}{}:
	default:
	}
}

func (s *Server) broadcast() {
	forceFull := s.needFull
	s.needFull = false
	// A copy view is pinned to the pane it was opened on; a layout change
	// moves it with that pane or closes it when the pane is gone.
	s.syncCopyModes()
	s.syncPaneMoves()
	s.syncPaneCloseConfirms()
	// A selection pins the pane viewport it was started on. If the layout
	// moved the pane (split, zoom, window switch, pane exit), the snapshot is
	// stale: drop it rather than draw it over the wrong rectangle.
	var rects map[int]layout.Rect
	w := s.activeWindow()
	for c := range s.clients {
		if w != nil && w.frozen && !s.dropdownOpen() {
			c.cancelFrozenWindowInteractions()
		}
		if c.windowDrag != nil && s.sess.windows.byID(c.windowDrag.source) == nil {
			c.windowDrag = nil
			c.forceFull = true
		}
		if c.drag != nil && c.drag.window != w {
			c.drag = nil
		}
		if sel := c.selection; sel != nil {
			if rects == nil {
				rects = s.paneRects()
			}
			if r, ok := rects[sel.paneID]; !ok || r != sel.rect || s.sess.panes[sel.paneID] == nil {
				c.selection = nil
				c.forceFull = true
			}
		}
		frame := c.compose(s.sess, s.cols, s.rows, forceFull || c.forceFull)
		c.forceFull = false
		c.enqueueFrame(frame)
	}
}

func (s *Server) refreshWindowNames() {
	if !s.sess.opts().autoNameWindows() {
		return
	}
	for _, w := range s.sess.windows.ordered {
		if w.pinnedName || w.frozen {
			continue
		}
		p := s.sess.panes[w.activePane]
		if p == nil {
			continue
		}
		if n, _ := fgInfo(p); n != "" && n != w.name {
			w.name = n
		}
	}
}

// teardown stops accepting clients, cancels handshakes, and gives attached
// clients a bounded opportunity to receive their final control message.
func (s *Server) teardown(reason string) {
	s.teardownWith(func(*clientConn) any { return protocol.Goodbye{Reason: reason} })
}

// teardownRestart gives the initiating client permission to reconnect and
// tells every other attached client to exit cleanly.
func (s *Server) teardownRestart() {
	requester := s.restartRequester
	s.teardownWith(func(c *clientConn) any {
		if c == requester && c.codec != nil && c.codec.Capabilities()&protocol.CapRestart != 0 {
			return protocol.Restarting{Name: s.sessionName()}
		}
		return protocol.Goodbye{Reason: "session restarting"}
	})
}

func (s *Server) teardownWith(final func(*clientConn) any) {
	close(s.stopping)
	if s.ln != nil {
		_ = s.ln.Close()
	}
	s.pendingMu.Lock()
	for c := range s.pendingConns {
		c.closeConnection()
	}
	s.pendingMu.Unlock()
	for c := range s.clients {
		c.beginDrain(final(c))
	}
	for _, p := range s.sess.panes {
		p.kill()
	}
	if s.persistence != nil {
		s.persistence.drain()
	}
	s.connectionWorkers.Wait()
}

// handlePaneExit removes a dead pane; it reports whether the server should
// shut down (no windows remain).
func (s *Server) handlePaneExit(paneID int) bool {
	delete(s.paneKillDeadlines, paneID)
	if s.sess.isDropdownPane(paneID) {
		p := s.sess.dropdown.pane
		if p != nil {
			_ = p.ptmx.Close()
		}
		delete(s.sess.panes, paneID)
		s.sess.dropdown.pane = nil
		s.sess.dropdown.open = false
		s.needFull = true
		s.broadcast()
		return false
	}
	target := s.sess.windowWithPane(paneID)
	p := s.sess.panes[paneID]
	if p != nil {
		_ = p.ptmx.Close()
		delete(s.sess.panes, paneID)
	}
	if target == nil {
		return false
	}
	if target.zoomed && target.activePane == paneID {
		target.zoomed = false
	}
	target.tree.Remove(paneID)

	if target.tree.Len() == 0 {
		s.sess.windows.remove(target, nil)
		if len(s.sess.windows.ordered) == 0 {
			s.requestShutdown()
			return true
		}
	} else if target.activePane == paneID {
		if fallback, ok := s.sess.fallbackActivePane(target, paneID); ok {
			target.activePane = fallback
		}
	}
	s.relayout()
	s.broadcast()
	return false
}
