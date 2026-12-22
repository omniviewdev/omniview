package toolcatalog

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ToolKind says whose id rule names a tool. A descriptor is held to the rule of its own kind and never to the other: a host id is not a tool id, and a tool id is not a host id.
type ToolKind int

const (
	// PluginKind is a tool of a plugin. Its id follows the tool id rule ([ident.ValidToolID]) and its MCP name is `<plugin>_<id>`.
	PluginKind ToolKind = iota
	// HostKind is a tool of a host family. Its id is a host id, omniview/<area>.<verb>.v<major> ([ident.ParseHostActionID]), and its MCP name is omniview_<area>_<verb>.
	HostKind
)

const (
	// HostDeleteID is the id of the host's native delete. The hub runs it, and no tool is made of it: a family that
	// declared it would put a handler of its own under the delete's name.
	HostDeleteID = "omniview/resource.delete.v1"
	// ConnectionIDArgument is the argument that names the connection of a tool. The host alone adds it to a schema.
	ConnectionIDArgument = "connection_id"
)

// ErrToolName is the refusal of a tool that has no valid MCP name. Every other refusal is of its descriptor.
var ErrToolName = errors.New("tool id does not give a tool name")

// Admission is what [Admit] made of a descriptor. A refusal keeps the name and what was projected before the rule that
// refused it: the output schema and its validator.
type Admission struct {
	// MCPName is set on a refused tool too: a person sees under it which declaration is wrong.
	MCPName string
	// Digest is the digest of an admitted descriptor.
	Digest string
	// InputSchema and OutputSchema are the schemas as MCP reads them, owned by the caller. OutputSchema is nil for a tool
	// that declares none.
	InputSchema  map[string]any
	OutputSchema map[string]any
	// Output validates an answer against the declared output schema.
	Output *sdkaction.Validator
}

// Admit holds a descriptor to the rules that every tool an agent is offered meets: a name of its kind; a unary action of
// plugin or connection scope that does not open a window, with no preview and nothing it follows; a schema for its
// parameters that MCP can read, with no connection_id of its own on a connection tool; and a document within
// [resourcev2.MaxDocumentBytes]. A plugin's tool also has no input name or value that cannot be shown as it is
// ([ShowableSchema]), and the descriptions of its schemas are cleaned ([CleanSchema]). They are the rules of a tool a plugin has already installed: the limits that the SDK
// keeps on the words an author writes are not among them, so an installed plugin is never refused a tool for its text.
// Two tools of one name are a matter of the whole set, which the caller resolves.
func Admit(pluginID string, d sdkaction.Descriptor, kind ToolKind) (Admission, error) {
	var a Admission
	name, named := toolName(pluginID, d.ID, kind)
	a.MCPName = name
	if !named || !ident.ValidMCPName(name) {
		return a, ErrToolName
	}
	if err := admitShape(&d); err != nil {
		return a, err
	}
	// A caller sends the names and values of the input back: an action that has one that cannot be shown as it is has no
	// tool. A host's are its own.
	if kind == PluginKind && !ShowableSchema(d.ParamsSchema) {
		return a, errors.New("tool parameters have a name or a value that cannot be shown")
	}
	digest, err := sdkaction.DescriptorDigest(d)
	if err != nil {
		return a, err
	}
	input, ok := ObjectSchema(d.ParamsSchema)
	if !ok {
		return a, errors.New("tool parameters cannot be read by MCP")
	}
	if d.OutputSchema != nil {
		output, valid := ObjectSchema(d.OutputSchema)
		if !valid {
			return a, errors.New("tool output cannot be read by MCP")
		}
		if kind == PluginKind {
			CleanSchema(output)
		}
		a.OutputSchema = output
		validator, compileErr := sdkaction.CompileSchema(*d.OutputSchema)
		if compileErr != nil {
			return a, compileErr
		}
		a.Output = validator
	}
	if kind == PluginKind {
		CleanSchema(input)
	}
	if d.Scope == sdkaction.ScopeConnection && !takesConnectionID(input) {
		return a, errors.New("tool parameters leave no room for the connection id")
	}
	a.Digest, a.InputSchema = digest, input
	return a, nil
}

// toolName keeps a refused ID as <plugin>_<id> so a person can see which declaration is wrong. The host's native delete is a
// host id, and no tool is made of it. A plugin's tool is named when its tool id follows the rule ([ident.ValidToolID]). The
// host loads a plugin only when its id follows [ident.CheckPluginID], so <plugin>_<id> names one plugin and one tool.
func toolName(pluginID, localID string, kind ToolKind) (string, bool) {
	if kind == HostKind && localID != HostDeleteID {
		if id, err := ident.ParseHostActionID(localID); err == nil {
			return id.MCPName(), true
		}
	}
	return ident.MCPName(pluginID, localID), kind == PluginKind && ident.ValidToolID(localID)
}

// admitShape holds the descriptor to the shape of a tool. The id is [toolName]'s to judge.
func admitShape(d *sdkaction.Descriptor) error {
	switch {
	case d.Scope != sdkaction.ScopePlugin && d.Scope != sdkaction.ScopeConnection:
		return errors.New("tool scope must be plugin or connection")
	case d.Streaming || d.Effect == sdkaction.EffectOpenUI:
		return errors.New("tools must be unary executable actions")
	case d.Preview != "":
		return errors.New("tools have no preview")
	case d.Follows != nil || d.MinIntervalMs != 0:
		return errors.New("tools have no follows")
	case d.ParamsSchema == nil:
		return errors.New("tool parameters require an explicit schema")
	}
	size, err := sdkaction.DescriptorJSONSize(*d)
	if err != nil {
		return err
	}
	if size > resourcev2.MaxDocumentBytes {
		return errors.New("tool descriptor is over the document bound")
	}
	return nil
}

// takesConnectionID says that the host can add the connection id to the schema.
func takesConnectionID(schema map[string]any) bool {
	if existing, present := schema["properties"]; present {
		properties, ok := existing.(map[string]any)
		if !ok || properties == nil {
			return false
		}
		if _, declared := properties[ConnectionIDArgument]; declared {
			return false
		}
	}
	existing, present := schema["required"]
	if !present {
		return true
	}
	required, ok := existing.([]any)
	return ok && !slices.ContainsFunc(required, func(value any) bool {
		name, isName := value.(string)
		return !isName || name == ConnectionIDArgument
	})
}

// ObjectSchema projects an admitted plain-JSON SDK tool schema. It retains
// exact numbers while refusing values that MCP's registration decoder cannot read.
func ObjectSchema(schema *sdkaction.Schema) (map[string]any, bool) {
	raw, err := json.Marshal(boundedSchema(schema))
	if err != nil {
		return nil, false
	}
	var projected map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&projected) != nil || !schemaNumbersSupported(projected) {
		return nil, false
	}
	return projected, true
}

func schemaNumbersSupported(value any) bool {
	switch value := value.(type) {
	case json.Number:
		_, err := value.Float64()
		return err == nil
	case map[string]any:
		for _, child := range value {
			if !schemaNumbersSupported(child) {
				return false
			}
		}
	case []any:
		for _, child := range value {
			if !schemaNumbersSupported(child) {
				return false
			}
		}
	}
	return true
}

// AgentView is the descriptor of a connection or plugin action as an agent is offered it. An agent runs an action once, as
// a call: what only a window uses (that the answer follows records, how often, a dry run) is not part of the tool, and an
// action that declares it is offered all the same. The answer of a hub action is a tagged value, which no output schema of
// the descriptor describes, so none is advertised. The view shares the schemas of d and changes neither.
func AgentView(d sdkaction.Descriptor) sdkaction.Descriptor {
	d.Follows, d.MinIntervalMs, d.Preview, d.OutputSchema = nil, 0, "", nil
	return d
}

// hostLocalName is the id of a host tool without the host's prefix.
func hostLocalName(id string) string { return strings.TrimPrefix(id, ident.HostPlugin+"/") }
