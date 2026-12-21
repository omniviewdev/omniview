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

// PluginGated is a family whose tools list or act on the host's plugins (a development tool names the plugin it builds). The relay gives it, once, its rule
// for them: the user's per-plugin switches (Settings, AI Tools), so that a plugin the user keeps from agents is neither listed nor acted on by a host tool.
type PluginGated interface {
	SetPluginGate(allowed func(pluginID string) bool)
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

// compileHostCall binds the handler of tool to what was compiled when its descriptor was admitted: its input schema here, and output, the validator that [toolInfo] made of the output
// schema (nil for a tool that declares none). The output schema is compiled once.
func compileHostCall(tool actions.MCPHostTool, digest string, output *sdkaction.Validator) (hostCall, bool) {
	var unavailable hostCall
	if tool.Handler == nil {
		return unavailable, false
	}
	input, err := sdkaction.CompileSchema(*tool.ParamsSchema)
	if err != nil {
		return unavailable, false
	}
	return hostCall{handler: tool.Handler, digest: digest, input: input, output: output}, true
}

// hostCatalog is the tools of every host family, as relay tools, and what runs
// each of them by MCP name. A tool whose descriptor or schema is invalid, or
// whose id is not a host id, is listed with its status, as a plugin's is, and
// runs nothing.
func hostCatalog(families []actions.HostFamily) ([]ToolInfo, map[string]hostCall) {
	var catalog []ToolInfo
	calls := map[string]hostCall{}
	for _, family := range families {
		// A copy: the family's slice is its own, and the relay may sort in two goroutines at once.
		declared := slices.Clone(family.Tools())
		sort.SliceStable(declared, func(i, j int) bool { return declared[i].ID < declared[j].ID })
		for _, tool := range declared {
			if !actions.MCPEligible(&tool.Descriptor) {
				continue
			}
			info := toolInfo(family.ID(), family.Name(), tool.Descriptor, hostTool)
			info.Host = true
			info.nativeOperations = slices.Clone(tool.NativeOperations)
			if info.Status == StatusOK {
				if call, ok := compileHostCall(tool, info.descriptorDigest, info.outputValidator); ok {
					calls[info.MCPName] = call
				} else {
					info.Status = StatusInvalidSchema
				}
			}
			catalog = append(catalog, info)
		}
	}
	return catalog, calls
}

// refuseHostCalls takes the handler of every host tool that the finished catalog refused as a conflict. An entry that is not offered for another reason (an invalid name or schema) never had a handler of its own, and must not take the name's valid tool's handler with it. A host id has one name, but a name does not say which id it came from: two majors of one area
// and verb write the same name, and so do two ids that differ only in where an underscore falls between the area and the verb. finalizeCatalog refuses both, and this takes both handlers
// away, so that a call by name never reaches the handler of the other.
func refuseHostCalls(catalog []ToolInfo, calls map[string]hostCall) {
	for i := range catalog {
		if catalog[i].Host && catalog[i].Status == StatusConflict {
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
