package mcprelay

import (
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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
	// Group is the group of a grouped resource tool (resource_groups.go); empty for every other tool. Only the relay sets it.
	Group string
	// Host marks a tool of a host family (host_tools.go). Only the relay sets it.
	Host     bool
	Resource *ResourceBinding `json:"-"`
	// nativeOperations are set only by the relay, from the admitted host tool: the operations its call may ask the boundary to admit. The first is the one the call is recorded under.
	nativeOperations []string

	// actionPin is the descriptor of a connection or plugin action that the hub runs (agent_actions.go), as the relay's own
	// discovery read it: the call pins it, and the hub checks it against its own cache. Nil for every other tool. Only the relay sets it.
	actionPin *sdkaction.Descriptor

	// These bind consent and dispatch to an admitted action or host descriptor.
	descriptorDigest     string
	explicitConfirmation bool
	confirmation         *sdkaction.Confirmation
	// outputValidator is the compiled output schema of the admitted descriptor, made once with it and read by every reply of the tool. nil: the tool declares none.
	outputValidator *sdkaction.Validator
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

// nameTool keeps a refused ID as <plugin>_<id> so a person can see which declaration is wrong. The host's native delete is a host id, and no tool is made of it: the
// hub runs it, and a family that declared it would put a handler of its own under the delete's name. A plugin's tool is named when its tool id follows the rule
// ([ident.ValidToolID]). The host loads a plugin only when its id follows [ident.CheckPluginID], so <plugin>_<id> names one plugin and one tool; finalizeCatalog still
// refuses two tools of one name.
func nameTool(pluginID, localID string, kind toolKind) (string, bool) {
	if kind == hostTool && localID != actions.DeleteActionID {
		if id, err := ident.ParseHostActionID(localID); err == nil {
			return id.MCPName(), true
		}
	}
	return ident.MCPName(pluginID, localID), kind == pluginTool && ident.ValidToolID(localID)
}

// validAgentTool holds the descriptor of a tool to the rules that every tool an agent is offered meets: a unary action of plugin or connection scope that does not open a window,
// with no preview and nothing it follows, a schema for its parameters, and a document within [resourcev2.MaxDocumentBytes]. The id is held to the rule of the kind: a plugin's
// follows [ident.ValidToolID], and a host's is a host id ([ident.ParseHostActionID]), whose MCP name is a tool id by its own rule. The rules are the relay's own, written once, and
// they are the rules of a tool a plugin has already installed: the limits that the SDK keeps on the words an author writes (a label, a description) are not among them, so a
// plugin that is installed is never refused a tool for its text.
func validAgentTool(d sdkaction.Descriptor, kind toolKind) error {
	switch kind {
	case hostTool:
		if _, err := ident.ParseHostActionID(d.ID); err != nil {
			return errors.New("host tool ID must be a host action ID")
		}
	case pluginTool:
		if !ident.ValidToolID(d.ID) {
			return errors.New("tool ID must match " + ident.ToolIDPattern)
		}
	}
	if d.Scope != sdkaction.ScopePlugin && d.Scope != sdkaction.ScopeConnection {
		return errors.New("tool scope must be plugin or connection")
	}
	switch {
	case d.Streaming || d.Effect == sdkaction.EffectOpenUI:
		return errors.New("tools must be unary executable actions")
	case d.Preview != "":
		return errors.New("tools have no preview")
	case d.Follows != nil || d.MinIntervalMs != 0:
		return errors.New("tools have no follows")
	case d.ParamsSchema == nil:
		return errors.New("tool parameters require an explicit schema")
	}
	size, err := sdkaction.DescriptorJSONSize(d)
	if err != nil {
		return err
	}
	if size > resourcev2.MaxDocumentBytes {
		return errors.New("tool descriptor is over the document bound")
	}
	return nil
}

// toolInfo names one tool by the id rule of its kind and checks the rest of its descriptor. A refused id is [StatusInvalidName]. The digest is the one of the descriptor as declared.
func toolInfo(pluginID, pluginName string, d sdkaction.Descriptor, kind toolKind) ToolInfo {
	mcpName, named := nameTool(pluginID, d.ID, kind)
	title, description := d.Label, d.Description
	if kind == pluginTool {
		title, description = agentout.Inline(title, agentout.LabelBytes), agentout.Description(description)
	}
	info := ToolInfo{
		MCPName:         mcpName,
		PluginID:        pluginID,
		PluginName:      pluginName,
		Name:            d.ID,
		Title:           title,
		Description:     description,
		Scope:           string(d.Scope),
		ConnectionOwner: d.ConnectionOwner,
		Status:          StatusOK,
	}
	info.applyHints(actions.MCPHintsForDescriptor(&d))
	if !named || !ident.ValidMCPName(info.MCPName) {
		info.Status = StatusInvalidName
		return info
	}
	if validAgentTool(d, kind) != nil {
		info.Status = StatusInvalidSchema
		return info
	}
	// A caller sends the names and values of the input back: an action that has one that cannot be shown as it is has no
	// tool. A host's are its own.
	if kind == pluginTool && !actions.MCPShowableSchema(d.ParamsSchema) {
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
		if kind == pluginTool {
			actions.MCPCleanSchema(output)
		}
		info.OutputSchema = output
		validator, compileErr := sdkaction.CompileSchema(*d.OutputSchema)
		if compileErr != nil {
			info.Status = StatusInvalidSchema
			return info
		}
		info.outputValidator = validator
	}
	if kind == pluginTool {
		actions.MCPCleanSchema(schema)
	}
	if info.Scope == ScopeConnection && !injectConnectionID(schema, pluginID) {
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

func injectConnectionID(schema map[string]any, pluginID string) bool {
	properties := map[string]any{}
	if existing, present := schema[actions.SchemaKeyProperties]; present {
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
	if existing, present := schema[actions.SchemaKeyRequired]; present {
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
		actions.SchemaKeyType: actions.SchemaTypeString,
		actions.SchemaKeyDescription: "ID of the " + pluginID + " connection to target. Call " +
			ident.MCPName(pluginID, listConnectionsTool) + " to list IDs.",
	}
	schema[actions.SchemaKeyProperties] = properties

	schema[actions.SchemaKeyRequired] = append(required, connectionIDArg)
	return true
}

// listConnectionsInfo is the tool that lists a plugin's connections. A plugin has one only when the catalog holds a connection action of it or a grouped resource tool, so its id follows the rule.
// The host's sentences name a plugin by that id, which it checked, never by the name of the plugin's manifest; the title, which a person reads too, has the name, cleaned (see [titleName]).
func listConnectionsInfo(pluginID, pluginName string) ToolInfo {
	return ToolInfo{
		MCPName:    ident.MCPName(pluginID, listConnectionsTool),
		PluginID:   pluginID,
		PluginName: pluginName,
		Name:       listConnectionsTool,
		Title:      "List " + titleName(pluginID, pluginName) + " connections",
		Description: "List " + pluginID + " connections the AI tools may target, " +
			"with the tools enabled on each.",
		Scope:    ScopePlugin,
		ReadOnly: true,
		InputSchema: map[string]any{
			actions.SchemaKeyType:                 actions.SchemaTypeObject,
			actions.SchemaKeyProperties:           map[string]any{},
			actions.SchemaKeyAdditionalProperties: false,
		},
		BuiltIn: true,
		Status:  StatusOK,
	}
}
