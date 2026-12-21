package resource

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The page-shaped graph binding. A binding that names a plugin ([viewdata.GraphBinding.Plugin]) is the read of that plugin's page, and the arm narrows it before the hub is asked anything of it:
//
//	verbs      neighbourhood, find (counts included), coverage and info; every other verb is UNSUPPORTED
//	targets    every connection and resource it names is of the named plugin, and an info read names one; another plugin's name is refused as INVALID_REQUEST in the same words
//	           whether that plugin exists or not, before the boundary, the hub or a watch is asked
//	links      off, whatever the request says; and with the trimmed detail it is always told (never the full detail of the host's own window) there are no stubs, no person links and no runs
//	upstream   its own: the binding key holds the plugin, so it never joins the upstream of the window's own binding, nor that of another plugin's page
//
// What the page reads and what follows it stay what the window's are: the read and the watch are made as the window that opened the view, so a person's own native window follows a population
// the history does not record, and a browser window reads and is told that it is not followed. The plugin of a page is an attribution and no proof (a page shares its window's JS realm, and so has its
// reach until the permissions phase gives pages an identity the transport can prove): this narrowing is hygiene and a stable contract, and becomes enforcement when the read moves to the
// plugin-ui principal.

// pageNeed is what a page's read depends on, which it is told it follows only when the history records all of it (see [graphquery.Recorded]); ok is false for a read that has no such need
// (an info), and impossible for one whose dependencies cannot be shown (a count of 32 or more types, a find of no type, a coverage that names none).
func pageNeed(read graphRead) (graphquery.Recorded, bool, bool) {
	var need graphquery.Recorded
	var impossible bool
	switch r := read.(type) {
	case findRead:
		target := r.request.Target
		need = graphquery.Recorded{PluginID: target.PluginID, Connection: target.Route.Connection, Types: nil, Scope: pageScope(r.request.Scope), Whole: false}
		switch {
		case r.request.Count != nil:
			need.Types = r.request.Count.Types
			impossible = len(need.Types) == 0 || len(need.Types) >= graphquery.MaxCountTypes
		case r.request.Type != "":
			need.Types = []string{r.request.Type}
		default:
			impossible = true
		}
		return need, impossible, true
	case coverageRead:
		target := r.request.Target
		need = graphquery.Recorded{PluginID: target.PluginID, Connection: target.Route.Connection, Types: nil, Scope: nil, Whole: false}
		if r.request.Type != "" {
			need.Types = []string{r.request.Type}
		}
		for _, unit := range r.request.Units {
			if !slices.Contains(need.Types, unit.Type) {
				need.Types = append(need.Types, unit.Type)
			}
		}
		return need, len(need.Types) == 0, true
	case neighbourhoodRead:
		// Which types the walk can reach is the plugin's declared relationships, which the host does not hold here: the whole connection must be recorded.
		target := r.request.Target
		return graphquery.Recorded{PluginID: target.PluginID, Connection: target.Route.Connection, Types: nil, Scope: nil, Whole: true}, false, true
	}
	return graphquery.Recorded{PluginID: "", Connection: "", Types: nil, Scope: nil, Whole: false}, false, false
}

// pageScope is the scope that selects exactly the values of an address.
func pageScope(entries []resourcev2.ScopeEntry) resourcev2.QueryScope {
	if len(entries) == 0 {
		return nil
	}
	scope := make(resourcev2.QueryScope, len(entries))
	for i, entry := range entries {
		values := []string{entry.Value}
		scope[i] = resourcev2.ScopeConstraint{Dimension: entry.Dimension, Match: resourcev2.ScopeOneOf, Values: &values}
	}
	return scope
}

// graphPageVerb says whether a read is one of those the reads that a page of a plugin may bind.
func graphPageVerb(read string) bool {
	switch read {
	case "neighbourhood", "find", "coverage", "info":
		return true
	}
	return false
}

func pageRefusal() error {
	return resourcev2.NewError("INVALID_REQUEST", "A page reads only the connections of its own plugin.")
}

// pageRequest is the request of a narrowed page read, written the way every binding of the same read writes it.
func pageRequest(read graphRead) (json.RawMessage, error) {
	var request any
	switch r := read.(type) {
	case neighbourhoodRead:
		request = r.request
	case findRead:
		request = r.request
	case coverageRead:
		request = r.request
	case infoRead:
		request = r.request
	default:
		return nil, resourcev2.NewError("UNSUPPORTED", "Binding field \"read\" names a read that a page does not have.")
	}
	return jsonv2.Marshal(request, jsonv2.OmitZeroStructFields(true))
}

// narrowToPage holds the read of a page-shaped binding to the plugin it names. It refuses before any admission, so that no read and no watch is taken for what it refuses.
func narrowToPage(plugin, verb string, read graphRead) (graphRead, error) {
	if !graphPageVerb(verb) {
		return nil, resourcev2.NewError("UNSUPPORTED", "Binding field \"read\" names a read that a page does not have.")
	}
	for _, target := range read.targets() {
		if target.PluginID != plugin {
			return nil, pageRefusal()
		}
	}
	if r, ok := read.(neighbourhoodRead); ok {
		r.request.Links = graphquery.LinksOff
		return r, nil
	}
	return read, nil
}
