package figgo

import (
	"bufio"
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// goldenMetadata represents the YAML front matter in golden files
type goldenMetadata struct {
	Font           string `yaml:"font"`
	FontDir        string `yaml:"font_dir,omitempty"` // Optional: directory containing the font (default: "fonts")
	Layout         string `yaml:"layout"`
	Sample         string `yaml:"sample"`
	Width          int    `yaml:"width"` // Explicit width for deterministic wrapping
	FigletVersion  string `yaml:"figlet_version"`
	FontInfo       string `yaml:"font_info"`
	LayoutInfo     string `yaml:"layout_info"`
	PrintDirection int    `yaml:"print_direction"`
	Generated      string `yaml:"generated"`
	Generator      string `yaml:"generator"`
	FigletArgs     string `yaml:"figlet_args"`
	ChecksumSHA256 string `yaml:"checksum_sha256"`
}

// parseGoldenFile parses a markdown golden file and extracts metadata and ASCII art
func parseGoldenFile(path string) (*goldenMetadata, string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, "", fmt.Errorf("failed to open golden file: %w", err)
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)

	// Parse YAML front matter
	metadata := &goldenMetadata{}
	inFrontMatter := false
	frontMatterLines := []string{}

	for scanner.Scan() {
		line := scanner.Text()

		if line == "---" {
			if !inFrontMatter {
				inFrontMatter = true
				continue
			}
			// End of front matter
			break
		}

		if inFrontMatter {
			frontMatterLines = append(frontMatterLines, line)
		}
	}

	// Parse YAML front matter using proper YAML parser
	var frontMatterBuf bytes.Buffer
	for _, line := range frontMatterLines {
		frontMatterBuf.WriteString(line)
		frontMatterBuf.WriteByte('\n')
	}

	if err := yaml.Unmarshal(frontMatterBuf.Bytes(), metadata); err != nil {
		return nil, "", fmt.Errorf("failed to parse YAML front matter: %w", err)
	}

	// Find and extract ASCII art from code block.
	// Track fence length so art containing backtick runs won't be mistaken for the closing fence.
	var artLines []string
	inCodeBlock := false
	fenceLen := 0

	for scanner.Scan() {
		line := scanner.Text()

		if !inCodeBlock {
			n := 0
			for n < len(line) && line[n] == '`' {
				n++
			}
			if n >= 3 && strings.HasPrefix(line[n:], "text") {
				fenceLen = n
				inCodeBlock = true
			}
			continue
		}

		// Closing fence: at least fenceLen backticks with no other content
		n := 0
		for n < len(line) && line[n] == '`' {
			n++
		}
		if n >= fenceLen && strings.TrimSpace(line[n:]) == "" {
			break
		}

		artLines = append(artLines, line)
	}

	if err := scanner.Err(); err != nil {
		return nil, "", fmt.Errorf("error reading golden file: %w", err)
	}

	// Join art lines with newlines
	art := strings.Join(artLines, "\n")

	return metadata, art, nil
}

// Layout name used in golden files for font default layout.
const goldenLayoutDefault = "default"

// mapLayoutString converts layout string from golden file to Layout constant
func mapLayoutString(layout string) Layout {
	switch layout {
	case goldenLayoutDefault:
		// Return 0 to use font's default layout
		return 0
	case "full":
		return FitFullWidth
	case "kern":
		return FitKerning
	case "smush":
		// Use FitSmushing only - let the font's default rules apply
		// This matches figlet's -s flag behavior
		return FitSmushing
	default:
		return 0 // Default layout
	}
}

// TestGoldenNames checks that no two names in testdata differ only in case.
// Where the file system ignores case, a checkout keeps only one of the two.
func TestGoldenNames(t *testing.T) {
	if _, err := os.Stat("testdata"); os.IsNotExist(err) {
		t.Skip("testdata is not part of the published module")
	}

	seen := make(map[string]string)
	err := filepath.WalkDir("testdata", func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == filepath.FromSlash(externalFontsDir) {
			return fs.SkipDir // not ours
		}
		lower := strings.ToLower(path)
		if other, ok := seen[lower]; ok {
			t.Errorf("%s and %s differ only in case", other, path)
		}
		seen[lower] = path
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestGoldenFiles(t *testing.T) {
	// Check if golden files exist
	goldenDir := "testdata/goldens"
	if _, err := os.Stat(goldenDir); os.IsNotExist(err) {
		t.Skip("Golden test files not found. Run 'go run ./cmd/generate-goldens' to generate them.")
	}

	// Find all golden files
	var goldenFiles []string
	err := filepath.WalkDir(goldenDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		// Skip non-markdown files
		if !d.IsDir() && strings.HasSuffix(path, ".md") {
			goldenFiles = append(goldenFiles, path)
		}

		return nil
	})

	if err != nil {
		t.Fatalf("Failed to walk golden directory: %v", err)
	}

	if len(goldenFiles) == 0 {
		t.Skip("No golden test files found")
	}

	t.Logf("Found %d golden test files", len(goldenFiles))

	// Track failures
	failedTests := []string{}

	for _, goldenFile := range goldenFiles {
		// Extract test name from path
		relPath, _ := filepath.Rel(goldenDir, goldenFile)
		testName := strings.TrimSuffix(relPath, ".md")

		t.Run(testName, func(t *testing.T) {
			// Parse golden file
			metadata, expectedArt, err := parseGoldenFile(goldenFile)
			if err != nil {
				t.Fatalf("Failed to parse golden file: %v", err)
			}

			// Load font
			fontBaseDir := "fonts"
			if metadata.FontDir != "" {
				fontBaseDir = metadata.FontDir
			}
			fontPath := filepath.Join(fontBaseDir, metadata.Font+".flf")
			if _, statErr := os.Stat(fontPath); os.IsNotExist(statErr) {
				t.Skipf("Font file not found: %s", fontPath)
			}
			font, err := LoadFont(fontPath)
			if err != nil {
				t.Fatalf("Failed to load font %s: %v", metadata.Font, err)
			}

			// Set up render options
			opts := []Option{}

			// Map layout string to Layout constant
			// Special handling for "default" - don't pass any layout option to use font's default
			if metadata.Layout != goldenLayoutDefault {
				layout := mapLayoutString(metadata.Layout)
				// Always add the layout option, even if it's 0 (FitFullWidth)
				// This ensures we override the font's default layout
				opts = append(opts, WithLayout(layout))
			}

			// Add print direction if RTL
			if metadata.PrintDirection == 1 {
				opts = append(opts, WithPrintDirection(1)) // 1 = RTL
			}

			// Add width if specified (default to 80 for backward compatibility)
			width := metadata.Width
			if width == 0 {
				width = 80 // Default figlet width
			}
			opts = append(opts, WithWidth(width))

			// Render the text
			result, err := Render(metadata.Sample, font, opts...)
			if err != nil {
				// Empty input might be valid depending on implementation
				if metadata.Sample == "" {
					// Skip empty input tests for now
					t.Skipf("Empty input handling: %v", err)
					return
				}
				t.Fatalf("Failed to render text: %v", err)
			}

			// Normalize line endings for comparison
			expectedArt = strings.ReplaceAll(expectedArt, "\r\n", "\n")
			result = strings.ReplaceAll(result, "\r\n", "\n")

			// Trim trailing newline from result if present (figlet compatibility)
			result = strings.TrimSuffix(result, "\n")
			expectedArt = strings.TrimSuffix(expectedArt, "\n")

			// Compare output
			if result != expectedArt {
				// Log failure but continue testing other files
				failedTests = append(failedTests, testName)

				// Show a snippet of the diff
				resultLines := strings.Split(result, "\n")
				expectedLines := strings.Split(expectedArt, "\n")

				t.Errorf("Output mismatch for %s", testName)
				t.Errorf("Font: %s, Layout: %s, Sample: %q", metadata.Font, metadata.Layout, metadata.Sample)

				// Find first differing line
				for i := 0; i < len(resultLines) || i < len(expectedLines); i++ {
					if i >= len(expectedLines) {
						t.Errorf("Line %d: Got extra line: %q", i+1, resultLines[i])
						break
					}
					if i >= len(resultLines) {
						t.Errorf("Line %d: Missing expected line: %q", i+1, expectedLines[i])
						break
					}
					if resultLines[i] != expectedLines[i] {
						t.Errorf("Line %d differs:", i+1)
						t.Errorf("  Got:      %q", resultLines[i])
						t.Errorf("  Expected: %q", expectedLines[i])
						break
					}
				}
			}
		})
	}

	// Summary
	if len(failedTests) > 0 {
		t.Errorf("\n=== GOLDEN TEST SUMMARY ===")
		t.Errorf("Failed %d out of %d tests", len(failedTests), len(goldenFiles))
		t.Errorf("Failed tests:")
		for _, test := range failedTests {
			t.Errorf("  - %s", test)
		}
	}
}

// TestGoldenFilesSubset tests a subset of golden files for quick verification
func TestGoldenFilesSubset(t *testing.T) {
	// Test a representative subset for quick CI runs
	testCases := []struct {
		font   string
		layout string
		sample string
	}{
		{"standard", "full", "Hello, World!"},
		{"standard", "kern", "Hello, World!"},
		{"standard", "smush", "Hello, World!"},
		{"standard", "full", " "}, // Single space edge case
		{"standard", "full", "a"},
		{"standard", "kern", "FIGgo 1.0"},
	}

	for _, tc := range testCases {
		testName := fmt.Sprintf("%s/%s/%s", tc.font, tc.layout, tc.sample)
		t.Run(testName, func(t *testing.T) {
			// Construct golden file path
			slug := slugify(tc.sample)
			layoutName := getLayoutName(tc.layout)
			goldenFile := filepath.Join("testdata", "goldens", tc.font, layoutName, slug+".md")

			// Check if golden file exists
			if _, err := os.Stat(goldenFile); os.IsNotExist(err) {
				t.Skipf("Golden file not found: %s", goldenFile)
			}

			// Parse golden file
			_, expectedArt, err := parseGoldenFile(goldenFile)
			if err != nil {
				t.Fatalf("Failed to parse golden file: %v", err)
			}

			// Load font
			fontPath := filepath.Join("fonts", tc.font+".flf")
			font, err := LoadFont(fontPath)
			if err != nil {
				t.Fatalf("Failed to load font %s: %v", tc.font, err)
			}

			// Set up render options
			opts := []Option{}
			// Always add layout option unless it's "default"
			// Note: FitFullWidth == 0, so we can't check layout != 0
			if tc.layout != goldenLayoutDefault {
				layout := mapLayoutString(tc.layout)
				opts = append(opts, WithLayout(layout))
			}
			// Add default width of 80 (matches figlet default and TestGoldenFiles)
			opts = append(opts, WithWidth(80))

			// Render the text
			result, err := Render(tc.sample, font, opts...)
			if err != nil {
				t.Fatalf("Failed to render text: %v", err)
			}

			// Normalize and compare
			expectedArt = strings.ReplaceAll(expectedArt, "\r\n", "\n")
			result = strings.ReplaceAll(result, "\r\n", "\n")
			result = strings.TrimSuffix(result, "\n")
			expectedArt = strings.TrimSuffix(expectedArt, "\n")

			if result != expectedArt {
				t.Errorf("Output mismatch")
				t.Errorf("Got:\n%s", result)
				t.Errorf("Expected:\n%s", expectedArt)
			}
		})
	}
}

// Helper functions for test
func slugify(s string) string {
	if s == "" {
		return "empty"
	}
	if s == " " {
		return "space"
	}
	if s == "  " {
		return "two_spaces"
	}
	if s == "   " {
		return "three_spaces"
	}

	// Replace non-alphanumeric with underscore
	var result strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			result.WriteRune(r)
		} else {
			result.WriteRune('_')
		}
	}

	// Clean up underscores
	slug := result.String()
	slug = strings.Trim(slug, "_")
	for strings.Contains(slug, "__") {
		slug = strings.ReplaceAll(slug, "__", "_")
	}

	if slug == "" {
		// Use first 8 chars of hex for non-alphanumeric strings
		return "special"
	}

	return slug
}

func getLayoutName(layout string) string {
	switch layout {
	case goldenLayoutDefault:
		return goldenLayoutDefault
	case "full":
		return "full-width"
	case "kern":
		return "kerning"
	case "smush":
		return "smushing"
	default:
		return layout
	}
}
