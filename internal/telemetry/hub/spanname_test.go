package hub

import (
	"bufio"
	"os"
	"strings"
	"testing"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/registry"
)

func TestSpanNameMapsToRegistryForm(t *testing.T) {
	cases := map[string]string{
		"exec.CreateSession":                            "exec.create_session",
		"resource.Action.BulkChild":                     "resource.action.bulk_child",
		"mcp.relay.tools/call":                          "mcp.relay.tools.call",
		"mcp.relay.logging/setLevel":                    "mcp.relay.logging.set_level",
		"omniview/graph.find.v1":                        "omniview.graph.find.v1",
		"PluginService.LoadPlugin":                      "plugin_service.load_plugin",
		"wails.HTTPRequest":                             "wails.http_request",
		"registry request failed":                       "registry_request_failed",
		"host-operation":                                "host_operation",
		"resource.list":                                 "resource.list",
		"omniview.sdk.exec.v1.ExecPlugin/CreateSession": "omniview.sdk.exec.v1.exec_plugin.create_session",
		"/Leading/Slash":                                "leading.slash",
		"9lives":                                        "span.9lives",
		"":                                              "span.",
		"a..b":                                          "a.b",
		"ÜberSpan.Start":                                "ber_span.start",
	}
	for in, want := range cases {
		if got := SpanName(in); got != want {
			t.Errorf("SpanName(%q) = %q, want %q", in, got, want)
		}
		if got := SpanName(in); got != want { // cached path
			t.Errorf("cached SpanName(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestHostSpanNamesAreDeclared checks every span name the host starts today (testdata, from the
// 2026-12-17 inventory) maps to a span the registry declares, so the policy exporter keeps it.
func TestHostSpanNamesAreDeclared(t *testing.T) {
	reg, err := registry.LoadFile("../../../telemetry/registry.yaml")
	if err != nil {
		t.Fatalf("load registry: %v", err)
	}
	f, err := os.Open("testdata/host_span_names.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		n++
		name := SpanName(line)
		if _, ok := reg.Spans[name]; !ok {
			t.Errorf("%q maps to %q, which the registry does not declare", line, name)
		}
	}
	if scanErr := sc.Err(); scanErr != nil {
		t.Fatal(scanErr)
	}
	if n < 300 {
		t.Fatalf("only %d names read", n)
	}
}

func TestSpanNameCacheStopsGrowing(t *testing.T) {
	for i := 0; i < spanNameCacheCap+10; i++ {
		_ = SpanName("Overflow" + strings.Repeat("X", i%7) + string(rune('A'+i%26)) + strings.Repeat("y", i/26))
	}
	if got := spanNames.n.Load(); got > spanNameCacheCap {
		t.Fatalf("cache holds %d names, cap %d", got, spanNameCacheCap)
	}
}

func BenchmarkSpanNameCached(b *testing.B) {
	SpanName("exec.CreateSession")
	b.ReportAllocs()
	for b.Loop() {
		SpanName("exec.CreateSession")
	}
}

func BenchmarkSpanNameRegistryForm(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		SpanName("resource.list")
	}
}
