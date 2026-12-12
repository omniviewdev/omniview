package mcprelay

import (
	"context"
	"errors"
	"slices"
	"sort"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"
)

// HostTools is a family of tools the host serves itself, beside the plugins'
// own. A family declares its tools the way a plugin does (the SDK's
// tools.Tool: a descriptor and its handler), so the relay lists, names and
// governs them as it does a plugin's: `<ID>_<tool>` in MCP, the policy's
// switch keyed by ID, the same presets and consent. What differs is trust: a
// family is host code, so its annotations are the host's word, which the
// read-only preset and the defaults of consent rely on, and a plugin's tool
// cannot take one of its names.
type HostTools interface {
	// ID names the family in MCP and in the policy, as a plugin's ID does.
	ID() string
	// Name is what a person reads for the family.
	Name() string
	// Tools are the family's tools now. They are asked again after the
	// function given to Subscribe is called.
	Tools() []sdktools.Tool
	// Subscribe calls changed after Tools changed, and answers the function
	// that stops it.
	Subscribe(changed func()) func()
}

// PluginGated is a family whose tools list or act on the host's plugins (a development tool names the plugin it builds). The relay gives it, once, its rule
// for them: the user's per-plugin switches (Settings, AI Tools), so that a plugin the user keeps from agents is neither listed nor acted on by a host tool.
type PluginGated interface {
	SetPluginGate(allowed func(pluginID string) bool)
}

// pluginReachable says whether the user's switch for a plugin lets an agent reach it.
func (r *Relay) pluginReachable(pluginID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg.PluginOn(pluginID)
}

// hostCall binds the handler and compiled schemas to the admitted descriptor.
type hostCall struct {
	handler sdktools.Handler
	digest  string
	input   *sdkaction.Validator
	output  *sdkaction.Validator
}

func compileHostCall(tool sdktools.Tool, digest string) (hostCall, bool) {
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
// each of them by MCP name. A tool whose descriptor or schema is invalid is
// listed with its status, as a plugin's is, and runs nothing.
func hostCatalog(families []HostTools) ([]ToolInfo, map[string]hostCall) {
	var catalog []ToolInfo
	calls := map[string]hostCall{}
	for _, family := range families {
		// A copy: the family's slice is its own, and the relay may sort in two goroutines at once.
		declared := slices.Clone(family.Tools())
		sort.SliceStable(declared, func(i, j int) bool { return declared[i].ID < declared[j].ID })
		for _, tool := range declared {
			if !agentEligible(tool.Descriptor) {
				continue
			}
			info := toolInfo(family.ID(), family.Name(), tool.Descriptor)
			info.Host = true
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
	return catalog, calls
}

// callHost runs a host tool the authority admitted. Arguments that do not
// match the tool's schema are an error of the call, said to the caller.
func (r *Relay) callHost(ctx context.Context, t ToolInfo, argsJSON []byte) (*sdktools.Result, error) {
	r.mu.Lock()
	call, ok := r.hostCalls[t.MCPName]
	r.mu.Unlock()
	if !ok || call.digest != t.descriptorDigest {
		return nil, errors.New("host tool is no longer offered")
	}
	if call.input.ValidateJSON(argsJSON) != nil {
		return hostSchemaFailure("arguments do not match the tool's schema")
	}
	//nolint:exhaustruct // A host tool runs in the host: it has no plugin request, connection or settings.
	result, err := call.handler(&sdktypes.PluginContext{Context: ctx}, argsJSON)
	if err == nil && result != nil && !result.IsError && call.output != nil &&
		call.output.ValidateJSON(result.StructuredContent) != nil {
		return hostSchemaFailure("result does not match the tool's schema")
	}
	return result, err
}

// Schema failures are tool errors, not transport errors. Do not expose values
// or validation diagnostics in the result.
func hostSchemaFailure(message string) (*sdktools.Result, error) {
	return sdktools.ErrorResult("%s", message), nil
}
