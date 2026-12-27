// Package logsv2 is the host's controller of log contract v2: logs for a set of sources, such as the pods that a
// workload owns. The contract is the SDK's pkg/v2/logs, a plugin serves it as the capability "log.v2", and this
// controller sits beside the one of contract v1 (package logs), which the old shell keeps using. A plugin registers
// one of the two, or both, and the host starts the controller of each contract the plugin registered. For a plugin
// that serves only v1, this package answers "logs unsupported": GetSupportedResources lists nothing and HasPlugin is
// false.
//
// This comment is the contract between the host and the runtime that a window uses to show logs. The runtime is
// written from it.
//
// # A session
//
// A window opens a session on one resource (an origin) of one plugin and connection. The plugin owns the catalog of
// the sources of the origin, the selection that decides which of them stream, the limit on how many stream at once
// and the state of every source. The host scopes the calls, delivers the output and tells the window how a session
// ends.
//
// The window chooses the ID of its session (a UUID), and subscribes to the two topics of the session before it calls
// CreateSession: the first lines of a source can reach the host before the reply to CreateSession does, and the
// host sends them at once. A table entry (see Events) is sent once, so output that nobody was listening to cannot be
// asked for again.
//
// A session belongs to the window that created it. Every call on an existing session takes the plugin and the
// connection of its caller beside the ID of the session, and the host checks the window of the call as well: the
// window is the one the host issued to the page that makes the call, and no string a page passes. A session is the
// caller's when its window, its plugin and its connection are the ones it was created with. A session of another
// window or connection, and a call that no window made, is answered with the error of a session that does not
// exist (type session-not-found, status 404), whatever its ID, so the answer says nothing about who has what.
// ListSessions lists the sessions of the caller's window, plugin and connection only.
//
// A window that reloads is the same window. The host closes the sessions of the page that was there before the new one
// begins, or when the process of the page ends (the table of the sources of a session is sent once, so a page cannot
// take a session over). When a window closes, or the host retires it, the host closes its sessions at the plugin as CloseSession does, and sends
// nothing to anyone. CreateSession answers FORBIDDEN to a call that no window made and CANCELLED to a window that
// the host has retired, and the host's RESOURCE_LIMIT to a window it has no slot for. The sessions of a headless
// read (see Not the window's) have no window.
//
// The host asks the plugin for replay markers in every session it makes: a source whose entry says replay flags the
// lines it already held when its stream opened and sends a caught_up event after them. The window cannot set it.
//
// # Calls
//
// The Wails service is ServiceWrapper. A request that carries structure is a string of JSON, decoded strictly: a
// field that is not listed below, and JSON that does not parse, are refused with the class INVALID_REQUEST. An
// answer is a value that Wails sends as JSON. An error is the host's AppError, or the plugin's classified error:
// session not found, plugin not found, INVALID_REQUEST, UNSUPPORTED, CONNECTION_ERROR, FORBIDDEN, and so on.
//
//	GetSupportedResources(pluginID)                                -> Resource[]
//	HasPlugin(pluginID)                                            -> bool
//	ListPlugins()                                                  -> string[]
//	CreateSession(plugin, connectionID, request)                   -> Session
//	UpdateSelection(plugin, connectionID, sessionID, request)      -> SelectionResult
//	ListSources(plugin, connectionID, sessionID, request)          -> SourcePage
//	ListFacetValues(plugin, connectionID, sessionID, request)      -> FacetValuePage
//	GetSession(plugin, connectionID, sessionID)                    -> Session
//	ListSessions(plugin, connectionID)                             -> Session[]
//	CloseSession(plugin, connectionID, sessionID)
//	AckLines(plugin, connectionID, sessionID, seq)
//
// Every list is a list and never null. A count that a plugin does not know is absent, never zero: the total,
// matching and facets of a page of sources, the count of a facet value, and the counts of a summary. Each type below
// says which of its members are absent when empty or false; every member it does not name is always present. The
// examples show every member set.
//
// The request of CreateSession:
//
//	{
//	  "session_id": "<uuid>",
//	  "origins": [{
//	    "resource_key": "...", "resource_id": "...",
//	    "resource_data": <Value>, "reference": <ResourceReference>, "route": {"connection": "..."}
//	  }],
//	  "selection": <Selection>,
//	  "limit": 20,
//	  "options": {"follow": true, "tail_budget": 200, "since_time": "2026-12-01T10:00:00Z", "previous": false}
//	}
//
// The session takes exactly one origin for now. A reference needs its route, and the route must be the connection of
// the call; the host admits the reference as it does for contract v1, with the operation logs.CreateSession.
// Value, ResourceReference and the route are the canonical resource types that contract v1's request carries, and
// are encoded as it encodes them. A limit of 0 is the plugin's default; a limit above the ceiling of the resource
// is clamped. tail_budget is the lines wanted for the whole view: each source's share is max(50, budget / min(limit,
// selected)) at its first open, and 0 means no limit is set (not that no lines are wanted). since_time is one
// absolute time. follow, tail_budget, since_time and previous are fixed for the life of the session: to change one,
// close the session and open another.
//
// A Selection says which sources of the session are selected:
//
//	{
//	  "rules": [{"defaults_only": true, "text": "api", "where": [{"key": "pod", "values": ["a", "b"], "not": false}]}],
//	  "include": [{"origin": 0, "id": "..."}],
//	  "exclude": [{"origin": 0, "id": "..."}]
//	}
//
// A source is selected when it is not excluded and is included (pinned) or matches a rule; the rules are
// alternatives. A rule keeps the sources that satisfy every part that is set: defaults_only keeps the sources inside
// the plugin's default rule, text is a case-insensitive substring of the source's label, id or dimension value, and
// every filter of where holds. A filter keeps the sources whose label key is one of its values (or, with not, none
// of them); a source without the key fails a positive filter and passes a not filter. A selection with no rule is
// fixed: sources that join the catalog later are not selected. An absent selection, as an empty one, selects
// nothing: a window that wants the default sources sends {"rules": [{"defaults_only": true}]}.
//
// The request of UpdateSelection is {"selection": <Selection>, "limit": 0}: it replaces the selection, and the
// limit unless it is 0. The answer is {"revision": n, "limit": n}, the revision the update produced and the limit
// after clamping; a summary event with this revision or a later one reflects the update. It never waits on output.
//
// The request of ListSources is
//
//	{"text": "", "where": [<filter>], "states": ["streaming", "waiting"], "cursor": "", "limit": 50}
//
// where states keeps the sources in one of those states (empty: every state but removed; a removed source is listed
// only when "removed" is asked for), cursor is the "next" of the previous page of a call with the same text,
// filters and states, and limit is at most 200. The answer is
//
//	{"sources": [<SourceInfo>], "next": "", "revision": 0, "total": 340, "matching": 12,
//	 "facets": [{"key": "pod", "values": [{"value": "api-1", "count": 7}], "more": false}]}
//
// in label order, then id. next is empty on the last page and is otherwise an opaque cursor to keep whole; total,
// matching and facets are optional and come with the first page. A facet lists the values of one dimension among
// the sources that match every filter but its own, at most 20, the most frequent first.
//
// The request of ListFacetValues is {"key": "pod", "text": "", "cursor": "", "limit": 50} and the answer
// {"values": [{"value": "", "count": 0}], "next": ""}, in value order. count is absent when the plugin does not
// know it.
//
// GetSupportedResources lists, for every resource kind a plugin supports logs for:
//
//	{"resource": "pods", "dimensions": [{"key": "pod", "label": "Pod"}], "limit_ceiling": 100,
//	 "options": [{"kind": "since", "label": "Since"}]}
//
// the dimensions are the label keys the window may group and filter by, in order, and an option kind is "since",
// "previous", "tail" or "unknown": a window offers an option only when the resource declares it, with the label the
// plugin gave.
//
// A Session, as CreateSession and GetSession answer it, is
//
//	{"id": "", "plugin_id": "", "connection_id": "", "origins": [{"resource_key": "", "resource_id": ""}],
//	 "options": {"follow": true, "tail_budget": 0, "since_time": "...", "previous": false},
//	 "status": "ended", "end_cause": "completed", "end_message": "done", "summary": <Summary>,
//	 "sources": [<SourceInfo>], "replay_markers": true, "created_at": "..."}
//
// status is "initializing" (until every source that was given a slot at the start has opened, ended, failed or
// turned pending), "active" or "ended". end_cause is absent until the session has ended, and end_message is absent
// when it has none; options.since_time is absent when no time was given. sources is the whole catalog while the
// plugin knows its size and it is at most 50 sources, and otherwise the selected sources (those that hold a slot,
// then the rest in streaming order, at most limit + 100); ListSessions leaves them out, and ListSources pages the
// catalog. replay_markers says that the plugin accepted the request for replay markers.
//
// A SourceInfo, as a snapshot, a page and a source_state event carry it, is
//
//	{"origin": 0, "id": "", "kind": "", "label": "", "labels": {"pod": ""}, "default": true, "state": "streaming",
//	 "waiting_reason": "limit", "failure_code": "", "failure_message": "", "ended_message": "",
//	 "selected": true, "pinned": false}
//
// id is the plugin's opaque ID of the source inside its origin; label is its full display name (tooltip, copy,
// export); labels holds the values of the dimensions. state is "available" (in the catalog, not selected),
// "waiting" (selected, without a slot: waiting_reason is "limit" or "breaker"), "pending" (selected, not openable
// yet), "connecting", "streaming", "reconnecting", "ended" (it has no stream to give; ended_message says why when
// its plugin did), "failed" (failure_code and failure_message say why) or "removed". A state or a reason this host
// does not know is "unknown". waiting_reason, failure_code, failure_message and ended_message are absent when
// empty. default, selected and pinned are always present, false when they are not true, and labels is always an
// object.
//
// A Summary counts the sources of a session:
//
//	{"total": 340, "selected": 20, "streaming": 18, "waiting": 2, "pending": 0, "failed": 0,
//	 "failure_class": "FORBIDDEN", "limit": 20, "ceiling": 100, "revision": 4, "catalog_stopped": true}
//
// total, selected, waiting, pending and failed are absent when the plugin does not know them, never 0 for a count
// that is unknown. failure_class is absent when empty and catalog_stopped is absent when false; streaming, limit,
// ceiling and revision are always present. streaming counts the sources that hold a slot. failure_class is the
// class of the failure that holds promotions back, or of the latest failed source. revision counts the changes of
// the selection, the limit and the catalog (it starts at 1; a change of the state of a source does not count).
// catalog_stopped is true once the plugin has stopped following its catalog: the list is no longer live, and the
// sources that stream keep streaming.
//
// # Events
//
// The window listens to two topics for a session. The data of each event is one string of JSON.
//
//	core/logs2/lines/<sessionID>   the lines of the session, with the table of the sources they belong to
//	core/logs2/event/<sessionID>   what happens to the session and its sources
//
// A payload on the lines topic is
//
//	{"seq": 1, "sources": [<entry>], "lines": [<line>], "dropped": {"<n>": 0}}
//
// An entry of the table of sources names an n, and a line names its source by n:
//
//	{"n": 1, "origin": 0, "id": "", "label": "", "labels": {"pod": ""}, "replay": true}
//	{"n": 1, "ts": 1764000000123456, "text": "", "level": 3, "origin": 1, "replay": true}
//
// seq numbers the payloads of the session in the order they are sent: 1, 2, 3 and so on, one at a time. The window
// acknowledges it (see Order and bounds).
//
// An n is one (source, instance) of the session: it starts at 1 and is never reused, so a container that restarts
// has a new n, with an entry of its own. The origin and the id of an entry are the source's reference. The replay of
// an entry says that the lines of the source carry the replay flag, and that a caught_up event follows its replay.
// ts is epoch microseconds, 0 when the line has none (it fits a JavaScript number). level is 0 (unspecified), 1
// (trace), 2 (debug), 3 (info), 4 (warn), 5 (error) or 6 (fatal), and origin is 0 (unspecified), 1 (a line of the
// current instance of the source), 2 (the previous instance) or 3 (a line the SDK wrote: a lifecycle marker such as
// resumed, restarted, removed, failed, ended or a gap, which carries the n of the source it is about). A number a
// newer plugin sends is passed on as it came. In a line replay is absent when false, and in an entry it is always
// present. dropped is absent unless lines were dropped (see Order and bounds).
//
// A payload on the event topic has a type that says which of its other members is set:
//
//	{"type": "source_state", "source": <SourceInfo>}   the state of a selected source changed
//	{"type": "caught_up", "ref": {"origin": 0, "id": ""}}  the replay of a source has been delivered: its next lines are live
//	{"type": "summary", "summary": <Summary>}          the counts changed (at most one every 250 ms)
//	{"type": "ready"}                                  every source given a slot at the start has opened, ended, failed or turned pending
//	{"type": "ended", "cause": "completed", "message": ""}  the session ended: nothing follows
//
// The cause of an end is "completed" (a session that does not follow ran out of work), "plugin-stopped",
// "connection-lost", "failed", "closed" (the plugin closed the session; a window never gets it for its own
// CloseSession, see The end of a session), or "unknown" for a cause this host does not know. message is public
// text, absent when empty.
//
// # Order and bounds
//
// A payload of lines carries at most 100 lines and about 1 MiB of text, and a line waits at most 50 ms for company
// before its payload is sent. The table entries of a payload are always ahead of the lines that use them: every n
// that a line names was described in the same payload or in one before it, and is described once. The lines keep
// the order in which the plugin sent them, and the lines of one source are never reordered; ordering the lines of
// several sources by time is the window's.
//
// Before an event of a session is sent, the lines of the session that are held are sent: an event never overtakes
// the lines that came before it.
//
// The host never waits for a window, and cannot see whether the window has taken in what it sent: the application's
// queue of events returns at once and has no bound. So the window acknowledges the lines it has taken in, and the
// host bounds what the window has not acknowledged.
//
// The window calls AckLines(plugin, connectionID, sessionID, seq) with the highest seq it has seen, once it has taken
// the payload in (its runtime holds the lines; they need not be on the screen), and at most a few times a second: an
// acknowledgement covers every payload up to its seq. An acknowledgement below one that was made already is ignored,
// one above the last payload that was sent acknowledges what was sent and no more, and one for a session that is not
// the caller's, or is closed, is no error.
//
// For each session the host counts as pending the payloads of lines it has sent and the window has not acknowledged,
// and the payloads it has not sent yet. The bound is 256 payloads or 8 MiB of text. At the bound the host sends no
// more lines: it goes on sealing the lines the plugin sends, keeps the newest payload it holds and drops the lines
// of the older ones that it has not sent, and counts what it drops, until an acknowledgement makes room. A window
// that never acknowledges is sent 256 payloads of lines at most, and no more, and costs the host no more than the
// bound either; one that acknowledges what it takes in is never held back.
//
// An event is never held back by the bound: the lines that stand before it and cannot be sent are dropped and
// counted, and the event is sent, since it tells the window what is going on and is small. Events that wait for the
// host to send them are kept as the latest state of each source and the latest summary.
//
// What is dropped is lines, never an entry of the table and never an event. A payload whose lines were dropped is
// sent all the same, in its place, with an empty lines, with its table entries, and with "dropped": {"<n>": count}:
// how many lines of each source it dropped. Payloads that lost their lines and follow one another are sent as one.
// So a source is described before the lines and the events that name it, whatever was dropped, and the caught_up
// event of a source still follows its entry. Such a payload has its seq as any other, and the window acknowledges it
// as it does the others. A window that shows lines should say, for a source, that lines are missing.
//
// # The end of a session
//
// A session ends with an ended event that carries a cause, unless the window closed it itself. The plugin sends the
// event when it can: completed or failed. When the plugin stops or crashes, or the stream that carries its output
// breaks, it cannot, so the host sends it: the cause is "plugin-stopped" ("The plugin stopped.") or
// "connection-lost" ("The connection to the plugin was lost."), and it comes after the lines that were held for the
// window. A session that ended on the plugin's side stays until the window closes it, so its sources can still be
// listed; a session whose plugin stopped, or whose stream broke, is gone from the host, and calls on it answer
// session-not-found. A plugin whose stream broke takes no new session while the stream is down: HasPlugin and
// ListPlugins do not have it, and CreateSession answers CONNECTION_ERROR. The host opens the stream again, after 1 s, and
// after twice the wait of the attempt before it, up to 30 s, until it opens or the plugin is stopped.
//
// CloseSession is the window's own end of a session: the host sends the window no ended event for it. The host
// forgets the session before it asks the plugin to close it, so nothing that the plugin sends for the session
// after that, the event it ends the session with included, reaches the window, whatever the order in which the
// plugin's frames and its answer arrive. After CloseSession returns, nothing more is sent for the session, and
// what the host held for it is dropped.
//
// A creation that is overtaken is refused. When the session is closed, its plugin stops or its stream breaks while
// the plugin is still making the session, CreateSession answers session-not-found and never a session that the
// host has let go of: the plugin is asked to close what it made, and the host holds nothing. The window is told of
// an end that was not its own (plugin-stopped, connection-lost) as for any session.
//
// # Not the window's
//
// ReadResourceLogs is a finite read for the host's own consumers (the MCP relay): a session that does not follow,
// which no window names, can touch or is told of. The calls above answer session-not-found for it, and nothing is
// sent for it on the two topics. It asks the plugin for no replay markers.
//
// The request names the resource, its reference and its route, and the host admits the reference as the native lane
// of contract v1 does: with the operation logs.CreateSession and the identity of its caller, never as a window.
// Reference and route are required. tail is the lines wanted, from 1 to 5,000, and 0 is 200 (INVALID_REQUEST outside
// them); it is the tail budget of the session, which shares it between the sources it streams. target is optional:
// with none the default sources are read, and with one the sources are read whose value of any dimension of the
// resource is the target, whether or not the default rule has them. A resource that declares no dimension refuses a
// target (INVALID_REQUEST).
//
// The read ends with the session and returns the output shape of contract v1's headless read: the lines in the order
// they arrived in, each with the string ID and the labels of its source from the table, its time (the zero time for
// a line that has none), its text, and a level and an origin of contract v1; truncated, which is true when lines were
// left out; and source_may_be_truncated, which is always true. The lines the SDK writes about the life of a source
// (restarted, failed, ended) are among them. A read that has not ended in 30 seconds of the host's clock fails with
// TIMEOUT.
//
// A read keeps the newest lines. The sources of a session are read together and each sends its own tail, so the
// first lines to arrive are not the ones to keep: the read goes on to the end of the session, and once it holds more
// lines than the tail, or more than 1 MiB less 128 bytes of their JSON, it leaves out the oldest, by the time of the
// line. A line that has no time counts as the time of the line before it in its source, and the lines of one time
// go by arrival. A line that alone is over the bound on bytes is left out and the read goes on.
//
// A source that failed gives the read the class of its failure when no source gave output (the lines the SDK writes
// about the life of a source are not output); otherwise what the others gave is the read. A session that did not
// complete fails the read: CONNECTION_ERROR when the plugin stopped or its stream broke, and INTERNAL for any other
// end. No error of a read carries a word of the plugin's, the refusal of a creation included: that error is the
// class of the plugin's failure with the host's own text ("Log session could not be created."), and a caller that
// gave up is told so, as itself. The host closes the session at the plugin whatever the read made of it, within 15
// seconds and with a context that the end of the read's caller does not reach; a close that fails fails the read
// with INTERNAL, and no lines.
//
// # Rules for the runtime
//
// Three rules for the runtime that a window uses to show logs.
//
// The latest event wins over the snapshot. Events of a session, the state of its sources among them, reach the
// window before the answer to CreateSession does, and can be older or newer than the snapshot that answer carries,
// with nothing to say which. For a selected source, the state of the latest source_state event wins over the state
// of the same source in the snapshot, in whichever order the two arrived.
//
// The lines of a session whose creation fails are dropped. Lines and events can reach the window before
// CreateSession answers, and the answer can be an error (see The end of a session for a creation that was
// overtaken). A runtime that gets one drops what it received for that session.
//
// An absent tail budget is no limit. tail_budget 0, or no tail_budget in the request, sets no limit on the tail: each
// source streams its whole history. A window that wants a bounded tail sets tail_budget to the number of lines it
// wants for the whole view.
package logsv2
