package server

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"syscall"
	"unicode/utf8"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"

	"github.com/demongiggle/qmm/internal/layout"
	"github.com/demongiggle/qmm/internal/theme"
	"github.com/demongiggle/qmm/internal/vt10x"
)

const (
	minCols    = 40
	minRows    = 10
	statusRows = 1
)

// pane is one shell running inside a PTY, rendered through a virtual terminal.
type pane struct {
	id             int
	cmd            *exec.Cmd
	ptmx           *os.File
	vt             vt10x.Terminal
	sb             scrollback
	controlWriting atomic.Bool
}

// window is a tab inside the session, holding a split tree of panes.
type window struct {
	id         windowID
	number     int
	tree       *layout.Tree
	activePane int
	zoomed     bool
	frozen     bool
	name       string
	// pinnedName keeps an explicit layout name visible instead of letting
	// automatic process-based renaming replace it.
	pinnedName bool
}

// session is one qmm session: a named set of windows.
type session struct {
	name        string
	windows     windowList
	dropdown    dropdownState
	nextPaneID  int
	panes       map[int]*pane
	settings    settingsState
	panePalette atomic.Pointer[theme.Palette]

	// exitCh receives pane IDs whose child process has exited.
	exitCh   chan int
	stopping <-chan struct{}
	// onOutput is called after a pane produces output; used to schedule a
	// re-render. May be nil in tests.
	onOutput func()
}

func (s *session) sessionName() string {
	if s != nil && s.name != "" {
		return s.name
	}
	return "default"
}

func newSession() *session {
	s := &session{
		panes:    map[int]*pane{},
		settings: defaultSettings(),
	}
	return s
}

// fallbackActivePane selects the previous pane in creation order, or the
// first remaining pane when removedID was the first.
func (s *session) fallbackActivePane(w *window, removedID int) (int, bool) {
	if w == nil || w.tree == nil {
		return 0, false
	}
	ids := w.tree.Panes()
	sort.Ints(ids)
	if len(ids) == 0 {
		return 0, false
	}
	fallback := ids[0]
	for _, id := range ids {
		if id < removedID {
			fallback = id
		} else {
			break
		}
	}
	return fallback, true
}

// fgInfo inspects the foreground process group of the pane's PTY and returns
// its command name and working directory (best effort; both may be empty).
// Note: pgid from TCGETPGRP equals the process group leader's pid; if that
// leader has exited but the group lives on, /proc/<pgid> lookups fail and we
// fall back to "" (the window keeps its previous name).
func fgInfo(p *pane) (name, cwd string) {
	if p == nil || p.ptmx == nil {
		return "", ""
	}
	fd := p.ptmx.Fd()
	pgid, err := tcgetpgrp(fd)
	if err != nil || pgid <= 0 {
		return "", ""
	}
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pgid)); err == nil {
		name = strings.TrimSpace(string(b))
	}
	if d, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", pgid)); err == nil {
		cwd = d
	}
	return name, cwd
}

func tcgetpgrp(fd uintptr) (int, error) {
	return unix.IoctlGetInt(int(fd), unix.TIOCGPGRP)
}

// spawnPane starts a shell for a new pane with the given working directory.
func (s *session) spawnPane(dir string, cols, rows int) (*pane, error) {
	return s.spawnPaneCommand(dir, nil, cols, rows)
}

// spawnPaneCommand opens the same login shell as a new pane and, for a
// restore, submits the saved foreground command to that shell.
func (s *session) spawnPaneCommand(dir string, argv []string, cols, rows int) (*pane, error) {
	cmd := exec.Command(shellPath(), "-l")
	var line, script string
	if len(argv) > 0 {
		var err error
		line, script, err = restoredCommandLine(cmd.Path, argv)
		if err != nil {
			return nil, fmt.Errorf("prepare saved command: %w", err)
		}
	}
	// Be explicit: the child gets its own session and controlling tty so a
	// process-group kill aimed at a pane can never hit our own group.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if dir != "" {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			cmd.Dir = dir
		}
	}
	if cmd.Dir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			cmd.Dir = home
		}
	}

	cmd.Env = append(cmd.Environ(), "TERM=xterm-256color", "QMM_SESSION="+s.sessionName(), fmt.Sprintf("QMM_DAEMON_PID=%d", os.Getpid()))

	if cols < 1 {
		cols = 80
	}
	if rows < 1 {
		rows = 24
	}
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
	if err != nil {
		if script != "" {
			_ = os.Remove(script)
		}
		return nil, fmt.Errorf("spawn shell: %w", err)
	}

	id := s.nextPaneID
	s.nextPaneID++

	p := &pane{
		id:   id,
		cmd:  cmd,
		ptmx: ptmx,
	}
	p.initTerminal(cols, rows, vt10x.WithWriter(ptmx), vt10x.WithColorQuery(s.panePaletteColor))
	go p.readLoop(s.onOutput)
	// Only the shell's exit ends the pane. A PTY read error alone says
	// nothing about whether the process is still alive.
	go func() {
		_ = cmd.Wait()
		if script != "" {
			_ = os.Remove(script)
		}
		if s.exitCh != nil {
			select {
			case s.exitCh <- id:
			case <-s.stopping:
			}
		}
	}()
	if line != "" {
		if _, err := ptmx.WriteString(line + "\n"); err != nil {
			_ = ptmx.Close()
			_ = cmd.Process.Kill()
			return nil, fmt.Errorf("submit saved command: %w", err)
		}
	}
	s.panes[id] = p
	return p, nil
}

func shellPath() string {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	return shell
}

const (
	maxCommandArgs     = 64
	maxCommandArgBytes = 4096
)

var shellBases = map[string]bool{
	"ash": true, "bash": true, "csh": true, "dash": true, "elvish": true,
	"fish": true, "ksh": true, "mksh": true, "nu": true, "pdksh": true,
	"pwsh": true, "sh": true, "tcsh": true, "xonsh": true, "yash": true,
	"zsh": true,
}

// foregroundProcess inspects the foreground process group of a pane. It returns
// the full argv, the process's current working directory, and whether argv looks
// like an idle login/interactive shell. A shell pane saves no command: restore
// opens a fresh shell in the saved cwd instead.
func foregroundProcess(p *pane) (argv []string, cwd string, isShell bool) {
	if p == nil || p.ptmx == nil {
		return nil, "", false
	}
	pgid, err := tcgetpgrp(p.ptmx.Fd())
	if err != nil || pgid <= 0 {
		return nil, "", false
	}
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pgid)); err == nil {
		argv = splitProcCmdline(b)
	}
	if d, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", pgid)); err == nil {
		cwd = d
	}
	return argv, cwd, isShellArgv(argv)
}

// splitProcCmdline parses /proc/<pid>/cmdline and returns nil when the command
// cannot be persisted safely (invalid UTF-8, too many arguments, or too large).
func splitProcCmdline(b []byte) []string {
	parts := strings.Split(string(b), "\x00")
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return cleanCommandArgv(parts)
}

func cleanCommandArgv(argv []string) []string {
	if len(argv) == 0 || len(argv) > maxCommandArgs || argv[0] == "" {
		return nil
	}
	total := 0
	for _, arg := range argv {
		if !utf8.ValidString(arg) {
			return nil
		}
		total += len(arg)
		if total > maxCommandArgBytes {
			return nil
		}
	}
	out := make([]string, len(argv))
	copy(out, argv)
	return out
}

func isShellArgv(argv []string) bool {
	if len(argv) == 0 {
		return false
	}
	base := strings.TrimPrefix(filepath.Base(argv[0]), "-")
	if !shellBases[base] {
		return false
	}
	if len(argv) == 1 {
		return true
	}
	// qmm starts login shells with a single -l/--login/interactive flag. A
	// shell running a script or -c command is a real command worth restoring.
	if len(argv) == 2 {
		switch argv[1] {
		case "-l", "--login", "-i", "--interactive":
			return true
		}
	}
	return false
}

// paneForegroundProcess reports whether a foreground process other than the
// pane's idle login shell currently owns the PTY, along with its best-effort
// process name. It checks only the PTY foreground process group (TIOCGPGRP),
// not background or suspended shell jobs.
func paneForegroundProcess(p *pane) (name string, busy bool) {
	if p == nil || p.ptmx == nil || p.cmd == nil || p.cmd.Process == nil {
		return "", false
	}
	pgid, err := tcgetpgrp(p.ptmx.Fd())
	if err != nil || pgid <= 0 {
		return "", false
	}
	var argv []string
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pgid)); err == nil {
		argv = splitProcCmdline(b)
	}
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pgid)); err == nil {
		name = strings.TrimSpace(string(b))
	}
	if name == "" && len(argv) > 0 {
		name = strings.TrimPrefix(filepath.Base(argv[0]), "-")
	}
	if pgid != p.cmd.Process.Pid {
		return name, true
	}
	// Same PID as the root shell: idle unless the shell exec'd into a
	// non-shell command (best-effort via /proc on Linux).
	if len(argv) > 0 && !isShellArgv(argv) && !matchesPaneShell(p, argv) {
		return name, true
	}
	return "", false
}

// matchesPaneShell recognizes an idle invocation of the pane's own login shell
// even when $SHELL is not listed in shellBases.
func matchesPaneShell(p *pane, argv []string) bool {
	if p == nil || p.cmd == nil || len(argv) == 0 {
		return false
	}
	shellBase := strings.TrimPrefix(filepath.Base(p.cmd.Path), "-")
	argBase := strings.TrimPrefix(filepath.Base(argv[0]), "-")
	if shellBase == "" || argBase != shellBase {
		return false
	}
	if len(argv) == 1 {
		return true
	}
	if len(argv) == 2 {
		switch argv[1] {
		case "-l", "--login", "-i", "--interactive":
			return true
		}
	}
	return false
}

// kill sends SIGHUP to the pane's foreground process group (like a terminal
// hangup) and closes the master side of the PTY. Falls back to signalling the
// direct child if the group signal fails.
func (p *pane) kill() {
	if p.cmd != nil && p.cmd.Process != nil {
		// The child is a session leader (Setsid), so pgid == pid.
		if err := syscall.Kill(-p.cmd.Process.Pid, syscall.SIGHUP); err != nil {
			_ = syscall.Kill(p.cmd.Process.Pid, syscall.SIGHUP)
		}
	}
	_ = p.ptmx.Close()
}

// newWindow creates and activates a fresh window with one pane. Its shell
// starts in the active pane's working directory, matching splits.
func (s *session) newWindow(cols, rows int) (*window, error) {
	return s.newWindowIn(s.activePaneCWD(), cols, rows)
}

func (s *session) newWindowIn(dir string, cols, rows int) (*window, error) {
	p, err := s.spawnPane(dir, cols, rows)
	if err != nil {
		return nil, err
	}
	w := &window{tree: layout.New(p.id), activePane: p.id}
	s.windows.add(w)
	w.name = fmt.Sprintf("window %d", w.number)
	if s.opts().autoNameWindows() {
		if n, _ := fgInfo(p); n != "" {
			w.name = n
		}
	}
	return w, nil
}

// activePane returns the active pane of the active window, or nil.
func (s *session) activePane() *pane {
	w := s.activeWindow()
	if w == nil {
		return nil
	}
	return s.panes[w.activePane]
}

// focusedPane returns the pane that currently owns keyboard and copy/paste
// focus: the global drop-down pane while it is open, otherwise the active
// window's active pane.
func (s *session) focusedPane() *pane {
	if s == nil {
		return nil
	}
	if s.dropdown.open && s.dropdown.pane != nil {
		return s.dropdown.pane
	}
	return s.activePane()
}

func (s *session) isDropdownPane(paneID int) bool {
	return s != nil && s.dropdown.pane != nil && s.dropdown.pane.id == paneID
}

// activePaneCWD returns the working directory of the active pane's foreground
// process, or "" when it cannot be determined. New panes and windows use it so
// they start where the user currently is.
func (s *session) activePaneCWD() string {
	p := s.activePane()
	if p == nil {
		return ""
	}
	_, dir := fgInfo(p)
	return dir
}

// splitActivePane splits the active pane and focuses the new pane. dir is
// layout.Vertical (divider vertical) or layout.Horizontal.
func (s *session) splitActivePane(cols, rows int, dir layout.Direction) (*window, error) {
	w := s.activeWindow()
	if w == nil {
		return nil, fmt.Errorf("no active window")
	}
	// New pane starts in the same working directory as the current one.
	return s.splitPane(w, w.activePane, cols, rows, dir)
}

func (s *session) splitPane(w *window, target, cols, rows int, dir layout.Direction) (*window, error) {
	_, cwd := fgInfo(s.panes[target])
	np, err := s.spawnPane(cwd, cols, rows)
	if err != nil {
		return nil, err
	}
	if !w.tree.Split(target, np.id, dir) {
		np.kill()
		delete(s.panes, np.id)
		return nil, fmt.Errorf("split failed")
	}
	w.activePane = np.id
	return w, nil
}
