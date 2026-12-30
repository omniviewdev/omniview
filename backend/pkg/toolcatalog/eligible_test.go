package toolcatalog

import (
	"testing"

	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// What a lane offers is decided by the descriptor, not by its id: each lane that names a tool holds its ids to its own rule (the relay's tests). A host id is as eligible as any
// other, and a descriptor that an agent cannot call is not eligible whatever its id is.
func TestEligibleLooksAtNoID(t *testing.T) {
	base := sdkaction.Descriptor{ID: "check", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: &sdkaction.Schema{AdditionalProperties: new(false)}}
	for _, id := range []string{"check", "omniview/graph.find.v1", "omniview/dev.plugins.v1", "", "Not A Tool"} {
		d := base
		d.ID = id
		require.True(t, Eligible(&d), "an id of %q", id)
	}

	stream, hidden, optedOut, local, undeclared := base, base, base, base, base
	stream.Streaming = true
	hidden.Hidden = true
	optedOut.Presentation = &sdkaction.Presentation{Agent: new(false)}
	local.Effect = sdkaction.EffectOpenUI
	undeclared.ParamsSchema = nil
	for name, descriptor := range map[string]*sdkaction.Descriptor{
		"stream": &stream, "hidden": &hidden, "opted out": &optedOut, "local presentation": &local, "no input declaration": &undeclared, "unavailable": nil,
	} {
		if descriptor != nil {
			descriptor.ID = "omniview/graph.find.v1"
		}
		require.False(t, Eligible(descriptor), name)
	}
}
