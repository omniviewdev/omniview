// Package viewdata is the data plane of the views. A panel names the data it reads with one value, a binding. The host keeps one upstream for every binding that
// readers share, and tells each reader one state, [DataState], whatever the owner of the data says in its own words. This package holds the value, its key and the
// state. It owns no data and answers no read: resources stay with the source sessions, graph reads with the graph hub, read actions with the action hub and schemas
// with the resource catalog.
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
//	problems    reserved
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
// The problems and telemetry sources are names that the format reserves. A binding that uses one is refused as UNSUPPORTED until the checks phase (C4) adds the
// problems arm and the signals phase (S4) adds the telemetry arm.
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
// [KeyOf] makes the key of a binding for an audience, as [access.AudienceOf] says it for a caller. Two readers share one upstream when their keys are equal. The key is
// the audience and the SHA-256 digest of the canonical JSON of the binding's source fields. A reader's projection, whether its panel is shown and the first member of a
// resources binding are not part of the key, so panels that draw other columns of one source share it. The audience is part of the key, so two audiences never share
// an upstream: a window and an agent, two agents, and the UI of two plugins read apart. The access epoch joins the key when the permission model adds it.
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
// One table maps each owner's words onto it, and each table has a test. [StateOfSession] is the table of the source sessions. Each arm that follows adds the table of
// its own owner with its own test: the graph hub's coverage, truncation and settled instant, the action hub's run outcomes, and the catalog's resolution states.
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
