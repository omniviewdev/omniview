package mcprelay

import (
	"regexp"
	"sort"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/tools"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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
	connectionIDArg     = actions.MCPConnectionID
)

// mcpToolNamePattern is the go-sdk tool name charset.
var mcpToolNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

// toolKind says whose id rule names a tool. A descriptor is held to the rule of its own kind and never to the other: a host id is not a tool id, and a tool id is not a host id.
type toolKind int

const (
	// pluginTool is a tool of a plugin. Its id follows the tool id rule ([ident.ValidToolID]) and its MCP name is `<plugin>_<id>`.
	pluginTool toolKind = iota
	// hostTool is a tool of a host family. Its id is a host id, omniview/<area>.<verb>.v<major> ([ident.ParseHostActionID]), and its MCP name is omniview_<area>_<verb>.
	hostTool
)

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
	// nativeOperations are the operations of the host's own services that the handler of a host tool asks the boundary to admit for the session of its call (see [NativeReader]). Only the relay sets them.
	nativeOperations []string

	// These bind consent and dispatch to an admitted custom or host descriptor.
	descriptorDigest     string
	explicitConfirmation bool
	confirmation         *sdkaction.Confirmation
}

// hostAuthority identifies tools whose dispatch lane is owned by the host.
func (t ToolInfo) hostAuthority() bool {
	return t.BuiltIn || t.Resource != nil || t.Group != "" || t.Host
}

func (t ToolInfo) isResourceAction() bool {
	return t.Resource != nil && t.Resource.Operation == opResourceAction
}

func (t *ToolInfo) applyHints(hints actions.MCPHints) {
	t.ReadOnly = hints.ReadOnly
	t.Destructive = hints.Destructive
	t.Idempotent = hints.Idempotent
	t.OpenWorld = hints.OpenWorld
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
			if !actions.MCPEligible(&d) {
				continue
			}
			info := toolInfo(pluginID, pluginName, d, pluginTool)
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

// nameTool keeps a refused ID as <plugin>_<id> so a person can see which declaration is wrong.
func nameTool(pluginID, localID string, kind toolKind) (string, bool) {
	if kind == hostTool {
		if id, err := ident.ParseHostActionID(localID); err == nil {
			return id.MCPName(), true
		}
	}
	return pluginID + "_" + localID, kind == pluginTool && ident.ValidToolID(localID)
}

func validToolDescriptor(d sdkaction.Descriptor, kind toolKind, mcpName string) bool {
	if kind == hostTool {
		// The tool lane requires a local ID. Check the declared document
		// before substituting the shorter MCP name, which omits the major.
		size, err := sdkaction.DescriptorJSONSize(d)
		if err != nil || size > resourcev2.MaxDocumentBytes {
			return false
		}
		d.ID = mcpName
	}
	return sdktools.ValidateDescriptor(d) == nil
}

// toolInfo names one tool by the id rule of its kind and checks the rest of its descriptor. A refused id is [StatusInvalidName]. The digest is the one of the descriptor as declared.
func toolInfo(pluginID, pluginName string, d sdkaction.Descriptor, kind toolKind) ToolInfo {
	mcpName, named := nameTool(pluginID, d.ID, kind)
	info := ToolInfo{
		MCPName:         mcpName,
		PluginID:        pluginID,
		PluginName:      pluginName,
		Name:            d.ID,
		Title:           d.Label,
		Description:     d.Description,
		Scope:           string(d.Scope),
		ConnectionOwner: d.ConnectionOwner,
		Status:          StatusOK,
	}
	info.applyHints(actions.MCPHintsForDescriptor(&d))
	if !named || !mcpToolNamePattern.MatchString(info.MCPName) {
		info.Status = StatusInvalidName
		return info
	}
	if !validToolDescriptor(d, kind, mcpName) {
		info.Status = StatusInvalidSchema
		return info
	}
	digest, err := sdkaction.DescriptorDigest(d)
	if err != nil {
		info.Status = StatusInvalidSchema
		return info
	}
	schema, ok := actions.MCPObjectSchema(d.ParamsSchema)
	if !ok {
		info.Status = StatusInvalidSchema
		return info
	}
	if d.OutputSchema != nil {
		output, valid := actions.MCPObjectSchema(d.OutputSchema)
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
	info.explicitConfirmation = actions.DescriptorRequiresConfirmation(d)
	if d.Confirmation != nil {
		confirmation := *d.Confirmation
		info.confirmation = &confirmation
	}
	return info
}

func injectConnectionID(schema map[string]any, pluginID, pluginName string) bool {
	properties := map[string]any{}
	if existing, present := schema[schemaProperties]; present {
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
	if existing, present := schema[schemaRequired]; present {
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
		schemaType: schemaStringType,
		schemaDescription: "ID of the " + pluginName + " connection to target. Call " +
			pluginID + "_" + listConnectionsTool + " to list IDs.",
	}
	schema[schemaProperties] = properties

	schema[schemaRequired] = append(required, connectionIDArg)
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
			schemaType:                 schemaObjectType,
			schemaProperties:           map[string]any{},
			schemaAdditionalProperties: false,
		},
		BuiltIn: true,
		Status:  status,
	}
}
