package figgo

import (
	"bytes"
	"encoding/binary"
	"encoding/gob"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
)

func loadTestFont(t *testing.T) *Font {
	t.Helper()
	font, err := LoadFont("fonts/standard.flf")
	if err != nil {
		t.Fatalf("LoadFont: %v", err)
	}
	return font
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	original := loadTestFont(t)

	data, err := encodeFont(original)
	if err != nil {
		t.Fatalf("encodeFont: %v", err)
	}

	decoded, err := decodeFont(data)
	if err != nil {
		t.Fatalf("decodeFont: %v", err)
	}

	// Verify metadata.
	if decoded.Name != original.Name {
		t.Errorf("Name: got %q, want %q", decoded.Name, original.Name)
	}
	if decoded.Layout != original.Layout {
		t.Errorf("Layout: got %d, want %d", decoded.Layout, original.Layout)
	}
	if decoded.Hardblank != original.Hardblank {
		t.Errorf("Hardblank: got %q, want %q", decoded.Hardblank, original.Hardblank)
	}
	if decoded.Height != original.Height {
		t.Errorf("Height: got %d, want %d", decoded.Height, original.Height)
	}
	if decoded.Baseline != original.Baseline {
		t.Errorf("Baseline: got %d, want %d", decoded.Baseline, original.Baseline)
	}
	if decoded.MaxLen != original.MaxLen {
		t.Errorf("MaxLen: got %d, want %d", decoded.MaxLen, original.MaxLen)
	}
	if decoded.OldLayout != original.OldLayout {
		t.Errorf("OldLayout: got %d, want %d", decoded.OldLayout, original.OldLayout)
	}
	if decoded.PrintDirection != original.PrintDirection {
		t.Errorf("PrintDirection: got %d, want %d", decoded.PrintDirection, original.PrintDirection)
	}
	if decoded.CommentLines != original.CommentLines {
		t.Errorf("CommentLines: got %d, want %d", decoded.CommentLines, original.CommentLines)
	}

	// Verify render output matches.
	origOut, err := Render("Hello", original)
	if err != nil {
		t.Fatalf("Render original: %v", err)
	}
	decodedOut, err := Render("Hello", decoded)
	if err != nil {
		t.Fatalf("Render decoded: %v", err)
	}
	if origOut != decodedOut {
		t.Errorf("Render output mismatch:\noriginal:\n%s\ndecoded:\n%s", origOut, decodedOut)
	}
}

func TestEncodeDecodeFullLayout(t *testing.T) {
	// A Full_Layout of 0 means full width, so it must not read as absent.
	for _, header := range []string{"", "0", "79"} {
		original := smushFont(t, 15, header)
		data, err := encodeFont(original)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := decodeFont(data)
		if err != nil {
			t.Fatal(err)
		}
		if original.fullLayoutSet != (header != "") {
			t.Errorf("Full_Layout %q: parsed as set %v", header, original.fullLayoutSet)
		}
		if decoded.fullLayout != original.fullLayout || decoded.fullLayoutSet != original.fullLayoutSet {
			t.Errorf("Full_Layout %q: got %d (set %v), want %d (set %v)", header,
				decoded.fullLayout, decoded.fullLayoutSet, original.fullLayout, original.fullLayoutSet)
		}
	}
}

// cacheLoaders returns the two ways to load a font through a cache, given its
// bytes and, when called, the path of a file that holds them.
func cacheLoaders(data []byte) map[string]func(c *FontCache, path string) (*Font, error) {
	return map[string]func(c *FontCache, path string) (*Font, error){
		"LoadFont":  func(c *FontCache, path string) (*Font, error) { return c.LoadFont(path) },
		"ParseFont": func(c *FontCache, _ string) (*Font, error) { return c.ParseFont(data) },
	}
}

// An entry written before Full_Layout was stored must be replaced, not used:
// it would smush the font by the wrong rules.
func TestDiskCacheReplacesVersion1(t *testing.T) {
	type version1Entry struct {
		Glyphs         map[rune][]string
		Name           string
		Layout         uint32
		Hardblank      rune
		Height         int
		Baseline       int
		MaxLen         int
		OldLayout      int
		PrintDirection int
		CommentLines   int
	}

	data := smushFontFile(0, "79")
	hash := contentHash(data)
	font, err := ParseFontBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	want, err := Render("abcdefgh", font, WithLayout(FitSmushing))
	if err != nil {
		t.Fatal(err)
	}

	old := bytes.NewBuffer(append(diskCacheMagic[:], 1, 0))
	err = gob.NewEncoder(old).Encode(version1Entry{
		Glyphs: font.glyphs, Name: "old", Layout: uint32(font.Layout), Hardblank: font.Hardblank,
		Height: font.Height, Baseline: font.Baseline, MaxLen: font.MaxLen, OldLayout: font.OldLayout,
	})
	if err != nil {
		t.Fatal(err)
	}

	for name, load := range cacheLoaders(data) {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "font.flf")
			gobPath := filepath.Join(dir, hash+".gob")
			for file, content := range map[string][]byte{
				path:                            data,
				gobPath:                         old.Bytes(),
				filepath.Join(dir, "meta.json"): []byte(`{"version":1,"entries":[{"hash":"` + hash + `"}]}`),
			} {
				if err := os.WriteFile(file, content, 0o600); err != nil {
					t.Fatal(err)
				}
			}

			// The second cache reads what the first one wrote.
			for _, source := range []string{"version 1 entry", "rebuilt entry"} {
				cache := NewFontCache(0, WithDiskCache(DiskCacheConfig{Dir: dir}))
				got, err := load(cache, path)
				if err != nil {
					t.Fatalf("%s: %v", source, err)
				}
				out, err := Render("abcdefgh", got, WithLayout(FitSmushing))
				if err != nil || out != want {
					t.Errorf("%s: got %q, error %v; want %q", source, out, err, want)
				}

				entry, err := os.ReadFile(gobPath)
				if err != nil {
					t.Fatal(err)
				}
				if version := binary.LittleEndian.Uint16(entry[6:]); version != 2 {
					t.Errorf("%s: version %d on disk afterwards, want 2", source, version)
				}
			}
			if newDiskCache(DiskCacheConfig{Dir: dir}).get(hash) == nil {
				t.Error("the rebuilt entry does not load")
			}
		})
	}
}

func TestDecodeInvalidData(t *testing.T) {
	tests := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"too short", []byte{1, 2, 3}},
		{"bad magic", []byte("BADMAGXX")},
		{"bad version", append(diskCacheMagic[:], 0xFF, 0xFF)},
		{"truncated gob", append(append(diskCacheMagic[:], 1, 0), 0xFF, 0xFF)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := decodeFont(tt.data)
			if err == nil {
				t.Error("expected error, got nil")
			}
		})
	}
}

// damagedFontData is the font that damagedFonts damages. Its text needs the
// hardblank, the smushing rules and the space glyph to come out right.
var damagedFontData = fuzzFont("flf2a$ 2 1 10 1 0 0 129 0", " C$", "|_C")

const damagedFontText = "ab a"

// damagedFonts each break one thing in a way the parser never does. Every one of
// them made Render panic, fail, or draw something else.
var damagedFonts = map[string]func(f *Font){
	"height negative": func(f *Font) { f.Height = -1 },
	"height zero": func(f *Font) {
		f.Height = 0
		for r := range f.glyphs {
			f.glyphs[r] = nil
		}
	},
	"height huge":               func(f *Font) { f.Height = math.MaxInt },
	"height above the rows":     func(f *Font) { f.Height = 3 },
	"glyph short of a row":      func(f *Font) { f.glyphs['a'] = f.glyphs['a'][:1] },
	"glyph row not UTF-8":       func(f *Font) { f.glyphs['a'][0] = " \xe1$" },
	"glyph row with a newline":  func(f *Font) { f.glyphs['a'][0] = " \n$" },
	"no glyphs":                 func(f *Font) { f.glyphs = nil },
	"no space glyph":            func(f *Font) { delete(f.glyphs, ' ') },
	"direction out of range":    func(f *Font) { f.PrintDirection = 2 },
	"hardblank lost":            func(f *Font) { f.Hardblank = 0 },
	"hardblank a space":         func(f *Font) { f.Hardblank = ' ' },
	"hardblank not a character": func(f *Font) { f.Hardblank = -1 },
	"layout conflicting":        func(f *Font) { f.Layout = FitKerning | FitSmushing },
	"layout not the header's":   func(f *Font) { f.Layout = FitFullWidth },
}

// damagedEntry returns the disk cache entry for damagedFontData after damage.
func damagedEntry(t *testing.T, damage func(f *Font)) []byte {
	t.Helper()
	font, err := ParseFontBytes(damagedFontData)
	if err != nil {
		t.Fatal(err)
	}
	damage(font)
	entry, err := encodeFont(font)
	if err != nil {
		t.Fatal(err)
	}
	return entry
}

func TestDecodeDamagedFont(t *testing.T) {
	for name, damage := range damagedFonts {
		t.Run(name, func(t *testing.T) {
			if font, err := decodeFont(damagedEntry(t, damage)); err == nil {
				t.Errorf("decoded %+v, want an error", font)
			}
		})
	}
}

// A damaged entry must not reach the caller: the font is parsed again, and the
// entry is replaced so that the next start finds a good one.
func TestDiskCacheReplacesDamagedEntry(t *testing.T) {
	font, err := ParseFontBytes(damagedFontData)
	if err != nil {
		t.Fatal(err)
	}
	want, err := Render(damagedFontText, font)
	if err != nil {
		t.Fatal(err)
	}

	for loader, load := range cacheLoaders(damagedFontData) {
		for name, damage := range damagedFonts {
			t.Run(loader+"/"+name, func(t *testing.T) {
				dir := t.TempDir()
				path := filepath.Join(dir, "font.flf")
				if err := os.WriteFile(path, damagedFontData, 0o600); err != nil {
					t.Fatal(err)
				}

				// A new cache on the same directory stands for a new start. The
				// first writes the entry, which is then damaged. The second must
				// replace it, and the third must find the replacement.
				gobPath := filepath.Join(dir, contentHash(damagedFontData)+".gob")
				for start, wantHits := range []uint64{0, 0, 1} {
					cache := NewFontCache(5, WithDiskCache(DiskCacheConfig{Dir: dir}))
					got, err := load(cache, path)
					if err != nil {
						t.Fatalf("start %d: %v", start, err)
					}
					if hits := cache.Stats().Hits; hits != wantHits {
						t.Errorf("start %d: %d cache hits, want %d", start, hits, wantHits)
					}
					out, err := Render(damagedFontText, got)
					if err != nil || out != want {
						t.Errorf("start %d: got %q, error %v; want %q", start, out, err, want)
					}

					if start == 0 {
						if err := os.WriteFile(gobPath, damagedEntry(t, damage), 0o600); err != nil {
							t.Fatal(err)
						}
					}
				}
			})
		}
	}
}

// Every font the parser accepts must survive the cache. One that did not would be
// parsed again on every load.
func TestDecodeAcceptsParsedFonts(t *testing.T) {
	fonts := fuzzFontSeeds(t)
	for _, name := range []string{"standard", "slant", "small", "big"} {
		data, err := os.ReadFile("fonts/" + name + ".flf")
		if err != nil {
			t.Fatal(err)
		}
		fonts = append(fonts, data)
	}
	// Only the required space glyph, a header at odds with itself, and values
	// that the parser takes as they are.
	fonts = append(fonts,
		[]byte("flf2a$ 1 1 1 -1 0\n@\n"),
		fuzzFont("flf2a$ 1 9 1 -1 0 1 -2 -5", "C"),
		fuzzFont("flf2a\t 1 -4 1 63 0 x y z", "C\r\x00"),
		fuzzFont("flf2a\uFFFD 1 1 1 0 0", "\uFFFD"),
	)

	parsed := 0
	for i, data := range fonts {
		font, err := ParseFontBytes(data)
		if err != nil {
			continue
		}
		parsed++
		entry, err := encodeFont(font)
		if err != nil {
			t.Fatal(err)
		}
		got, err := decodeFont(entry)
		if err != nil {
			t.Errorf("font %d: %v", i, err)
		} else if !reflect.DeepEqual(got, font) {
			t.Errorf("font %d changed: got %+v, want %+v", i, got, font)
		}
	}
	if want := len(fonts) - 2; parsed != want {
		t.Errorf("%d fonts parsed, want %d: all but the two with huge header counts", parsed, want)
	}
}

func TestDiskCacheGetPut(t *testing.T) {
	dir := t.TempDir()
	dc := newDiskCache(DiskCacheConfig{Dir: dir, MaxEntries: 5})
	if dc == nil {
		t.Fatal("newDiskCache returned nil")
	}

	font := loadTestFont(t)
	hash := "testhash123"

	// Miss.
	if got := dc.get(hash); got != nil {
		t.Fatal("expected nil on cache miss")
	}

	// Put.
	dc.put(hash, font)

	// Hit.
	got := dc.get(hash)
	if got == nil {
		t.Fatal("expected cache hit")
	}

	// Verify render matches.
	origOut, _ := Render("Test", font)
	gotOut, _ := Render("Test", got)
	if origOut != gotOut {
		t.Error("render output mismatch after disk cache round-trip")
	}

	// Verify .gob file exists.
	if _, err := os.Stat(filepath.Join(dir, hash+".gob")); err != nil {
		t.Errorf("expected .gob file: %v", err)
	}

	// Verify meta.json exists.
	if _, err := os.Stat(filepath.Join(dir, "meta.json")); err != nil {
		t.Errorf("expected meta.json: %v", err)
	}
}

func TestDiskCacheLRUEviction(t *testing.T) {
	dir := t.TempDir()
	dc := newDiskCache(DiskCacheConfig{Dir: dir, MaxEntries: 3})

	font := loadTestFont(t)

	// Fill cache beyond capacity.
	dc.put("hash1", font)
	dc.put("hash2", font)
	dc.put("hash3", font)
	dc.put("hash4", font) // should evict hash1

	// hash1 should be evicted.
	if _, err := os.Stat(filepath.Join(dir, "hash1.gob")); !os.IsNotExist(err) {
		t.Error("expected hash1.gob to be evicted")
	}
	if dc.get("hash1") != nil {
		t.Error("expected hash1 to be evicted from meta")
	}

	// hash2-4 should still be present.
	for _, h := range []string{"hash2", "hash3", "hash4"} {
		if dc.get(h) == nil {
			t.Errorf("expected %s to be present", h)
		}
	}
}

func TestDiskCacheLRUAccessOrder(t *testing.T) {
	dir := t.TempDir()
	dc := newDiskCache(DiskCacheConfig{Dir: dir, MaxEntries: 3})

	font := loadTestFont(t)

	dc.put("hash1", font)
	dc.put("hash2", font)
	dc.put("hash3", font)

	// Access hash1 to make it MRU.
	dc.get("hash1")

	// Add hash4 — should evict hash2 (LRU), not hash1.
	dc.put("hash4", font)

	if dc.get("hash1") == nil {
		t.Error("hash1 should survive (was accessed recently)")
	}
	if dc.get("hash2") != nil {
		t.Error("hash2 should be evicted (LRU)")
	}
}

func TestDiskCacheCorruptFile(t *testing.T) {
	dir := t.TempDir()
	dc := newDiskCache(DiskCacheConfig{Dir: dir, MaxEntries: 5})

	font := loadTestFont(t)
	dc.put("hashX", font)

	// Corrupt the .gob file.
	os.WriteFile(filepath.Join(dir, "hashX.gob"), []byte("corrupt"), 0o644)

	// Should silently return nil and clean up.
	if got := dc.get("hashX"); got != nil {
		t.Error("expected nil for corrupt cache entry")
	}

	// Entry should be removed from meta.
	if dc.findEntry("hashX") >= 0 {
		t.Error("corrupt entry should be removed from meta")
	}
}

func TestDiskCacheMissingFile(t *testing.T) {
	dir := t.TempDir()
	dc := newDiskCache(DiskCacheConfig{Dir: dir, MaxEntries: 5})

	font := loadTestFont(t)
	dc.put("hashY", font)

	// Delete the .gob file.
	os.Remove(filepath.Join(dir, "hashY.gob"))

	// Should silently return nil and clean up meta.
	if got := dc.get("hashY"); got != nil {
		t.Error("expected nil for missing cache file")
	}
	if dc.findEntry("hashY") >= 0 {
		t.Error("missing entry should be removed from meta")
	}
}

func TestDiskCacheClear(t *testing.T) {
	dir := t.TempDir()
	dc := newDiskCache(DiskCacheConfig{Dir: dir, MaxEntries: 5})

	font := loadTestFont(t)
	dc.put("h1", font)
	dc.put("h2", font)

	dc.clear()

	if dc.get("h1") != nil || dc.get("h2") != nil {
		t.Error("cache should be empty after clear")
	}

	// .gob files should be removed.
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".gob" {
			t.Errorf("expected .gob files to be removed, found %s", e.Name())
		}
	}
}

func TestDiskCacheDuplicatePut(t *testing.T) {
	dir := t.TempDir()
	dc := newDiskCache(DiskCacheConfig{Dir: dir, MaxEntries: 5})

	font := loadTestFont(t)
	dc.put("dup", font)
	dc.put("dup", font) // should be no-op

	if len(dc.meta.Entries) != 1 {
		t.Errorf("expected 1 meta entry, got %d", len(dc.meta.Entries))
	}
}

func TestDiskCacheConcurrentAccess(t *testing.T) {
	dir := t.TempDir()
	dc := newDiskCache(DiskCacheConfig{Dir: dir, MaxEntries: 20})

	font := loadTestFont(t)

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			hash := "concurrent" + string(rune('0'+i))
			dc.put(hash, font)
			dc.get(hash)
		}(i)
	}
	wg.Wait()
}

func TestFontCacheWithDiskCache(t *testing.T) {
	dir := t.TempDir()
	cfg := DiskCacheConfig{Dir: dir, MaxEntries: 5}

	cache1 := NewFontCache(10, WithDiskCache(cfg))

	// Load via file path — populates both memory and disk caches.
	font1, err := cache1.LoadFont("fonts/standard.flf")
	if err != nil {
		t.Fatalf("LoadFont: %v", err)
	}

	// Create a fresh in-memory cache pointing at the same disk dir.
	cache2 := NewFontCache(10, WithDiskCache(cfg))

	// Load again — should hit disk cache.
	font2, err := cache2.LoadFont("fonts/standard.flf")
	if err != nil {
		t.Fatalf("LoadFont from disk: %v", err)
	}

	out1, _ := Render("Hi", font1)
	out2, _ := Render("Hi", font2)
	if out1 != out2 {
		t.Error("render output mismatch after disk cache recovery")
	}
}

func TestFontCacheParseFontWithDiskCache(t *testing.T) {
	dir := t.TempDir()
	cfg := DiskCacheConfig{Dir: dir, MaxEntries: 5}

	data, err := os.ReadFile("fonts/small.flf")
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}

	cache1 := NewFontCache(10, WithDiskCache(cfg))

	// Parse — populates disk cache.
	font1, err := cache1.ParseFont(data)
	if err != nil {
		t.Fatalf("ParseFont: %v", err)
	}

	// Fresh in-memory cache, same disk dir.
	cache2 := NewFontCache(10, WithDiskCache(cfg))

	// Parse again — should hit disk cache.
	font2, err := cache2.ParseFont(data)
	if err != nil {
		t.Fatalf("ParseFont from disk: %v", err)
	}

	out1, _ := Render("Test", font1)
	out2, _ := Render("Test", font2)
	if out1 != out2 {
		t.Error("render output mismatch after disk cache recovery for ParseFont")
	}
}

func TestEnableDefaultDiskCache(t *testing.T) {
	// Save and restore the default cache.
	saved := defaultCache
	defer func() { defaultCache = saved }()

	dir := t.TempDir()
	EnableDefaultDiskCache(DiskCacheConfig{Dir: dir, MaxEntries: 5})

	if defaultCache.disk == nil {
		t.Error("expected disk cache to be enabled on default cache")
	}

	_, err := LoadFontCached("fonts/standard.flf")
	if err != nil {
		t.Fatalf("LoadFontCached: %v", err)
	}

	// Verify a .gob file was created.
	entries, _ := os.ReadDir(dir)
	gobCount := 0
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".gob" {
			gobCount++
		}
	}
	if gobCount == 0 {
		t.Error("expected at least one .gob file in disk cache dir")
	}
}

func BenchmarkDiskCacheDecode(b *testing.B) {
	font := loadBenchFont(b)

	data, err := encodeFont(font)
	if err != nil {
		b.Fatalf("encodeFont: %v", err)
	}

	b.ResetTimer()
	for b.Loop() {
		_, err := decodeFont(data)
		if err != nil {
			b.Fatalf("decodeFont: %v", err)
		}
	}
}

func BenchmarkDiskCacheVsParse(b *testing.B) {
	raw, err := os.ReadFile("fonts/standard.flf")
	if err != nil {
		b.Fatalf("ReadFile: %v", err)
	}

	font, err := ParseFontBytes(raw)
	if err != nil {
		b.Fatalf("ParseFontBytes: %v", err)
	}
	encoded, err := encodeFont(font)
	if err != nil {
		b.Fatalf("encodeFont: %v", err)
	}

	b.Run("Parse", func(b *testing.B) {
		for b.Loop() {
			_, err := ParseFontBytes(raw)
			if err != nil {
				b.Fatalf("ParseFontBytes: %v", err)
			}
		}
	})

	b.Run("DiskDecode", func(b *testing.B) {
		for b.Loop() {
			_, err := decodeFont(encoded)
			if err != nil {
				b.Fatalf("decodeFont: %v", err)
			}
		}
	})
}

func loadBenchFont(b *testing.B) *Font {
	b.Helper()
	font, err := LoadFont("fonts/standard.flf")
	if err != nil {
		b.Fatalf("LoadFont: %v", err)
	}
	return font
}
