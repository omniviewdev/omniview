package resource

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The reads of a plugin's page. A page reads the graph in two ways: through a binding that names its plugin ([viewdata.GraphBinding.Plugin]), and once at a time through [PluginGraphService].
// Both are narrowed here, before the boundary, the hub or a watch is asked anything:
//
//	targets    every connection and resource a read names is of the page's plugin; another plugin's name is refused as INVALID_REQUEST in the same words whether that plugin exists or not
//	links      off, whatever the request says
//	detail     trimmed: never the full detail of the host's own window, so no stubs and no person links, and no runs beside the changes of a read
//	find       never by identifier
//
// A binding has six verbs (neighbourhood, find with its counts, coverage, info, history and changes), every other one is UNSUPPORTED, and it has an upstream of its own: the binding key holds
// the plugin, so it never joins the upstream of the window's own binding, nor that of another plugin's page.
//
// What the page reads is read as the window that opened it. A page's binding follows what the host records and no more: `history` and `changes`, which are read from the recorded history, and
// `info`, which is what the host records. None of them takes a live interest (see [graphquery.WatchChanges.Recorded]). The other reads can depend on a live source: they are snapshots that hold
// no watch, are read again when a reader asks (`refresh`), and say that they are not followed. The plugin of a page is an attribution and no proof (a page shares its window's JS realm, and so
// has its reach until the permissions phase gives pages an identity the transport can prove): this narrowing is hygiene and a stable contract, and becomes enforcement when the read moves to
// the plugin-ui principal.

// graphPageVerb says whether a read is one of those that a page of a plugin may bind.
func graphPageVerb(read string) bool {
	switch read {
	case "neighbourhood", "find", "coverage", "info", "history", "changes":
		return true
	}
	return false
}

// graphPageFollows says whether the binding of a page is followed for a read: one whose answer depends on what the host records and on nothing else.
func graphPageFollows(read graphRead) bool {
	switch read.(type) {
	case historyRead, changesRead, infoRead:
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
	case historyRead:
		request = r.request
	case changesRead:
		request = r.request
	default:
		return nil, resourcev2.NewError("UNSUPPORTED", "Binding field \"read\" names a read that a page does not have.")
	}
	return jsonv2.Marshal(request, jsonv2.OmitZeroStructFields(true))
}

// narrowToPage holds a read to the page of the plugin. It refuses before any admission, so that no read and no watch is taken for what it refuses.
func narrowToPage(plugin string, read graphRead) (graphRead, error) {
	for _, target := range read.targets() {
		if target.PluginID != plugin {
			return nil, pageRefusal()
		}
	}
	switch r := read.(type) {
	case infoRead:
		r.page = true
		return r, nil
	case neighbourhoodRead:
		r.request.Links, r.page = graphquery.LinksOff, true
		return r, nil
	case findRead:
		if r.request.Identifier != "" {
			return nil, resourcev2.NewError("INVALID_REQUEST", "A page does not find by identifier.")
		}
	case pathRead:
		r.request.Links = graphquery.LinksOff
		return r, nil
	case explainRead:
		r.request.Links = graphquery.LinksOff
		return r, nil
	case diffRead:
		r.request.Links, r.request.Runs, r.request.TrimRuns = graphquery.LinksOff, false, false
		return r, nil
	case changesRead:
		r.request.Links, r.request.Runs, r.request.TrimRuns = graphquery.LinksOff, false, false
		return r, nil
	}
	return read, nil
}
