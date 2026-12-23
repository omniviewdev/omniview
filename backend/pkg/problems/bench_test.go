package problems

import (
	"strconv"
	"testing"
)

// One change among 20,000 records of a source.
func BenchmarkPublishOneChange(b *testing.B) {
	r := New(nil)
	defer r.Close()
	records := make([]Record, 20_000)
	for i := range records {
		records[i] = record("k" + strconv.Itoa(i))
	}
	r.Publish(checks, records, nil)
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		records[0].Title = strconv.Itoa(i)
		r.Publish(checks, records, nil)
	}
}
