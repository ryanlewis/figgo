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
