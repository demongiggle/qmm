package server

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// configWarning describes a config failure that must be shown to the user.
// BackupPath is empty when the broken file could not be preserved.
type configWarning struct {
	Reason     string
	BackupPath string
	ConfigPath string
}

func configFilePath() (string, error) {
	if path := os.Getenv("QMM_CONFIG"); path != "" {
		return filepath.Clean(path), nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		home, homeErr := os.UserHomeDir()
		if homeErr != nil {
			return "", fmt.Errorf("resolve config directory: %w", errors.Join(err, homeErr))
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "qmm", "config.toml"), nil
}

// writeConfig atomically replaces path with the complete config. Callers keep
// their in-memory settings when this fails, so a partial write can never make
// the live session disagree with itself.
func writeConfig(path string, st *settingsState) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".qmm-config-*.tmp")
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
	if err := encodeSettings(f, st); err != nil {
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

func recoverBrokenConfig(path, reason string) *configWarning {
	backupPath := fmt.Sprintf("%s.%s.bak", path, time.Now().Format("20060102-150405.000000000"))
	if err := os.Rename(path, backupPath); err != nil {
		return &configWarning{
			Reason:     fmt.Sprintf("%s; could not create backup: %v", reason, err),
			ConfigPath: path,
		}
	}
	defaults := defaultSettings()
	if err := writeConfig(path, &defaults); err != nil {
		return &configWarning{
			Reason:     fmt.Sprintf("%s; could not write default config: %v", reason, err),
			BackupPath: backupPath,
			ConfigPath: path,
		}
	}
	return &configWarning{
		Reason:     reason,
		BackupPath: backupPath,
		ConfigPath: path,
	}
}

// loadConfig creates a default file when absent. Invalid keys and values
// warn while valid settings load. Malformed files are backed up and replaced.
func loadConfig(path string) (settingsState, *configWarning) {
	defaults := defaultSettings()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return defaults, &configWarning{
			Reason:     fmt.Sprintf("could not create config directory: %v", err),
			ConfigPath: path,
		}
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := writeConfig(path, &defaults); err != nil {
			return defaults, &configWarning{
				Reason:     fmt.Sprintf("could not create default config: %v", err),
				ConfigPath: path,
			}
		}
		return defaults, nil
	} else if err != nil {
		return defaults, recoverBrokenConfig(path, fmt.Sprintf("could not read config: %v", err))
	}

	st, warnings, err := decodeSettings(path)
	if err != nil {
		return defaults, recoverBrokenConfig(path, err.Error())
	}
	if len(warnings) != 0 {
		return st, &configWarning{Reason: strings.Join(warnings, ". "), ConfigPath: path}
	}
	return st, nil
}

func logConfigWarning(logPath string, warning configWarning) {
	if logPath == "" {
		return
	}
	line := fmt.Sprintf("qmm: config warning: %s; config: %s", warning.Reason, warning.ConfigPath)
	if warning.BackupPath != "" {
		line += fmt.Sprintf("; backup: %s", warning.BackupPath)
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = fmt.Fprintln(f, line)
}

// initConfig resolves the config path and applies it before the first frame
// is composed. A failure never prevents the session from starting; it is
// queued as a warning for the first attached client.
func (s *Server) initConfig(logPath string) {
	files := s.files()
	s.configLogPath = logPath
	path, err := configFilePath()
	if err != nil {
		warning := configWarning{
			Reason:     fmt.Sprintf("could not resolve config path: %v", err),
			ConfigPath: "(unknown)",
		}
		files.logWarning(s.configLogPath, warning)
		s.pendingConfigWarning = &warning
		return
	}
	s.configPath = path
	st, warning := files.loadConfig(path)
	s.sess.settings = st
	s.sess.updatePanePalette()
	if warning != nil {
		files.logWarning(s.configLogPath, *warning)
		s.pendingConfigWarning = warning
	}
}

// persistSettings saves every settings value after a UI change. A failed save
// leaves the live value intact and surfaces a client-local warning.
func (s *Server) persistSettings(c *clientConn, changed settingID) {
	if s == nil || s.configPath == "" {
		return
	}
	s.configRevision++
	if s.configEdits == nil {
		s.configEdits = make(map[settingID]uint64)
	}
	s.configEdits[changed] = s.configRevision

	path, logPath, files := s.configPath, s.configLogPath, s.files()
	s.queuePersistence(func() persistenceWork {
		// Snapshot after the preceding result, including any reloaded settings.
		st := settingsState{values: maps.Clone(s.sess.opts().values)}
		return func() func() {
			err := files.writeConfig(path, &st)
			warning := configWarning{}
			if err != nil {
				warning = configWarning{
					Reason:     fmt.Sprintf("could not save config: %v", err),
					ConfigPath: path,
				}
				files.logWarning(logPath, warning)
			}
			return func() {
				if err != nil && s.clientAttached(c) {
					s.showConfigWarning(c, warning)
					s.broadcast()
				}
			}
		}
	})
}

// reloadConfig applies external edits to every attachment. Settings edited
// after the reload was requested take precedence over the corresponding values
// from disk. A successful reload closes the menu that requested it.
func (s *Server) reloadConfig(c *clientConn) {
	if s == nil || s.configPath == "" {
		return
	}
	path, logPath, files := s.configPath, s.configLogPath, s.files()
	revision, menu := s.configRevision, c.menuGeneration
	s.queuePersistence(func() persistenceWork {
		return func() func() {
			st, warning := files.loadConfig(path)
			if warning != nil {
				files.logWarning(logPath, *warning)
			}
			return func() {
				for id, edited := range s.configEdits {
					if edited > revision {
						st.values[id] = s.sess.settings.values[id]
					}
				}
				s.sess.settings = st
				s.sess.updatePanePalette()
				s.relayoutDropdown()
				s.needFull = true
				if s.clientAttached(c) {
					if warning != nil {
						s.showConfigWarning(c, *warning)
					} else if c.menu == menuSettings && c.menuGeneration == menu {
						s.closeSettings(c)
						return
					}
				}
				s.broadcast()
			}
		}
	})
}
