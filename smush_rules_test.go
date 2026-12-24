package figgo

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// writeFont returns a font file in which every required character has the same
// height, taking its rows from glyphs or, failing that, blank rows.
func writeFont(header string, height int, glyphs map[rune][]string) []byte {
	var b strings.Builder
	b.WriteString(header + "\n")
	for r := ' '; r <= '~'; r++ {
		rows := glyphs[r]
		if rows == nil {
			rows = make([]string, height)
		}
		b.WriteString(strings.Join(rows, "@\n") + "@@\n")
	}
	return []byte(b.String())
}

// smushFontFile has one-row glyphs whose neighbors each meet a different rule:
// a-b equal, b-c underscore and hierarchy after a blank, c-d hierarchy,
// d-e opposite pair, e-f big X, f-g hardblank, g-h none.
func smushFontFile(oldLayout int, fullLayout string) []byte {
	return writeFont(fmt.Sprintf("flf2a$ 1 1 10 %d 0 0 %s", oldLayout, fullLayout), 1, map[rune][]string{
		'a': {">a="}, 'b': {"=b_"}, 'c': {" |c|"}, 'd': {"/d["},
		'e': {"]e>"}, 'f': {"<f$"}, 'g': {"$gx"}, 'h': {"yh/"},
	})
}

func smushFont(t *testing.T, oldLayout int, fullLayout string) *Font {
	t.Helper()
	font, err := ParseFontBytes(smushFontFile(oldLayout, fullLayout))
	if err != nil {
		t.Fatal(err)
	}
	return font
}

// TestSmushModeMatchesFiglet pins which smushing rules a font gets.
//
// The outputs and the table come from the reference figlet 2.2.5, run on the
// same font as "figlet -l -w 200" with -L "abcdefgh" and -R "hgfedcba", and
// with no layout flag, -W, -k, -S or "-m RULES".
func TestSmushModeMatchesFiglet(t *testing.T) {
	const (
		full       = ">a==b_ |c|/d[]e><f  gxyh/"
		kern       = ">a==b_|c|/d[]e><f  gxyh/"
		universal  = ">a=b|c/d]e<f gyh/"
		rule1      = ">a=b_|c|/d[]e><f  gxyh/"
		rules1to4  = ">a=b|c/d|e><f  gxyh/"
		rules1to5  = ">a=b|c/d|eXf  gxyh/"
		rules1and6 = ">a=b_|c|/d[]e><f gxyh/"
		rules1to6  = ">a=b|c/d|eXf gxyh/"

		// Universal smushing keeps the later character of the text, so it is
		// the only mode that depends on the direction.
		universalRTL = ">a=b_c|d[e>f gxh/"
	)
	everyOld := []int{-1, 0, 1, 15, 32, 63}

	tests := []struct {
		oldLayouts  []int
		fullLayout  string
		byDefault   string
		fitSmushing string // WithLayout(FitSmushing), figlet -S
	}{
		{[]int{-1}, "", full, universal},
		{[]int{0}, "", kern, universal},
		{[]int{1}, "", rule1, rule1},
		{[]int{15}, "", rules1to4, rules1to4},
		{[]int{32}, "", universal, universal},
		{[]int{63}, "", rules1to5, rules1to5},
		// A Full_Layout overrules any Old_Layout.
		{everyOld, "0", full, universal},
		{everyOld, "15", full, rules1to4},
		{everyOld, "64", kern, universal},
		{everyOld, "79", kern, rules1to4},
		{everyOld, "128", universal, universal},
		{everyOld, "129", rule1, rule1},
		{everyOld, "143", rules1to4, rules1to4},
		{everyOld, "161", rules1and6, rules1and6},
		{everyOld, "191", rules1to6, rules1to6},
		{everyOld, "192", universal, universal},
	}
	for _, tt := range tests {
		for _, oldLayout := range tt.oldLayouts {
			parsed := smushFont(t, oldLayout, tt.fullLayout)
			data, err := encodeFont(parsed)
			if err != nil {
				t.Fatal(err)
			}
			cached, err := decodeFont(data)
			if err != nil {
				t.Fatal(err)
			}

			layouts := []struct {
				name string
				opts []Option
				want string
			}{
				{"default", nil, tt.byDefault},
				{"FitFullWidth", []Option{WithLayout(FitFullWidth)}, full},
				{"FitKerning", []Option{WithLayout(FitKerning)}, kern},
				{"FitSmushing", []Option{WithLayout(FitSmushing)}, tt.fitSmushing},
				{"rule 1", []Option{WithLayout(FitSmushing | RuleEqualChar)}, rule1},
				{"rules 1 and 6", []Option{WithLayout(FitSmushing | RuleEqualChar | RuleHardblank)}, rules1and6},
			}
			for _, l := range layouts {
				for source, font := range map[string]*Font{"parsed": parsed, "disk cache": cached} {
					name := fmt.Sprintf("old %d full %q %s %s", oldLayout, tt.fullLayout, l.name, source)
					if got, err := Render("abcdefgh", font, l.opts...); err != nil || got != l.want {
						t.Errorf("%s LTR:\n got %q, error %v\nwant %q", name, got, err, l.want)
					}
					want := l.want
					if want == universal {
						want = universalRTL
					}
					if got, err := Render("hgfedcba", font, append(l.opts, WithPrintDirection(1))...); err != nil || got != want {
						t.Errorf("%s RTL:\n got %q, error %v\nwant %q", name, got, err, want)
					}
				}
			}
		}
	}
}

// Rows that end before the overlap used to be padded with NUL characters.
func TestUnevenGlyphsLeaveNoGap(t *testing.T) {
	font, err := ParseFontBytes(writeFont("flf2a$ 2 1 10 0 0 0 128", 2, map[rune][]string{
		'a': {"xxxx", ""}, 'b': {"  y", "yyy"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	// From the reference figlet 2.2.5 with the same font: the second row of
	// b lies wholly in the overlap, past the end of a's, and is lost.
	for _, text := range []string{"ab", "abb"} {
		if got, err := Render(text, font); err != nil || got != "xxxy\n" {
			t.Errorf("%s: got %q, error %v; want %q", text, got, err, "xxxy\n")
		}
	}
}

func TestNoNULInOutput(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	randomRow := func(alphabet string) string {
		row := make([]byte, rng.Intn(7))
		for i := range row {
			row[i] = alphabet[rng.Intn(len(alphabet))]
		}
		return string(row)
	}

	for _, alphabet := range []string{"  xy/\\|_$()", "  xy\x00"} {
		for range 500 {
			height := 1 + rng.Intn(4)
			glyphs := make(map[rune][]string)
			for _, r := range "ab " {
				for range height {
					glyphs[r] = append(glyphs[r], randomRow(alphabet))
				}
			}
			header := fmt.Sprintf("flf2a$ %d 1 10 0 0 0 %d", height, rng.Intn(256))
			font, err := ParseFontBytes(writeFont(header, height, glyphs))
			if err != nil {
				t.Fatal(err)
			}

			for _, layout := range []Option{WithLayout(font.Layout), WithLayout(FitKerning), WithLayout(FitSmushing)} {
				for dir := range 2 {
					got, err := Render("ab ba\nbab", font, layout, WithPrintDirection(dir), WithWidth(5+rng.Intn(30)))
					if err != nil {
						t.Fatal(err)
					}
					if strings.Contains(got, "\x00") {
						t.Fatalf("%q %q dir %d: got %q", header, glyphs, dir, got)
					}
				}
			}
		}
	}
}
