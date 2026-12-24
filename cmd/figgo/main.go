// Command figgo renders ASCII art text using FIGlet fonts.
package main

import (
	"embed"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ryanlewis/figgo"
	"github.com/ryanlewis/figgo/internal/debug"
	"github.com/spf13/pflag"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

// bundledFonts holds copies of the files in the repository's fonts/ directory,
// which go:embed cannot reach from here.
//
//go:embed fonts/*.flf
var bundledFonts embed.FS

func main() {
	os.Exit(run())
}

func run() int {
	var (
		fontPath       string
		unknownRune    string
		showVersion    bool
		showHelp       bool
		trimWhitespace bool
		width          int
		fullWidth      bool
		smushMode      bool
		kernMode       bool
		debugMode      bool
		debugFile      string
		debugPretty    bool
	)

	pflag.StringVarP(&fontPath, "font", "f", "standard",
		"Path to FIGfont file or font name (bundled: "+bundledFontNames()+")")
	pflag.StringVarP(&unknownRune, "unknown-rune", "u", "?", "Rune to replace unknown/unsupported characters")
	pflag.BoolVarP(&showVersion, "version", "v", false, "Show version information")
	pflag.BoolVarP(&showHelp, "help", "h", false, "Show help message")
	pflag.BoolVar(&trimWhitespace, "trim-whitespace", false, "Trim trailing whitespace from each line")
	pflag.IntVarP(&width, "width", "w", 80, "Maximum output width in characters (1-1000, 0=default)")
	pflag.BoolVarP(&fullWidth, "full-width", "W", false, "Use full-width mode (no kerning or smushing)")
	pflag.BoolVarP(&smushMode, "smush", "s", false, "Use smushing mode (characters overlap)")
	pflag.BoolVarP(&kernMode, "kern", "k", false, "Use kerning mode (characters touch but don't overlap)")
	pflag.BoolVar(&debugMode, "debug", false, "Enable debug mode (outputs to stderr)")
	pflag.StringVar(&debugFile, "debug-file", "", "Write debug output to file instead of stderr")
	pflag.BoolVar(&debugPretty, "debug-pretty", false, "Use pretty format for debug output (default: JSON)")
	pflag.Parse()

	if showHelp {
		printHelp()
		return 0
	}

	if showVersion {
		fmt.Printf("figgo version %s (commit: %s, built: %s)\n", version, commit, date)
		return 0
	}

	args := pflag.Args()
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "Error: no text provided")
		printHelp()
		return 1
	}

	// Parse unknown rune option
	var unknownRuneValue = '?'
	if unknownRune != "" {
		parsed, err := parseUnknownRune(unknownRune)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error parsing unknown rune: %v\n", err)
			return 1
		}
		unknownRuneValue = parsed
	}

	// Load font
	fontFile, err := openFont(fontPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error opening font file: %v\n", err)
		return 1
	}
	defer fontFile.Close()

	font, err := figgo.ParseFont(fontFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error parsing font: %v\n", err)
		return 1
	}

	// Prepare text for rendering
	text := strings.Join(args, " ")

	// Setup debug if enabled
	debugSession, debugCleanup, debugErr := setupDebug(debugMode, debugFile, debugPretty)
	if debugErr != nil {
		fmt.Fprintf(os.Stderr, "Error setting up debug: %v\n", debugErr)
		return 1
	}
	if debugCleanup != nil {
		defer debugCleanup()
	}

	// Build render options
	renderOpts := []figgo.Option{
		figgo.WithUnknownRune(unknownRuneValue),
		figgo.WithWidth(width),
	}

	// Add debug if enabled
	if debugSession != nil {
		renderOpts = append(renderOpts, figgo.WithDebug(debugSession))
	}
	if trimWhitespace {
		renderOpts = append(renderOpts, figgo.WithTrimWhitespace(true))
	}
	// Layout mode flags are mutually exclusive
	switch {
	case fullWidth:
		renderOpts = append(renderOpts, figgo.WithLayout(figgo.FitFullWidth))
	case kernMode:
		renderOpts = append(renderOpts, figgo.WithLayout(figgo.FitKerning))
	case smushMode:
		// Use smushing mode - this tells figgo to use the font's default smushing rules
		// Don't specify any rules - let the font's layout be used
		// This matches figlet's behavior when -s is specified (no override)
	}

	output, err := figgo.Render(text, font, renderOpts...)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error rendering text: %v\n", err)
		return 1
	}

	fmt.Println(output)
	return 0
}

// setupDebug initializes the debug system and returns the session, a cleanup function, and any error.
func setupDebug(debugMode bool, debugFile string, debugPretty bool) (interface{}, func(), error) {
	if !debugMode && debugFile == "" && os.Getenv("FIGGO_DEBUG") != "1" {
		return nil, nil, nil
	}

	debug.SetEnabled(true)
	debug.InitFromEnv()

	var output io.Writer = os.Stderr
	var closers []func()

	if debugFile != "" {
		f, err := os.Create(debugFile)
		if err != nil {
			return nil, nil, err
		}
		output = f
		closers = append(closers, func() { f.Close() })
	}

	var sink debug.Sink
	if debugPretty || os.Getenv("FIGGO_DEBUG_PRETTY") == "1" {
		sink = debug.NewPrettySink(output)
	} else {
		sink = debug.NewJSONSink(output)
	}

	session := debug.NewSession(sink)
	if session != nil {
		closers = append(closers, func() { session.Close() })
	}

	cleanup := func() {
		for i := len(closers) - 1; i >= 0; i-- {
			closers[i]()
		}
	}

	return session, cleanup, nil
}

// parseUnknownRune parses the unknown rune flag value which can be in various formats:
// - Literal character (e.g., "*", "?")
// - Escaped Unicode: "\uXXXX", "\UXXXXXXXX"
// - Unicode notation: "U+XXXX"
// - Decimal: "63"
// - Hexadecimal: "0x3F"
func parseUnknownRune(s string) (rune, error) {
	if s == "" {
		return 0, fmt.Errorf("unknown rune cannot be empty")
	}

	// Try literal character first (single rune)
	runes := []rune(s)
	if len(runes) == 1 {
		return runes[0], nil
	}

	// Try each format parser
	if r, ok := parseEscapedUnicode(s); ok {
		return r, nil
	}
	if r, ok := parseUnicodeNotation(s); ok {
		return r, nil
	}
	if r, ok := parseHexadecimal(s); ok {
		return r, nil
	}
	if r, ok := parseDecimal(s); ok {
		return r, nil
	}

	return 0, fmt.Errorf("invalid rune format: %s", s)
}

// validateRune checks if a rune is valid UTF-8 and not a surrogate
func validateRune(r rune) (rune, bool) {
	if r < 0 || r > utf8.MaxRune {
		return 0, false
	}
	// Reject UTF-16 surrogates
	if r >= 0xD800 && r <= 0xDFFF {
		return 0, false
	}
	return r, true
}

func parseEscapedUnicode(s string) (rune, bool) {
	// \uXXXX format - must be exactly 6 characters
	if strings.HasPrefix(s, "\\u") && len(s) == 6 {
		code, err := strconv.ParseInt(s[2:], 16, 32)
		if err == nil {
			return validateRune(rune(code))
		}
	}
	// \UXXXXXXXX format - must be exactly 10 characters
	if strings.HasPrefix(s, "\\U") && len(s) == 10 {
		code, err := strconv.ParseInt(s[2:], 16, 32)
		if err == nil {
			return validateRune(rune(code))
		}
	}
	return 0, false
}

func parseUnicodeNotation(s string) (rune, bool) {
	if strings.HasPrefix(s, "U+") || strings.HasPrefix(s, "u+") {
		code, err := strconv.ParseInt(s[2:], 16, 32)
		if err == nil {
			return validateRune(rune(code))
		}
	}
	return 0, false
}

func parseHexadecimal(s string) (rune, bool) {
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		code, err := strconv.ParseInt(s[2:], 16, 32)
		if err == nil {
			return validateRune(rune(code))
		}
	}
	return 0, false
}

func parseDecimal(s string) (rune, bool) {
	code, err := strconv.ParseInt(s, 10, 32)
	if err == nil {
		return validateRune(rune(code))
	}
	return 0, false
}

// openFont opens the font file that fontPath resolves to. A bare name that
// matches no file opens the bundled font of that name.
func openFont(fontPath string) (fs.File, error) {
	if path, ok := resolveFontPath(fontPath); ok {
		return os.Open(path)
	}

	// Anything but a bare name is a path, and means that file only
	if filepath.Base(fontPath) != fontPath {
		return os.Open(fontPath)
	}

	if f, err := bundledFonts.Open("fonts/" + fontPath + ".flf"); err == nil {
		return f, nil
	}
	return nil, fmt.Errorf("font %q not found (bundled fonts: %s)", fontPath, bundledFontNames())
}

// bundledFontNames lists the names of the bundled fonts, separated by commas.
func bundledFontNames() string {
	entries, _ := bundledFonts.ReadDir("fonts") // cannot fail: the directory is compiled in
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = strings.TrimSuffix(e.Name(), ".flf")
	}
	return strings.Join(names, ", ")
}

// resolveFontPath finds the file for a path or a font name, and reports
// whether there is one. A path to a .flf file is not checked.
func resolveFontPath(fontPath string) (string, bool) {
	// If it's already a full path to a .flf file, use it directly
	if filepath.Ext(fontPath) == ".flf" {
		return fontPath, true
	}

	// Try it as is, then with the .flf extension, then in the fonts/ directory
	withExt := fontPath + ".flf"
	for _, path := range []string{fontPath, withExt, filepath.Join("fonts", withExt)} {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path, true
		}
	}
	return "", false
}

func printHelp() {
	fmt.Println("figgo - FIGlet ASCII art generator")
	fmt.Println()
	fmt.Println("Usage:")
	fmt.Println("  figgo [flags] <text>")
	fmt.Println()
	fmt.Println("Flags:")
	pflag.PrintDefaults()
	fmt.Println()
	fmt.Println("Unknown rune formats:")
	fmt.Println("  Literal: -u '*'")
	fmt.Println("  Unicode escape: -u '\\u2588'")
	fmt.Println("  Unicode notation: -u 'U+2588'")
	fmt.Println("  Decimal: -u '63'")
	fmt.Println("  Hexadecimal: -u '0x3F'")
}
