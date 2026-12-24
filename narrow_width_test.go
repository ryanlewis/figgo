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
