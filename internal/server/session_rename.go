package server

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/sessions"
)

type renameCall struct {
	request  protocol.RenameRequest
	reply    chan protocol.RenameResult
	deadline time.Time
}

func (s *Server) submitRename(req protocol.RenameRequest) protocol.RenameResult {
	call := renameCall{req, make(chan protocol.RenameResult, 1), time.Now().Add(restartControlTimeout)}
	timer := time.NewTimer(time.Until(call.deadline))
	defer timer.Stop()
	select {
	case s.renameReqs <- call:
	case <-s.stopping:
		return protocol.RenameResult{Error: "session stopping"}
	case <-timer.C:
		return protocol.RenameResult{Error: "timed out submitting rename"}
	}
	select {
	case result := <-call.reply:
		return result
	case <-s.stopping:
		select {
		case result := <-call.reply:
			return result
		default:
			return protocol.RenameResult{Error: "session stopping"}
		}
	case <-timer.C:
		return protocol.RenameResult{Error: "timed out waiting for rename"}
	}
}

func safeAuxiliary(info os.FileInfo) bool {
	st := info.Sys().(*syscall.Stat_t)
	return info.Mode().IsRegular() && st.Nlink == 1 && st.Uid == uint32(os.Geteuid())
}

func lockSession(sock string) (*os.File, error) {
	lock, err := os.OpenFile(sock+".lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, fmt.Errorf("open socket lock: %w", err)
	}
	if info, err := lock.Stat(); err != nil || !safeAuxiliary(info) {
		lock.Close()
		return nil, fmt.Errorf("unsafe socket lock %s", lock.Name())
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("another server is already running (lock %s)", lock.Name())
	}
	return lock, nil
}

func stagePID(path string) (os.FileInfo, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil {
		_, err = fmt.Fprintln(f, os.Getpid())
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return info, err
}

// renameSession runs only on the owning event loop. The socket move is the
// commit point; no fallible setup remains after the new name becomes visible.
func (s *Server) renameSession(req protocol.RenameRequest) error {
	if err := sessions.ValidateName(req.OldName); err != nil {
		return err
	}
	if err := sessions.ValidateName(req.NewName); err != nil {
		return err
	}
	if req.OldName != s.name || req.PID != os.Getpid() {
		return errors.New("session was renamed or replaced")
	}
	if req.NewName == s.name {
		return nil
	}
	dest, err := sessions.SocketPath(filepath.Dir(s.sock), req.NewName)
	if err != nil {
		return err
	}
	if len(dest) >= len(unix.RawSockaddrUnix{}.Path) {
		return errors.New("session socket path is too long")
	}
	lock, err := lockSession(dest)
	if err != nil {
		return err
	}
	defer func() {
		if s.lock != lock {
			lock.Close()
		}
	}()
	if !sameFile(s.pid, s.pidInfo) {
		return errors.New("source PID file replaced")
	}
	if !sameFile(s.sock, s.socketInfo) {
		return errors.New("source socket replaced")
	}
	for _, path := range []string{dest, dest + restartSnapshotSuffix, s.sock + restartSnapshotSuffix} {
		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("session path %q already exists", filepath.Base(path))
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	logPath := sessions.LogPath(dest, req.NewName)
	if info, err := os.Lstat(logPath); err == nil {
		if !safeAuxiliary(info) {
			return fmt.Errorf("unsafe session log %s", logPath)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	pid := dest + ".pid"
	pidInfo, err := stagePID(pid)
	if err != nil {
		return fmt.Errorf("stage session PID: %w", err)
	}
	if err := unix.Renameat2(unix.AT_FDCWD, s.sock, unix.AT_FDCWD, dest, unix.RENAME_NOREPLACE); err != nil {
		_ = os.Remove(pid)
		return fmt.Errorf("move session socket: %w", err)
	}
	oldLock, oldPID := s.lock, s.pid
	s.pidInfo = pidInfo
	s.name, s.sess.name, s.cfg.SessionName = req.NewName, req.NewName, req.NewName
	s.sock, s.pid, s.configLogPath, s.lock = dest, pid, logPath, lock
	_ = os.Remove(oldPID)
	_ = oldLock.Close()
	s.pendingMu.Lock()
	for c := range s.pendingConns {
		c.renamedSinceAttach = true
	}
	s.pendingMu.Unlock()
	for c := range s.clients {
		c.renamedSinceAttach = true
		if c.menu == menuSessions {
			for i, item := range c.sessionsList {
				if item.Name == req.OldName {
					c.sessionsList[i] = s.sessionInfo()
				}
			}
			s.refreshSessionsMenuAsync(c)
		}
	}
	s.needFull = true
	s.broadcast()
	return nil
}

func sameFile(path string, owned os.FileInfo) bool {
	info, err := os.Lstat(path)
	return err == nil && os.SameFile(info, owned)
}
