package mcprelay

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A description says what a call of each entry takes. It runs nothing and asks nobody. The schema of a hub action and of a
// host tool is the published tool's; the one of a resource entry is read from the live catalog of one connection, once for
// the entries of one connection and type, under an admission of its own (authority_describe.go). No schema is kept.

// The tools of the catalog that run an entry: the one for reads where the host itself classifies the call as a read.
const (
	callToolName     = "omniview_tools_call"
	callReadToolName = "omniview_tools_call_read"
)

const (
	maxDescribedEntries = 5
	maxEntryIDBytes     = 300

	argIDs         = "ids"
	argArguments   = "arguments"
	schemaMaxItems = "maxItems"
	schemaMinItems = "minItems"
	// operationNativeQuery is the operation of the read group that runs a query in a language.
	operationNativeQuery = "native_query"

	// What an entry that is not described says, beside the codes of a tool's refusal.
	codeNotConnected      = "NOT_CONNECTED"
	codeDescriptorChanged = "DESCRIPTOR_CHANGED"
	codeResourceLimit     = "RESOURCE_LIMIT"

	noteNoEntry           = "No entry has this id. Search again."
	noteNotConnected      = "Give the id of a connection of this plugin that omniview_connections lists, or connect one."
	noteNoConnection      = "No connection of this plugin has this id. Give one that omniview_connections lists."
	noteNotAllowed        = "This is not allowed on that connection."
	noteDescriptorChanged = "The action changed since it was listed. Search again."
	noteNotServed         = "The connection does not serve this operation now. Search again."
	noteUnread            = "The plugin could not be read. Describe it again."
	noteDescribeAlone     = "The schema does not fit this reply. Describe it alone."
	noteSchemaTooLarge    = "The schema is larger than a reply may be."
	noteNeedsYes          = "Looking at this needs the person's yes, which was not given."
	askFewerEntries       = "Describe fewer entries."
	describeArgsRefused   = codeInvalidRequest + ": the arguments of the description cannot be read."
)

// describeCatalogTool is the listing of the description.
func describeCatalogTool() *mcp.Tool {
	text := func(description string) map[string]any {
		return map[string]any{actions.SchemaKeyType: actions.SchemaTypeString, actions.SchemaKeyDescription: description}
	}
	return &mcp.Tool{
		Meta: nil, Title: "", Icons: nil, OutputSchema: nil, Name: describeToolName,
		Description: "Get the input schema of up to 5 entries that a search found, and which tool calls each. " +
			"Nothing is run; the person may be asked first. " + pluginWordsAreData,
		Annotations: &mcp.ToolAnnotations{
			Title: "Describe tools", ReadOnlyHint: true, IdempotentHint: true, DestructiveHint: new(false), OpenWorldHint: new(false),
		},
		InputSchema: map[string]any{
			actions.SchemaKeyType: actions.SchemaTypeObject,
			actions.SchemaKeyProperties: map[string]any{
				argIDs: map[string]any{
					actions.SchemaKeyType: "array", schemaMinItems: 1, schemaMaxItems: maxDescribedEntries,
					"items":                      map[string]any{actions.SchemaKeyType: actions.SchemaTypeString},
					actions.SchemaKeyDescription: "From the search.",
				},
				actions.MCPConnectionID: text("Read its schemas; it is started if down."),
			},
			actions.SchemaKeyRequired:             []string{argIDs},
			actions.SchemaKeyAdditionalProperties: false,
		},
	}
}

type describeArguments struct {
	IDs          []string `json:"ids"`
	ConnectionID string   `json:"connection_id"`
}

func (a *describeArguments) bounded() bool {
	return len(a.IDs) >= 1 && len(a.IDs) <= maxDescribedEntries && len(a.ConnectionID) <= maxConnectionIDBytes &&
		!slices.ContainsFunc(a.IDs, func(id string) bool { return id == "" || len(id) > maxEntryIDBytes })
}

// describedEntry is what an agent reads of one entry. It holds no entry and no tool.
type describedEntry struct {
	ID      string           `json:"id"`
	Title   string           `json:"title,omitempty"`
	Summary string           `json:"summary,omitempty"`
	Plugin  string           `json:"plugin,omitempty"`
	Kind    string           `json:"kind,omitempty"`
	Effect  sdkaction.Effect `json:"effect,omitempty"`
	Digest  string           `json:"digest,omitempty"`
	Call    string           `json:"call,omitempty"`
	// Connection is the one that the schema and asks_person are of.
	Connection      string   `json:"connection,omitempty"`
	Connections     []string `json:"connections,omitempty"`
	ConnectionCount int      `json:"connection_count,omitempty"`
	AsksPerson      *bool    `json:"asks_person,omitempty"`
	InputSchema     any      `json:"input_schema,omitempty"`
	OutputSchema    any      `json:"output_schema,omitempty"`
	Error           string   `json:"error,omitempty"`
	Note            string   `json:"note,omitempty"`
}

func (d *describedEntry) refuse(code, note string) { d.Error, d.Note = code, note }

// unapproved leaves of d the id that was asked for and why nothing is said of it: what the entry is, is what its plugin's
// discover tool gives, and that was not approved.
func (d *describedEntry) unapproved() {
	*d = describedEntry{ID: d.ID, Error: codeForbidden, Note: noteNeedsYes} //nolint:exhaustruct // Nothing else is said.
}

type describeReply struct {
	Entries []describedEntry `json:"entries"`
}

// liveKey is one read of a live catalog: of a type of a connection, or, with no type, of the connection's scope values.
type liveKey struct{ plugin, connection, resourceType string }

// liveRead is one such read and the entries that are described from it.
type liveRead struct {
	key liveKey
	// tools run the entries: the admission needs each of them on for the connection.
	tools   []ToolInfo
	entries []liveEntry
}

type liveEntry struct {
	at    int // its place in the reply
	entry *toolcatalog.Entry
	tool  ToolInfo
}

// runsAsRead says whether the call of entry, which subject runs, is one for the tool that runs reads alone.
func runsAsRead(entry *toolcatalog.Entry, subject *ToolInfo) bool {
	return entry.TrustedRead && subject.agentPolicy().TrustedReadOnly()
}

// describeCatalog is the handler of [describeToolName].
func (r *Relay) describeCatalog(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return r.catalogRead(ctx, req.Session, describeOperation, describeToolName, func(agent, read context.Context, call BoundRead) (*mcp.CallToolResult, error) {
		var args describeArguments
		if !decodeArguments(req.Params.Arguments, &args) || !args.bounded() {
			return errorResult(describeArgsRefused), errArgumentsRefused
		}
		view := r.catalogAccess()
		failed := r.connectFor(ctx, agent, req, view, args.IDs, args.ConnectionID)
		reply, reads := describeFound(r.builder.Snapshot(), view, &args)
		explainMissing(r.builder.Snapshot().Inventory, view, &args, failed, reply.Entries)
		reads = unstarted(reads, failed, args.ConnectionID, reply.Entries)
		// Every question comes before every read, so that nothing is started or read without the yes that it needs.
		reads = r.approvedReads(ctx, req, view, reads, reply.Entries)
		r.describeReads(agent, read, view, reads, args.ConnectionID != "", reply.Entries)
		frame := newReplyFrame(read, ident.HostPlugin, kindTools, "")
		frame.size, frame.declarations, frame.identifies, frame.textOnly = call.Budget().ResponseBytes, true, describeIdentifier, true
		return describedResult(&reply, frame)
	})
}

// approvedReads are the reads that may be made. Where the person is asked before the discover tool of a plugin looks at a
// connection, they are asked here, once for that connection, and an entry that they did not say yes to is not read.
func (r *Relay) approvedReads(
	ctx context.Context, req *mcp.CallToolRequest, view *catalogAccess, reads []liveRead, out []describedEntry,
) []liveRead {
	approved := reads[:0]
	for _, live := range reads {
		if !r.ask(ctx, req, view, sayGate{plugin: live.key.plugin, connection: live.key.connection}) {
			for _, described := range live.entries {
				out[described.at].unapproved()
			}
			continue
		}
		approved = append(approved, live)
	}
	return approved
}

// describeReads reads each live catalog, under one limit for all of them, and starts each named connection once.
func (r *Relay) describeReads(
	agent, read context.Context, view *catalogAccess, reads []liveRead, named bool, out []describedEntry,
) {
	agent, cancel := context.WithTimeout(agent, r.readTimeout)
	defer cancel()
	var started []liveKey
	for i := range reads {
		// A policy that moved since the description began, as while a question was open, may ask a person about a
		// connection that was not asked about: nothing more is started or read, and the reply is dropped.
		if read.Err() != nil {
			return
		}
		connection := liveKey{plugin: reads[i].key.plugin, connection: reads[i].key.connection, resourceType: ""}
		start := named && !slices.Contains(started, connection)
		if start {
			started = append(started, connection)
		}
		r.describeLive(agent, read, view, &reads[i], start, out)
	}
}

// declaredSchemas redacts the schemas of the entries as declarations, apart from the rest of the reply: what a plugin wrote
// in a schema under the name of an id of the reply is not one.
func declaredSchemas(reply *describeReply) error {
	redacted := func(schema *any) error {
		if *schema == nil {
			return nil
		}
		var buf bytes.Buffer
		if err := encodeJSON(&buf, *schema); err != nil {
			return err
		}
		*schema = json.RawMessage(agentout.RedactListing(buf.Bytes(), true, catalogIdentifier, nil))
		return nil
	}
	for i := range reply.Entries {
		if err := cmp.Or(redacted(&reply.Entries[i].InputSchema), redacted(&reply.Entries[i].OutputSchema)); err != nil {
			return err
		}
	}
	return nil
}

// describeIdentifier says whether a string of a description is one that a caller sends back.
func describeIdentifier(member, value string) bool {
	switch member {
	case "id", argPlugin, "digest", "connection", "connections":
		return agentout.ShownAsIs(value, agentout.DescriptionBytes)
	}
	return catalogIdentifier(member, value)
}

// describeFound is what the catalog says of each entry that args names, and the live reads that the schemas of the
// resource entries still need.
func describeFound(snapshot toolcatalog.Snapshot, view *catalogAccess, args *describeArguments) (describeReply, []liveRead) {
	access := view.access()
	reply := describeReply{Entries: make([]describedEntry, len(args.IDs))}
	var reads []liveRead
	for i, id := range args.IDs {
		out := &reply.Entries[i]
		out.ID = id
		found, ok := toolcatalog.Find(snapshot, access, id)
		if !ok {
			out.refuse(codeNotFound, noteNoEntry)
			continue
		}
		entry := found.Entry
		subject := view.subject(entry) // Find saw the entry, so it has one.
		out.say(found, subject)
		connection, known := entryConnection(snapshot.Inventory, access, found, args.ConnectionID)
		if !known {
			// A connection that the agent may not use and one that is not there are one answer.
			if view.notAllowed(snapshot.Inventory, entry, args.ConnectionID) {
				out.refuse(codeForbidden, noteNotAllowed)
			} else {
				out.refuse(codeNotFound, noteNoConnection)
			}
			continue
		}
		switch {
		case entry.Lane != toolcatalog.LaneOp && entry.Lane != toolcatalog.LaneAction:
			out.InputSchema = withoutConnection(subject.InputSchema)
			if entry.Lane == toolcatalog.LaneHost && subject.OutputSchema != nil {
				out.OutputSchema = subject.OutputSchema
			}
			out.Connection = connection
			out.AsksPerson = new(view.cfg.Confirm(entry.Plugin, connection, *subject))
		case connection == "":
			out.refuse(codeNotConnected, noteNotConnected)
		default:
			reads = readFor(reads, i, entry, *subject, connection)
		}
	}
	return reply, reads
}

// connectFor connects the connection that a description names, for each plugin that an id of it is of, and answers by
// plugin why one is not up.
func (r *Relay) connectFor(
	ctx, agent context.Context, req *mcp.CallToolRequest, view *catalogAccess, ids []string, connection string,
) map[string]describedEntry {
	failed := map[string]describedEntry{}
	if connection == "" {
		return failed
	}
	for i, id := range ids {
		plugin := pluginOf(id)
		if slices.ContainsFunc(ids[:i], func(before string) bool { return pluginOf(before) == plugin }) {
			continue
		}
		if code, note := r.connect(ctx, agent, req, view, plugin, connection); code != "" {
			failed[plugin] = describedEntry{Error: code, Note: note} //nolint:exhaustruct // Why it is not there.
		}
	}
	return failed
}

// explainMissing says of an id that no entry was found for why that may be so: its connection could not be started, or a
// connection of its plugin is not connected and none was named. Neither says whether there is such an entry.
func explainMissing(
	inventory toolcatalog.Inventory, view *catalogAccess, args *describeArguments,
	failed map[string]describedEntry, out []describedEntry,
) {
	for i := range out {
		if out[i].Error != codeNotFound || out[i].Note != noteNoEntry {
			continue
		}
		plugin := pluginOf(out[i].ID)
		if why, ok := failed[plugin]; ok {
			out[i].refuse(why.Error, why.Note)
			continue
		}
		if named, more := view.unconnected(inventory, plugin); args.ConnectionID == "" && (more || len(named) > 0) {
			out[i].Note += " " + unconnectedNote(named, more)
		}
	}
}

// unstarted leaves out the reads of the connection that was named where it could not be started, and says so of their
// entries: it is not tried again, and every tool of the catalog says the same of it.
func unstarted(reads []liveRead, failed map[string]describedEntry, connection string, out []describedEntry) []liveRead {
	return slices.DeleteFunc(reads, func(live liveRead) bool {
		why, ok := failed[live.key.plugin]
		if !ok || why.Error != codeNotConnected || live.key.connection != connection {
			return false
		}
		for _, described := range live.entries {
			out[described.at].refuse(why.Error, why.Note)
		}
		return true
	})
}

// notAllowed says whether connection is one of entry's that the agent sees in the list of connections, and on which entry
// may not run. One that the list does not give is as one that is not there.
func (a *catalogAccess) notAllowed(inventory toolcatalog.Inventory, entry *toolcatalog.Entry, connection string) bool {
	if connection == "" || !listedFor(inventory, entry, connection) || !a.name(entry.Plugin, entry.Owner, connection).named {
		return false
	}
	route := connectionTools{plugin: entry.Plugin, owner: entry.Owner}
	return len(a.allowedOn(route, connection, a.connectionRoutes(entry.Plugin)[route])) > 0
}

// say writes what the entry says of itself, the tool that calls it and the connections it runs on.
func (d *describedEntry) say(found toolcatalog.Found, subject *ToolInfo) {
	entry := found.Entry
	d.Title, d.Summary, d.Plugin, d.Effect, d.Digest = entry.Title, entry.Summary, entry.Plugin, entry.Effect, entry.Digest
	if entry.Resource != nil {
		d.Kind = entry.Resource.Kind
	}
	d.Call = callToolName
	if runsAsRead(entry, subject) {
		d.Call = callReadToolName
	}
	d.ConnectionCount = len(found.Connections)
	d.Connections = found.Connections[:min(len(found.Connections), maxShownConnections)]
}

// entryConnection is the connection that an entry is described or called on: the one that is given, else the first that it
// runs on, and none for an entry of no connection. It answers false for a given one that is not one the entry may be used on.
func entryConnection(inventory toolcatalog.Inventory, access toolcatalog.Access, found toolcatalog.Found, given string) (string, bool) {
	entry := found.Entry
	switch {
	case entry.Lane == toolcatalog.LaneHost || entry.Lane == toolcatalog.LanePluginAction:
		return "", true
	case given != "":
		if !listedFor(inventory, entry, given) || !access.Runs(entry, given) {
			return "", false
		}
		return given, true
	case len(found.Connections) > 0:
		return found.Connections[0], true
	}
	return "", true
}

// readFor adds the entry at place at of the reply to the read of its type on the connection.
func readFor(reads []liveRead, at int, entry *toolcatalog.Entry, subject ToolInfo, connection string) []liveRead {
	key := liveKey{plugin: entry.Plugin, connection: connection, resourceType: ""}
	if entry.Resource != nil {
		key.resourceType = entry.Resource.Type
	}
	i := slices.IndexFunc(reads, func(read liveRead) bool { return read.key == key })
	if i < 0 {
		i, reads = len(reads), append(reads, liveRead{key: key, tools: nil, entries: nil})
	}
	if !slices.ContainsFunc(reads[i].tools, func(tool ToolInfo) bool { return tool.MCPName == subject.MCPName }) {
		reads[i].tools = append(reads[i].tools, subject)
	}
	reads[i].entries = append(reads[i].entries, liveEntry{at: at, entry: entry, tool: subject})
	return reads
}

// maxShownConnections is the most connections that a description names of an entry.
const maxShownConnections = 5

// listedFor says whether the inventory lists the connection for the entry: as the plugin's own, or as one that the entry's
// owner lends the plugin.
func listedFor(inventory toolcatalog.Inventory, entry *toolcatalog.Entry, connection string) bool {
	if entry.Owner == "" {
		return slices.Contains(inventory.Configured[entry.Plugin], connection)
	}
	return slices.ContainsFunc(inventory.Lent, func(loan toolcatalog.Loan) bool {
		return loan.Consumer == entry.Plugin && loan.Owner == entry.Owner && loan.Connection == connection
	})
}

// withoutConnection is a published input schema as the arguments of a call of the catalog have it: the connection is an
// argument of that call, and not one of theirs.
func withoutConnection(schema map[string]any) map[string]any {
	out := maps.Clone(schema)
	if properties, ok := out[actions.SchemaKeyProperties].(map[string]any); ok {
		properties = maps.Clone(properties)
		delete(properties, actions.MCPConnectionID)
		out[actions.SchemaKeyProperties] = properties
	}
	connection := func(name any) bool { return name == actions.MCPConnectionID }
	var left int
	switch required := out[actions.SchemaKeyRequired].(type) {
	case []string:
		kept := slices.DeleteFunc(slices.Clone(required), func(name string) bool { return connection(name) })
		out[actions.SchemaKeyRequired], left = kept, len(kept)
	case []any:
		kept := slices.DeleteFunc(slices.Clone(required), connection)
		out[actions.SchemaKeyRequired], left = kept, len(kept)
	default:
		return out
	}
	if left == 0 {
		delete(out, actions.SchemaKeyRequired)
	}
	return out
}

// entryOperation is the operation of the grouped tool that runs a resource entry, with the query language or the action that
// the entry is.
func entryOperation(entry *toolcatalog.Entry) (resourceGroupOperation, string, string, bool) {
	name, language, action := entry.Name, "", ""
	switch {
	case entry.Lane == toolcatalog.LaneAction:
		name, action = resourceActionGroup, entry.Name
	case strings.HasPrefix(name, "query."):
		name, language = operationNativeQuery, strings.TrimPrefix(name, "query.")
	}
	for _, operation := range resourceGroupOperations() {
		if operation.name == name {
			return operation, language, action, true
		}
	}
	var none resourceGroupOperation
	return none, "", "", false
}

// describeLive reads one live catalog, under an admission of its own, and fills the schemas of the entries it was read for.
// agent is the context of the agent's session and read that of the description, which ends with the plugin that was read.
func (r *Relay) describeLive(
	agent, read context.Context, view *catalogAccess, live *liveRead, start bool, out []describedEntry,
) {
	refuse := func(code, note string) {
		for _, described := range live.entries {
			out[described.at].refuse(code, note)
		}
	}
	// The time for the reads is over.
	if agent.Err() != nil {
		refuse(codeUnavailable, noteUnread)
		return
	}
	bound, _, err := r.authority.BindDescribe(agent, live.key.plugin, live.key.connection, live.tools, start)
	if err != nil {
		// The person's choice moved since the entries were found.
		refuse(codeNotFound, noteNoEntry)
		return
	}
	catalog, err := r.readLiveCatalog(bound, live.key, start, live.tools)
	for i := range catalog {
		if binding := catalog[i].Resource; binding != nil {
			_, lifetime := binding.Observation.Generation()
			r.authority.WatchLifetimes(read, lifetime)
			break
		}
	}
	if r.authority.EndRead(bound, err) != nil {
		refuse(codeUnavailable, noteUnread)
		return
	}
	for _, described := range live.entries {
		r.describeBinding(read, view, live.key, described, catalog, &out[described.at])
	}
}

// readLiveCatalog is the live catalog of one connection, of one type where key names one. The actions of the type are
// listed, so that no run can be made of them and no evidence is recorded.
func (r *Relay) readLiveCatalog(ctx context.Context, key liveKey, start bool, tools []ToolInfo) ([]ToolInfo, error) {
	if start {
		if _, err := r.startFor(ctx, key.plugin, key.connection, tools...); err != nil && resourcev2.ErrorCode(err) != codeUnsupported {
			return nil, err
		}
	}
	var selection resourceActionSelection
	if key.resourceType != "" {
		selection.listing, selection.listedType, selection.exactType = true, key.resourceType, key.resourceType
	}
	route := ResourceRoute{PluginID: key.plugin, PluginName: r.pluginName(key.plugin), Route: resourcev2.AccessRoute{Connection: key.connection}}
	catalog, err := buildResourceCatalog(ctx, r.connections, []ResourceRoute{route},
		ResourceReaders{Logs: r.logs, LogsV2: r.logsV2, Metrics: r.metrics, Facts: r.facts}, selection)
	if err != nil {
		return nil, err
	}
	finalizeCatalog(catalog)
	return catalog, nil
}

// describeBinding fills out from the binding of the live catalog that a call of the entry would run.
func (r *Relay) describeBinding(
	ctx context.Context, view *catalogAccess, key liveKey, described liveEntry, catalog []ToolInfo, out *describedEntry,
) {
	out.Connection = key.connection
	operation, language, action, known := entryOperation(described.entry)
	var binding *ToolInfo
	if known {
		if only, err := selectResourceTool(catalog, operation, key.plugin, key.connection, key.resourceType, language, action); err == nil {
			binding = only
		}
	}
	if binding == nil {
		out.refuse(codeUnsupported, noteNotServed)
		return
	}
	if operation.operation == opResourceAction {
		digest, err := sdkaction.DescriptorDigest(*binding.Resource.ActionDescriptor)
		if err != nil || digest != described.entry.Digest {
			out.refuse(codeDescriptorChanged, noteDescriptorChanged)
			return
		}
	}
	out.AsksPerson = new(view.cfg.confirmOperation(key.plugin, key.connection, described.tool, *binding))
	if marks, ok := r.connections.(writeOnlyMarks); ok && operation.verb == verbUpdate &&
		marks.KnowsWriteOnly(ctx, key.plugin, key.connection, key.resourceType) {
		out.Note = resource.AgentWriteOnlySentence
		return
	}
	out.InputSchema = withoutConnection(binding.InputSchema)
}

// describedResult is the reply within the size of frame. A schema is whole or not there: from the last entry, one that
// does not fit is left out and says so.
func describedResult(reply *describeReply, frame replyFrame) (*mcp.CallToolResult, error) {
	if err := declaredSchemas(reply); err != nil {
		return errorResult(toolFailed), err
	}
	for {
		result, size, err := frame.assemble(reply)
		switch {
		case err != nil:
			return errorResult(toolFailed), err
		case size <= frame.size:
			return result, nil
		}
		last := -1
		for i := range reply.Entries {
			if reply.Entries[i].InputSchema != nil || reply.Entries[i].OutputSchema != nil {
				last = i
			}
		}
		if last < 0 {
			return frame.tooLarge(askFewerEntries), nil
		}
		entry := &reply.Entries[last]
		entry.InputSchema, entry.OutputSchema = nil, nil
		note := noteDescribeAlone
		if len(reply.Entries) == 1 {
			note = noteSchemaTooLarge
		}
		entry.refuse(codeResourceLimit, note)
	}
}
