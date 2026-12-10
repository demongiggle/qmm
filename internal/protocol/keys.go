package protocol

// CapKeyEvent advertises support for structured KeyEvent messages instead of
// pre-encoded terminal byte sequences in Input.
const CapKeyEvent Capabilities = 1 << 0

// CapPaste advertises support for Paste messages carrying bracketed paste
// payloads from the client.
const CapPaste Capabilities = 1 << 1

// KeyMod is a bitmask of keyboard modifiers attached to a KeyEvent.
type KeyMod uint8

const (
	ModShift KeyMod = 1 << iota
	ModAlt
	ModCtrl
	ModMeta
	ModHyper
)

// KeyCode identifies a non-character key, or KeyRune when Rune carries text.
type KeyCode uint16

const (
	KeyRune KeyCode = iota
	KeyEnter
	KeyTab
	KeyEscape
	KeyBackspace
	KeyUp
	KeyDown
	KeyRight
	KeyLeft
	KeyHome
	KeyEnd
	KeyPgUp
	KeyPgDn
	KeyInsert
	KeyDelete
	KeyF1
	KeyF2
	KeyF3
	KeyF4
	KeyF5
	KeyF6
	KeyF7
	KeyF8
	KeyF9
	KeyF10
	KeyF11
	KeyF12
	KeyF13
	KeyF14
	KeyF15
	KeyF16
	KeyF17
	KeyF18
	KeyF19
	KeyF20
	KeyF21
	KeyF22
	KeyF23
	KeyF24
)

// KeyEvent carries a single canonical keystroke from the client to the server.
// When Key == KeyRune, Rune holds the Unicode scalar value: for unmodified or
// Shift-only printable text it is the typed character (with lone ModShift
// cleared except on Space); for Ctrl/Alt/Meta/Hyper chords on ASCII letters it
// is the lowercase letter with ModShift recording whether Shift was held.
type KeyEvent struct {
	Key  KeyCode
	Rune rune
	Mods KeyMod
}
