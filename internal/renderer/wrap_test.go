package renderer

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/ryanlewis/figgo/internal/debug"
	"github.com/ryanlewis/figgo/internal/parser"
)

const layoutFull = 0

func loadSmallFont(t *testing.T) *parser.Font {
	t.Helper()
	f, err := os.Open("../../fonts/small.flf")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	font, err := parser.Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	return font
}

// markLineEnds puts a $ at the end of every line, as "cat -E" does, so that
// trailing spaces are visible in the expected output.
func markLineEnds(s string) string {
	return strings.ReplaceAll(s, "\n", "$\n") + "$\n"
}

// TestWrapMatchesFiglet pins where lines break and what each line keeps.
//
// Every want is the output of the reference figlet 2.2.5, not of figgo. From
// the repository root, with -L or -R for dir 0 or 1, and -W, -k or -S for full
// width, kerning or smushing:
//
//	printf 'TEXT' | figlet -f fonts/small.flf -w WIDTH -L -k | cat -E
//
// Where minWidth and maxWidth differ, figlet prints the same thing at every
// width between them. The range moves the overflow from the first space to the
// last letter of the second word, and all of them must break the same way.
func TestWrapMatchesFiglet(t *testing.T) {
	tests := []struct {
		name               string
		text               string
		minWidth, maxWidth int
		dir                int
		layout             int
		want               string
	}{
		{
			name: "full width LTR breaks at each space", text: "to be or not",
			minWidth: 20, maxWidth: 20, dir: 0, layout: layoutFull,
			want: `
  _         $
 | |_   ___ $
 |  _| / _ \$
  \__| \___/$
            $
  _          $
 | |__   ___ $
 | '_ \ / -_)$
 |_.__/ \___|$
             $
            $
  ___   _ _ $
 / _ \ | '_|$
 \___/ |_|  $
            $
               _   $
  _ _    ___  | |_ $
 | ' \  / _ \ |  _|$
 |_||_| \___/  \__|$
                   $
`,
		},
		{
			name: "kerning LTR breaks at each space", text: "to be or not",
			minWidth: 20, maxWidth: 20, dir: 0, layout: SMKern,
			want: `
 _        $
| |_  ___ $
|  _|/ _ \$
 \__|\___/$
          $
 _         $
| |__  ___ $
| '_ \/ -_)$
|_.__/\___|$
           $
          $
 ___  _ _ $
/ _ \| '_|$
\___/|_|  $
          $
            _   $
 _ _   ___ | |_ $
| ' \ / _ \|  _|$
|_||_|\___/ \__|$
                $
`,
		},
		{
			name: "smushing LTR breaks at each space", text: "to be or not",
			minWidth: 20, maxWidth: 20, dir: 0, layout: SMSmush,
			want: `
 _       $
| |_ ___ $
|  _/ _ \$
 \__\___/$
         $
 _         $
| |__  ___ $
| '_ \/ -_)$
|_.__/\___|$
           $
         $
 ___ _ _ $
/ _ \ '_|$
\___/_|  $
         $
          _   $
 _ _  ___| |_ $
| ' \/ _ \  _|$
|_||_\___/\__|$
              $
`,
		},
		{
			name: "full width RTL breaks at each space", text: "to be or not",
			minWidth: 20, maxWidth: 20, dir: 1, layout: layoutFull,
			want: `
               _   $
         ___  | |_ $
        / _ \ |  _|$
        \___/  \__|$
                   $
              _    $
        ___  | |__ $
       / -_) | '_ \$
       \___| |_.__/$
                   $
                   $
         _ _   ___ $
        | '_| / _ \$
        |_|   \___/$
                   $
  _                $
 | |_   ___   _ _  $
 |  _| / _ \ | ' \ $
  \__| \___/ |_||_|$
                   $
`,
		},
		{
			name: "kerning RTL breaks at each space", text: "to be or not",
			minWidth: 20, maxWidth: 20, dir: 1, layout: SMKern,
			want: `
               _   $
          ___ | |_ $
         / _ \|  _|$
         \___/ \__|$
                   $
              _    $
         ___ | |__ $
        / -_)| '_ \$
        \___||_.__/$
                   $
                   $
          _ _  ___ $
         | '_|/ _ \$
         |_|  \___/$
                   $
    _              $
   | |_  ___  _ _  $
   |  _|/ _ \| ' \ $
    \__|\___/|_||_|$
                   $
`,
		},
		{
			name: "smushing RTL breaks at each space", text: "to be or not",
			minWidth: 20, maxWidth: 20, dir: 1, layout: SMSmush,
			want: `
               _   $
           ___| |_ $
          / _ \  _|$
          \___/\__|$
                   $
              _    $
          ___| |__ $
         / -_) '_ \$
         \___|_.__/$
                   $
                   $
           _ _ ___ $
          | '_/ _ \$
          |_| \___/$
                   $
      _            $
     | |_ ___ _ _  $
     |  _/ _ \ ' \ $
      \__\___/_||_|$
                   $
`,
		},
		{
			name: "full width run of spaces across the break", text: "to  it",
			minWidth: 13, maxWidth: 26, dir: 0, layout: layoutFull,
			want: `
  _         $
 | |_   ___ $
 |  _| / _ \$
  \__| \___/$
            $
  _   _   $
 (_) | |_ $
 | | |  _|$
 |_|  \__|$
          $
`,
		},
		{
			name: "kerning run of spaces across the break", text: "to  it",
			minWidth: 11, maxWidth: 20, dir: 0, layout: SMKern,
			want: `
 _        $
| |_  ___ $
|  _|/ _ \$
 \__|\___/$
          $
 _  _   $
(_)| |_ $
| ||  _|$
|_| \__|$
        $
`,
		},
		{
			name: "smushing run of spaces across the break", text: "to  it",
			minWidth: 10, maxWidth: 18, dir: 0, layout: SMSmush,
			want: `
 _       $
| |_ ___ $
|  _/ _ \$
 \__\___/$
         $
 _ _   $
(_) |_ $
| |  _|$
|_|\__|$
       $
`,
		},
		{
			name: "break is at the last space, not the first", text: "i i be",
			minWidth: 19, maxWidth: 19, dir: 0, layout: SMKern,
			want: `
 _   _ $
(_) (_)$
| | | |$
|_| |_|$
       $
 _         $
| |__  ___ $
| '_ \/ -_)$
|_.__/\___|$
           $
`,
		},
		{
			name: "line that exactly fits is not broken", text: "to  it",
			minWidth: 21, maxWidth: 21, dir: 0, layout: SMKern,
			want: `
 _           _  _   $
| |_  ___   (_)| |_ $
|  _|/ _ \  | ||  _|$
 \__|\___/  |_| \__|$
                    $
`,
		},
		{
			name: "LTR word longer than the width", text: "minute",
			minWidth: 14, maxWidth: 14, dir: 0, layout: SMKern,
			want: `
        _ $
 _ __  (_)$
| '  \ | |$
|_|_|_||_|$
          $
           $
 _ _  _  _ $
| ' \| || |$
|_||_|\_,_|$
           $
 _        $
| |_  ___ $
|  _|/ -_)$
 \__|\___|$
          $
`,
		},
		{
			name: "RTL word longer than the width", text: "minute",
			minWidth: 14, maxWidth: 14, dir: 1, layout: SMKern,
			want: `
    _        $
   (_) _ __  $
   | || '  \ $
   |_||_|_|_|$
             $
             $
  _  _  _ _  $
 | || || ' \ $
  \_,_||_||_|$
             $
         _   $
    ___ | |_ $
   / -_)|  _|$
   \___| \__|$
             $
`,
		},
		{
			name: "long word after a break", text: "it minute",
			minWidth: 14, maxWidth: 14, dir: 0, layout: SMKern,
			want: `
 _  _   $
(_)| |_ $
| ||  _|$
|_| \__|$
        $
        _ $
 _ __  (_)$
| '  \ | |$
|_|_|_||_|$
          $
           $
 _ _  _  _ $
| ' \| || |$
|_||_|\_,_|$
           $
 _        $
| |_  ___ $
|  _|/ -_)$
 \__|\___|$
          $
`,
		},
		{
			name: "leading spaces stay when the word is broken", text: "   it",
			minWidth: 11, maxWidth: 11, dir: 0, layout: SMKern,
			want: `
    _ $
   (_)$
   | |$
   |_|$
      $
 _   $
| |_ $
|  _|$
 \__|$
     $
`,
		},
		{
			name: "leading spaces wider than the line", text: "      to",
			minWidth: 6, maxWidth: 6, dir: 0, layout: SMKern,
			want: `
     $
     $
     $
     $
     $
 _   $
| |_ $
|  _|$
 \__|$
     $
     $
 ___ $
/ _ \$
\___/$
     $
`,
		},
		{
			name: "LTR oversized character keeps its left columns", text: "iWi",
			minWidth: 7, maxWidth: 7, dir: 0, layout: SMKern,
			want: `
 _ $
(_)$
| |$
|_|$
   $
 __   $
 \ \  $
  \ \/$
   \_/$
      $
 _ $
(_)$
| |$
|_|$
   $
`,
		},
		{
			name: "RTL oversized character keeps its right columns", text: "iWi",
			minWidth: 7, maxWidth: 7, dir: 1, layout: SMKern,
			want: `
    _ $
   (_)$
   | |$
   |_|$
      $
    __$
   / /$
/\/ / $
/\_/  $
      $
    _ $
   (_)$
   | |$
   |_|$
      $
`,
		},
		{
			name: "spaces after an oversized character are dropped", text: "W  i",
			minWidth: 7, maxWidth: 7, dir: 0, layout: SMKern,
			want: `
 __   $
 \ \  $
  \ \/$
   \_/$
      $
 _ $
(_)$
| |$
|_|$
   $
`,
		},
		{
			name: "newline keeps the spaces that follow it", text: "W\n  i",
			minWidth: 7, maxWidth: 7, dir: 0, layout: SMKern,
			want: `
 __   $
 \ \  $
  \ \/$
   \_/$
      $
   _ $
  (_)$
  | |$
  |_|$
     $
`,
		},
		{
			name: "newline starts a new wrap", text: "it\nto it",
			minWidth: 14, maxWidth: 14, dir: 0, layout: SMKern,
			want: `
 _  _   $
(_)| |_ $
| ||  _|$
|_| \__|$
        $
 _        $
| |_  ___ $
|  _|/ _ \$
 \__|\___/$
          $
 _  _   $
(_)| |_ $
| ||  _|$
|_| \__|$
        $
`,
		},
	}

	font := loadSmallFont(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for width := tt.minWidth; width <= tt.maxWidth; width++ {
				got, err := Render(tt.text, font, &Options{Layout: tt.layout, PrintDirection: &tt.dir, Width: &width})
				if err != nil {
					t.Fatalf("width %d: %v", width, err)
				}
				if want := strings.TrimPrefix(tt.want, "\n"); markLineEnds(got) != want {
					t.Errorf("width %d: got:\n%swant:\n%s", width, markLineEnds(got), want)
				}
			}
		})
	}
}

// figlet has no option to trim lines, so want is its output (made as for
// TestWrapMatchesFiglet) with "sed 's/ *$//'" before the "cat -E".
func TestWrapTrimWhitespace(t *testing.T) {
	want := strings.TrimPrefix(`
 __$
 \ \$
  \ \/$
   \_/$
$
 _$
(_)$
| |$
|_|$
$
`, "\n")

	width := 7
	got, err := Render("W  i", loadSmallFont(t), &Options{Layout: SMKern, Width: &width, TrimWhitespace: true})
	if err != nil {
		t.Fatal(err)
	}
	if markLineEnds(got) != want {
		t.Errorf("got:\n%swant:\n%s", markLineEnds(got), want)
	}
}

type eventSink struct{ events []debug.Event }

func (s *eventSink) Write(e *debug.Event) error {
	s.events = append(s.events, *e)
	return nil
}
func (*eventSink) Flush() error { return nil }
func (*eventSink) Close() error { return nil }

// Tracing must not change the output, and each Flush event must report the
// lengths of the rows it printed.
func TestWrapDebugEvents(t *testing.T) {
	debug.SetEnabled(true)
	t.Cleanup(func() { debug.SetEnabled(false) })

	font := loadSmallFont(t)
	width := 7
	const text = "i W\ni\ni"
	want, err := Render(text, font, &Options{Layout: SMKern, Width: &width})
	if err != nil {
		t.Fatal(err)
	}

	sink := &eventSink{}
	got, err := Render(text, font, &Options{Layout: SMKern, Width: &width, Debug: debug.NewSession(sink)})
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("output with tracing:\n%s\nwithout:\n%s", got, want)
	}

	var reasons []string
	var flushed []int
	for _, e := range sink.events {
		switch d := e.Data.(type) {
		case debug.SplitData:
			reasons = append(reasons, d.Reason)
		case debug.FlushData:
			flushed = append(flushed, d.RowLengthsBefore...)
			if !slices.Equal(d.RowLengthsAfter, make([]int, font.Height)) {
				t.Errorf("RowLengthsAfter = %v, want %d zeros", d.RowLengthsAfter, font.Height)
			}
		}
	}

	var printed []int
	for _, row := range strings.Split(got, "\n") {
		printed = append(printed, len(row))
	}
	if !slices.Equal(flushed, printed) {
		t.Errorf("flushed row lengths %v, printed %v", flushed, printed)
	}
	// "i " breaks before the W, which is wider than the line; then come the
	// second newline and the end of the text.
	if want := []string{"wordbreak", "width", "newline", "end"}; !slices.Equal(reasons, want) {
		t.Errorf("split reasons %v, want %v", reasons, want)
	}
}

// The trace names the hardblank rule, which needs the font's own hardblank.
func TestDebugNamesHardblankRule(t *testing.T) {
	debug.SetEnabled(true)
	t.Cleanup(func() { debug.SetEnabled(false) })

	font := &parser.Font{Height: 1, Hardblank: '#', Characters: map[rune][]string{'a': {"#a#"}}}
	sink := &eventSink{}
	got, err := Render("aa", font, &Options{Layout: SMSmush | SMEqual | SMHardblank, Debug: debug.NewSession(sink)})
	if err != nil {
		t.Fatal(err)
	}
	if want := " a a "; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	var rules []string
	for _, e := range sink.events {
		if d, ok := e.Data.(debug.SmushDecisionData); ok {
			rules = append(rules, d.Rule)
		}
	}
	if want := []string{"hardblank"}; !slices.Equal(rules, want) {
		t.Errorf("rules %q, want %q", rules, want)
	}
}

// The trace marks a rune that the font does not have, also when it is drawn
// again after a wrap, but not the replacement rune in the text itself.
func TestDebugMarksReplacedRunes(t *testing.T) {
	debug.SetEnabled(true)
	t.Cleanup(func() { debug.SetEnabled(false) })

	font := &parser.Font{Height: 1, Hardblank: '$', Characters: map[rune][]string{
		'a': {"aa"}, '?': {"??"},
	}}
	width, unknown := 7, '?'
	sink := &eventSink{}
	got, err := Render("a?\u4e16\u4e16a", font, &Options{Width: &width, UnknownRune: &unknown, Debug: debug.NewSession(sink)})
	if err != nil {
		t.Fatal(err)
	}
	if want := "aa????\n??aa"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	var glyphs string
	for _, e := range sink.events {
		if d, ok := e.Data.(debug.GlyphData); ok {
			glyphs += string(d.Rune)
			if d.UnknownSubst {
				glyphs += "!"
			}
		}
	}
	// The second replaced rune is too wide for the first line, so it is there twice.
	if want := "a??!?!?!a"; glyphs != want {
		t.Errorf("glyphs %q, want %q (! marks a replaced rune)", glyphs, want)
	}
}
