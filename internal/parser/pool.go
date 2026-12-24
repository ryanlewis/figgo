package parser

import (
	"bufio"
	"io"
	"sync"
)

const (
	// Buffer pool sizes
	scannerBufferSize    = 64 * 1024       // 64KB per scanner
	maxScannerBufferSize = 4 * 1024 * 1024 // 4MB max

	// maxLinesHint caps the capacity reserved from a line count in the font
	// header. The count is untrusted; longer slices grow as lines are read.
	maxLinesHint = 256
)

// scannerPool manages a pool of scanner buffers to reduce allocations.
//
// Buffer Sizing Strategy:
// - Initial size: 64KB (scannerBufferSize) - good for most font files
// - Maximum size: 4MB (maxScannerBufferSize) - prevents memory bloat
// - Returns buffers to pool only if they're within reasonable size bounds
//
// This pool is critical for parser performance when parsing many fonts,
// as it avoids repeated large buffer allocations during scanning.
var scannerPool = sync.Pool{
	New: func() interface{} {
		buf := make([]byte, 0, scannerBufferSize)
		return &buf
	},
}

// warningsPool for warning messages
var warningsPool = sync.Pool{
	New: func() interface{} {
		s := make([]string, 0, 5)
		return &s
	},
}

// acquireScannerBuffer gets a buffer for the scanner from the pool
func acquireScannerBuffer() []byte {
	bufPtrInterface := scannerPool.Get()
	bufPtr, ok := bufPtrInterface.(*[]byte)
	if !ok {
		// Fallback: allocate new buffer if type assertion fails
		buf := make([]byte, 0, scannerBufferSize)
		return buf
	}
	buf := *bufPtr
	return buf[:0] // Reset length but keep capacity
}

// releaseScannerBuffer returns a scanner buffer to the pool with size validation.
//
// Buffer Return Policy:
// - Reject nil buffers (safety)
// - Reject buffers smaller than half the standard size (too small to be useful)
// - Reject buffers larger than maximum size (prevent memory bloat)
// - Reset buffer length to 0 while preserving capacity
//
// This policy prevents the pool from accumulating unusable buffers while
// maintaining a collection of appropriately-sized buffers for reuse.
func releaseScannerBuffer(buf []byte) {
	if buf == nil || cap(buf) < scannerBufferSize/2 {
		return // Don't pool small buffers
	}
	// Only pool if not too large (prevent memory bloat)
	if cap(buf) <= maxScannerBufferSize {
		buf = buf[:0]
		scannerPool.Put(&buf)
	}
}

// createPooledScanner creates a scanner with a pooled buffer
func createPooledScanner(r io.Reader) (*bufio.Scanner, []byte) {
	scanner := bufio.NewScanner(r)
	buf := acquireScannerBuffer()

	// Set the buffer for the scanner
	scanner.Buffer(buf, maxScannerBufferSize)

	return scanner, buf
}

// acquireWarnings gets a warnings slice from the pool
func acquireWarnings() []string {
	slicePtrInterface := warningsPool.Get()
	slicePtr, ok := slicePtrInterface.(*[]string)
	if !ok {
		// Fallback: allocate new slice
		return make([]string, 0, 5)
	}
	slice := *slicePtr
	return slice[:0]
}

// releaseWarnings returns a warnings slice to the pool
func releaseWarnings(slice []string) {
	if slice == nil {
		return
	}

	// Clear references
	for i := range slice {
		slice[i] = ""
	}

	// Reset and return to pool
	slice = slice[:0]
	warningsPool.Put(&slice)
}
