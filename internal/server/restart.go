package server

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf8"

	"github.com/BurntSushi/toml"

	"github.com/demongiggle/qmm/internal/layout"
	"github.com/demongiggle/qmm/internal/protocol"
)

const (
	restartFileVersion    = 1
	restartSnapshotSuffix = ".restart.toml"
)

// restartFile is the temporary snapshot written beside the session socket
// before a restart. It is consumed once when the next server starts.
type restartFile struct {
	Version      int             `toml:"version"`
	ActiveWindow int             `toml:"active_window"`
	Windows      []restartWindow `toml:"windows"`
}

// restartWindow records one window in restart order. ActivePane indexes the
// window's tree leaf order (the same order as layout.Spec leaves and
// Tree.Panes). Frozen state, the drop-down panel, scrollback and paste history
// are deliberately not captured.
type restartWindow struct {
	Name       string      `toml:"name"`
	PinnedName bool        `toml:"pinned_name"`
	ActivePane int         `toml:"active_pane"`
	Zoomed     bool        `toml:"zoomed"`
	Tree       layout.Spec `toml:"tree"`
	Panes      []savedPane `toml:"panes"`
}

func (s *Server) restartSnapshotPath() string {
	if s == nil || s.sock == "" {
		return ""
	}
	return s.sock + restartSnapshotSuffix
}

// captureRestartState snapshots every window in display order plus the active
// window, pane index and zoom state. It does not modify the session.
func (s *Server) captureRestartState() (restartFile, error) {
	rf := restartFile{Version: restartFileVersion}
	if s == nil || s.sess == nil || len(s.sess.windows.ordered) == 0 {
		return rf, errors.New("no windows to save")
	}
	active := s.activeWindow()
	if active == nil {
		return rf, errors.New("no active window")
	}
	rf.Windows = make([]restartWindow, len(s.sess.windows.ordered))
	activeWindow := -1
	for i, w := range s.sess.windows.ordered {
		if w == nil || w.tree == nil {
			return restartFile{}, fmt.Errorf("window %d has no layout", i+1)
		}
		if w == active {
			activeWindow = i
		}
		ids := w.tree.Panes()
		if len(ids) == 0 {
			return restartFile{}, fmt.Errorf("window %d has no panes", i+1)
		}
		activePane := -1
		panes := make([]savedPane, len(ids))
		for j, id := range ids {
			if id == w.activePane {
				activePane = j
			}
			panes[j] = snapshotPane(s.sess.panes[id])
		}
		if activePane < 0 {
			return restartFile{}, fmt.Errorf("window %d active pane is not in its tree", i+1)
		}
		rf.Windows[i] = restartWindow{
			Name:       w.name,
			PinnedName: w.pinnedName,
			ActivePane: activePane,
			Zoomed:     w.zoomed,
			Tree:       w.tree.Spec(),
			Panes:      panes,
		}
	}
	if activeWindow < 0 {
		return restartFile{}, errors.New("active window is not in the window list")
	}
	rf.ActiveWindow = activeWindow
	return rf, nil
}

// writeRestartSnapshot captures the session and atomically replaces the
// temporary restart snapshot. Any failure leaves the session untouched.
func (s *Server) writeRestartSnapshot() error {
	path := s.restartSnapshotPath()
	if path == "" {
		return errors.New("restart snapshot path unavailable")
	}
	rf, err := s.captureRestartState()
	if err != nil {
		return err
	}
	return writeRestartSnapshot(path, rf)
}

// writeRestartSnapshot atomically writes rf to path with 0600 permissions.
func writeRestartSnapshot(path string, rf restartFile) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".qmm-restart-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := f.Name()
	defer func() {
		_ = f.Close()
		_ = os.Remove(tmpPath)
	}()
	if err := f.Chmod(0o600); err != nil {
		return err
	}
	if err := toml.NewEncoder(f).Encode(rf); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

// loadRestartSnapshot reads and validates a restart snapshot. A missing file
// returns (nil, nil); malformed, invalid, or newer files return an error so the
// caller can log and discard them.
func loadRestartSnapshot(path string) (*restartFile, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not read restart snapshot: %w", err)
	}
	var rf restartFile
	if _, err := toml.Decode(string(b), &rf); err != nil {
		return nil, fmt.Errorf("could not parse restart snapshot: %w", err)
	}
	if rf.Version > restartFileVersion {
		return nil, fmt.Errorf("restart snapshot version %d is newer than supported version %d", rf.Version, restartFileVersion)
	}
	if rf.Version < 1 {
		return nil, fmt.Errorf("restart snapshot version %d is invalid", rf.Version)
	}
	if err := validateRestartFile(&rf); err != nil {
		return nil, fmt.Errorf("invalid restart snapshot: %w", err)
	}
	return &rf, nil
}

func validateRestartFile(rf *restartFile) error {
	if len(rf.Windows) == 0 {
		return errors.New("snapshot has no windows")
	}
	if rf.ActiveWindow < 0 || rf.ActiveWindow >= len(rf.Windows) {
		return fmt.Errorf("active window %d is out of range", rf.ActiveWindow)
	}
	for i := range rf.Windows {
		w := &rf.Windows[i]
		if !utf8.ValidString(w.Name) {
			return fmt.Errorf("window %d has an invalid name", i+1)
		}
		if len(w.Panes) == 0 {
			return fmt.Errorf("window %d has no panes", i+1)
		}
		if w.ActivePane < 0 || w.ActivePane >= len(w.Panes) {
			return fmt.Errorf("window %d active pane %d is out of range", i+1, w.ActivePane)
		}
		ids := make([]int, len(w.Panes))
		for j := range ids {
			ids[j] = j
		}
		if _, err := layout.FromSpec(w.Tree, ids); err != nil {
			return fmt.Errorf("window %d: %w", i+1, err)
		}
		for j := range w.Panes {
			sp := &w.Panes[j]
			if !utf8.ValidString(sp.CWD) {
				return fmt.Errorf("window %d pane %d has an invalid working directory", i+1, j+1)
			}
			if len(sp.Command) > 0 {
				cleaned := cleanCommandArgv(sp.Command)
				if cleaned == nil {
					return fmt.Errorf("window %d pane %d has an invalid command", i+1, j+1)
				}
				sp.Command = cleaned
			}
		}
	}
	return nil
}

func (s *Server) logRestartWarning(path, reason string) {
	if s == nil || s.configLogPath == "" {
		return
	}
	f, err := os.OpenFile(s.configLogPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = fmt.Fprintf(f, "qmm: restart warning: %s; snapshot: %s\n", reason, path)
}

// restoreRestartState consumes a pending restart snapshot and installs its
// windows in order. It reports whether any window was restored; callers fall
// back to a normal initial window otherwise.
func (s *Server) restoreRestartState() bool {
	path := s.restartSnapshotPath()
	if path == "" {
		return false
	}
	rf, err := loadRestartSnapshot(path)
	if err != nil {
		s.logRestartWarning(path, err.Error())
		_ = os.Remove(path)
		return false
	}
	if rf == nil {
		return false
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.logRestartWarning(path, fmt.Sprintf("could not remove consumed restart snapshot: %v", err))
	}
	return s.installRestartWindows(rf, path)
}

func (s *Server) installRestartWindows(rf *restartFile, path string) bool {
	if rf == nil || len(rf.Windows) == 0 || rf.ActiveWindow < 0 || rf.ActiveWindow >= len(rf.Windows) {
		return false
	}
	var created []*window
	cleanup := func() {
		for _, w := range created {
			if w == nil || w.tree == nil {
				continue
			}
			for _, id := range w.tree.Panes() {
				if p := s.sess.panes[id]; p != nil {
					p.kill()
					delete(s.sess.panes, id)
				}
			}
		}
		s.sess.windows = windowList{}
	}
	for i := range rf.Windows {
		rw := &rf.Windows[i]
		w, warnings, err := s.spawnSavedWindow(rw.Tree, rw.Panes, fmt.Sprintf("restart window %d", i+1))
		for _, warning := range warnings {
			s.logRestartWarning(path, warning)
		}
		if err != nil {
			s.logRestartWarning(path, fmt.Sprintf("could not restore window %d: %v", i+1, err))
			cleanup()
			return false
		}
		ids := w.tree.Panes()
		if rw.ActivePane >= 0 && rw.ActivePane < len(ids) {
			w.activePane = ids[rw.ActivePane]
		}
		w.name = rw.Name
		w.pinnedName = rw.PinnedName
		w.zoomed = rw.Zoomed
		s.sess.windows.add(w)
		created = append(created, w)
	}
	if len(created) == 0 {
		cleanup()
		return false
	}
	s.sess.windows.activate(created[rf.ActiveWindow])
	// The last-window pointer is runtime navigation state, not layout state.
	s.sess.windows.last = nil
	s.relayout()
	return true
}

// prepareRestart captures and writes the restart snapshot. Frozen windows
// block restart just like they block shutdown.
func (s *Server) prepareRestart() error {
	if s == nil || s.sess == nil {
		return errors.New("no session to restart")
	}
	if s.restartRequested {
		return errors.New("session is already restarting")
	}
	if s.hasFrozenWindow() {
		return errors.New("thaw frozen windows before restarting the session")
	}
	return s.writeRestartSnapshot()
}

const restartUnsupportedClientNotice = "qmm: this client does not support restart; reattach with a newer qmm or run `qmm restart`"

func (c *clientConn) lacksRestartCapability() bool {
	return c != nil && c.codec != nil && (c.codec.Capabilities()&protocol.CapRestart == 0 ||
		c.renamedSinceAttach && c.codec.Capabilities()&protocol.CapRename == 0)
}

// startRestart prepares a restart and arms the event loop teardown. A prepare
// failure keeps the session running and reports the error to the requester.
func (s *Server) startRestart(requester *clientConn) {
	if s == nil || s.restartRequested {
		return
	}
	if requester.lacksRestartCapability() {
		requester.enqueue(protocol.Notice{Text: restartUnsupportedClientNotice})
		return
	}
	if err := s.prepareRestart(); err != nil {
		if requester != nil {
			requester.enqueue(protocol.Notice{Text: "qmm: could not restart session: " + err.Error()})
		}
		return
	}
	s.restartRequested = true
	s.restartRequester = requester
}

func (s *Server) requestInteractiveRestart(c *clientConn) {
	if s == nil || s.sess == nil || s.restartRequested {
		return
	}
	if c.lacksRestartCapability() {
		c.enqueue(protocol.Notice{Text: restartUnsupportedClientNotice})
		return
	}
	if s.blocksInteractiveRestart(c) {
		return
	}
	s.openRestartConfirm(c)
}
