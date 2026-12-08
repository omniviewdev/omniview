package mcprelay

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"

	"github.com/google/jsonschema-go/jsonschema"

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

// hostCall runs one tool of a host family: the family's handler, behind the
// check of its arguments against the tool's input schema.
type hostCall struct {
	handler sdktools.Handler
	schema  *jsonschema.Resolved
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
		sort.SliceStable(declared, func(i, j int) bool { return declared[i].Name < declared[j].Name })
		for _, tool := range declared {
			info := toolInfo(family.ID(), family.Name(), tool.Descriptor)
			info.Host = true
			if info.Status == StatusOK {
				schema, err := resolveSchema(info.InputSchema)
				if err != nil || tool.Handler == nil {
					info.Status = StatusInvalidSchema
				} else {
					calls[info.MCPName] = hostCall{handler: tool.Handler, schema: schema}
				}
			}
			catalog = append(catalog, info)
		}
	}
	return catalog, calls
}

func resolveSchema(schema map[string]any) (*jsonschema.Resolved, error) {
	encoded, err := json.Marshal(schema)
	if err != nil {
		return nil, err
	}
	var decoded jsonschema.Schema
	if err = json.Unmarshal(encoded, &decoded); err != nil {
		return nil, err
	}
	return decoded.Resolve(nil)
}

// callHost runs a host tool the authority admitted. Arguments that do not
// match the tool's schema are an error of the call, said to the caller.
func (r *Relay) callHost(ctx context.Context, t ToolInfo, argsJSON []byte) (*sdktools.Result, error) {
	r.mu.Lock()
	call, ok := r.hostCalls[t.MCPName]
	r.mu.Unlock()
	if !ok {
		return nil, errors.New("host tool is no longer offered")
	}
	var instance any
	if err := json.Unmarshal(argsJSON, &instance); err != nil {
		return sdktools.ErrorResult("arguments must be a JSON object: %v", err), nil
	}
	if err := call.schema.Validate(instance); err != nil {
		return sdktools.ErrorResult("arguments do not match the tool's schema: %v", err), nil
	}
	//nolint:exhaustruct // A host tool runs in the host: it has no plugin request, connection or settings.
	return call.handler(&sdktypes.PluginContext{Context: ctx}, argsJSON)
}
