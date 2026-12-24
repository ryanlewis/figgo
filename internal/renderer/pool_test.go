package renderer

import (
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/ryanlewis/figgo/internal/debug"
	"github.com/ryanlewis/figgo/internal/parser"
)

// A pooled renderState must not carry options from its previous render:
// a leaked outputWidth, for example, right-justifies an RTL render that
// set no width.
func TestRenderStateResetClearsPerRenderFields(t *testing.T) {
	state := &renderState{
		outputLine:           [][]rune{make([]rune, 6), nil, nil, nil},
		rowLengths:           make([]int, 4),
		currentChar:          []string{"x"},
		outlineLen:           7,
		outlineLenLimit:      79,
		outputWidth:          80,
		currentCharWidth:     3,
		previousCharWidth:    2,
		charHeight:           9,
		right2left:           1,
		smushMode:            SMSmush,
		inputCount:           5,
		wordbreakmode:        1,
		hardblank:            '#',
		trimWhitespace:       true,
		processingSpaceGlyph: true,
		debug:                &debug.Session{},
		textLen:              9,
		lineRunes:            8,
		lineBudget:           1,
		err:                  ErrLineTooLarge,
	}

	state.reset(4, '$', 2)

	if len(state.outputLine) != 4 || len(state.rowLengths) != 4 {
		t.Fatalf("buffers sized %d/%d, want 4/4", len(state.outputLine), len(state.rowLengths))
	}

	// Compare everything except the reusable buffers.
	got := *state
	got.outputLine, got.rowLengths, got.inputBuffer, got.outputBuffer, got.glyphRow = nil, nil, nil, nil, nil
	want := renderState{
		charHeight:      4,
		hardblank:       '$',
		outlineLenLimit: defaultOutlineLimit,
		lineBudget:      maxLineRunes,
		textLen:         2,
		lineRunes:       6, // the row kept above
	}
	//nolint:govet // deepequalerrors: err is only compared with nil
	if !reflect.DeepEqual(got, want) {
		t.Errorf("after reset:\n got  %+v\n want %+v", got, want)
	}
}

// Scratch buffers belong to the pooled state, so the number of allocations must
// not follow the number of glyphs.
func TestRenderAllocsDoNotFollowText(t *testing.T) {
	font := &parser.Font{Height: 2, Hardblank: '$', Characters: map[rune][]string{'a': {"xx ", "x x"}, ' ': {" ", " "}}}
	text := strings.Repeat("aaaa ", 1000)
	width := 80

	for _, layout := range []int{0, SMSmush} {
		for dir := range 2 {
			opts := &Options{Layout: layout, Width: &width, PrintDirection: &dir}
			allocs := testing.AllocsPerRun(10, func() {
				if err := RenderTo(io.Discard, text, font, opts); err != nil {
					t.Fatal(err)
				}
			})
			// About 20, and at least one per glyph if a buffer is taken for each.
			if allocs > float64(len(text)/10) {
				t.Errorf("layout %d, direction %d: %v allocations for %d characters", layout, dir, allocs, len(text))
			}
		}
	}
}
