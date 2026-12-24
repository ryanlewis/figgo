package figgo

import (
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
		remove func(*FontCache) // called with c.mu held
	}{
		{"evict", func(c *FontCache) { c.evictLRU() }},
		{"clear", func(c *FontCache) {
			c.fonts = make(map[string]*cacheEntry)
			c.lru = &lruList{}
		}},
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

				c.mu.Lock()
				tt.remove(c)
				c.mu.Unlock()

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
