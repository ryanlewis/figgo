package debug

// Smushing mode constants (matching renderer/types.go)
const (
	smSmush     = 128
	smKern      = 64
	smEqual     = 1
	smLowline   = 2
	smHierarchy = 4
	smPair      = 8
	smBigX      = 16
	smHardblank = 32
)

// FormatSmushRules returns human-readable names for the active smush rules.
func FormatSmushRules(smushMode int) []string {
	var rules []string

	if smushMode&smSmush != 0 {
		rules = append(rules, "SMSmush")
	}
	if smushMode&smKern != 0 {
		rules = append(rules, "SMKern")
	}
	if smushMode&smEqual != 0 {
		rules = append(rules, "Equal")
	}
	if smushMode&smLowline != 0 {
		rules = append(rules, "Lowline")
	}
	if smushMode&smHierarchy != 0 {
		rules = append(rules, "Hierarchy")
	}
	if smushMode&smPair != 0 {
		rules = append(rules, "Pair")
	}
	if smushMode&smBigX != 0 {
		rules = append(rules, "BigX")
	}
	if smushMode&smHardblank != 0 {
		rules = append(rules, "Hardblank")
	}

	if len(rules) == 0 {
		return []string{"None"}
	}
	return rules
}

// ClassifySmushRule returns the name of the rule that produced the given result.
// This analyzes the input characters and result to determine which rule was applied.
func ClassifySmushRule(lch, rch, result, hardblank rune, smushMode int) string {
	// Handle spaces first (always combine)
	if lch == ' ' || rch == ' ' {
		return "space"
	}

	// If not in smushing mode, no rule applies
	if smushMode&smSmush == 0 {
		return "kerning"
	}

	// Universal smushing (no specific rules set)
	if smushMode&63 == 0 {
		return "universal"
	}

	// Check controlled rules in order of precedence

	// Rule 6: Hardblank smushing. No other rule applies to a hardblank.
	if lch == hardblank || rch == hardblank {
		if smushMode&smHardblank != 0 && lch == rch {
			return "hardblank"
		}
		return "unknown"
	}

	// Rule 1: Equal character smushing
	if smushMode&smEqual != 0 && lch == rch {
		return "equal"
	}

	// Rule 2: Underscore smushing
	if smushMode&smLowline != 0 && isUnderscoreSmush(lch, rch) {
		return "underscore"
	}

	// Rule 3: Hierarchy smushing
	if smushMode&smHierarchy != 0 {
		if isHierarchySmush(lch, rch, result) {
			return "hierarchy"
		}
	}

	// Rule 4: Opposite pair smushing
	if smushMode&smPair != 0 {
		if result == '|' && isPairSmush(lch, rch) {
			return "pair"
		}
	}

	// Rule 5: Big X smushing
	if smushMode&smBigX != 0 {
		if isBigXSmush(lch, rch, result) {
			return "bigx"
		}
	}

	// Unknown or no match
	return "unknown"
}

// isUnderscoreSmush checks if one character is an underscore and the other a border character.
func isUnderscoreSmush(lch, rch rune) bool {
	return lch == '_' && isUnderscoreBorder(rch) || rch == '_' && isUnderscoreBorder(lch)
}

// isUnderscoreBorder checks if a character is a border character for underscore smushing.
func isUnderscoreBorder(r rune) bool {
	switch r {
	case '|', '/', '\\', '[', ']', '{', '}', '(', ')', '<', '>':
		return true
	}
	return false
}

// hierarchyClass returns the hierarchy class for a rune, or -1 if not a hierarchy character.
// Classes are numbered in the order the FIGfont spec lists them, from 0 ('|') to 5 ('<>').
func hierarchyClass(r rune) int {
	switch r {
	case '|':
		return 0
	case '/', '\\':
		return 1
	case '[', ']':
		return 2
	case '{', '}':
		return 3
	case '(', ')':
		return 4
	case '<', '>':
		return 5
	default:
		return -1
	}
}

// isHierarchySmush checks if the result follows hierarchy smushing rules:
// of two characters from different classes, the one from the later class is kept.
func isHierarchySmush(lch, rch, result rune) bool {
	lClass := hierarchyClass(lch)
	rClass := hierarchyClass(rch)
	if lClass < 0 || rClass < 0 || lClass == rClass {
		return false
	}
	if lClass > rClass {
		return result == lch
	}
	return result == rch
}

// isPairSmush checks if the characters form an opposite pair.
func isPairSmush(lch, rch rune) bool {
	// Opposite pairs that become '|'
	pairs := [][2]rune{
		{'[', ']'}, {']', '['},
		{'{', '}'}, {'}', '{'},
		{'(', ')'}, {')', '('},
	}
	for _, p := range pairs {
		if lch == p[0] && rch == p[1] {
			return true
		}
	}
	return false
}

// isBigXSmush checks if the result follows Big X smushing rules.
func isBigXSmush(lch, rch, result rune) bool {
	// /\ → |
	if lch == '/' && rch == '\\' && result == '|' {
		return true
	}
	// \/ → Y
	if lch == '\\' && rch == '/' && result == 'Y' {
		return true
	}
	// >< → X
	if lch == '>' && rch == '<' && result == 'X' {
		return true
	}
	return false
}
