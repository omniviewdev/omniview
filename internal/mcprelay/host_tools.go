package mcprelay

import (
	"context"
	"errors"
	"slices"
	"sort"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// sessionEnded tells each family that keeps something for a session that the session ended, and forgets what the relay keeps for it.
func (r *Relay) sessionEnded(session string) {
	r.requests.sessionEnded(session)
	dropSessionCursors(session)
	for _, family := range r.hostTools {
		if ender, ok := family.(toolcatalog.SessionEnder); ok {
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
	handler toolcatalog.HostHandler
	digest  string
	input   *sdkaction.Validator
	output  *sdkaction.Validator
}

// compileHostCall binds the handler of tool to what was compiled when its descriptor was admitted: its input schema here, and output, the validator that [toolInfo] made of the output
// schema (nil for a tool that declares none). The output schema is compiled once.
func compileHostCall(tool toolcatalog.HostTool, digest string, output *sdkaction.Validator) (hostCall, bool) {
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
func hostCatalog(families []toolcatalog.Family) ([]ToolInfo, map[string]hostCall) {
	var catalog []ToolInfo
	calls := map[string]hostCall{}
	for _, family := range families {
		// A copy: the slice is shared with every reader of the generation.
		declared := slices.Clone(family.Tools)
		sort.SliceStable(declared, func(i, j int) bool { return declared[i].ID < declared[j].ID })
		for _, tool := range declared {
			if !toolcatalog.Eligible(&tool.Descriptor) {
				continue
			}
			info := toolInfo(family.ID, family.Name, tool.Descriptor, toolcatalog.HostKind)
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

// refuseHostCalls takes the handler of every host tool that the finished catalog refused as a conflict. An entry that is not offered for another reason must not take the name's valid tool's handler with it: one that [toolInfo] refused never had a handler of its own, and one that [refuseUnlistable] refused keeps it, which is never run as the relay calls no tool that is refused. A host id has one name, but a name does not say which id it came from: two majors of one area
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
func (r *Relay) callHost(ctx context.Context, t ToolInfo, argsJSON []byte) (toolcatalog.HostResult, error) {
	r.mu.Lock()
	call, ok := r.hostCalls[t.MCPName]
	r.mu.Unlock()
	// The call runs the offering it was listed for: one that its family replaced or withdrew since runs nothing, from the
	// moment the catalog holds that, also while the relay's publication of it is on its way.
	if !ok || call.digest != t.descriptorDigest || !r.stillOffered(t) {
		return toolcatalog.HostResult{Reply: nil, Outcome: sdkaction.OutcomeFailed}, errors.New("host tool is no longer offered")
	}
	if !validHostToolJSON(call.input, argsJSON) {
		return hostSchemaFailure(toolShapeRefused, sdkaction.OutcomeFailed), nil
	}
	if !t.ReadOnly {
		// A family writes in one step: from here its agent ends it no more.
		if err := actions.KeepRunning(ctx); err != nil {
			return toolcatalog.HostResult{Reply: nil, Outcome: sdkaction.OutcomeCancelled}, err
		}
	}
	reply, err := call.handler(ctx, argsJSON)
	if err == nil && reply.Reply != nil && !reply.IsError && call.output != nil &&
		!validHostToolJSON(call.output, reply.StructuredContent) {
		return hostSchemaFailure("result does not match the tool's schema", reply.Outcome), nil
	}
	return reply, err
}

// stillOffered says that the last generation of the tool catalog has the host tool that t was listed for, without a break
// since.
func (r *Relay) stillOffered(t ToolInfo) bool {
	since, found := r.builder.Snapshot().Offered(t.Name, t.descriptorDigest)
	return found && since == t.offering
}

// stampOfferings gives each host tool of tools the offering that snapshot has it from.
func stampOfferings(tools []ToolInfo, snapshot toolcatalog.Snapshot) {
	for i := range tools {
		tools[i].offering, _ = snapshot.Offered(tools[i].Name, tools[i].descriptorDigest)
	}
}

func validHostToolJSON(schema *sdkaction.Validator, data []byte) bool {
	return schema.ValidateJSON(data) == nil
}

// Schema failures are tool errors, not transport errors. Do not expose values
// or validation diagnostics in the result.
func hostSchemaFailure(message string, outcome sdkaction.Outcome) toolcatalog.HostResult {
	return toolcatalog.HostResult{Reply: toolcatalog.ErrorReply("%s", message), Outcome: outcome}
}
