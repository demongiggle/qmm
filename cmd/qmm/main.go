// Command qmm is a terminal multiplexer: panes in windows, multiple sessions,
// multiple clients, mouse support. Run `qmm` to start or attach to a session.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/demongiggle/qmm/internal/client"
	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/server"
	"github.com/demongiggle/qmm/internal/sessions"
	"github.com/demongiggle/qmm/internal/update"
)

// version is derived from the release tag by the Makefile and release builds
// through -ldflags. Untagged builds report "dev" and always offer the latest
// release when qmm update runs.
var version = "dev"

// startupExe captures the clean executable path before any self-update can
// replace the binary on disk (which appends " (deleted)" to /proc/self/exe on
// Linux).
var startupExe string

func main() {
	startupExe, _ = os.Executable()

	if len(os.Args) < 2 {
		if err := ensureDefaultAndAttach(); err != nil {
			fatal(err)
		}
		return
	}
	switch os.Args[1] {
	case "server":
		// Hidden internal subcommand: run one session daemon in the foreground.
		if err := runServer(os.Args[2:]); err != nil {
			fatal(err)
		}
	case "ls":
		if err := runList(os.Args[2:], "", os.Stdout); err != nil {
			fatal(err)
		}
	case "new":
		if err := runNew(os.Args[2:]); err != nil {
			fatal(err)
		}
	case "send-keys", "capture-pane", "split", "new-window":
		if err := runPaneCommand(os.Args[1], os.Args[2:], os.Stdout); err != nil {
			fatal(err)
		}
	case "attach":
		if err := runAttach(os.Args[2:]); err != nil {
			fatal(err)
		}
	case "kill-session":
		if err := runKillSession(os.Args[2:], "", os.Stdout); err != nil {
			fatal(err)
		}
	case "kill-server":
		if err := runKillServer(os.Args[2:], "", os.Stdout); err != nil {
			fatal(err)
		}
	case "rename-session":
		if err := runRenameSession(os.Args[2:], "", os.Stdout); err != nil {
			fatal(err)
		}
	case "restart":
		if err := runRestart(os.Args[2:], "", os.Stdout); err != nil {
			fatal(err)
		}
	case "update":
		if err := runUpdate(os.Args[2:], os.Stdout, os.Stderr); err != nil {
			fatal(err)
		}
	case "-h", "--help", "help":
		usage(os.Stdout)
	case "-v", "--version", "version":
		fmt.Printf("qmm %s\n", version)
	default:
		fmt.Fprintf(os.Stderr, "qmm: unknown command %q\n\n", os.Args[1])
		usage(os.Stderr)
		os.Exit(2)
	}
}

func usage(w *os.File) {
	fmt.Fprintf(w, `qmm %s — a terminal multiplexer

Usage:
  qmm                        Attach to the default (or sole) session, starting it if needed
  qmm ls                     List all running sessions
  qmm new [name]             Start a fresh session (auto-named if omitted) and attach
  qmm new -d [name [command]]  Start detached, optionally submit a shell command
  qmm send-keys -t target [-l] key ...  Send keys (-l for literal text)
  qmm capture-pane -t target [-S row]   Print screen (negative row includes history)
  qmm split -t target [-h|-v]           Split left/right (-h) or top/bottom (-v, default)
  qmm new-window -t target [-n name]    Create and focus a window
  qmm attach [name]          Attach to a running session (default if omitted)
  qmm kill-session <name>    Terminate a specific session
  qmm kill-server [name]     Terminate a session (or --all to stop every session)
  qmm rename-session <old> <new>  Rename a running session without restarting
  qmm restart [name]         Restart a session, restoring windows and commands
  qmm update                 Install the latest qmm release
  qmm --help                 Show this help
  qmm --version              Show version

Targets: session, session:window or session:window.pane (e.g. work:0.1).
Omitted indices use the active selection. Pane numbers match Ctrl-a q.

Self-update: qmm update downloads the newest release binary for this platform
and atomically replaces the executable. qmm update --arch arm64 chooses an
architecture and qmm update --pre also considers release candidates. Existing
sessions keep running on the previous binary; qmm restart relaunches a session
from the updated executable while restoring its windows and commands, and
launching a new session (from the CLI or via Ctrl-a S) always starts a fresh
daemon from the updated executable.

Inside qmm, press Ctrl-a to send a command prefix, followed by:
  |         split left/right (new pane to the right)
  -         split top/bottom (new pane below)
  c         new window
  n / p     next / previous window
  l         back to last window
  0-9       switch to window by number (two digits when ambiguous)
  x         kill current pane
  &         shut down session (confirm with y, cancel with n/Esc)
  R         restart session (confirm with y, cancel with n/Esc)
  o         cycle to next pane
  z         toggle floating zoom (centered, at least 2%% margins)
  Ctrl+←/→  resize pane; hold Ctrl to repeat (also: Ctrl+↑ Ctrl+↓)
  s         settings
  S         sessions menu (switch, rename or create a session)
  L         saved layouts (restore into a new window, save, delete)
  d         detach (session keeps running)
  Ctrl+a    send a literal Ctrl-a to the application
  ?         show categorized key help (Esc/q closes)

New panes and windows take focus as soon as they are created.

Mouse: click a pane to focus it, double-click it to toggle floating zoom,
click a window name in the status bar to switch windows, drag a pane border
to resize, or right-drag a pane to another window's tab to move it.
Help wraps long descriptions and scrolls on short or narrow terminals with
↑/↓ or PgUp/PgDn.

Config: $XDG_CONFIG_HOME/qmm/config.toml (or ~/.config/qmm/config.toml).
Set QMM_CONFIG to override the full file path; settings changes save
automatically and r / Ctrl-r in Ctrl-a s reloads external edits.
Set QMM_SOCKET_DIR to customize the socket location.
`, version)
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "qmm: %v\n", err)
	os.Exit(1)
}

func runServer(args []string) error {
	fs := flag.NewFlagSet("qmm server", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var name string
	initialDir := fs.String("initial-dir", "", "initial shell directory")
	fs.StringVar(&name, "session", sessions.DefaultName, "session name")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("server does not accept positional arguments")
	}
	return server.Run(server.Config{
		SessionName: name,
		InitialDir:  *initialDir,
		Version:     version,
	})
}

// runUpdate installs the latest GitHub release over the qmm executable.
func runUpdate(arguments []string, stdout, stderr io.Writer) error {
	err := update.Run(context.Background(), arguments, update.Options{
		CurrentVersion: version,
		Stdout:         stdout,
		Stderr:         stderr,
	})
	// The flag package prints update usage itself for --help.
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	return err
}

func formatSessionLine(info protocol.SessionInfo) string {
	winWord := "windows"
	if info.Windows == 1 {
		winWord = "window"
	}
	paneWord := "panes"
	if info.Panes == 1 {
		paneWord = "pane"
	}
	details := fmt.Sprintf("%d %s", info.Panes, paneWord)
	if info.Clients > 0 {
		details += fmt.Sprintf(", %d attached", info.Clients)
	}
	line := fmt.Sprintf("%s: %d %s (%s)", info.Name, info.Windows, winWord, details)
	if info.Version != "" {
		line += fmt.Sprintf(" [%s]", info.Version)
	}
	return line
}

func runList(args []string, dirOverride string, stdout io.Writer) error {
	if len(args) != 0 {
		return fmt.Errorf("ls does not accept arguments")
	}
	list, err := sessions.List(dirOverride)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, "no qmm sessions running")
		return nil
	}
	for _, info := range list {
		fmt.Fprintln(stdout, formatSessionLine(info))
	}
	return nil
}

// ensureDefaultAndAttach attaches to "default" if running, otherwise the first
// live session, or starts a fresh "default" session if none are running.
func ensureDefaultAndAttach() error {
	list, err := sessions.List("")
	if err != nil {
		return err
	}
	if len(list) > 0 {
		target := list[0].Name
		for _, info := range list {
			if info.Name == sessions.DefaultName {
				target = info.Name
				break
			}
		}
		sock, err := sessions.SocketPath("", target)
		if err != nil {
			return err
		}
		return attach(sock)
	}
	return startAndAttach(sessions.DefaultName)
}

func runNew(args []string) error {
	detached := len(args) > 0 && args[0] == "-d"
	if detached {
		args = args[1:]
	}
	if len(args) > 2 || !detached && len(args) > 1 {
		return fmt.Errorf("usage: qmm new [name] | qmm new -d [name [command]]")
	}
	var name string
	if len(args) >= 1 {
		name = args[0]
		if err := sessions.ValidateName(name); err != nil {
			return err
		}
	} else {
		list, err := sessions.List("")
		if err != nil {
			return err
		}
		name = sessions.NextName(list)
	}
	sock, err := sessions.SocketPath("", name)
	if err != nil {
		return err
	}
	if dialable(sock) {
		return fmt.Errorf("session %q already exists (use `qmm attach %s`)", name, name)
	}
	if detached {
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		pid, err := launchServer(name, sock, cwd)
		if err != nil {
			return err
		}
		if err := waitForServerReady(sock, 5*time.Second); err != nil {
			return err
		}
		// A socket can appear before the first shell is ready. Verify that
		// the daemon answering at this name is the child we just launched.
		info, err := sessions.QueryInfo(sock, 5*time.Second)
		if err != nil {
			return fmt.Errorf("start session %q: %w", name, err)
		}
		if info.PID != pid || info.Name != name {
			return fmt.Errorf("session %q was replaced during startup", name)
		}
		if len(args) == 2 {
			_, err = sendPaneRequest(sock, protocol.PaneRequest{
				Name: name, PID: pid, Window: 0, Pane: 0,
				Action: "send-keys", Input: []byte(args[1] + "\r"),
			})
			if err != nil {
				return fmt.Errorf("session started but command submission failed: %w", err)
			}
		}
		fmt.Println(name)
		return nil
	}
	return startAndAttach(name)
}

func runAttach(args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("usage: qmm attach [name]")
	}
	var name string
	if len(args) == 1 {
		name = args[0]
		if err := sessions.ValidateName(name); err != nil {
			return err
		}
	} else {
		var err error
		name, err = resolveDefaultTarget("", "attach")
		if err != nil {
			return err
		}
	}
	sock, err := sessions.SocketPath("", name)
	if err != nil {
		return err
	}
	return attach(sock)
}

func resolveDefaultTarget(dirOverride, command string) (string, error) {
	list, err := sessions.List(dirOverride)
	if err != nil {
		return "", err
	}
	if len(list) == 0 {
		return sessions.DefaultName, nil
	}
	for _, info := range list {
		if info.Name == sessions.DefaultName {
			return sessions.DefaultName, nil
		}
	}
	if len(list) == 1 {
		return list[0].Name, nil
	}
	names := make([]string, len(list))
	for i, info := range list {
		names[i] = info.Name
	}
	return "", fmt.Errorf("multiple sessions running (%s); specify one with `qmm %s <name>`", strings.Join(names, ", "), command)
}

func startAndAttach(name string) error {
	sock, err := sessions.SocketPath("", name)
	if err != nil {
		return err
	}
	// Check before spawning: a stale QMM_SESSION marker would otherwise start a
	// daemon and only then refuse to attach, leaving an orphan session behind.
	if err := nestedAttachError(sock); err != nil {
		return err
	}
	if !dialable(sock) {
		if err := spawnServer(name, sock); err != nil {
			return err
		}
		if err := waitForServerReady(sock, 5*time.Second); err != nil {
			return err
		}
	}
	return attach(sock)
}

func dialable(sock string) bool {
	c, err := net.DialTimeout("unix", sock, 300*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func waitForServerReady(sock string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		if dialable(sock) {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("timed out waiting for session %q to start", filepath.Base(sock))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// waitForServerExit waits until the server lock can be taken non-blockingly,
// proving the old daemon has exited and released its socket directory state.
func waitForServerExit(sock string, timeout time.Duration) error {
	lockPath := sock + ".lock"
	deadline := time.Now().Add(timeout)
	for {
		if serverLockReleased(lockPath, sock) {
			return nil
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("timed out waiting for session %q to exit", filepath.Base(sock))
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func serverLockReleased(lockPath, sock string) bool {
	f, err := os.OpenFile(lockPath, os.O_RDWR, 0)
	if err != nil {
		if !os.IsNotExist(err) {
			return false
		}
		// No lock file: only safe when no live socket still answers.
		return !dialable(sock)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return false
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return true
}

func spawnServer(name, sock string) error {
	_, err := launchServer(name, sock, "")
	return err
}

func launchServer(name, sock, dir string) (int, error) {
	exe, err := sessions.ResolveExecutable(startupExe)
	if err != nil {
		return 0, err
	}
	logPath := sessions.LogPath(sock, name)
	logf, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, fmt.Errorf("open server log: %w", err)
	}
	cmd := exec.Command(exe, "server", "--session", name)
	if dir != "" {
		cmd.Args = append(cmd.Args, "--initial-dir", dir)
	}
	cmd.Stdin = nil
	cmd.Stdout = logf
	cmd.Stderr = logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		logf.Close()
		return 0, fmt.Errorf("start server: %w", err)
	}
	// The child keeps the log file open; close our copy.
	_ = logf.Close()
	// Reap in background so we don't leave a zombie if it exits immediately.
	go func() { _ = cmd.Wait() }()
	return cmd.Process.Pid, nil
}

func execArgsForSwitch(req *client.SwitchRequest) []string {
	if req.Create {
		if req.Name != "" {
			return []string{"qmm", "new", req.Name}
		}
		return []string{"qmm", "new"}
	}
	if req.Name != "" {
		return []string{"qmm", "attach", req.Name}
	}
	return []string{"qmm", "attach"}
}

// A pane's name may be stale after a rename. Prefer the launching daemon's
// PID when both ends provide it; legacy panes only have a name.
func insideSession(name string, pid int) bool {
	inside := os.Getenv("QMM_SESSION")
	if inside == "" {
		return false
	}
	marker, _ := strconv.Atoi(os.Getenv("QMM_DAEMON_PID"))
	if marker > 0 && pid > 0 {
		return marker == pid
	}
	return inside == name
}

// nestedAttachError refuses to attach to the session whose pane this process
// runs in. Every qmm pane exports QMM_SESSION, so a client started from that
// pane inherits the name of its own session; attaching back to it nests qmm in
// itself: the server's min-of-clients policy then shrinks the session by one
// row per resize round (a pane is always a status row shorter than the
// session), and the client's own drawing becomes that pane's output, so the two
// feed each other until the session collapses to "terminal too small".
//
// The check reads the inherited environment directly, so it does not depend on
// the pane's shell syntax. Set QMM_ALLOW_NESTED to any non-empty value to
// override it, e.g. when a stale marker was carried into a shell that no longer
// feeds the session. Environment-scrubbing launchers (sudo, ssh without
// SendEnv, env -i) drop the marker and therefore bypass the guard; the
// server-side size policy has to stay the safety net for that case.
func nestedAttachError(sock string) error {
	if os.Getenv("QMM_ALLOW_NESTED") != "" {
		return nil
	}
	inside := filepath.Base(sock)
	var info protocol.SessionInfo
	if os.Getenv("QMM_SESSION") != "" && os.Getenv("QMM_DAEMON_PID") != "" {
		info, _ = sessions.QueryInfo(sock, time.Second)
	}
	if !insideSession(inside, info.PID) {
		return nil
	}
	return fmt.Errorf("this terminal is a pane of session %q — attaching to it from inside would nest qmm in itself; open a new terminal window, or clear the QMM_SESSION variable (or set QMM_ALLOW_NESTED) to override", inside)
}

func attach(sock string) error {
	if err := nestedAttachError(sock); err != nil {
		return err
	}
	req, err := client.AttachWithSwitch(sock)
	if err != nil {
		return err
	}
	if req == nil {
		return nil
	}
	if req.Restart {
		if req.Name != "" {
			if err := sessions.ValidateName(req.Name); err != nil {
				return err
			}
			sock = filepath.Join(filepath.Dir(sock), req.Name)
		}
		name := filepath.Base(sock)
		if err := waitForServerExit(sock, restartExitTimeout); err != nil {
			return fmt.Errorf("restart session %q: %w", name, err)
		}
		if err := spawnServer(name, sock); err != nil {
			return fmt.Errorf("restart session %q: %w", name, err)
		}
		if err := waitForServerReady(sock, restartReadyTimeout); err != nil {
			return fmt.Errorf("restart session %q: %w", name, err)
		}
		req = &client.SwitchRequest{Name: name}
	}
	// Re-exec the on-disk qmm binary so both a newly spawned session daemon
	// and this client process run the latest installed executable.
	exe, err := sessions.ResolveExecutable(startupExe)
	if err != nil {
		return fmt.Errorf("switch session: %w", err)
	}
	return syscall.Exec(exe, execArgsForSwitch(req), os.Environ())
}

func runKillSession(args []string, dirOverride string, stdout io.Writer) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: qmm kill-session <name>")
	}
	name := args[0]
	if err := sessions.ValidateName(name); err != nil {
		return err
	}
	return killNamedSession(dirOverride, name, stdout)
}

func runKillServer(args []string, dirOverride string, stdout io.Writer) error {
	if len(args) > 1 {
		return fmt.Errorf("usage: qmm kill-server [name | --all]")
	}
	if len(args) == 1 && (args[0] == "--all" || args[0] == "-a") {
		list, err := sessions.List(dirOverride)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return fmt.Errorf("no qmm sessions running")
		}
		for _, info := range list {
			if err := killNamedSession(dirOverride, info.Name, stdout); err != nil {
				return err
			}
		}
		return nil
	}
	if len(args) == 1 {
		if err := sessions.ValidateName(args[0]); err != nil {
			return err
		}
		return killNamedSession(dirOverride, args[0], stdout)
	}
	name, err := resolveDefaultTarget(dirOverride, "kill-server")
	if err != nil {
		return fmt.Errorf("%v; or use `qmm kill-server --all`", err)
	}
	return killNamedSession(dirOverride, name, stdout)
}

func killNamedSession(dirOverride, name string, stdout io.Writer) error {
	sock, err := sessions.SocketPath(dirOverride, name)
	if err != nil {
		return err
	}
	conn, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil {
		return fmt.Errorf("no qmm session %q running (socket %s)", name, sock)
	}
	defer conn.Close()
	codec := protocol.NewCodec(conn)
	// The server accepts a bare Shutdown before the Hello handshake.
	if err := codec.Send(protocol.Shutdown{}); err != nil {
		return fmt.Errorf("send shutdown: %w", err)
	}
	fmt.Fprintf(stdout, "qmm: session %q shutting down\n", name)
	return nil
}

const (
	restartControlTimeout = 5 * time.Second
	restartExitTimeout    = 10 * time.Second
	restartReadyTimeout   = 5 * time.Second
)

func runRenameSession(args []string, dir string, stdout io.Writer) error {
	if len(args) != 2 {
		return errors.New("usage: qmm rename-session <old> <new>")
	}
	if err := sessions.Rename(dir, args[0], args[1], 0); err != nil {
		return fmt.Errorf("rename session %q to %q: %w", args[0], args[1], err)
	}
	fmt.Fprintf(stdout, "qmm: session %q is now %q\n", args[0], args[1])
	return nil
}

func runRestart(args []string, dirOverride string, writers ...io.Writer) error {
	stdout := io.Writer(os.Stdout)
	if len(writers) > 0 && writers[0] != nil {
		stdout = writers[0]
	}
	if len(args) > 1 {
		return fmt.Errorf("usage: qmm restart [name]")
	}
	var name string
	if len(args) == 1 {
		name = args[0]
		if err := sessions.ValidateName(name); err != nil {
			return err
		}
	} else {
		var err error
		name, err = resolveDefaultTarget(dirOverride, "restart")
		if err != nil {
			return err
		}
	}
	nestedError := func() error {
		return fmt.Errorf("cannot restart session %q from inside it — the restart would kill this command; run `qmm restart %s` from another terminal", name, name)
	}
	if os.Getenv("QMM_DAEMON_PID") == "" && insideSession(name, 0) {
		return nestedError()
	}
	sock, err := sessions.SocketPath(dirOverride, name)
	if err != nil {
		return err
	}
	info, err := sessions.QueryInfo(sock, time.Second)
	if insideSession(name, info.PID) {
		return nestedError()
	}
	if err != nil {
		return fmt.Errorf("no qmm session %q running (socket %s)", name, sock)
	}
	if !slices.Contains(info.Features, protocol.FeatureRestart) {
		return fmt.Errorf("running session %q does not support restart; update qmm and start a new session, then restart from there", name)
	}
	if err := requestRestartControl(sock, restartControlTimeout); err != nil {
		return fmt.Errorf("restart session %q: %w", name, err)
	}
	fmt.Fprintf(stdout, "qmm: session %q restarting\n", name)
	if err := waitForServerExit(sock, restartExitTimeout); err != nil {
		return err
	}
	if err := spawnServer(name, sock); err != nil {
		return err
	}
	if err := waitForServerReady(sock, restartReadyTimeout); err != nil {
		return err
	}
	return attach(sock)
}

// requestRestartControl sends a restart request over a control-only
// connection and waits for the server's Restarting result.
func requestRestartControl(sock string, timeout time.Duration) error {
	conn, err := net.DialTimeout("unix", sock, timeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	codec := protocol.NewCodec(conn)
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return err
	}
	if err := sessions.ControlHandshake(codec); err != nil {
		return err
	}
	if codec.Capabilities()&protocol.CapRestart == 0 {
		return errors.New("running session does not support restart (missing restart capability)")
	}
	if err := codec.Send(protocol.RestartRequest{}); err != nil {
		return fmt.Errorf("send restart request: %w", err)
	}
	for {
		msg, err := codec.Recv()
		if err != nil {
			return fmt.Errorf("wait for restart: %w", err)
		}
		restarting, ok := msg.(protocol.Restarting)
		if !ok {
			continue
		}
		if restarting.Error != "" {
			return errors.New(restarting.Error)
		}
		return nil
	}
}
