package renderer

import (
	"errors"

	"github.com/ryanlewis/figgo/internal/debug"
	"github.com/ryanlewis/figgo/internal/parser"
)

// Error definitions for the renderer package
var (
	// ErrNilFont is returned when a nil font is provided to Render
	ErrNilFont = errors.New("font cannot be nil")
	// ErrUnsupportedRune is returned when a character is not found in the font.
	// figgo exports it under the same name.
	ErrUnsupportedRune = errors.New("unsupported rune")
	// ErrInvalidGlyphHeight is returned when a glyph has incorrect height
	ErrInvalidGlyphHeight = errors.New("invalid glyph height")
	// ErrLineTooLarge is returned when one line of output would pass maxLineRunes.
	// Only the font can cause that, so it also matches parser.ErrBadFormat.
	ErrLineTooLarge = parser.BadFormat(errors.New("line too large to draw"))
)

// Smushing mode constants
const (
	// SMSmush indicates smushing mode is active
	SMSmush = 128
	// SMKern indicates kerning mode is active
	SMKern = 64

	// SMEqual is the equal character smushing rule (bit 0).
	SMEqual     = 1  // Equal character rule
	SMLowline   = 2  // Underscore rule
	SMHierarchy = 4  // Hierarchy rule
	SMPair      = 8  // Opposite pair rule
	SMBigX      = 16 // Big X rule
	SMHardblank = 32 // Hardblank rule
)

// Options contains rendering options passed from the main package
type Options struct {
	// Layout is the layout bitmask from figgo.Layout
	Layout int
	// PrintDirection specifies direction (0=LTR, 1=RTL)
	PrintDirection *int
	// UnknownRune is the rune to use for unknown characters
	UnknownRune *rune
	// TrimWhitespace removes trailing spaces from each line
	TrimWhitespace bool
	// Width is the maximum output width in characters (default 80)
	Width *int
	// Debug is the debug session for tracing
	Debug *debug.Session
}

// renderState holds the current rendering state.
// Fields are ordered for optimal memory alignment (largest to smallest)
type renderState struct {
	// outputLine is the line being built, one slice per font row. If right2left
	// is set each row is held reversed, so that a glyph is always appended: to
	// put it in front would move the whole row each time.
	outputLine [][]rune

	// Slice fields (24 bytes each on 64-bit)
	rowLengths  []int    // Length of each row
	currentChar []string // Current character being processed
	inputBuffer []rune   // Buffer holding input characters for current line
	glyphRow    []rune   // Scratch buffer of decodeRow

	// String builder for accumulated output
	outputBuffer []byte // Accumulated output from completed lines

	// int fields (8 bytes each on 64-bit)
	outlineLen        int // Length of current output line
	outlineLenLimit   int // Maximum line length allowed
	outputWidth       int // Explicit output width for justification (0 = not set)
	currentCharWidth  int // Width of current character
	previousCharWidth int // Width of previous character
	charHeight        int // Character height from font
	right2left        int // Print direction (0=LTR, 1=RTL)
	smushMode         int // Smushing mode calculated from layout
	inputCount        int // Count of characters in input buffer
	textLen           int // Length of the input text, for sizing rows
	lineRunes         int // Total size of the outputLine rows
	lineBudget        int // Most that lineRunes may reach; maxLineRunes except in tests
	wordbreakmode     int // State machine for line breaking

	// rune field (4 bytes)
	hardblank rune // Hardblank character from font

	// bool fields (1 byte each)
	trimWhitespace       bool // Whether to trim trailing whitespace
	processingSpaceGlyph bool // True when processing space character glyph

	// Debug session for tracing
	debug *debug.Session

	// err stops the render; set when a line passes lineBudget
	err error
}
