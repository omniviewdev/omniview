package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
)

// A preview holds all of an item: the person sends nothing that they cannot see. The window draws what is in view.
const (
	nanosPerSecond = 1e9
	traceIDShort   = 8
)

// Preview kinds.
const (
	KindTable = "table"
	KindTree  = "tree"
	KindText  = "text"
)

// TreeRow is one node of a tree preview, with its depth; a row's children follow it.
type TreeRow struct {
	Depth  int    `json:"depth"`
	Label  string `json:"label"`
	Detail string `json:"detail"`
}

// PreviewFile is one file of an item as the window draws it.
type PreviewFile struct {
	Name string `json:"name"`
	// Kind is "table", "tree" or "text". Text is pretty-printed JSON or plain text.
	Kind    string     `json:"kind"`
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
	Tree    []TreeRow  `json:"tree"`
	Text    string     `json:"text"`
}

// Preview is what an item holds.
type Preview struct {
	Item  string        `json:"item"`
	Note  string        `json:"note"`
	Files []PreviewFile `json:"files"`
	// NamesMayBeLeft: see [bundle.Bundle].
	NamesMayBeLeft bool `json:"namesMayBeLeft"`
}

func previewOf(it *bundle.Item) Preview {
	p := Preview{Item: string(it.ID), Note: it.Note, Files: []PreviewFile{}, NamesMayBeLeft: false}
	for _, f := range it.Files {
		p.Files = append(p.Files, previewFile(it.ID, f))
	}
	return p
}

func previewFile(id bundle.ItemID, f bundle.File) PreviewFile {
	pf := PreviewFile{Name: f.Name, Kind: "", Columns: []string{}, Rows: [][]string{}, Tree: []TreeRow{}, Text: ""}
	switch {
	case id == bundle.ItemLogs:
		logTable(&pf, f.Data)
	case id == bundle.ItemEvents:
		eventTable(&pf, f.Data)
	case id == bundle.ItemTraces:
		traceTree(&pf, f.Data)
	case id == bundle.ItemProfiles && strings.HasSuffix(f.Name, ".pb.gz"):
		profileTable(&pf, f.Data)
	case id == bundle.ItemFlight && strings.HasSuffix(f.Name, ".trace"):
		traceNote(&pf, len(f.Data))
	case strings.HasSuffix(f.Name, ".jsonl"):
		prettyLines(&pf, f.Data)
	default:
		pf.Kind, pf.Text = KindText, strings.ToValidUTF8(string(f.Data), "?")
	}
	return pf
}

// lines calls fn with each non-empty line of data.
func lines(data []byte, fn func(line []byte)) {
	for _, l := range bytes.Split(data, []byte{'\n'}) {
		if l = bytes.TrimSpace(l); len(l) > 0 {
			fn(l)
		}
	}
}

func decode(line []byte, v any) bool {
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.UseNumber()
	return dec.Decode(v) == nil
}

// logTable draws log records, which are JSON objects with a time, a level and a message.
func logTable(pf *PreviewFile, data []byte) {
	pf.Kind, pf.Columns = KindTable, []string{"Time", "Level", "Message", "Fields"}
	lines(data, func(line []byte) {
		var m map[string]any
		if !decode(line, &m) {
			pf.Rows = append(pf.Rows, []string{"", "", string(line), ""})
			return
		}
		ts, level, msg := take(m, "ts", "time", "timestamp"), take(m, "level", "severity"), take(m, "msg", "message")
		pf.Rows = append(pf.Rows, []string{logTime(ts), level, msg, fieldsText(m)})
	})
}

// take removes the first of the keys that m has and returns it as text.
func take(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			delete(m, k)
			return text(v)
		}
	}
	return ""
}

func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case nil:
		return ""
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

// logTime shows a zap time (seconds since the epoch) as a clock time; other text stays as it is.
func logTime(s string) string {
	if secs, err := strconv.ParseFloat(s, 64); err == nil {
		return time.Unix(0, int64(secs*nanosPerSecond)).UTC().Format("15:04:05.000")
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC().Format("15:04:05.000")
	}
	return s
}

func fieldsText(m map[string]any) string {
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, k+"="+text(m[k]))
	}
	return strings.Join(parts, " ")
}

// otlpAttrs reads OTLP/JSON attributes into a map of text.
func otlpAttrs(raw []any) map[string]string {
	out := map[string]string{}
	for _, a := range raw {
		kv, _ := a.(map[string]any)
		key, _ := kv["key"].(string)
		val, _ := kv["value"].(map[string]any)
		for _, v := range val { // one of stringValue, intValue, boolValue, ...
			out[key] = text(v)
		}
	}
	return out
}

func list(m map[string]any, key string) []any {
	l, _ := m[key].([]any)
	return l
}

func obj(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func nanoTime(v any) string {
	n, err := strconv.ParseInt(text(v), 10, 64)
	if err != nil || n == 0 {
		return ""
	}
	return time.Unix(0, n).UTC().Format("15:04:05.000")
}

// eventTable draws the log records of the events item (OTLP/JSON).
func eventTable(pf *PreviewFile, data []byte) {
	pf.Kind, pf.Columns = KindTable, []string{"Time", "Severity", "Event", "Attributes"}
	lines(data, func(line []byte) {
		var req map[string]any
		if decode(line, &req) {
			for _, rl := range list(req, "resourceLogs") {
				for _, sl := range list(obj(rl), "scopeLogs") {
					for _, rec := range list(obj(sl), "logRecords") {
						addEventRow(pf, obj(rec))
					}
				}
			}
		}
	})
}

func addEventRow(pf *PreviewFile, r map[string]any) {
	attrs := otlpAttrs(list(r, "attributes"))
	name := attrs["event.name"]
	delete(attrs, "event.name")
	if name == "" {
		name = text(obj(r["body"])["stringValue"])
	}
	pf.Rows = append(pf.Rows, []string{nanoTime(r["timeUnixNano"]), text(r["severityText"]), name, attrsText(attrs)})
}

func attrsText(a map[string]string) string {
	keys := make([]string, 0, len(a))
	for k := range a {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+a[k])
	}
	return strings.Join(parts, " ")
}

type spanNode struct {
	id, parent, name, detail string
	start                    int64
	children                 []*spanNode
}

// traceTree draws the spans of the traces item (OTLP/JSON) as one tree per trace.
func traceTree(pf *PreviewFile, data []byte) {
	pf.Kind = KindTree
	byTrace := map[string][]*spanNode{}
	var order []string
	lines(data, func(line []byte) {
		var req map[string]any
		if decode(line, &req) {
			order = collectSpans(byTrace, order, req)
		}
	})
	for _, trace := range order {
		short := trace
		if len(short) > traceIDShort {
			short = short[:traceIDShort]
		}
		pf.Tree = append(pf.Tree, TreeRow{Depth: 0, Label: "trace " + short, Detail: fmt.Sprintf("%d spans", len(byTrace[trace]))})
		for _, r := range link(byTrace[trace]) {
			walk(pf, r, 1)
		}
	}
}

// collectSpans adds the spans of one OTLP/JSON request to byTrace and returns the trace ids in the order they were first seen.
func collectSpans(byTrace map[string][]*spanNode, order []string, req map[string]any) []string {
	for _, rs := range list(req, "resourceSpans") {
		for _, ss := range list(obj(rs), "scopeSpans") {
			for _, sp := range list(obj(ss), "spans") {
				trace := text(obj(sp)["traceId"])
				if _, seen := byTrace[trace]; !seen {
					order = append(order, trace)
				}
				byTrace[trace] = append(byTrace[trace], spanOf(obj(sp)))
			}
		}
	}
	return order
}

// spanOf reads one OTLP/JSON span.
func spanOf(s map[string]any) *spanNode {
	start, _ := strconv.ParseInt(text(s["startTimeUnixNano"]), 10, 64)
	end, _ := strconv.ParseInt(text(s["endTimeUnixNano"]), 10, 64)
	detail := time.Duration(end - start).Round(time.Microsecond).String()
	if code := text(obj(s["status"])["code"]); code != "" && code != "0" && code != "STATUS_CODE_UNSET" && code != "STATUS_CODE_OK" {
		detail += " error"
	}
	return &spanNode{id: text(s["spanId"]), parent: text(s["parentSpanId"]), name: text(s["name"]), detail: detail, start: start, children: nil}
}

// link connects spans to their parents and returns the roots, earliest first. A span whose parent is not in the item is a root.
func link(spans []*spanNode) []*spanNode {
	byID := map[string]*spanNode{}
	for _, s := range spans {
		byID[s.id] = s
	}
	var roots []*spanNode
	for _, s := range spans {
		if p, ok := byID[s.parent]; ok && s.parent != "" && p != s {
			p.children = append(p.children, s)
		} else {
			roots = append(roots, s)
		}
	}
	sortSpans(roots)
	return roots
}

func sortSpans(s []*spanNode) {
	sort.SliceStable(s, func(i, j int) bool { return s[i].start < s[j].start })
}

func walk(pf *PreviewFile, n *spanNode, depth int) {
	pf.Tree = append(pf.Tree, TreeRow{Depth: depth, Label: n.name, Detail: n.detail})
	sortSpans(n.children)
	for _, c := range n.children {
		walk(pf, c, depth+1)
	}
}

// prettyLines draws a JSON-lines file as indented JSON, a record after another.
func prettyLines(pf *PreviewFile, data []byte) {
	pf.Kind = KindText
	var out strings.Builder
	lines(data, func(line []byte) {
		var buf bytes.Buffer
		if json.Indent(&buf, line, "", "  ") != nil {
			buf.Reset()
			buf.Write(line)
		}
		out.Write(buf.Bytes())
		out.WriteByte('\n')
	})
	pf.Text = strings.ToValidUTF8(out.String(), "?")
}
