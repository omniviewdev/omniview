package logengine_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/logengine"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/text/scan"
)

// fill sends n lines of ten bytes of one source, numbered on from first.
func (s *session) fill(first, n int) {
	s.t.Helper()
	lines := make([]ln, n)
	for i := range lines {
		lines[i] = ln{source: "a", ms: int64(first + i), text: fmt.Sprintf("%010d", first+i)}
	}
	s.send(lines...)
}

func span(from, to uint64) []uint64 {
	all := []uint64{}
	for n := from; n <= to; n++ {
		all = append(all, n)
	}
	return all
}

func TestAReadGoesForwardAndBackOverBlocks(t *testing.T) {
	const edge = logengine.MaxBlockLines
	s := open(t)
	s.fill(1, edge+100)
	for name, test := range map[string]struct {
		read         func(uint64, int, int) (logengine.Page, error)
		at           uint64
		lines, bytes int
		want         []uint64
	}{
		"from the first":                      {s.log.Read, 0, 3, 1000, span(1, 3)},
		"over the edge of a block":            {s.log.Read, edge - 1, 4, 1000, span(edge-1, edge+2)},
		"to the end":                          {s.log.Read, edge + 99, 10, 1000, span(edge+99, edge+100)},
		"behind the end":                      {s.log.Read, edge + 101, 10, 1000, span(1, 0)},
		"as many as the bytes allow":          {s.log.Read, edge - 1, 100, 35, span(edge-1, edge+1)},
		"one line whatever its bytes":         {s.log.Read, 5, 100, 0, span(5, 5)},
		"no line when none is asked for":      {s.log.Read, 5, 0, 1000, span(1, 0)},
		"back from the end":                   {s.log.ReadBack, 1 << 60, 3, 1000, span(edge+98, edge+100)},
		"back over the edge of a block":       {s.log.ReadBack, edge + 2, 4, 1000, span(edge-2, edge+1)},
		"back to the first":                   {s.log.ReadBack, 3, 10, 1000, span(1, 2)},
		"back from the first":                 {s.log.ReadBack, 1, 10, 1000, span(1, 0)},
		"back as many as the bytes allow":     {s.log.ReadBack, edge + 2, 100, 35, span(edge-1, edge+1)},
		"back one line whatever its bytes":    {s.log.ReadBack, 5, 100, 0, span(4, 4)},
		"back no line when none is asked for": {s.log.ReadBack, 5, 0, 1000, span(1, 0)},
	} {
		t.Run(name, func(t *testing.T) {
			page, err := test.read(test.at, test.lines, test.bytes)
			require.NoError(t, err)
			assert.Equal(t, test.want, numbers(page))
			assert.Equal(t, uint64(1), page.First)
			assert.Equal(t, uint64(edge+101), page.Next)
			for _, line := range page.Lines {
				assert.Equal(t, fmt.Sprintf("%010d", line.Number), string(line.Text))
			}
		})
	}
}

func TestAnEmptyLogHasAnEmptyPage(t *testing.T) {
	s := open(t)
	for _, read := range []func(uint64, int, int) (logengine.Page, error){s.log.Read, s.log.ReadBack} {
		page, err := read(0, 10, 100)
		require.NoError(t, err)
		assert.Equal(t, logengine.Page{First: 1, Next: 1, Lines: []logengine.Line{}}, page)
	}
}

func TestWhatAReaderHasStaysWhileTheLogGoesOn(t *testing.T) {
	s := open(t)
	s.fill(1, 10)
	page, err := s.log.Read(1, 10, 1000)
	require.NoError(t, err)
	s.fill(11, 2*logengine.MaxBlockLines)
	s.log.Close()
	for _, line := range page.Lines {
		assert.Equal(t, fmt.Sprintf("%010d", line.Number), string(line.Text))
	}
}

func TestABlockIsSealedAtItsMostText(t *testing.T) {
	s := open(t)
	long := strings.Repeat("x", logengine.MaxBlockText/2)
	s.send(named("a", 1, long), named("a", 2, long), named("a", 3, "short"))
	page, err := s.log.Read(2, 10, 1<<30)
	require.NoError(t, err)
	require.Equal(t, []uint64{2, 3}, numbers(page))
	assert.Len(t, page.Lines[0].Text, len(long))
	assert.Equal(t, "short", string(page.Lines[1].Text))
}

func TestTheDetailOfALine(t *testing.T) {
	s := open(t)
	s.send(at("a", 100), ln{source: "a", ms: 200, text: `{"msg":"took \"long\"","http":{"status":502},"level":"info"}`, level: severity.Warning})
	detail, err := s.log.Detail(2)
	require.NoError(t, err)
	assert.Equal(t, scan.JSON, detail.Format)
	assert.Equal(t, severity.Warning, detail.Level, "the level that the source gave")
	assert.Equal(t, `took "long"`, detail.Message)
	assert.Contains(t, detail.Fields, logengine.Field{Name: "http.status", Value: "502", Kind: scan.KindNumber})

	_, err = s.log.Detail(3)
	require.ErrorIs(t, err, logengine.ErrNotHeld)
	_, err = s.log.Detail(0)
	require.ErrorIs(t, err, logengine.ErrNotHeld)
}

func TestTheFieldsOfALineAreFoundHoweverManyNamesWereMet(t *testing.T) {
	c := newClock()
	engine := logengine.New(logengine.DefaultBudget, c.clock())
	s := newSession(t, engine.Open(), c)
	lines := make([]ln, scan.MaxKeys/200+1)
	for i := range lines {
		var text strings.Builder
		for k := range 200 {
			fmt.Fprintf(&text, "key%d=1 ", i*200+k)
		}
		lines[i] = named("a", int64(i), text.String())
	}
	s.send(lines...)
	for _, number := range []uint64{1, uint64(len(lines))} {
		detail, err := s.log.Detail(number)
		require.NoError(t, err)
		assert.Len(t, detail.Fields, 200)
	}
}

func TestTheSpansOfLines(t *testing.T) {
	s := open(t)
	colored := "\x1b[31mred\x1b[0m GET https://example.com 200"
	s.send(at("a", 1))
	s.send(ln{source: "b", ms: 2, text: colored, replay: true}) // It comes behind a marker.
	s.caughtUp("b")
	s.clock.advance(logengine.HoldTime)
	page, err := s.log.Read(1, 10, 1000)
	require.NoError(t, err)
	require.Len(t, page.Lines, 3)

	var read []string
	s.engine.Spans(page.Lines, func(line *logengine.Line, spans []scan.Span, styles []scan.Style) {
		said := []string{string(line.Text)}
		if line.Flags&logengine.FlagJoined != 0 {
			said[0] = "marker"
			assert.Empty(t, spans)
		}
		for _, each := range spans {
			if each.Kind == scan.KindURL {
				said = append(said, string(line.Text[each.Start:each.End]))
			}
		}
		if len(styles) > 0 {
			assert.Equal(t, scan.PaletteColor|1, styles[0].Text)
			said = append(said, "red")
		}
		read = append(read, strings.Join(said, " "))
	})
	assert.Equal(t, []string{"a@1", "marker", colored + " https://example.com red"}, read)
}

// A log that is shown keeps what it found in its newest lines. A reader cannot tell, but by the time it takes.
func TestTheSpansOfALogThatIsShownAreThoseOfOneThatIsNot(t *testing.T) {
	texts := []string{"level=info n=1 path=/a", "", "\x1b[1;32mok\x1b[0m in 3ms", `{"level":"warn","msg":"x"}`}
	spansOf := func(shown func(block int) bool) []string {
		s := open(t)
		for block := range 4 {
			s.log.SetShown(shown(block))
			lines := make([]ln, logengine.MaxBlockLines)
			for i := range lines {
				lines[i] = ln{source: "a", ms: int64(i), text: texts[i%len(texts)]}
			}
			s.send(lines[:1000]...)
			s.send(lines[1000:]...)
		}
		page, err := s.log.Read(1, 4*logengine.MaxBlockLines, 1<<30)
		require.NoError(t, err)
		var said []string
		s.engine.Spans(page.Lines, func(line *logengine.Line, spans []scan.Span, styles []scan.Style) {
			said = append(said, fmt.Sprint(line.Number, spans, styles))
		})
		return said
	}
	want := spansOf(func(int) bool { return false })
	assert.Equal(t, want, spansOf(func(int) bool { return true }))
	assert.Equal(t, want, spansOf(func(block int) bool { return block%2 == 1 }))
}

func TestAHistogramCountsTheLinesOfEachStepByTheirLevel(t *testing.T) {
	s := open(t)
	s.send(at("a", 5))
	s.send(replayed("b", 10)) // It comes behind a marker, which is no line.
	s.caughtUp("b")
	s.send(
		ln{source: "a", ms: 9, text: "x", level: severity.Error}, ln{source: "a", ms: 19, text: "x", level: severity.Error}, ln{source: "a", ms: 20, text: "x", level: severity.Info},
		ln{source: "a", ms: 24, text: "x"}, ln{source: "a", ms: 25, text: "x"}, untimed("a", "x"),
	)
	s.clock.advance(logengine.HoldTime)
	require.Len(t, s.shown(), 9)
	got, err := s.log.Histogram(base+5_000, base+25_000, 8_000)
	require.NoError(t, err)
	errors, info := severity.Error.Rank(), severity.Info.Rank()
	want := make([]logengine.Counts, 3)
	want[0][0], want[0][errors] = 2, 1
	want[1][errors], want[1][info] = 1, 1
	want[2][0] = 1
	assert.Equal(t, want, got, "the last step ends where the range does")
}

func TestAHistogramHasABoundOnItsSteps(t *testing.T) {
	s := open(t)
	for name, test := range map[string]struct {
		from, to, step int64
		steps          int
	}{
		"the most":               {0, logengine.MaxSteps * 10, 10, logengine.MaxSteps},
		"one too many":           {0, logengine.MaxSteps*10 + 1, 10, 0},
		"no time":                {10, 10, 1, 0},
		"backwards":              {10, 5, 1, 0},
		"steps of none":          {0, 10, 0, 0},
		"one step for it all":    {0, 10, 1 << 62, 1},
		"more than a span holds": {-1 << 63, 1<<63 - 1, 1 << 62, 0},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := s.log.Histogram(test.from, test.to, test.step)
			if test.steps == 0 {
				require.ErrorIs(t, err, logengine.ErrRange)
				return
			}
			require.NoError(t, err)
			assert.Len(t, got, test.steps)
		})
	}
}
