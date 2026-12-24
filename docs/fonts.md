# Figgo — Fonts & Licensing

> **Policy:** Keep the bundled set **minimal** and **permissively licensed**. Prefer linking to external font packs or a separate repo to avoid license churn in the main module.

## Bundled fonts

The `figgo` command has four fonts built in. The library has none: it loads the font file you give it.

| Font | Author, from the comments in the file |
|---|---|
| `standard` (default) | Glenn Chappell & Ian Chai, 1993, based on Frank's .sig |
| `slant` | Glenn Chappell, 1993, based on Standard |
| `small` | Glenn Chappell, 1993, based on Standard |
| `big` | Glenn Chappell, 1993, based on Standard; Greek characters by Bruce Jakeway |

The comments also name later changes, and give permission to modify the font as long as the modifier's name is placed on a comment line.

## More fonts

* **Original FIGlet fonts**: https://github.com/cmatsuoka/figlet
* **FIGlet-fonts collection**: https://github.com/xero/figlet-fonts (community contributed)

## How the command finds a font

`-f` takes a path or a name:

1. Anything that ends in `.flf` is the path of a file.
2. For anything else, such as `slant`, it tries the files `slant`, `slant.flf` and `fonts/slant.flf`.
3. If there is no such file, it uses the built-in font of that name.

## Loading fonts in Go

```go
// From a file
font, err := figgo.LoadFont("fonts/slant.flf")

// From a directory
font, err := figgo.LoadFontDir("fonts", "slant.flf")

// From any fs.FS, such as an embed.FS
font, err := figgo.LoadFontFS(myFS, "fonts/slant.flf")

// From an io.Reader or a byte slice
font, err := figgo.ParseFont(reader)
font, err := figgo.ParseFontBytes(data)
```

`LoadFont`, `LoadFontDir` and `LoadFontFS` set `font.Name` to the file name without its extension. A loaded font does not change, so goroutines can share it.

## Supported formats

* **`.flf`**: FIGfont files, plain or ZIP-compressed. Compression is found from the content, not from the name, and the first file in the archive is used.
* **`.flc`** (FIGlet control files) and **`.tlf`** (TOIlet fonts) are not supported.

A font is refused if:

* the first line does not start with `flf2a` and a hardblank character
* the header has fewer than five numbers, or one that Figgo cannot use, such as a height of 0 or an old layout outside -1..63
* the file ends before the first character, the space, is complete

A file that ends later is accepted. The characters it lacks are then unsupported.

## Adding a bundled font

1. Check its license against the list below.
2. Put the file in both `fonts/` and `cmd/figgo/fonts/`.
3. Add it to the table above, to `CLAUDE.md` and to the lists in `docs_test.go`.
4. Make its goldens, which needs `figlet`, and run the tests:
   ```bash
   go run ./cmd/generate-goldens -fontdir fonts -fonts "newfont"
   go test ./...
   ```

## License Compatibility Guide

### Acceptable Licenses (can bundle)
* Public Domain
* MIT, BSD (2/3-clause)
* Apache 2.0
* CC0, CC-BY

### Requires Attribution (can bundle with notice)
* CC-BY-SA (include attribution)
* Artistic License (include notice)

### Cannot Bundle (link externally)
* GPL (any version) - unless entire project is GPL
* Commercial/proprietary fonts
* Fonts with unclear licensing
