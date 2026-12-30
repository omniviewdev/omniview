// Package viewdata is the data plane of the views. A panel names the data it reads with one value, a binding. The host keeps one upstream for every binding that
// readers share, and tells each reader one state, [DataState], whatever the owner of the data says in its own words. This package holds the value, its key and the
// state, and the delivery that tells a window what its bindings hold. It owns no data and answers no read: resources stay with the source sessions, graph reads with the graph
// hub, read actions with the action hub and schemas with the resource catalog.
//
// # The binding
//
// A binding is a plain JSON value, omniview.binding/v1. The binding member holds the version and the source member names the arm. The other members belong to the
// arm. The same value is written in a view document, in a hook call and in an agent's tool input. It never holds a URL, a script, a template or an expression.
//
//	source      members
//	resources   plugin, connection, type, scope, representation, updates, first
//	object      plugin, subject, representation
//	graph       read, request
//	read        plugin, action, target, params
//	schema      plugin, connection, type, path
//	problems    plugin, filter, limit
//	organization read, page, plugin, connection
//	union       plugin, type, connections, folder, scope, representation
//	telemetry   reserved
//
// The members are:
//
//   - scope is a query scope, as a read target has it. A dimension that it leaves out means any value of it. updates is ifSupported, the default, or none. first is
//     none, the default, or page.
//   - subject is a resource subject: the route, the reference with an incarnation when the reader names one, and the part. Its reference is required.
//   - representation is a body format. Empty asks for the plugin's catalog default.
//   - read is a verb of the graph hub, in lower camel case, and request is the hub's request value for it, exactly as the hub defines it. The arm holds the table of the
//     verbs it reads. A known request uses the hub's exact member names and integer bounds. An unknown verb's request stays an opaque object: until the arm
//     supports that verb it cannot open or join a session. The contents of a statement's params are data for the statement language, not graph options.
//   - target is what a read action runs on: a route and a reference for an instance action, a route and a type target for a type action, a route for a connection
//     action and nothing for a plugin action. params is the action's input, as the tagged resource value that every action input is. Omitted, it is the null value.
//   - path is an RFC 6901 pointer into the body of a record of the type. Empty asks for the whole type.
//
// The members of problems are: filter, a search of the list of problems in its own grammar, empty for every problem of it, those snoozed and suppressed among them; limit, the most rows, 50 by default and at most 500; and
// plugin, which the page or document of a plugin has and nothing else: its rows are those about that plugin. The telemetry source is a name that the format reserves. A
// binding that uses it is refused as UNSUPPORTED until the signals phase (S4) adds the telemetry arm.
//
// The members of organization are: read, home, which is what the first page of the app shows, or card, which is what a person said of the one connection that plugin and connection name; and page, of home alone, counted from zero, because a window is told a small answer sooner than a large
// one. Each answer says how many pages there are and the version of what they are pages of, and a reader puts pages of one version together. Only a window of the host reads it: the UI of
// a plugin, an agent and an automation are refused.
//
// The members of union are: plugin and type, which name one type of one plugin; connections, at most [MaxUnionConnections] of it in the order in which a person chose them, or folder, the key of a folder of Home, and
// never both; and scope and representation, as in resources, for every connection alike. It needs a projection that names fields, so that nothing is told that its page does not read, and only a window of the host
// opens it. Its view tells how each connection stands ([UnionPayload]) and never a row: the rows of a connection come in a view of its own, which the payload names. The connections of an open view can be
// changed ([Service.Change]), and those that stay are not read again.
//
// An answer is read again when the list changes and not because time passed: a since or until of a filter is worked out then.
//
// # Decoding
//
// [Decode] is strict. It refuses a value that is not one JSON object, a member written twice, a member that the arm does not define (a member that another arm
// defines is one of them), a value of the wrong kind and a value over a cap. The caps are [MaxBindingBytes] for a binding without its params, [MaxParamsBytes] for the
// params and [MaxScopeEntries] for a scope. The byte caps apply both to the input and to the canonical JSON returned by the binding's MarshalJSON method,
// without HTML escaping. A refusal is an INVALID_REQUEST that names the field and never repeats a value of the binding. A binding that [Decode] reads writes
// back to a value that [Decode] reads to the same binding.
//
// A [Projection] is a separate value, and it belongs to the reader: it names the fields of the record's body that the reader draws, as RFC 6901 pointers, the facts
// it draws and whether it draws the display name. It is decoded with the same strictness, by [DecodeProjection].
//
// # The key
//
// [KeyOf] makes the key of a binding for an audience, as [access.AudienceOf] says it for a caller. Two readers normally share one upstream when their keys are equal. The key is
// the audience and the SHA-256 digest of the canonical JSON of the binding's source fields. A reader's projection, whether its panel is shown and the first member of a
// resources binding are not part of the key, so panels that draw other columns of one source share it. The audience is part of the key, so two audiences never share
// an upstream: a window and an agent, two agents, and the UI of two plugins read apart. The access epoch joins the key when the permission model adds it. The detail that a
// graph read is told with is part of the key as well ([KeyOf]): the authenticated window of the host is told a neighbourhood in full and every other window in the
// trimmed form, and the two never share an upstream. What the graph hub computes (the reach, the links that join resources, the stubs, the detail) is the caller's, so the graph arm
// keeps one upstream for each window and key and reads the hub as that window does. A read action that follows types also needs the window's own watch of the hub:
// it runs once per window and key, shared by that window's views. Other read actions, including ones that follow only their target's record, run once per key.
//
// An explicit unrestricted dimension of a collection and an omitted dimension give the same key. The binding keeps every explicit dimension for the arm to
// check against the catalog before looking up an upstream. Graph page sizes, walk depths and bounds use exact integers and the hub's defaults. The key keeps
// the number text of opaque JSON: the binding cannot assume that an owner's language treats an integer and a decimal as the same value.
//
// # The state
//
// Every binding reports one [DataState]: its phase, its freshness, its coverage, the bound that cut it short, when the owner last confirmed it, the owner and the key,
// and the host's own words for a failure. A page reads this value and never an owner's words. Unknown coverage is never a healthy answer, and text that a plugin
// wrote never reaches a page.
//
// One table maps each owner's words onto it, and each table has a test. [StateOfSession] is the table of the source sessions and [StateOfGraph] the table of the graph hub's
// coverage, truncation and settled instant. Each arm that follows adds the table of its own owner with its own test: the action hub's run outcomes, and the catalog's
// resolution states.
//
// # Delivery
//
// One [Delivery] tells each window the events of its views, whatever arm the views are of. A view gives each event it makes to the delivery of its window, through the
// [View] that it implements, with the bytes the event weighs. The delivery keeps the events in the order they were given and tells the window in batches, on one topic,
// [EventViewData]: a [Batch] holds the [Event]s of every view the window holds, and the runtime tells the views apart by their ids. An event keeps the fields of a view of a
// source session (its rows, its changes, its status and its reset), carries the payload of an arm that has one (graph, read, schema), and carries the [DataState] of its
// binding. The graph arm tells the answer of its read in full ([KindAnswer]) when it differs from the last, and for a feed (changes, history) each delta of the hub's watch
// after the first page ([KindDelta]). The cursors of the hub (the next page of an answer, where a watch goes on) stay with the upstream and are told to no page. Its events are told at
// once, in order, within the window's budget; none weighs more than [BatchBytes] allows, and an answer that would is cut by the read or is no answer.
//
// A window holds at most [MaxWindowViews] views, in every arm together: an arm takes a place with [Delivery.TakeView] before it makes a view, and gives it back with
// [Delivery.ReleaseView].
//
// A view of a source session is told the rows of the session's first snapshot while the session still reads it, as chunks of that snapshot. The first chunk carries the status, and a state that
// is loading with partial coverage. The end of the snapshot follows with the rows that no chunk held, and a reset takes back what was told.
//
// A window has one queue and one byte budget, whatever the number of its views and the arms they read. It is told at most one batch in an interval, and never two at once.
// A native window is told the batch through its own. A page of a browser cannot be addressed: it is sent the topic with no data, and pulls the events of its own views with
// a private cursor for each view ([Delivery.Pull]). Both ways, the delivery asks again at hand-off whether the event is still of its view's current delivery, and whether the
// host still admits the recipient of the rows ([Admitter]). An arm with a rhythm of its own marks its events [Item.Immediate], and the delivery adds no second delay to them:
// they are told at once, in order with what waits ahead of them and within the window's budget. The type [Delivery] states the order, the budget, the hand-off and the lock
// order.
//
// # Visibility
//
// A reader tells the host that its panel is hidden or shown ([Service.Visible]), and a panel is shown until it says it is hidden. A panel that stays hidden for [HiddenPause] (5 s) has its view
// closed by the host, in every arm, as the reader's own close does: the reader is told nothing (a panel that is hidden gets no delta, no status and no word of the close), the view's place in
// its window is given back, and the upstream goes with its last view. A panel that is shown again within the pause loses nothing: the pause is cancelled. A reader that is shown after the
// pause asks for a view again, and the view it held answers not found (as every call on a view that is gone does, so the runtime opens another and shows the rows it held, as stale, until the
// new snapshot arrives): it is told the upstream's current snapshot, whatever the upstream did while the panel was hidden, a reset included. A source session stays after its
// last reader for one that returns, for as long as the host has the memory for it. The runtime keeps the rows of a view that its page
// released for its own linger (300 s) and counts the released view as hidden; that is its own clock and this package does not change it.
//
// A reader that leaves before its view has told it anything closes the view, or cancels the open that has not answered ([Service.Open]). A view whose window never asks to sync it is closed after the
// same pause.
//
// The pause is one timer for each view whose panel is hidden, on the clock of the arm, and none for a view whose panel is shown ([Hidden]): a host with 1,000 idle bindings holds no timer. A
// timer ends with its view on every path that closes it (the reader's close, a retirement, a refusal, the window's end), so none outlives its subject.
//
// # The service
//
// [Service] is the one Wails service through which a window opens data: Open, Sync, Refresh, Close, Visible and Pull. It decodes the binding and the projection strictly
// and hands them, under the principal that the window's realm issues, to the [Arm] that serves the binding's source. An arm is an owner of data (the source sessions, the graph hub,
// the action hub, the catalog): it admits every call itself, keeps the views of its readers, and answers a view that is not its own as not found, so that the service asks the next
// arm. A source that no arm serves is refused as unsupported. A page of a browser pulls its events through [Service.Pull], which is answered for an authenticated window only.
//
// A view belongs to the window that opened it. Two views share an upstream only when their keys are equal ([KeyOf]: the audience and the digest of the binding), and a view joins an
// upstream only if the host admits its own reader for it: sharing never lets one window read through another's admission.
//
// # The surface host/view-binding@1
//
// The surface that this package owns is host/view-binding@1. Its items are the binding value, with its binding and source members; each member of each source above;
// the members of a projection (fields, facts, displayName); and the members of a [DataState] with the words each takes. A page, an agent or a document produces
// bindings and projections and the host reads them, and the host produces states and the page reads them. All of them are in revision 0.
//
// A new optional member, or a new word of an enum, is an additive change and a new revision. A member removed or renamed, or a word whose meaning changes, is a new
// major, with the old one deleted. The compatibility checker registers the surface when its table exists.
package viewdata
