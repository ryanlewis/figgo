package figgo

import "testing"

// The expected output in this file comes from figlet 2.2.5, run with -R.

func TestRTLKeepsTrailingBlanks(t *testing.T) {
	font, err := ParseFontBytes(writeFont("flf2a$ 1 1 10 0 0 0 0", 1, map[rune][]string{
		'a': {"a  "}, 'b': {"b "}, 'c': {"c"},
	}))
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		layout Layout
		width  int
		want   string
	}{
		{"full width", FitFullWidth, 12, "     cb a  "},
		{"kerning", FitKerning, 12, "      cba  "},
		{"kerning, exact width", FitKerning, 6, "cba  "},
		// The blanks count towards the width.
		{"kerning, one column short", FitKerning, 5, "ba  \n   c"},
		{"smushing", FitSmushing, 12, "       cb  "},
		{"smushing, exact width", FitSmushing, 5, "cb  "},
		{"smushing with a rule", FitSmushing | RuleEqualChar, 12, "      cba  "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Render("abc", font, WithLayout(tt.layout), WithPrintDirection(1), WithWidth(tt.width))
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRTLUnevenRows(t *testing.T) {
	short := map[rune][]string{'a': {"aaa", "a"}, 'b': {"bbb", "b"}, 'c': {"ccc", "c"}}
	long := map[rune][]string{'a': {"a", "aaa"}, 'b': {"b", "bbb"}, 'c': {"c", "ccc"}}
	blank := map[rune][]string{'a': {"  a", "  "}, 'b': {"bb", "bbx"}, 'c': {"", ""}}
	mixed := map[rune][]string{'a': {"aa ", "a"}, 'b': {"bbb", " b"}, 'c': {"ccc", ""}}

	tests := []struct {
		name   string
		glyphs map[rune][]string
		layout Layout
		want   string
	}{
		{"short row, full width", short, FitFullWidth, "  cccbbbaaa\n        cba"},
		{"short row, kerning", short, FitKerning, "  cccbbbaaa\n        cba"},
		{"short row, smushing", short, FitSmushing, "    cccbbaa\n          c"},
		{"long row, full width", long, FitFullWidth, "        cba\n  cccbbbaaa"},
		{"long row over a blank one", blank, FitKerning, "       bb a\n       bbx "},
		{"mixed rows, full width", mixed, FitFullWidth, "  cccbbbaa \n         ba"},
		{"mixed rows, kerning", mixed, FitKerning, "  cccbbbaa \n         ba"},
		{"mixed rows, smushing", mixed, FitSmushing, "    cccbba \n          b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			font, err := ParseFontBytes(writeFont("flf2a$ 2 1 10 0 0 0 0", 2, tt.glyphs))
			if err != nil {
				t.Fatal(err)
			}
			got, err := Render("abc", font, WithLayout(tt.layout), WithPrintDirection(1), WithWidth(12))
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// A character wider than the line shows its right-hand side.
func TestRTLOversizedCharacter(t *testing.T) {
	font, err := ParseFontBytes(writeFont("flf2a$ 1 1 10 0 0 0 0", 1, map[rune][]string{'a': {"abc"}}))
	if err != nil {
		t.Fatal(err)
	}
	for width, want := range map[int]string{2: "c", 3: "bc", 4: "abc"} {
		got, err := Render("a", font, WithPrintDirection(1), WithWidth(width))
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("width %d: got %q, want %q", width, got, want)
		}
	}
}

// figlet cannot trim, so this goes by what WithTrimWhitespace promises.
func TestRTLTrimsBlankRows(t *testing.T) {
	font, err := ParseFontBytes(writeFont("flf2a$ 3 1 10 0 0 0 0", 3, map[rune][]string{
		'a': {"   ", " a ", ""},
	}))
	if err != nil {
		t.Fatal(err)
	}
	for trim, want := range map[bool]string{
		false: "       \n  a  a \n       ",
		true:  "\n  a  a\n",
	} {
		got, err := Render("aa", font, WithPrintDirection(1), WithWidth(8), WithTrimWhitespace(trim))
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("trim %v: got %q, want %q", trim, got, want)
		}
	}
}
