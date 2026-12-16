package server

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BurntSushi/toml"

	"github.com/demongiggle/qmm/internal/layout"
	"github.com/demongiggle/qmm/internal/protocol"
)

const (
	layoutFileVersion = 1
	maxLayoutNameLen  = 32
)

// savedLayout is one reusable window template. Panes are stored in the same
// depth-first order as the tree's leaf indexes.
type savedLayout struct {
	Name  string      `toml:"name"`
	Tree  layout.Spec `toml:"tree"`
	Panes []savedPane `toml:"panes"`
}

// savedPane records where a pane started and, when it was busy, the foreground
// process argv to run again. An empty Command means a login shell.
type savedPane struct {
	CWD     string   `toml:"cwd,omitempty"`
	Command []string `toml:"command,omitempty"`
}

type layoutFile struct {
	Version int           `toml:"version"`
	Layouts []savedLayout `toml:"layouts"`
}

// initLayouts resolves the layouts file beside config.toml and loads it once at
// startup. A failure never prevents the server from starting; the menu reports
// it and disables destructive writes when the file cannot be recovered.
func (s *Server) initLayouts() {
	if s.configPath == "" {
		s.layoutsErr = "could not resolve config path for layouts file"
		s.layoutsReadOnly = true
		return
	}
	s.layoutsPath = filepath.Join(filepath.Dir(s.configPath), "layouts.toml")
	s.reloadLayouts(nil)
}

// reloadLayouts refreshes the in-memory list from disk. Existing in-memory
// layouts are replaced only by a successful read so a transient I/O failure
// does not silently clear the menu.
func (s *Server) reloadLayouts(after func()) {
	path, logPath, files := s.layoutsPath, s.configLogPath, s.files()
	s.queuePersistence(func() persistenceWork {
		return func() func() {
			if path == "" {
				return func() {
					s.layoutsErr = "layouts path unavailable"
					s.layoutsReadOnly = true
					if after != nil {
						after()
					}
				}
			}
			list, warning, readOnly := files.loadLayouts(path)
			if warning != nil {
				files.logWarning(logPath, *warning)
			}
			return func() {
				s.layoutsReadOnly = readOnly
				s.layoutsErr = ""
				if warning != nil {
					s.layoutsErr = layoutWarningMessage(*warning)
				}
				if !readOnly {
					s.layouts = list
				}
				if after != nil {
					after()
				}
			}
		}
	})
}

func layoutWarningMessage(w configWarning) string {
	msg := w.Reason
	if w.BackupPath != "" {
		msg += "; backup: " + w.BackupPath
	}
	return msg
}

// loadLayouts reads and validates every entry before any pane is spawned.
// Malformed or invalid files are moved aside so user data survives; a newer
// file version is left untouched and puts the menu into read-only mode.
func loadLayouts(path string) ([]savedLayout, *configWarning, bool) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, false
	}
	if err != nil {
		warning := recoverLayouts(path, fmt.Sprintf("could not read layouts: %v", err))
		return nil, warning, warning.BackupPath == ""
	}

	var lf layoutFile
	if _, err := toml.Decode(string(b), &lf); err != nil {
		warning := recoverLayouts(path, fmt.Sprintf("could not parse layouts: %v", err))
		return nil, warning, warning.BackupPath == ""
	}
	if lf.Version > layoutFileVersion {
		return nil, &configWarning{
			Reason:     fmt.Sprintf("layouts file version %d is newer than supported version %d; not loading it", lf.Version, layoutFileVersion),
			ConfigPath: path,
		}, true
	}
	if err := validateSavedLayouts(lf.Layouts); err != nil {
		warning := recoverLayouts(path, fmt.Sprintf("invalid layouts file: %v", err))
		return nil, warning, warning.BackupPath == ""
	}
	sortLayouts(lf.Layouts)
	return lf.Layouts, nil, false
}

func recoverLayouts(path, reason string) *configWarning {
	backupPath := fmt.Sprintf("%s.%s.bak", path, time.Now().Format("20060102-150405.000000000"))
	if err := os.Rename(path, backupPath); err != nil {
		return &configWarning{
			Reason:     fmt.Sprintf("%s; could not create backup: %v", reason, err),
			ConfigPath: path,
		}
	}
	return &configWarning{Reason: reason, BackupPath: backupPath, ConfigPath: path}
}

func validateSavedLayouts(list []savedLayout) error {
	seen := make(map[string]bool, len(list))
	for i := range list {
		l := &list[i]
		name := strings.TrimSpace(l.Name)
		if err := validateLayoutName(name); err != nil {
			return fmt.Errorf("layout %d: %w", i+1, err)
		}
		l.Name = name
		if seen[name] {
			return fmt.Errorf("duplicate layout name %q", name)
		}
		seen[name] = true
		if len(l.Panes) == 0 {
			return fmt.Errorf("layout %q has no panes", name)
		}
		ids := make([]int, len(l.Panes))
		for j := range ids {
			ids[j] = j
		}
		if _, err := layout.FromSpec(l.Tree, ids); err != nil {
			return fmt.Errorf("layout %q: %w", name, err)
		}
		for j := range l.Panes {
			cmd := l.Panes[j].Command
			if len(cmd) > 0 {
				cleaned := cleanCommandArgv(cmd)
				if cleaned == nil {
					return fmt.Errorf("layout %q pane %d has an invalid command", name, j+1)
				}
				l.Panes[j].Command = cleaned
			}
			if !utf8.ValidString(l.Panes[j].CWD) {
				return fmt.Errorf("layout %q pane %d has an invalid working directory", name, j+1)
			}
		}
	}
	return nil
}

func validateLayoutName(name string) error {
	if name == "" {
		return errors.New("name is empty")
	}
	if len(name) > maxLayoutNameLen {
		return fmt.Errorf("name is longer than %d characters", maxLayoutNameLen)
	}
	for _, r := range name {
		ok := (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') ||
			r == '.' || r == '_' || r == '-'
		if !ok {
			return fmt.Errorf("name %q may only use letters, digits, '.', '_' and '-'", name)
		}
	}
	return nil
}

func sortLayouts(list []savedLayout) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := strings.ToLower(list[i].Name), strings.ToLower(list[j].Name)
		if a != b {
			return a < b
		}
		return list[i].Name < list[j].Name
	})
}

func layoutIndex(list []savedLayout, name string) int {
	for i := range list {
		if list[i].Name == name {
			return i
		}
	}
	return -1
}

func nextLayoutName(list []savedLayout) string {
	used := make(map[string]bool, len(list))
	for _, l := range list {
		used[l.Name] = true
	}
	for i := 1; ; i++ {
		name := fmt.Sprintf("layout-%d", i)
		if !used[name] {
			return name
		}
	}
}

// writeLayouts atomically replaces path with a complete layouts file.
func writeLayouts(path string, list []savedLayout) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".qmm-layouts-*.tmp")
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
	sorted := append([]savedLayout(nil), list...)
	sortLayouts(sorted)
	if err := toml.NewEncoder(f).Encode(layoutFile{Version: layoutFileVersion, Layouts: sorted}); err != nil {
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

// snapshotPane captures one pane's working directory and, when a foreground
// process owns the PTY, its argv. Idle login shells save no command.
func snapshotPane(p *pane) savedPane {
	var saved savedPane
	if p == nil {
		return saved
	}
	argv, cwd, isShell := foregroundProcess(p)
	if cwd != "" && utf8.ValidString(cwd) {
		saved.CWD = cwd
	}
	if !isShell {
		saved.Command = argv
	}
	return saved
}

// snapshotLayout captures the live pane tree before queuing a disk write.
func (s *Server) snapshotLayout(name string) (savedLayout, error) {
	name = strings.TrimSpace(name)
	if err := validateLayoutName(name); err != nil {
		return savedLayout{}, err
	}
	w := s.activeWindow()
	if w == nil || w.tree == nil {
		return savedLayout{}, errors.New("no active window")
	}
	ids := w.tree.Panes()
	if len(ids) == 0 {
		return savedLayout{}, errors.New("active window has no panes")
	}
	saved := savedLayout{
		Name:  name,
		Tree:  w.tree.Spec(),
		Panes: make([]savedPane, len(ids)),
	}
	for i, id := range ids {
		saved.Panes[i] = snapshotPane(s.sess.panes[id])
	}

	return saved, nil
}

var errLayoutExists = errors.New("layout already exists")

func (s *Server) saveCurrentLayout(name string, overwrite bool, after func(savedLayout, bool, error)) {
	saved, err := s.snapshotLayout(name)
	if err != nil {
		after(savedLayout{}, false, err)
		return
	}
	existed := false
	s.editLayouts(func(list []savedLayout) ([]savedLayout, error) {
		idx := layoutIndex(list, saved.Name)
		existed = idx >= 0
		switch {
		case !existed:
			return append(list, saved), nil
		case overwrite:
			list[idx] = saved
			return list, nil
		default:
			return nil, errLayoutExists
		}
	}, func(err error) {
		after(saved, existed, err)
	})
}

func (s *Server) deleteSavedLayout(name string, after func(error)) {
	s.editLayouts(func(list []savedLayout) ([]savedLayout, error) {
		idx := layoutIndex(list, name)
		if idx < 0 {
			return nil, fmt.Errorf("layout %q not found", name)
		}
		return append(list[:idx], list[idx+1:]...), nil
	}, after)
}

func (s *Server) editLayouts(edit func([]savedLayout) ([]savedLayout, error), after func(error)) {
	path, files := s.layoutsPath, s.files()
	s.queuePersistence(func() persistenceWork {
		// Previous writes or reloads have already committed on the event loop.
		list, err := edit(append([]savedLayout(nil), s.layouts...))
		if err == nil {
			switch {
			case path == "":
				err = errors.New("layouts path unavailable")
			case s.layoutsReadOnly:
				err = errors.New("layouts file is read-only")
			}
		}
		return func() func() {
			if err == nil {
				sortLayouts(list)
				err = files.writeLayouts(path, list)
			}
			return func() {
				if err == nil {
					s.layouts = list
					s.layoutsErr = ""
				}
				after(err)
			}
		}
	})
}

// spawnSavedWindow builds a window from a saved tree and pane list at the
// current content size. A saved command that cannot be relaunched falls back
// to an idle login shell and is reported as a warning. The window is not added
// to the session; callers configure and activate it.
func (s *Server) spawnSavedWindow(spec layout.Spec, panes []savedPane, label string) (*window, []string, error) {
	dummyIDs := make([]int, len(panes))
	for i := range dummyIDs {
		dummyIDs[i] = i
	}
	shape, err := layout.FromSpec(spec, dummyIDs)
	if err != nil {
		return nil, nil, err
	}
	rects := shape.Compute(s.contentRect())

	ids := make([]int, 0, len(panes))
	cleanup := func() {
		for _, id := range ids {
			if p := s.sess.panes[id]; p != nil {
				p.kill()
				delete(s.sess.panes, id)
			}
		}
	}
	var warnings []string
	for i, sp := range panes {
		rect := rects[i]
		cols, rows := max(1, rect.W), max(1, rect.H)
		p, err := s.sess.spawnPaneCommand(sp.CWD, sp.Command, cols, rows)
		if err != nil && len(sp.Command) > 0 {
			warnings = append(warnings, fmt.Sprintf("%s pane %d: %v", label, i+1, err))
			p, err = s.sess.spawnPaneCommand(sp.CWD, nil, cols, rows)
		}
		if err != nil {
			cleanup()
			return nil, warnings, fmt.Errorf("pane %d: %w", i+1, err)
		}
		ids = append(ids, p.id)
	}

	tree, err := layout.FromSpec(spec, ids)
	if err != nil {
		cleanup()
		return nil, warnings, err
	}
	return &window{tree: tree, activePane: ids[0]}, warnings, nil
}

// restoreLayout builds a new window from a saved layout. Existing windows are
// left untouched. The interactive shell displays errors from the command.
func (s *Server) restoreLayout(c *clientConn, l savedLayout) error {
	w, warnings, err := s.spawnSavedWindow(l.Tree, l.Panes, fmt.Sprintf("layout %q", l.Name))
	if err != nil {
		return fmt.Errorf("restore layout %q: %w", l.Name, err)
	}
	w.name = l.Name
	w.pinnedName = true
	s.sess.windows.add(w)
	s.relayout()
	s.needFull = true
	s.broadcast()
	if len(warnings) != 0 {
		path, logPath, files := s.layoutsPath, s.configLogPath, s.files()
		s.queuePersistence(func() persistenceWork {
			return func() func() {
				for _, warning := range warnings {
					files.logWarning(logPath, configWarning{Reason: warning, ConfigPath: path})
				}
				return func() {}
			}
		})
	}
	for _, warning := range warnings {
		if c != nil {
			c.enqueue(protocol.Notice{Text: "qmm: " + warning})
		}
	}
	return nil
}
