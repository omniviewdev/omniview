package mcprelay

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v1/logs"
	sdkmetric "github.com/omniviewdev/plugin-sdk/pkg/v1/metric"
	sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"
)

// The reply path of the relay's own replies. A reply goes through it once, where it is made, in the order that the package
// agentout sets: the strings of the value are redacted, the value is cut to the size that the person set (see
// [agentout.ResponseBytesFrom]), and the text block is quoted as data.
//
// THE SIZE IS THE RESULT. The person's size bounds the bytes of the whole result that the agent receives for a call: every
// block of content, the structured content, _meta, the URI of a resource and the member "cut", measured on the JSON that is
// written, after the quotes and the escapes of JSON and of HTML are in it (see [encodedSize]). Only the framing of JSON-RPC
// and HTTP is outside. A reply is fitted against that measure, never against an estimate of it: it is built, measured, and
// built again with fewer whole entries until it fits.
//
// A reply that has a list that does not fit keeps whole entries and says in a member "cut" how many entries it left out, the
// budget that cut it and how to ask for less. A log keeps its newest lines. A value that has no list to cut, or whose first
// entry does not fit, is shown whole or not at all: the reply is then the notice of [agentout.TooLarge], and nothing of the
// value.
//
// The text block and the structured content show the same body, because the protocol asks a tool that returns structured
// content to write it also as text and because the reply of every kind has a text block. Both count. That halves what a size
// holds, and it is the cost of the text block.
//
// A host family's answer goes through the same path (see [hostToolResult]): the family writes JSON and cuts its lists to the room that the relay tells it of, and the relay
// redacts, quotes once and measures the whole result against the same size.
//
// Host words are not data. A fixed sentence of the host is never quoted. A string that a caller, a plugin or a person wrote
// is never put in a host sentence: it is put in an envelope, cut to a small bound.

// provenanceKey is the key of a reply's _meta that says where the reply came from. It holds ids and never a name.
const provenanceKey = "dev.omniview/provenance"

// The kinds of source of a reply, beside the kind of a resource read, which is the operation that it ran (for example
// "resource.Get").
const (
	kindTool        = "tool"
	kindCatalog     = "catalog"
	kindLogs        = "logs"
	kindEvents      = "events"
	kindHealth      = "health"
	kindMetrics     = "metrics"
	kindConnections = "connections"
	kindEcho        = "input"
)

// provenance is what _meta says of a reply.
type provenance struct {
	Plugin     string `json:"plugin"`
	Kind       string `json:"kind"`
	Connection string `json:"connection,omitempty"`
}

// cutNotice is the member "cut" of a reply that left entries out.
type cutNotice struct {
	agentout.Truncation
	// Ask says how to ask for less. It is a fixed sentence of the host.
	Ask string `json:"ask,omitempty"`
	// TypesOmitted is how many resource types of a catalog the list of types leaves out.
	TypesOmitted int `json:"typesOmitted,omitempty"`
}

// The sentences that say how to ask for less. They are the host's words.
const (
	askSmallerLimit   = "Ask again with a smaller limit."
	askFewerLines     = "Ask again with fewer lines (a smaller tailLines)."
	askFewerPoints    = "Ask again for a shorter window or a larger stepSeconds."
	askResourceType   = "Pass resource_type to get the tools of one type; every resource type is in types."
	askOneAction      = `The tools are listed without their input schemas. Pass arguments {"action":"<action id>"} to get one action in full, and {"after":"<next>"} to go on after the last tool shown.`
	askRaiseSize      = "This cannot be narrowed. Ask the person to raise the reply size in Omniview."
	askConnectionSize = "Labels, descriptions and enabled tools were left out of some connections to fit the size; every connection is listed by id and name. Ask the person to raise the reply size in Omniview to see them."
)

const (
	// entryHint is how many entries a plan makes room for before it knows how many it keeps.
	entryHint = 64
	halve     = 2
)

// resultTypeReserve is the bytes that go-sdk v1.8.0 appends to a result after the relay has measured it: `,"resultType":"complete"`,
// for a client whose initialization asked for protocol 2026-07-28 or later, which the server negotiates down but remembers
// (mcp/mrtr.go:54-69). Every measure holds them back, so that a result is at most the size on the wire for any client.
const resultTypeReserve = len(`,"resultType":"complete"`)

// encodedSize is the bytes of the JSON that the transport writes for v, with the member that the SDK may add: the measure of the
// size of a reply.
func encodedSize(v any) (int, error) {
	encoded, err := json.Marshal(v)
	if err != nil {
		return 0, err
	}
	return len(encoded) + resultTypeReserve, nil
}

// idBytes is the most bytes of an id that a reply says in its provenance and in the tag of its envelope. The ids of plugins are short;
// a connection id is a string that a caller or a plugin made, and is cut so that no id can make a reply that always fits larger than the least size.
const idBytes = 128

// boundedID is id, cut to [idBytes].
func boundedID(id string) string { return cut(id, idBytes) }

// replyFrame is what every reply of one call shares: where it came from and the room it has.
type replyFrame struct {
	source agentout.Source
	// size is the most bytes of the whole result.
	size int
	// declarations says that the value is declarations (the schemas of tools), whose members are not data to redact by key.
	declarations bool
}

// newReplyFrame makes the frame of a reply of plugin's, of this kind, from this connection. The size is the person's, which
// dispatch put in ctx; a context that holds none is the least size (see [agentout.ResponseBytesFrom]).
func newReplyFrame(ctx context.Context, plugin, kind, connection string) replyFrame {
	return replyFrame{source: agentout.Source{Plugin: boundedID(plugin), Kind: kind, Connection: boundedID(connection)}, size: agentout.ResponseBytesFrom(ctx), declarations: false}
}

// result is the reply of text, which is quoted already, with structured as its structured content when there is some.
func (f replyFrame) result(text string, structured json.RawMessage) *mcp.CallToolResult {
	out := new(mcp.CallToolResult)
	out.Content = []mcp.Content{&mcp.TextContent{Text: text, Meta: nil, Annotations: nil}}
	if len(structured) > 0 {
		out.StructuredContent = structured
	}
	out.Meta = mcp.Meta{provenanceKey: provenance{Plugin: f.source.Plugin, Kind: f.source.Kind, Connection: f.source.Connection}}
	return out
}

// tooLarge is the reply to a value that does not fit and cannot be cut: the notice of [agentout.TooLarge], and the sentence that
// says what to do when there is one, in the envelope, and no value.
func (f replyFrame) tooLarge(ask string) *mcp.CallToolResult {
	_, truncation := agentout.TooLarge(agentout.Budget{ResponseBytes: f.size, ItemLimit: 0})
	notice, _ := json.Marshal(cutNotice{Truncation: truncation, Ask: ask, TypesOmitted: 0}) // a bool, numbers and a fixed sentence: it always encodes
	result := f.result(agentout.Quote(f.source, string(notice)), nil)
	if size, err := encodedSize(result); err != nil || size > f.size {
		result.Meta = nil // the provenance goes last
	}
	return result
}

// assemble makes the reply for v and measures it: v is written as JSON, its credentials removed, and the text is that JSON in the
// envelope, beside the same JSON as the structured content.
func (f replyFrame) assemble(v any) (*mcp.CallToolResult, int, error) {
	var buf bytes.Buffer
	if err := encodeJSON(&buf, v); err != nil {
		return nil, 0, err
	}
	body := redactDocument(buf.Bytes(), f.declarations)
	result := f.result(agentout.Quote(f.source, string(body)), body)
	size, err := encodedSize(result)
	return result, size, err
}

// cutPlan says how a value is cut: which entries it has, in the order they are kept, and how a value is made of the first n of them.
type cutPlan[E any] struct {
	// total is how many entries the value holds. A value with none is shown whole or not at all.
	total int
	// entry is the entry i, ready to be written: its credentials removed and its strings defused.
	entry func(i int) (E, error)
	// lower is the bytes that the entry adds to the result, at the least, in one of its two copies.
	lower func(E) int
	// doc is the value that keeps these entries, in the order that the entries were given, and says it was cut when cut is not nil.
	doc func(kept []E, cut *cutNotice) any
	// omitted is how many entries the value leaves out when it keeps n.
	omitted func(kept int) int
	// ask is the sentence that says how to ask for less.
	ask string
	// partial says that a reply that keeps no entry is still a reply, because it shows the rest in a shorter form.
	partial bool
	// refuse is the sentence of the notice that answers a value of which no entry fits.
	refuse string
}

// fitted is a reply that was fitted, and how much of its value it holds.
type fitted struct {
	result *mcp.CallToolResult
	kept   int
	whole  bool
}

// fitPlan makes the reply for the value of plan: the whole value when it fits, else the most whole entries that do, found by
// building the reply and measuring it. A reply that keeps no entry is the notice of [agentout.TooLarge].
func fitPlan[E any](f replyFrame, p cutPlan[E]) (fitted, error) {
	entries := make([]E, 0, min(p.total, entryHint))
	lower, exceeded := 0, false
	for i := 0; i < p.total && !exceeded; i++ {
		entry, err := p.entry(i)
		if err != nil {
			return fitted{}, err
		}
		entries = append(entries, entry)
		// The structured copy of an entry is written as it is, and is the least of it that a reply holds: the text copy loses what Quote strips.
		lower += p.lower(entry) + 1
		exceeded = lower > f.size
	}
	most := len(entries) // the most entries that can fit
	if exceeded {
		most--
	}
	build := func(n int, cut *cutNotice) (*mcp.CallToolResult, bool, error) {
		result, size, err := f.assemble(p.doc(entries[:n:n], cut))
		return result, size <= f.size, err
	}
	if !exceeded {
		result, ok, err := build(most, nil)
		if err != nil {
			return fitted{}, err
		}
		if ok {
			return fitted{result: result, kept: most, whole: true}, nil
		}
	}
	if p.total == 0 {
		return fitted{result: f.tooLarge(p.refuse), kept: 0, whole: false}, nil
	}
	var best *mcp.CallToolResult
	bestN := -1
	for lo, hi := 0, most; lo <= hi; {
		mid := lo + (hi-lo)/halve
		result, ok, err := build(mid, cutOf(f, p, mid))
		if err != nil {
			return fitted{}, err
		}
		if ok {
			best, bestN, lo = result, mid, mid+1
		} else {
			hi = mid - 1
		}
	}
	if bestN < 0 || (bestN == 0 && !p.partial) {
		return fitted{result: f.tooLarge(p.refuse), kept: 0, whole: false}, nil
	}
	return fitted{result: best, kept: bestN, whole: false}, nil
}

// cutOf is the member "cut" of a value that keeps n entries.
func cutOf[E any](f replyFrame, p cutPlan[E], n int) *cutNotice {
	return &cutNotice{
		TypesOmitted: 0,
		Truncation:   agentout.Truncation{Truncated: true, Omitted: p.omitted(n), Budget: agentout.Budget{ResponseBytes: f.size, ItemLimit: 0}},
		Ask:          p.ask,
	}
}

// encodeJSON writes the compact JSON of v, without the escapes of HTML that the standard library adds, so that a value of
// <none> reads as <none>. A client that reads the structured content gets the same value either way.
func encodeJSON(buf *bytes.Buffer, v any) error {
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return err
	}
	buf.Truncate(buf.Len() - len("\n")) // Encode ends what it writes with a newline
	return nil
}

// encodeEntry is the JSON of one entry, its credentials removed.
func encodeEntry(v any) (json.RawMessage, error) {
	declared, isDeclaration := v.(declaration)
	if isDeclaration {
		v = declared.value
	}
	var buf bytes.Buffer
	if err := encodeJSON(&buf, v); err != nil {
		return nil, err
	}
	return redactDocument(buf.Bytes(), isDeclaration), nil
}

// declaration is a value that declares: the schema of a tool, whose members are not data to redact by key.
type declaration struct{ value any }

func rawLength(e json.RawMessage) int { return len(e) }

// listPlan is the plan of a value with one list of entries. The entries are kept from the start of the list, or from its end when
// newest is set, in which case the first entry kept is the last of the list. prepare makes an entry that is not written as it is.
func listPlan[T any](items []T, newest bool, ask string, prepare func(*T) any, doc func(kept []json.RawMessage, cut *cutNotice) any) cutPlan[json.RawMessage] {
	return cutPlan[json.RawMessage]{
		total: len(items),
		entry: func(i int) (json.RawMessage, error) {
			item := &items[i]
			if newest {
				item = &items[len(items)-1-i]
			}
			if prepare != nil {
				return encodeEntry(prepare(item))
			}
			return encodeEntry(item)
		},
		lower:   rawLength,
		doc:     doc,
		omitted: func(kept int) int { return len(items) - kept },
		ask:     ask,
		partial: false,
		refuse:  ask,
	}
}

// wholePlan is the plan of a value that has no list to cut.
func wholePlan(v any) cutPlan[json.RawMessage] {
	return cutPlan[json.RawMessage]{
		total: 0, entry: nil, lower: rawLength, ask: "", partial: false, refuse: "",
		doc:     func([]json.RawMessage, *cutNotice) any { return v },
		omitted: func(int) int { return 0 },
	}
}

// reversed is entries in the other order, in a list of its own.
func reversed(entries []json.RawMessage) []json.RawMessage {
	out := make([]json.RawMessage, len(entries))
	for i, entry := range entries {
		out[len(entries)-1-i] = entry
	}
	return out
}

// The values of a read, with the list that is cut written as the entries that were kept. Each embeds the result of the read: a
// member of the outer struct hides the member of the same name that it embeds.
type (
	collectionDoc struct {
		ResourceCollection
		Records []json.RawMessage `json:"records"`
	}
	logsDoc struct {
		ResourceLogsResult
		Logs logsBody `json:"logs"`
	}
	logsBody struct {
		Lines                []json.RawMessage `json:"lines"`
		Truncated            bool              `json:"truncated"`
		SourceMayBeTruncated bool              `json:"source_may_be_truncated"`
	}
	eventsDoc struct {
		ResourceEventsResult
		Events []json.RawMessage `json:"events"`
	}
	scopeValuesDoc struct {
		ResourceScopeValuesResult
		Values []json.RawMessage `json:"values"`
	}
	metricsDoc struct {
		ResourceMetricsResult
		Results []metricDoc `json:"results"`
	}
	metricDoc struct {
		TimeSeries     *seriesDoc                `json:"time_series,omitempty"`
		CurrentValue   *sdkmetric.CurrentValue   `json:"current_value,omitempty"`
		AggregateValue *sdkmetric.AggregateValue `json:"aggregate_value,omitempty"`
	}
	seriesDoc struct {
		MetricID   string            `json:"metric_id"`
		DataPoints []json.RawMessage `json:"data_points"`
		Labels     map[string]string `json:"labels"`
	}
)

// resourceReply makes the reply of a resource operation that ran: value is what dispatchBoundResource answered.
func resourceReply(ctx context.Context, tool ToolInfo, value any) (*mcp.CallToolResult, error) {
	binding := tool.Resource
	kind := binding.Operation
	switch value.(type) {
	case ResourceLogsResult:
		kind = kindLogs
	case ResourceEventsResult:
		kind = kindEvents
	case ResourceHealthResult:
		kind = kindHealth
	case ResourceMetricsResult:
		kind = kindMetrics
	}
	frame := newReplyFrame(ctx, tool.PluginID, kind, binding.Route.Connection)
	var plan cutPlan[json.RawMessage]
	switch v := value.(type) {
	case ResourceCollection:
		plan = collectionPlan(v)
	case ResourceLogsResult:
		plan = logsPlan(v)
	case ResourceEventsResult:
		plan = listPlan(v.Events, false, askSmallerLimit, nil, func(kept []json.RawMessage, cut *cutNotice) any {
			out := eventsDoc{ResourceEventsResult: v, Events: kept}
			out.Cut = cut
			return out
		})
	case ResourceMetricsResult:
		return metricsReply(frame, v)
	case ResourceScopeValuesResult:
		plan = listPlan(v.Values, false, askRaiseSize, nil, func(kept []json.RawMessage, cut *cutNotice) any {
			out := scopeValuesDoc{ResourceScopeValuesResult: v, Values: kept}
			out.Cut = cut
			return out
		})
	default:
		plan = wholePlan(value)
	}
	answer, err := fitPlan(frame, plan)
	if err != nil {
		return nil, err
	}
	if collection, ok := value.(ResourceCollection); ok && !answer.whole && collection.Continuation != nil {
		// The page was not shown whole, so its continuation would skip records. Nothing can use it now.
		forgetResourceCursor(*collection.Continuation)
	}
	return answer.result, nil
}

// collectionPlan keeps whole records from the start. A collection that was cut has no continuation, and says how many records it shows.
func collectionPlan(v ResourceCollection) cutPlan[json.RawMessage] {
	return listPlan(v.Records, false, askSmallerLimit, nil, func(kept []json.RawMessage, cut *cutNotice) any {
		out := collectionDoc{ResourceCollection: v, Records: kept}
		out.ResourceCollection.Records = nil
		if cut != nil {
			out.Continuation, out.Returned, out.Cut = nil, len(kept), cut
		}
		return out
	})
}

// logsPlan keeps the newest lines of a log read, and defuses the text of each as [agentout.Plain] says.
func logsPlan(v ResourceLogsResult) cutPlan[json.RawMessage] {
	if v.Logs == nil {
		return wholePlan(v)
	}
	return listPlan(v.Logs.Lines, true, askFewerLines, func(line *sdklogs.LogLine) any {
		defused := *line
		defused.Content = agentout.Plain(defused.Content)
		return &defused
	}, func(kept []json.RawMessage, cut *cutNotice) any {
		out := logsDoc{ResourceLogsResult: v, Logs: logsBody{Lines: reversed(kept), Truncated: v.Logs.Truncated, SourceMayBeTruncated: v.Logs.SourceMayBeTruncated}}
		out.Cut = cut // the newest line came first, and the lines are in their order
		return out
	})
}

// metricsReply keeps the newest points of every series of a metric read. An entry of the plan is the point of each series that
// has so many, counted from the newest.
func metricsReply(f replyFrame, v ResourceMetricsResult) (*mcp.CallToolResult, error) {
	var series [][]sdkmetric.DataPoint // the points of each series that has some
	longest := 0
	for _, result := range v.Results {
		if result.TimeSeries != nil {
			series = append(series, result.TimeSeries.DataPoints)
			longest = max(longest, len(result.TimeSeries.DataPoints))
		}
	}
	plan := cutPlan[[]json.RawMessage]{
		total:   longest,
		entry:   func(i int) ([]json.RawMessage, error) { return metricsRow(series, i) },
		lower:   rowLength,
		doc:     func(kept [][]json.RawMessage, cut *cutNotice) any { return metricsOf(v, kept, cut) },
		omitted: func(kept int) int { return pointsLeft(series, kept) },
		ask:     askFewerPoints,
		partial: false,
		refuse:  askFewerPoints,
	}
	answer, err := fitPlan(f, plan)
	return answer.result, err
}

// metricsRow is the point of each series that is i points from its newest, written; a series with fewer has none.
func metricsRow(series [][]sdkmetric.DataPoint, i int) ([]json.RawMessage, error) {
	row := make([]json.RawMessage, len(series))
	for s, points := range series {
		if i >= len(points) {
			continue
		}
		point, err := encodeEntry(&points[len(points)-1-i])
		if err != nil {
			return nil, err
		}
		row[s] = point
	}
	return row, nil
}

// rowLength is the bytes of the points of a row.
func rowLength(row []json.RawMessage) int {
	total := 0
	for _, point := range row {
		total += len(point)
	}
	return total
}

// pointsLeft is how many points the series leave out when each keeps its newest n.
func pointsLeft(series [][]sdkmetric.DataPoint, n int) int {
	left := 0
	for _, points := range series {
		left += max(len(points)-n, 0)
	}
	return left
}

// metricsOf is the metric read that keeps these rows, the newest first, with each series in its own order.
func metricsOf(v ResourceMetricsResult, kept [][]json.RawMessage, cut *cutNotice) metricsDoc {
	out := metricsDoc{ResourceMetricsResult: v, Results: make([]metricDoc, len(v.Results))}
	out.ResourceMetricsResult.Results = nil
	out.Cut = cut
	next := 0
	for i, result := range v.Results {
		out.Results[i] = metricDoc{TimeSeries: nil, CurrentValue: result.CurrentValue, AggregateValue: result.AggregateValue}
		if result.TimeSeries == nil {
			continue
		}
		points := make([]json.RawMessage, 0, len(kept))
		for k := len(kept) - 1; k >= 0; k-- { // the newest came first
			if kept[k][next] != nil {
				points = append(points, kept[k][next])
			}
		}
		next++
		out.Results[i].TimeSeries = &seriesDoc{MetricID: result.TimeSeries.MetricID, DataPoints: points, Labels: result.TimeSeries.Labels}
	}
	return out
}

// catalogDoc is what the catalog operation answers. Types are the resource types of the catalog, listed by an answer that is cut and
// was not asked for one type: a type is not an entry of the tools, and an agent asks for the tools of each.
type catalogDoc struct {
	Types []string `json:"types,omitempty"`
	// Compact says that the tools are listed without their input schemas, and how to get one in full.
	Compact string `json:"compact,omitempty"`
	// Next is the tool after which the rest of a compact list goes on: pass it as arguments {"after": next}.
	Next  string            `json:"next,omitempty"`
	Tools []json.RawMessage `json:"tools"`
	Cut   *cutNotice        `json:"cut,omitempty"`
}

// compactDescriptor is a tool of the catalog without its description and input schema.
type compactDescriptor struct {
	Name         string `json:"name"`
	Title        string `json:"title"`
	ResourceType string `json:"resource_type,omitempty"`
	Operation    string `json:"operation"`
	Language     string `json:"language,omitempty"`
	Action       string `json:"action,omitempty"`
}

// catalogRequest is what a call of the catalog operation asks for.
type catalogRequest struct {
	// resourceType, when it is set, is the only type that is answered.
	resourceType string
	// action, when it is set, is the only action that is answered, in full.
	action string
	// after, when it is set, is the tool after which a compact list goes on.
	after string
}

// The sentences that the catalog answers for what it does not have. They are fixed.
const (
	unknownAction   = "Unknown action."
	unknownType     = "Unknown resource type."
	unknownPosition = "Unknown position in the list of tools."
	askTypesCut     = "Some resource types are not listed. Ask for one that you know with resource_type, or ask the person to raise the reply size in Omniview."
)

// typesShare is the part of the size that the list of resource types may take, in each of its two copies.
const typesShare = 8

// catalogResult makes the reply of the catalog operation of a plugin's connection.
//
// A call that names a resource type is answered with the tools of that type only. When they do not fit whole, they are listed
// without their input schemas, a page at a time: the answer says where the next page goes on, so that every tool can be reached at
// the least size. A call that names an action is answered with that action in full. A call that names neither gets the tools in
// the order of the catalog, and, when they do not fit, the resource types, which can be cut too and then say so.
func catalogResult(ctx context.Context, pluginID, connection string, want catalogRequest, descriptors []resourceGroupDescriptor) (*mcp.CallToolResult, error) {
	frame := newReplyFrame(ctx, pluginID, kindCatalog, connection)
	frame.declarations = true
	switch {
	case want.action != "":
		list := onlyAction(descriptors, want.resourceType, want.action)
		if len(list) == 0 {
			return errorResult(unknownAction), nil
		}
		return fitCatalog(frame, shapeOf(list, askRaiseSize, fullDescriptor))
	case want.resourceType == "":
		shape := shapeOf(descriptors, askResourceType, fullDescriptor)
		shape.types, shape.typesOmitted = capTypes(catalogTypes(descriptors), frame.size)
		return fitCatalog(frame, shape)
	}
	list := ofType(descriptors, want.resourceType)
	if len(list) == 0 {
		return errorResult(unknownType), nil
	}
	if want.after == "" {
		answer, err := fitPlan(frame, shapeOf(list, askRaiseSize, fullDescriptor).plan())
		if err != nil || answer.whole {
			return answer.result, err
		}
	}
	rest, found := listAfter(list, want.after)
	if !found {
		return errorResult(unknownPosition), nil
	}
	shape := shapeOf(rest, askOneAction, compactOf)
	shape.compact = askOneAction
	return fitCatalog(frame, shape)
}

// shapeOf is the shape of an answer that lists these tools, each written as show says, with no list of types.
func shapeOf(list []resourceGroupDescriptor, ask string, show func(*resourceGroupDescriptor) any) catalogShape {
	return catalogShape{types: nil, typesOmitted: 0, compact: "", ask: ask, list: list, show: show}
}

func fitCatalog(frame replyFrame, shape catalogShape) (*mcp.CallToolResult, error) {
	answer, err := fitPlan(frame, shape.plan())
	return answer.result, err
}

// catalogShape is how a catalog answer is made: the tools it lists, how each is written, and what it says when it is cut.
type catalogShape struct {
	types        []string
	typesOmitted int
	// compact, when it is set, says that the tools are listed without their schemas.
	compact string
	ask     string
	list    []resourceGroupDescriptor
	show    func(*resourceGroupDescriptor) any
}

func fullDescriptor(descriptor *resourceGroupDescriptor) any { return descriptor }

func compactOf(descriptor *resourceGroupDescriptor) any {
	return compactDescriptor{Name: descriptor.Name, Title: descriptor.Title, ResourceType: descriptor.ResourceType, Operation: descriptor.Operation,
		Language: descriptor.Language, Action: descriptor.Action}
}

// descriptorKey names a tool of a catalog among the others of its type.
func descriptorKey(descriptor resourceGroupDescriptor) string {
	return descriptor.Operation + ":" + descriptor.Action + ":" + descriptor.Language
}

// plan is the plan of the tools of the shape. A tool is a declaration: its schema is not data.
func (s catalogShape) plan() cutPlan[json.RawMessage] {
	plan := listPlan(s.list, false, s.ask, func(descriptor *resourceGroupDescriptor) any { return declaration{value: s.show(descriptor)} },
		func(kept []json.RawMessage, cut *cutNotice) any {
			out := catalogDoc{Types: nil, Compact: s.compact, Next: "", Tools: kept, Cut: cut}
			if cut == nil {
				return out
			}
			out.Types = s.types
			if s.typesOmitted > 0 {
				said := *cut
				said.TypesOmitted, said.Ask = s.typesOmitted, askTypesCut
				out.Cut = &said
			}
			if s.compact != "" && len(kept) > 0 {
				out.Next = descriptorKey(s.list[len(kept)-1])
			}
			return out
		})
	plan.refuse = askRaiseSize
	// A call that lists the types answers them when no tool fits beside them, with no tool.
	plan.partial = len(s.types) > 0
	return plan
}

// capTypes is as many of the types as the share of the size holds, and how many it leaves out.
func capTypes(types []string, size int) ([]string, int) {
	room, used := size/typesShare, 0
	for i, name := range types {
		used += len(name) + len(`"",`)
		if used > room {
			return types[:i], len(types) - i
		}
	}
	return types, 0
}

// catalogTypes are the resource types of the tools, defused, once each and in order.
func catalogTypes(descriptors []resourceGroupDescriptor) []string {
	seen := map[string]bool{}
	var types []string
	for _, descriptor := range descriptors {
		if descriptor.ResourceType != "" && !seen[descriptor.ResourceType] {
			seen[descriptor.ResourceType] = true
			types = append(types, agentout.Plain(descriptor.ResourceType))
		}
	}
	sort.Strings(types)
	return types
}

// onlyAction is the tools of descriptors that run the action, of the resource type when there is one.
func onlyAction(descriptors []resourceGroupDescriptor, resourceType, action string) []resourceGroupDescriptor {
	out := make([]resourceGroupDescriptor, 0, 1)
	for _, descriptor := range descriptors {
		if descriptor.Action == action && (resourceType == "" || descriptor.ResourceType == resourceType) {
			out = append(out, descriptor)
		}
	}
	return out
}

// ofType is the tools of descriptors that are of the resource type, in their order.
func ofType(descriptors []resourceGroupDescriptor, resourceType string) []resourceGroupDescriptor {
	out := make([]resourceGroupDescriptor, 0, len(descriptors))
	for _, descriptor := range descriptors {
		if descriptor.ResourceType == resourceType {
			out = append(out, descriptor)
		}
	}
	return out
}

// listAfter is the tools that come after the one that key names, or all of them for no key. It says false for a key that no tool has.
func listAfter(list []resourceGroupDescriptor, key string) ([]resourceGroupDescriptor, bool) {
	if key == "" {
		return list, true
	}
	for i, descriptor := range list {
		if descriptorKey(descriptor) == key {
			return list[i+1:], true
		}
	}
	return nil, false
}

// connectionsDoc is what list_connections answers.
type connectionsDoc struct {
	Connections []json.RawMessage `json:"connections"`
	Cut         *cutNotice        `json:"cut,omitempty"`
}

// shortListing is a connection without its description, labels and enabled tools.
type shortListing struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// connectionsResult makes the reply of list_connections of a plugin. The names, descriptions and labels are what people and
// plugins wrote, so each is defused as [agentout.Plain] says. A reply that does not fit lists every connection by id and name,
// because every tool call needs an id, and gives the others as many connections in full as the size holds; when the ids and
// names alone do not fit it is the notice of [agentout.TooLarge].
func connectionsResult(ctx context.Context, pluginID string, listings []connectionListing) (*mcp.CallToolResult, error) {
	short := make([]json.RawMessage, len(listings))
	for i := range listings {
		listing := &listings[i]
		listing.Name = agentout.Plain(listing.Name)
		listing.Description = agentout.Plain(listing.Description)
		if listing.Labels != nil {
			// The labels are the source's map, which the host keeps: a defused copy is what the reply holds.
			labels := make(map[string]any, len(listing.Labels))
			for key, value := range listing.Labels {
				if text, ok := value.(string); ok {
					value = agentout.Plain(text)
				}
				labels[key] = value
			}
			listing.Labels = labels
		}
		var err error
		if short[i], err = encodeEntry(shortListing{ID: listing.ID, Name: listing.Name}); err != nil {
			return nil, err
		}
	}
	plan := listPlan(listings, false, askConnectionSize, nil, func(kept []json.RawMessage, cut *cutNotice) any {
		return connectionsDoc{Connections: append(kept[:len(kept):len(kept)], short[len(kept):]...), Cut: cut}
	})
	plan.partial, plan.refuse = true, askRaiseSize
	answer, err := fitPlan(newReplyFrame(ctx, pluginID, kindConnections, ""), plan)
	return answer.result, err
}

// pluginToolResult makes the reply of a tool of a plugin. Each block of text is redacted and quoted as data. The blocks and
// the structured content together, as written, are the size of the reply; a plugin's text is never shortened into another fact,
// so a reply over the size is refused. A reply that is an error is the host's sentence for its code, and the plugin's text in
// the envelope after it.
func pluginToolResult(ctx context.Context, tool ToolInfo, connection string, result *sdktools.Result) (*mcp.CallToolResult, error) {
	frame := newReplyFrame(ctx, tool.PluginID, kindTool, connection)
	if result.IsError {
		return pluginErrorResult(frame, result), nil
	}
	var structured json.RawMessage
	if len(result.StructuredContent) > 0 {
		structured = redactJSON(result.StructuredContent)
	}
	blocks := make([]mcp.Content, 0, max(len(result.Content), 1))
	for _, content := range result.Content {
		blocks = append(blocks, &mcp.TextContent{Text: agentout.Quote(frame.source, redactText(content.Text)), Meta: nil, Annotations: nil})
	}
	if len(blocks) == 0 {
		blocks = append(blocks, &mcp.TextContent{Text: agentout.Quote(frame.source, string(structured)), Meta: nil, Annotations: nil})
	}
	out := frame.result("", structured)
	out.Content = blocks
	size, err := encodedSize(out)
	if err != nil {
		return nil, err
	}
	if size > frame.size {
		refusal := frame.tooLarge("")
		// A client that checks the output schema of a tool throws on a success that has no structured content: the refusal is an error.
		refusal.IsError = len(tool.OutputSchema) > 0
		return refusal, nil
	}
	return out, nil
}

// askHostTooLarge is the sentence of a host tool's reply that the relay refuses because it is larger than the size, and that the answer's cut could not make smaller:
// the one that the graph tools gave for an answer that does not fit even cut.
const askHostTooLarge = "RESOURCE_LIMIT: The answer is larger than a reply can hold. Ask for less."

// hostFrame is the frame of a reply of a tool of a host family: the host is its source, and the kind is the area and the verb of the tool's id, which name no plugin and
// no connection.
func hostFrame(ctx context.Context, tool ToolInfo) replyFrame {
	kind := tool.MCPName
	if id, err := ident.ParseHostActionID(tool.Name); err == nil {
		kind = id.Area + "." + id.Verb
	}
	return newReplyFrame(ctx, ident.HostPlugin, kind, "")
}

// hostFrameBytes is the bytes that the result of a host tool holds around the body of its answer: the whole result of the empty body, with the member of the structured
// content that the body is written in. The family reads it, with the size, from its context (see [agentout.BodyBytesFrom]) and cuts its answer to what is left, measured
// with [agentout.BodyCost]: the two are the bytes of the result, and a test holds them to it.
func hostFrameBytes(ctx context.Context, tool ToolInfo) int {
	const placeholder = "0" // the shortest value of the member
	frame := hostFrame(ctx, tool)
	size, err := encodedSize(frame.result(agentout.Quote(frame.source, ""), json.RawMessage(placeholder)))
	if err != nil {
		return 0 // the result holds a string and a RawMessage of a digit: it always encodes
	}
	return size - len(placeholder)
}

// hostToolResult makes the reply of a tool of a host family. A family writes its answer as the JSON of a value, with the same JSON as structured content, or as text. The
// relay frames it, once: the body is redacted (the credentials that the family did not remove are removed, and what it removed stays removed), and is written as the text
// block, in the envelope with the host as its source, and as the structured content. The two copies and the provenance are the size of the reply; an answer that is larger
// than the size is the refusal of [replyFrame.tooLarge], with no structured content, because the family cut it by whole entries as far as it could and a reply is never
// shortened into another fact. An error is the family's sentence: not quoted, and cut to the size.
func hostToolResult(ctx context.Context, tool ToolInfo, result *sdktools.Result) (*mcp.CallToolResult, error) {
	frame := hostFrame(ctx, tool)
	if result.IsError {
		return hostErrorResult(frame, result), nil
	}
	var structured json.RawMessage
	var text string
	if len(result.StructuredContent) > 0 {
		structured = redactDocument(result.StructuredContent, false)
		text = string(structured)
	} else {
		said := make([]string, 0, len(result.Content))
		for _, content := range result.Content {
			said = append(said, redactText(content.Text))
		}
		text = strings.Join(said, "\n")
	}
	out := frame.result(agentout.Quote(frame.source, text), structured)
	size, err := encodedSize(out)
	if err != nil {
		return nil, err
	}
	if size > frame.size {
		refusal := frame.tooLarge(askHostTooLarge)
		// A client that checks the output schema of a tool throws on a success that has no structured content: the refusal is an error.
		refusal.IsError = len(tool.OutputSchema) > 0
		return refusal, nil
	}
	return out, nil
}

// hostErrorResult is the reply to a host tool that failed: the sentence that the family wrote, with its credentials removed, at most the size.
func hostErrorResult(f replyFrame, result *sdktools.Result) *mcp.CallToolResult {
	said := make([]string, 0, len(result.Content))
	blocks := make([]mcp.Content, 0, len(result.Content))
	for _, content := range result.Content {
		sentence := redactText(content.Text)
		said = append(said, sentence)
		blocks = append(blocks, &mcp.TextContent{Text: sentence, Meta: nil, Annotations: nil})
	}
	out := new(mcp.CallToolResult)
	out.IsError, out.Content = true, blocks
	if size, err := encodedSize(out); err != nil || size > f.size {
		return errorFitting(strings.Join(said, "\n"), f.size)
	}
	return out
}

// errorCut ends a text that was cut to fit.
const errorCut = " [cut]"

// pluginErrorResult is the reply to a tool of a plugin that failed. The host says what failed, in its own sentence for the code
// that the result has. What the plugin said follows, in the envelope, redacted and cut with one marker to what the size holds.
func pluginErrorResult(f replyFrame, result *sdktools.Result) *mcp.CallToolResult {
	var said []string
	for _, content := range result.Content {
		if content.Text != "" {
			said = append(said, redactText(content.Text))
		}
	}
	sentence := delegatedToolFailure(result.ErrorCode)
	text := strings.Join(said, "\n")
	build := func(shown string) *mcp.CallToolResult {
		out := errorResult(sentence)
		if text != "" {
			out.Content = append(out.Content, &mcp.TextContent{Text: agentout.Quote(f.source, shown), Meta: nil, Annotations: nil})
		}
		out.Meta = mcp.Meta{provenanceKey: provenance{Plugin: f.source.Plugin, Kind: f.source.Kind, Connection: f.source.Connection}}
		return out
	}
	return fitText(f.size, text, build)
}

// fitText is build of text, cut with one marker when its result is longer than size bytes. The text is cut by what the result is
// over, which is at least what the cut takes out of it, so the loop ends.
func fitText(size int, text string, build func(string) *mcp.CallToolResult) *mcp.CallToolResult {
	result := build(text)
	room := len(text)
	for {
		encoded, err := encodedSize(result)
		if err != nil || encoded <= size {
			return result
		}
		if room == 0 {
			result.Meta = nil // the provenance goes last
			return result
		}
		over := encoded - size
		if room == len(text) {
			over += len(errorCut) // the first cut adds the marker
		}
		room = max(room-over, 0)
		result = build(cut(text, room) + errorCut)
	}
}

// errorFitting is an error reply of message, cut to what a result of size bytes holds.
func errorFitting(message string, size int) *mcp.CallToolResult {
	return fitText(size, message, errorResult)
}

// replySize is the size of a reply in the policy as it is now. It is for a refusal that is made before the call has the
// policy that admitted it.
func (r *Relay) replySize() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return agentout.ResponseBytesFrom(agentout.WithResponseBytes(context.Background(), r.cfg.Response.Bytes))
}

// refusalResult is the error reply of a refusal that is made before the call is bound: a sentence of the host, cut to the size
// of a reply.
func (r *Relay) refusalResult(message string) *mcp.CallToolResult {
	return errorFitting(message, r.replySize())
}

// echoBytes is the most bytes of a string of a caller, a plugin or a person that a refusal says.
const echoBytes = 256

// echoed is value, as a refusal says it: redacted, cut to [echoBytes], and in the envelope, so that it is read as data and not as
// a word of the host. A value that is cut ends in " [cut]".
func echoed(plugin, value string) string {
	value = agentout.Redact(value)
	if len(value) > echoBytes {
		value = cut(value, echoBytes-len(errorCut)) + errorCut
	}
	return agentout.Quote(agentout.Source{Plugin: plugin, Kind: kindEcho, Connection: ""}, value)
}

// echoedName is value, as the error of a protocol request says it: cut to [echoBytes] with its marker inside them, in the quotes of Go.
func echoedName(value string) string {
	if len(value) > echoBytes {
		value = cut(value, echoBytes-len(errorCut)) + errorCut
	}
	return strconv.Quote(value)
}

// wireBytes is the most bytes of the message of an error of the protocol, and the most of each string of its data.
const (
	wireMessageBytes = 512
	wireDataBytes    = echoBytes
	// wireDataString is the most bytes of one string of the data of an error, which leaves room for the rest of the data.
	wireDataString = 128
)

// boundErrors holds every error response that the SDK writes to a small size, whoever made the error. The SDK decodes the
// parameters of a request before any middleware runs, and writes the whole parameters into the error when they do not decode;
// it writes the name that a caller gave into the error of an unknown tool, prompt or resource. So the bound is at the
// transport: the responses of the streamable handler are server-sent events, and an event that holds an error is rewritten with a
// message of at most [wireMessageBytes] and data of at most [wireDataBytes], the cut marker inside them. The code is kept.
func boundErrors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		bounded := &boundedWriter{ResponseWriter: w, mode: modeUnknown, status: 0, held: bytes.Buffer{}, pending: nil}
		defer bounded.finish()
		next.ServeHTTP(bounded, req)
	})
}

// writerMode is what a boundedWriter does with a response, which it settles from the content type when the response starts.
type writerMode int

const (
	modeUnknown writerMode = iota
	// modeStream is a stream of events: each whole event goes on at once, with the error in it bounded.
	modeStream
	// modeHeld is a body of JSON or of plain text, as the SDK writes an error that is not an event: it is held until the handler is done and
	// written bounded.
	modeHeld
	// modePassed is any other response.
	modePassed
)

// boundedWriter is a response writer that bounds the error in a response: in an event of a stream, in a body of JSON and in a body of plain text.
type boundedWriter struct {
	http.ResponseWriter
	mode   writerMode
	status int
	// held is the body of a response that is written when the handler is done.
	held bytes.Buffer
	// pending is the start of an event that is not complete.
	pending []byte
}

func (b *boundedWriter) decide() {
	if b.mode != modeUnknown {
		return
	}
	switch kind := b.Header().Get("Content-Type"); {
	case strings.HasPrefix(kind, "text/event-stream"):
		b.mode = modeStream
	case strings.HasPrefix(kind, "application/json"), strings.HasPrefix(kind, "text/plain"):
		b.mode = modeHeld
	default:
		b.mode = modePassed
	}
}

// WriteHeader passes the status on, or keeps it for a body that is held.
func (b *boundedWriter) WriteHeader(status int) {
	b.decide()
	if b.mode == modeHeld {
		b.status = status
		return
	}
	b.ResponseWriter.WriteHeader(status)
}

// Write passes whole events to the response, each bounded, and keeps the start of one that is not whole; it holds a body of JSON or of text.
func (b *boundedWriter) Write(p []byte) (int, error) {
	b.decide()
	switch b.mode {
	case modeHeld:
		if b.status == 0 {
			b.status = http.StatusOK
		}
		return b.held.Write(p)
	case modeStream:
		return b.writeEvents(p)
	case modeUnknown, modePassed:
	}
	return b.ResponseWriter.Write(p)
}

// eventEnd ends an event of a stream.
const eventEnd = "\n\n"

// writeEvents writes the whole events of p, and keeps what follows the last of them. An event that arrives whole is written as it is,
// from p, with nothing copied; only the start of one that is not whole is kept. It answers the bytes of p that were written.
func (b *boundedWriter) writeEvents(p []byte) (int, error) {
	prefix := len(b.pending)
	data := p
	if prefix > 0 {
		b.pending = append(b.pending, p...)
		data = b.pending
	}
	done := 0
	for {
		end := bytes.Index(data[done:], []byte(eventEnd))
		if end < 0 {
			break
		}
		stop := done + end + len(eventEnd)
		event := data[done:stop]
		bounded := boundEvent(event)
		written, err := b.ResponseWriter.Write(bounded)
		if err != nil {
			b.pending = b.pending[:0]
			if len(bounded) != len(event) {
				written = 0 // an event that was rewritten has no bytes that are bytes of the request
			}
			return max(done+min(written, len(event))-prefix, 0), err
		}
		done = stop
	}
	b.pending = append(b.pending[:0], data[done:]...)
	return len(p), nil
}

// finish writes the body that was held, bounded: an error of JSON-RPC is bounded as an event's is, and text is cut to the size of a message.
func (b *boundedWriter) finish() {
	if b.mode != modeHeld {
		return
	}
	body := b.held.Bytes()
	if strings.HasPrefix(b.Header().Get("Content-Type"), "text/plain") {
		body = boundText(body)
	} else if bytes.Contains(body, []byte(`"error":{`)) {
		body = boundResponse(body)
	}
	b.Header().Del("Content-Length") // it is the length of the body that the handler wrote
	b.ResponseWriter.WriteHeader(b.status)
	_, _ = b.ResponseWriter.Write(body)
}

// boundText is a text of an error, cut to the size of a message with the marker inside; the line break that ends it stays.
func boundText(body []byte) []byte {
	text, ended := strings.CutSuffix(string(body), "\n")
	text = boundedMessage(text)
	if len(text) > wireMessageBytes {
		text = cut(text, wireMessageBytes-len(errorCut)) + errorCut
	}
	if ended {
		text += "\n"
	}
	return []byte(text)
}

// Flush passes the flush of the stream on.
func (b *boundedWriter) Flush() {
	if flusher, ok := b.ResponseWriter.(http.Flusher); ok && b.mode != modeHeld {
		flusher.Flush()
	}
}

// Unwrap is the response writer that this one wraps.
func (b *boundedWriter) Unwrap() http.ResponseWriter { return b.ResponseWriter }

// boundEvent is an event whose data is a response with an error, with that error bounded. Any other event is the same bytes.
func boundEvent(event []byte) []byte {
	if !bytes.Contains(event, []byte(`"error":{`)) {
		return event
	}
	lines := bytes.Split(event, []byte("\n"))
	for i, line := range lines {
		if data, ok := bytes.CutPrefix(line, []byte("data: ")); ok {
			lines[i] = append([]byte("data: "), boundResponse(data)...)
		}
	}
	return bytes.Join(lines, []byte("\n"))
}

// boundResponse is a JSON-RPC response with its error bounded; a response that has none is the same bytes.
func boundResponse(data []byte) []byte {
	var message map[string]json.RawMessage
	if json.Unmarshal(data, &message) != nil {
		return data
	}
	raw, ok := message["error"]
	if !ok {
		return data
	}
	var wire jsonrpc.Error
	if json.Unmarshal(raw, &wire) != nil {
		return data
	}
	bounded := boundedWireError(wire)
	if bounded.Message == wire.Message && string(bounded.Data) == string(wire.Data) {
		return data
	}
	var err error
	if message["error"], err = json.Marshal(bounded); err != nil {
		return data
	}
	rewritten, err := json.Marshal(message)
	if err != nil {
		return data
	}
	return rewritten
}

// boundedMessage is message with each string in quotes cut to [echoBytes], the marker inside them: the SDK writes the name that a caller gave
// into the message of an error with %q, and that name has no more room than the relay gives a name that it says itself.
func boundedMessage(message string) string {
	if len(message) <= echoBytes {
		return message
	}
	var out strings.Builder
	for i := 0; i < len(message); {
		open := strings.IndexByte(message[i:], '"')
		if open < 0 {
			out.WriteString(message[i:])
			break
		}
		start := i + open + 1
		end := quoteEnd(message, start)
		out.WriteString(message[i:start])
		inner := message[start:end]
		if len(inner) > echoBytes {
			inner = cut(inner, echoBytes-len(errorCut)) + errorCut
		}
		out.WriteString(inner)
		if end == len(message) {
			break
		}
		out.WriteByte('"')
		i = end + 1
	}
	return out.String()
}

// quoteEnd is the index of the quote that ends the string in quotes that starts at start, or the end of message.
func quoteEnd(message string, start int) int {
	for i := start; i < len(message); i++ {
		switch message[i] {
		case '\\':
			i++
		case '"':
			return i
		}
	}
	return len(message)
}

// boundedWireError is err with a message of at most [wireMessageBytes] and data of at most [wireDataBytes], the marker that says a
// string was cut inside them, and the same code. The data of an error is an object of strings (the URI of a resource that was
// not found); data that does not fit is dropped.
func boundedWireError(err jsonrpc.Error) jsonrpc.Error {
	bounded := jsonrpc.Error{Code: err.Code, Message: boundedMessage(err.Message), Data: err.Data}
	if len(bounded.Message) > wireMessageBytes {
		bounded.Message = cut(bounded.Message, wireMessageBytes-len(errorCut)) + errorCut
	}
	if len(bounded.Data) <= wireDataBytes {
		return bounded
	}
	bounded.Data = nil
	var data map[string]any
	if json.Unmarshal(err.Data, &data) != nil {
		return bounded
	}
	for key, value := range data {
		if text, ok := value.(string); ok && len(text) > wireDataString {
			data[key] = cut(text, wireDataString-len(errorCut)) + errorCut
		}
	}
	if encoded, marshalErr := json.Marshal(data); marshalErr == nil && len(encoded) <= wireDataBytes {
		bounded.Data = encoded
	}
	return bounded
}

// redactJSON removes the credentials from the data in doc: see [redactDocument].
func redactJSON(doc []byte) []byte { return redactDocument(doc, false) }

// redactedText is what replaces a string that is under a key that names a credential.
const redactedText = "[REDACTED]"

// redactDocument removes the credentials from the strings of the JSON in doc, and answers doc itself when there are none. Under a
// member whose key names a credential, every string, in arrays and objects too, is replaced by "[REDACTED]", and the numbers,
// the booleans, the nulls and the structure stay: the shape of the value is a fact that an agent needs, and its strings are the
// secret. A string that is the value of a member called "kind" stays, so that a tagged value keeps its kind. A string anywhere
// else is redacted as the host redacts a log. A document of declarations (schemas) has no credential keys: a property that is
// called password declares one, and is not one; its strings are redacted as a log's.
func redactDocument(doc []byte, declarations bool) []byte {
	edit := redaction{doc: doc, out: nil, copied: 0}
	spanEnd := 0                 // the strings before this index are under a key that names a credential
	lastKey, lastValue := "", -1 // the last key that was read, and where its value starts
	for i := 0; i < len(doc); {
		if doc[i] != '"' {
			i++
			continue
		}
		end, text := readString(doc, i)
		if start, isKey := valueStart(doc, end); isKey {
			lastKey, lastValue = text, start
			if !declarations && i >= spanEnd && agentout.SecretKey(text) && start < len(doc) {
				spanEnd = valueEnd(doc, start)
			}
			i = end
			continue
		}
		after := agentout.Redact(text)
		isTag := lastKey == "kind" && i == lastValue && isValueTag(text)
		if i < spanEnd && !isTag {
			after = redactedText
		}
		if after != text {
			edit.replace(i, end, appendString(nil, after))
		}
		i = end
	}
	return edit.bytes()
}

// isValueTag says whether text is the tag of a value of the resource model: its kind. The kind of a value is a fixed word, so that a string
// under a key called kind that is anything else is data.
func isValueTag(text string) bool {
	switch text {
	case jsonNull, "bool", "string", "int64", "uint64", "double", "timestamp", "list", "map":
		return true
	}
	return false
}

// valueStart is where the value of the member whose key ends at end starts, and whether the string that ends there is a key at all.
func valueStart(doc []byte, end int) (int, bool) {
	colon := skipSpace(doc, end)
	if colon >= len(doc) || doc[colon] != ':' {
		return 0, false
	}
	return skipSpace(doc, colon+1), true
}

// redactText redacts the text of a block of a plugin's tool: as JSON, with its indentation kept, when it is a document (the SDK writes
// the value of a tool as indented JSON beside its structured content), and as a log otherwise.
func redactText(text string) string {
	if trimmed := strings.TrimSpace(text); trimmed != "" && (trimmed[0] == '{' || trimmed[0] == '[') && json.Valid([]byte(trimmed)) {
		return string(redactJSON([]byte(text)))
	}
	return agentout.Redact(text)
}

// redaction is a document that is changed in a few places.
type redaction struct {
	doc    []byte
	out    []byte // set at the first change
	copied int    // doc[:copied] is in out
}

// replace puts with where doc[from:to] was.
func (r *redaction) replace(from, to int, with []byte) {
	if r.out == nil {
		r.out = make([]byte, 0, len(r.doc)+len(with))
	}
	r.out = append(r.out, r.doc[r.copied:from]...)
	r.out = append(r.out, with...)
	r.copied = to
}

func (r *redaction) bytes() []byte {
	if r.out == nil {
		return r.doc
	}
	return append(r.out, r.doc[r.copied:]...)
}

// skipSpace is the index of the first byte at or after i that is not white space.
func skipSpace(doc []byte, i int) int {
	for i < len(doc) && (doc[i] == ' ' || doc[i] == '\n' || doc[i] == '\t' || doc[i] == '\r') {
		i++
	}
	return i
}

// valueEnd is the index after the value of JSON that starts at doc[start].
func valueEnd(doc []byte, start int) int {
	switch doc[start] {
	case '"':
		return stringEnd(doc, start)
	case '{', '[':
		depth := 0
		for i := start; i < len(doc); i++ {
			switch doc[i] {
			case '"':
				i = stringEnd(doc, i) - 1
			case '{', '[':
				depth++
			case '}', ']':
				if depth--; depth == 0 {
					return i + 1
				}
			}
		}
		return len(doc)
	}
	i := start
	for i < len(doc) && !strings.ContainsRune(",}] \n\t\r", rune(doc[i])) {
		i++
	}
	return i
}

// readString reads the string that starts at doc[start], which is a quote: where it ends, and its text.
func readString(doc []byte, start int) (int, string) {
	end := stringEnd(doc, start)
	rawEnd := end
	if end-1 > start && doc[end-1] == '"' {
		rawEnd = end - 1
	}
	return end, unquote(doc[start:end], doc[start+1:rawEnd])
}

// stringEnd is the index after the string that starts at doc[start], which is a quote. A string that is not closed ends at the
// end of doc.
func stringEnd(doc []byte, start int) int {
	for i := start + 1; i < len(doc); i++ {
		switch doc[i] {
		case '\\':
			i++
		case '"':
			return i + 1
		}
	}
	return len(doc)
}

// unquote is the text of the JSON string quoted, whose characters between the quotes are raw.
func unquote(quoted, raw []byte) string {
	if bytes.IndexByte(raw, '\\') < 0 {
		return string(raw)
	}
	var text string
	if json.Unmarshal(quoted, &text) != nil {
		return string(raw)
	}
	return text
}

// appendString appends text as a JSON string, without the escapes of HTML.
func appendString(dst []byte, text string) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(text) != nil {
		return append(dst, `""`...)
	}
	return append(dst, bytes.TrimSuffix(buf.Bytes(), []byte("\n"))...)
}
