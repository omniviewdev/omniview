package graphtools

import (
	"encoding/json"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

func catalogSpec() spec {
	return spec{
		verb:  "catalog",
		label: "List what is recorded",
		description: "List the resource types, relationships and label keys recorded for the connections you may read, with how many of each. " +
			"Use it to learn the names that the other graph tools take.",
		keywords:  []string{"catalog", "schema", "links", "labels", "discover"},
		operation: graphquery.OperationCatalog,
		params: closed(map[string]sdkaction.SchemaProperty{
			argConnections: connectionsSchema("The connections to list. Omit for every connection the session may read. " +
				"The first is the one the call is about: a session that may not read it is refused. A later one that the session may not read is left out, and the answer says so."),
		}),
		follows: false,
		prepare: prepareCatalog,
	}
}

// catalogArgs are the arguments of the tool.
type catalogArgs struct {
	Connections connections `json:"connections"`
}

func prepareCatalog(arguments json.RawMessage) (prepared, error) {
	var args catalogArgs
	if err := decode(arguments, &args); err != nil {
		return prepared{}, err
	}
	if err := args.Connections.check(false); err != nil {
		return prepared{}, err
	}
	target, options := args.Connections.hub()
	return prepared{
		targets:   args.Connections.admissions(),
		following: false,
		read: func(r *reading) (result, error) {
			out, err := r.hub.Catalog(r.ctx, r.principal, graphquery.CatalogRequest{Target: target}, options...)
			if err != nil {
				return nil, err
			}
			return &catalogResult{
				Types: entriesOf(r.m, out.Types), Relationships: entriesOf(r.m, out.Relationships), LabelKeys: entriesOf(r.m, out.LabelKeys), Omitted: nil, page: r.m.page(out.Page),
			}, nil
		},
	}, nil
}

// entry is a name with how many times it occurs.
type entry struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func entriesOf(m *mapper, entries []graphquery.CatalogEntry) []entry {
	shown := make([]entry, len(entries))
	for i := range entries {
		shown[i] = entry{Name: m.text(entries[i].Name), Count: entries[i].Count}
	}
	return shown
}

// catalogResult is the answer of the tool: what the connections hold, by name.
type catalogResult struct {
	Types         []entry `json:"types"`
	Relationships []entry `json:"relationships"`
	LabelKeys     []entry `json:"label_keys"`
	Omitted       omitted `json:"omitted,omitempty"`
	page
}

// cut keeps the first entries of each list, a list at a time in turn, until none of them fits another.
func (r *catalogResult) cut(budget int) {
	types, relationships, keys := r.Types, r.Relationships, r.LabelKeys
	r.Types, r.Relationships, r.LabelKeys = []entry{}, []entry{}, []entry{}
	r.Omitted = omission("", map[string]int{listTypes: len(types), listRelationships: len(relationships), listLabelKeys: len(keys)})
	kept := roundRobin(room(budget, r), sizesOf(types), sizesOf(relationships), sizesOf(keys))
	r.Types, r.Relationships, r.LabelKeys = types[:kept[0]], relationships[:kept[1]], keys[:kept[2]]
	r.Omitted = omission("", map[string]int{listTypes: len(types) - kept[0], listRelationships: len(relationships) - kept[1], listLabelKeys: len(keys) - kept[2]})
}
