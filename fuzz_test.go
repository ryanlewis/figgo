package figgo

import (
	"archive/zip"
	"bytes"
	"errors"
	"math"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

// To fuzz one target, cap the time spent minimizing. Coverage varies with the
// state of the buffer pools, so the default can stall a worker for a minute:
//
//	go test -run='^$' -fuzz='^FuzzRender$' -fuzztime=5m -fuzzminimizetime=200x .

// Limits that keep one fuzz execution fast. They bound the test's own work, not
// what figgo accepts.
const (
	fuzzMaxData = 16 << 10
	fuzzMaxText = 64
	fuzzMaxWork = 4 << 20
)

// fuzzRender is one render configuration built from fuzzed values.
type fuzzRender struct {
	font   *Font
	text   string
	layout uint8 // see options
	rtl    bool
	width  int16 // 0 leaves the width unset
}

// options turns the fuzzed values into render options. The top two bits of
// layout pick the font's own layout, kerning, smushing (with the low six bits
// as its rules) or full width.
func (c fuzzRender) options(extra ...Option) []Option {
	direction := 0
	if c.rtl {
		direction = 1
	}
	opts := []Option{WithPrintDirection(direction)}
	switch c.layout >> 6 {
	case 1:
		opts = append(opts, WithLayout(FitKerning))
	case 2:
		opts = append(opts, WithLayout(FitSmushing|Layout(c.layout&0x3F)))
	case 3:
		opts = append(opts, WithLayout(FitFullWidth))
	}
	if c.width != 0 {
		opts = append(opts, WithWidth(int(c.width)))
	}
	return append(opts, extra...)
}

// lineWidth returns the width WithWidth documents for c.width, or 0 if unset.
func (c fuzzRender) lineWidth() int {
	switch {
	case c.width == 0:
		return 0
	case c.width < 0:
		return 80
	default:
		return min(int(c.width), 1000)
	}
}

// work estimates how many characters the render handles: every glyph at the size
// of the font's largest one, plus the padding that right-aligns RTL lines.
func (c fuzzRender) work() int {
	largest := 0
	for _, glyph := range c.font.glyphs {
		size := 0
		for _, row := range glyph {
			size += utf8.RuneCountInString(row) + 1
		}
		largest = max(largest, size)
	}
	if c.rtl {
		largest += c.font.Height * c.lineWidth()
	}
	return (len(c.text) + 1) * largest
}

// allocLimit returns the most a render may allocate. It assumes that no pooled
// buffer is ever reused, so that the result does not depend on when the garbage
// collector empties the pools: a pooled buffer takes up to 48 KB, and wrapping can
// draw a character several times.
func (c fuzzRender) allocLimit() uint64 {
	const redraws = 8
	return uint64(8<<20 + 64*c.work() + redraws*48<<10*(len(c.text)+1))
}

// evenRows reports whether all rows of each glyph have the same width.
func evenRows(f *Font) bool {
	for _, glyph := range f.glyphs {
		for _, row := range glyph {
			if utf8.RuneCountInString(row) != utf8.RuneCountInString(glyph[0]) {
				return false
			}
		}
	}
	return true
}

// hasNUL reports whether a glyph of the font contains a NUL.
func hasNUL(f *Font) bool {
	for _, glyph := range f.glyphs {
		for _, row := range glyph {
			if strings.ContainsRune(row, 0) {
				return true
			}
		}
	}
	return false
}

// allocated returns how many bytes fn allocates.
func allocated(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// checkRender renders c and checks what must hold for any font and text. It
// returns the output and the render error.
func checkRender(t *testing.T, c fuzzRender, extra ...Option) (string, error) {
	t.Helper()

	var out string
	var err error
	alloc := allocated(func() { out, err = Render(c.text, c.font, c.options(extra...)...) })
	if limit := c.allocLimit(); alloc > limit {
		t.Errorf("Render allocated %d bytes, want at most %d", alloc, limit)
	}

	var buf strings.Builder
	errTo := RenderTo(&buf, c.text, c.font, c.options(extra...)...)
	if (err == nil) != (errTo == nil) || (err == nil && buf.String() != out) {
		t.Errorf("RenderTo gave %q, %v; Render gave %q, %v", buf.String(), errTo, out, err)
	}

	// Renders share pooled buffers, so put another render in between.
	other := fuzzRender{font: c.font, text: "~" + c.text, layout: 0x40, rtl: !c.rtl, width: 30}
	_, _ = Render(other.text, other.font, other.options(extra...)...)
	again, errAgain := Render(c.text, c.font, c.options(extra...)...)
	if (err == nil) != (errAgain == nil) || again != out {
		t.Errorf("second Render gave %q, %v; the first gave %q, %v", again, errAgain, out, err)
	}

	if !utf8.ValidString(out) {
		t.Errorf("output is not valid UTF-8: %q", out)
	}
	if c.font.Hardblank != ' ' && c.font.Hardblank != '\n' && strings.ContainsRune(out, c.font.Hardblank) {
		t.Errorf("output contains the hardblank %q: %q", c.font.Hardblank, out)
	}
	if strings.ContainsRune(out, 0) && !hasNUL(c.font) {
		t.Errorf("output contains NUL, which no glyph does: %q", out)
	}
	return out, err
}

// checkLines checks the shape of the output. Without a width, or at a width of 1,
// the limit comes from the first rows. The font then needs even rows without a
// NUL, which would end its row early.
func checkLines(t *testing.T, c fuzzRender, out string) {
	t.Helper()
	if out == "" {
		return
	}
	lines := strings.Split(out, "\n")
	if len(lines)%c.font.Height != 0 {
		t.Errorf("got %d lines, want a multiple of the height %d: %q", len(lines), c.font.Height, out)
	}
	limit := c.lineWidth()
	if limit <= 1 {
		widest := 0
		for _, glyph := range c.font.glyphs {
			widest = max(widest, utf8.RuneCountInString(glyph[0]))
		}
		if limit == 1 {
			limit = widest // each glyph is drawn in full on its own line
		} else {
			limit = widest * utf8.RuneCountInString(c.text)
		}
	}
	for _, line := range lines {
		if n := utf8.RuneCountInString(line); n > limit {
			t.Errorf("line of %d characters is over the limit of %d: %q", n, limit, line)
		}
	}
}

// fuzzFont builds a font whose printable ASCII glyphs all have the given rows,
// with C standing for the character itself.
func fuzzFont(header string, rows ...string) []byte {
	var b strings.Builder
	b.WriteString(header + "\n")
	for r := ' '; r <= '~'; r++ {
		for _, row := range rows {
			b.WriteString(strings.ReplaceAll(row, "C", string(r)) + "\x01\n")
		}
	}
	return []byte(b.String())
}

// fuzzFontSeeds returns small fonts with the shapes that have caused trouble.
func fuzzFontSeeds(tb testing.TB) [][]byte {
	tb.Helper()
	seeds := [][]byte{
		fuzzFont("flf2a$ 1 1 10 -1 0", "C"),
		fuzzFont("flf2a$ 3 2 10 15 1 0 143 0\ncomment", " C ", "|_/", "$$$"),
		fuzzFont("flf2a$ 2 1 10 0 0 1", "[é", "C>"),
		// Uneven rows, an empty first row, and rows of blanks only.
		fuzzFont("flf2a$ 2 1 10 15 0", "x", strings.Repeat("y", 100)),
		fuzzFont("flf2a$ 2 1 10 0 0", "", "C_"),
		fuzzFont("flf2a$ 2 1 10 0 0 1", "C  ", "    "),
		fuzzFont("flf2a$ 2 1 10 0 0 0 128 0", "xxxxx", "y"),
		// Header counts that the data does not back up.
		[]byte("flf2a$ 9000000000000000000 1 1 0 0\n"),
		[]byte("flf2a$ 1 1 1 0 20000000\n"),
		// A tall font with a single glyph besides the space.
		[]byte("flf2a$ 2000 1 1 0 0\n" + strings.Repeat("x@\n", 4000)),
		// Not UTF-8, so it is read as CP437.
		fuzzFont("flf2a\xff 1 1 10 0 0", "C\xb0\xff"),
	}

	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	w, err := zw.Create("font.flf")
	if err != nil {
		tb.Fatal(err)
	}
	if _, err := w.Write(seeds[0]); err != nil {
		tb.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		tb.Fatal(err)
	}
	return append(seeds, archive.Bytes())
}

// FuzzParseFontBytes parses arbitrary bytes and renders with the result, which
// the disk cache must also accept.
func FuzzParseFontBytes(f *testing.F) {
	for i, data := range fuzzFontSeeds(f) {
		f.Add(data, "ab c  d\nW", uint8(0), i%2 == 0, int16(20))
		f.Add(data, "a/\\ [] é", uint8(0x80), i%2 == 1, int16(0))
		f.Add(data, "a\n", uint8(0), i%2 == 0, int16(1))
	}

	f.Fuzz(func(t *testing.T, data []byte, text string, layout uint8, rtl bool, width int16) {
		if len(data) > fuzzMaxData || len(text) > fuzzMaxText {
			t.Skip("too large")
		}

		var font *Font
		var err error
		alloc := allocated(func() { font, err = ParseFontBytes(data) })
		zipped := bytes.HasPrefix(data, []byte("PK")) // has its own size limit
		if limit := uint64(4<<20 + 400*len(data)); !zipped && alloc > limit {
			t.Errorf("ParseFontBytes allocated %d bytes for %d, want at most %d", alloc, len(data), limit)
		}
		if err != nil {
			if !errors.Is(err, ErrBadFontFormat) {
				t.Errorf("ParseFontBytes failed with %v, which does not match ErrBadFontFormat", err)
			}
			return
		}
		if entry, err := encodeFont(font); err != nil {
			t.Errorf("encodeFont: %v", err)
		} else if _, err := decodeFont(entry); err != nil {
			t.Errorf("the disk cache rejects a font that parses: %v", err)
		}

		c := fuzzRender{font: font, text: text, layout: layout, rtl: rtl, width: width}
		if c.work() > fuzzMaxWork {
			t.Skip("too much work")
		}
		out, _ := checkRender(t, c, WithUnknownRune('?'))
		if c.lineWidth() > 1 || evenRows(font) && !hasNUL(font) {
			checkLines(t, c, out)
		}
	})
}

// FuzzRender renders arbitrary text with the bundled fonts.
func FuzzRender(f *testing.F) {
	var fonts []*Font
	for _, name := range []string{"standard", "slant", "small", "big"} {
		font, err := LoadFont("fonts/" + name + ".flf")
		if err != nil {
			f.Fatal(err)
		}
		fonts = append(fonts, font)
	}

	for i, text := range []string{
		"Hello, World!", "a b  c   d", "one\ntwo\n\nthree\r\n", "\t \t", "", "ÄÖÜäöüß",
		"supercalifragilistic word", "$|/\\[]{}()<>_", "世界\x7f\xff\x00",
	} {
		f.Add(text, uint8(i), int16(0), uint8(0), i%2 == 1, false, '?')
		f.Add(text, uint8(i), int16(25), uint8(0xBF), true, true, '世')
		f.Add(text, uint8(i), int16(1), uint8(0x40), true, false, ' ')
		f.Add(text, uint8(i), int16(-1), uint8(0xC0), false, true, '$')
	}

	f.Fuzz(func(t *testing.T, text string, fontIndex uint8, width int16, layout uint8, rtl, trim bool, unknown rune) {
		if len(text) > 4*fuzzMaxText {
			t.Skip("too large")
		}
		font := fonts[int(fontIndex)%len(fonts)]
		c := fuzzRender{font: font, text: text, layout: layout, rtl: rtl, width: width}

		out, err := checkRender(t, c, WithUnknownRune(unknown), WithTrimWhitespace(trim))
		if _, ok := font.glyphs[unknown]; ok && err != nil {
			t.Errorf("Render failed although the font has the unknown rune %q: %v", unknown, err)
		}
		checkLines(t, c, out)

		// Trimming may only remove spaces from the ends of lines.
		flipped, err := Render(text, font, c.options(WithUnknownRune(unknown), WithTrimWhitespace(!trim))...)
		if err == nil && trimLines(flipped) != trimLines(out) {
			t.Errorf("trim=%v gave %q; trim=%v gave %q", trim, out, !trim, flipped)
		}
	})
}

// trimLines removes the spaces at the end of every line.
func trimLines(s string) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	return strings.Join(lines, "\n")
}

// FuzzDecodeFont decodes arbitrary bytes as a disk cache entry, which may be
// damaged or written by something else, and renders with the result.
func FuzzDecodeFont(f *testing.F) {
	for _, data := range fuzzFontSeeds(f) {
		font, err := ParseFontBytes(data)
		if err != nil {
			continue // a seed with a bad header
		}
		entry, err := encodeFont(font)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(entry, "ab c\nW", uint8(0), false, int16(20))
		f.Add(entry[:len(entry)/2], "ab", uint8(0x80), true, int16(0))
		f.Add(entry, "a\n", uint8(0), false, int16(1))
	}
	// Heights that do not match the glyphs, which used to crash the renderer.
	for _, font := range []*Font{
		{Height: -1},
		{Height: math.MaxInt},
		{glyphs: map[rune][]string{'a': {}}},
		{Height: 3, glyphs: map[rune][]string{'a': {"x"}}},
	} {
		entry, err := encodeFont(font)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(entry, "a", uint8(0), false, int16(0))
	}

	f.Fuzz(func(t *testing.T, data []byte, text string, layout uint8, rtl bool, width int16) {
		if len(data) > fuzzMaxData || len(text) > fuzzMaxText {
			t.Skip("too large")
		}

		var font *Font
		var err error
		alloc := allocated(func() { font, err = decodeFont(data) })
		if limit := uint64(64<<20 + 400*len(data)); alloc > limit {
			t.Errorf("decodeFont allocated %d bytes for %d, want at most %d", alloc, len(data), limit)
		}
		if err != nil {
			return
		}

		// Check this before rendering, which reserves memory for every row.
		for r, glyph := range font.glyphs {
			if len(glyph) != font.Height {
				t.Fatalf("decoded a font of height %d whose glyph %q has %d rows", font.Height, r, len(glyph))
			}
		}

		c := fuzzRender{font: font, text: text, layout: layout, rtl: rtl, width: width}
		if c.work() > fuzzMaxWork {
			t.Skip("too much work")
		}
		out, _ := checkRender(t, c, WithUnknownRune('?'))
		if c.lineWidth() > 1 || evenRows(font) && !hasNUL(font) {
			checkLines(t, c, out)
		}
	})
}
