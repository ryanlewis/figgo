package figgo

import (
	"archive/zip"
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
)

// figgoErrors are the exported errors that these tests tell apart.
var figgoErrors = []error{
	ErrUnknownFont, ErrUnsupportedRune, ErrBadFontFormat,
	ErrLayoutConflict, ErrInvalidOldLayout, ErrInvalidFullLayout,
}

// checkError checks the text of err, that it matches every error in want, also
// after a caller wraps it, and that it matches no other figgo error.
func checkError(t *testing.T, err error, text string, want ...error) {
	t.Helper()
	if err == nil {
		t.Fatal("got no error")
	}
	if err.Error() != text {
		t.Errorf("got text %q, want %q", err, text)
	}
	wrapped := fmt.Errorf("load: %w", err)
	expected := make(map[error]bool)
	for _, target := range want {
		expected[target] = true
		if !errors.Is(err, target) || !errors.Is(wrapped, target) {
			t.Errorf("error %q does not match %q", err, target)
		}
	}
	for _, target := range figgoErrors {
		if !expected[target] && errors.Is(err, target) {
			t.Errorf("error %q matches %q", err, target)
		}
	}
}

// zipFile returns an archive with one entry.
func zipFile(t *testing.T, name string, content []byte, method uint16) []byte {
	t.Helper()
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: method})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return archive.Bytes()
}

// fontLoader is one way to load a font.
type fontLoader struct {
	prefix string // what it puts before a parse error; %s is the path of the file
	// load gets the font and the directory of a file font.flf that holds it.
	load func(data []byte, dir string) (*Font, error)
}

// fontLoaders returns every way to load a font.
func fontLoaders() map[string]fontLoader {
	file := func(dir string) string { return filepath.Join(dir, "font.flf") }
	onDisk := func(dir string) *FontCache {
		return NewFontCache(1, WithDiskCache(DiskCacheConfig{Dir: filepath.Join(dir, "cache")}))
	}
	return map[string]fontLoader{
		"ParseFont":           {"", func(data []byte, _ string) (*Font, error) { return ParseFont(bytes.NewReader(data)) }},
		"ParseFontBytes":      {"", func(data []byte, _ string) (*Font, error) { return ParseFontBytes(data) }},
		"ParseFontCached":     {"", func(data []byte, _ string) (*Font, error) { return ParseFontCached(data) }},
		"FontCache.ParseFont": {"", func(data []byte, dir string) (*Font, error) { return onDisk(dir).ParseFont(data) }},
		"LoadFont": {"failed to parse font %s: ", func(_ []byte, dir string) (*Font, error) {
			return LoadFont(file(dir))
		}},
		"LoadFontDir": {"failed to parse font font.flf: ", func(_ []byte, dir string) (*Font, error) {
			return LoadFontDir(dir, "font.flf")
		}},
		"LoadFontFS": {"failed to parse font font.flf: ", func(_ []byte, dir string) (*Font, error) {
			return LoadFontFS(os.DirFS(dir), "font.flf")
		}},
		"LoadFontCached":     {"", func(_ []byte, dir string) (*Font, error) { return LoadFontCached(file(dir)) }},
		"FontCache.LoadFont": {"", func(_ []byte, dir string) (*Font, error) { return onDisk(dir).LoadFont(file(dir)) }},
	}
}

func TestBadFontErrors(t *testing.T) {
	badChecksum := zipFile(t, "font.flf", fuzzFont("flf2a$ 1 1 1 0 0", "C"), zip.Store)
	badChecksum[len("PK\x03\x04")+26+len("font.flf")]++ // first byte of the content
	unknownMethod := bytes.ReplaceAll(zipFile(t, "font.flf", nil, zip.Store),
		[]byte("\x14\x00\x08\x00\x00\x00"), []byte("\x14\x00\x08\x00\x63\x00"))
	const tooLarge = maxZipSize + 1

	tests := []struct {
		name  string
		data  []byte
		text  string
		cause error // an error underneath that must also match, if any
	}{
		{"empty", nil, "empty font data", nil},
		{"not a font", []byte("hello world"), "invalid signature: expected 'flf2a', got \"hello\"", nil},
		{"height not a number", []byte("flf2a$ x 1 1 0 0\n"),
			`invalid height: strconv.Atoi: parsing "x": invalid syntax`, strconv.ErrSyntax},
		{"bad direction", []byte("flf2a$ 1 1 1 0 0 2\n"), "invalid print direction: 2 (must be 0 or 1)", nil},
		{"bad old layout", fuzzFont("flf2a$ 1 1 1 64 0", "C"),
			"failed to normalize layout from font header: invalid OldLayout: must be in range -1..63", ErrInvalidOldLayout},
		{"cut off in the comments", []byte("flf2a$ 1 1 1 0 2\na\n"),
			"unexpected EOF: expected 2 comment lines, got 1", nil},
		{"cut off in the space glyph", []byte("flf2a$ 2 1 1 0 0\n@\n"),
			"error parsing glyph for character 32 (space): unexpected EOF: expected 2 lines, got 1: unexpected EOF",
			io.ErrUnexpectedEOF},
		{"line too long", []byte("flf2a$ 1 1 1 0 1\n" + strings.Repeat("x", 4<<20+1)),
			"error reading comment line 1: bufio.Scanner: token too long", bufio.ErrTooLong},
		{"zip cut off", []byte("PK\x03\x04"),
			"failed to open ZIP archive: zip: not a valid zip file", zip.ErrFormat},
		{"zip empty", []byte("PK\x05\x06" + strings.Repeat("\x00", 18)), "ZIP archive is empty", nil},
		{"zip without a file", zipFile(t, "fonts/", nil, zip.Store),
			"ZIP archive contains only directories, no font files", nil},
		{"zip with a bad font", zipFile(t, "font.flf", []byte("hello world"), zip.Deflate),
			"failed to parse font from ZIP: invalid signature: expected 'flf2a', got \"hello\"", nil},
		{"zip with a bad old layout", zipFile(t, "font.flf", fuzzFont("flf2a$ 1 1 1 64 0", "C"), zip.Deflate),
			"failed to normalize layout from font header: invalid OldLayout: must be in range -1..63", ErrInvalidOldLayout},
		{"zip with a bad checksum", badChecksum,
			"failed to read font file from ZIP: zip: checksum error", zip.ErrChecksum},
		{"zip with an unknown method", unknownMethod,
			"failed to open font file in ZIP: zip: unsupported compression algorithm", zip.ErrAlgorithm},
		{"zip too large", []byte("PK\x03\x04" + strings.Repeat("\x00", tooLarge-4)),
			"ZIP archive exceeds maximum size of 5242880 bytes", nil},
		{"zip entry too large", zipFile(t, "font.flf", make([]byte, tooLarge), zip.Deflate),
			"font file exceeds maximum size of 5242880 bytes", nil},
	}
	for _, tt := range tests {
		dir := t.TempDir()
		path := filepath.Join(dir, "font.flf")
		if err := os.WriteFile(path, tt.data, 0o600); err != nil {
			t.Fatal(err)
		}
		want := []error{ErrBadFontFormat}
		if tt.cause != nil {
			want = append(want, tt.cause)
		}
		for name, loader := range fontLoaders() {
			t.Run(tt.name+"/"+name, func(t *testing.T) {
				_, err := loader.load(tt.data, dir)
				checkError(t, err, strings.Replace(loader.prefix, "%s", path, 1)+tt.text, want...)
			})
		}
	}
}

// Failing to read a font says nothing about its format.
func TestFontReadErrors(t *testing.T) {
	errDisk := errors.New("disk on fire")
	for start, text := range map[string]string{
		"":                 "failed to read font data: disk on fire",
		"flf2a$ 1 1 1 0 0": "error reading font data: disk on fire",
		"PK\x03\x04":       "failed to read ZIP data: disk on fire",
	} {
		t.Run(fmt.Sprintf("reader fails after %q", start), func(t *testing.T) {
			_, err := ParseFont(io.MultiReader(strings.NewReader(start), iotest.ErrReader(errDisk)))
			checkError(t, err, text, errDisk)
		})
	}

	for name, loader := range fontLoaders() {
		if strings.Contains(name, "Parse") {
			continue // reads no file
		}
		t.Run("missing file/"+name, func(t *testing.T) {
			_, err := loader.load(nil, t.TempDir())
			if !errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrBadFontFormat) {
				t.Errorf("got %v, want only fs.ErrNotExist", err)
			}
		})
		t.Run("directory/"+name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "font.flf"), 0o700); err != nil {
				t.Fatal(err)
			}
			if _, err := loader.load(nil, dir); err == nil || errors.Is(err, ErrBadFontFormat) {
				t.Errorf("got %v, want an error other than ErrBadFontFormat", err)
			}
		})
	}
}

func TestRenderErrors(t *testing.T) {
	font, err := ParseFontBytes(fuzzFont("flf2a$ 1 1 1 0 0", "C"))
	if err != nil {
		t.Fatal(err)
	}
	// Right-aligning so many rows takes more space than one line may use.
	const height = 20000
	tall, err := ParseFontBytes([]byte(fmt.Sprintf("flf2a$ %d 1 1 0 0\n", height) + strings.Repeat("x@\n", height)))
	if err != nil {
		t.Fatal(err)
	}
	errWrite := errors.New("pipe closed")

	tests := []struct {
		name string
		font *Font
		text string
		opts []Option
		want string
		is   error
	}{
		{"no font", nil, "a", nil, "unknown font", ErrUnknownFont},
		{"unsupported rune", font, "a世", nil, "unsupported rune: 世", ErrUnsupportedRune},
		{"unsupported replacement", font, "a世", []Option{WithUnknownRune('界')}, "unsupported rune: 世", ErrUnsupportedRune},
		{"line too large", tall, " ", []Option{WithPrintDirection(1), WithWidth(1000)},
			"line too large to draw: its 20000 rows would take more buffer space than the 16777216 characters allowed for one line",
			ErrBadFontFormat},
		{"layout conflict", font, "a", []Option{WithLayout(FitKerning | FitSmushing)},
			"layout conflict: multiple fitting modes set: multiple fitting modes set (FitKerning + FitSmushing)", ErrLayoutConflict},
	}
	for _, tt := range tests {
		t.Run(tt.name+"/Render", func(t *testing.T) {
			_, err := Render(tt.text, tt.font, tt.opts...)
			checkError(t, err, tt.want, tt.is)
		})
		t.Run(tt.name+"/RenderTo", func(t *testing.T) {
			checkError(t, RenderTo(io.Discard, tt.text, tt.font, tt.opts...), tt.want, tt.is)
		})
	}

	t.Run("writer fails", func(t *testing.T) {
		r, w := io.Pipe()
		r.CloseWithError(errWrite)
		checkError(t, RenderTo(w, "a", font), "pipe closed", errWrite)
	})
}
