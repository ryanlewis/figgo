package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestParseUnknownRune(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    rune
		wantErr bool
	}{
		// Literal characters
		{"literal star", "*", '*', false},
		{"literal question", "?", '?', false},
		{"literal underscore", "_", '_', false},
		{"literal unicode emoji", "☺", '☺', false},

		// Escaped Unicode
		{"unicode escape \\u2588", "\\u2588", '\u2588', false},
		{"unicode escape \\u003F", "\\u003F", '?', false},
		{"unicode escape \\U00002588", "\\U00002588", '\u2588', false},

		// Unicode notation
		{"unicode U+2588", "U+2588", '\u2588', false},
		{"unicode u+2588", "u+2588", '\u2588', false},
		{"unicode U+003F", "U+003F", '?', false},

		// Decimal
		{"decimal 63", "63", '?', false},
		{"decimal 42", "42", '*', false},
		{"decimal 9608", "9608", '█', false},

		// Hexadecimal
		{"hex 0x3F", "0x3F", '?', false},
		{"hex 0x2A", "0x2A", '*', false},
		{"hex 0X3F", "0X3F", '?', false},

		// Invalid inputs
		{"empty string", "", 0, true},
		{"invalid unicode escape", "\\u", 0, true},
		{"invalid unicode notation", "U+", 0, true},
		{"invalid hex", "0x", 0, true},
		{"multi-rune literal", "abc", 0, true},
		{"invalid format", "xyz", 0, true},

		// Invalid rune values
		{"beyond max rune", "U+110000", 0, true}, // > utf8.MaxRune
		{"negative decimal", "-1", 0, true},
		{"surrogate start", "U+D800", 0, true}, // UTF-16 surrogate
		{"surrogate end", "U+DFFF", 0, true},   // UTF-16 surrogate
		{"surrogate mid", "0xDC00", 0, true},   // UTF-16 surrogate

		// Signs are not part of any format
		{"plus literal", "+", '+', false},
		{"minus literal", "-", '-', false},
		{"signed decimal", "+63", 0, true},
		{"signed zero", "-0", 0, true},
		{"signed hex", "0x+3f", 0, true},
		{"signed unicode notation", "U++3F", 0, true},
		{"signed unicode escape", "\\u+03F", 0, true},
		{"signed unicode U escape", "\\U+000003F", 0, true},

		// Exact length validation
		{"unicode escape too short", "\\u258", 0, true},
		{"unicode escape too long", "\\u25888", 0, true},
		{"unicode U escape too short", "\\U0002588", 0, true},
		{"unicode U escape too long", "\\U000025888", 0, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseUnknownRune(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("parseUnknownRune(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("parseUnknownRune(%q) = %v (U+%04X), want %v (U+%04X)",
					tt.input, got, got, tt.want, tt.want)
			}
		})
	}
}

// projectRoot returns the absolute path to the project root directory.
func projectRoot() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		panic("runtime.Caller failed")
	}
	// cmd/figgo/main_test.go -> project root
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}

// TestCLIConcurrentSubprocesses verifies the CLI can be invoked concurrently
// without race conditions or interference between processes.
func TestCLIConcurrentSubprocesses(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping subprocess test in short mode")
	}

	root := projectRoot()
	fontsDir := filepath.Join(root, "fonts")

	// Build the binary once for all concurrent invocations
	binPath := t.TempDir() + "/figgo-test"
	buildCmd := exec.CommandContext(context.Background(), "go", "build", "-o", binPath, ".")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build binary: %v\n%s", err, out)
	}

	// Test cases with different inputs (using absolute font paths)
	inputs := []struct {
		text string
		font string
	}{
		{"Hello", filepath.Join(fontsDir, "standard.flf")},
		{"World", filepath.Join(fontsDir, "standard.flf")},
		{"Test", filepath.Join(fontsDir, "small.flf")},
		{"FIGlet", filepath.Join(fontsDir, "slant.flf")},
		{"Go", filepath.Join(fontsDir, "big.flf")},
		{"123", filepath.Join(fontsDir, "standard.flf")},
		{"ABC", filepath.Join(fontsDir, "small.flf")},
		{"XYZ", filepath.Join(fontsDir, "slant.flf")},
	}

	const concurrency = 10 // Number of concurrent invocations per input

	var wg sync.WaitGroup
	errCh := make(chan error, len(inputs)*concurrency)
	results := make(chan struct {
		input  string
		output string
	}, len(inputs)*concurrency)

	// Spawn multiple concurrent processes
	for _, tc := range inputs {
		for i := 0; i < concurrency; i++ {
			wg.Add(1)
			go func(text, font string) {
				defer wg.Done()

				cmd := exec.CommandContext(context.Background(), binPath, "-f", font, text)
				var stdout, stderr bytes.Buffer
				cmd.Stdout = &stdout
				cmd.Stderr = &stderr

				if err := cmd.Run(); err != nil {
					errCh <- err
					return
				}

				results <- struct {
					input  string
					output string
				}{text, stdout.String()}
			}(tc.text, tc.font)
		}
	}

	wg.Wait()
	close(errCh)
	close(results)

	// Check for errors
	var errs []error
	for err := range errCh {
		errs = append(errs, err)
	}
	if len(errs) > 0 {
		t.Errorf("got %d errors during concurrent execution: %v", len(errs), errs[:min(5, len(errs))])
	}

	// Verify outputs are consistent (same input produces same output)
	outputsByInput := make(map[string]string)
	for r := range results {
		if existing, ok := outputsByInput[r.input]; ok {
			if existing != r.output {
				t.Errorf("inconsistent output for input %q:\nfirst:\n%s\nlater:\n%s",
					r.input, existing, r.output)
			}
		} else {
			outputsByInput[r.input] = r.output
		}
	}

	// Verify we got results for all inputs
	if len(outputsByInput) != len(inputs) {
		t.Errorf("expected results for %d inputs, got %d", len(inputs), len(outputsByInput))
	}
}

// runMainEnv makes the test binary behave as the figgo command. run reads
// os.Args and pflag's global flag set, so each case needs a process of its own.
const runMainEnv = "GO_TEST_RUN_FIGGO"

func TestMain(m *testing.M) {
	if os.Getenv(runMainEnv) == "1" {
		main()
		return
	}
	m.Run()
}

type cliResult struct {
	stdout, stderr string
	code           int
}

// runCLI runs figgo in dir. The caller's FIGGO_* variables are dropped, and
// env is added.
func runCLI(t *testing.T, dir string, env []string, args ...string) cliResult {
	t.Helper()

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	// Under -cover the child writes its counters where the parent collects them.
	coverDir := t.TempDir()
	if f := flag.Lookup("test.gocoverdir"); f != nil && f.Value.String() != "" {
		coverDir = f.Value.String()
	}

	cmd := exec.CommandContext(t.Context(), exe, args...)
	cmd.Dir = dir
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(strings.ToUpper(kv), "FIGGO_")
	})
	// Without the GORACE setting, a race-built child sleeps for a second on exit.
	cmd.Env = append(cmd.Env, runMainEnv+"=1", "GOCOVERDIR="+coverDir, "GORACE=atexit_sleep_ms=0")
	cmd.Env = append(cmd.Env, env...)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	var exitErr *exec.ExitError
	if err := cmd.Run(); err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("running figgo %q: %v", args, err)
	}
	return cliResult{stdout.String(), stderr.String(), cmd.ProcessState.ExitCode()}
}

// wantOutput checks a successful run: exact stdout, nothing on stderr, exit 0.
func wantOutput(t *testing.T, got cliResult, stdout string) {
	t.Helper()
	if want := (cliResult{stdout: stdout}); got != want {
		t.Errorf("got exit %d\nstdout:\n%s\nstderr:\n%s\nwant exit 0, empty stderr, stdout:\n%s",
			got.code, got.stdout, got.stderr, stdout)
	}
}

// wantFailure checks a failed run: exit code, empty stdout, stderr naming the problem.
func wantFailure(t *testing.T, got cliResult, code int, stderr string) {
	t.Helper()
	if got.code != code || got.stdout != "" || !strings.Contains(got.stderr, stderr) {
		t.Errorf("got exit %d\nstdout:\n%s\nstderr:\n%s\nwant exit %d, empty stdout, stderr containing %q",
			got.code, got.stdout, got.stderr, code, stderr)
	}
}

// oneLineFont returns a height-1 FIGfont that smushes equal characters.
func oneLineFont(glyph func(r rune) string) string {
	var sb strings.Builder
	sb.WriteString("flf2a$ 1 1 8 1 0\n")
	writeGlyph := func(r rune) { sb.WriteString(glyph(r) + "\x7f\x7f\n") }
	for r := ' '; r <= '~'; r++ {
		writeGlyph(r)
	}
	for _, r := range "ÄÖÜäöüß" {
		writeGlyph(r)
	}
	return sb.String()
}

// markerFont draws every character as marker, to show which file was loaded.
func markerFont(marker string) string {
	return oneLineFont(func(rune) string { return marker })
}

// fontDir returns a new directory holding files, keyed by slash-separated path.
func fontDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// boxedDir returns a new directory holding boxed.flf, which draws x as "|x| ",
// so each layout mode gives a different line.
func boxedDir(t *testing.T) string {
	t.Helper()
	return fontDir(t, map[string]string{"boxed.flf": oneLineFont(func(r rune) string {
		if r == ' ' {
			return "_ "
		}
		return "|" + string(r) + "| "
	})})
}

func TestCLIHelp(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{{"-h"}, {"--help"}, {"--help", "--version", "text"}} {
		got := runCLI(t, t.TempDir(), nil, args...)
		if got.code != 0 || got.stderr != "" || !strings.Contains(got.stdout, "figgo [flags] <text>") {
			t.Errorf("figgo %q: got exit %d\nstdout:\n%s\nstderr:\n%s\nwant exit 0, empty stderr and the usage line",
				args, got.code, got.stdout, got.stderr)
		}
		for _, name := range []string{
			"font", "unknown-rune", "version", "help", "trim-whitespace", "width",
			"full-width", "smush", "kern", "debug", "debug-file", "debug-pretty",
		} {
			if !strings.Contains(got.stdout, "--"+name) {
				t.Errorf("figgo %q does not list --%s", args, name)
			}
		}
	}
}

func TestCLIVersion(t *testing.T) {
	t.Parallel()

	want := "figgo version " + version + " (commit: " + commit + ", built: " + date + ")\n"
	for _, args := range [][]string{{"-v"}, {"--version"}, {"-v", "text"}} {
		wantOutput(t, runCLI(t, t.TempDir(), nil, args...), want)
	}
}

func TestCLINoText(t *testing.T) {
	t.Parallel()

	dir := boxedDir(t)
	help := runCLI(t, dir, nil, "--help").stdout
	wantFailure(t, runCLI(t, dir, nil, "-f", "boxed"), 1, "Error: no text provided\n"+help)
}

func TestCLIBadFlags(t *testing.T) {
	t.Parallel()

	dir := boxedDir(t)
	wantFailure(t, runCLI(t, dir, nil, "-f", "boxed", "--no-such-flag", "ab"), 2, "--no-such-flag")
	wantFailure(t, runCLI(t, dir, nil, "-f", "boxed", "--width", "wide", "ab"), 2, "--width")
}

// TestCLIBundledFonts runs the README's examples from the repository root. The
// expected text is figlet 2.2.5's, with -d fonts.
func TestCLIBundledFonts(t *testing.T) {
	t.Parallel()

	const standard = ` _   _      _ _         __        __         _     _ _ 
| | | | ___| | | ___    \ \      / /__  _ __| | __| | |
| |_| |/ _ \ | |/ _ \    \ \ /\ / / _ \| '__| |/ _` + "`" + ` | |
|  _  |  __/ | | (_) |    \ V  V / (_) | |  | | (_| |_|
|_| |_|\___|_|_|\___( )    \_/\_/ \___/|_|  |_|\__,_(_)
                    |/                                 
`
	const slant = `    __  __     ____    
   / / / /__  / / /___ 
  / /_/ / _ \/ / / __ \
 / __  /  __/ / / /_/ /
/_/ /_/\___/_/_/\____/ 
                       
`

	wantOutput(t, runCLI(t, projectRoot(), nil, "Hello, World!"), standard)
	wantOutput(t, runCLI(t, projectRoot(), nil, "-f", "fonts/slant.flf", "Hello"), slant)
}

// TestCLIRender checks text, layout, width and rune options. Except where
// marked, figlet 2.2.5 prints the same for the same arguments and font.
func TestCLIRender(t *testing.T) {
	t.Parallel()

	const (
		smushed = "|a|b| \n"
		kerned  = "|a||b| \n"
		full    = "|a| |b| \n"
	)
	// 26 letters smush to 53 columns, so 52 letters pass the default width of 80.
	alphabet := "abcdefghijklmnopqrstuvwxyz"
	wrapped80 := "|a|b|c|d|e|f|g|h|i|j|k|l|m|n|o|p|q|r|s|t|u|v|w|x|y|z|a|b|c|d|e|f|g|h|i|j|k|l| \n" +
		"|m|n|o|p|q|r|s|t|u|v|w|x|y|z| \n"

	tests := []struct {
		name string
		args []string
		want string
	}{
		{"font default layout", []string{"ab"}, smushed},
		{"several arguments", []string{"a", "b"}, "|a|_|b| \n"},
		{"text after --", []string{"--", "-a"}, "|-|a| \n"},

		{"-W", []string{"-W", "ab"}, full},
		{"--full-width", []string{"--full-width", "ab"}, full}, // not in figlet
		{"-k", []string{"-k", "ab"}, kerned},
		{"--kern", []string{"--kern", "ab"}, kerned}, // not in figlet
		{"-s", []string{"-s", "ab"}, smushed},
		{"--smush", []string{"--smush", "ab"}, smushed}, // not in figlet

		// figlet lets the last flag win. These are the orders where figgo agrees.
		{"-s -k", []string{"-s", "-k", "ab"}, kerned},
		{"-s -W", []string{"-s", "-W", "ab"}, full},
		{"-k -W", []string{"-k", "-W", "ab"}, full},
		{"-s -k -W", []string{"-s", "-k", "-W", "ab"}, full},

		{"default width", []string{alphabet + alphabet}, wrapped80},
		{"-w 0", []string{"-w", "0", alphabet + alphabet}, wrapped80},
		{"-w 12", []string{"-w", "12", "ab cd ef"}, "|a|b| \n|c|d| \n|e|f| \n"},
		{"--width", []string{"--width", "120", alphabet + alphabet}, // figlet has only -w
			"|a|b|c|d|e|f|g|h|i|j|k|l|m|n|o|p|q|r|s|t|u|v|w|x|y|z|a|b|c|d|e|f|g|h|i|j|k|l|m|n|o|p|q|r|s|t|u|v|w|x|y|z| \n"},

		// Not in figlet from here on.
		{"--trim-whitespace", []string{"--trim-whitespace", "-w", "12", "ab cd"}, "|a|b|\n|c|d|\n"},

		{"unknown rune default", []string{"a☺b"}, "|a|?|b| \n"},
		{"unknown rune empty", []string{"-u", "", "a☺b"}, "|a|?|b| \n"},
		{"unknown rune literal", []string{"-u", "*", "a☺b"}, "|a|*|b| \n"},
		{"unknown rune notation", []string{"--unknown-rune", "U+002A", "a☺b"}, "|a|*|b| \n"},
	}

	dir := boxedDir(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			args := append([]string{"-f", "boxed.flf"}, tt.args...)
			wantOutput(t, runCLI(t, dir, nil, args...), tt.want)
		})
	}
}

func TestCLIUnknownRuneErrors(t *testing.T) {
	t.Parallel()

	dir := boxedDir(t)
	wantFailure(t, runCLI(t, dir, nil, "-f", "boxed", "-u", "zz", "ab"), 1, "invalid rune format: zz")
	wantFailure(t, runCLI(t, dir, nil, "-f", "boxed", "-u", "+63", "ab"), 1, "invalid rune format: +63")
	// The replacement is not in the font either.
	wantFailure(t, runCLI(t, dir, nil, "-f", "boxed", "-u", "☻", "a☺b"), 1, "unsupported rune")
}

func TestCLIFontLookup(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		files []string // each file's font draws its own index
		font  string   // passed with -f, or left out when empty
		want  string
	}{
		{"path", []string{"sub/mini.flf"}, "sub/mini.flf", "0\n"},
		{"path without extension", []string{"sub/mini.flf"}, "sub/mini", "0\n"},
		{"path to a file without extension", []string{"sub/mini"}, "sub/mini", "0\n"},
		{"name in fonts/", []string{"fonts/mini.flf"}, "mini", "0\n"},
		{"default is standard", []string{"fonts/mini.flf", "fonts/standard.flf"}, "", "1\n"},
		{"exact name first", []string{"fonts/mini.flf", "mini.flf", "mini"}, "mini", "2\n"},
		{"added extension before fonts/", []string{"fonts/mini.flf", "mini.flf"}, "mini", "1\n"},
		{"path with extension ignores fonts/", []string{"fonts/mini.flf", "mini.flf"}, "mini.flf", "1\n"},

		{"exact name before bundled", []string{"standard"}, "", "0\n"},
		{"added extension before bundled", []string{"standard.flf"}, "", "0\n"},
		{"fonts/ before bundled", []string{"fonts/standard.flf"}, "", "0\n"},

		{"directory with the exact name", []string{"mini/x", "fonts/mini.flf"}, "mini", "1\n"},
		{"directory with the added extension", []string{"mini.flf/x", "fonts/mini.flf"}, "mini", "1\n"},
		{"directory at a path", []string{"sub/mini/x", "sub/mini.flf"}, "sub/mini", "1\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			files := make(map[string]string)
			for i, name := range tt.files {
				files[name] = markerFont(strconv.Itoa(i))
			}
			args := []string{"x"}
			if tt.font != "" {
				args = []string{"--font", tt.font, "x"}
			}
			wantOutput(t, runCLI(t, fontDir(t, files), nil, args...), tt.want)
		})
	}
}

func TestCLIFontErrors(t *testing.T) {
	t.Parallel()

	dir := fontDir(t, map[string]string{"broken.flf": "not a font\n"})
	wantFailure(t, runCLI(t, dir, nil, "-f", "no-such-font", "ab"), 1, "no-such-font")
	wantFailure(t, runCLI(t, dir, nil, "-f", "no-such-font.flf", "ab"), 1, "no-such-font.flf")
	wantFailure(t, runCLI(t, dir, nil, "-f", "broken", "ab"), 1, "Error parsing font")
}

// bundledNames returns the names of the fonts in the repository's fonts/.
func bundledNames(t *testing.T) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(projectRoot(), "fonts", "*.flf"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no fonts found in the repository: %v", err)
	}
	names := make([]string, len(paths))
	for i, path := range paths {
		names[i] = strings.TrimSuffix(filepath.Base(path), ".flf")
	}
	return names
}

// TestBundledFontCopies checks that cmd/figgo/fonts, which is compiled into
// the command, holds the same files as fonts/. go:embed cannot reach fonts/.
func TestBundledFontCopies(t *testing.T) {
	copies := filepath.Join(projectRoot(), "cmd", "figgo", "fonts")
	names := bundledNames(t)
	for _, name := range names {
		want, err := os.ReadFile(filepath.Join(projectRoot(), "fonts", name+".flf"))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(copies, name+".flf"))
		if err != nil {
			t.Errorf("fonts/%s.flf has no copy: %v", name, err)
		} else if !bytes.Equal(got, want) {
			t.Errorf("cmd/figgo/fonts/%s.flf differs from fonts/%s.flf", name, name)
		}
	}
	if entries, err := os.ReadDir(copies); err != nil || len(entries) != len(names) {
		t.Errorf("cmd/figgo/fonts has %d files, want %d (error: %v)", len(entries), len(names), err)
	}
}

// TestCLIBundledFontsAnywhere checks that the bundled fonts work without a
// fonts/ directory, and past directories that share their names.
func TestCLIBundledFontsAnywhere(t *testing.T) {
	t.Parallel()

	args := [][]string{{"Hello"}}
	for _, name := range bundledNames(t) {
		args = append(args, []string{"-f", name, "Hello"})
	}
	dirs := fontDir(t, map[string]string{"slant/x": "", "slant.flf/x": "", "fonts/slant.flf/x": ""})
	for _, a := range args {
		want := runCLI(t, projectRoot(), nil, a...)
		wantOutput(t, runCLI(t, t.TempDir(), nil, a...), want.stdout)
		wantOutput(t, runCLI(t, dirs, nil, a...), want.stdout)
	}
}

func TestCLIFontNotFound(t *testing.T) {
	t.Parallel()

	got := runCLI(t, fontDir(t, map[string]string{"dir/x": ""}), nil, "-f", "dir", "ab")
	wantFailure(t, got, 1, `font "dir" not found`)
	for _, name := range bundledNames(t) {
		if !strings.Contains(got.stderr, name) {
			t.Errorf("stderr does not list the bundled font %s:\n%s", name, got.stderr)
		}
	}
	if strings.Count(got.stderr, "\n") != 1 {
		t.Errorf("want one line on stderr, got:\n%s", got.stderr)
	}

	// A path, or a name ending in .flf, means that file and no other.
	for _, path := range []string{"./standard", "sub/standard", "fonts/standard", "standard.flf"} {
		got := runCLI(t, t.TempDir(), nil, "-f", path, "ab")
		wantFailure(t, got, 1, path)
		if strings.Contains(got.stderr, "bundled") {
			t.Errorf("-f %s was looked up as a name:\n%s", path, got.stderr)
		}
	}
}

// checkJSONTrace checks that trace is JSON Lines holding one whole session.
func checkJSONTrace(t *testing.T, trace string) {
	t.Helper()

	var events []string
	sessions := make(map[string]bool)
	for line := range strings.Lines(trace) {
		var evt struct {
			SessionID string `json:"session_id"`
			Phase     string `json:"phase"`
			Event     string `json:"event"`
		}
		if err := json.Unmarshal([]byte(line), &evt); err != nil {
			t.Fatalf("trace line is not JSON: %v\n%s", err, line)
		}
		events = append(events, evt.Phase+"/"+evt.Event)
		sessions[evt.SessionID] = true
	}
	checkTraceEvents(t, events)
	if len(sessions) != 1 {
		t.Errorf("trace has %d session ids, want 1", len(sessions))
	}
}

// checkPrettyTrace checks that trace is in the pretty format and holds one
// whole session.
func checkPrettyTrace(t *testing.T, trace string) {
	t.Helper()

	var events []string
	for _, m := range regexp.MustCompile(`(?m)^\[[^\]]+\] \[(\w+/\w+)\] session=`).FindAllStringSubmatch(trace, -1) {
		events = append(events, m[1])
	}
	checkTraceEvents(t, events)
}

func checkTraceEvents(t *testing.T, events []string) {
	t.Helper()
	if len(events) == 0 || events[0] != "session/Start" || events[len(events)-1] != "session/End" ||
		!slices.Contains(events, "render/Start") {
		t.Errorf("trace events = %q, want a session from Start to End around a render", events)
	}
}

func TestCLIDebug(t *testing.T) {
	t.Parallel()

	const traceFile = "trace.log"
	noTrace := func(t *testing.T, trace string) {
		t.Helper()
		if trace != "" {
			t.Errorf("got a trace with debug off:\n%s", trace)
		}
	}

	tests := []struct {
		name   string
		env    []string
		args   []string
		toFile bool // the trace goes to traceFile, not stderr
		check  func(*testing.T, string)
	}{
		{"--debug", nil, []string{"--debug"}, false, checkJSONTrace},
		{"--debug pretty", nil, []string{"--debug", "--debug-pretty"}, false, checkPrettyTrace},
		{"--debug pretty from env", []string{"FIGGO_DEBUG_PRETTY=1"}, []string{"--debug"}, false, checkPrettyTrace},
		{"--debug-file", nil, []string{"--debug-file", traceFile}, true, checkJSONTrace},
		{"--debug-file pretty", nil, []string{"--debug-file", traceFile, "--debug-pretty"}, true, checkPrettyTrace},
		{"--debug and --debug-file", nil, []string{"--debug", "--debug-file", traceFile}, true, checkJSONTrace},
		{"FIGGO_DEBUG=1", []string{"FIGGO_DEBUG=1"}, nil, false, checkJSONTrace},
		{"FIGGO_DEBUG=1 pretty", []string{"FIGGO_DEBUG=1"}, []string{"--debug-pretty"}, false, checkPrettyTrace},
		{"FIGGO_DEBUG=1 and --debug-file", []string{"FIGGO_DEBUG=1"}, []string{"--debug-file", traceFile}, true, checkJSONTrace},
		{"--debug-pretty", nil, []string{"--debug-pretty"}, false, checkPrettyTrace},
		{"FIGGO_DEBUG_PRETTY=1", []string{"FIGGO_DEBUG_PRETTY=1"}, nil, false, noTrace},
		{"FIGGO_DEBUG=0", []string{"FIGGO_DEBUG=0"}, nil, false, noTrace},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := boxedDir(t)
			got := runCLI(t, dir, tt.env, append(tt.args, "-f", "boxed", "ab")...)

			trace := got.stderr
			if tt.toFile {
				data, err := os.ReadFile(filepath.Join(dir, traceFile))
				if err != nil {
					t.Fatal(err)
				}
				trace = string(data)
			} else {
				got.stderr = ""
			}
			wantOutput(t, got, "|a|b| \n")
			tt.check(t, trace)
		})
	}
}

func TestCLIDebugUnwritableFile(t *testing.T) {
	t.Parallel()

	dir := boxedDir(t)
	path := filepath.Join("no-such-dir", "trace.log")
	wantFailure(t, runCLI(t, dir, nil, "-f", "boxed", "--debug-file", path, "ab"), 1, "Error setting up debug")
}

// TestCLIDebugAfterRenderError checks that a failed render still leaves a
// whole trace.
func TestCLIDebugAfterRenderError(t *testing.T) {
	t.Parallel()

	dir := boxedDir(t)
	wantFailure(t, runCLI(t, dir, nil, "-f", "boxed", "--debug-file", "trace.log", "-u", "☻", "☺"), 1, "unsupported rune")

	trace, err := os.ReadFile(filepath.Join(dir, "trace.log"))
	if err != nil {
		t.Fatal(err)
	}
	checkJSONTrace(t, string(trace))
}
