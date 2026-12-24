package figgo

import "testing"

// The expected output in this file comes from figlet 2.2.5, run with -L and -R.

// At a width of 1 no glyph fits, and each one is drawn in full on its own line.
func TestWidthOfOne(t *testing.T) {
	checkUneven(t, map[rune][]string{'a': {"ab", "xyz"}, 'b': {"c", "d"}, 'e': {"", "xx"}, ' ': {" ", "  "}}, []unevenCase{
		{"a b", 1, "ab\nxyz\nc\nd", "ab\nxyz\nc\nd"},
		{"ab\na", 1, "ab\nxyz\nc\nd\nab\nxyz", "ab\nxyz\nc\nd\nab\nxyz"},
		{"ae\n", 1, "ab\nxyz\n\nxx", "ab\nxyz\n\nxx"},
	})
}

// Right to left, figlet can lose whole glyphs when a row is longer than the
// first one. figgo keeps them, so the wants here are its own output.
func TestRTLLongRow(t *testing.T) {
	tests := []struct {
		a, b  []string
		width int
		want  string
	}{
		{[]string{"aaa", "xyzw", "   "}, []string{"bbb", "stuv", "   "}, 10, "   bbbaaa\n stuvxyzw\n         "},
		// The first row fits, so the line does not wrap and the long row is cut.
		{[]string{"aaa", "xyzw", "   "}, []string{"bbb", "stuv", "   "}, 7, "bbbaaa\nstuvxy\n      "},
		{[]string{"aaa", "c", "bbbb", "    d"}, []string{"aaaa", "c", "bbbbbb", "d"}, 6, "  aaa\n    c\n bbbb\n    d\n aaaa\n    c\nbbbbb\n    d"},
	}
	for _, tt := range tests {
		font := &Font{Height: len(tt.a), Hardblank: '$', glyphs: map[rune][]string{'a': tt.a, 'b': tt.b}}
		got, err := Render("ab", font, WithLayout(FitKerning), WithPrintDirection(1), WithWidth(tt.width))
		if err != nil {
			t.Fatal(err)
		}
		if got != tt.want {
			t.Errorf("width %d: got %q, want %q", tt.width, got, tt.want)
		}
	}
}
