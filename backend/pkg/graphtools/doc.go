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
// An answer is cut by whole entries to the room that the person's size leaves (see [agentout.BodyBytesFrom]), and says what it left out. The relay writes the answer twice, as
// the text of its reply and as the structured content, so each entry is counted as [agentout.BodyCost] counts it: in both copies, escapes included. The family's text is the JSON of the
// answer and nothing else: the relay puts it in the envelope of [agentout.Quote], once, since the names in it come from clusters and from people. The structured content is the
// same JSON, which the relay hands to the client as it is.
//
// An agent gets the answers of a window to the same questions, less what no agent is told: the runs of actions come without who ran them or with what parameters, and
// no link that keys make is followed. Agents get no output schema: the validator of the SDK refuses a value of more than a few hundred members for any schema, and an
// answer of 32 KiB holds thousands.
//
// A call names the recorded facts it wants. Sensitive keys withhold their values even inside a fact, and cannot be used to group a count. Counts are exact or marked at_least.
// Without proof of whole-population access, recorded find and neighbourhood counts say notCounted. Linked gives a lower bound for each found start: the members admitted
// among the first hundred candidates, before the requested list limit.
//
// Linked lists one hop of declared relationships for up to fifty starts in one connection. Two connections or a connection the session may not read refuse the call.
// A missing start has found false. An unobserved start also has a lower bound and a coverage entry. The tool follows no link that keys make and tells no stub.
// No tool of the family returns the facts of an edge.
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
