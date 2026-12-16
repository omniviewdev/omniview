package mcprelay

import (
	"context"
	"errors"
	"slices"
	"sort"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"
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
	Tools() []actions.MCPHostTool
	// Subscribe calls changed after Tools changed, and answers the function
	// that stops it.
	Subscribe(changed func()) func()
}

// PluginGated is a family whose tools list or act on the host's plugins (a development tool names the plugin it builds). The relay gives it, once, its rule
// for them: the user's per-plugin switches (Settings, AI Tools), so that a plugin the user keeps from agents is neither listed nor acted on by a host tool.
type PluginGated interface {
	SetPluginGate(allowed func(pluginID string) bool)
}

// NativeReader is a family whose handlers read through a service of the host as the session of the call, and so ask the host's boundary to admit that service's operations for it. It names them. The relay's
// authority admits those operations, and no other, for a call of one of the family's tools: for no connection, or for a connection that the relay's settings let the session read. What the session reads of it is the
// service's to decide, from its own rules, for every call; the authority is asked again for each resource the service returns. A family that reads through no service has no need of it.
type NativeReader interface {
	// Operations are the operations the family's handlers ask the boundary to admit, as the services of the host name them.
	Operations() []string
}

// SessionEnder is a family that keeps something for the session of an agent from one of its calls to the next: a cursor, a follow, a wait. The relay tells it, once, when a session ends, however it
// ends: its transport closes, the listener closes it, or the relay's credential is retired or its switch, token or port changes. session is what the principals of the session's calls name as their
// session ([invocation.Principal.Session]), which is also the holder of what the session keeps in the graph's hub ([invocation.Principal.Holder]). The call comes from a goroutine of its own after the
// session ended, with none of the relay's locks held, so a family may take its own locks and call the hub in it. A family lets go of what it kept for the session, and of nothing else; a session that
// made no call of the family's may be told of as well, and is nothing to it.
type SessionEnder interface {
	SessionEnded(session string)
}

// sessionEnded tells each family that keeps something for a session that the session ended.
func (r *Relay) sessionEnded(session string) {
	for _, family := range r.hostTools {
		if ender, ok := family.(SessionEnder); ok {
			ender.SessionEnded(session)
		}
	}
}

// pluginReachable says whether the user's switch for a plugin lets an agent reach it.
func (r *Relay) pluginReachable(pluginID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg.PluginOn(pluginID)
}

// hostCall binds the handler and compiled schemas to the admitted descriptor.
type hostCall struct {
	handler actions.MCPHostHandler
	digest  string
	input   *sdkaction.Validator
	output  *sdkaction.Validator
}

func compileHostCall(tool actions.MCPHostTool, digest string) (hostCall, bool) {
	var unavailable hostCall
	if tool.Handler == nil {
		return unavailable, false
	}
	input, err := sdkaction.CompileSchema(*tool.ParamsSchema)
	if err != nil {
		return unavailable, false
	}
	var output *sdkaction.Validator
	if tool.OutputSchema != nil {
		output, err = sdkaction.CompileSchema(*tool.OutputSchema)
		if err != nil {
			return unavailable, false
		}
	}
	return hostCall{handler: tool.Handler, digest: digest, input: input, output: output}, true
}

// hostCatalog is the tools of every host family, as relay tools, and what runs
// each of them by MCP name. A tool whose descriptor or schema is invalid, or
// whose id is not a host id, is listed with its status, as a plugin's is, and
// runs nothing.
func hostCatalog(families []HostTools) ([]ToolInfo, map[string]hostCall) {
	var catalog []ToolInfo
	calls := map[string]hostCall{}
	for _, family := range families {
		var native []string
		if reader, reads := family.(NativeReader); reads {
			native = slices.Clone(reader.Operations())
		}
		// A copy: the family's slice is its own, and the relay may sort in two goroutines at once.
		declared := slices.Clone(family.Tools())
		sort.SliceStable(declared, func(i, j int) bool { return declared[i].ID < declared[j].ID })
		for _, tool := range declared {
			if !actions.MCPEligible(&tool.Descriptor) {
				continue
			}
			info := toolInfo(family.ID(), family.Name(), tool.Descriptor, hostTool)
			info.Host = true
			info.nativeOperations = native
			if info.Status == StatusOK {
				if call, ok := compileHostCall(tool, info.descriptorDigest); ok {
					calls[info.MCPName] = call
				} else {
					info.Status = StatusInvalidSchema
				}
			}
			catalog = append(catalog, info)
		}
	}
	refuseSharedNames(catalog, calls)
	return catalog, calls
}

// refuseSharedNames marks every offered tool whose MCP name another offered tool writes too as a conflict, and takes its handler away. A host id has one name, but a name does not say which
// id it came from: two majors of one area and verb write the same name, and so do two ids that differ only in where an underscore falls between the area and the verb. Neither is offered, so
// that a call by name never reaches the handler of the other.
func refuseSharedNames(catalog []ToolInfo, calls map[string]hostCall) {
	offered := make(map[string]int, len(calls))
	for i := range catalog {
		if catalog[i].Status == StatusOK {
			offered[catalog[i].MCPName]++
		}
	}
	for i := range catalog {
		if catalog[i].Status == StatusOK && offered[catalog[i].MCPName] > 1 {
			catalog[i].Status = StatusConflict
			delete(calls, catalog[i].MCPName)
		}
	}
}

// callHost runs a host tool the authority admitted. Arguments that do not
// match the tool's schema are an error of the call, said to the caller.
func (r *Relay) callHost(ctx context.Context, t ToolInfo, argsJSON []byte) (actions.MCPHostResult, error) {
	r.mu.Lock()
	call, ok := r.hostCalls[t.MCPName]
	r.mu.Unlock()
	if !ok || call.digest != t.descriptorDigest {
		return actions.MCPHostResult{Result: nil, Outcome: sdkaction.OutcomeFailed}, errors.New("host tool is no longer offered")
	}
	if !validHostToolJSON(call.input, argsJSON) {
		return hostSchemaFailure("arguments do not match the tool's schema", sdkaction.OutcomeFailed), nil
	}
	reply, err := call.handler(ctx, argsJSON)
	if err == nil && reply.Result != nil && !reply.IsError && call.output != nil &&
		!validHostToolJSON(call.output, reply.StructuredContent) {
		return hostSchemaFailure("result does not match the tool's schema", reply.Outcome), nil
	}
	return reply, err
}

func validHostToolJSON(schema *sdkaction.Validator, data []byte) bool {
	return schema.ValidateJSON(data) == nil
}

// Schema failures are tool errors, not transport errors. Do not expose values
// or validation diagnostics in the result.
func hostSchemaFailure(message string, outcome sdkaction.Outcome) actions.MCPHostResult {
	return actions.MCPHostResult{Result: sdktools.ErrorResult("%s", message), Outcome: outcome}
}
