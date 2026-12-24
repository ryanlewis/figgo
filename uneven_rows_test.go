package figgo

import "testing"

type unevenCase struct {
	text     string
	width    int
	ltr, rtl string
}

// checkUneven renders each case at full width in both directions. The expected
// output is that of figlet 2.2.5, built with larger line buffers because rows
// longer than the width overrun its own.
func checkUneven(t *testing.T, glyphs map[rune][]string, tests []unevenCase) {
	t.Helper()
	font, err := ParseFontBytes(writeFont("flf2a$ 2 1 10 -1 0", 2, glyphs))
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range tests {
		for dir, want := range []string{tt.ltr, tt.rtl} {
			got, err := Render(tt.text, font, WithPrintDirection(dir), WithWidth(tt.width))
			if err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("%q, width %d, direction %d: got %q, want %q", tt.text, tt.width, dir, got, want)
			}
		}
	}
}

// Lines wrap by the first row, so other rows can be longer than the width.
func TestLongRowsEndAtWidth(t *testing.T) {
	checkUneven(t, map[rune][]string{'a': {"a", "xyz"}}, []unevenCase{
		{"aa", 8, "aa\nxyzxyz", "     aa\n xyzxyz"},
		{"aa", 7, "aa\nxyzxyz", "    aa\nxyzxyz"},
		{"aa", 6, "aa\nxyzxy", "   aa\nxyzxy"},
		{"aa", 3, "aa\nxy", "aa\nxy"},
		{"aa", 2, "a\nx\na\nx", "a\nx\na\nx"},
	})
}
