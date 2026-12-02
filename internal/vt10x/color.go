package vt10x

// ANSI color values
const (
	Black Color = iota
	Red
	Green
	Yellow
	Blue
	Magenta
	Cyan
	LightGrey
	DarkGrey
	LightRed
	LightGreen
	LightYellow
	LightBlue
	LightMagenta
	LightCyan
	White
)

// Default colors are potentially distinct to allow for special behavior.
// For example, a transparent background. Otherwise, the simple case is to
// map default colors to another color.
const (
	DefaultFG Color = 1<<24 + iota
	DefaultBG
	DefaultCursor
)

const rgbFlag Color = 1 << 25

// Color is a palette index, a default color, or a tagged 24-bit RGB value.
type Color uint32

func rgbColor(r, g, b int) Color {
	return rgbFlag | Color(r<<16|g<<8|b)
}

// RGB reports the packed 24-bit value and whether the color is explicit RGB.
func (c Color) RGB() (int32, bool) {
	return int32(c & 0xffffff), c&rgbFlag != 0
}

// ANSI returns true if Color is within [0, 16).
func (c Color) ANSI() bool {
	return (c < 16)
}
