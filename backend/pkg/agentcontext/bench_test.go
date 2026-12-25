package agentcontext

import "testing"

// The rows of page context in docs/agents/budgets.md. None is a test: no number is asserted.

func BenchmarkPublish(b *testing.B) {
	r := newRig(b)
	record := detailOf("widgets", "x")
	encoded := encode(b, record)
	r.publish(b, "main", record)
	window := r.windows["main"]
	b.ReportAllocs()
	for b.Loop() {
		if err := r.store.Publish(window, encoded, live); err != nil {
			b.Fatal(err)
		}
	}
	// Set after the loop, which drops what was reported before it.
	b.ReportMetric(float64(len(encoded)), "record-B")
}

// BenchmarkRead is one read of a detail page with a subject and a focus, and with what one of everything a source says.
func BenchmarkRead(b *testing.B) {
	r := newRig(b)
	record := detailOf("widgets", "x")
	record["focus"] = subjectOf("c1", "widgets", "focused", "")
	r.publish(b, "main", record)
	r.saying(factsOf("x"))
	gate := newGate()
	body, _ := r.read(b, gate)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := r.view.Read(b.Context(), gate, "", roomFor(8<<10)); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(len(body)), "answer-B")
}

// BenchmarkWatched is what one watch costs a change: the answer computed again and compared.
func BenchmarkWatched(b *testing.B) {
	r := newRig(b)
	r.publish(b, "main", detailOf("widgets", "x"))
	gate := newGate()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := r.view.compared(gate, ""); err != nil {
			b.Fatal(err)
		}
	}
}
