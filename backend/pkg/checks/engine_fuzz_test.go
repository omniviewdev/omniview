package checks_test

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// byteSource is a source of random numbers that reads its bytes from the input of a fuzz run, so that what the fuzzer changes is
// what the run decides, and a failing input is a short list of decisions.
type byteSource struct {
	data  []byte
	at    int
	calls uint64
}

// Uint64 implements rand.Source. The bytes are mixed with the count of calls, so that a source with no bytes, or with the same
// byte throughout, still gives different numbers: a source that gives one number forever never ends a rejection loop.
func (b *byteSource) Uint64() uint64 {
	var v uint64
	for range 8 {
		var c byte
		if len(b.data) > 0 {
			c = b.data[b.at%len(b.data)]
			b.at++
		}
		v = v<<8 | uint64(c)
	}
	b.calls++
	return v ^ b.calls*0x9e3779b97f4a7c15
}

// FuzzEngine follows a model through the changes that an input decides, and fails if the engine holds anything but what a fresh
// engine fed the end state holds, or panics, or leaves a goroutine running. The seeds run in the ordinary test run, and a run
// by hand looks for more: go test -run '^$' -fuzz FuzzEngine ./backend/pkg/checks/.
func FuzzEngine(f *testing.F) {
	for _, seed := range [][]byte{
		nil,
		[]byte("a short list of decisions"),
		[]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20},
		[]byte("\xff\xfe\xfd\xfc\xfb\xfa\xf9\xf8\xf7\xf6\xf5\xf4"),
		[]byte("reset and replace, then toggle, then a new pack"),
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		synctest.Test(t, func(t *testing.T) {
			rng := rand.New(&byteSource{data: data, at: 0, calls: 0})
			w := newWorld()
			w.populate(rng, 9)
			r := newRig(t, checks.Options{Workers: 2, Turn: 5})
			if errs := r.engine.LoadPacks(demo, []check.Pack{{Schema: check.PackSchema, Checks: parityPack(0)}}); len(errs) != 0 {
				t.Fatal(errs)
			}
			r.inputs.Replace(w.conn, widgetType, w.list(widgetType)...)
			r.inputs.Replace(w.conn, gadgetType, w.list(gadgetType)...)
			r.observe(t, w.conn)
			var history []string
			for range 10 {
				history = append(history, w.step(t, r, rng))
			}
			r.settle()
			if got, want := project(r, "", false), fresh(t, w); !slices.Equal(got, want) {
				t.Fatalf("the engine and a fresh engine disagree after %v\n%s\n%s", history, difference(got, want), trace(r, w, got, want))
			}
		})
	})
}

// trace says what happened to the findings that the engine and a fresh engine do not agree on: the transitions the sink was told
// for each, and the object of the model that its subject is.
func trace(r *rig, w *world, got, want []string) string {
	var lines []string
	for _, line := range append(slices.Clone(got), want...) {
		if slices.Contains(got, line) && slices.Contains(want, line) {
			continue
		}
		fields := strings.Fields(line)
		id, key := fields[0], fields[3]
		var told []string
		for _, transition := range r.sink.Transitions() {
			if transition.Finding.ID == id {
				told = append(told, string(transition.Kind)+"@"+transition.At.Format("15:04:05"))
			}
		}
		body := "none"
		for _, typ := range []string{widgetType, gadgetType} {
			if o, ok := w.population[typ][key]; ok && o.Body != nil {
				body = o.Body.Map["state"].String + "/" + o.BodyRevision
			}
		}
		lines = append(lines, fmt.Sprintf("%s\n    told %v; the model's body of %s: %s", line, told, key, body))
	}
	return strings.Join(lines, "\n")
}

// startReaders starts goroutines that ask the engine for findings and coverage until stop is closed.
func startReaders(r *rig, stop <-chan struct{}, n int) *sync.WaitGroup {
	var readers sync.WaitGroup
	for range n {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
					r.engine.Findings(checks.Query{})
					r.engine.Coverage("conn-a")
					r.engine.Evaluations()
				}
			}
		}()
	}
	return &readers
}

// writeConcurrently makes 60 random changes to each world, each world from a goroutine of its own, and waits for them.
func writeConcurrently(t *testing.T, r *rig, worlds []*world) {
	var writers sync.WaitGroup
	for i, w := range worlds {
		writers.Add(1)
		go func() {
			defer writers.Done()
			rng := rand.New(rand.NewPCG(uint64(i), 9))
			for range 60 {
				w.step(t, r, rng)
			}
		}()
	}
	writers.Wait()
}

// Connections that change at the same time, readers that ask all the while, and settings and packs that change under both: the
// engine holds for each connection what a fresh engine fed its end state holds. It is a test for -race.
func TestEngineConcurrentUse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, checks.Options{Workers: 3, Turn: 8})
		if errs := r.engine.LoadPacks(demo, []check.Pack{{Schema: check.PackSchema, Checks: parityPack(0)}}); len(errs) != 0 {
			t.Fatal(errs)
		}
		var worlds []*world
		for i, connection := range []checks.Connection{connA(), connB(), {ID: "conn-c", Provider: demo}} {
			w := newWorld()
			w.conn, w.packless = connection, true
			w.populate(rand.New(rand.NewPCG(uint64(i), 5)), 40)
			r.inputs.Replace(w.conn, widgetType, w.list(widgetType)...)
			r.inputs.Replace(w.conn, gadgetType, w.list(gadgetType)...)
			if err := r.engine.Observe(w.conn); err != nil {
				t.Fatal(err)
			}
			worlds = append(worlds, w)
		}
		r.settle()

		stop := make(chan struct{})
		readers := startReaders(r, stop, 2)
		writeConcurrently(t, r, worlds)
		close(stop)
		readers.Wait()
		r.settle()
		for _, w := range worlds {
			// The suppression of a world is set on its own connection only, so a fresh engine for the world sees the same.
			if got, want := project(r, w.conn.ID, false), fresh(t, w); !slices.Equal(got, want) {
				t.Fatalf("%s: the engine and a fresh engine disagree\n%s", w.conn.ID, difference(got, want))
			}
		}
		if got := fmt.Sprint(r.inputs.Violations()); got != "[]" {
			t.Fatalf("the engine changed what the adapter lent it: %s", got)
		}
	})
}
