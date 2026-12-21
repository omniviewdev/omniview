package viewdata

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"math/big"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Key is what two readers have in common when they may share one upstream: the audience that both are of, and a digest of the binding's source fields. It is a
// comparable value, so it keys a map, and two audiences never have one key. An arm whose upstream is one window's (the graph arm, and the read arm for an action that
// follows types) names the window as well: the key is what the readers have in common, and the arm says what else they must.
//
// The digest is of the fields that name the upstream and of no other. The projection of a reader, whether the reader is shown, and the member of a binding that a
// reader chooses for itself ([ResourcesBinding].First) are left out: two panels that draw other columns, or ask for an early page, of one source share its upstream.
type Key struct {
	audience access.Audience
	digest   [sha256.Size]byte
	fullRuns bool
}

// KeyOf makes the key of a binding for the audience of the caller that reads it, as [access.AudienceOf] says it. It refuses an audience that names nobody: nothing is
// shared with it and nothing is read for it. It refuses a binding that [Decode] would refuse.
//
// The digest is SHA-256 over the canonical JSON of the binding's source fields: the keys of every object sorted, the entries of a scope in the order the resource
// package gives them (by dimension, and the values of a selection sorted and without repeats), and the defaults of a collection or a known graph read resolved.
// The resources arm must check the reader's original scope against the catalog before opening or joining a session. A key is not a grant.
// For a graph binding, detail must be the host's decision for this call, not a field supplied by the reader.
// An authenticated host window and a browser page have the same audience but must never share full run detail.
func KeyOf(audience access.Audience, binding Binding, detail graphquery.Detail) (Key, error) {
	var none Key
	if audience.None() {
		return none, resourcev2.NewError(codeForbidden, "Bindings are not opened for this caller.")
	}
	if binding == nil || reflect.ValueOf(binding).Kind() == reflect.Pointer && reflect.ValueOf(binding).IsNil() {
		return none, resourcev2.NewError(codeInvalid, "A binding is required.")
	}
	canonical, err := sourceJSON(binding)
	if err != nil {
		return none, err
	}
	return Key{audience: audience, digest: sha256.Sum256(canonical), fullRuns: binding.Source() == SourceGraph && detail == graphquery.DetailFull}, nil
}

// Audience is the audience of the readers that share the key.
func (k Key) Audience() access.Audience { return k.audience }

// String writes the key as text that no two keys write alike: the audience as it writes itself, a slash and the digest in hex. The zero key writes nothing.
func (k Key) String() string {
	if k.audience.None() {
		return ""
	}
	if k.fullRuns {
		return k.audience.String() + "/full/" + hex.EncodeToString(k.digest[:])
	}
	return k.audience.String() + "/" + hex.EncodeToString(k.digest[:])
}

// sourceJSON projects only after validating the whole binding. The original scope stays intact for catalog admission; only a collection reads an omitted
// dimension as unrestricted. An empty oneOf, in particular, selects nothing.
func sourceJSON(b Binding) ([]byte, error) {
	checked, data, err := b.checked()
	if err != nil {
		return nil, err
	}
	collection, ok := checked.(ResourcesBinding)
	if !ok {
		return data, nil
	}
	wire := collection.wire(nil)
	unrestricted := func(c resourcev2.ScopeConstraint) bool { return c.Match == resourcev2.ScopeAny }
	if slices.ContainsFunc(wire.Scope, unrestricted) {
		wire.Scope = slices.DeleteFunc(slices.Clone(wire.Scope), unrestricted)
	}
	return canonicalOf(wire)
}

// canonicalOf orders every object, including the JSON written by SDK marshalers. The shortest string encoding leaves HTML and line separators alone.
// Do not canonicalize arbitrary numbers through float64: an opaque request may carry an integer that a float cannot represent.
func canonicalOf(wire any, opts ...jsonv2.Options) ([]byte, error) {
	data, err := jsonv2.Marshal(wire, opts...)
	if err != nil {
		return nil, refuse(memberBinding, reasonInvalid)
	}
	text := jsontext.Value(data)
	if err = text.Format(jsontext.ReorderRawObjects(true)); err != nil {
		return nil, refuse(memberBinding, reasonInvalid)
	}
	return text, nil
}

// graphRequest uses the hub's wire types, not a second definition of their members. The graph arm's verb table decides which reads can open sessions.
// A verb without a type here has no session: keep its object losslessly, with no guessed defaults. A statement's params likewise belong to the statement
// language, not the binding: raw numbers and nulls there are data, not bounds or omitted fields.
func graphRequest(read string, raw []byte) ([]byte, error) {
	var request any
	switch read {
	case "find":
		request = new(graphquery.FindRequest)
	case "history":
		request = new(graphquery.HistoryRequest)
	case "actionRuns":
		request = new(graphquery.ActionRunsRequest)
	case "changes":
		request = new(graphquery.ChangesRequest)
	case "neighbourhood":
		request = new(graphquery.NeighbourhoodRequest)
	case "coverage":
		request = new(graphquery.CoverageRequest)
	case "info":
		request = new(graphquery.InfoRequest)
	case "catalog":
		request = new(graphquery.CatalogRequest)
	case "statement":
		request = new(graphquery.StatementRequest)
	default:
		return jsontext.AppendFormat(nil, raw, jsontext.ReorderRawObjects(true))
	}
	if containsNull(raw, read == "statement") {
		return nil, refuse("request", reasonNull)
	}
	if err := jsonv2.Unmarshal(raw, request, jsonv2.RejectUnknownMembers(true), jsonv2.WithUnmarshalers(jsonv2.UnmarshalFunc(graphInteger))); err != nil {
		return nil, err
	}
	if !normalizeRequest(request) {
		return nil, refuse("request", reasonInvalid)
	}
	// A scope entry's value is required even when it is the empty string. Only the request's own zero fields are implicit.
	return canonicalOf(request, jsonv2.OmitZeroStructFields(true), jsonv2.WithMarshalers(jsonv2.MarshalFunc(func(entry resourcev2.ScopeEntry) ([]byte, error) {
		return jsonv2.Marshal(entry)
	})))
}

// graphInteger accepts decimal and exponent spellings only for exact integers, never by rounding a nearby fraction.
func graphInteger(raw []byte, out *int) error {
	if n, err := strconv.Atoi(string(raw)); err == nil {
		*out = n
		return nil
	}
	var n big.Rat
	if _, ok := n.SetString(string(raw)); !ok || !n.IsInt() || !n.Num().IsInt64() {
		return strconv.ErrSyntax
	}
	value := n.Num().Int64()
	if int64(int(value)) != value {
		return strconv.ErrRange
	}
	*out = int(value)
	return nil
}

func normalizeRequest(request any) bool {
	switch r := request.(type) {
	case *graphquery.FindRequest:
		return normalizeLimit(&r.Limit, graphhistory.DefaultFindResults, graphquery.MaxFindResults) && normalizeScope(&r.Scope)
	case *graphquery.HistoryRequest:
		return normalizeLimit(&r.Limit, graphhistory.DefaultHistoryVersions, graphquery.MaxHistoryVersions)
	case *graphquery.ActionRunsRequest:
		return normalizeRuns(r)
	case *graphquery.ChangesRequest:
		return normalizeChanges(r)
	case *graphquery.NeighbourhoodRequest:
		if r.Links == graphquery.LinksStrong {
			r.Links = ""
		}
		return r.Links.Valid() && normalizeLimit(&r.MaxNodes, graphquery.MaxNeighbourhoodNodes, graphquery.MaxNeighbourhoodNodes) &&
			normalizeWalk(r.Up, r.Down, &r.Relationships)
	case *graphquery.CoverageRequest:
		if len(r.Units) == 0 {
			r.Units = nil
		}
		for i := range r.Units {
			if !normalizeScope(&r.Units[i].Scope) {
				return false
			}
		}
	case *graphquery.StatementRequest:
		return (len(r.Params) == 0 || r.Params.Kind() == jsontext.KindBeginObject) &&
			normalizeLimit(&r.MaxRows, graphquery.DefaultStatementRows, graphquery.MaxStatementRows)
	}
	return true
}

func normalizeLimit(limit *int, implicit, maximum int) bool {
	if *limit == implicit {
		*limit = 0
	}
	return *limit >= 0 && *limit <= maximum
}

// normalizeRuns spells a request for runs one way: no units is none, and each unit's scope is canonical.
func normalizeRuns(r *graphquery.ActionRunsRequest) bool {
	if len(r.Units) == 0 {
		r.Units = nil
	}
	for i := range r.Units {
		if !normalizeScope(&r.Units[i].Scope) {
			return false
		}
	}
	return normalizeLimit(&r.Limit, graphhistory.DefaultActionRuns, graphquery.MaxActionRuns)
}

// Only a resource walk defaults to strong. Population reads reject any explicit mode.
func normalizeChanges(r *graphquery.ChangesRequest) bool {
	if len(r.Connections) == 0 {
		r.Connections = nil
	}
	if r.Target.Reference != nil && r.Links == graphquery.LinksStrong {
		r.Links = ""
	}
	return r.Links.Valid() && normalizeLimit(&r.Limit, graphhistory.DefaultChangeEntries, graphquery.MaxChangeEntries) && normalizeWalk(r.Up, r.Down, &r.Relationships)
}

func normalizeWalk(up, down int, relationships *[]string) bool {
	if len(*relationships) == 0 {
		*relationships = nil
	}
	return up >= 0 && up <= graphquery.MaxNeighbourhoodDepth && down >= 0 && down <= graphquery.MaxNeighbourhoodDepth
}

func normalizeScope(scope *[]resourcev2.ScopeEntry) bool {
	if len(*scope) > MaxScopeEntries {
		return false
	}
	if len(*scope) == 0 {
		*scope = nil
		return true
	}
	slices.SortFunc(*scope, func(a, b resourcev2.ScopeEntry) int { return strings.Compare(a.Dimension, b.Dimension) })
	for i := 1; i < len(*scope); i++ {
		if (*scope)[i-1].Dimension == (*scope)[i].Dimension {
			return false
		}
	}
	return true
}
