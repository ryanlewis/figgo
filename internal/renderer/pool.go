package renderer

import (
	"fmt"
	"sync"
	"unicode/utf8"
)

// Default sizes for buffer allocation
const (
	defaultOutlineLimit = 10000
	defaultMaxHeight    = 20 // Most fonts are under 20 lines tall

	// maxLineRunes is the most a render may hold for the line it is building,
	// over all rows together (64 MB). Lines wrap on the width of row 0 alone,
	// so nothing else stops the other rows from growing with the text, and a
	// font can declare any height.
	maxLineRunes = 1 << 24

	// maxReservedRunes bounds, over all rows together, what a render reserves
	// ahead of drawing and what the pool keeps afterwards. Without it, both
	// would scale with the height the font declares.
	maxReservedRunes = defaultOutlineLimit * defaultMaxHeight

	// Buffer retention thresholds - buffers larger than these are released
	// to prevent memory bloat in the pool from occasional large renders
	maxRetainInputBuffer  = 1024 // 4KB for rune slice
	maxRetainOutputBuffer = 8192 // 8KB for byte slice
	maxRetainOutputLine   = 2000 // ~8KB per line for rune slice
)

// renderStatePool manages a pool of renderState objects to reduce allocations.
//
// Pool Design:
// - Pre-allocates output line slices with reasonable default capacity
// - Reuses expensive renderState objects across multiple render calls
// - Prevents allocation churn in high-throughput rendering scenarios
//
// The renderState contains rune slice buffers that would be expensive to
// allocate/deallocate repeatedly. Pooling them provides significant performance
// benefits for applications that render many strings.
var renderStatePool = sync.Pool{
	New: func() interface{} {
		return &renderState{
			outputLine: make([][]rune, 0, defaultMaxHeight),
			rowLengths: make([]int, 0, defaultMaxHeight),
		}
	},
}

// tempLinePool manages temporary line buffers for RTL processing
var tempLinePool = sync.Pool{
	New: func() interface{} {
		buf := make([]rune, defaultOutlineLimit)
		return &buf
	},
}

// runeSlicePool manages rune slices for string conversions
var runeSlicePool = sync.Pool{
	New: func() interface{} {
		// Start with reasonable capacity for most glyph lines
		buf := make([]rune, 0, 64)
		return &buf
	},
}

// writeBufferPool manages write buffers for writeTo
var writeBufferPool = sync.Pool{
	New: func() interface{} {
		buf := make([]byte, 0, 256)
		return &buf
	},
}

// acquireRenderState gets a renderState from the pool and initializes it.
//
// State Initialization Strategy:
// 1. Reuse existing renderState object from pool (avoid struct allocation)
// 2. Resize internal slices only if current capacity is insufficient
// 3. Zero-out existing data for clean state
//
// Buffer Management:
// - outputLine: One rune slice per font height line, grown by growRow
// - rowLengths: Tracks actual content length per row (for trimming)
//
// This pooling is essential for rendering performance, as it eliminates
// the major allocation overhead when rendering multiple strings.
func acquireRenderState(height int, hardblank rune, textLen int) *renderState {
	stateInterface := renderStatePool.Get()
	state, ok := stateInterface.(*renderState)
	if !ok {
		// Fallback: allocate new render state
		state = &renderState{
			outputLine: make([][]rune, 0, defaultMaxHeight),
			rowLengths: make([]int, 0, defaultMaxHeight),
		}
	}

	state.reset(height, hardblank, textLen)
	return state
}

// reset returns a pooled state to its zero value, keeping only the reusable
// buffers, so no per-render field can carry over from a previous render.
func (state *renderState) reset(height int, hardblank rune, textLen int) {
	*state = renderState{
		outputLine:      state.outputLine,
		rowLengths:      state.rowLengths,
		inputBuffer:     state.inputBuffer,
		outputBuffer:    state.outputBuffer[:0],
		charHeight:      height,
		hardblank:       hardblank,
		outlineLenLimit: defaultOutlineLimit,
		lastWordBreak:   -1,
		textLen:         textLen,
	}

	// Resize slices if needed (without reallocating if possible)
	if cap(state.outputLine) < height {
		state.outputLine = make([][]rune, height)
		state.rowLengths = make([]int, height)
	} else {
		state.outputLine = state.outputLine[:height]
		state.rowLengths = state.rowLengths[:height]
	}

	// Initialize inputBuffer with appropriate capacity based on text length
	// Use a minimum of 256 to avoid tiny allocations for short text
	capacity := textLen
	if capacity < 256 {
		capacity = 256
	}
	if cap(state.inputBuffer) < capacity {
		state.inputBuffer = make([]rune, 0, capacity)
	} else {
		state.inputBuffer = state.inputBuffer[:0]
	}

	for i := 0; i < height; i++ {
		clear(state.outputLine[i])
		state.lineRunes += len(state.outputLine[i])
		state.rowLengths[i] = 0
	}
}

// growRow makes room for n runes in a row, keeping what the row holds. Rows
// grow only when written to, so memory follows the output and not the height
// or width the font declares. If the rows would pass maxLineRunes together it
// sets state.err and returns false, and the caller must not write.
func (state *renderState) growRow(row, n int) bool {
	line := state.outputLine[row]
	if n <= len(line) {
		return true
	}
	room := maxLineRunes - (state.lineRunes - len(line))
	if n > room {
		state.failLineTooLarge()
		return false
	}

	whole := min(state.outlineLenLimit, maxReservedRunes/state.charHeight)
	size := 2 * len(line)
	if len(line) == 0 {
		// First write: n is about one glyph wide, so guess the line from it.
		// Dividing keeps the product from overflowing a 32-bit int.
		size = whole
		if state.textLen < whole/n {
			size = n * state.textLen
		}
	}
	if size > maxRetainOutputLine {
		// Too big to pool, so every render pays for it: allocate only once.
		size = max(size, whole)
	}
	if n <= state.outlineLenLimit {
		// Even rows never pass the width, so space beyond it would be wasted.
		size = min(size, state.outlineLenLimit)
	}
	size = min(max(n, size), room)

	grown := make([]rune, size)
	copy(grown, line)
	state.outputLine[row] = grown
	state.lineRunes += size - len(line)
	return true
}

// failLineTooLarge stops the render because a line would pass maxLineRunes.
func (state *renderState) failLineTooLarge() {
	state.err = fmt.Errorf("%w: its %d rows would take more buffer space than the %d characters allowed for one line",
		ErrLineTooLarge, state.charHeight, maxLineRunes)
}

// releaseRenderState returns a renderState to the pool.
// It shrinks oversized buffers to prevent memory bloat from occasional large renders.
func releaseRenderState(state *renderState) {
	if state == nil {
		return
	}

	// Clear references to help GC
	state.currentChar = nil
	state.debug = nil

	// Shrink oversized buffers to prevent memory bloat
	// These will be reallocated at appropriate size when needed
	if cap(state.inputBuffer) > maxRetainInputBuffer {
		state.inputBuffer = nil
	}

	if cap(state.outputBuffer) > maxRetainOutputBuffer {
		state.outputBuffer = nil
	}

	// Check each output line, and all of them together for tall fonts
	kept := 0
	for i := range state.outputLine {
		kept += cap(state.outputLine[i])
		if cap(state.outputLine[i]) > maxRetainOutputLine || kept > maxReservedRunes {
			state.outputLine[i] = nil
		}
	}

	// Return to pool
	renderStatePool.Put(state)
}

// acquireTempLine gets a zeroed temporary line buffer of at least n runes,
// from the pool unless n is larger than the pooled size.
func acquireTempLine(n int) []rune {
	if n > defaultOutlineLimit {
		return make([]rune, n)
	}

	bufPtrInterface := tempLinePool.Get()
	bufPtr, ok := bufPtrInterface.(*[]rune)
	if !ok {
		// Fallback: allocate new buffer
		buf := make([]rune, defaultOutlineLimit)
		return buf
	}
	buf := *bufPtr

	// Clear the buffer
	for i := range buf {
		buf[i] = 0
	}

	return buf
}

// releaseTempLine returns a temporary line buffer to the pool
func releaseTempLine(buf []rune) {
	if cap(buf) != defaultOutlineLimit {
		return // Only pool the standard size
	}
	tempLinePool.Put(&buf)
}

// acquireRuneSlice gets a rune slice from the pool
func acquireRuneSlice() []rune {
	bufPtrInterface := runeSlicePool.Get()
	bufPtr, ok := bufPtrInterface.(*[]rune)
	if !ok {
		// Fallback: allocate new buffer
		buf := make([]rune, 0, 64)
		return buf
	}
	buf := *bufPtr
	return buf[:0] // Reset length but keep capacity
}

// releaseRuneSlice returns a rune slice to the pool
func releaseRuneSlice(buf []rune) {
	if buf == nil || cap(buf) < 32 {
		return // Don't pool small buffers
	}
	// Clear references to help GC
	for i := range buf {
		buf[i] = 0
	}
	runeSlicePool.Put(&buf)
}

// acquireWriteBuffer gets a write buffer from the pool
func acquireWriteBuffer() []byte {
	bufPtrInterface := writeBufferPool.Get()
	bufPtr, ok := bufPtrInterface.(*[]byte)
	if !ok {
		// Fallback: allocate new buffer
		buf := make([]byte, 0, 256)
		return buf
	}
	buf := *bufPtr
	return buf[:0] // Reset length but keep capacity
}

// releaseWriteBuffer returns a write buffer to the pool
func releaseWriteBuffer(buf []byte) {
	if buf == nil || cap(buf) < 128 {
		return // Don't pool small buffers
	}
	writeBufferPool.Put(&buf)
}

// Lookup tables for smushing rules to avoid repeated string searches
var (
	// Characters that can smush with underscore
	underscoreBorders = map[rune]bool{
		'|': true, '/': true, '\\': true,
		'[': true, ']': true, '{': true, '}': true,
		'(': true, ')': true, '<': true, '>': true,
	}
)

// Pre-calculated capacity for strings.Builder based on typical output
func calculateBuilderCapacity(height int, maxWidth int) int {
	// Estimate: height * (maxWidth + 1 for newline)
	// Add some buffer for safety
	capacity := height * (maxWidth + 1)
	if capacity < 1024 {
		capacity = 1024 // Minimum reasonable size
	}
	return capacity
}

// cachedRuneCount caches the rune count for frequently converted strings
type runeCache struct {
	str   string
	count int
}

// Small cache for current character rows (usually just a few rows)
var runeConversionCache = make([]runeCache, 0, defaultMaxHeight)

// getCachedRuneCount returns the rune count for a string, using cache if possible.
//
// Caching Strategy:
// Frequently used glyph rows (like the same characters appearing multiple times)
// benefit from caching their rune counts. This micro-optimization reduces the
// overhead of UTF-8 scanning for repeated strings.
//
// Cache Characteristics:
// - Small cache size (defaultMaxHeight = 20 entries)
// - Only caches strings < 128 runes (avoid caching large strings)
// - Simple linear search (fast for small cache)
// - Falls back to utf8.RuneCountInString for cache misses
//
// This provides measurable performance benefits when rendering the same
// character multiple times in a string.
func getCachedRuneCount(s string) int {
	// Check cache
	for i := range runeConversionCache {
		if runeConversionCache[i].str == s {
			return runeConversionCache[i].count
		}
	}

	// Fall back to standard count
	return utf8.RuneCountInString(s)
}
