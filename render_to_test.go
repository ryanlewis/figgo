package figgo

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"github.com/ryanlewis/figgo/internal/debug"
)

// wantSameAsRender checks that RenderTo writes what Render returns, or that
// both fail with the same text and RenderTo writes nothing. It returns the
// output and the error. The options are made anew for each call.
func wantSameAsRender(t *testing.T, text string, font *Font, options func() []Option) (string, error) {
	t.Helper()

	want, wantErr := Render(text, font, options()...)
	var buf bytes.Buffer
	err := RenderTo(&buf, text, font, options()...)

	if fmt.Sprint(err) != fmt.Sprint(wantErr) {
		t.Errorf("RenderTo error = %v, Render error = %v", err, wantErr)
	}
	if buf.String() != want {
		t.Errorf("RenderTo wrote\n%s\nRender returned\n%s", buf.String(), want)
	}
	if err != nil && buf.Len() > 0 {
		t.Errorf("RenderTo failed with %v, but wrote %q", err, buf.String())
	}
	return buf.String(), err
}

func bundledFont(t *testing.T, name string) *Font {
	t.Helper()
	font, err := LoadFont("fonts/" + name + ".flf")
	if err != nil {
		t.Fatal(err)
	}
	return font
}

func TestRenderToMatchesRender(t *testing.T) {
	type choice struct {
		name   string
		option func() Option // nil leaves the option out
	}
	layout := func(l Layout) func() Option { return func() Option { return WithLayout(l) } }
	width := func(w int) func() Option { return func() Option { return WithWidth(w) } }
	direction := func(d int) func() Option { return func() Option { return WithPrintDirection(d) } }

	layouts := []choice{
		{"font layout", nil},
		{"full width", layout(FitFullWidth)},
		{"kerning", layout(FitKerning)},
		{"smushing", layout(FitSmushing)},
		{"smushing with rules", layout(FitSmushing | RuleEqualChar | RuleHierarchy)},
		{"unknown layout bits", layout(FitKerning | 1<<20)},
	}
	widths := []choice{{"font width", nil}, {"width 1", width(1)}, {"width 30", width(30)}, {"width 1000", width(1000)}}
	directions := []choice{{"font direction", nil}, {"left to right", direction(0)}, {"right to left", direction(1)}}
	others := []choice{
		{"nothing else", nil},
		{"trimmed", func() Option { return WithTrimWhitespace(true) }},
		{"unknown rune", func() Option { return WithUnknownRune('*') }},
	}

	for _, name := range []string{"standard", "slant", "small", "big"} {
		font := bundledFont(t, name)
		for _, l := range layouts {
			for _, w := range widths {
				for _, d := range directions {
					for _, o := range others {
						t.Run(fmt.Sprintf("%s/%s/%s/%s/%s", name, l.name, w.name, d.name, o.name), func(t *testing.T) {
							options := func() []Option {
								var opts []Option
								for _, c := range []choice{l, w, d, o} {
									if c.option != nil {
										opts = append(opts, c.option())
									}
								}
								return opts
							}
							for _, text := range []string{"Hello, World!", "a  b\n\n c", "a\u2603b"} {
								wantSameAsRender(t, text, font, options)
							}
						})
					}
				}
			}
		}
	}
}

func TestRenderToEmptyText(t *testing.T) {
	got, err := wantSameAsRender(t, "", bundledFont(t, "standard"), func() []Option { return nil })
	if got != "" || err != nil {
		t.Errorf("got %q, %v; want nothing and no error", got, err)
	}
}

func TestRenderToErrors(t *testing.T) {
	font := bundledFont(t, "standard")
	tests := []struct {
		name string
		font *Font
		opts []Option
		want string
	}{
		{"nil font", nil, nil, "unknown font"},
		{"conflicting layouts", font, []Option{WithLayout(FitKerning | FitSmushing)},
			"layout conflict: multiple fitting modes set: multiple fitting modes set (FitKerning + FitSmushing)"},
		{"unsupported rune", font, nil, "unsupported rune: \u2603"},
		{"unsupported replacement", font, []Option{WithUnknownRune('\u2604')}, "unsupported rune: \u2603"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := wantSameAsRender(t, "a\u2603", tt.font, func() []Option { return tt.opts })
			if err == nil || err.Error() != tt.want {
				t.Errorf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

// failingWriter takes the first bytes, up to room, and then fails.
type failingWriter struct {
	room   int
	err    error
	failed bool
	late   int // writes after the failure
}

func (w *failingWriter) Write(p []byte) (int, error) {
	if w.failed {
		w.late++
	}
	if len(p) <= w.room {
		w.room -= len(p)
		return len(p), nil
	}
	w.failed = true
	return w.room, w.err
}

func TestRenderToWriterFails(t *testing.T) {
	font := bundledFont(t, "standard")
	errFull := errors.New("disk full")
	for _, room := range []int{0, 10} {
		w := &failingWriter{room: room, err: errFull}
		if err := RenderTo(w, "Hello\nWorld", font); !errors.Is(err, errFull) {
			t.Errorf("room for %d bytes: error = %v, want %v", room, err, errFull)
		}
		if w.late > 0 {
			t.Errorf("room for %d bytes: %d writes after the failure", room, w.late)
		}
	}
}

// TestOptionsUsedAgain uses the same options for several calls, one after the
// other, and for fonts with different layouts and directions.
func TestOptionsUsedAgain(t *testing.T) {
	fonts := []*Font{
		bundledFont(t, "standard"),
		smushFont(t, -1, "0"),
		smushFont(t, 0, "64"),
		bundledFont(t, "small"),
	}
	fonts[1].PrintDirection = 1

	tests := map[string]func() []Option{
		"none":     func() []Option { return nil },
		"smushing": func() []Option { return []Option{WithLayout(FitSmushing), WithWidth(40)} },
		"kerning": func() []Option {
			return []Option{WithLayout(FitKerning | 1<<20), WithUnknownRune('*'), WithTrimWhitespace(true)}
		},
		"right to left": func() []Option { return []Option{WithPrintDirection(1)} },
	}
	for name, options := range tests {
		t.Run(name, func(t *testing.T) {
			shared := options()
			for range 2 {
				for i, font := range fonts {
					want, err := Render("abc def", font, options()...)
					if err != nil {
						t.Fatal(err)
					}
					got, err := Render("abc def", font, shared...)
					if err != nil || got != want {
						t.Errorf("font %d: Render = %q, %v; want %q", i, got, err, want)
					}
					var buf bytes.Buffer
					if err := RenderTo(&buf, "abc def", font, shared...); err != nil || buf.String() != want {
						t.Errorf("font %d: RenderTo wrote %q, %v; want %q", i, buf.String(), err, want)
					}
				}
			}
		})
	}
}

// eventSink keeps the two events that tell how the layout was chosen.
type eventSink struct {
	merges []debug.LayoutMergeData
	starts []debug.RenderStartData
}

func (s *eventSink) Write(e *debug.Event) error {
	switch data := e.Data.(type) {
	case debug.LayoutMergeData:
		s.merges = append(s.merges, data)
	case debug.RenderStartData:
		s.starts = append(s.starts, data)
	}
	return nil
}

func (s *eventSink) Flush() error { return nil }
func (s *eventSink) Close() error { return nil }

// layoutEvents renders with a debug session and returns the LayoutMerge event
// and the smush mode the renderer used. The output must not change.
func layoutEvents(t *testing.T, font *Font, opts ...Option) (debug.LayoutMergeData, int) {
	t.Helper()
	debug.SetEnabled(true)
	defer debug.SetEnabled(false)

	want, err := Render("abcdefgh", font, opts...)
	if err != nil {
		t.Fatal(err)
	}

	sink := &eventSink{}
	var buf bytes.Buffer
	if err := RenderTo(&buf, "abcdefgh", font, append(opts, WithDebug(debug.NewSession(sink)))...); err != nil {
		t.Fatal(err)
	}
	if buf.String() != want {
		t.Errorf("with debug: %q, without: %q", buf.String(), want)
	}
	if len(sink.merges) != 1 || len(sink.starts) != 1 {
		t.Fatalf("got %d LayoutMerge and %d Start events, want one of each", len(sink.merges), len(sink.starts))
	}
	return sink.merges[0], sink.starts[0].SmushMode
}

func TestLayoutMergeEvent(t *testing.T) {
	const (
		smushing = int(FitSmushing)
		kerning  = int(FitKerning)
		equal    = int(RuleEqualChar)
	)
	withRules := smushFont(t, 15, "143")

	tests := []struct {
		name string
		font *Font
		opts []Option
		want debug.LayoutMergeData
	}{
		{"smushing, font with rules", withRules, []Option{WithLayout(FitSmushing)}, debug.LayoutMergeData{
			RequestedLayout: smushing, FontDefaults: 143, InjectedRules: 15, FinalLayout: 143, FinalSmushMode: 143}},
		{"smushing with a rule", withRules, []Option{WithLayout(FitSmushing | RuleEqualChar)}, debug.LayoutMergeData{
			RequestedLayout: smushing | equal, FontDefaults: 143, FinalLayout: smushing | equal, FinalSmushMode: smushing | equal}},
		{"kerning", withRules, []Option{WithLayout(FitKerning)}, debug.LayoutMergeData{
			RequestedLayout: kerning, FontDefaults: 143, FinalLayout: kerning, FinalSmushMode: kerning}},
		{"kerning with a rule", withRules, []Option{WithLayout(FitKerning | RuleEqualChar)}, debug.LayoutMergeData{
			RequestedLayout: kerning | equal, FontDefaults: 143, FinalLayout: kerning | equal, FinalSmushMode: kerning}},
		{"full width", withRules, []Option{WithLayout(FitFullWidth)}, debug.LayoutMergeData{FontDefaults: 143}},
		{"no layout, smushing font", withRules, nil, debug.LayoutMergeData{
			FontDefaults: 143, FinalLayout: 143, FinalSmushMode: 143}},
		{"no layout, kerning font", smushFont(t, 0, "64"), nil, debug.LayoutMergeData{
			FontDefaults: kerning, FinalLayout: kerning, FinalSmushMode: kerning}},
		{"no layout, full width font", smushFont(t, -1, "0"), nil, debug.LayoutMergeData{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, mode := layoutEvents(t, tt.font, tt.opts...)
			if got.FinalSmushMode != mode {
				t.Errorf("FinalSmushMode = %d, but the renderer used %d", got.FinalSmushMode, mode)
			}

			// The reason is text for people. What the event calls the requested
			// layout means nothing if there was no request.
			got.Rationale = ""
			if tt.opts == nil {
				got.RequestedLayout = 0
			}
			if got != tt.want {
				t.Errorf("event = %+v\nwant    %+v", got, tt.want)
			}
		})
	}
}

// TestLayoutMergeEventNoRules checks only the font's layout in the event. For
// smushing with a font that has no rules, the event names rules and a smush mode
// that the renderer does not use, so they are not checked.
func TestLayoutMergeEventNoRules(t *testing.T) {
	font := smushFont(t, 0, "128")
	for name, opts := range map[string][]Option{"no layout": nil, "smushing": {WithLayout(FitSmushing)}} {
		t.Run(name, func(t *testing.T) {
			got, mode := layoutEvents(t, font, opts...)
			if got.FontDefaults != int(FitSmushing) {
				t.Errorf("FontDefaults = %d, want %d", got.FontDefaults, FitSmushing)
			}
			if mode != int(FitSmushing) {
				t.Errorf("the renderer used smush mode %d, want %d", mode, FitSmushing)
			}
		})
	}
}
