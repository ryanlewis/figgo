package main

import (
	"bytes"
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The test binary stands in for both programs: roleEnv makes it run the
// generator, and the generator's own children run the fake figlet.
const (
	roleEnv       = "GO_TEST_GENERATE_GOLDENS_ROLE"
	roleGenerator = "generator"
	roleFiglet    = "figlet"

	// With these the fake figlet refuses -v, prints no version for it, or
	// refuses -s.
	failVersionEnv = "GO_TEST_FIGLET_VERSION=fail"
	noVersionEnv   = "GO_TEST_FIGLET_VERSION=none"
	noSmushEnv     = "GO_TEST_FIGLET_NO_SMUSH=1"

	// callsEnv names the file where the fake figlet notes its arguments.
	callsEnv = "GO_TEST_FIGLET_CALLS"
)

// banner is how the text starts that figlet 2.2.5 prints for -v.
//
//nolint:misspell // Christiaan is a name
const banner = `FIGlet Copyright (C) 1991-2012 Glenn Chappell, Ian Chai, John Cowan,
Christiaan Keet and Claudio Matsuoka
Internet: <info@figlet.org> Version: 2.2.5, date: 31 May 2012

FIGlet, along with the various FIGlet fonts and documentation, may be
freely copied and distributed.
`

const bannerVersion = "FIGlet 2.2.5"

func TestMain(m *testing.M) {
	switch os.Getenv(roleEnv) {
	case roleGenerator:
		os.Setenv(roleEnv, roleFiglet)
		main()
	case roleFiglet:
		os.Exit(fakeFiglet(os.Args[1:]))
	default:
		m.Run()
	}
}

// fakeFiglet draws its arguments and its input, so that a golden shows how
// figlet was called. Two font names are special: broken cannot be drawn, and
// cp437 prints bytes that are not UTF-8.
func fakeFiglet(args []string) int {
	if err := noteCall(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}

	has := func(arg string) bool { return slices.Contains(args, arg) }
	switch {
	case has("-v"):
		switch os.Getenv("GO_TEST_FIGLET_VERSION") {
		case "fail":
			return 1
		case "none":
			fmt.Print("FIGlet without a version\n")
		default:
			fmt.Print(banner)
		}
	case has("broken"), has("-s") && os.Getenv("GO_TEST_FIGLET_NO_SMUSH") != "":
		return 1
	case has("cp437"):
		fmt.Print("\xdb\xdb\xb4\n")
	default:
		text, err := io.ReadAll(os.Stdin)
		if err != nil {
			return 1
		}
		fmt.Print(fakeArt(string(text), args...) + "\n")
	}
	return 0
}

func noteCall(args []string) error {
	f, err := os.OpenFile(os.Getenv(callsEnv), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(f, strings.Join(args, " "))
	return errors.Join(err, f.Close())
}

// fakeArt is what the fake figlet draws, less the newline that ends it. The
// blank last line belongs to the drawing.
func fakeArt(text string, args ...string) string {
	return fmt.Sprintf("args %q\ntext %q\n", args, text)
}

type result struct {
	stderr string
	code   int
	calls  []string // the different argument lists figlet got, sorted
}

// runGenerator runs generate-goldens in dir with the fake figlet.
func runGenerator(t *testing.T, dir string, env []string, args ...string) result {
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

	cmd := exec.CommandContext(t.Context(), exe, append([]string{"-figlet", exe}, args...)...)
	cmd.Dir = dir
	// Without the GORACE setting, race-built children sleep for a second on exit.
	cmd.Env = append(os.Environ(), roleEnv+"="+roleGenerator, "GOCOVERDIR="+coverDir, "GORACE=atexit_sleep_ms=0")
	callsFile := filepath.Join(t.TempDir(), "calls")
	cmd.Env = append(cmd.Env, callsEnv+"="+callsFile)
	cmd.Env = append(cmd.Env, env...)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	var exitErr *exec.ExitError
	if err = cmd.Run(); err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("running generate-goldens %q: %v", args, err)
	}
	if stdout.Len() > 0 {
		t.Errorf("generate-goldens %q wrote to stdout:\n%s", args, stdout.String())
	}

	noted, err := os.ReadFile(callsFile)
	if err != nil {
		t.Fatal(err)
	}
	calls := strings.Split(strings.TrimSuffix(string(noted), "\n"), "\n")
	slices.Sort(calls)
	return result{stderr.String(), cmd.ProcessState.ExitCode(), slices.Compact(calls)}
}

// wantCalls checks how figlet was called, but not how often or in which order.
func wantCalls(t *testing.T, got result, want ...string) {
	t.Helper()
	slices.Sort(want)
	if !slices.Equal(got.calls, want) {
		t.Errorf("figlet calls = %q\nwant %q", got.calls, want)
	}
}

// wantRun checks the exit code and that stderr holds each of the texts.
func wantRun(t *testing.T, got result, code int, texts ...string) {
	t.Helper()
	if got.code != code {
		t.Errorf("exit code = %d, want %d; stderr:\n%s", got.code, code, got.stderr)
	}
	for _, text := range texts {
		if !strings.Contains(got.stderr, text) {
			t.Errorf("stderr does not contain %q:\n%s", text, got.stderr)
		}
	}
}

// golden describes one file the generator should write. Empty fields take the
// values that the fake figlet gives the font standard in the default layout.
type golden struct {
	font, fontDir, layout, sample string // sample as YAML writes it
	version, args, art            string
}

func (g *golden) file() string {
	fontDir := ""
	if g.fontDir != "" {
		fontDir = "font_dir: " + g.fontDir + "\n"
	}
	return "---\n" +
		"font: " + cmp.Or(g.font, "standard") + "\n" + fontDir +
		"layout: " + cmp.Or(g.layout, "default") + "\n" +
		"sample: " + g.sample + "\n" +
		"width: 80\n" +
		"figlet_version: " + cmp.Or(g.version, bannerVersion) + "\n" +
		"print_direction: 0\n" +
		"generated: DATE\n" +
		"generator: generate-goldens\n" +
		"figlet_args: " + cmp.Or(g.args, "-w 80") + "\n" +
		"checksum_sha256: " + calculateChecksum(g.art) + "\n" +
		"---\n\n````text\n" + g.art + "\n````\n"
}

var generatedDate = regexp.MustCompile(`(?m)^generated: "\d{4}-\d{2}-\d{2}"$`)

// wantFiles checks that dir holds exactly the files in want, keyed by
// slash-separated path. Dates are masked as DATE.
func wantFiles(t *testing.T, dir string, want map[string]string) {
	t.Helper()

	got := make(map[string]string)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		got[filepath.ToSlash(rel)] = generatedDate.ReplaceAllString(string(data), "generated: DATE")
		return err
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}

	gotNames, wantNames := slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want))
	if !slices.Equal(gotNames, wantNames) {
		t.Errorf("files = %q\nwant %q", gotNames, wantNames)
	}
	for _, name := range wantNames {
		if g, ok := got[name]; ok && g != want[name] {
			t.Errorf("%s:\ngot:\n%s\nwant:\n%s", name, g, want[name])
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestGoldenFileText pins a whole file as text. The other tests build theirs.
func TestGoldenFileText(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	wantRun(t, runGenerator(t, dir, nil, "-fonts", "standard", "-layouts", "kern", "-samples", `"it's:"`), 0,
		"Using figlet version: "+bannerVersion, "Generating standard/kerning/it_s.md", "1 generated, 0 skipped")
	wantFiles(t, dir, map[string]string{"testdata/goldens/standard/kerning/it_s.md": `---
font: standard
layout: kern
sample: '"it''s:"'
width: 80
figlet_version: ` + bannerVersion + `
print_direction: 0
generated: DATE
generator: generate-goldens
figlet_args: -k -w 80
checksum_sha256: aea6d8bfb0881e8c179b6bd6cc79511cc30a41df56fe9d0298b640f63b4ff751
---

` + "````text" + `
args ["-f" "standard" "-k" "-w" "80"]
text "\"it's:\""

` + "````" + `
`})
}

// TestDefaultFontsAndLayouts checks the lists used without -fonts and -layouts.
func TestDefaultFontsAndLayouts(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	got := runGenerator(t, dir, nil, "-out", "out", "-samples", "a")
	wantRun(t, got, 0, "16 generated, 0 skipped")

	calls := []string{"-v"}

	want := make(map[string]string)
	for _, font := range []string{"standard", "slant", "small", "big"} {
		calls = append(calls, "-f "+font+" -s") // asks whether figlet knows -s
		for _, l := range []struct{ layout, dir, arg string }{
			{"default", "default", ""},
			{"full", "full-width", "-W"},
			{"kern", "kerning", "-k"},
			{"smush", "smushing", "-s"},
		} {
			args := strings.Fields(l.arg + " -w 80")
			calls = append(calls, "-f "+font+" "+strings.Join(args, " "))
			want[font+"/"+l.dir+"/a.md"] = (&golden{
				font: font, layout: l.layout, sample: "a", args: strings.Join(args, " "),
				art: fakeArt("a", append([]string{"-f", font}, args...)...),
			}).file()
		}
	}
	wantFiles(t, filepath.Join(dir, "out"), want)
	wantCalls(t, got, calls...)
}

// TestDefaultSamples reads the log and not the files, because two of the names
// differ only in case, and some file systems keep one file for both.
func TestDefaultSamples(t *testing.T) {
	t.Parallel()

	got := runGenerator(t, t.TempDir(), nil, "-fonts", "standard", "-layouts", "default")
	wantRun(t, got, 0, "12 generated, 0 skipped")

	var names []string
	for _, m := range regexp.MustCompile(`Generating standard/default/(\S+)\.md`).FindAllStringSubmatch(got.stderr, -1) {
		names = append(names, m[1])
	}
	want := []string{
		"Hello_World", "FIGgo_1_0", "95f0dac9", "The_quick_brown_fox_jumps_over_the_lazy_dog", "space", "a",
		"three_spaces", "0d1a6f01", "c4e3c52d", "ABCDEFGHIJKLMNOPQRSTUVWXYZ", "abcdefghijklmnopqrstuvwxyz", "0123456789",
	}
	if !slices.Equal(names, want) {
		t.Errorf("samples written = %q\nwant %q", names, want)
	}
}

func TestSmushWithoutDashS(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	wantRun(t, runGenerator(t, dir, []string{noSmushEnv}, "-out", ".", "-fonts", "standard", "-layouts", "smush", "-samples", "a"), 0)
	wantFiles(t, dir, map[string]string{"standard/smushing/a.md": (&golden{
		layout: "smush", sample: "a", args: "-S -w 80", art: fakeArt("a", "-f", "standard", "-S", "-w", "80"),
	}).file()})
}

// TestSmushProbe checks that the question whether figlet knows -s is asked with
// the font to draw. Any other font may be missing.
func TestSmushProbe(t *testing.T) {
	t.Parallel()

	got := runGenerator(t, t.TempDir(), nil, "-fontdir", "in", "-fonts", "small", "-layouts", "smush", "-samples", "a")
	wantRun(t, got, 0, "1 generated, 0 skipped")
	wantCalls(t, got, "-v", "-d in -f small -s", "-d in -f small -s -w 80")
}

func TestBadLists(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		args []string
		want string
	}{
		{"unknown layout", []string{"-layouts", "default ful"}, `unknown layout "ful"`},
		{"samples with one file name", []string{"-samples", "a.b x a,b"}, `samples "a.b" and "a,b" would both be written to a_b.md`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			wantRun(t, runGenerator(t, dir, nil, append(tt.args, "-fonts", "standard")...), 1, tt.want)
			wantFiles(t, dir, nil)
		})
	}
}

func TestScanDir(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) string {
		dir := t.TempDir()
		for _, name := range []string{"small.flf", "A Font.flf", "notes.txt", "folder.flf/notes.txt"} {
			writeFile(t, filepath.Join(dir, "in", name), "")
		}
		return dir
	}

	t.Run("default samples", func(t *testing.T) {
		t.Parallel()
		dir := setup(t)
		got := runGenerator(t, dir, nil, "-out", "out", "-scan-dir", "in", "-layouts", "default")
		wantRun(t, got, 0, "Discovered 2 fonts in in", "6 generated, 0 skipped")

		want := make(map[string]string)
		for _, font := range []string{"A Font", "small"} {
			for name, sample := range map[string]string{
				"Hello_World": "Hello, World!", "Testing_123": "Testing 123", "ABCDEFGHIJKLM": "ABCDEFGHIJKLM",
			} {
				want[font+"/default/"+name+".md"] = (&golden{
					font: font, fontDir: "in", sample: sample, art: fakeArt(sample, "-d", "in", "-f", font, "-w", "80"),
				}).file()
			}
		}
		wantFiles(t, filepath.Join(dir, "out"), want)
		wantCalls(t, got, "-v", "-d in -f A Font -w 80", "-d in -f small -w 80")
	})

	t.Run("with fonts, fontdir and samples", func(t *testing.T) {
		t.Parallel()
		dir := setup(t)
		got := runGenerator(t, dir, nil, "-out", "out", "-scan-dir", "in", "-fonts", "big",
			"-fontdir", "elsewhere", "-layouts", "default", "-samples", "a b a")
		wantRun(t, got, 0, "6 generated, 0 skipped")

		want := make(map[string]string)
		for _, font := range []string{"A Font", "small"} {
			for _, sample := range []string{"a", "b"} {
				want[font+"/default/"+sample+".md"] = (&golden{
					font: font, fontDir: "in", sample: sample, art: fakeArt(sample, "-d", "elsewhere", "-f", font, "-w", "80"),
				}).file()
			}
		}
		wantFiles(t, filepath.Join(dir, "out"), want)
		wantCalls(t, got, "-v", "-d elsewhere -f A Font -w 80", "-d elsewhere -f small -w 80")
	})

	t.Run("missing", func(t *testing.T) {
		t.Parallel()
		wantRun(t, runGenerator(t, t.TempDir(), nil, "-scan-dir", "missing"), 1, "Failed to scan directory missing")
	})

	// figlet opens only NAME.flf, and only in the directory it is given.
	for _, name := range []string{"Upper.FLF", "sub/deep.flf"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := setup(t)
			writeFile(t, filepath.Join(dir, "in", name), "")
			args := []string{"-out", "out", "-scan-dir", "in/", "-layouts", "default", "-samples", "a"}
			warning := "cannot use font " + filepath.Join("in", name)

			got := runGenerator(t, dir, nil, append(args, "-strict")...)
			wantRun(t, got, 1, warning)
			wantFiles(t, filepath.Join(dir, "out"), nil)

			got = runGenerator(t, dir, nil, args...)
			wantRun(t, got, 0, "Warning: skipped: "+warning, "Discovered 2 fonts in in/", "2 generated, 0 skipped")
		})
	}
}

// TestFigletOutput covers what the generator does with figlet's answers.
func TestFigletOutput(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		env  []string
		args []string
		want golden
	}{
		{"fontdir", nil, []string{"-fontdir", "in", "-fonts", "standard"},
			golden{art: fakeArt("a", "-d", "in", "-f", "standard", "-w", "80")}},
		{"-v fails", []string{failVersionEnv}, []string{"-fonts", "standard"},
			golden{version: "unknown", art: fakeArt("a", "-f", "standard", "-w", "80")}},
		{"no version", []string{noVersionEnv}, []string{"-fonts", "standard"},
			golden{version: "unknown", art: fakeArt("a", "-f", "standard", "-w", "80")}},
		{"not UTF-8", nil, []string{"-fonts", "cp437"}, golden{font: "cp437", art: "██┤"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			args := append([]string{"-out", ".", "-layouts", "default", "-samples", "a"}, tt.args...)
			wantRun(t, runGenerator(t, dir, tt.env, args...), 0, "1 generated, 0 skipped")
			tt.want.sample = "a"
			font := tt.args[len(tt.args)-1]
			wantFiles(t, dir, map[string]string{font + "/default/a.md": tt.want.file()})
		})
	}
}

func TestFailures(t *testing.T) {
	t.Parallel()

	standard := (&golden{sample: "a", art: fakeArt("a", "-f", "standard", "-w", "80")}).file()
	args := []string{"-out", "out", "-layouts", "default", "-samples", "a"}

	t.Run("figlet fails", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		wantRun(t, runGenerator(t, dir, nil, append(args, "-fonts", "broken standard")...), 0,
			"Warning: failed to generate art for broken/default/a", "1 generated, 1 skipped")
		wantFiles(t, filepath.Join(dir, "out"), map[string]string{"standard/default/a.md": standard})
	})

	t.Run("figlet fails, strict", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		wantRun(t, runGenerator(t, dir, nil, append(args, "-strict", "-fonts", "broken standard")...), 1,
			"failed to generate art for broken/default/a")
		wantFiles(t, filepath.Join(dir, "out"), nil)
	})

	t.Run("golden cannot be written", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, "out", "small", "default", "a.md", "x"), "in the way")
		wantRun(t, runGenerator(t, dir, nil, append(args, "-fonts", "small standard")...), 0,
			"Warning: failed to write file", "1 generated, 1 skipped")
		wantFiles(t, filepath.Join(dir, "out"), map[string]string{
			"small/default/a.md/x": "in the way", "standard/default/a.md": standard,
		})
	})

	t.Run("directory cannot be made", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, "out"), "in the way")
		wantRun(t, runGenerator(t, dir, nil, append(args, "-fonts", "standard")...), 1, "Failed to create directory")
	})
}

func TestSlugify(t *testing.T) {
	const (
		standardGoldens = "../../testdata/goldens/standard/default"
		compatGoldens   = "../../testdata/goldens-compat/1Row/default"
	)
	tests := []struct {
		sample, want string
		dir          string // where a committed golden has this name
	}{
		// defaultSamples
		{"Hello, World!", "Hello_World", standardGoldens},
		{"FIGgo 1.0", "FIGgo_1_0", standardGoldens},
		{`|/\[]{}()<>`, "95f0dac9", standardGoldens},
		{"The quick brown fox jumps over the lazy dog", "The_quick_brown_fox_jumps_over_the_lazy_dog", standardGoldens},
		{" ", "space", standardGoldens},
		{"a", "a", standardGoldens},
		{"   ", "three_spaces", standardGoldens},
		{"$$$$", "0d1a6f01", standardGoldens},
		{`!@#$%^&*()_+-=[]{}:;'",.<>?/\|`, "c4e3c52d", standardGoldens},
		{"ABCDEFGHIJKLMNOPQRSTUVWXYZ", "ABCDEFGHIJKLMNOPQRSTUVWXYZ", standardGoldens},
		{"abcdefghijklmnopqrstuvwxyz", "abcdefghijklmnopqrstuvwxyz", standardGoldens},
		{"0123456789", "0123456789", standardGoldens},
		// scanSamples
		{"Hello, World!", "Hello_World", compatGoldens},
		{"Testing 123", "Testing_123", compatGoldens},
		{"ABCDEFGHIJKLM", "ABCDEFGHIJKLM", compatGoldens},
		// others
		{"", "empty", ""},
		{"  ", "two_spaces", ""},
		{"    ", "1a0f564d", ""},
		{"_", "d2e2adf7", ""},
		{"é", "4a99557e", ""},
		{"né1", "n_1", ""},
		{"@AZaz09[`{/:", "AZaz09", ""},
		{"..a -- b..", "a_b", ""},
	}

	// The published module does not have testdata.
	_, err := os.Stat("../../testdata")
	haveGoldens := err == nil

	seen := make(map[string]bool)
	for _, tt := range tests {
		seen[tt.sample] = true
		if got := slugify(tt.sample); got != tt.want {
			t.Errorf("slugify(%q) = %q, want %q", tt.sample, got, tt.want)
		}
		if haveGoldens && tt.dir != "" {
			if _, err := os.Stat(filepath.Join(tt.dir, tt.want+".md")); err != nil {
				t.Errorf("no golden for %q: %v", tt.sample, err)
			}
		}
	}

	for _, samples := range [][]string{defaultSamples, scanSamples} {
		slugs := make(map[string]string)
		for _, sample := range samples {
			if !seen[sample] {
				t.Errorf("sample %q is not in the table", sample)
			}
			slug := slugify(sample)
			if other, ok := slugs[slug]; ok {
				t.Errorf("samples %q and %q are both written to %s.md", other, sample, slug)
			}
			slugs[slug] = sample
		}
	}
}

func TestGetLayoutName(t *testing.T) {
	for layout, want := range map[string]string{
		"default": "default", "full": "full-width", "kern": "kerning", "smush": "smushing", "ful": "",
	} {
		if got := getLayoutName(layout); got != want {
			t.Errorf("getLayoutName(%q) = %q, want %q", layout, got, want)
		}
	}
}

func TestCalculateChecksum(t *testing.T) {
	for data, want := range map[string]string{
		"":    "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		"abc": "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
	} {
		if got := calculateChecksum(data); got != want {
			t.Errorf("calculateChecksum(%q) = %s, want %s", data, got, want)
		}
	}
}

func TestTranscodeCP437Bytes(t *testing.T) {
	var low, high []byte
	for b := range 0x80 {
		low = append(low, byte(b))
		high = append(high, byte(b+0x80))
	}
	const wantHigh = "ÇüéâäàåçêëèïîìÄÅÉæÆôöòûùÿÖÜ¢£¥₧ƒ" +
		"áíóúñÑªº¿⌐¬½¼¡«»░▒▓│┤╡╢╖╕╣║╗╝╜╛┐" +
		"└┴┬├─┼╞╟╚╔╩╦╠═╬╧╨╤╥╙╘╒╓╫╪┘┌█▄▌▐▀" +
		"αßΓπΣσµτΦΘΩδ∞φε∩≡±≥≤⌠⌡÷≈°∙·√ⁿ²■\u00a0"

	if got := transcodeCP437Bytes(low); !bytes.Equal(got, low) {
		t.Errorf("ASCII changed: %q", got)
	}
	if got := string(transcodeCP437Bytes(high)); got != wantHigh {
		t.Errorf("0x80-0xFF = %q\nwant %q", got, wantHigh)
	}
}
