package mcprelay

import (
	"context"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// catalogOf is hostCatalog over the families as they declare their tools now.
func catalogOf(families []toolcatalog.HostTools) ([]ToolInfo, map[string]hostCall) {
	return hostCatalog(toolcatalog.ReadFamilies(families))
}

// emptySource is a host with no plugin and no connection.
type emptySource struct{}

func (emptySource) Plugins(context.Context) (map[string]string, error) { return nil, nil }

func (emptySource) Inventory(context.Context) toolcatalog.Inventory {
	return toolcatalog.Inventory{Complete: true}
}

func (emptySource) Actions(context.Context, string, string) ([]sdkaction.Descriptor, error) {
	return nil, nil
}

func (emptySource) BorrowAllowed(string, string, string) bool { return false }

func (emptySource) ResourceTypes(context.Context, string, string) (toolcatalog.ResourceTypes, error) {
	return toolcatalog.ResourceTypes{}, nil
}

func (emptySource) TypeActions(context.Context, string, string, string, resourcev2.Catalog) ([]sdkaction.Descriptor, any, error) {
	return nil, nil, nil
}

func (emptySource) ConfirmTypes(context.Context, string, string, resourcev2.Catalog, any) error {
	return nil
}

// indexOf is a tool catalog that holds the families' tools and nothing else.
func indexOf(t *testing.T, families ...toolcatalog.HostTools) *toolcatalog.Builder {
	t.Helper()
	builder := toolcatalog.New(toolcatalog.Options{Source: emptySource{}, Families: families})
	t.Cleanup(builder.Close)
	builder.Build(t.Context())
	return builder
}

// toolsChanged publishes the catalog now, as a change of a family's tools or of what the host refuses makes the relay do.
func (r *Relay) toolsChanged() {
	r.resync()
}
