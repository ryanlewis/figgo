# Figgo — Spec Compliance Guide

This document is the **source of truth** for how Figgo interprets **FIGfont v2** and maps font header data to Figgo's runtime `Layout` flags and rendering behavior. When a PR claims "spec compliant," reviewers should validate it against this page.

**Status**: Figgo reads the characters that FIGfont v2 requires and renders them horizontally, as figlet 2.2.5 does. [Section 11](#11-known-deviations) lists what differs.

---

## 1) Purpose & Scope

* Covers **horizontal** rendering only: fitting modes, smushing rules, print direction, and hardblank handling.
* Defines how to read FIGfont headers and normalize layout information.
* Describes the golden tests and gives a **review checklist** for compliance.

---

## 2) Parsed Header Fields

* Signature & version (expects `flf2a`‑style header)
* **Hardblank** character
* **Height**, **Baseline**, **MaxLen**
* **OldLayout** (legacy) and **FullLayout** (bitmask)
* **PrintDirection** (0 = LTR, 1 = RTL)
* **CommentLines**
* Glyph blocks for ASCII 32–126 plus German characters 196, 214, 220, 228, 246, 252, 223, which are all that the spec requires

---

## 3) Layout Normalization

Figgo normalizes FIGfont layout data into a single `Layout` bitmask used at render time. The normalization process handles both `OldLayout` and `FullLayout` with proper precedence as per FIGfont v2 specification.

### 3.1 OldLayout → Layout

Valid range: `-1..63`
* **`-1`** → Horizontal **Full width** (no overlap)
* **`0..63`** → Horizontal layout modes encoded as follows:
  * **`0`** → Horizontal **Fitting** (kerning - minimal spacing without character overlap)
  * **`1..63`** → Horizontal **Smushing** with controlled rules:
    * Bits 0-4 encode smushing rules 1-5 respectively
    * Bit 5 is not a rule here, as in figlet: `63` means rules 1-5, and `32` means universal smushing
    * Example: `3` = bits 0+1 = rules 1+2 enabled

Invalid values (`< -1` or `> 63`) produce an error.

### 3.2 FullLayout → Layout

The spec allows `0..32767`. Like figlet, Figgo does not check the range and reads only the bits below.

#### Horizontal Layout (bits 0-7):
* **Bits 0-5** — Smushing rules:
  * Bit 0 → `RuleEqualChar`
  * Bit 1 → `RuleUnderscore`
  * Bit 2 → `RuleHierarchy`
  * Bit 3 → `RuleOppositePair`
  * Bit 4 → `RuleBigX`
  * Bit 5 → `RuleHardblank`
* **Bit 6** — Horizontal fitting → `FitKerning`
* **Bit 7** — Horizontal smushing → `FitSmushing`

#### Vertical Layout (bits 8-14):
* **Bits 8-12** — Vertical smushing rules 1-5
* **Bit 13** — Vertical fitting
* **Bit 14** — Vertical smushing

#### Layout Mode Determination:
* **Universal smushing**: Smushing bit set (7 or 14) with NO rule bits for that axis
* **Controlled smushing**: Smushing bit set with rule bits
* **Fitting/Kerning**: Fitting bit set (6 or 13)
* **Full width/height**: No mode bits set (default)

### 3.3 Precedence Rules

* If `FullLayout` is present in the header (tracked via field count), it **completely overrides** `OldLayout`
* If `FullLayout` is absent, derive horizontal layout from `OldLayout`; vertical defaults to full height
* `FullLayout = 0` with presence flag set means full width/height (different from absent)

### 3.4 Implementation Details

The normalization is implemented via:
```go
func NormalizeLayoutFromHeader(oldLayout int, fullLayout int, fullLayoutSet bool) (NormalizedLayout, error)
```

This function:
1. Returns an error if `OldLayout` is outside -1..63
2. Applies precedence rules based on `fullLayoutSet`
3. Returns a `NormalizedLayout` struct with separate horizontal/vertical modes and rules
4. Converts to the simplified `Layout` bitmask for rendering via `ToLayout()`

---

## 4) Validation Rules

* Exactly **one** fitting mode must be active at render time.

  * Both `FitKerning` **and** `FitSmushing` set → **`ErrLayoutConflict`**.
  * Neither set → **`FitFullWidth`**.
* **Rule bits only have effect when `FitSmushing` is active**. With `FitKerning`/`FitFullWidth`, rule bits are ignored.
* It is valid to have `FitSmushing` with **no rule bits** set → **universal smushing only**.

---

## 5) Controlled Smushing Rule Precedence (Horizontal)

When smushing is active and an overlap column is considered, apply rules **in order**:

### Rule 1: Equal Character
Identical non‑space, non‑hardblank characters merge into one.
```
Left: "H"    Right: "H"    Result: "H"
Left: "#"    Right: "#"    Result: "#"
Left: "@"    Right: "@"    Result: "@"
```
**Note**: Hardblanks do NOT smush under this rule - they only smush via Rule 6.

### Rule 2: Underscore
`_` merges with border characters (`|/\\[]{}()<>`), keeping the border char.
```
Left: "_"    Right: "|"    Result: "|"
Left: "|"    Right: "_"    Result: "|"
Left: "_"    Right: "/"    Result: "/"
Left: "_"    Right: "["    Result: "["
```

### Rule 3: Hierarchy
Classes, in order: `|`, `/\`, `[]`, `{}`, `()`, `<>`. When two characters are from different classes, the one from the **later** class wins.
```
Left: "/"    Right: "|"    Result: "/"  (/ beats |)
Left: "["    Right: "/"    Result: "["  ([ beats /)
Left: "{"    Right: "]"    Result: "{"  ({ beats ])
Left: "("    Right: "}"    Result: "("  (( beats })
```

### Rule 4: Opposite Pairs
Matching bracket pairs merge into `|`.
```
Left: "["    Right: "]"    Result: "|"
Left: "{"    Right: "}"    Result: "|"
Left: "("    Right: ")"    Result: "|"
```

### Rule 5: Big‑X
Diagonal pairs form specific patterns per FIGfont v2 spec.
```
Left: "/"    Right: "\\"   Result: "|"  (/\ → |)
Left: "\\"   Right: "/"    Result: "Y"  (\/ → Y)
Left: ">"    Right: "<"    Result: "X"  (>< → X)
```

### Rule 6: Hardblank
Two hardblanks merge into one (replaced with space at final output).
```
Left: "$"    Right: "$"    Result: "$"  (if $ is hardblank)
```

### Universal Smushing
Universal smushing only applies when smushing is enabled but **NO controlled rules are defined** (bits 0-5 all clear):
- The later character **overrides** the earlier one at overlapping positions: the right one in left-to-right text, the left one in right-to-left text
- Visible characters always override spaces and hardblanks
- When controlled rules ARE defined but no rule matches at a position, fall back to **kerning** (no smush)

---

## 6) Overlap Selection Algorithm

For each new glyph, Figgo works out how far it can move into the line, row by row:

1. Count the blanks between the last visible character of the line and the first visible character of the glyph. This is the kerning distance of the row.
2. If the two characters that then touch can be smushed, by a controlled rule or by universal smushing, add one.
3. The **smallest** result of all rows is the overlap for the whole glyph.

So in each row at most one pair of visible characters merges. Nothing smushes if either glyph is less than two columns wide.

---

## 7) Hardblank Handling

* Treat the hardblank as a **non‑space** during collision checks.
* After final composition, **replace all hardblanks with spaces** in the rendered output.

---

## 8) Print Direction

* Default to the font's `PrintDirection` (0 = LTR, 1 = RTL). Allow user override via `WithPrintDirection`.
* For RTL, compose glyphs right‑to‑left; rule precedence remains unchanged for per‑column decisions.

---

## 9) Unknown Rune Handling

A rune that the font does not have is an error in the library, unless the caller gives a replacement with `WithUnknownRune(r rune)`. If the font does not have the replacement either, it is still an error.

The CLI replaces such runes with `?`. The flag `-u, --unknown-rune <rune>` sets another replacement.

### CLI Flag Formats

The `-u, --unknown-rune` flag accepts:
* Literal character: `*`, `?`
* Escaped Unicode: `\uXXXX`, `\UXXXXXXXX`
* Unicode notation: `U+XXXX`
* Decimal: `63`
* Hexadecimal: `0x3F`

---

## 10) Golden Tests

* `testdata/goldens`: the fonts `standard`, `slant`, `small` and `big`, in four layouts (the font's own, full‑width, kerning, smushing), with the 12 samples in `cmd/generate-goldens`.
* `testdata/goldens-compat`: three samples for each of 376 community fonts, in the font's own layout.

---

## 11) Known Deviations

Fonts:

* Code‑tagged characters are not read, so a font has at most the 102 required characters.
* The vertical layout is read but not used, as in figlet.
* A font file that is not valid UTF‑8 is read as CP437. In a Latin‑1 font, drawings with characters outside ASCII come out wrong.
* `OldLayout` outside -1..63 is an error. figlet accepts it.
* The header must start with `flf2a`. figlet accepts any character in place of the `a`.

Text:

* Text is UTF‑8. figlet reads single bytes, unless told otherwise with a control file.
* Blank lines in the text are dropped. figlet prints them.
* `\r`, `\v` and `\f` are ignored. figlet starts a new line.
* DEL (127) is an unsupported rune. figlet ignores it.
* For a character that the font does not have, figlet draws the font's "missing character" (code 0), or nothing. See section 9 for Figgo.

Add an entry here when the implementation diverges from figlet.

---

## 12) PR Review Checklist (Plain Bullets)

* Header parsing matches this page (unit tests included)
* OldLayout → Layout normalization covered by tests (range validation, mode conversion)
* FullLayout bit mapping covered by tests
* FullLayout presence tracking via field count implemented
* Precedence rules tested (FullLayout overrides OldLayout when present)
* Universal vs controlled smushing distinction tested
* Controlled smushing precedence verified with targeted glyph‑pair tests
* Goldens regenerated with `go run ./cmd/generate-goldens` and committed
* CI compares Figgo output byte‑for‑byte to goldens (fails on drift)
* No hardblank leakage in final output; replacement verified
* RTL (`PrintDirection=1`) behavior verified (font default + override)
* Unknown‑rune policy exercised (replacement char configurable)
* Docs updated (this page + PRD + fonts licensing)

---
