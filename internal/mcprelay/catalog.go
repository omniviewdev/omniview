package mcprelay

import (
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

const (
	ScopePlugin     = "plugin"
	ScopeConnection = "connection"

	StatusOK            = "ok"
	StatusInvalidName   = "invalid-name"
	StatusInvalidSchema = "invalid-schema"
	StatusConflict      = "conflict"

	listConnectionsTool = "list_connections"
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
	// refusal is why [toolcatalog.Admit] refused the descriptor, for the log. Empty for a tool that it admitted.
	refusal string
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

	// offering is, for a host tool, the generation of the tool catalog from which its family has declared it as it is
	// (toolcatalog.Snapshot.Offered). A tool that was withdrawn and declared again is another tool to a consent and a call.
	offering uint64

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

// toolInfo is the tool that [toolcatalog.Admit] admits of a descriptor. A refused id is [StatusInvalidName], and any other refusal [StatusInvalidSchema]. The digest is the one of the descriptor as declared.
func toolInfo(pluginID, pluginName string, d sdkaction.Descriptor, kind toolcatalog.ToolKind) ToolInfo {
	admission, err := toolcatalog.Admit(pluginID, d, kind)
	title, description := d.Label, d.Description
	if kind == toolcatalog.PluginKind {
		title, description = agentout.Inline(title, agentout.LabelBytes), agentout.Description(description)
	}
	info := ToolInfo{
		MCPName:         admission.MCPName,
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
	// A refusal keeps the output that was projected before it, as sameTool compares it.
	info.OutputSchema, info.outputValidator = admission.OutputSchema, admission.Output
	switch {
	case errors.Is(err, toolcatalog.ErrToolName):
		info.Status, info.refusal = StatusInvalidName, "the id of a tool must match "+ident.ToolIDPattern
		if kind == toolcatalog.HostKind {
			info.refusal = "the id of a host tool must be omniview/<area>.<verb>.v<major>"
		}
		return info
	case err != nil:
		info.Status, info.refusal = StatusInvalidSchema, agentout.Inline(err.Error(), echoBytes)
		return info
	}
	if info.Scope == ScopeConnection {
		injectConnectionID(admission.InputSchema, pluginID)
	}
	info.InputSchema = admission.InputSchema
	info.descriptorDigest = admission.Digest
	info.explicitConfirmation = actions.DescriptorRequiresConfirmation(d)
	if d.Confirmation != nil {
		confirmation := *d.Confirmation
		info.confirmation = &confirmation
	}
	return info
}

// injectConnectionID adds the connection argument to the schema of an admitted connection tool, which [toolcatalog.Admit] found room for.
func injectConnectionID(schema map[string]any, pluginID string) {
	properties, _ := schema[actions.SchemaKeyProperties].(map[string]any)
	if properties == nil {
		properties = map[string]any{}
	}
	required, _ := schema[actions.SchemaKeyRequired].([]any)
	properties[actions.MCPConnectionID] = map[string]any{
		actions.SchemaKeyType: actions.SchemaTypeString,
		actions.SchemaKeyDescription: "ID of the " + pluginID + " connection to target. Call " +
			ident.MCPName(pluginID, listConnectionsTool) + " to list IDs.",
	}
	schema[actions.SchemaKeyProperties] = properties

	schema[actions.SchemaKeyRequired] = append(required, actions.MCPConnectionID)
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
