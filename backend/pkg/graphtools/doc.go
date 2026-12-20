// Package graphtools is the family of host tools through which an agent reads graph history and current observations.
//
// Each tool is a host tool of the MCP relay: its id is omniview/graph.<verb>.v1 and its name in MCP is omniview_graph_<verb> (see ident.HostActionID). The family
// reads through the graph hub, as a window does, and through nothing else: what a session may read is the access policy's to say for each call (the relay's authority
// says which connections the session may read), the hub computes it before it reads anything, and every resource of an answer is admitted again. A call is one of
// the session of an agent. A cursor that one call was given continues in the next call of the same session, and in no other.
//
// # What an agent reads
//
// An answer is the hub's, copied field by field into shapes of the family's own, so that a field the hub gains reaches an agent only when this package says so. Every
// resource has the reference that the resource tools of the relay take, so that an agent passes it straight to a get or an action. Instants are RFC 3339 times, in
// arguments and in answers. Every string of an answer is redacted ([agentout.Redact]) and defused ([agentout.Plain]). The text that makes a resource known is never
// altered: a resource whose plugin, connection, type, address or incarnation would be changed by either is left out, since an altered one names another resource.
//
// Find names the origin of the whole page: stored for recorded history or live for a current read of an unrecorded connection. A match's state says whether the
// resource still exists, not where the match came from. Either source can return a live resource without a settled instant.
//
// An answer is at most agentout.DefaultResponseBytes, the envelope of its text included. It is cut by whole entries and says what it left out. The text is wrapped
// in the envelope of [agentout.Quote], since the names in it come from clusters and from people. The structured content is the same JSON, which the relay hands to the
// client as it is.
//
// An agent gets the answers of a window to the same questions, less what no agent is told: the runs of actions come without who ran them or with what parameters, and
// no link that keys make is followed. Agents get no output schema: the validator of the SDK refuses a value of more than a few hundred members for any schema, and an
// answer of 32 KiB holds thousands.
//
// The facts that plugins recorded of resources are the ones a call names, and what a fact says is text from a cluster: every string in it is made plain and redacted as a name is. A count is the hub's,
// exact or at_least, and a call that cannot be shown to read every resource that would be counted is told that it is not counted, never a number made of what it saw. The linked tool lists, for up
// to fifty resources of one connection, the resources of the kinds named that each is related to by the relationships that resources declare. It answers a resource that is not found, never recorded
// or out of reach alike, and a call that names the resources of two connections is refused before anything is asked of the host. The hub's read of it has no link mode, so the tool follows no link
// that keys make and tells no stub, and it tells no fact of an edge, as no tool of the family does: an edge is its relationship, its sense and its origin.
//
// # Following changes
//
// The changes tool reads a window of changes, and follows what changes after it, in calls that are turns apart. The last page of a window that ends now gives a cursor to follow from, which
// begins where the window ended. A follow gives the next cursor with what it tells. A cursor belongs to the session and the request, and the hub seals it so. A follow that finds nothing waits
// for a change for as long as it is asked, up to the hub's longest wait, and holds no place of the pool while it waits: it takes one for each read it makes. The hub holds the watch that waits,
// for the session and not for the call that took it, and the family keeps only its name, so that the next call of the session that follows the same request reads it again.
//
// # What it does not do
//
// It imports nothing of Wails and nothing of the relay. It adds no read to the hub, and it keeps for a session only the names of the watches that the hub holds for it.
package graphtools
