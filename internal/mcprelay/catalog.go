package mcprelay

import (
	"bytes"
	"encoding/json"
	"regexp"
	"sort"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/tools"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"
)

const (
	ScopePlugin     = "plugin"
	ScopeConnection = "connection"

	StatusOK            = "ok"
	StatusInvalidName   = "invalid-name"
	StatusInvalidSchema = "invalid-schema"
	StatusConflict      = "conflict"

	listConnectionsTool = "list_connections"
	connectionIDArg     = "connection_id"
)

// mcpToolNamePattern is the go-sdk tool name charset.
var mcpToolNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

// ToolInfo is one relay-visible tool after namespacing and schema injection.
type ToolInfo struct {
	MCPName         string
	PluginID        string
	PluginName      string
	Name            string
	Title           string
	Description     string
	Scope           string
	ConnectionOwner string
	ReadOnly        bool
	Destructive     bool
	Idempotent      bool
	OpenWorld       bool
	InputSchema     map[string]any
	OutputSchema    map[string]any
	BuiltIn         bool
	Status          string
	Generation      uint64
	// Group is the group of a grouped resource tool (resource_groups.go); empty for every other tool. Only the relay sets it.
	Group string
	// Host marks a tool of a host family (host_tools.go). Only the relay sets it.
	Host     bool
	Resource *ResourceBinding `json:"-"`

	// These bind consent and dispatch to an admitted custom or host descriptor.
	descriptorDigest     string
	explicitConfirmation bool
}

// hostAuthority identifies tools whose dispatch lane is owned by the host.
func (t ToolInfo) hostAuthority() bool {
	return t.BuiltIn || t.Resource != nil || t.Group != "" || t.Host
}

func (t ToolInfo) policyReadOnly() bool {
	// An action's effect is provider metadata, even when its lane is hosted.
	return t.hostAuthority() && !t.isResourceAction() && t.ReadOnly
}

func (t ToolInfo) isResourceAction() bool {
	return t.Resource != nil && t.Resource.Operation == opResourceAction
}

func agentEligible(d sdkaction.Descriptor) bool {
	// MCP only consumes finite results.
	return !d.Streaming && d.AgentEligible()
}

func descriptorConfirmation(d *sdkaction.Descriptor) bool {
	return d != nil && (d.Confirmation != nil || d.Effect == sdkaction.EffectDestructive)
}

func (t *ToolInfo) applyHints(d sdkaction.Descriptor) {
	t.ReadOnly = d.Effect == sdkaction.EffectRead
	t.Destructive = d.Effect == sdkaction.EffectDestructive
	t.Idempotent = d.Idempotent
	t.OpenWorld = d.OpenWorld
}

// BuildCatalog namespaces eligible plugin tools, injects connection_id into
// connection-scoped schemas and adds one list_connections tool per plugin
// with connection-scoped tools. The result is sorted by plugin, then name.
func BuildCatalog(all map[string]tools.PluginTools) []ToolInfo {
	pluginIDs := make([]string, 0, len(all))
	for id := range all {
		pluginIDs = append(pluginIDs, id)
	}
	sort.Strings(pluginIDs)

	var catalog []ToolInfo
	seen := map[string]int{}
	for _, pluginID := range pluginIDs {
		entry := all[pluginID]
		pluginName := entry.Meta.Name
		if pluginName == "" {
			pluginName = pluginID
		}
		descriptors := append([]sdkaction.Descriptor(nil), entry.Tools...)
		sort.SliceStable(descriptors, func(i, j int) bool { return descriptors[i].ID < descriptors[j].ID })

		var infos []ToolInfo
		hasConnectionScoped := false
		for _, d := range descriptors {
			if !agentEligible(d) {
				continue
			}
			info := toolInfo(pluginID, pluginName, d)
			info.Generation = entry.Generation
			if info.Scope == ScopeConnection && info.Status == StatusOK {
				hasConnectionScoped = true
			}
			infos = append(infos, info)
		}
		if hasConnectionScoped {
			infos = append([]ToolInfo{listConnectionsInfo(pluginID, pluginName)}, infos...)
		}
		for _, info := range infos {
			if info.Status == StatusOK {
				if previous, exists := seen[info.MCPName]; exists {
					if info.BuiltIn && !catalog[previous].BuiltIn {
						catalog[previous].Status = StatusConflict
						seen[info.MCPName] = len(catalog)
					} else {
						info.Status = StatusConflict
					}
				} else {
					seen[info.MCPName] = len(catalog)
				}
			}
			catalog = append(catalog, info)
		}
	}
	return catalog
}

func toolInfo(pluginID, pluginName string, d sdkaction.Descriptor) ToolInfo {
	info := ToolInfo{
		MCPName:         pluginID + "_" + d.ID,
		PluginID:        pluginID,
		PluginName:      pluginName,
		Name:            d.ID,
		Title:           d.Label,
		Description:     d.Description,
		Scope:           string(d.Scope),
		ConnectionOwner: d.ConnectionOwner,
		Status:          StatusOK,
	}
	info.applyHints(d)
	if !mcpToolNamePattern.MatchString(info.MCPName) {
		info.Status = StatusInvalidName
		return info
	}
	if err := sdktools.ValidateDescriptor(d); err != nil {
		info.Status = StatusInvalidSchema
		return info
	}
	digest, err := sdkaction.DescriptorDigest(d)
	if err != nil {
		info.Status = StatusInvalidSchema
		return info
	}
	schema, ok := objectSchema(d.ParamsSchema)
	if !ok {
		info.Status = StatusInvalidSchema
		return info
	}
	if d.OutputSchema != nil {
		output, valid := objectSchema(d.OutputSchema)
		if !valid {
			info.Status = StatusInvalidSchema
			return info
		}
		info.OutputSchema = output
	}
	if info.Scope == ScopeConnection && !injectConnectionID(schema, pluginID, pluginName) {
		info.Status = StatusInvalidSchema
		return info
	}
	info.InputSchema = schema
	info.descriptorDigest = digest
	info.explicitConfirmation = descriptorConfirmation(&d)
	return info
}

func objectSchema(schema *sdkaction.Schema) (map[string]any, bool) {
	raw, err := json.Marshal(schema)
	if err != nil {
		return nil, false
	}
	var projected map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&projected) != nil || !mcpSchemaNumbersSupported(projected) {
		return nil, false
	}
	return projected, true
}

// MCP's registration decoder uses float64 internally. Reject numeric overflow
// before registration, but retain json.Number for exact schema publication.
func mcpSchemaNumbersSupported(value any) bool {
	switch value := value.(type) {
	case json.Number:
		_, err := value.Float64()
		return err == nil
	case map[string]any:
		for _, child := range value {
			if !mcpSchemaNumbersSupported(child) {
				return false
			}
		}
	case []any:
		for _, child := range value {
			if !mcpSchemaNumbersSupported(child) {
				return false
			}
		}
	}
	return true
}

func injectConnectionID(schema map[string]any, pluginID, pluginName string) bool {
	properties := map[string]any{}
	if existing, present := schema["properties"]; present {
		var ok bool
		properties, ok = existing.(map[string]any)
		if !ok || properties == nil {
			return false
		}
	}
	if _, present := properties[connectionIDArg]; present {
		return false
	}
	required := []any{}
	if existing, present := schema["required"]; present {
		var ok bool
		required, ok = existing.([]any)
		if !ok {
			return false
		}
		for _, value := range required {
			name, ok := value.(string)
			if !ok || name == connectionIDArg {
				return false
			}
		}
	}
	properties[connectionIDArg] = map[string]any{
		"type": "string",
		"description": "ID of the " + pluginName + " connection to target. Call " +
			pluginID + "_" + listConnectionsTool + " to list IDs.",
	}
	schema["properties"] = properties

	schema["required"] = append(required, connectionIDArg)
	return true
}

func listConnectionsInfo(pluginID, pluginName string) ToolInfo {
	status := StatusOK
	if !mcpToolNamePattern.MatchString(pluginID + "_" + listConnectionsTool) {
		status = StatusInvalidName
	}
	return ToolInfo{
		MCPName:    pluginID + "_" + listConnectionsTool,
		PluginID:   pluginID,
		PluginName: pluginName,
		Name:       listConnectionsTool,
		Title:      "List " + pluginName + " connections",
		Description: "List " + pluginName + " connections the AI tools may target, " +
			"with the tools enabled on each.",
		Scope:    ScopePlugin,
		ReadOnly: true,
		InputSchema: map[string]any{
			"type":                 "object",
			"properties":           map[string]any{},
			"additionalProperties": false,
		},
		BuiltIn: true,
		Status:  status,
	}
}
