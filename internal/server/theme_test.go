package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/theme"
)

func themeSettingIndex(t *testing.T, id string) int {
	t.Helper()
	for i, candidate := range theme.IDs() {
		if candidate == id {
			return i
		}
	}
	t.Fatalf("theme %q not found", id)
	return 0
}

func setTheme(t *testing.T, st *settingsState, id string) {
	t.Helper()
	if !st.setByID(settingTheme, themeSettingIndex(t, id)) {
		t.Fatalf("setting theme %q failed", id)
	}
}

func TestDefaultChromeMatchesLegacyColors(t *testing.T) {
	c := defaultChrome()
	if c.themed {
		t.Fatal("default chrome marked as themed")
	}
	if c.background != colDefault || c.text != colDefault {
		t.Fatalf("default chrome bg/text = %d/%d, want terminal default", c.background, c.text)
	}
	if c.border != colBorder || c.activeBorder != 46 || c.activeFG != colBarActiveFG {
		t.Fatalf("default border chrome = %+v", c)
	}
	if c.statusBar != (statusBarStyle{bg: 236, fg: 248, accent: 46}) || c.modeStatus != (statusBarStyle{bg: 24, fg: 250, accent: 195}) {
		t.Fatalf("default bars = %+v / %+v", c.statusBar, c.modeStatus)
	}
	if c.help.backdrop != colHelpBackdrop || c.help.panelBG != colHelpPanelBG ||
		c.help.border != colHelpBorder || c.help.keyFG != colHelpKeyFG ||
		c.help.footerKey != colHelpFooterKey {
		t.Fatalf("default help chrome = %+v", c.help)
	}
	if c.paneNumber.activeBorder != colPaneNumberActiveBord || c.paneNumber.shadowBG != colPaneNumberShadowBG {
		t.Fatalf("default pane-number chrome = %+v", c.paneNumber)
	}
	if c.settingsFG != colSettingsSelectedFG || c.copyCursorBG != colCopyCursorBG {
		t.Fatalf("default overlay chrome = %+v", c)
	}
}

func TestThemeChromeDerivation(t *testing.T) {
	p, ok := theme.Lookup("dracula")
	if !ok {
		t.Fatal("dracula missing")
	}
	c := chromeForPalette(p)
	if !c.themed {
		t.Fatal("named theme not themed")
	}
	if got, want := c.background, protocolRGB(theme.Color(p.Background)); got != want {
		t.Fatalf("background = %#x, want %#x", got, want)
	}
	if got, want := c.text, protocolRGB(theme.Color(p.Text)); got != want {
		t.Fatalf("text = %#x, want %#x", got, want)
	}
	if got, want := c.activeBorder, protocolRGB(theme.Color(p.Accent)); got != want {
		t.Fatalf("active border = %#x, want %#x", got, want)
	}
	if c.statusBar.bg == c.modeStatus.bg {
		t.Fatal("session and copy bars share a theme surface")
	}
	if c.help.backdrop == c.help.panelBG {
		t.Fatal("help backdrop and panel share a theme surface")
	}
}

func TestThemeColorMapping(t *testing.T) {
	p, _ := theme.Lookup("dracula")
	c := chromeForPalette(p)
	if got, want := c.mapColor(protocol.ColorDefault, true), protocolRGB(theme.Color(p.Text)); got != want {
		t.Fatalf("default fg = %#x, want %#x", got, want)
	}
	if got, want := c.mapColor(protocol.ColorDefault, false), protocolRGB(theme.Color(p.Background)); got != want {
		t.Fatalf("default bg = %#x, want %#x", got, want)
	}
	if got, want := c.mapColor(1, true), protocolRGB(p.ANSI256[1]); got != want {
		t.Fatalf("ANSI 1 = %#x, want %#x", got, want)
	}
	if got, want := c.mapColor(196, false), protocolRGB(p.ANSI256[196]); got != want {
		t.Fatalf("ANSI 196 = %#x, want %#x", got, want)
	}
	rgb := protocol.RGBColor(18, 52, 86)
	if got := c.mapColor(rgb, true); got != rgb {
		t.Fatalf("truecolor changed: %#x", got)
	}
	terminal := defaultChrome()
	if got := terminal.mapColor(196, true); got != 196 {
		t.Fatalf("default palette mapped 196 to %#x", got)
	}
}

func TestComposeAppliesThemeToPaneAndChrome(t *testing.T) {
	s := newTestSession()
	setTheme(t, s.opts(), "dracula")
	p, _ := theme.Lookup("dracula")
	if _, err := s.panes[1].vt.Write([]byte("\x1b[38;5;196mR\x1b[38;2;18;52;86mT")); err != nil {
		t.Fatal(err)
	}
	f := (&clientView{}).compose(s, 80, 24, true)

	if got, want := cellAt(f, 0, 0).FG, protocolRGB(p.ANSI256[196]); got != want {
		t.Errorf("pane ANSI 196 FG = %#x, want %#x", got, want)
	}
	if got, want := cellAt(f, 1, 0).FG, protocol.RGBColor(18, 52, 86); got != want {
		t.Errorf("pane truecolor FG = %#x, want %#x", got, want)
	}
	if got, want := cellAt(f, 10, 0).BG, protocolRGB(theme.Color(p.Background)); got != want {
		t.Errorf("blank pane BG = %#x, want theme background %#x", got, want)
	}
	if got, want := cellAt(f, 10, 0).FG, protocolRGB(theme.Color(p.Text)); got != want {
		t.Errorf("blank pane FG = %#x, want theme text %#x", got, want)
	}
	if got, want := cellAt(f, 40, 5).FG, protocolRGB(theme.Color(p.Accent)); got != want {
		t.Errorf("active border FG = %#x, want accent %#x", got, want)
	}
	ch := chromeForPalette(p)
	if bar := cellAt(f, 60, 23); bar.FG != ch.statusBar.fg || bar.BG != ch.statusBar.bg {
		t.Errorf("status bar colors = %#x/%#x, want %#x/%#x", bar.FG, bar.BG, ch.statusBar.fg, ch.statusBar.bg)
	}
	if tab := cellAt(f, f.Tabs[0].Start, 23); tab.FG != ch.activeFG || tab.BG != ch.activeBorder {
		t.Errorf("active tab colors = %#x/%#x, want %#x/%#x", tab.FG, tab.BG, ch.activeFG, ch.activeBorder)
	}
}

func TestComposeKeepsVimDiffHighlightsReadable(t *testing.T) {
	for _, tc := range []struct {
		theme string
		sgr   string
	}{
		{"catppuccin-mocha", "\x1b[44mA\x1b[45mC\x1b[94;46mD\x1b[0;1;101mT"},
		{"catppuccin-latte", "\x1b[48;5;81mA\x1b[48;5;225mC\x1b[94;48;5;159mD\x1b[0;1;101mT"},
	} {
		t.Run(tc.theme, func(t *testing.T) {
			s := newTestSession()
			setTheme(t, s.opts(), tc.theme)
			input := tc.sgr + "\x1b[0;38;2;0;0;1;45mR\x1b[0;31;44;7mI"
			if _, err := s.panes[1].vt.Write([]byte(input)); err != nil {
				t.Fatal(err)
			}
			f := (&clientView{}).compose(s, 80, 24, true)
			backgrounds := make(map[int32]rune)
			for x, ch := range "ACDT" {
				cell := cellAt(f, x, 0)
				if cell.Ch != ch || contrastRatio(cell.FG, cell.BG) < 4.5 {
					t.Errorf("diff cell %c = %+v, want readable foreground and background", ch, cell)
				}
				if other, duplicate := backgrounds[cell.BG]; duplicate {
					t.Errorf("diff cells %c and %c share background %#x", other, ch, cell.BG)
				}
				backgrounds[cell.BG] = ch
			}
			if got, want := cellAt(f, 4, 0).FG, protocol.RGBColor(0, 0, 1); got != want {
				t.Errorf("near-black RGB foreground = %#x, want %#x", got, want)
			}
			p := s.opts().themePalette()
			cell := cellAt(f, 5, 0)
			if cell.BG != protocolRGB(p.ANSI256[4]) || cell.Style&protocol.StyleReverse == 0 {
				t.Errorf("reverse video = %+v, want original background and reverse flag", cell)
			}
		})
	}
}

func TestThemeAppliesToOverlaysAndCopyMode(t *testing.T) {
	s, c := newHelpServer(80, 24)
	setTheme(t, s.sess.opts(), "dracula")
	p, _ := theme.Lookup("dracula")
	ch := chromeForPalette(p)

	helpWidth, helpHeight := helpMenuDimensions()
	help := (&clientView{menuView: menuView{menu: menuHelp}}).compose(s.sess, 80, 24, true)
	x0, y0, _, _ := helpBox(80, 24, helpWidth, helpHeight)
	if got, want := cellAt(help, x0, y0).FG, ch.help.border; got != want {
		t.Errorf("help border FG = %#x, want %#x", got, want)
	}
	if got, want := cellAt(help, x0+2, y0+1).BG, ch.help.panelBG; got != want {
		t.Errorf("help panel BG = %#x, want %#x", got, want)
	}

	confirm := (&clientView{confirmOpen: true}).compose(s.sess, 80, 24, true)
	x0, y0, _, _ = confirmBox(80, 24, 3)
	if got, want := cellAt(confirm, x0+1, y0).BG, ch.help.panelBG; got != want {
		t.Errorf("confirm panel BG = %#x, want %#x", got, want)
	}

	numbers := (&clientView{displayPanesOpen: true}).compose(s.sess, 80, 24, true)
	found := false
	for _, cell := range numbers.Cells {
		if cell.Ch == '█' && (cell.BG == ch.paneNumber.activeBG || cell.BG == ch.paneNumber.panelBG) {
			found = true
			break
		}
	}
	if !found {
		t.Error("pane number overlay did not use the theme palette")
	}

	// Copy mode's cursor and selection highlights come from the theme too.
	st := &copyModeState{open: true, paneID: 1, lines: []copyLine{lineOf("hello")}, rect: s.paneRects()[1]}
	st.cursor.line = 0
	st.top = 0
	c.setCopyMode(st)
	s.broadcast()
	cur := cellAt(*c.frame, st.rect.X, st.rect.Y)
	if cur.BG != ch.copyCursorBG || cur.FG != ch.copyCursorFG {
		t.Errorf("copy cursor = %#x/%#x, want %#x/%#x", cur.FG, cur.BG, ch.copyCursorFG, ch.copyCursorBG)
	}
	if bar := cellAt(*c.frame, 1, 23); bar.FG != ch.modeStatus.accent || bar.BG != ch.modeStatus.bg {
		t.Errorf("copy status colors = %#x/%#x, want %#x/%#x", bar.FG, bar.BG, ch.modeStatus.accent, ch.modeStatus.bg)
	}
}

func TestModeStatusBarUsesSelectedTheme(t *testing.T) {
	const cols, rows = 80, 24
	for _, themeID := range []string{"default", "dracula", "solarized-light"} {
		t.Run(themeID, func(t *testing.T) {
			s, c := newMovePaneTestServer(cols, rows)
			setTheme(t, s.sess.opts(), themeID)
			ch := s.sess.opts().chrome()
			checkBar := func(t *testing.T, want statusBarStyle) {
				t.Helper()
				if cell := cellAt(*c.frame, cols-1, rows-1); cell.FG != want.fg || cell.BG != want.bg {
					t.Fatalf("right edge of status bar = %#x/%#x, want %#x/%#x", cell.FG, cell.BG, want.fg, want.bg)
				}
				if cell := cellAt(*c.frame, 0, rows-1); cell.BG != want.bg {
					t.Fatalf("left edge of status bar = %#x, want %#x", cell.BG, want.bg)
				}
			}

			s.broadcast()
			checkBar(t, ch.statusBar)
			for _, mode := range []struct {
				name, key string
			}{
				{"copy", "["},
				{"move pane", "m"},
				{"pane numbers", "q"},
			} {
				t.Run(mode.name, func(t *testing.T) {
					fireBinding(s, c, mode.key)
					checkBar(t, ch.modeStatus)
					s.handleInput(c, []byte{0x1b})
					checkBar(t, ch.statusBar)
				})
			}
		})
	}
}

func TestEveryThemeChromeIsDistinctAndReadable(t *testing.T) {
	for _, p := range theme.All()[1:] {
		c := chromeForPalette(p)
		if c.statusBar.bg == c.modeStatus.bg {
			t.Errorf("%s normal and mode bars share BG %#x", p.ID, c.statusBar.bg)
		}
		if c.help.backdrop == c.help.panelBG {
			t.Errorf("%s help backdrop/panel share BG %#x", p.ID, c.help.panelBG)
		}
		if contrastRatio(c.statusBar.fg, c.statusBar.bg) < 3.0 {
			t.Errorf("%s status bar contrast too low", p.ID)
		}
		if contrastRatio(c.modeStatus.fg, c.modeStatus.bg) < 3.0 || contrastRatio(c.modeStatus.accent, c.modeStatus.bg) < 3.0 {
			t.Errorf("%s mode bar contrast too low", p.ID)
		}
		if contrastRatio(c.help.fg, c.help.panelBG) < 3.0 {
			t.Errorf("%s help text contrast too low", p.ID)
		}
		if contrastRatio(c.help.footerKey, c.help.panelBG) < 3.0 {
			t.Errorf("%s help footer key contrast too low", p.ID)
		}
		if c.help.footerKey == c.help.muted {
			t.Errorf("%s help footer key matches muted %#x", p.ID, c.help.muted)
		}
	}
}

func TestThemeConfigRoundTripAndValidation(t *testing.T) {
	t.Run("round trip", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.toml")
		st := defaultSettings()
		setTheme(t, &st, "dracula")
		if err := writeConfig(path, &st); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `theme = "dracula"`) {
			t.Fatalf("saved config missing theme:\n%s", raw)
		}
		loaded, warning := loadConfig(path)
		if warning != nil {
			t.Fatalf("load warning: %+v", *warning)
		}
		if got := loaded.themePalette().ID; got != "dracula" {
			t.Fatalf("loaded theme = %q, want dracula", got)
		}
	})

	t.Run("invalid theme falls back and preserves other settings", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.toml")
		body := "[appearance]\ntheme = \"not-a-theme\"\ncursor_blink = \"on\"\n"
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		st, warning := loadConfig(path)
		if warning == nil || warning.BackupPath != "" || !strings.Contains(warning.Reason, "appearance.theme") {
			t.Fatalf("invalid theme warning = %+v", warning)
		}
		if got := st.themePalette().ID; got != "default" {
			t.Fatalf("fallback theme = %q, want default", got)
		}
		if !st.cursorBlink() {
			t.Fatal("invalid theme reset the valid cursor blink setting")
		}
		if raw, err := os.ReadFile(path); err != nil || string(raw) != body {
			t.Fatalf("reading invalid theme rewrote the config: %q, %v", raw, err)
		}
	})
}

func TestSettingsCycleThemeLiveAndPersist(t *testing.T) {
	s, c := newHelpServer(80, 24)
	dir := t.TempDir()
	s.configPath = filepath.Join(dir, "config.toml")
	s.configLogPath = filepath.Join(dir, "server.log")
	fireBinding(s, c, "s")
	if c.settingsCursor != settingCursorIndex(t, settingTheme) {
		t.Fatalf("settings opened at cursor %d, want Theme", c.settingsCursor)
	}
	s.handleInput(c, []byte("\x1b[C"))
	if c.configWarningOpen {
		t.Fatalf("theme save warned: %+v", c.configWarning)
	}
	if got := s.sess.opts().themePalette().ID; got != "catppuccin-mocha" {
		t.Fatalf("selected theme = %q", got)
	}
	if !strings.Contains(frameText(*c.frame), "Catppuccin Mocha · Dark") {
		t.Fatalf("settings frame missing theme label:\n%s", frameText(*c.frame))
	}
	p := s.sess.opts().themePalette()
	want := chromeForPalette(p).statusBar
	if got := cellAt(*c.frame, 0, 23).BG; got != want.bg {
		t.Fatalf("status bar BG = %#x, want theme %#x", got, want.bg)
	}
	var fc map[string]map[string]string
	if _, err := toml.DecodeFile(s.configPath, &fc); err != nil {
		t.Fatalf("decode saved config: %v", err)
	}
	if fc["appearance"]["theme"] != "catppuccin-mocha" {
		t.Fatalf("saved theme = %q", fc["appearance"]["theme"])
	}
}
