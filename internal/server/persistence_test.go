package server

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestQueuedLayoutWritesUseLatestCommittedList(t *testing.T) {
	s, _ := newHelpServer(80, 24)
	s.layoutsPath = filepath.Join(t.TempDir(), "layouts.toml")
	s.persistence = newPersistenceQueue()
	defer s.persistence.drain()
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	files := defaultPersistenceFiles()
	writes := 0
	files.writeLayouts = func(path string, list []savedLayout) error {
		writes++
		if writes == 1 {
			close(started)
			<-release
		}
		return writeLayouts(path, list)
	}
	s.cfg.persistenceFiles = &files

	var results []error
	complete := func(_ savedLayout, _ bool, err error) { results = append(results, err) }
	s.saveCurrentLayout("first", false, complete)
	waitConnectionEvent(t, started)
	s.saveCurrentLayout("second", false, complete)
	s.saveCurrentLayout("first", false, complete)
	unblock()

	for range 3 {
		s.persistence.complete(waitConnectionEvent(t, s.persistence.results))
	}
	if results[0] != nil || results[1] != nil || !errors.Is(results[2], errLayoutExists) {
		t.Fatalf("layout save results = %v, want two saves and an overwrite conflict", results)
	}
	check, warning, _ := loadLayouts(s.layoutsPath)
	if warning != nil || len(check) != 2 || check[0].Name != "first" || check[1].Name != "second" {
		t.Fatalf("saved layouts = %+v, warning = %v; want both names", check, warning)
	}
}

func TestConfigReloadKeepsNewerEditWhenSaving(t *testing.T) {
	s, owner := newHelpServer(80, 24)
	peer := newHelpClient()
	s.clients[peer] = struct{}{}
	s.configPath = filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(s.configPath, []byte("[layout]\nkeyboard_resize_step = \"4 cells\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.persistence = newPersistenceQueue()
	defer s.persistence.drain()
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	files := defaultPersistenceFiles()
	files.loadConfig = func(path string) (settingsState, *configWarning) {
		close(started)
		<-release
		return loadConfig(path)
	}
	s.cfg.persistenceFiles = &files

	s.openSettings(owner)
	s.reloadConfig(owner)
	waitConnectionEvent(t, started)
	s.openSettings(peer)
	peer.settingsCursor = settingCursorIndex(t, settingCursorBlink)
	s.settingsAdjust(peer, 1)
	unblock()

	for range 2 {
		s.persistence.complete(waitConnectionEvent(t, s.persistence.results))
	}
	got, warning := loadConfig(s.configPath)
	if warning != nil || got.resizeStepCells() != 4 || !got.cursorBlink() {
		t.Fatalf("saved config resize step = %d, blink = %t, warning = %v", got.resizeStepCells(), got.cursorBlink(), warning)
	}
	if owner.menu != menuNone || peer.menu != menuSettings {
		t.Fatal("reload closed the wrong attachment's settings")
	}
}
