package server

import (
	"math"

	"github.com/demongiggle/qmm/internal/protocol"
	"github.com/demongiggle/qmm/internal/theme"
	"github.com/demongiggle/qmm/internal/vt10x"
)

// helpColors is the palette shared by the help, settings, sessions, warning,
// and shutdown dialogs.
type helpColors struct {
	backdrop, panelBG, border, title, header int32
	keyFG, keyBG, fg, muted, footerKey       int32
}

// paneNumberColors is the palette used by the prefix+q pane-number overlay.
type paneNumberColors struct {
	panelBG, panelDimBG    int32
	border, borderDim      int32
	glyph, glyphDim        int32
	activeBG, activeBorder int32
	activeFG               int32
	shadowBG               int32
}

// statusBarStyle colors a status line and its label.
type statusBarStyle struct {
	bg     int32
	fg     int32
	accent int32
}

// chrome holds every color used outside pane output. The default chrome
// reproduces qmm's original constants; a named theme derives the same fields
// from its qcode palette.
type chrome struct {
	themed     bool
	background int32
	text       int32
	ansi       [256]int32

	border       int32
	activeBorder int32
	activeFG     int32
	tooSmall     int32

	statusBar  statusBarStyle
	modeStatus statusBarStyle

	help         helpColors
	paneNumber   paneNumberColors
	settingsFG   int32
	settingsBG   int32
	copySelFG    int32
	copySelBG    int32
	copyCursorFG int32
	copyCursorBG int32
}

func defaultChrome() chrome {
	return chrome{
		background:   colDefault,
		text:         colDefault,
		border:       colBorder,
		activeBorder: colActiveBorder,
		activeFG:     colBarActiveFG,
		tooSmall:     colTooSmall,
		statusBar:    statusBarStyle{bg: colBarBG, fg: colBarFG, accent: colActiveBorder},
		modeStatus:   statusBarStyle{bg: 24, fg: 250, accent: 195},
		help: helpColors{
			backdrop:  colHelpBackdrop,
			panelBG:   colHelpPanelBG,
			border:    colHelpBorder,
			title:     colHelpTitle,
			header:    colHelpHeader,
			keyFG:     colHelpKeyFG,
			keyBG:     colHelpKeyBG,
			fg:        colHelpFG,
			muted:     colHelpMuted,
			footerKey: colHelpFooterKey,
		},
		paneNumber: paneNumberColors{
			panelBG:      colPaneNumberPanelBG,
			panelDimBG:   colPaneNumberPanelDimBG,
			border:       colPaneNumberBorder,
			borderDim:    colPaneNumberBorderDim,
			glyph:        colPaneNumberGlyph,
			glyphDim:     colPaneNumberGlyphDim,
			activeBG:     colPaneNumberActiveBG,
			activeBorder: colPaneNumberActiveBord,
			activeFG:     colPaneNumberActiveFG,
			shadowBG:     colPaneNumberShadowBG,
		},
		settingsFG:   colSettingsSelectedFG,
		settingsBG:   colSettingsSelectedBG,
		copySelFG:    colCopySelectionFG,
		copySelBG:    colCopySelectionBG,
		copyCursorFG: colCopyCursorFG,
		copyCursorBG: colCopyCursorBG,
	}
}

func chromeForPalette(p theme.Palette) chrome {
	if p.ID == "" || p.ID == "default" {
		return defaultChrome()
	}
	bg := theme.Color(p.Background)
	text := theme.Color(p.Text)
	accent := theme.Color(p.Accent)
	status := theme.Color(p.Status)
	success := theme.Color(p.Success)
	warning := theme.Color(p.Warning)
	errColor := theme.Color(p.Error)
	muted := theme.Mix(text, bg, 0.35)
	panel := theme.Mix(bg, text, 0.08)
	backdrop := theme.Mix(bg, text, 0.18)
	border := theme.Mix(bg, text, 0.45)
	statusBG := theme.Mix(bg, text, 0.10)
	modeBG := theme.Mix(bg, status, 0.40)
	if contrastRatio(text, modeBG) < 3.0 {
		modeBG = theme.Mix(bg, status, 0.22)
	}
	activeFG := readable(bg, accent, text)

	help := helpColors{
		backdrop:  backdrop,
		panelBG:   panel,
		border:    readable(status, panel, text),
		title:     readable(success, panel, text),
		header:    readable(status, panel, text),
		keyFG:     readable(warning, theme.Mix(panel, text, 0.12), text),
		keyBG:     theme.Mix(panel, text, 0.12),
		fg:        readable(text, panel, text),
		muted:     readable(muted, panel, text),
		footerKey: readable(theme.Mix(text, warning, 0.35), panel, text),
	}
	selectionBG := theme.Mix(bg, status, 0.25)
	settingsBG := theme.Mix(panel, text, 0.20)

	return chrome{
		themed:       true,
		background:   protocolRGB(bg),
		text:         protocolRGB(text),
		ansi:         p.ANSI256,
		border:       protocolRGB(border),
		activeBorder: protocolRGB(accent),
		activeFG:     protocolRGB(activeFG),
		tooSmall:     protocolRGB(readable(errColor, bg, text)),
		statusBar: statusBarStyle{
			bg:     protocolRGB(statusBG),
			fg:     protocolRGB(readable(muted, statusBG, text)),
			accent: protocolRGB(readable(accent, statusBG, text)),
		},
		modeStatus: statusBarStyle{
			bg:     protocolRGB(modeBG),
			fg:     protocolRGB(text),
			accent: protocolRGB(readable(success, modeBG, text)),
		},
		help: helpColors{
			backdrop:  protocolRGB(backdrop),
			panelBG:   protocolRGB(panel),
			border:    protocolRGB(help.border),
			title:     protocolRGB(help.title),
			header:    protocolRGB(help.header),
			keyFG:     protocolRGB(help.keyFG),
			keyBG:     protocolRGB(help.keyBG),
			fg:        protocolRGB(help.fg),
			muted:     protocolRGB(help.muted),
			footerKey: protocolRGB(help.footerKey),
		},
		paneNumber: paneNumberColors{
			panelBG:      protocolRGB(panel),
			panelDimBG:   protocolRGB(backdrop),
			border:       protocolRGB(help.border),
			borderDim:    protocolRGB(help.muted),
			glyph:        protocolRGB(help.header),
			glyphDim:     protocolRGB(help.muted),
			activeBG:     protocolRGB(panel),
			activeBorder: protocolRGB(readable(accent, panel, text)),
			activeFG:     protocolRGB(readable(accent, panel, text)),
			shadowBG:     protocolRGB(theme.Mix(bg, 0x000000, 0.45)),
		},
		settingsFG:   protocolRGB(readable(text, settingsBG, text)),
		settingsBG:   protocolRGB(settingsBG),
		copySelFG:    protocolRGB(readable(text, selectionBG, text)),
		copySelBG:    protocolRGB(selectionBG),
		copyCursorFG: protocolRGB(readable(bg, accent, text)),
		copyCursorBG: protocolRGB(accent),
	}
}

// protocolRGB converts packed 0xRRGGBB to the protocol's truecolor encoding.
func protocolRGB(c int32) int32 {
	return protocol.RGBColor((c>>16)&0xff, (c>>8)&0xff, c&0xff)
}

// mapColor maps a pane cell color into the active theme. Palette indexes are
// replaced by the theme's materialized 256-color table; default colors become
// the theme's text/background; truecolor RGB cells are left alone.
func (c *chrome) mapColor(col int32, fg bool) int32 {
	if !c.themed {
		return col
	}
	if col == protocol.ColorDefault {
		if fg {
			return c.text
		}
		return c.background
	}
	if col >= 0 && col <= 255 {
		return protocolRGB(c.ansi[col])
	}
	return col
}

func (s *session) updatePanePalette() {
	p := s.opts().themePalette()
	if p.ID == "default" {
		s.panePalette.Store(nil)
		return
	}
	s.panePalette.Store(&p)
}

// The PTY read loop may answer color queries while the server changes themes.
// The terminal-default theme gets its colors from the attached host.
func (s *session) panePaletteColor(color vt10x.Color) (int32, bool) {
	p := s.panePalette.Load()
	if p == nil {
		return 0, false
	}
	switch color {
	case vt10x.DefaultFG:
		return theme.Color(p.Text), true
	case vt10x.DefaultBG:
		return theme.Color(p.Background), true
	default:
		if color < 256 {
			return p.ANSI256[color], true
		}
		return 0, false
	}
}

// Keep text legible when theme remapping puts it on a similarly colored
// indexed background. An explicit RGB color bypasses palette remapping.
func (c *chrome) mapPaneColors(fg, bg int32) (int32, int32) {
	if c == nil || !c.themed {
		return fg, bg
	}
	mappedFG, mappedBG := c.mapColor(fg, true), c.mapColor(bg, false)
	const minContrast = 4.5
	if bg < 0 || bg > 255 || fg > 255 || fg == bg ||
		contrastRatio(mappedFG, mappedBG) >= minContrast {
		return mappedFG, mappedBG
	}

	textContrast := contrastRatio(c.text, mappedBG)
	backgroundContrast := contrastRatio(c.background, mappedBG)
	if textContrast >= minContrast && textContrast >= backgroundContrast {
		return c.text, mappedBG
	}
	if backgroundContrast >= minContrast {
		return c.background, mappedBG
	}
	if contrastRatio(0, mappedBG) >= minContrast {
		return protocolRGB(0), mappedBG
	}
	return protocolRGB(0xffffff), mappedBG
}

// readable returns preferred when it has enough contrast against bg; otherwise
// it falls back to fallback.
func readable(preferred, bg, fallback int32) int32 {
	if contrastRatio(preferred, bg) >= 3.0 {
		return preferred
	}
	return fallback
}

func contrastRatio(a, b int32) float64 {
	la := relativeLuminance(a)
	lb := relativeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func relativeLuminance(c int32) float64 {
	r := channelLuminance[(c>>16)&0xff]
	g := channelLuminance[(c>>8)&0xff]
	b := channelLuminance[c&0xff]
	return 0.2126*r + 0.7152*g + 0.0722*b
}

var channelLuminance = func() [256]float64 {
	var luminance [256]float64
	for i := range luminance {
		v := float64(i) / 255
		if v <= 0.04045 {
			luminance[i] = v / 12.92
		} else {
			luminance[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
	return luminance
}()
