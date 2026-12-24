package figgo

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const (
	externalFontsDir = "testdata/figlet-fonts"
	compatGoldensDir = "testdata/goldens-compat"

	// The commit that the goldens were checked against. ci.yml checks out the
	// same one.
	externalFontsCommit = "417429ef36ab039cbf192a4424c60aa23fc32de8"

	externalFontCount = 376
	compatGoldenCount = 3 * externalFontCount // three texts for each font
)

// requireExternalFonts skips the test when the font collection is missing. With
// FIGGO_REQUIRE_COMPAT_FONTS=1, which ci.yml sets, it fails instead, so that
// these tests cannot stop running unnoticed.
//
// To run them, clone the collection from the root of the repository:
//
//	git clone https://github.com/xero/figlet-fonts testdata/figlet-fonts
//	git -C testdata/figlet-fonts checkout 417429ef36ab039cbf192a4424c60aa23fc32de8
func requireExternalFonts(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(externalFontsDir); err == nil {
		return
	}
	const msg = "no fonts at %s: clone https://github.com/xero/figlet-fonts there and check out %s"
	if os.Getenv("FIGGO_REQUIRE_COMPAT_FONTS") == "1" {
		t.Fatalf(msg, externalFontsDir, externalFontsCommit)
	}
	t.Skipf(msg, externalFontsDir, externalFontsCommit)
}

// TestExternalFontCompat walks an external font collection and attempts to
// parse and render every .flf file.  It reports which fonts fail at parse
// time vs render time, producing a summary at the end.
func TestExternalFontCompat(t *testing.T) {
	requireExternalFonts(t)

	samples := []string{
		"Hello",
		"FIGlet",
		"Testing 123",
	}

	type failure struct {
		font  string
		phase string // "parse" or "render"
		err   string
	}

	var (
		fonts    []string
		failures []failure
	)

	err := filepath.WalkDir(externalFontsDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(strings.ToLower(path), ".flf") {
			return nil
		}
		fonts = append(fonts, path)
		return nil
	})
	if err != nil {
		t.Fatalf("Failed to walk font directory: %v", err)
	}

	sort.Strings(fonts)
	if len(fonts) != externalFontCount {
		t.Fatalf("found %d .flf fonts, want the %d of commit %s", len(fonts), externalFontCount, externalFontsCommit)
	}

	for _, fontPath := range fonts {
		rel, _ := filepath.Rel(externalFontsDir, fontPath)
		t.Run(rel, func(t *testing.T) {
			font, err := LoadFont(fontPath)
			if err != nil {
				failures = append(failures, failure{font: rel, phase: "parse", err: err.Error()})
				t.Errorf("parse failed: %v", err)
				return
			}

			for _, sample := range samples {
				result, err := Render(sample, font)
				if err != nil {
					failures = append(failures, failure{font: rel, phase: fmt.Sprintf("render %q", sample), err: err.Error()})
					t.Errorf("render %q failed: %v", sample, err)
					return
				}
				if result == "" {
					t.Errorf("render %q produced empty output", sample)
				}
			}
		})
	}

	// Summary
	if len(failures) > 0 {
		t.Logf("\n=== EXTERNAL FONT COMPAT SUMMARY ===")
		t.Logf("Total fonts: %d", len(fonts))
		t.Logf("Failures: %d", len(failures))

		parseFailures := 0
		renderFailures := 0
		for _, f := range failures {
			if f.phase == "parse" {
				parseFailures++
			} else {
				renderFailures++
			}
		}
		t.Logf("  Parse failures:  %d", parseFailures)
		t.Logf("  Render failures: %d", renderFailures)
		t.Logf("")

		for _, f := range failures {
			t.Logf("  [%s] %s: %s", f.phase, f.font, f.err)
		}
	} else {
		t.Logf("All %d fonts parsed and rendered successfully!", len(fonts))
	}
}

// TestCompatGoldenFiles compares figgo's output with goldens made by the
// reference figlet for every font in the external collection.
//
// The nine goldens of Konto, Konto Slant and kontoslant are not what those
// fonts mean, nor what figlet prints for them. The fonts are Latin-1, where
// byte 0xB4 is an acute accent, but figgo reads it as CP437 and draws U+2524,
// and so do the goldens. They pin what figgo does today.
//
// Generate golden files with:
//
//	go run ./cmd/generate-goldens -scan-dir testdata/figlet-fonts -layouts default \
//		-samples "Hello,_World! Testing_123 ABCDEFGHIJKLM" -out testdata/goldens-compat
func TestCompatGoldenFiles(t *testing.T) {
	requireExternalFonts(t)

	var goldenFiles []string
	err := filepath.WalkDir(compatGoldensDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".md") {
			goldenFiles = append(goldenFiles, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Failed to walk compat goldens directory: %v", err)
	}
	if len(goldenFiles) != compatGoldenCount {
		t.Errorf("found %d compat goldens, want %d", len(goldenFiles), compatGoldenCount)
	}

	for _, goldenFile := range goldenFiles {
		relPath, _ := filepath.Rel(compatGoldensDir, goldenFile)
		testName := strings.TrimSuffix(relPath, ".md")

		t.Run(testName, func(t *testing.T) {
			metadata, expectedArt, err := parseGoldenFile(goldenFile)
			if err != nil {
				t.Fatalf("Failed to parse golden file: %v", err)
			}

			font, err := LoadFont(filepath.Join(metadata.FontDir, metadata.Font+".flf"))
			if err != nil {
				t.Fatalf("Failed to load font: %v", err)
			}

			// Set up render options
			opts := []Option{WithWidth(metadata.Width)}
			if metadata.Layout != goldenLayoutDefault {
				opts = append(opts, WithLayout(mapLayoutString(metadata.Layout)))
			}
			if metadata.PrintDirection == 1 {
				opts = append(opts, WithPrintDirection(1))
			}

			result, err := Render(metadata.Sample, font, opts...)
			if err != nil {
				t.Fatalf("Render failed: %v", err)
			}

			// Normalize
			expectedArt = strings.ReplaceAll(expectedArt, "\r\n", "\n")
			result = strings.ReplaceAll(result, "\r\n", "\n")
			result = strings.TrimSuffix(result, "\n")
			expectedArt = strings.TrimSuffix(expectedArt, "\n")

			if result != expectedArt {
				t.Errorf("Output mismatch for %q\ngot:\n%s\nwant:\n%s", metadata.Sample, result, expectedArt)
			}
		})
	}
}
