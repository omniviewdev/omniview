package logengine_test

import (
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/logengine"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/text/scan"
)

const benchRows = 100

// written is a line of 120 to 250 bytes of one of four formats, which are mixed as the logs of a cluster are.
func written(i int) string {
	switch i % 4 {
	case 0:
		return fmt.Sprintf(`{"level":"info","ts":"2027-01-02T09:%02d:%02d.123Z","logger":"controller.orders","msg":"reconciled the order","order":"ord-%06d","attempt":%d,"took":"12.5ms","queue":"default"}`, i/60%60, i%60, i, i%5)
	case 1:
		return fmt.Sprintf(`time=2027-01-02T09:%02d:%02dZ level=warn msg="slow query" db=orders table=line_items rows=%d took=%dms request_id=7f9c2ba4e88f827d trace=%016x`, i/60%60, i%60, i%900, i%400, i)
	case 2:
		return fmt.Sprintf(`I0102 09:%02d:%02d.000123    1234 reconciler.go:%d] "Synced the deployment" deployment="shop/checkout" generation=%d duration="38.2ms"`, i/60%60, i%60, 100+i%90, i)
	}
	return fmt.Sprintf(`2027-01-02 09:%02d:%02d,123 ERROR [worker-%d] com.example.shop.Checkout - payment of order %d was refused by https://pay.example.com/v1/charges/%08x after 3 tries`, i/60%60, i%60, i%16, i, i)
}

// frames are n frames of a session in turn, of 100 lines of sources that take turns. Only the first brings the entries of the sources.
func frames(s *session, sources, n int) []signals.Frame {
	lines := make([]ln, max(benchRows, sources))
	for i := range lines {
		lines[i] = ln{source: fmt.Sprintf("shop/checkout-%d", i%sources), ms: int64(i), text: written(i)}
	}
	s.send(lines...)
	made := make([]signals.Frame, n)
	lines = lines[:benchRows]
	for f := range made {
		for i := range lines {
			at := f*benchRows + i
			lines[i] = ln{source: fmt.Sprintf("shop/checkout-%d", at%sources), ms: int64(at / 10), text: written(at)}
		}
		made[f] = s.frame(lines...)
	}
	return made
}

func perLine(b *testing.B) {
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*benchRows), "ns/line")
}

// BenchmarkIngest is one frame of 100 lines, with the reading of each line. The time of each frame is 10 ms after that of the one before, so a log of several sources holds 15 of them.
func BenchmarkIngest(b *testing.B) {
	for _, sources := range []int{1, 20, 200} {
		b.Run(fmt.Sprintf("sources=%d", sources), func(b *testing.B) {
			s := open(b)
			given := frames(s, sources, 64)
			b.ReportAllocs()
			n := 0
			for b.Loop() {
				s.clock.advance(10 * time.Millisecond)
				s.log.Frame(given[n%len(given)])
				n++
			}
			perLine(b)
		})
	}
}

// filled is a log of a million lines, in an engine that has room for them.
func filled(b *testing.B) *session {
	c := newClock()
	s := newSession(b, logengine.New(1<<30, c.clock()).Open(), c)
	given := frames(s, 1, 64)
	for n := range 1_000_000 / benchRows {
		s.log.Frame(given[n%len(given)])
	}
	return s
}

// BenchmarkRead is one page of 500 lines, as it is given and with the places of each line that a view colors.
func BenchmarkRead(b *testing.B) {
	const lines = 500
	c := newClock()
	engine := logengine.New(logengine.DefaultBudget, c.clock())
	s := newSession(b, engine.Open(), c)
	for _, frame := range frames(s, 1, 100) {
		s.log.Frame(frame)
	}
	read := func(b *testing.B, get func(uint64, int, int) (logengine.Page, error)) logengine.Page {
		page, err := get(8000, lines, 1<<20)
		if err != nil || len(page.Lines) != lines {
			b.Fatal("the page is not whole")
		}
		return page
	}
	b.Run("forward", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			read(b, s.log.Read)
		}
	})
	b.Run("back", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			read(b, s.log.ReadBack)
		}
	})
	b.Run("with spans", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			engine.Spans(read(b, s.log.Read).Lines, func(*logengine.Line, []scan.Span, []scan.Style) {})
		}
	})
}

// BenchmarkHistogram counts a million lines in 120 steps.
func BenchmarkHistogram(b *testing.B) {
	s := filled(b)
	for b.Loop() {
		if _, err := s.log.Histogram(base, base+1_200_000, 10_000); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkHeld says what a million lines take beyond their text, as the engine counts it and as the heap has it.
func BenchmarkHeld(b *testing.B) {
	for b.Loop() {
		before := heap()
		c := newClock()
		engine := logengine.New(1<<30, c.clock())
		s := newSession(b, engine.Open(), c)
		given := frames(s, 1, 64)
		lines, text := benchRows, 0
		for i := range benchRows {
			text += len(written(i))
		}
		for lines < 1_000_000 {
			frame := given[lines/benchRows%len(given)]
			s.log.Frame(frame)
			lines += frame.Rows
			text += len(frame.Fields[1].Blob)
		}
		clear(given)
		after := heap()
		b.ReportMetric(float64(engine.Used()-int64(text))/float64(lines), "counted-B/line")
		b.ReportMetric(float64(after-before-int64(text))/float64(lines), "heap-B/line")
		b.ReportMetric(float64(text)/float64(lines), "text-B/line")
		runtime.KeepAlive(s)
	}
}

// heap is the bytes of the live objects.
func heap() int64 {
	runtime.GC()
	runtime.GC() // What a pool let go of in the first is freed by the second.
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

func TestTheLinesOfTheBenchmarksHaveTheLengthsThatTheBudgetNames(t *testing.T) {
	for i := range 4 * benchRows {
		require.LessOrEqual(t, len(written(i)), 250)
		require.GreaterOrEqual(t, len(written(i)), 120)
	}
}
