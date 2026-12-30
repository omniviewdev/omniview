// Package toolcatalog holds what the host knows of the things an agent can call.
// It is a leaf: it imports the standard library, the plugin SDK and the text rules of agentout only.
package toolcatalog

import (
	"context"
	"encoding/json"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// HostTools is a family of tools the host serves itself, beside the plugins'
// own. A family declares descriptors with host-only handlers that report a
// native outcome. The relay lists and governs them as it does a plugin's: the
// policy's switch keyed by ID, the same presets and consent. It names them by
// the host id rule, not a plugin's: the id of a descriptor is
// omniview/<area>.<verb>.v<major> and its name in MCP is omniview_<area>_<verb>
// (ident.HostActionID). A descriptor with an id of any other form is not
// offered. What differs from a plugin's is trust: a family is host code, so its
// annotations are the host's word, which the read-only preset and the defaults
// of consent rely on, and a plugin's tool cannot take one of its names.
type HostTools interface {
	// ID names the family in the policy, as a plugin's ID does. The families of the host are all ident.HostPlugin, the plugin id that every host id is under.
	ID() string
	// Name is what a person reads for the family.
	Name() string
	// Tools are the family's tools now. They are asked again after the
	// function given to Subscribe is called.
	Tools() []HostTool
	// Subscribe calls changed after Tools changed, and answers the function
	// that stops it.
	Subscribe(changed func()) func()
}

// PluginGated is a family whose tools list or act on the host's plugins (a development tool names the plugin it builds). The relay gives it, once, its rule
// for them: the user's per-plugin switches (Settings, AI Tools), so that a plugin the user keeps from agents is neither listed nor acted on by a host tool.
type PluginGated interface {
	SetPluginGate(allowed func(pluginID string) bool)
}

// SessionEnder is a family that keeps something for the session of an agent from one of its calls to the next: a cursor, a follow, a wait. The relay tells it, once, when a session ends, however it
// ends: its transport closes, the listener closes it, or the relay's credential is retired or its switch, token or port changes. session is what the principals of the session's calls name as their
// session (invocation.Principal.Session), which is also the holder of what the session keeps in the graph's hub (invocation.Principal.Holder). The call comes from a goroutine of its own after the
// session ended, with none of the relay's locks held, so a family may take its own locks and call the hub in it. A family lets go of what it kept for the session, and of nothing else; a session that
// made no call of the family's may be told of as well, and is nothing to it.
type SessionEnder interface {
	SessionEnded(session string)
}

// HostTool is a trusted host family's finite MCP tool. Plugin tools never
// use this handler or supply its native outcome.
type HostTool struct {
	sdkaction.Descriptor
	Handler HostHandler
	// NativeOperations are the host service operations the dispatched tool
	// may ask the invocation boundary to admit, and no others. The first is the
	// one its call is recorded under. Empty grants no native read.
	NativeOperations []string
}

// HostHandler receives an admitted native context and finite arguments.
type HostHandler func(context.Context, json.RawMessage) (HostResult, error)

// HostResult reports the native operation separately from its MCP reply.
// An operation can fail and still answer normally with useful diagnostics.
type HostResult struct {
	*Reply
	Outcome sdkaction.Outcome
}
