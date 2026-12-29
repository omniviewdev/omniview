package mcprelay

import (
	"context"
	"crypto/sha256"
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
)

// A call of the catalog runs an entry by the tool that runs it today. The host writes the arguments of that tool from the
// entry and puts what the agent gave inside them, and the call is made by the one function of every call
// ([Relay.callTool]): what is refused, asked, recorded and audited is what a direct call of the tool is. This file reaches
// no provider, hub or host family itself.

const (
	argEntryID, argDigest = "id", "digest"
	argResourceType       = "resource_type"

	digestBytes = 2 * sha256.Size

	codeUseCall = "USE_CALL"

	catalogNoEntry          = codeNotFound + ": " + noteNoEntry
	catalogNoConnection     = codeNotFound + ": " + noteNoConnection
	catalogNotAllowed       = codeForbidden + ": " + noteNotAllowed
	catalogDescribeAgain    = codeDescriptorChanged + ": The entry changed since it was described. Describe it again."
	catalogUseCall          = codeUseCall + ": This entry is not a read. Call it with " + callToolName + "."
	catalogNeedsConnection  = actions.MCPConnectionID + " is required; call " + connectionsToolName
	catalogTakesNone        = codeInvalidRequest + ": this entry runs on no connection; leave connection_id out."
	catalogConnectionInside = codeInvalidRequest + ": arguments must not contain connection_id."
	callArgsRefused         = codeInvalidRequest + ": the arguments of the call cannot be read."
	// entryChanged is [targetChanged] as a call of the catalog says it.
	entryChanged = "The action or its target changed. If the call changes something, check the result. " +
		"Then search and describe it again before you retry."
)

// callCatalogTool is the listing of the call of any entry.
func callCatalogTool() *mcp.Tool {
	return entryCallTool(callToolName, "Call tool", false,
		"Run one entry that a search found; describe it first. It may change or delete things.")
}

// callReadCatalogTool is the listing of the call of an entry that only reads.
func callReadCatalogTool() *mcp.Tool {
	return entryCallTool(callReadToolName, "Call read tool", true,
		"Run one read that a search found. Describe it first.")
}

func entryCallTool(name, title string, reads bool, description string) *mcp.Tool {
	text := func(description string) map[string]any {
		return map[string]any{actions.SchemaKeyType: actions.SchemaTypeString, actions.SchemaKeyDescription: description}
	}
	return &mcp.Tool{
		Meta: nil, Title: "", Icons: nil, OutputSchema: nil, Name: name, Description: description,
		Annotations: &mcp.ToolAnnotations{
			Title: title, ReadOnlyHint: reads, IdempotentHint: reads, DestructiveHint: new(!reads), OpenWorldHint: new(true),
		},
		InputSchema: map[string]any{
			actions.SchemaKeyType: actions.SchemaTypeObject,
			actions.SchemaKeyProperties: map[string]any{
				argEntryID:              text("From the search."),
				argDigest:               text("From its description."),
				actions.MCPConnectionID: text("Leave out if the entry has one connection, or none."),
				argArguments: map[string]any{
					actions.SchemaKeyType:        actions.SchemaTypeObject,
					actions.SchemaKeyDescription: "Fits its input schema.",
				},
			},
			actions.SchemaKeyRequired:             []string{argEntryID, argDigest, argArguments},
			actions.SchemaKeyAdditionalProperties: false,
		},
	}
}

// entryCall is what a call of the catalog asks for.
type entryCall struct {
	ID           string `json:"id"`
	Digest       string `json:"digest"`
	ConnectionID string `json:"connection_id"`
	// Arguments is an object that the agent wrote. It is not decoded and encoded again.
	Arguments json.RawMessage `json:"arguments"`
}

// parseEntryCall reads the arguments of a call of the catalog. They are what a call of the tool itself takes, so they are
// bounded as a request is, and not as the arguments of the other tools of the catalog are.
func parseEntryCall(raw json.RawMessage) (entryCall, bool) {
	var out entryCall
	return out, decodeWithin(raw, &out, maxRequestBytes) &&
		out.ID != "" && len(out.ID) <= maxEntryIDBytes && len(out.Digest) == digestBytes &&
		len(out.ConnectionID) <= maxConnectionIDBytes && len(out.Arguments) > 0 && out.Arguments[0] == '{'
}

// resolvedCall is a call of the catalog as the call of the tool that runs its entry.
type resolvedCall struct {
	entry     *toolcatalog.Entry
	subject   *ToolInfo
	arguments json.RawMessage
}

// resolveCall judges a call and writes the arguments of the tool that runs its entry, or says why it is refused. A refusal
// of an entry that was found keeps its subject, so that it is audited as a refusal of that tool.
func resolveCall(
	snapshot toolcatalog.Snapshot, view *catalogAccess, asked *entryCall, readsOnly bool,
) (resolvedCall, string) {
	var out resolvedCall
	access := view.access()
	found, ok := toolcatalog.Find(snapshot, access, asked.ID)
	if !ok {
		return out, catalogNoEntry
	}
	out.entry = found.Entry
	out.subject = view.subject(out.entry) // Find saw the entry, so it has one.
	switch {
	case asked.Digest != out.entry.Digest:
		return out, catalogDescribeAgain
	case readsOnly && !runsAsRead(out.entry, out.subject):
		return out, catalogUseCall
	}
	none := out.entry.Lane == toolcatalog.LaneHost || out.entry.Lane == toolcatalog.LanePluginAction
	switch {
	case none && asked.ConnectionID != "":
		return out, catalogTakesNone
	case !none && asked.ConnectionID == "" && len(found.Connections) != 1:
		return out, catalogNeedsConnection
	}
	connection, known := entryConnection(snapshot.Inventory, access, found, asked.ConnectionID)
	if !known {
		if view.notAllowed(snapshot.Inventory, found.Entry, asked.ConnectionID) {
			return out, catalogNotAllowed
		}
		// A connection that the agent may not use and one that is not there are one answer.
		return out, catalogNoConnection
	}
	var refusal string
	out.arguments, refusal = subjectArguments(out.entry, connection, asked.Arguments)
	return out, refusal
}

// subjectArguments are the arguments of the tool that runs entry: the host writes every member of them, but for what is in
// given.
func subjectArguments(entry *toolcatalog.Entry, connection string, given json.RawMessage) (json.RawMessage, string) {
	var members map[string]json.RawMessage
	if json.Unmarshal(given, &members) != nil {
		return nil, callArgsRefused
	}
	if _, inside := members[actions.MCPConnectionID]; inside {
		return nil, catalogConnectionInside
	}
	var request any
	switch entry.Lane {
	case toolcatalog.LaneOp, toolcatalog.LaneAction:
		operation, language, action, _ := entryOperation(entry) // The subject is the group of a known operation.
		grouped := map[string]any{actions.MCPConnectionID: connection, groupOperationArg: operation.name, argArguments: given}
		if entry.Resource != nil {
			grouped[argResourceType] = entry.Resource.Type
		}
		if language != "" {
			grouped["language"] = language
		}
		if action != "" {
			grouped["action"] = action
		}
		request = grouped
	case toolcatalog.LaneConnectionAction:
		encoded, err := json.Marshal(connection)
		if err != nil {
			return nil, callArgsRefused
		}
		members[actions.MCPConnectionID] = encoded
		request = members
	case toolcatalog.LanePluginAction, toolcatalog.LaneHost:
		return given, ""
	}
	raw, err := json.Marshal(request)
	if err != nil {
		return nil, callArgsRefused
	}
	return raw, ""
}

// callEntryRead is the handler of [callReadToolName].
func (r *Relay) callEntryRead(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return r.callEntry(ctx, req, true)
}

// callAnyEntry is the handler of [callToolName].
func (r *Relay) callAnyEntry(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return r.callEntry(ctx, req, false)
}

func (r *Relay) callEntry(requestCtx context.Context, req *mcp.CallToolRequest, readsOnly bool) (*mcp.CallToolResult, error) {
	// The session of this request: a refusal of an entry is audited under it, and recent use is of its credential.
	ctx, err := r.authority.Session(requestCtx, req.Session)
	if err != nil {
		return errorResult(sessionUnavailable), nil
	}
	admitted, _ := ctx.Value(authorityContextKey{}).(*authorityCall)
	defer admitted.cancel()
	asked, ok := parseEntryCall(req.Params.Arguments)
	if !ok {
		return r.refusalResult(callArgsRefused), nil
	}
	view := r.catalogAccess()
	code, note := "", ""
	if asked.ConnectionID != "" {
		code, note = r.connect(requestCtx, ctx, req, view, pluginOf(asked.ID), asked.ConnectionID)
	}
	call, refusal := resolveCall(r.builder.Snapshot(), view, &asked, readsOnly)
	// Who holds what a call of this plugin runs on: itself, and each that it borrows from.
	holders := func() []string {
		plugin := pluginOf(asked.ID)
		return append(view.holders(plugin, func(string) bool { return true }), plugin)
	}
	switch {
	// A refusal of a connection that the host has not listed yet says only that it has not.
	case (refusal == catalogNoEntry || refusal == catalogNoConnection || refusal == catalogNeedsConnection) && r.stillReading(ctx, holders()...):
		refusal = refusalStillReading
	// A connection that was to be connected and is not ends the call, with the words of a search of it.
	case code != "" && (refusal == "" || refusal == catalogNoEntry):
		refusal = code + ": " + note
	case refusal == catalogNoEntry && asked.ConnectionID == "":
		if named, more := view.unconnected(r.builder.Snapshot().Inventory, pluginOf(asked.ID)); more || len(named) > 0 {
			refusal += " " + unconnectedNote(named, more)
		}
	}
	if refusal != "" {
		if call.subject != nil {
			r.authority.refuseTool(context.WithValue(ctx, calledAsKey{}, calledAs{
				name: "", connections: "", digest: "", entry: call.entry.ID, title: "",
			}), *call.subject)
		}
		return r.refusalResult(refusal), nil
	}
	// The id holds words of a plugin, so a refusal says it as data.
	result, err := r.callTool(requestCtx, req, *call.subject, call.arguments, calledAs{
		name: echoed(call.entry.Plugin, call.entry.ID), connections: connectionsToolName, digest: call.entry.Digest,
		entry: call.entry.ID, title: entryTitle(call.entry.Title, call.subject.PluginName),
	})
	if err == nil && result != nil && !result.IsError {
		recentOf(ctx).use(call.entry.ID)
	}
	return result, err
}
