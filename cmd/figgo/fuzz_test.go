package main

import (
	"fmt"
	"regexp"
	"testing"
	"unicode/utf8"
)

// runeNotation matches the formats parseUnknownRune documents for values longer
// than one character.
var runeNotation = regexp.MustCompile(
	`^(\\u[0-9a-fA-F]{4}|\\U[0-9a-fA-F]{8}|[uU]\+[0-9a-fA-F]+|0[xX][0-9a-fA-F]+|[0-9]+)$`)

// FuzzParseUnknownRune checks that only the documented formats are accepted, and
// that an accepted rune parses back from every one of them.
func FuzzParseUnknownRune(f *testing.F) {
	for _, s := range []string{
		"", "*", "5", "é", "世", "\xff", "ab", "63", "0x3F", "0X3f", "U+003F", "u+1F600",
		`\u003F`, `\U0001F600`, `\u3F`, "U+D800", "0x110000", "55296", "-63", "99999999999", "U+", "0x",
		"+63", "+0", "-0", "0x+3f", "U++3F", `\u+03F`, `\U+000003F`,
	} {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, s string) {
		r, err := parseUnknownRune(s)
		single := utf8.RuneCountInString(s) == 1
		if err != nil {
			if single {
				t.Errorf("parseUnknownRune(%q) = %v, want the character itself", s, err)
			}
			return
		}

		if !utf8.ValidRune(r) {
			t.Errorf("parseUnknownRune(%q) = %#x, which is not a valid rune", s, r)
		}
		if single {
			if want, _ := utf8.DecodeRuneInString(s); r != want {
				t.Errorf("parseUnknownRune(%q) = %q, want %q", s, r, want)
			}
		} else if !runeNotation.MatchString(s) {
			t.Errorf("parseUnknownRune(%q) = %q, want an error for an undocumented format", s, r)
		}

		forms := []string{string(r), fmt.Sprintf("U+%04X", r), fmt.Sprintf("0x%x", r), fmt.Sprintf(`\U%08X`, r)}
		if r > 9 { // a single digit stands for itself
			forms = append(forms, fmt.Sprintf("%d", r))
		}
		for _, form := range forms {
			if got, err := parseUnknownRune(form); err != nil || got != r {
				t.Errorf("parseUnknownRune(%q) = %q, %v, want %q", form, got, err, r)
			}
		}
	})
}
