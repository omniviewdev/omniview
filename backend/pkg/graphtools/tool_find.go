package graphtools

import (
	"encoding/json"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func findSpec() spec {
	return spec{
		verb:  "find",
		label: "Find resources",
		description: "Find resources by type, name prefix, exact name, label or key in the connections you name, as recorded at an instant or live now. " +
			"The page origin is stored for recorded history or live for current observations on an unrecorded connection. A match can have state live in either case. " +
			"Specifying at, key or include_removed=true requires history. " +
			"Name a type, or at least one of labels, a name or a key. Pass the cursor of an answer to read the next page. " +
			"It can also return the recorded facts you name on each resource, or count the resources of some types instead of listing them.",
		keywords:  []string{"find", "search", "lookup", "list"},
		operation: graphquery.OperationFind,
		params: closed(map[string]sdkaction.SchemaProperty{
			argConnections: connectionsSchema("The connections to look in, at least one. The first is the one the call is about: a session that may not read it is refused. " +
				"A later one that the session may not read is left out, and the answer says so."),
			"type":   name("The resource type, as a node or the catalog tool names it."),
			"scope":  list("The identity dimensions that the resources are in, each once. Omit for every scope of the type that the session may read.", scopeEntrySchema()),
			"prefix": text("What the name of a resource begins with, byte for byte."),
			"name":   name("The exact name of a resource."),
			"labels": list("Resources that carry every one of these labels with the value given.", labelSchema()),
			"key": object("Resources that hold this key, or that refer to its value under the relationship.", map[string]sdkaction.SchemaProperty{
				"kind":         name("The kind of the key, such as the catalog of a plugin declares it."),
				argValue:       name("The value of the key."),
				"relationship": text("The relationship under which a resource refers to the value. Omit for the resources that hold it."),
			}, "kind", "value"),
			"at":              instantSchema("The instant to read. Omit for now."),
			"include_removed": flag("Also find the resources that were removed before the instant, each as its last state."),
			argLimit:          limitSchema(graphquery.MaxFindResults),
			argCursor:         cursorSchema(),
			argAttributes:     attributesSchema("each resource"),
			"count": object("Count the resources of these types instead of listing them: one row for each connection and type, in the scope and at the instant named. "+
				"Name no type, prefix, name, label, key, attribute, include_removed, limit or cursor with it. A type that a connection cannot list is told with its reason, and never counted as zero.",
				map[string]sdkaction.SchemaProperty{
					"types": list("The resource types to count, from one to "+strconv.Itoa(graphquery.MaxCountTypes)+". A type named twice is counted once.", name("A resource type.")),
				}, "types"),
		}, "connections"),
		follows: false,
		prepare: prepareFind,
	}
}

func scopeEntrySchema() sdkaction.SchemaProperty {
	return object("One identity dimension.", map[string]sdkaction.SchemaProperty{
		"dimension": name("The name of the dimension."),
		argValue:    text("Its value."),
	}, "dimension", "value")
}

func labelSchema() sdkaction.SchemaProperty {
	return object("A label.", map[string]sdkaction.SchemaProperty{
		"key":    name("The key of the label."),
		argValue: text("Its value."),
	}, "key", "value")
}

// findArgs are the arguments of the tool.
type findArgs struct {
	Connections    connections             `json:"connections"`
	Type           string                  `json:"type"`
	Scope          []resourcev2.ScopeEntry `json:"scope"`
	Prefix         string                  `json:"prefix"`
	Name           string                  `json:"name"`
	Labels         []label                 `json:"labels"`
	Key            *keyArg                 `json:"key"`
	At             string                  `json:"at"`
	IncludeRemoved bool                    `json:"include_removed"`
	Limit          int                     `json:"limit"`
	Cursor         string                  `json:"cursor"`
	Attributes     []string                `json:"attributes"`
	Count          *countArg               `json:"count"`
}

// countArg asks a find to count the resources of some types instead of listing them.
type countArg struct {
	Types []string `json:"types"`
}

// keyArg is a key that a find looks for.
type keyArg struct {
	Kind         string `json:"kind"`
	Value        string `json:"value"`
	Relationship string `json:"relationship"`
}

func prepareFind(arguments json.RawMessage) (prepared, error) {
	var args findArgs
	if err := decode(arguments, &args); err != nil {
		return prepared{}, err
	}
	if err := args.Connections.check(true); err != nil {
		return prepared{}, err
	}
	if args.Count != nil {
		return prepareFindCount(&args)
	}
	if args.Type == "" && len(args.Labels) == 0 && args.Name == "" && args.Key == nil {
		return prepared{}, invalid("Name a type, or at least one of labels, a name or a key.")
	}
	labels, err := labelsOf(args.Labels)
	if err != nil {
		return prepared{}, err
	}
	at, err := instantOf(args.At)
	if err != nil {
		return prepared{}, err
	}
	target, options := args.Connections.hub()
	request := graphquery.FindRequest{
		Target: target, Type: args.Type, Scope: args.Scope, Prefix: args.Prefix, At: at, Limit: args.Limit, Cursor: args.Cursor, IncludeRemoved: args.IncludeRemoved,
		Name: args.Name, Labels: labels, Key: nil, Attributes: args.Attributes, Count: nil,
	}
	if args.Key != nil {
		request.Key = &graphquery.FindKey{Kind: args.Key.Kind, Value: args.Key.Value, Relationship: args.Key.Relationship}
	}
	return prepared{
		targets:   args.Connections.admissions(),
		following: false,
		read: func(r *reading) (result, error) {
			out, readErr := r.hub.Find(r.ctx, r.principal, request, options...)
			if readErr != nil {
				return nil, readErr
			}
			return &findResult{Origin: originOf(out.Live), Matches: matchesOf(r.m, out.Matches, len(request.Attributes) > 0), Omitted: nil, page: r.m.page(out.Page)}, nil
		},
	}, nil
}

// prepareFindCount prepares a find that counts. The hub reads the populations that the session may read of each connection and says, for each type, how many resources there are or why it cannot say.
func prepareFindCount(args *findArgs) (prepared, error) {
	if args.Type != "" || args.Prefix != "" || args.Name != "" || len(args.Labels) > 0 || args.Key != nil || args.IncludeRemoved || args.Limit != 0 || args.Cursor != "" || len(args.Attributes) > 0 {
		return prepared{}, invalid("A count names the types to count, the connections, a scope and an instant, and nothing else.")
	}
	at, err := instantOf(args.At)
	if err != nil {
		return prepared{}, err
	}
	target, options := args.Connections.hub()
	request := graphquery.FindRequest{
		Target: target, Type: "", Scope: args.Scope, Prefix: "", At: at, Limit: 0, Cursor: "", IncludeRemoved: false, Name: "", Labels: nil, Key: nil, Attributes: nil,
		Count: &graphquery.FindCount{Types: args.Count.Types},
	}
	return prepared{
		targets:   args.Connections.admissions(),
		following: false,
		read: func(r *reading) (result, error) {
			out, readErr := r.hub.Find(r.ctx, r.principal, request, options...)
			if readErr != nil {
				return nil, readErr
			}
			return &findCountResult{Origin: originOf(out.Live), Counts: r.m.countRows(out.Counts), Omitted: nil, page: r.m.page(out.Page)}, nil
		},
	}, nil
}

// originOf says where a page of a find came from: stored for the recorded history, and live for a current read of a connection that the history holds nothing of.
func originOf(live bool) string {
	if live {
		return string(graphquery.OriginLive)
	}
	return string(graphquery.OriginStored)
}

// findCountResult is the answer of the tool to a count: one row for each connection that the session may read and each type, in the order the connections were named and then the types. Its origin
// is that of a page of a find, and says whether the numbers are those of the recorded history at the instant or of a current read.
type findCountResult struct {
	Origin  string     `json:"origin"`
	Counts  []countRow `json:"counts"`
	Omitted omitted    `json:"omitted,omitempty"`
	page
}

// cut keeps the first rows that fit.
func (r *findCountResult) cut(budget int) {
	all := r.Counts
	r.Counts, r.Omitted = []countRow{}, omission("", map[string]int{listCounts: len(all)})
	r.Counts = all[:prefix(sizesOf(all), room(budget, r))]
	r.Omitted = omission("", map[string]int{listCounts: len(all) - len(r.Counts)})
}

// labelsOf reads the labels of a find, which name each key once.
func labelsOf(labels []label) (map[string]string, error) {
	named := make(map[string]string, len(labels))
	for _, l := range labels {
		if _, repeated := named[l.Key]; repeated {
			return nil, invalid("A label is named once.")
		}
		named[l.Key] = l.Value
	}
	return named, nil
}

// match is a resource a find matched.
type match struct {
	resource
	// State says whether the resource exists now: live, historical (its name holds another object now) or removed.
	State string `json:"state"`
	// Removed says that the resource did not exist at the instant, and was there before it: RemovedAt is when its last state ended, and RemovedAfter, when it is there, says that the host noticed
	// the end only at a listing after a period in which nobody looked: it ended after that instant and no later than RemovedAt.
	Removed      bool   `json:"removed,omitempty"`
	RemovedAt    string `json:"removed_at,omitempty"`
	RemovedAfter string `json:"removed_after,omitempty"`
	// Attributes are the recorded facts that the call named, as the matching state held them.
	Attributes json.RawMessage `json:"attributes,omitempty"`
}

func matchesOf(m *mapper, found []graphquery.Match, withFacts bool) []match {
	shown := make([]match, 0, len(found))
	for i := range found {
		named, ok := m.resource(found[i].Resource)
		if !ok {
			continue
		}
		entry := match{
			resource: named, State: string(found[i].State), Removed: found[i].Removed, RemovedAt: rfc3339(found[i].RemovedAt), RemovedAfter: rfc3339(found[i].RemovedGap), Attributes: nil,
		}
		if withFacts {
			entry.Attributes = m.facts(found[i].Attributes)
		}
		shown = append(shown, entry)
	}
	return shown
}

// findResult is the answer of the tool: a page of resources, in the order of their scopes and names.
type findResult struct {
	Origin  string  `json:"origin"`
	Matches []match `json:"matches"`
	Omitted omitted `json:"omitted,omitempty"`
	page
}

// cut keeps the first matches that fit. The cursor of the page is withheld: it would skip the matches that were left out.
func (r *findResult) cut(budget int) {
	all := r.Matches
	r.Matches, r.Omitted, r.Cursor = []match{}, omission(pagedNote, map[string]int{listMatches: len(all)}), ""
	r.Matches = all[:prefix(sizesOf(all), room(budget, r))]
	r.Omitted = omission(pagedNote, map[string]int{listMatches: len(all) - len(r.Matches)})
}
