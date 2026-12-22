package resource

import (
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// WriteOnlyValues is where the write-only values of a type's records are, as the host's screens withhold them. It is
// what those screens draw, not an access boundary: a record holds what it held.
type WriteOnlyValues struct {
	// Everything says that the places cannot all be listed: no value of a record is drawn.
	Everything bool `json:"everything,omitempty"`
	// Paths are the places, each the steps to it from the root of a record's body.
	Paths [][]resourcecatalog.PathSegment `json:"paths,omitempty"`
}

// WindowCatalog is the catalog a window is answered: the plugin's, as the host admits it, and what the host found in
// the schemas of its types.
type WindowCatalog struct {
	Catalog resourcev2.Catalog `json:"catalog"`
	// WriteOnly holds the types whose write-only places the host knows, by type: a type with none has an empty entry. A
	// type that is not here is one the host cannot yet say it of.
	WriteOnly map[string]WriteOnlyValues `json:"writeOnly,omitempty"`
}
