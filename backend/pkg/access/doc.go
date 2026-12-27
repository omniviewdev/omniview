// Package access decides what a caller may read of the recorded graph. One method, [Policy.Reach], says which
// connections and which populations of the history a principal may read, and how to name a recorded resource in the
// host's terms. Nothing else in the host decides it.
//
// A call names connections as [invocation.Target]s, each optionally narrowed to one resource type, or names none and
// reads every connection its caller may read. The answer is a [Reach]: a value that is not changed once it is returned
// and that never asks the host again. It holds the union of the populations of every connection that reads, which is
// what the history is asked for; every connection the call asked about or expanded, with why it reads nothing when it
// reads nothing; and the means to name a resource of the history in the caller's terms, or to drop it.
//
// # Rules
//
// The rules are today's, one for each kind of caller, and a kind that has no rule reads nothing:
//
//	host                 every connection the host has open
//	window               the same: a person at a window of the host reads any recorded connection
//	plugin-ui            the connections of the caller's own plugin, and at most one anchor: the one resource of another plugin that its page is about, if the window it is in may read it ([Anchors])
//	plugin               the connections of the caller's own plugin, and no anchor
//	agent                the connections the policy for agents allows the agent's session ([AgentPolicy], [WithAgents]), and nothing while the host gave none or when the agent has no session: [ErrDenied]
//	automation           the one connection the grant of the automation names ([invocation.GrantHandle]), and no other
//	other                nothing: [Policy.Reach] answers [ErrDenied]
//
// A connection that a named target points to and the rules refuse is listed as [NotPermitted], and the host is not asked
// about it. A list of connections that the call did not name holds only connections the rules allow, so a caller never
// learns of a connection it did not name and may not read.
//
// # The anchor
//
// A contribution of one plugin on the page of another is asked which of its own resources the page's resource is linked to. That resource, the subject of the page, belongs to the other plugin, so the UI of the contributing
// plugin may not read its connection, and the rules give it no more of it than the subject itself: the anchor. A call names it as a target with an object and its type in a connection of another plugin ([invocation.Target.Object]),
// and the policy admits it when the kind of the caller may name one and the window the caller is in may read the connection. It is the root that a read starts from and never a source of other resources: [Reach.Anchor] returns it
// apart from [Reach.Allow], with the one population, in the scope of the resource, that the history must be asked about to find it, and [Reach.Ref] names that resource and no other of its connection, so that any other is
// refused as a resource of a connection of another plugin is. The caller reads its own connections beside it, every one when it names no other target. A call names at most one anchor, and the host's own source is never one.
// The rest of the population of the anchor is not the caller's, and whoever asks the history with it must drop everything of it but the root before it maps an answer, and what only it reached.
//
// # Agents
//
// An agent makes each call as a principal of its own, so the unit of an agent is its session ([invocation.Principal.Session]). The policy for agents says which connections a session may
// read, at the moment of each call, and it says it for the connection alone: whether it is open, whether it is recorded, what it observes and every other rule of this package are asked after
// it and are the same as for any other caller. So an agent reads no more than a window reads of the same connection and no more than its session may, and what the policy says of a
// connection that exists and of one that does not is one answer. An agent never reads the host's own source, whatever the policy says of it. A read of an agent is the plain read of its reach: the
// hub follows links, tells stubs and asks a connection to list again for the host and for windows, and for no other kind. An agent that has no session reads nothing. A call that names a connection its
// session may not read lists it as [NotPermitted], and a call that names none never lists it.
//
// A connection the person does not record ([WithRecording]) is listed as [NotObserved] and the host is not asked about it, whether the call names it or expands to it.
//
// # The host's own source
//
// The host records a few populations of its own, in the host environment, and no plugin serves them. They are one more source of a call, named [HostKey], and a rule
// of its own says who reads it: the host and a window the host created itself do ([WithHostWindows]); a plugin, an agent, an automation, the page of a browser and the session
// of the audit gateway never do, whichever connections they read, and a target that names it is listed for them as [NotPermitted], as a connection the rules refuse is. A call
// that names no target reads it last, for the callers that may. It is asked of [HostSource] and not of [Sources], and it says which populations are readable now: the host
// leaves out the population of a connection that the person no longer records, so that what is read of the host is decided as it is for the connection itself, and at once.
// It is not counted in the bound on connections. Until the calls of a plugin's views are tagged (the permissions phase), they arrive as the window they run in, and read it
// as that window does.
//
// # Bounds
//
// One call reads at most [MaxConnections] connections and [graphhistory.MaxAllow] populations. The first connection
// that would pass either bound, and every one after it, is listed as [Capped]: the cut is told in the answer and never
// made silently. A connection reads whole or not at all.
//
// Two connections to one cluster share an environment, so a population that both observe is in the union once, and a
// resource of it is named through the first of the two in the order of the targets.
//
// # Admission
//
// A rule says how far a kind may read, and nothing of whether a call is admitted at all. The calls of an automation are admitted by [AuthorizeAutomation], which
// the host's authorizer calls for the kind: the operations of an action run (list the actions of a type, run one, preview one), on the plugin and the connection its
// grant names, and nothing else. So an automation cannot read the graph, open a stream, delete, run a command, change a record or call a tool, and the answer is the
// same whatever its approver would say. A phase that lets an automation read the graph adds the operation to that list; the reach above is already the grant's.
//
// # Limits
//
// The table of limits is limits.go: the connections of one read, the calls of the graph services that one principal may run
// at once, and the share of the pool of calls that the guests of the host run together ([GuestPool]): the host and the
// windows it created itself are the person's own and keep the other half whatever the pages of a browser, the plugins and
// the agents do. [Calls] holds both, and asks the realm that saw the host create its windows which windows are its own.
//
// # The approver
//
// A request that needs a person's yes is put as a [Confirmation], and an [Approver] answers it. The question is the host's own: a
// caller never fills it in, and its JSON is what the consent window shows, so the window and the type change together. On the desktop the
// approver is the consent window, which shows the question to the person at the host and returns what the person chose; a build with no
// native surface has none, and a question with no approver is a no. The broker of the actions package puts every question to the
// approver, one at a time, for two minutes, or for fifteen where an agent's client stays, and treats a full queue, an approver that fails and an answer that came late as a no.
// A question of an automation run, which has kind automation and the id of its grant, is put to the approver of the grant instead, never to the person's, and
// waits in a queue of its own, so that a burst of automation cannot make the person wait or fail a question of the person's.
//
// # Ports
//
// The package imports the standard library, [invocation], [graphhistory] and the plugin SDK's resource and ident packages, and
// nothing of the host's services. The host implements the ports: [Sources] over what the history records of its
// connections, [AgentPolicy] over the relay's policy of a session, [Windows] over the transport that authenticates a window and
// [Approver] over the consent window. The accesstest package holds a fake of each of the first three.
package access
