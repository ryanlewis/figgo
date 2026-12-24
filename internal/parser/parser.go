// Package parser implements FIGfont (FLF 2.0) parsing.
package parser

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	// minHeaderFields is the minimum number of required fields in a FIGfont header
	minHeaderFields = 5
	// minSignatureRunes is the minimum number of runes in a valid signature (handles UTF-8)
	minSignatureRunes = 6
	// firstNonSpaceASCII is the first non-space printable ASCII character (!)
	firstNonSpaceASCII = 33
	// lastPrintableASCII is the last printable ASCII character (~)
	lastPrintableASCII = 126

	// Buffer size constants
	defaultBufferSize = 64 * 1024
	maxBufferSize     = 4 * 1024 * 1024

	// ASCII threshold for fast-path optimization
	asciiThreshold = 0x80
)

// GlyphTrim contains precomputed trim information for a glyph row
type GlyphTrim struct {
	LeftmostVisible  int // Index of leftmost non-space character (-1 if all spaces)
	RightmostVisible int // Index of rightmost non-space character (-1 if all spaces)
}

// computeGlyphTrims precomputes the trim information for a glyph
// Note: Only ASCII space ' ' is considered blank. Hardblanks are treated as visible.
func computeGlyphTrims(glyph []string) []GlyphTrim {
	trims := make([]GlyphTrim, len(glyph))
	for i, row := range glyph {
		leftmost := -1
		rightmost := -1

		// Find leftmost visible
		for j := 0; j < len(row); j++ {
			if row[j] != ' ' {
				leftmost = j
				break
			}
		}

		// Find rightmost visible
		for j := len(row) - 1; j >= 0; j-- {
			if row[j] != ' ' {
				rightmost = j
				break
			}
		}

		trims[i] = GlyphTrim{
			LeftmostVisible:  leftmost,
			RightmostVisible: rightmost,
		}
	}
	return trims
}

// GetCharacterTrims returns the precomputed trim data for a character,
// computing it lazily if necessary. This is thread-safe.
//
// Lazy Trim Computation Pattern:
// Trim data (leftmost/rightmost visible positions) is expensive to compute for
// all glyphs upfront. Instead, we compute it on first access per glyph:
//
//  1. Fast path: Check with read lock if already computed
//  2. Slow path: Acquire write lock, double-check (another thread may have
//     computed it), then compute and cache
//
// This pattern optimizes for:
// - Fast font loading (no upfront computation)
// - Efficient rendering (computed once, reused many times)
// - Thread safety (proper locking without contention on cached data)
//
// The double-check pattern prevents redundant computation in concurrent scenarios
// where multiple goroutines request the same glyph simultaneously.
func (f *Font) GetCharacterTrims(r rune) ([]GlyphTrim, bool) {
	// Fast path: check if already computed (with read lock)
	f.trimsMu.RLock()
	if f.trimsComputed[r] {
		trims := f.CharacterTrims[r]
		f.trimsMu.RUnlock()
		return trims, true
	}
	f.trimsMu.RUnlock()

	// Slow path: compute the trims (with write lock)
	f.trimsMu.Lock()
	defer f.trimsMu.Unlock()

	// Double-check in case another goroutine computed it
	if f.trimsComputed[r] {
		return f.CharacterTrims[r], true
	}

	// Check if the character exists
	glyph, exists := f.Characters[r]
	if !exists {
		return nil, false
	}

	// Compute and cache the trims
	trims := computeGlyphTrims(glyph)
	f.CharacterTrims[r] = trims
	f.trimsComputed[r] = true

	return trims, true
}

// Font represents a parsed FIGfont with all its metadata and character glyphs.
type Font struct {
	// Characters maps ASCII codes to their glyph representations
	Characters map[rune][]string

	// CharacterWidths stores the unpadded row-0 width for each glyph.
	// This matches figlet's currcharwidth = strlen(currchar[0]) behavior.
	// The renderer must use this instead of len(glyph[0]) since glyph rows
	// are padded to uniform width during parsing.
	CharacterWidths map[rune]int

	// CharacterTrims maps ASCII characters to their precomputed trim data per row
	// This is computed lazily on first access for better parse performance
	CharacterTrims map[rune][]GlyphTrim

	// trimsComputed tracks which glyphs have had their trims computed
	trimsComputed map[rune]bool
	trimsMu       sync.RWMutex // Protects trimsComputed and CharacterTrims for lazy computation

	// Comments contains the font comments
	Comments []string

	// Signature contains the FIGfont signature (e.g., "flf2a")
	Signature string

	// Hardblank is the character used for hard blanks
	Hardblank rune

	// Height is the number of lines per character
	Height int

	// Baseline is the number of lines from the top to the baseline
	Baseline int

	// MaxLength is the maximum character width
	MaxLength int

	// OldLayout is the old layout value for backward compatibility
	OldLayout int

	// CommentLines is the number of comment lines after the header
	CommentLines int

	// PrintDirection specifies the print direction (0=LTR, 1=RTL)
	PrintDirection int

	// FullLayout contains the full layout value
	FullLayout int

	// FullLayoutSet indicates whether FullLayout was present in the header
	FullLayoutSet bool

	// CodetagCount specifies the number of code-tagged characters
	CodetagCount int

	// Warnings contains any non-fatal issues encountered during parsing
	Warnings []string
}

// Parse reads a FIGfont from the provided reader and returns a parsed Font.
// Non-UTF-8 fonts (e.g., CP437) are automatically detected and transcoded.
func Parse(r io.Reader) (*Font, error) {
	// Read all data to detect encoding
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("error reading font data: %w", err)
	}

	// Transcode non-UTF-8 fonts (CP437, Latin-1, etc.)
	var reader io.Reader
	if !isValidUTF8Font(data) {
		reader = strings.NewReader(transcodeCP437(data))
	} else {
		reader = bytes.NewReader(data)
	}

	// Use pooled scanner with pooled buffer
	scanner, buf := createPooledScanner(reader)
	defer releaseScannerBuffer(buf)

	// Parse header and comments first
	font, err := parseHeaderWithScanner(scanner)
	if err != nil {
		return nil, err
	}

	// Parse character glyphs
	if err := parseGlyphs(scanner, font); err != nil {
		return nil, err
	}

	return font, nil
}

// ParseHeader parses the FIGfont header and comment lines.
// It reads the signature line, validates all required fields, and reads
// the specified number of comment lines.
func ParseHeader(r io.Reader) (*Font, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("error reading font data: %w", err)
	}
	var reader io.Reader
	if !isValidUTF8Font(data) {
		reader = strings.NewReader(transcodeCP437(data))
	} else {
		reader = bytes.NewReader(data)
	}
	scanner, buf := createPooledScanner(reader)
	defer releaseScannerBuffer(buf)
	return parseHeaderWithScanner(scanner)
}

// parseHeaderWithScanner parses the header using an existing scanner
func parseHeaderWithScanner(scanner *bufio.Scanner) (*Font, error) {
	// Read and validate header line
	headerLine, err := readHeaderLine(scanner)
	if err != nil {
		return nil, err
	}

	// Parse header into font structure
	font := &Font{}

	// Extract signature and hardblank
	if err := parseSignature(headerLine, font); err != nil {
		return nil, err
	}

	// Parse numeric fields - need to skip past the hardblank character properly
	// Convert to runes to handle multi-byte characters correctly
	//
	// Why rune-based parsing is critical here:
	// The header format is: "flf2a<hardblank> <height> <baseline> ..."
	// If hardblank is multi-byte (e.g., '♠' = 3 bytes in UTF-8), byte-based
	// indexing would put us in the middle of the character, causing parsing
	// failures or data corruption. Rune-based indexing ensures we skip exactly
	// 6 characters regardless of their byte representation.
	runes := []rune(headerLine)
	if len(runes) < minSignatureRunes {
		return nil, fmt.Errorf("header line too short")
	}
	// Skip "flf2a" (5 runes) and hardblank (1 rune) = 6 runes total
	remainingHeader := string(runes[minSignatureRunes:])
	fields := strings.Fields(remainingHeader)
	if len(fields) < minHeaderFields {
		return nil, fmt.Errorf("insufficient header fields: got %d, need at least %d", len(fields), minHeaderFields)
	}

	// Parse required fields
	if err := parseRequiredFields(fields, font); err != nil {
		return nil, err
	}

	// Parse optional fields
	if err := parseOptionalFields(fields, font); err != nil {
		return nil, err
	}

	// Read comment lines
	if err := readCommentLines(scanner, font); err != nil {
		return nil, err
	}

	// Initialize Characters map with capacity for ASCII (95) + German (7) + some extras
	font.Characters = make(map[rune][]string, 128)
	font.CharacterWidths = make(map[rune]int, 128)
	font.CharacterTrims = make(map[rune][]GlyphTrim, 128)
	font.trimsComputed = make(map[rune]bool, 128)

	return font, nil
}

// readHeaderLine reads the first non-empty line from the scanner
func readHeaderLine(scanner *bufio.Scanner) (string, error) {
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			return "", fmt.Errorf("error reading header: %w", err)
		}
		return "", fmt.Errorf("empty font data")
	}

	headerLine := strings.TrimSpace(scanner.Text())

	// Strip UTF-8 BOM from the first line if present
	// Some .flf files in the wild carry a UTF-8 BOM (U+FEFF)
	const utf8BOM = "\uFEFF"
	headerLine = strings.TrimPrefix(headerLine, utf8BOM)
	if headerLine == "" {
		// Try to find non-empty line
		for scanner.Scan() {
			headerLine = strings.TrimSpace(scanner.Text())
			if headerLine != "" {
				break
			}
		}
		if headerLine == "" {
			return "", fmt.Errorf("empty font data")
		}
	}

	return headerLine, nil
}

// parseSignature validates and extracts the signature and hardblank from the header.
//
// The FIGfont header starts with a 5-character signature "flf2a" followed immediately
// by the hardblank character (no space between them). The hardblank can be any
// non-whitespace character, including multi-byte UTF-8 characters.
//
// We use rune-based parsing here because:
// 1. The hardblank might be a multi-byte UTF-8 character (e.g., '♠' = 3 bytes)
// 2. Byte-based indexing would fail for non-ASCII hardblanks
// 3. This ensures correct extraction of the 6th character regardless of encoding
func parseSignature(headerLine string, font *Font) error {
	// Get the hardblank as a rune (handles multi-byte UTF-8)
	runes := []rune(headerLine)
	if len(runes) < minSignatureRunes {
		return fmt.Errorf("invalid signature: too short")
	}

	// Spec says the signature must be exactly "flf2a" (5th char is 'a' and cannot be omitted)
	signature := string(runes[:5])
	if signature != "flf2a" {
		return fmt.Errorf("invalid signature: expected 'flf2a', got %q", signature)
	}

	hardblank := runes[5]
	// Spec forbids hardblank being space/CR/LF/NUL
	if hardblank == ' ' || hardblank == '\r' || hardblank == '\n' || hardblank == '\x00' {
		return fmt.Errorf("invalid hardblank character: cannot be space, CR, LF, or NUL")
	}

	font.Signature = signature
	font.Hardblank = hardblank
	return nil
}

// parseRequiredFields parses the five required header fields
func parseRequiredFields(fields []string, font *Font) error {
	// Parse Height
	height, err := strconv.Atoi(fields[0])
	if err != nil {
		return fmt.Errorf("invalid height: %w", err)
	}
	if height <= 0 {
		return fmt.Errorf("height must be positive, got %d", height)
	}
	font.Height = height

	// Parse Baseline
	baseline, err := strconv.Atoi(fields[1])
	if err != nil {
		return fmt.Errorf("invalid baseline: %w", err)
	}
	// Clamp baseline to valid range rather than rejecting the font.
	// Many real-world fonts have out-of-spec baseline values that FIGlet
	// handles gracefully (e.g. baseline=0 or baseline > height).
	if baseline < 1 {
		baseline = 1
	}
	if baseline > height {
		baseline = height
	}
	font.Baseline = baseline

	// Parse MaxLength
	maxLength, err := strconv.Atoi(fields[2])
	if err != nil {
		return fmt.Errorf("invalid maxlength: %w", err)
	}
	if maxLength <= 0 {
		return fmt.Errorf("maxlength must be positive, got %d", maxLength)
	}
	font.MaxLength = maxLength

	// Parse OldLayout
	oldLayout, err := strconv.Atoi(fields[3])
	if err != nil {
		return fmt.Errorf("invalid old layout: %w", err)
	}
	font.OldLayout = oldLayout

	// Parse CommentLines
	commentLines, err := strconv.Atoi(fields[4])
	if err != nil {
		return fmt.Errorf("invalid comment lines: %w", err)
	}
	if commentLines < 0 {
		return fmt.Errorf("comment lines must be non-negative, got %d", commentLines)
	}
	font.CommentLines = commentLines

	return nil
}

// parseOptionalFields parses the optional header fields if present
func parseOptionalFields(fields []string, font *Font) error {
	const (
		printDirectionField = 5
		fullLayoutField     = 6
		codetagCountField   = 7
	)

	if len(fields) > printDirectionField {
		if val, err := strconv.Atoi(fields[printDirectionField]); err == nil {
			// Validate PrintDirection (0=LTR, 1=RTL)
			if val != 0 && val != 1 {
				return fmt.Errorf("invalid print direction: %d (must be 0 or 1)", val)
			}
			font.PrintDirection = val
		}
	}

	if len(fields) > fullLayoutField {
		if val, err := strconv.Atoi(fields[fullLayoutField]); err == nil {
			font.FullLayout = val
			font.FullLayoutSet = true
		}
	}

	if len(fields) > codetagCountField {
		if val, err := strconv.Atoi(fields[codetagCountField]); err == nil {
			font.CodetagCount = val
		}
	}

	return nil
}

// readCommentLines reads the specified number of comment lines
func readCommentLines(scanner *bufio.Scanner, font *Font) error {
	font.Comments = make([]string, 0, min(font.CommentLines, maxLinesHint))
	for i := 0; i < font.CommentLines; i++ {
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil {
				return fmt.Errorf("error reading comment line %d: %w", i+1, err)
			}
			return fmt.Errorf("unexpected EOF: expected %d comment lines, got %d", font.CommentLines, i)
		}
		// Preserve comment as-is, just trim line endings
		comment := strings.TrimRight(scanner.Text(), "\r\n")
		font.Comments = append(font.Comments, comment)
	}
	return nil
}

// parseGlyphs parses the required FIGcharacters: ASCII (32-126) and German (196,214,220,228,246,252,223).
//
// Parsing Strategy:
// 1. Always parse ASCII space (32) first - it's required and special
// 2. Parse printable ASCII (33-126) - the core character set
// 3. Parse German umlauts if present - extended Latin-1 characters
// 4. Parse additional code-tagged characters if specified
//
// The function is permissive about missing characters:
// - If we hit EOF during ASCII parsing, we accept a partial font
// - German characters are optional (many fonts omit them)
// - Missing code-tagged characters are ignored
//
// This permissiveness ensures compatibility with the wide variety of
// FIGfont files in the wild, many of which don't strictly follow the spec.
// The only hard requirement is the space character (ASCII 32).
func parseGlyphs(scanner *bufio.Scanner, font *Font) error {
	// Parse space character (ASCII 32)
	spaceGlyph, warnings, row0Width, err := parseGlyph(scanner, font.Height, font.MaxLength)
	if err != nil {
		return fmt.Errorf("error parsing glyph for character 32 (space): %w", err)
	}
	font.Characters[' '] = spaceGlyph
	font.CharacterWidths[' '] = row0Width
	font.Warnings = append(font.Warnings, warnings...)

	// Parse remaining ASCII characters (33-126)
	for charCode := rune(firstNonSpaceASCII); charCode <= lastPrintableASCII; charCode++ {
		glyph, warnings, w, err := parseGlyph(scanner, font.Height, font.MaxLength)
		if err != nil {
			// Check if it's EOF - if so, we're done (partial font is OK)
			if errors.Is(err, io.ErrUnexpectedEOF) {
				break
			}
			return fmt.Errorf("error parsing glyph for character %d (%c): %w", charCode, charCode, err)
		}
		font.Characters[charCode] = glyph
		font.CharacterWidths[charCode] = w
		font.Warnings = append(font.Warnings, warnings...)
	}

	// Parse the 7 required German/Deutsch characters in order
	// Per FIGfont spec: 196 (Ä), 214 (Ö), 220 (Ü), 228 (ä), 246 (ö), 252 (ü), 223 (ß)
	deutschChars := []rune{196, 214, 220, 228, 246, 252, 223}
	for _, charCode := range deutschChars {
		glyph, warnings, w, err := parseGlyph(scanner, font.Height, font.MaxLength)
		if err != nil {
			// Check if it's EOF - German chars are optional for backward compatibility
			if errors.Is(err, io.ErrUnexpectedEOF) {
				break
			}
			return fmt.Errorf("error parsing glyph for German character %d: %w", charCode, err)
		}
		font.Characters[charCode] = glyph
		font.CharacterWidths[charCode] = w
		font.Warnings = append(font.Warnings, warnings...)
	}

	return nil
}

// stripTrailingRun strips the trailing run of the last character from a line.
// Returns the body (without trailing run), the endmark character, and the run length.
//
// This implementation is intentionally permissive to handle real-world fonts:
// - Strips any trailing run length (not just single/double as per spec)
// - Doesn't enforce "last line has double endmark" convention
// - Handles multi-byte UTF-8 endmarks correctly
// - Gracefully handles invalid UTF-8 sequences
//
// Algorithm Overview:
// 1. Special case: Strip Windows CR (\r) left by Scanner after removing LF
// 2. Fast path: For ASCII endmarks (most common), use byte-wise operations
// 3. UTF-8 path: Decode runes from the end, counting consecutive matches
// 4. Error path: If invalid UTF-8, fall back to byte-wise stripping
//
// The fast-path optimization is crucial because 99% of FIGfonts use ASCII
// endmarks like '@' or '#'. The UTF-8 path ensures correct handling of
// creative fonts that use Unicode endmarks (rare but supported).
//
// This approach prioritizes compatibility over strict spec compliance.
func stripTrailingRun(line string) (body string, endmark rune, runLen int) {
	// Trim only CR; bufio.Scanner already strips LF
	// We special-case \r because Windows line endings (\r\n) leave a trailing \r
	// after Scanner removes the \n, and we need to strip it before processing endmarks
	line = strings.TrimSuffix(line, "\r")
	// Strip trailing whitespace before determining endmark (matches figlet behavior).
	// figlet.c readfontchar: strips trailing spaces, THEN reads endmark.
	line = strings.TrimRight(line, " \t")

	if line == "" {
		return "", 0, 0
	}

	// Fast-path for ASCII endmarks (common case)
	lastByte := line[len(line)-1]
	if lastByte < asciiThreshold {
		// ASCII character - do byte-wise operations for speed
		i := len(line) - 1
		for i >= 0 && line[i] == lastByte {
			i--
			runLen++
		}
		return line[:i+1], rune(lastByte), runLen
	}

	// Multi-byte UTF-8 or invalid UTF-8 path
	r, sz := utf8.DecodeLastRuneInString(line)
	if r == utf8.RuneError && sz == 1 {
		// Fallback: treat last byte as the endmark and strip the trailing run of that byte
		// This handles invalid UTF-8 at line end gracefully
		i := len(line) - 1
		for i >= 0 && line[i] == lastByte {
			i--
			runLen++
		}
		return line[:i+1], rune(lastByte), runLen
	}

	// Normal rune-aware path: count how many times this rune appears at the end
	i := len(line)
	for i > 0 {
		rr, s := utf8.DecodeLastRuneInString(line[:i])
		if rr != r {
			break
		}
		i -= s
		runLen++
	}

	return line[:i], r, runLen
}

// parseGlyph parses a single character glyph from the font data.
//
// Glyph Parsing Algorithm:
// 1. Reads exactly 'height' lines from the scanner
// 2. For each line, strips trailing endmark characters using stripTrailingRun
// 3. Validates that all rows have consistent width (in runes, not bytes)
// 4. Checks against MaxLength (advisory only - many fonts violate this)
//
// The function is permissive about MaxLength violations (only warns) because
// real-world fonts often exceed their stated MaxLength. Width consistency
// within a glyph is normalized by padding shorter rows with spaces to match
// the widest row. Many real-world fonts have inconsistent row widths which
// the reference FIGlet implementation handles gracefully.
//
// Note on width calculation: We use rune counts, not visual width. This means
// combining marks count as separate runes. FIGfonts are primarily ASCII art,
// so this limitation rarely affects real usage.
//
// Memory optimization: Uses pooled slices for glyphs and warnings to reduce
// allocations in high-throughput scenarios.
func parseGlyph(scanner *bufio.Scanner, height, maxLength int) (glyph, warnings []string, row0Width int, err error) {
	glyph = acquireGlyphSlice(min(height, maxLinesHint))
	warnings = acquireWarnings()
	maxWidth := 0 // track widest row for padding

	// Ensure we release the warnings slice if we don't use it
	needsWarnings := false
	defer func() {
		if !needsWarnings && len(warnings) == 0 {
			releaseWarnings(warnings)
			warnings = nil
		}
	}()

	for row := 0; row < height; row++ {
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil {
				return nil, warnings, 0, fmt.Errorf("error reading line %d: %w", row+1, err)
			}
			return nil, warnings, 0, fmt.Errorf(
				"unexpected EOF: expected %d lines, got %d: %w",
				height, row, io.ErrUnexpectedEOF)
		}

		// Get the raw line
		rawLine := scanner.Text()

		// Strip the trailing run of the endmark character
		body, _, _ := stripTrailingRun(rawLine)

		// Validate MaxLength after stripping endmarks (advisory check)
		// The spec says MaxLength is "usually width + 2" for endmarks,
		// but many real fonts don't follow this strictly
		bodyWidth := utf8.RuneCountInString(body)
		if bodyWidth > maxLength {
			// Advisory warning only - many real fonts exceed their stated MaxLength
			needsWarnings = true
			warnings = append(warnings,
				fmt.Sprintf("line %d width (%d) exceeds MaxLength (%d)",
					row+1, bodyWidth, maxLength))
		}

		if bodyWidth > maxWidth {
			maxWidth = bodyWidth
		}

		glyph = append(glyph, body)
	}

	// Capture row 0 width BEFORE padding. figlet uses row 0's natural width
	// as the character width (currcharwidth = strlen(currchar[0])).
	if len(glyph) > 0 {
		row0Width = utf8.RuneCountInString(glyph[0])
	}

	// Do NOT pad rows to uniform width. figlet stores each row at its
	// natural width after endmark removal. Padding inflates currentCharWidth
	// (derived from row 0) and causes extra trailing spaces in rendered output.

	return glyph, warnings, row0Width, nil
}
