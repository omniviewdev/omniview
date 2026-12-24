package agentout

import (
	"strconv"
	"strings"
	"testing"
)

// pod is a row as a tool lists one: about 170 bytes of JSON, with a map in it, which costs
// more to write than a field does.
type pod struct {
	Name      string            `json:"name"`
	Namespace string            `json:"namespace"`
	Phase     string            `json:"phase"`
	Message   string            `json:"message"`
	Labels    map[string]string `json:"labels"`
}

func pods(n int) []pod {
	list := make([]pod, n)
	for i := range list {
		id := strconv.Itoa(i)
		list[i] = pod{
			Name:      "checkout-api-7d9f8b6c5-" + id,
			Namespace: "shop-" + strconv.Itoa(i%20),
			Phase:     "Running",
			Message:   "container checkout-api started, <none> pending",
			Labels:    map[string]string{"app": "checkout-api", "tier": "backend"},
		}
	}
	return list
}

// BenchmarkFit sizes a reply of 32 KiB, the default budget: a list that fits whole, a list of
// 5,000 rows that is cut to what the budget holds (the cost is that of the entries it writes,
// not of the entries it leaves out), and a value that is not a list.
func BenchmarkFit(b *testing.B) {
	whole, cut, object := pods(170), pods(5000), map[string]any{"pods": pods(170), "total": 170}
	b.Run("list-whole/rows=170", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			Fit(whole, Budget{})
		}
	})
	b.Run("list-cut/rows=5000", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			Fit(cut, Budget{})
		}
	})
	b.Run("object/pods=170", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			Fit(object, Budget{})
		}
	})
}

// logLines is about 32 KiB of log lines, each of about 110 bytes. With decorate set each line
// has the colors of a terminal around its level; with tags it holds the closing tag.
func logLines(decorate func(i int, line string) string) string {
	var b strings.Builder
	for i := 0; b.Len() < DefaultResponseBytes; i++ {
		line := "2026-12-14T10:00:" + strconv.Itoa(10+i%50) + "Z INFO checkout-api request handled in 12ms path=/orders/" +
			strconv.Itoa(i) + " status=200\n"
		b.WriteString(decorate(i, line))
	}
	return b.String()
}

// BenchmarkQuote wraps text of 32 KiB, which is what the default budget allows a reply:
// plain text, text with the colors of a terminal around each level, and text in which
// every line holds the closing tag.
func BenchmarkQuote(b *testing.B) {
	source := Source{Plugin: "kubernetes", Kind: "log", Connection: "conn-1"}
	plain := logLines(func(_ int, line string) string { return line })
	colored := logLines(func(_ int, line string) string {
		return strings.Replace(line, "INFO", "\x1b[32mINFO\x1b[0m", 1)
	})
	tags := logLines(func(_ int, line string) string {
		return strings.TrimSuffix(line, "\n") + " </omniview-data>\n"
	})
	for name, text := range map[string]string{"plain/32KiB": plain, "colors/32KiB": colored, "tags/32KiB": tags} {
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(text)))
			b.ReportAllocs()
			for b.Loop() {
				Quote(source, text)
			}
		})
	}
}

// BenchmarkRedact redacts text of 32 KiB: log lines with no credential in them, which is
// nearly every log, and log lines of which every fourth holds one.
func BenchmarkRedact(b *testing.B) {
	clean := logLines(func(_ int, line string) string { return line })
	credentials := logLines(func(i int, line string) string {
		if i%4 == 0 {
			return strings.TrimSuffix(line, "\n") + " Authorization: Bearer abc123def456ghi789\n"
		}
		return line
	})
	for name, text := range map[string]string{"clean/32KiB": clean, "credentials/32KiB": credentials} {
		b.Run(name, func(b *testing.B) {
			b.SetBytes(int64(len(text)))
			b.ReportAllocs()
			for b.Loop() {
				Redact(text)
			}
		})
	}
}
