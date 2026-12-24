package figgo

import (
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

// checkCacheInvariants verifies that the map and the LRU list hold the same
// entries, that the list links agree in both directions, and that the size
// limit holds.
func checkCacheInvariants(t *testing.T, c *FontCache) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.maxSize > 0 && len(c.fonts) > c.maxSize {
		t.Errorf("map holds %d fonts, limit is %d", len(c.fonts), c.maxSize)
	}

	nodes := 0
	var prev *lruNode
	// The bound stops the walk if a broken list has a cycle.
	for n := c.lru.head; n != nil && nodes <= len(c.fonts); n = n.next {
		if n.prev != prev {
			t.Errorf("node %q: prev link does not match the forward walk", n.key)
		}
		if entry := c.fonts[n.key]; entry == nil || entry.lruNode != n {
			t.Errorf("node %q is in the list but not in the map", n.key)
		}
		prev = n
		nodes++
	}
	if c.lru.tail != prev {
		t.Error("tail is not the last node of the forward walk")
	}
	if nodes != len(c.fonts) || c.lru.size != len(c.fonts) {
		t.Errorf("list walk = %d nodes, list size = %d, map = %d fonts", nodes, c.lru.size, len(c.fonts))
	}
}

// TestFontCacheLookupDuringRemoval removes an entry while a lookup of it is in
// progress. Each round parks a lookup on the lock, lets it in, and queues the
// removal right behind it, so a lookup that takes the lock twice has the removal
// land in between. Correct locking passes whichever side goes first.
func TestFontCacheLookupDuringRemoval(t *testing.T) {
	tests := []struct {
		name   string
		remove func(*FontCache)
	}{
		{"evict", func(c *FontCache) { c.put("newest", &Font{}) }},
		{"clear", (*FontCache).Clear},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for round := 0; round < 100 && !t.Failed(); round++ {
				c := NewFontCache(2)
				c.put("old", &Font{})
				c.put("new", &Font{})

				c.mu.Lock()
				panicked := make(chan any, 1)
				go func() {
					defer func() { panicked <- recover() }()
					c.lookup("old")
				}()
				time.Sleep(100 * time.Microsecond) // let the lookup reach the lock
				c.mu.Unlock()
				tt.remove(c)

				if p := <-panicked; p != nil {
					t.Errorf("lookup panicked: %v", p)
				}
				if !c.mu.TryLock() {
					t.Fatal("lookup returned with the lock still held")
				}
				c.mu.Unlock()
				checkCacheInvariants(t, c)
			}
		})
	}
}

func TestFontCacheConcurrentUse(t *testing.T) {
	const (
		maxSize    = 2
		keys       = 6
		goroutines = 8
		rounds     = 4000
	)

	for _, withClear := range []bool{false, true} {
		t.Run("clear="+strconv.FormatBool(withClear), func(t *testing.T) {
			c := NewFontCache(maxSize)
			var wg sync.WaitGroup
			for g := 0; g < goroutines; g++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for i := 0; i < rounds; i++ {
						if withClear && g == 0 {
							c.Clear()
							continue
						}
						key := strconv.Itoa((i*7 + g) % keys)
						if _, ok := c.lookup(key); !ok {
							c.put(key, &Font{})
						}
						if size := c.Stats().Size; size > maxSize {
							t.Errorf("Stats().Size = %d, limit is %d", size, maxSize)
							return
						}
					}
				}()
			}
			wg.Wait()
			checkCacheInvariants(t, c)
		})
	}
}

// TestFontCacheNames checks that the cache names fonts as the uncached loaders
// do, whichever route a font takes and whatever was cached before it.
func TestFontCacheNames(t *testing.T) {
	data, err := os.ReadFile("fonts/small.flf")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	aa, bb := filepath.Join(dir, "aa.flf"), filepath.Join(dir, "bb.v2.flf")
	for _, path := range []string{aa, bb} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	const (
		parse   = "parse"   // ParseFont(data); any other step is a path to load
		restart = "restart" // empty the memory cache, keep the disk cache
	)
	wantNames := map[string]string{aa: "aa", bb: "bb.v2", parse: ""}

	tests := []struct {
		name  string
		steps []string
	}{
		{"load twice", []string{aa, aa}},
		{"load after restart", []string{aa, restart, aa}},
		{"same content at two paths", []string{aa, bb, aa}},
		{"other path after restart", []string{aa, restart, bb}},
		{"parse twice", []string{parse, parse}},
		{"parse after restart", []string{parse, restart, parse}},
		{"parse then load", []string{parse, aa, parse}},
		{"load then parse", []string{aa, parse, aa}},
		{"load, restart, parse", []string{aa, restart, parse}},
	}

	for _, withDisk := range []bool{false, true} {
		for _, tt := range tests {
			t.Run(tt.name+"/disk="+strconv.FormatBool(withDisk), func(t *testing.T) {
				var opts []CacheOption
				if withDisk {
					opts = append(opts, WithDiskCache(DiskCacheConfig{Dir: t.TempDir()}))
				}
				c := NewFontCache(10, opts...)
				fonts := make([]*Font, len(tt.steps))
				for i, step := range tt.steps {
					var err error
					switch step {
					case restart:
						c = NewFontCache(10, opts...)
						continue
					case parse:
						fonts[i], err = c.ParseFont(data)
					default:
						fonts[i], err = c.LoadFont(step)
					}
					if err != nil {
						t.Fatalf("step %d: %v", i, err)
					}
				}
				// Checked at the end, so a later step that renames a font an
				// earlier one returned is caught too.
				for i, font := range fonts {
					if font != nil && font.Name != wantNames[tt.steps[i]] {
						t.Errorf("step %d: Name = %q, want %q", i, font.Name, wantNames[tt.steps[i]])
					}
				}
			})
		}
	}

	// The expectations above must be what the uncached loader gives.
	for _, path := range []string{aa, bb} {
		if font, err := LoadFont(path); err != nil || font.Name != wantNames[path] {
			t.Errorf("LoadFont(%q) = %+v, %v; want name %q", path, font, err, wantNames[path])
		}
	}
}

// TestFontCacheIgnoresStoredName covers disk entries written by versions that
// stored the name of whichever path was loaded first.
func TestFontCacheIgnoresStoredName(t *testing.T) {
	const path = "fonts/small.flf"
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := ParseFontBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	stored.Name = "other.flf"
	stored.CommentLines = 9999 // shows that the font came from disk

	cfg := DiskCacheConfig{Dir: t.TempDir()}
	newDiskCache(cfg).put(contentHash(data), stored)
	c := NewFontCache(10, WithDiskCache(cfg))

	loaded, err := c.LoadFont(path)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := c.ParseFont(data)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.CommentLines != 9999 || parsed.CommentLines != 9999 {
		t.Fatal("fonts did not come from the disk cache")
	}
	if loaded.Name != "small" {
		t.Errorf("LoadFont: Name = %q, want %q", loaded.Name, "small")
	}
	if parsed.Name != "" {
		t.Errorf("ParseFont: Name = %q, want it empty", parsed.Name)
	}
}

// statsFixture writes two fonts and an invalid one to a directory, and returns
// the two ways to request them from a cache by name. An unknown name is a read
// error for load and empty input for parse.
func statsFixture(t *testing.T) (load, parse func(c *FontCache, name string) error) {
	t.Helper()
	contents := map[string][]byte{"bad": []byte("not a font")}
	for name, src := range map[string]string{"a": "fonts/small.flf", "b": "fonts/slant.flf"} {
		data, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		contents[name] = data
	}
	dir := t.TempDir()
	for name, data := range contents {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	load = func(c *FontCache, name string) error {
		_, err := c.LoadFont(filepath.Join(dir, name))
		return err
	}
	parse = func(c *FontCache, name string) error {
		_, err := c.ParseFont(contents[name])
		return err
	}
	return load, parse
}

func TestFontCacheStats(t *testing.T) {
	load, parse := statsFixture(t)
	const restart = "restart" // new cache and counters, same disk directory

	tests := []struct {
		name    string
		maxSize int
		disk    bool
		steps   []string
		hits    uint64
		misses  uint64
		hitRate float64
	}{
		{name: "cold", maxSize: 2, steps: []string{"a"}, misses: 1},
		{name: "cold with disk", maxSize: 2, disk: true, steps: []string{"a"}, misses: 1},
		{name: "warm", maxSize: 2, steps: []string{"a", "a"}, hits: 1, misses: 1, hitRate: 50},
		{name: "two cold, two warm", maxSize: 2, steps: []string{"a", "b", "a", "b"}, hits: 2, misses: 2, hitRate: 50},
		{name: "evicted", maxSize: 1, steps: []string{"a", "b", "a"}, misses: 3},
		{name: "evicted, still on disk", maxSize: 1, disk: true, steps: []string{"a", "b", "a", "b"}, hits: 2, misses: 2, hitRate: 50},
		{name: "disk after restart", maxSize: 2, disk: true, steps: []string{"a", restart, "a"}, hits: 1, hitRate: 100},
		{name: "disk, then memory", maxSize: 2, disk: true, steps: []string{"a", restart, "a", "a", "b"}, hits: 2, misses: 1, hitRate: 200.0 / 3},
		{name: "parse error", maxSize: 2, steps: []string{"bad", "bad"}, misses: 2},
		{name: "parse error with disk", maxSize: 2, disk: true, steps: []string{"bad"}, misses: 1},
		{name: "read error", maxSize: 2, steps: []string{"missing"}, misses: 1},
	}

	for _, tt := range tests {
		for method, get := range map[string]func(*FontCache, string) error{"LoadFont": load, "ParseFont": parse} {
			t.Run(tt.name+"/"+method, func(t *testing.T) {
				var opts []CacheOption
				if tt.disk {
					opts = append(opts, WithDiskCache(DiskCacheConfig{Dir: t.TempDir()}))
				}
				c := NewFontCache(tt.maxSize, opts...)
				for i, step := range tt.steps {
					if step == restart {
						c = NewFontCache(tt.maxSize, opts...)
						continue
					}
					wantErr := step == "bad" || step == "missing"
					if err := get(c, step); (err != nil) != wantErr {
						t.Fatalf("step %d (%s): err = %v, want error: %v", i, step, err, wantErr)
					}
				}

				stats := c.Stats()
				if stats.Hits != tt.hits || stats.Misses != tt.misses {
					t.Errorf("hits, misses = %d, %d; want %d, %d", stats.Hits, stats.Misses, tt.hits, tt.misses)
				}
				if diff := stats.HitRate() - tt.hitRate; diff < -0.001 || diff > 0.001 {
					t.Errorf("HitRate() = %v, want %v", stats.HitRate(), tt.hitRate)
				}
			})
		}
	}
}

// TestFontCacheStatsCountEveryCall checks that concurrent calls each count once,
// whichever way they end.
func TestFontCacheStatsCountEveryCall(t *testing.T) {
	load, parse := statsFixture(t)
	const (
		goroutines = 8
		rounds     = 50
	)
	names := []string{"a", "b", "bad"}

	for _, withDisk := range []bool{false, true} {
		t.Run("disk="+strconv.FormatBool(withDisk), func(t *testing.T) {
			var opts []CacheOption
			if withDisk {
				opts = append(opts, WithDiskCache(DiskCacheConfig{Dir: t.TempDir()}))
			}
			c := NewFontCache(2, opts...) // too small for all the keys, so entries are evicted
			var wg sync.WaitGroup
			for g := 0; g < goroutines; g++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for i := 0; i < rounds; i++ {
						name := names[(g+i)%len(names)]
						_ = load(c, name) // errors are expected for "bad" and count as misses
						_ = parse(c, name)
					}
				}()
			}
			wg.Wait()

			stats := c.Stats()
			if got, want := stats.Hits+stats.Misses, uint64(goroutines*rounds*2); got != want {
				t.Errorf("hits + misses = %d + %d = %d, want one per call: %d", stats.Hits, stats.Misses, got, want)
			}
		})
	}
}
