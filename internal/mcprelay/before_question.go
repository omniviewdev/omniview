package mcprelay

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// cannotRun is the refusal of a call whose arguments are wrong, and nil for one that may run. It is asked before a person is, so that nobody decides about a call that
// can do nothing. It decides nothing else: the arguments are checked again, against what the plugin offers then, when the call begins.
func (r *Relay) cannotRun(tool ToolInfo, args []byte) *mcp.CallToolResult {
	switch {
	case tool.Group != "":
		if err := groupCannotRun(tool, args); err != nil {
			return r.refusalResult(err.Error())
		}
	case tool.Host:
		r.mu.Lock()
		call, ok := r.hostCalls[tool.MCPName]
		r.mu.Unlock()
		if ok && call.digest == tool.descriptorDigest && !validHostToolJSON(call.input, args) {
			return r.refusalResult(toolShapeRefused)
		}
	case tool.actionPin != nil:
		if err := pluginToolCannotRun(tool, args); err != nil {
			return r.refusalResult(err.Error())
		}
	}
	return nil
}

// pluginToolCannotRun asks what the hub asks of the input of an action.
func pluginToolCannotRun(tool ToolInfo, args []byte) error {
	input, err := resourcev2.JSONToValue(args)
	if err == nil && resourcev2.ValidateActionInput(*tool.actionPin, input) == nil {
		return nil
	}
	var schema jsonschema.Schema
	var sent map[string]any
	encoded, err := json.Marshal(tool.actionPin.ParamsSchema)
	if err != nil || json.Unmarshal(encoded, &schema) != nil || json.Unmarshal(args, &sent) != nil {
		return errors.New(toolShapeRefused)
	}
	return shapeRefusal(tool.PluginID, toolShapeRefused, &schema, sent)
}

// groupCannotRun looks at the text of a call of a grouped tool. Its arguments are checked against what the plugin offers once its connection is up, before the question about
// the change itself.
func groupCannotRun(tool ToolInfo, args []byte) error {
	op, err := resourceGroupSelectedOperation(tool.Group, args)
	if err != nil {
		return err
	}
	_, err = parseResourceGroupArguments(op, args)
	return err
}

// needsPerson is why the connection of a grouped call is not started for an agent until a person has done something about it, such as a sign-in.
// Their yes to the call would do nothing.
func (r *Relay) needsPerson(ctx context.Context, tool ToolInfo, attempt *agentAttempt) error {
	starts, ok := r.connections.(interface {
		AgentStartRefused(ctx context.Context, pluginID, connectionID string) error
	})
	if !ok || tool.Group == "" || attempt.connection == nil {
		return nil
	}
	return starts.AgentStartRefused(ctx, tool.PluginID, attempt.connection.ID)
}

// goesOn has a call of a grouped tool look for its change without a question where its connection is up: that question is about starting it. The change is asked about as ever.
// The catalog has no other question, so where a person wants to be asked about it, this is the one.
func (r *Relay) goesOn(ctx context.Context, tool ToolInfo, attempt *agentAttempt, args []byte) bool {
	if tool.Group == "" || attempt.connection == nil {
		return false
	}
	op, err := resourceGroupSelectedOperation(tool.Group, args)
	if err != nil || op.operation == opResourceCatalog || !slices.Contains(r.readyConnections(ctx, tool.PluginID), attempt.connection.ID) || !r.authority.goOn(ctx) {
		return false
	}
	attempt.up = true
	// Nothing is known of its change yet, so it has no row until then.
	attempt.unresolved = !tool.ReadOnly
	return true
}
