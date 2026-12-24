package renderer

import (
	"testing"

	"github.com/ryanlewis/figgo/internal/debug"
)

// TestSmushDecisionRuleNames checks that the rule named in the debug trace is
// the one smush applied, for every pair of printable ASCII characters, every
// rule combination and both directions. Two hardblanks are left out, because
// the trace is not told which character is the hardblank.
func TestSmushDecisionRuleNames(t *testing.T) {
	const hardblank = '$'
	ruleNames := map[int]string{
		SMEqual:     "equal",
		SMLowline:   "underscore",
		SMHierarchy: "hierarchy",
		SMPair:      "pair",
		SMBigX:      "bigx",
	}

	smush := func(lch, rch rune, mode, right2left int) rune {
		state := &renderState{
			smushMode: mode, right2left: right2left, hardblank: hardblank,
			previousCharWidth: 2, currentCharWidth: 2,
		}
		return state.smush(lch, rch)
	}

	// wantRule finds the rule by trying each on its own. No two rules cover the
	// same pair, so the order they are tried in does not matter.
	wantRule := func(lch, rch, result rune, rules, right2left int) string {
		if lch == ' ' || rch == ' ' {
			return "space"
		}
		if rules == 0 {
			return "universal"
		}
		var names []string
		for rule, name := range ruleNames {
			if rules&rule != 0 && smush(lch, rch, SMSmush|rule, right2left) == result {
				names = append(names, name)
			}
		}
		if len(names) != 1 {
			t.Fatalf("%q + %q with rules %d: rules %q give %q, want exactly one", lch, rch, rules, names, result)
		}
		return names[0]
	}

	for lch := ' '; lch <= '~'; lch++ {
		for rch := ' '; rch <= '~'; rch++ {
			if lch == hardblank && rch == hardblank {
				continue
			}
			for rules := 0; rules < 64; rules++ {
				for right2left := 0; right2left <= 1; right2left++ {
					result := smush(lch, rch, SMSmush|rules, right2left)
					if result == 0 {
						continue // not smushed, so nothing is traced
					}
					want := wantRule(lch, rch, result, rules, right2left)
					got := debug.ClassifySmushRule(lch, rch, result, SMSmush|rules)
					if got != want {
						t.Fatalf("%q + %q = %q with rules %d: trace says %q, want %q", lch, rch, result, rules, got, want)
					}
				}
			}
		}
	}
}
