package renderer

import (
	"errors"
	"runtime"
	"slices"
	"strings"
	"testing"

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
		width  int
		dir    int
		layout int
		want   string
	}{
		{name: "uneven glyph", a: []string{"x", ys(10001)}, text: "a", width: 20000, want: "x\n" + ys(10001)},
		{name: "uneven glyph, narrow", a: []string{"x", ys(10001)}, text: "a", width: 80},
		{name: "uneven glyph, narrow RTL", a: []string{"x", ys(10001)}, text: "a", width: 80, dir: 1},
		{name: "uneven line", a: []string{"x", ys(200)}, text: as, width: 20000, want: strings.Repeat("x", 60) + "\n" + ys(12000)},
		{name: "uneven line, narrow", a: []string{"x", ys(200)}, text: as, width: 80},
		{name: "uneven line, narrow RTL", a: []string{"x", ys(200)}, text: as, width: 80, dir: 1},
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

func rowLens(s string) []int {
	var lens []int
	for _, row := range strings.Split(s, "\n") {
		lens = append(lens, len(row))
	}
	return lens
}

// A row that no line break bounds must stop at the limit with an error, and the
// pooled state must be clean for the next render.
func TestRowLengthLimit(t *testing.T) {
	const fits = 100 // glyphs of row to reach the limit
	row := strings.Repeat("y", maxRowRunes/fits)

	tests := []struct {
		name     string
		glyph    []string
		fits     int
		width    int
		dir      int
		wantRows []int
	}{
		// Row 0 never fills the line, so it never wraps.
		{"LTR", []string{"x", row}, fits, 200, 0, []int{fits, maxRowRunes}},
		{"LTR one glyph", []string{"x", strings.Repeat("y", maxRowRunes)}, 1, 200, 0, []int{1, maxRowRunes}},
		// In RTL no row outgrows row 0, so only a width over the limit gets there.
		{"RTL", []string{row}, fits, 2 * maxRowRunes, 1, []int{2*maxRowRunes - 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			font := &parser.Font{Height: len(tt.glyph), Hardblank: '$', Characters: map[rune][]string{'a': tt.glyph}}
			opts := &Options{Width: &tt.width, PrintDirection: &tt.dir}

			got, err := Render(strings.Repeat("a", tt.fits), font, opts)
			if err != nil || !slices.Equal(rowLens(got), tt.wantRows) {
				t.Fatalf("at the limit: rows of %v bytes, error %v; want %v", rowLens(got), err, tt.wantRows)
			}

			small := &parser.Font{Height: 2, Hardblank: '$', Characters: map[rune][]string{'b': {"b ", " b"}}}
			for range 3 {
				got, err = Render(strings.Repeat("a", tt.fits+1), font, opts)
				if !errors.Is(err, ErrRowTooLong) || got != "" {
					t.Fatalf("over the limit: %d bytes, error %v; want ErrRowTooLong", len(got), err)
				}
				if got, err := Render("bb", small, &Options{}); err != nil || got != "b b \n b b" {
					t.Fatalf("after the error: got %q, error %v", got, err)
				}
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
