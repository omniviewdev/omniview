package agentcontext

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Sharing is how much of what a person has open in Omniview an agent may be shown: nothing, the page, or the page and
// what is selected on it.
type Sharing string

// The levels of [Sharing], from the least that an agent is shown to the most.
const (
	SharingOff       Sharing = "off"
	SharingPage      Sharing = "page"
	SharingSelection Sharing = "selection"
)

// Valid says whether the level is one of the three.
func (s Sharing) Valid() bool { return s == SharingOff || s == SharingPage || s == SharingSelection }

// Gate is what one call of an agent may be shown, in the policy that the call was admitted under. It is the one place
// where page context asks for permission. It answers from the policy alone and calls no plugin: whether a plugin owns a
// connection, or a type is declared, is not its answer, and a caller withholds what it does not know.
type Gate interface {
	// Principal is the agent of the call.
	Principal() invocation.Principal
	// Sharing is how much of what the person has open the agent may be shown.
	Sharing() Sharing
	// PluginOn says whether the plugin is switched on for agents. A plugin that the policy does not name is on, also one
	// that does not exist: the caller checks first that it knows the plugin.
	PluginOn(plugin string) bool
	// PluginContent says whether the agent may be shown what the plugin says.
	PluginContent(plugin string) bool
	// Sees says whether the agent may be told that the connection exists. It can answer true for an id that names no
	// connection, or one that the plugin does not own: the caller checks first that the plugin owns it.
	Sees(plugin, connection string) bool
	// ReadsResources says whether the agent may read the resources of the connection: the resource read group is on
	// there and the connection's preset is not "none". As for [Gate.Sees], an unknown id can answer true: the caller
	// checks first that the plugin owns the connection.
	ReadsResources(plugin, connection string) bool
	// ReadsTelemetry says the same for the telemetry group, and the caller checks ownership first in the same way.
	ReadsTelemetry(plugin, connection string) bool
	// Withholds says whether the values of the type are withheld from agents.
	Withholds(kind resourcev2.ResourceType) bool
	// Budget is the room that the reply has.
	Budget() agentout.Budget
}

type gateKey struct{}

// WithGate puts the gate of a tool call in the context that the call's handler is given. The gate is held there only,
// for as long as the call.
func WithGate(ctx context.Context, gate Gate) context.Context {
	return context.WithValue(ctx, gateKey{}, gate)
}

// GateFrom is the gate of the call that ctx is of. A handler that finds none answers nothing.
func GateFrom(ctx context.Context) (Gate, bool) {
	gate, ok := ctx.Value(gateKey{}).(Gate)
	return gate, ok
}
