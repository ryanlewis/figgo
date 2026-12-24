package renderer

import (
	"errors"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ryanlewis/figgo/internal/parser"
)

// Rows can outgrow the 10,000 runes that were once reserved for each: only the
// first row of a glyph counts towards the width limit, and a blank glyph can
// overlap the line by its whole width.
//
// Each want follows the reference figlet 2.2.5, run with the same glyphs in a
// font file. It rejects glyph rows over 255 runes, so the wider glyphs here
// follow the rule seen at 200. An empty want means that figlet gives no usable
// answer or that figgo is known to differ, so the case only must not panic.
func TestRowsOutgrowBuffer(t *testing.T) {
	ys := func(n int) string { return strings.Repeat("y", n) }
	as := strings.Repeat("a", 60)

	tests := []struct {
		name   string
		a, b   []string
		text   string
		width  int // 0 leaves the width unset
		dir    int
		layout int
		want   string
	}{
		{name: "uneven glyph", a: []string{"x", ys(10001)}, text: "a", width: 20000, want: "x\n" + ys(10001)},
		{name: "uneven glyph, narrow", a: []string{"x", ys(10001)}, text: "a", width: 80, want: "x\n" + ys(79)},
		{name: "uneven glyph, narrow RTL", a: []string{"x", ys(10001)}, text: "a", width: 80, dir: 1, want: strings.Repeat(" ", 78) + "x\n" + ys(79)},
		{name: "uneven line", a: []string{"x", ys(200)}, text: as, width: 20000, want: strings.Repeat("x", 60) + "\n" + ys(12000)},
		{name: "uneven line, no width", a: []string{"x", ys(200)}, text: as, want: strings.Repeat("x", 60) + "\n" + ys(12000)},
		{name: "uneven line, narrow", a: []string{"x", ys(200)}, text: as, width: 80, want: strings.Repeat("x", 60) + "\n" + ys(79)},
		{name: "uneven line, narrow RTL", a: []string{"x", ys(200)}, text: as, width: 80, dir: 1, want: strings.Repeat(" ", 19) + strings.Repeat("x", 60) + "\n" + ys(79)},
		{name: "even line RTL", a: []string{ys(200)}, text: as, width: 12101, dir: 1, want: strings.Repeat(" ", 100) + ys(12000)},
		{name: "oversized glyph", a: []string{ys(20000)}, text: "a", width: 15001, want: ys(15000)},
		{name: "blank glyph RTL", a: []string{strings.Repeat(" ", 20000)}, text: "aa", width: 10001, dir: 1, layout: SMKern},
		{
			name: "smushing past the end of a short row",
			a:    []string{strings.Repeat("x", 12000), ""}, b: []string{"  y", "yyy"},
			text: "ab", width: 20000, layout: SMSmush,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			font := &parser.Font{
				Height:     len(tt.a),
				Hardblank:  '$',
				Characters: map[rune][]string{'a': tt.a, 'b': tt.b},
			}
			got, err := Render(tt.text, font, &Options{Layout: tt.layout, Width: &tt.width, PrintDirection: &tt.dir})
			if err != nil {
				t.Fatal(err)
			}
			if tt.want != "" && got != tt.want {
				t.Errorf("got rows of %v bytes, want %v", rowLens(got), rowLens(tt.want))
			}
		})
	}
}

// Adding a glyph must not cost more the longer the line is, in either direction.
// If each one moved the whole row, RTL would take over 200 times as long here.
func TestLongRTLRowTime(t *testing.T) {
	font := &parser.Font{Height: 2, Hardblank: '$', Characters: map[rune][]string{'a': {"x", strings.Repeat("y", 2000)}}}
	text := strings.Repeat("a", 8000)

	var took [2]time.Duration
	for dir := range took {
		start := time.Now()
		if _, err := Render(text, font, &Options{PrintDirection: &dir}); err != nil {
			t.Fatal(err)
		}
		took[dir] = time.Since(start)
	}
	if took[1] > 50*took[0] {
		t.Errorf("RTL took %v, LTR %v", took[1], took[0])
	}
}

func rowLens(s string) []int {
	var lens []int
	for _, row := range strings.Split(s, "\n") {
		lens = append(lens, len(row))
	}
	return lens
}

// The rows of a line share one budget. Past it Render must return an error, and
// the pooled state must be clean for the next render.
func TestLineBudget(t *testing.T) {
	// The budget is 64 MB. This counts every allocation of the render, freed or
	// not: a row that reached the budget by doubling, the runes copied into it,
	// and the output. The cases are small enough that even without a budget the
	// rows would hold about 100 MB.
	const maxAlloc = 256 << 20

	rows := func(first string, height int, rest string) []string {
		glyph := slices.Repeat([]string{rest}, height)
		glyph[0] = first
		return glyph
	}
	ys := func(n int) string { return strings.Repeat("y", n) }
	widest := ys(defaultOutlineLimit)
	const tallest = maxLineRunes / defaultOutlineLimit
	padded := 1026 // leaves 1024 columns of padding beside a one-column glyph

	tests := []struct {
		name  string
		glyph []string
		count int
		width *int
		dir   int
		fits  bool
	}{
		// With an empty first row the line never fills, so it never wraps.
		{name: "one long row", glyph: rows("", 2, ys(200_000)), count: 85},
		{name: "many long rows", glyph: rows("", 200, ys(1000)), count: 85},

		{name: "tallest even font LTR", glyph: rows(widest, tallest, widest), count: 1, fits: true},
		{name: "tallest even font RTL", glyph: rows(widest, tallest, widest), count: 1, dir: 1, fits: true},
		{name: "tallest even font, several glyphs", glyph: rows(ys(3000), tallest, ys(3000)), count: 3, fits: true},
		{name: "one row taller LTR", glyph: rows(widest, tallest+1, widest), count: 1},
		{name: "one row taller RTL", glyph: rows(widest, tallest+1, widest), count: 1, dir: 1},

		{name: "most RTL padding", glyph: rows("y", maxLineRunes/1024, "y"), count: 1, width: &padded, dir: 1, fits: true},
		{name: "too much RTL padding", glyph: rows("y", maxLineRunes/1024+1, "y"), count: 1, width: &padded, dir: 1},
		{name: "too much RTL padding on short rows", glyph: rows(ys(1000), maxLineRunes/1024+1, "y"), count: 1, width: &padded, dir: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			font := &parser.Font{Height: len(tt.glyph), Hardblank: '$', Characters: map[rune][]string{'a': tt.glyph}}

			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			got, err := Render(strings.Repeat("a", tt.count), font, &Options{Width: tt.width, PrintDirection: &tt.dir})
			runtime.ReadMemStats(&after)

			if alloc := after.TotalAlloc - before.TotalAlloc; alloc > maxAlloc {
				t.Errorf("allocated %d MB, want at most %d", alloc>>20, maxAlloc>>20)
			}
			if tt.fits && (err != nil || got == "") {
				t.Errorf("got %d bytes, error %v; want output", len(got), err)
			}
			if !tt.fits && (!errors.Is(err, ErrLineTooLarge) || got != "") {
				t.Errorf("got %d bytes, error %v; want ErrLineTooLarge", len(got), err)
			}

			small := &parser.Font{Height: 2, Hardblank: '$', Characters: map[rune][]string{'b': {"b ", " b"}}}
			if got, err := Render("bb", small, &Options{}); err != nil || got != "b b \n b b" {
				t.Errorf("next render: got %q, error %v", got, err)
			}
		})
	}
}

// Memory must follow what is drawn, not the height the font declares. Reserving
// a full-width buffer for each row costs 80 MB here.
func TestTallFontAllocation(t *testing.T) {
	const height = 2000
	const limit = 8 << 20

	topOnly := make([]string, height)
	topOnly[0] = "x"
	full := slices.Repeat([]string{"x"}, height)
	font := &parser.Font{Height: height, Hardblank: '$', Characters: map[rune][]string{'t': topOnly, 'f': full}}

	tests := []struct {
		name string
		text string
		dir  int
	}{
		{"empty rows LTR", "ttttt", 0},
		{"empty rows RTL", "ttttt", 1},
		// Every row is written once, so none may reserve room for the whole text.
		{"one rune per row in a long text", "f" + strings.Repeat("t", 2000), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := Render(tt.text, font, &Options{PrintDirection: &tt.dir})
			runtime.ReadMemStats(&after)
			if err != nil {
				t.Fatal(err)
			}
			if got := after.TotalAlloc - before.TotalAlloc; got > limit {
				t.Errorf("allocated %d bytes, want at most %d", got, limit)
			}
		})
	}
}

// Ordinary renders reuse pooled states, so one tall render must not leave its
// rows behind for good.
func TestReleaseDropsTallRows(t *testing.T) {
	const height = 2000

	state := acquireRenderState(height, '$', 1)
	for row := range state.outputLine {
		state.outputLine[row] = make([]rune, maxRetainOutputLine)
	}
	lines := state.outputLine
	releaseRenderState(state)

	kept := 0
	for _, line := range lines {
		kept += cap(line)
	}
	if kept > maxReservedRunes {
		t.Errorf("pool kept %d runes, want at most %d", kept, maxReservedRunes)
	}
}
