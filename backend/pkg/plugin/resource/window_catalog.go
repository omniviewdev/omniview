package resource

import (
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// WindowCatalog is the catalog a window is answered: the plugin's, as the host admits it, and what the host found in
// the schemas of its types.
type WindowCatalog struct {
	Catalog resourcev2.Catalog `json:"catalog"`
	// WriteOnly holds the types whose write-only places the host knows, by type: a type with none has an empty entry. A
	// type that is not here is one the host cannot yet say it of. It is what the host's screens do not draw, not an
	// access boundary: a record holds what it held.
	WriteOnly map[string]resourcecatalog.WriteOnly `json:"writeOnly,omitempty"`
}
