# Figgo

[![Coverage Status](https://coveralls.io/repos/github/ryanlewis/figgo/badge.svg?branch=main)](https://coveralls.io/github/ryanlewis/figgo?branch=main)

A high-performance Go library and CLI for rendering FIGlet-compatible ASCII art.

## Features

- Reads FIGfont v2 fonts and renders them horizontally ([what is missing](docs/spec-compliance.md#11-known-deviations))
- Correct layout handling (full-width, kerning, smushing)
- All 6 horizontal controlled smushing rules + universal smushing
- Thread-safe, immutable font API — safe for concurrent use
- LRU font cache (in-memory) with optional on-disk binary cache
- LTR and RTL print direction support
- Compressed font support (ZIP)

## Installation

### Library

```bash
go get github.com/ryanlewis/figgo
```

Requires Go 1.24 or later.

### CLI

```bash
go install github.com/ryanlewis/figgo/cmd/figgo@latest
```

## Usage

### As a Library

The library has no fonts of its own. Give it a `.flf` file, such as one from [fonts/](fonts).

```go
package main

import (
    "fmt"
    "log"

    "github.com/ryanlewis/figgo"
)

func main() {
    font, err := figgo.LoadFont("fonts/standard.flf")
    if err != nil {
        log.Fatal(err)
    }

    output, err := figgo.Render("Hello, World!", font)
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(output)
}
```

### Render Options

```go
// Force a specific layout mode
output, _ := figgo.Render("Hello", font, figgo.WithLayout(figgo.FitSmushing))

// Set the output width (without it, lines wrap only at 10,000 columns)
output, _ := figgo.Render("Hello", font, figgo.WithWidth(120))

// Right-to-left rendering
output, _ := figgo.Render("Hello", font, figgo.WithPrintDirection(1))

// Replace unsupported characters instead of erroring
output, _ := figgo.Render("Hello 🎉", font, figgo.WithUnknownRune('?'))

// Trim trailing whitespace from each line
output, _ := figgo.Render("Hello", font, figgo.WithTrimWhitespace(true))
```

### Font Loading

```go
// Load from file path
font, err := figgo.LoadFont("fonts/standard.flf")

// Parse from io.Reader
font, err := figgo.ParseFont(reader)

// Parse from byte slice
font, err := figgo.ParseFontBytes(data)

// Load from a directory by file name
font, err := figgo.LoadFontDir("fonts", "standard.flf")

// Load from an fs.FS (e.g., embedded fonts)
font, err := figgo.LoadFontFS(myFS, "fonts/standard.flf")
```

### Font Caching

Figgo includes a two-tier font cache for long-running applications:

```go
// In-memory LRU cache (global convenience functions)
font, err := figgo.LoadFontCached("fonts/standard.flf")
font, err := figgo.ParseFontCached(data)

// Custom cache instance
cache := figgo.NewFontCache(50) // up to 50 fonts in memory
font, err := cache.LoadFont("fonts/standard.flf")

// Enable on-disk binary cache for faster restarts
cache := figgo.NewFontCache(50, figgo.WithDiskCache(figgo.DiskCacheConfig{
    MaxEntries: 20, // max fonts on disk
}))

// Or enable disk caching on the global default cache
figgo.EnableDefaultDiskCache(figgo.DiskCacheConfig{})

// Cache stats
stats := figgo.DefaultCacheStats()
fmt.Printf("Hit rate: %.1f%%\n", stats.HitRate())
```

The disk cache serializes parsed fonts to `os.UserCacheDir()/figgo/fonts/` by default. It uses LRU eviction, atomic writes, and silently falls back to parsing on any error.

### As a CLI Tool

```bash
# Basic usage
figgo "Hello, World!"

# Use another built-in font: big, slant, small or standard (the default)
figgo -f slant "Hello"

# Use a font file, here one from this repository
figgo -f fonts/slant.flf "Hello"

# Set the output width (default 80)
figgo -w 120 "Hello, World!"

# Use kerning or full width instead of the font's own layout
figgo -k "Hello"
figgo -W "Hello"
```

### Debug Trace

`--debug` writes a trace to stderr, one JSON object per line. `--debug-file` writes it to a file, and `--debug-pretty` makes it easier to read. Each of the three turns the trace on.

```bash
figgo --debug-file trace.jsonl "Hello, World!"

# Count the smushing decisions by rule
jq -r 'select(.event=="SmushDecision") | .data.rule' trace.jsonl | sort | uniq -c

# Show where the hierarchy rule was used
jq -c 'select(.event=="SmushDecision" and .data.rule=="hierarchy") | .data' trace.jsonl

# Show how far each row of each glyph can move, before and after smushing
jq -r 'select(.event=="SmushAmountRow") | .data | "glyph \(.glyph_idx) row \(.row): \(.amount_before) -> \(.amount_after)"' trace.jsonl
```

## Project Structure

```
figgo.go              Main public API (LoadFont, Render, options)
types.go              Font type, errors and render options
layout.go             Layout bitmask definitions and fitting modes
font_cache.go         In-memory LRU font cache
disk_cache.go         On-disk binary font cache (opt-in)
internal/parser/      FIGfont file parsing
internal/renderer/    Rendering engine with smushing rules
internal/debug/       Debug trace (JSON Lines or text)
cmd/figgo/            CLI application
cmd/generate-goldens/ Golden test file generator
```

## Development

```bash
# Run tests with race detection
just test

# Run linting
just lint

# Format code (needs goimports)
just fmt

# Build the binary
just build

# Run CI checks locally (lint + test + build)
just ci

# Run benchmarks
just bench

# Generate golden test files (requires system figlet)
just generate-goldens
```

## License

MIT