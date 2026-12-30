package graphtools

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/internal/devdiag"
)

// The shapes of what an agent reads. Each is copied from the hub's, field by field, so that nothing the hub gains reaches an agent until it is named here.

// scopeEntry is one identity dimension of a resource, as a reference holds it.
type scopeEntry struct {
	Dimension string `json:"dimension"`
	Value     string `json:"value"`
}

// address is what identifies a resource, as the resource tools take it.
type address struct {
	Provider  string       `json:"provider"`
	Authority string       `json:"authority"`
	Type      string       `json:"type"`
	Scope     []scopeEntry `json:"scope"`
	ID        string       `json:"id"`
}

// reference is the reference of a resource, exactly as the resource tools of the relay take it: an agent passes it straight to a get or an action.
type reference struct {
	Address     address `json:"address"`
	Incarnation string  `json:"incarnation,omitempty"`
}

// resource is a resource of an answer: where it is, what it is and the reference to act on it.
type resource struct {
	Plugin       string    `json:"plugin"`
	ConnectionID string    `json:"connection_id"`
	Type         string    `json:"type"`
	Name         string    `json:"name"`
	Reference    reference `json:"reference"`
}

// node is a resource of a graph: how far it is from the one that was asked about, and whether it exists now.
type node struct {
	resource
	// Depth is the distance from the first node: negative for what the walk reached against the way relationships read, positive for the way they read.
	Depth int `json:"depth"`
	// State says whether the resource exists now: live, historical (its name holds another object now) or removed.
	State string `json:"state"`
	// Unresolved says that nothing is recorded of the resource at the instant, and that it is here because a relationship names it.
	Unresolved bool `json:"unresolved,omitempty"`
	// Attributes are the recorded facts that the call named, as a JSON object, and are not there when it named none or the resource holds none.
	Attributes json.RawMessage `json:"attributes,omitempty"`
}

// edge is a relationship between two nodes of a graph, which it names by their position in the list of nodes. It reads from the first to the second in the sense of its relationship.
type edge struct {
	From         int    `json:"from"`
	To           int    `json:"to"`
	Relationship string `json:"relationship"`
	Label        string `json:"label,omitempty"`
	Sense        string `json:"sense"`
	Origin       string `json:"origin"`
}

// unobserved is the resources of one type in one scope of one connection that nothing observes.
type unobserved struct {
	ConnectionID string `json:"connection_id"`
	Type         string `json:"type"`
	Scope        string `json:"scope,omitempty"`
}

// skipped is a connection that a read did not read, and why.
type skipped struct {
	Plugin       string `json:"plugin"`
	ConnectionID string `json:"connection_id"`
	Reason       string `json:"reason"`
}

// unread is a type that can hold a relationship into the resource and is not read, and why.
type unread struct {
	ConnectionID string `json:"connection_id"`
	Type         string `json:"type"`
	Reason       string `json:"reason"`
}

// coverage tells how far to trust an answer: an answer that lacks what an agent expects can be empty because nothing was there, or because nobody was looking.
type coverage struct {
	Partial            bool         `json:"partial"`
	Note               string       `json:"note,omitempty"`
	Unobserved         []unobserved `json:"unobserved,omitempty"`
	UnobservedTotal    int          `json:"unobserved_total,omitempty"`
	HistoryStart       string       `json:"history_start,omitempty"`
	BeforeHistoryStart bool         `json:"before_history_start,omitempty"`
	Skipped            []skipped    `json:"skipped,omitempty"`
	Unread             []unread     `json:"unread,omitempty"`
}

// truncation says whether a bound of the read cut the answer, and which.
type truncation struct {
	Truncated bool     `json:"truncated"`
	Causes    []string `json:"causes"`
}

// page is what every answer that says how far to trust it carries.
type page struct {
	Coverage   coverage   `json:"coverage"`
	Truncation truncation `json:"truncation"`
	Settled    string     `json:"settled,omitempty"`
	Cursor     string     `json:"cursor,omitempty"`
}

const withheldNote = "Some entries were withheld."

func (p *page) withholdChain() {
	p.Coverage.Partial, p.Coverage.Note = true, withheldNote
	p.Truncation.Truncated = true
	p.Truncation.Causes = append(p.Truncation.Causes, "withheld")
}

// The lists of an answer that can be cut, by the name an answer gives them when it says what it left out.
const (
	listNodes         = "nodes"
	listEdges         = "edges"
	listVersions      = "versions"
	listMatches       = "matches"
	listTypes         = "types"
	listRelationships = "relationships"
	listLabelKeys     = "label_keys"
	listPopulations   = "populations"
	listRuns          = "runs"
	listGroups        = "by_relationship"
	listValues        = "by_attribute"
	listCounts        = "counts"
	listLinked        = "linked"
)

// The names of the arguments that more than one tool takes.
const (
	argTarget        = "target"
	argFrom          = "from"
	argLimit         = "limit"
	argCursor        = "cursor"
	argConnections   = "connections"
	argRelationships = "relationships"
	argValue         = "value"
	argAttributes    = "attributes"
)

// omitted says what an answer left out of its lists to fit the reply, by the name of the list: how many entries it left out of each. For an answer that has a cursor to withhold it also has a note,
// which says what to do. An answer that left nothing out has none.
type omitted map[string]any

// omission counts what is left out of each list, and names no list that lost nothing.
func omission(note string, counts map[string]int) omitted {
	left := make(omitted, len(counts)+1)
	for list, count := range counts {
		if count > 0 {
			left[list] = count
		}
	}
	if note != "" {
		left["note"] = note
	}
	return left
}

// mapper makes what the hub answers safe for an agent to read. It is one for a call: it remembers which strings it has already checked, which are most of them, since a plugin, a connection, a
// type and the dimensions of a scope repeat in every resource of an answer.
type mapper struct {
	plain    map[string]bool
	withheld bool
}

func newMapper() *mapper { return &mapper{plain: make(map[string]bool), withheld: false} }

func percentEscape(tail string) bool {
	const hex = "0123456789abcdefABCDEF"
	const digits = 2
	return len(tail) >= digits && strings.IndexByte(hex, tail[0]) >= 0 && strings.IndexByte(hex, tail[1]) >= 0
}

func hasEscape(s string) bool {
	if strings.Contains(s, "+") {
		return true
	}
	for {
		_, tail, found := strings.Cut(s, "%")
		if !found || percentEscape(tail) {
			return found
		}
		s = tail
	}
}

// QueryUnescape rejects a whole string on one bare percent. Quote only
// those literal percents so real escapes in the same text are still checked.
func quoteLiteralPercents(s string) string {
	var quoted strings.Builder
	start := 0
	for i := range len(s) {
		if s[i] != '%' || percentEscape(s[i+1:]) {
			continue
		}
		if start == 0 {
			quoted.Grow(len(s) + len("%25"))
		}
		quoted.WriteString(s[start:i])
		quoted.WriteString("%25")
		start = i + 1
	}
	if start == 0 {
		return s
	}
	quoted.WriteString(s[start:])
	return quoted.String()
}

// Format characters can split a sensitive key even when they do not affect its visible spelling.
func visibleKey(s string) string {
	return strings.Map(func(r rune) rune {
		if r > unicode.MaxASCII && unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
}

// Check both the original and what removing invisible characters reassembles.
// A fact key protects its whole value, whatever shape the value has.
func redactSpelling(s string, factKey bool) (string, bool) {
	reserved := func(text string) bool {
		return graphquery.ReservedHandle(text) || factKey && devdiag.SensitiveKey(text)
	}
	spelling := s
	if factKey {
		spelling = visibleKey(s)
	}
	plain := agentout.Plain(spelling)
	// What follows a line break can be the rest of a credential, so a text of several lines that holds one is not said.
	broken := strings.ContainsAny(s, "\n\v\f\r\u0085\u2028\u2029") && agentout.Redact(s) != s
	if broken || reserved(plain) || plain != s && reserved(s) {
		return devdiag.Placeholder, false
	}
	// Redacted as it was given, which finds a credential that a control parts from its word, then as it is shown.
	text := agentout.Redact(agentout.Plain(agentout.Redact(spelling)))
	return text, text == plain
}

// Decode only for inspection: harmless escaped text stays escaped, but an
// unsafe spelling or unfinished decoding hides the field.
func filteredText(s string, factKey bool) (string, bool) {
	if s == "" {
		return "", true
	}
	shown, safe := redactSpelling(s, factKey)
	if !hasEscape(shown) {
		return shown, safe
	}
	const maxDecodes = 3
	spelling := shown
	for depth := 0; safe && depth < maxDecodes; depth++ {
		decoded, err := url.QueryUnescape(quoteLiteralPercents(spelling))
		if err != nil {
			break
		}
		spelling, safe = redactSpelling(decoded, factKey)
		if safe && !hasEscape(spelling) {
			return shown, true
		}
	}
	return devdiag.Placeholder, false
}

func (m *mapper) text(s string) string {
	shown, safe := filteredText(s, false)
	if !safe {
		m.withheld = true
	}
	return shown
}

// reads says whether a string is one that is shown as it is: nothing in it would be removed or defused. What names a resource is shown so or not at all, since an altered one names another.
func (m *mapper) reads(s string) bool {
	if s == "" {
		return true
	}
	if known, checked := m.plain[s]; checked {
		return known
	}
	known := m.text(s) == s
	m.plain[s] = known
	if !known {
		m.withheld = true
	}
	return known
}

// Scope keys are URL query strings. Check the identity, not just the escaped
// spelling: a space in a bearer token, for example, is written as "+".
func (m *mapper) readsScope(scope string) bool {
	if scope == "" {
		return true
	}
	values, err := url.ParseQuery(scope)
	if err != nil {
		m.withheld = true
		return false
	}
	for dimension, entries := range values {
		if !m.reads(dimension) {
			return false
		}
		for _, value := range entries {
			if !m.reads(value) || !m.reads(dimension+"="+value) {
				return false
			}
		}
	}
	return m.reads(scope)
}

// A changed reference would name another resource. Check the complete identity
// before building an answer or deciding that a follow has something to say.
func (m *mapper) readable(r graphquery.Resource) bool {
	if r.Reference == nil || !m.reads(r.PluginID) || !m.reads(r.Route.Connection) {
		return false
	}
	a := r.Reference.Address
	if !m.reads(a.Provider) || !m.reads(a.Authority) || !m.reads(a.Type) || !m.reads(a.ID) {
		return false
	}
	for _, entry := range a.Scope {
		if !m.reads(entry.Dimension) || !m.reads(entry.Value) {
			return false
		}
	}
	return r.Reference.Incarnation == nil || m.reads(*r.Reference.Incarnation)
}

func (m *mapper) resource(r graphquery.Resource) (resource, bool) {
	if !m.readable(r) {
		m.withheld = true
		var none resource
		return none, false
	}
	a := r.Reference.Address
	scope := make([]scopeEntry, len(a.Scope))
	for i, entry := range a.Scope {
		scope[i] = scopeEntry{Dimension: entry.Dimension, Value: entry.Value}
	}
	incarnation := ""
	if r.Reference.Incarnation != nil {
		incarnation = *r.Reference.Incarnation
	}
	return resource{
		Plugin: r.PluginID, ConnectionID: r.Route.Connection, Type: a.Type, Name: a.ID,
		Reference: reference{Address: address{Provider: a.Provider, Authority: a.Authority, Type: a.Type, Scope: scope, ID: a.ID}, Incarnation: incarnation},
	}, true
}

// graph names the nodes of an answer and the edges between them. A node that is not shown is left out with the edges that reach it, and the positions of the others are made again. It says false
// when the first node, the one that was asked about, is not shown.
func (m *mapper) graph(nodes []graphquery.Node, edges []graphquery.Edge) ([]node, []edge, bool) {
	position := make([]int, len(nodes))
	shown := make([]node, 0, len(nodes))
	for i := range nodes {
		named, ok := m.resource(nodes[i].Resource)
		if !ok {
			position[i] = -1
			continue
		}
		position[i] = len(shown)
		shown = append(shown, node{resource: named, Depth: nodes[i].Depth, State: string(nodes[i].State), Unresolved: nodes[i].Unresolved, Attributes: m.facts(nodes[i].Attributes)})
	}
	if len(nodes) > 0 && position[0] < 0 {
		return nil, nil, false
	}
	links := make([]edge, 0, len(edges))
	for i := range edges {
		from, to := position[edges[i].Source], position[edges[i].Target]
		if from < 0 || to < 0 {
			continue
		}
		links = append(links, edge{
			From: from, To: to, Relationship: m.text(edges[i].Type), Label: m.text(edges[i].Label), Sense: string(edges[i].Sense), Origin: string(edges[i].Origin),
		})
	}
	return shown, links, true
}

// page says how far to trust an answer, and what bound cut it.
func (m *mapper) page(p graphquery.Page) page {
	c := p.Coverage
	covered := coverage{
		Partial: c.Partial, Note: "", Unobserved: nil, UnobservedTotal: c.UnobservedTotal, HistoryStart: rfc3339(c.HistoryStart),
		BeforeHistoryStart: c.BeforeHistoryStart, Skipped: m.skipped(c.Skipped), Unread: nil,
	}
	for _, left := range c.Unobserved {
		if !m.readsScope(left.Scope) {
			covered.UnobservedTotal = 0
			continue
		}
		covered.Unobserved = append(covered.Unobserved, unobserved{ConnectionID: m.text(left.Connection), Type: m.text(left.Type), Scope: left.Scope})
	}
	for _, u := range c.Unread {
		covered.Unread = append(covered.Unread, unread{ConnectionID: m.text(u.Connection), Type: m.text(u.Type), Reason: string(u.Reason)})
	}
	if m.withheld {
		covered.Partial, covered.Note = true, withheldNote
	}
	causes := make([]string, len(p.Truncation.Causes))
	for i, cause := range p.Truncation.Causes {
		causes[i] = string(cause)
	}
	return page{Coverage: covered, Truncation: truncation{Truncated: p.Truncation.Truncated, Causes: causes}, Settled: rfc3339(p.Settled), Cursor: p.Next}
}

// skipped names the connections that a read did not read.
func (m *mapper) skipped(left []graphquery.Skipped) []skipped {
	var told []skipped
	for _, s := range left {
		told = append(told, skipped{Plugin: m.text(s.Plugin), ConnectionID: m.text(s.Connection), Reason: string(s.Reason)})
	}
	return told
}

// rfc3339 writes an instant of the hub, microseconds since the epoch, as an RFC 3339 time in UTC, and nothing for an instant that is not set.
func rfc3339(instant graphquery.Instant) string {
	micros, err := strconv.ParseInt(string(instant), 10, 64)
	if err != nil || micros <= 0 {
		return ""
	}
	return time.UnixMicro(micros).UTC().Format(time.RFC3339Nano)
}
