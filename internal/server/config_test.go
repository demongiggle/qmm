package server

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/theme"
)

func TestConfigFilePathOverrideAndXDG(t *testing.T) {
	dir := t.TempDir()
	custom := filepath.Join(dir, "custom.toml")
	t.Setenv("QMM_CONFIG", custom)
	got, err := configFilePath()
	if err != nil || got != custom {
		t.Fatalf("QMM_CONFIG path = %q, %v; want %q", got, err, custom)
	}

	t.Setenv("QMM_CONFIG", "")
	t.Setenv("XDG_CONFIG_HOME", dir)
	got, err = configFilePath()
	want := filepath.Join(dir, "qmm", "config.toml")
	if err != nil || got != want {
		t.Fatalf("XDG config path = %q, %v; want %q", got, err, want)
	}
}

func TestLoadConfigCreatesDefaultsAndRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	st, warning := loadConfig(path)
	if warning != nil {
		t.Fatalf("missing config produced warning: %+v", *warning)
	}
	if got := copyKeySequence(&st); got != "\x19" {
		t.Fatalf("default copy key = %q, want the Ctrl-Y sequence", got)
	}
	if st.cursorShape() != protocol.CursorShapeBlock || st.cursorBlink() {
		t.Fatal("missing config did not use a steady block")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read default config: %v", err)
	}
	for _, key := range []string{
		"theme", "status_bar_clock", "cursor_shape", "cursor_blink",
		"pane_number_timeout", "double_click_zoom", "keyboard_resize_step",
		"automatic_window_names", "confirm_shutdown", "copy_key",
	} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("default config missing key %q:\n%s", key, raw)
		}
	}

	st.setByID(settingCursorShape, 2)
	st.setByID(settingCursorBlink, 0)
	st.setByID(settingCopyKey, 1) // Ctrl-Shift-X
	if err := writeConfig(path, &st); err != nil {
		t.Fatalf("write config: %v", err)
	}
	loaded, warning := loadConfig(path)
	if warning != nil {
		t.Fatalf("valid config produced warning: %+v", *warning)
	}
	if got := copyKeySequence(&loaded); got != "\x1b[27;6;120~" {
		t.Fatalf("loaded copy key = %q, want Ctrl-Shift-X sequence", got)
	}
	if loaded.cursorShape() != protocol.CursorShapeBar || !loaded.cursorBlink() {
		t.Fatalf("loaded cursor = shape:%d blink:%v, want blinking bar", loaded.cursorShape(), loaded.cursorBlink())
	}
}

// The fixture is a config written in the supported format. Keep its wire names
// independent of the catalog so changing both reader and writer cannot mask a rename.
func TestSettingsConfigFixture(t *testing.T) {
	fixture := filepath.Join("testdata", "settings.toml")
	want := map[settingID]string{
		settingTheme: "dracula", settingStatusClock: "Off", settingCursorShape: "Bar", settingCursorBlink: "On",
		settingPaneNumberTime: "5s", settingDoubleClickZoom: "Off", settingResizeStep: "4 cells",
		settingAutoNameWindows: "Off", settingConfirmShutdown: "Off",
		settingCopyKey: "Ctrl-Insert",
	}
	// loadConfig can recover a broken file in place, so load a temporary copy.
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "settings.toml")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	loadAndCheck := func() settingsState {
		t.Helper()
		st, warning := loadConfig(path)
		if warning != nil {
			t.Fatalf("load config: %+v", warning)
		}
		for _, section := range settingsSections {
			for _, def := range section.Options {
				value, ok := want[def.ID]
				if !ok || len(def.Values) > 1 && value == def.Values[def.Default] {
					t.Fatalf("provide a non-default fixture value for %s", def.ID)
				}
				if got := st.text(def); got != value {
					t.Errorf("%s = %q, want %q", def.ID, got, value)
				}
			}
		}
		return st
	}
	st := loadAndCheck()
	if err := writeConfig(path, &st); err != nil {
		t.Fatal(err)
	}
	loadAndCheck()
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(saved, raw) {
		t.Errorf("saved config differs from the established format:\n%s", saved)
	}
}

func TestConfigIgnoresAndDropsLegacyColorOverrides(t *testing.T) {
	for _, themeID := range []string{"default", "dracula"} {
		t.Run(themeID, func(t *testing.T) {
			themeLine := ""
			if themeID == "dracula" {
				themeLine = "theme = \"dracula\"\n"
			}
			body := "[appearance]\n" + themeLine + `status_bar_color = "Navy"
active_pane_border = "Pink"
cursor_shape = "Bar"

[copy]
status_line_color = "Olive"
copy_key = "Ctrl-Insert"
`
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			st, warning := loadConfig(path)
			if warning != nil {
				t.Fatalf("load config: %+v", warning)
			}
			palette, _ := theme.Lookup(themeID)
			got, want := st.chrome(), chromeForPalette(palette)
			if got.statusBar != want.statusBar || got.activeBorder != want.activeBorder || got.modeStatus != want.modeStatus {
				t.Errorf("loaded theme colors = %+v / %d / %+v, want %+v / %d / %+v",
					got.statusBar, got.activeBorder, got.modeStatus, want.statusBar, want.activeBorder, want.modeStatus)
			}
			if err := writeConfig(path, &st); err != nil {
				t.Fatal(err)
			}
			var saved map[string]map[string]string
			if _, err := toml.DecodeFile(path, &saved); err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"status_bar_color", "active_pane_border"} {
				if _, ok := saved["appearance"][key]; ok {
					t.Errorf("saved config still contains %s", key)
				}
			}
			if _, ok := saved["copy"]["status_line_color"]; ok {
				t.Error("saved config still contains status_line_color")
			}
			if saved["appearance"]["theme"] != themeID || saved["appearance"]["cursor_shape"] != "Bar" ||
				saved["copy"]["copy_key"] != "Ctrl-Insert" {
				t.Errorf("saved config lost supported settings: %+v", saved)
			}
		})
	}
}

func TestLoadConfigIgnoresUnknownAndMissingKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	body := "[Appearance]\nunknown_key = [1, 2]\nCURSOR_SHAPE = \"Bar\"\ncursor_blink = \"\"\n[future.options]\nflags = [true]\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write partial config: %v", err)
	}
	st, warning := loadConfig(path)
	if warning != nil {
		t.Fatalf("partial config produced warning: %+v", *warning)
	}
	if st.cursorShape() != protocol.CursorShapeBar {
		t.Fatalf("cursor shape = %d, want bar", st.cursorShape())
	}
	if st.cursorBlink() || !st.showClock() {
		t.Fatal("missing keys should keep their defaults")
	}
}

func TestLoadConfigRecoversBrokenFiles(t *testing.T) {
	cases := map[string]string{
		"wrong section type": "appearance = 1\n",
		"wrong option type":  "[appearance]\ncursor_blink = true\n",
		"parse error":        "[appearance\ncursor_shape = \"Block\"\n",
		"invalid value":      "[appearance]\ncursor_shape = \"Triangle\"\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatalf("write broken config: %v", err)
			}
			st, warning := loadConfig(path)
			if warning == nil {
				t.Fatal("broken config did not produce a warning")
			}
			if warning.BackupPath == "" || warning.ConfigPath != path {
				t.Fatalf("warning paths = backup:%q config:%q", warning.BackupPath, warning.ConfigPath)
			}
			backup, err := os.ReadFile(warning.BackupPath)
			if err != nil || string(backup) != body {
				t.Fatalf("backup = %q, %v; want original broken file", backup, err)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read recovered config: %v", err)
			}
			var fc map[string]map[string]string
			if _, err := toml.Decode(string(raw), &fc); err != nil {
				t.Fatalf("recovered config is not valid TOML: %v", err)
			}
			if fc["appearance"]["cursor_shape"] != "Block" || fc["appearance"]["cursor_blink"] != "Off" {
				t.Fatalf("recovered defaults = shape:%q blink:%q", fc["appearance"]["cursor_shape"], fc["appearance"]["cursor_blink"])
			}
			if st.cursorShape() != protocol.CursorShapeBlock || st.cursorBlink() {
				t.Fatal("broken config did not fall back to a steady block")
			}
		})
	}
}

func TestSettingsAdjustAutoSavesAllValues(t *testing.T) {
	s, c := newHelpServer(80, 24)
	dir := t.TempDir()
	s.configPath = filepath.Join(dir, "config.toml")
	s.configLogPath = filepath.Join(dir, "server.log")
	fireBinding(s, c, "s")
	c.settingsCursor = settingCursorIndex(t, settingCursorShape)
	s.handleInput(c, []byte("\x1b[C"))
	if c.configWarningOpen {
		t.Fatalf("auto-save unexpectedly warned: %+v", c.configWarning)
	}
	var fc map[string]map[string]string
	if _, err := toml.DecodeFile(s.configPath, &fc); err != nil {
		t.Fatalf("decode saved config: %v", err)
	}
	if fc["appearance"]["cursor_shape"] != "Underline" {
		t.Fatalf("saved cursor shape = %q, want Underline", fc["appearance"]["cursor_shape"])
	}
	for _, section := range settingsSections {
		for _, def := range section.Options {
			if fc[section.TOMLTable][def.TOMLKey] == "" {
				t.Errorf("saved config missing value for %s", def.ID)
			}
		}
	}
}

func TestSettingsEditPreservesUnrelatedLegacyValues(t *testing.T) {
	s, c := newHelpServer(80, 24)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	legacy, err := os.ReadFile(filepath.Join("testdata", "settings.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QMM_CONFIG", path)
	s.initConfig(filepath.Join(dir, "server.log"))
	sendBehaviorInput(s, c, "\x01s")
	c.settingsCursor = settingCursorIndex(t, settingCursorShape)
	sendBehaviorInput(s, c, "\x1b[C")

	got, warning := loadConfig(path)
	if warning != nil {
		t.Fatalf("edited config could not be reloaded: %+v", warning)
	}
	if got.cursorShape() != protocol.CursorShapeBlock {
		t.Errorf("cursor shape = %d, want block after stepping right from bar", got.cursorShape())
	}
	if got.resizeStepCells() != 4 || got.showClock() || copyKeySequence(&got) != "\x1b[2;5~" {
		t.Errorf("editing cursor shape changed resize step, clock, or copy key")
	}
}

func TestReloadKeysApplyExternalConfigAndCloseSettings(t *testing.T) {
	for _, key := range []string{"r", "\x12"} {
		t.Run(keyName(key), func(t *testing.T) {
			s, c := newHelpServer(80, 24)
			dir := t.TempDir()
			s.configPath = filepath.Join(dir, "config.toml")
			s.configLogPath = filepath.Join(dir, "server.log")
			st := defaultSettings()
			if err := writeConfig(s.configPath, &st); err != nil {
				t.Fatalf("seed config: %v", err)
			}
			fireBinding(s, c, "s")
			body := "[appearance]\ncursor_shape = \"Bar\"\ncursor_blink = \"On\"\n"
			if err := os.WriteFile(s.configPath, []byte(body), 0o600); err != nil {
				t.Fatalf("edit config: %v", err)
			}
			s.handleInput(c, []byte(key))
			if c.menu == menuSettings {
				t.Error("successful reload did not close the settings page")
			}
			if c.configWarningOpen {
				t.Fatalf("successful reload produced warning: %+v", c.configWarning)
			}
			if got := s.sess.opts().cursorShape(); got != protocol.CursorShapeBar {
				t.Errorf("reloaded cursor shape = %d, want bar", got)
			}
			if !s.sess.opts().cursorBlink() {
				t.Error("reloaded cursor blink = false, want true")
			}
		})
	}
}

func TestBrokenReloadRecoversAndWarnsTriggeringClient(t *testing.T) {
	s, c := newHelpServer(80, 24)
	dir := t.TempDir()
	s.configPath = filepath.Join(dir, "config.toml")
	s.configLogPath = filepath.Join(dir, "server.log")
	st := defaultSettings()
	if err := writeConfig(s.configPath, &st); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	fireBinding(s, c, "s")
	if err := os.WriteFile(s.configPath, []byte("not valid toml = ["), 0o600); err != nil {
		t.Fatalf("break config: %v", err)
	}
	s.handleInput(c, []byte("r"))
	if !c.configWarningOpen {
		t.Fatal("broken reload did not show the warning modal")
	}
	if c.menu != menuSettings {
		t.Error("failed reload closed the settings page")
	}
	if c.configWarning.BackupPath == "" {
		t.Fatalf("warning lacks backup path: %+v", c.configWarning)
	}
	if _, err := os.Stat(c.configWarning.BackupPath); err != nil {
		t.Fatalf("backup file missing: %v", err)
	}
	log, err := os.ReadFile(s.configLogPath)
	if err != nil || !strings.Contains(string(log), "config warning") {
		t.Fatalf("server log = %q, %v; want config warning", log, err)
	}
}

func TestSaveFailureKeepsValueAndWarnsOnlyTriggeringClient(t *testing.T) {
	s, c := newHelpServer(80, 24)
	c2 := newHelpClient()
	s.clients[c2] = struct{}{}
	dir := t.TempDir()
	blocker := filepath.Join(dir, "not-a-directory")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("create blocker: %v", err)
	}
	s.configPath = filepath.Join(blocker, "config.toml")
	s.configLogPath = filepath.Join(dir, "server.log")
	fireBinding(s, c, "s")
	c.settingsCursor = settingCursorIndex(t, settingCursorShape)
	s.handleInput(c, []byte("\x1b[C"))
	if !c.configWarningOpen {
		t.Fatal("save failure did not show a warning modal")
	}
	if c2.configWarningOpen {
		t.Error("save failure warned a different client")
	}
	if got := s.sess.opts().cursorShape(); got != protocol.CursorShapeUnderline {
		t.Errorf("in-memory cursor shape = %d, want underline", got)
	}
	log, err := os.ReadFile(s.configLogPath)
	if err != nil || !strings.Contains(string(log), "could not save config") {
		t.Fatalf("server log = %q, %v; want save failure", log, err)
	}
}

func keyName(key string) string {
	if key == "\x12" {
		return "ctrl-r"
	}
	return key
}
