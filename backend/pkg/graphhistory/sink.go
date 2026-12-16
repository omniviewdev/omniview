package graphhistory

import (
	"context"
	"encoding/json"
)

// Sink takes what the host observes and records it. The host's ingest calls it from the callbacks of its source
// sessions, often under a lock of its own, so every call that carries frames returns at once: it queues the frame
// without waiting for a file. An implementation may be a thin adapter over a writer that coalesces changes; the
// contract does not assume one.
//
// The rules a Sink keeps for the host, so that the host need not:
//
//   - Frames of one population are recorded in the order they were queued. Populations are independent. Populations
//     must not overlap: a population with an empty scope covers every scope of its type, so it is not written together
//     with one that names a scope of the same type.
//   - The sink stamps each frame with its own clock, never earlier than the frame before it for the population.
//   - A snapshot is complete only when the host says its enumeration was exhaustive. A complete snapshot closes the
//     resources of the population that it did not name. A change that arrives while a snapshot is open is recorded at
//     once and counts as named by it.
//   - Every path that ends observation of a population ends in [Sink.Reset], which closes its coverage and no fact: the
//     resources stay as the last state that was seen. A host that dies sends none; the implementation repairs the
//     coverage a dead run left open when it starts.
//   - The sink owns the slices, maps and bytes of its arguments from the call on, and may repair them in place: the host
//     passes values that it does not keep.
//
// Every frame call returns nil when the frame is queued. It returns [ErrRelist] when the population must be listed
// again, [ErrStopped] while recording is stopped, [ErrInvalid] for an argument that no frame can carry, [ErrClosed]
// after Close and [ErrUnavailable] when nothing is recorded at all.
type Sink interface {
	// EnsureEnvironment returns the handle of the environment the spec names, and creates it on first use. It attaches to
	// the environment every fingerprint of the spec that it lacks. A spec whose strong fingerprints name more than one
	// environment is [ErrInvalid] and changes nothing. It may wait for a file, so the host calls it once for each
	// connection, when the connection is ready, and not on a hot path.
	EnsureEnvironment(ctx context.Context, spec EnvironmentSpec) (Environment, error)
	// SetKeyLinkRules replaces the rules that join keys into links with the rules it is given: the whole set, so that a rule the call leaves out
	// is no longer in force, and an empty set leaves every key unlinked. The host calls it when it has admitted the key kinds of its plugins, and
	// again when they change. The history writes no link: a read joins the keys with the rules in force when it begins, for every population and every
	// instant, so a link exists at an instant only while a rule in force says it does and the two keys that it is made of are held then (see [KeyLinkRule]).
	// A rule that goes takes its links with it at every instant, those of the past as much as those of now, and a rule that comes joins the keys of the past
	// too. The rules are kept with the history, as the horizon and the cap of an environment are: they survive [Sink.Close] and the opening of the history again, so
	// that a read that begins before the host has sent a set joins the keys with the one that was in force when the history was closed, and drops no link, with
	// no flag, for want of rules that the host has not sent again. The set that the host sends then replaces the kept one, and a set that is the one in force changes
	// nothing. A set that breaks [ValidateKeyLinkRules] is [ErrInvalid] and changes nothing. A call that changes the set changes what a read of any population
	// returns, so the history tells it as it tells a commit: [EventCommitted] names, as Overflow, every environment it holds. The call returns when the rules are in
	// force, and a read that begins after it joins the keys with them.
	SetKeyLinkRules(ctx context.Context, rules []KeyLinkRule) error
	// RecordActionRun atomically commits one terminal attempt and all its links before returning success. It is
	// not a frame and does not wait for Flush or Promptness. The host calls this from a bounded worker, never
	// under an action stream or ingest lock. The sink does not take ownership of the run's links.
	//
	// The sink stamps the run: [ActionRun.Recorded] is the instant of the commit in the clock of the history, later than that of every run committed before
	// it, and a run that comes with one is recorded with the sink's own. A run that is being recorded holds back the Settled of an answer for the populations
	// of its links to just before its stamp, as a frame that is not committed yet does, so that no answer vouches for a run that it cannot see; and the
	// event that tells the commit of a run has an At that is not before the stamp (see [EventCommitted]).
	//
	// An identical repeat of a stored run is a successful no-op; a conflicting repeat is [ErrInvalid] and
	// changes nothing. Link order does not affect equality, an omitted admission stamp equals Started, and Recorded takes no part in it.
	// A run names one ensured environment, with or without links. Unknown or clearing
	// environments are [ErrNotFound]. A new record of an expired run or one admitted before a completed clear
	// fence is refused, so retrying a write cannot bring back deleted history. Use Admitted for that fence,
	// defaulting to Started when unset. An identical retry keeps its original admission stamp.
	RecordActionRun(ctx context.Context, run ActionRun) error
	// BeginSnapshot says that a listing of the population starts. Changes that arrive before its end are named by it.
	BeginSnapshot(population Population) error
	// SnapshotPart adds resources of the listing, in any number of calls of any size: the sink cuts parts that are too
	// large for one write, and writes them as one run.
	SnapshotPart(population Population, upserts []Upsert) error
	// EndSnapshot ends the listing. When complete is true the listing was exhaustive: the resources of the population
	// that no part named are closed.
	EndSnapshot(population Population, complete bool) error
	// Update records the changes a source reported for the population: resources that appeared or changed, and
	// resources that were removed. A resource is named at most once across the two lists.
	Update(population Population, upserts []Upsert, removes []Remove) error
	// Reset says that observation of the population stopped, and why. It is always accepted, also while the population waits
	// to be listed again, and it ends an open snapshot.
	Reset(population Population, reason ResetReason) error
	// Flush writes what is queued and waits for it. It returns the error that stopped recording, if one did.
	Flush(ctx context.Context) error
	// Resume ends a stop for want of disk space: the sink sends the batch it held, and the rest. The host calls it when it
	// has told the person and there is room.
	Resume(ctx context.Context) error
	// Clock returns an instant that fences what the sink has written from what it writes after: it is later than the stamp of
	// every frame the sink has given so far, and every frame it stamps after the call is stamped later than it, whatever a step of
	// a clock does. It is the clock the versions are stamped with, and not the host's. The host takes the instants it keeps of what
	// it recorded from it, such as the moment it first met a type whose plugin declares it sensitive and the moment a type was
	// recorded with details again, so that they compare with the instants of the versions: the versions that began before such an
	// instant are the ones written before it, and the history is asked and redacted as of it. It reads no file and waits for no
	// writer, so the host calls it on the path of a connection that starts. It returns the empty instant when the sink cannot say,
	// and the host then uses its own clock.
	Clock() Instant
	// Close refuses new frames, writes what is queued, resets every population that was written since its last reset,
	// and releases the files. Called on a [Backend] it ends the backend: every call after it is [ErrClosed]. It may be
	// called again and returns the same result. What the history holds stays for the next time it is opened: what it recorded, the rules that join keys
	// ([Sink.SetKeyLinkRules]) and the caps of its environments ([Maintenance.SetCap]).
	Close(ctx context.Context) error
	// SetEventHandler installs the function that hears of what the host acts on: [Event]. It replaces the one before it and
	// may be called at any time. The handler is called from goroutines of the sink, never from a frame call, so it
	// may call the sink and read; it must return soon. The sink drops events past a bound that only a handler that does not
	// return can reach, and keeps the state, but it never drops a commit: see [EventCommitted].
	SetEventHandler(handler func(Event))
	// SetPromptness sets how promptly the sink commits what the host reports (see [Promptness]). It may be called at any time:
	// before the first frame, while frames are queued, and again. It takes effect for the changes that arrive after the call;
	// changes the sink already holds are written when they would have been, or sooner, and no frame that was given is dropped,
	// merged across populations or reordered. It is the same for every population of every environment. The level is the
	// sink's for as long as it lives, whether or not its files are open: a sink that opens them later runs with the level it was
	// last told, and [Info.Promptness] says which. A value that is not a level is [ErrInvalid] and changes nothing. A sink that
	// commits as soon as it can whatever the level accepts every level and reports the one it was given.
	SetPromptness(promptness Promptness) error
}

// EnvironmentSpec describes a target to [Sink.EnsureEnvironment].
type EnvironmentSpec struct {
	// Fingerprints is every fact the host can read about the target itself: at least one, and at least one strong. A
	// fingerprint never comes from a local path, a profile name, a context name or a credential.
	Fingerprints []Fingerprint `json:"fingerprints"`
	// DisplayName labels the environment for people. The implementation keeps the name of the call that created it.
	DisplayName string `json:"displayName"`
}

// Fingerprint is one fact about a target that lets the target be recognised again.
type Fingerprint struct {
	// Scheme names the kind of fact. The plugin's ID is part of it, so that the facts of two plugins never meet.
	Scheme string `json:"scheme"`
	// Value is the fact, compared byte for byte.
	Value string `json:"value"`
	// Strong says the fact identifies the target: two specs that share a strong fingerprint name one environment. A
	// weak fingerprint is a hint that is kept and returned and never decides.
	Strong bool `json:"strong"`
	// Exclusive says that an environment has one value of the scheme, so that two environments whose values differ are
	// different, even when they share another strong fingerprint. It needs Strong.
	Exclusive bool `json:"exclusive"`
}

// Upsert states the current projection of one resource. The host holds it to the bounds of this package before it sends
// it, and [Upsert.Validate] says whether it is within them.
//
// An upsert opens a version of the resource when its incarnation, its labels, its withheld label keys or its attributes
// differ from those of the live version, and changes nothing when they are the same: the source revision and the event
// time are evidence, and never make a version. A snapshot upsert that says what the live version says is not a change.
type Upsert struct {
	// Scope is the scope key of the resource. It is set when the population has an empty scope, which covers every scope
	// of its type, and it equals the population's scope otherwise.
	Scope string `json:"scope"`
	Name  string `json:"name"`
	// Incarnation is the plugin's identifier of the object behind the name, empty when it makes no claim. A new one over
	// a live resource ends that resource and begins another; an empty one never does.
	Incarnation string `json:"incarnation"`
	// Keys are the keys the resource carries: the values it holds and the values it refers to (see [Key]). It is the complete set, as Edges is for
	// its origins: a key that the resource carried and that the set leaves out ends, a key that it names and did not carry begins, and one that
	// it names twice is one. The host sends the set with every upsert of the resource, and an upsert that sends none ends every key. A key is
	// dated by the frame that opens it, as an edge is, so the host sends no interval. Keys are no part of a version: a change of keys alone opens
	// no version and is no change of the resource, and is told as a change of keys (see [KeyChange]). A resource that is recreated carries its
	// keys with the object it is, so the keys of the object it replaces end when it does, and those the upsert names begin anew; so does a
	// resource that is removed. At most MaxKeys.
	Keys []Key `json:"keys"`
	// Labels are the labels of the resource whose values the history records: at most MaxLabels of them together with
	// WithheldLabels, each with a key, and a key and a value of at most MaxNameBytes bytes. A label whose value is the
	// empty string is a label of this map. A value holds no control character, none of U+0000 to U+001F and not U+007F
	// (see [ValidLabelValue]): such a value is not text a person reads in a history, and an implementation may reserve such
	// values for itself, so the host withholds the value of a label that has one and sends its key in WithheldLabels.
	Labels map[string]string `json:"labels"`
	// WithheldLabels are the keys of the labels the resource carries and whose values the host does not record: its plugin
	// declares them secret, personal or volatile, or the value looks like a credential or holds a control character. The
	// history keeps the key with the version, so that a label that is carried and withheld is told from one that is not
	// carried and from one with an empty value, which Labels holds. It never receives the value, nor anything derived from
	// it, so a change of a withheld value is not a change the history sees; a key that moves between Labels and
	// WithheldLabels, or is added or dropped, is one. A key is in Labels or here and never both, and it is named once. The
	// list is a set: its order means nothing.
	WithheldLabels []string `json:"withheldLabels"`
	// Attributes is the projection of the resource the host chose to record: a JSON object of at most MaxAttributesBytes
	// bytes nested at most MaxAttributesDepth deep, or empty for none. It holds the derived facts the plugin of the
	// resource declares the history may hold, each under its name, and it is never a body and carries no secret. A fact
	// the plugin declares as last known is in it with the value it had when the host last sent the resource: while the
	// host goes on observing the type it sends no upsert for a change of such facts alone, and a listing after it starts
	// observing the type again sends the values they have then, so the history opens a version for a resource whose only
	// difference from its live version is one of them.
	Attributes json.RawMessage `json:"attributes"`
	// SourceRevision is the plugin's revision of this state, kept as evidence.
	SourceRevision string `json:"sourceRevision"`
	// EventTime is the plugin's own time for the change, kept as evidence. It is empty when the plugin gave none.
	EventTime Instant `json:"eventTime"`
	// Edges is the complete set of outgoing edges for the origins in EdgeOrigins. A live edge of one of those origins
	// that is not in Edges is closed.
	Edges []Edge `json:"edges"`
	// EdgeOrigins lists every origin this upsert declares from, also an origin that declares no edge now: the edges
	// of an origin it lists are closed when it names none.
	EdgeOrigins []string `json:"edgeOrigins"`
}

// Edge is an outgoing edge of the resource of an [Upsert]. The host has decided which end of a relationship holds
// it: an edge is stored once, from one resource, whichever end a source declared it from.
//
// An edge is told by its relationship, its label, its target, its sense and its attributes: the same relationship declared again in the other sense is another
// edge, so that a resource that declares it so closes the edge it held and opens the other, and every read that returns edges returns that sense with
// each. The sense is stored with the edge, as a value of its own: an implementation never keeps it in the label or in the relationship, and returns
// the label as it was sent. The attributes are stored with it in the same way, so that a resource that declares the edge again with other attributes closes the edge it held and opens
// the other, and two edges of one resource that differ in their attributes alone are two edges.
type Edge struct {
	// Relationship is the name under which the edge is stored. The host's table of relationships chose it, and a
	// read returns it unchanged, so that the host can say the relationship as a source declared it.
	Relationship string `json:"relationship"`
	// Sense says which way Relationship reads: from the resource that holds the edge to Target ([SenseForward]), from Target to the resource that holds it
	// ([SenseInverse], against the direction the edge is stored in), or both ways ([SenseSymmetric]). The host stores each relationship in one direction
	// whichever end a source declared it from: "owns" is held by the owned resource, which is the one a source declares it from, and it reads from the
	// owner, so it is inverse. A read returns the sense as [Link.Sense], and the Up and Down of a read cross the edge in the sense it reads in, not the
	// direction it is stored in: see [NeighbourhoodQuery.Up]. It is required, and part of what makes the edge that edge: see [Edge].
	Sense Sense `json:"sense"`
	// Label is the words a person reads for the edge: at most MaxEdgeLabelBytes bytes, with no control character (see
	// [ValidLabelValue]). A read returns it as it was sent: it carries nothing of the sense of the edge, which is stored apart.
	Label string `json:"label"`
	// Target is the resource at the other end, possibly in another environment of the host.
	Target Ref `json:"target"`
	// Origin identifies the declaration that produced the edge. Two edges of one origin are replaced together.
	Origin string `json:"origin"`
	// Attributes are the facts of the relationship that the host chose to record: a JSON object of from one to MaxEdgeAttributeFacts facts, each under the name of a fact (see
	// [ValidateEdgeAttributes]) and of at most MaxEdgeAttributesBytes bytes in all, or empty for none. They are the facts of the derived link that the relationship came from which its plugin
	// declares the history keeps as the changes of a resource's facts are kept: a fact it declares as last known is not among them, because an edge has no state to overwrite in place, and one that
	// it does not record, a body and a secret never are. They are part of what makes the edge that edge: an implementation compares them as they are sent, byte for byte, and the host writes the facts in
	// the order of their names, so that the same facts are the same bytes. The host sends none for a resource whose plugin declares it sensitive. A read returns them as [Link.Attributes] in a
	// neighbourhood, a linked read and a path, and the changes, diffs and feeds that tell an edge tell none of them: they are slim.
	Attributes json.RawMessage `json:"attributes,omitempty"`
}

// Remove states that a resource no longer exists.
type Remove struct {
	Scope string `json:"scope"`
	Name  string `json:"name"`
	// Incarnation is the plugin's identifier of the object that went. A remove that names a different incarnation than
	// the live one is ignored: it is about an object that is already gone.
	Incarnation string `json:"incarnation"`
	// EventTime is the plugin's own time for the removal, kept as evidence.
	EventTime Instant `json:"eventTime"`
}

// ResetReason says why observation of a population stopped. It is kept for diagnostics and changes nothing in
// the history.
type ResetReason string

// The reasons a reset names.
const (
	// ResetContinuityLost means the source lost its place: the stream broke and what happened meanwhile is unknown.
	ResetContinuityLost ResetReason = "continuityLost"
	// ResetOverflow means the source dropped changes it could not hold.
	ResetOverflow ResetReason = "overflow"
	// ResetBindingChanged means the connection, its catalog or its authority changed under the source.
	ResetBindingChanged ResetReason = "bindingChanged"
	// ResetInvalidated means the source was invalidated by its plugin.
	ResetInvalidated ResetReason = "invalidated"
	// ResetAccessLost means the host may no longer read the population.
	ResetAccessLost ResetReason = "accessLost"
	// ResetStopped means the host stopped observing on purpose: the connection stopped, or recording was turned off.
	ResetStopped ResetReason = "stopped"
)

// Event is something the sink tells the host, from its own goroutines.
type Event struct {
	// Kind says what happened.
	Kind EventKind `json:"kind"`
	// Population is the population the event is about, for EventRelist.
	Population Population `json:"population"`
	// Relist says why a population must be listed again, for EventRelist.
	Relist RelistReason `json:"relist"`
	// Err is the cause of EventStopped and EventFailed. The host logs its class and never its text.
	Err error `json:"-"`
	// At, for EventCommitted: the instant the commit is complete up to, in the clock of the history ([Sink.Clock]): every change that the event
	// names was stamped at or before it, so that a read of the changes of its populations whose window ends at At, and that begins after the
	// handler is called, holds them all. An event that merges the commits of a span says the latest of them. It is canonical and never later than the
	// clock of the history. An event of a change that is not a commit of frames (the rules for keys, an expiry for the size cap of an environment)
	// says the instant at which it took effect. It belongs to the history as a whole and not to the reach of any caller, so the host never forwards it to
	// one: what a caller may trust of an answer is the Settled of the answer, which is per call and per list.
	At Instant `json:"at"`
	// Populations, for EventCommitted: the populations whose committed frames or action links changed what a read
	// returns, each at most once and in no order, at most MaxAllow of them. It holds every such population of every
	// environment that Overflow does not name.
	Populations []Population `json:"populations"`
	// Overflow, for EventCommitted: the environments in which more populations were committed than the event can name, each
	// once. The event names no population of them: every population of each may have been committed, and the host treats it so.
	// It is empty when Populations is the whole of what was committed.
	Overflow []Environment `json:"overflow"`
}

// EventKind says what an [Event] is.
type EventKind string

// The kinds of event.
const (
	// EventRelist means a population must be listed again. The host lists it and queues the listing as a snapshot.
	EventRelist EventKind = "relist"
	// EventStopped means recording stopped for want of disk space. The host tells the person, and calls Resume when there is
	// room.
	EventStopped EventKind = "stopped"
	// EventResumed means recording went on after a stop.
	EventResumed EventKind = "resumed"
	// EventFailed means the history cannot be used any more and the sink has ended: every call after it is [ErrClosed]
	// or [ErrUnavailable]. The host closes the backend and the history is unavailable until it is opened again.
	EventFailed EventKind = "failed"
	// EventCommitted means that a commit changed what a read returns. It is what lets a window read again when the
	// history changed and on no other cause, and these are the rules that keep it from missing a change and from asking
	// for nothing:
	//
	//   - It is sent after the commit: a read that begins after the handler is called sees the changes the event names,
	//     and the handler may read, as it may call the sink.
	//   - It names, in Event.Populations, every population whose committed data changed what a read of it returns: a
	//     node, a version or an edge was opened or closed, the observation of the population began or ended, or a
	//     run with a link in the population was added. Heartbeats, empty batches and repeated action runs name nothing.
	//   - It is told at least once for each commit and no more is promised. The sink merges the commits of a span into one event,
	//     may deliver events concurrently and in any order, and may name a population again for a commit it named already; a
	//     window reads again for every event it hears and counts none. So the sink loses none: when it would name more
	//     populations of an environment than an event holds, or has to hold events for a handler that is slow, it merges
	//     them and says Overflow for that environment, and never drops a commit.
	//   - It carries the instant its commit is complete up to ([Event.At]), and no other instant. When a change happened is what a read says,
	//     and how far a read can be trusted is [HistoryResult.Settled] and the Settled of every other read, which is per call and never told
	//     to anyone else. For the commit of an action run the instant is not before the [ActionRun.Recorded] of the run, so that a read by populations
	//     of the window that ends at it holds the run.
	//   - It also tells what is not a commit of frames and changes what a read returns: a call of [Sink.SetKeyLinkRules] that changed the rules,
	//     and an expiry that the size cap of an environment made ([Maintenance.SetCap]). Neither can name the populations it changed, so each
	//     names, as Overflow, the environments it may have changed: every environment the history holds for the rules, and the one that expired
	//     for its cap.
	EventCommitted EventKind = "committed"
)

// RelistReason says why a population must be listed again.
type RelistReason string

// The reasons to list a population again.
const (
	// RelistOverflow means the host queued more than the sink holds for the population, so a frame was refused.
	RelistOverflow RelistReason = "overflow"
	// RelistStale means the history already holds a later state of the population than the frame, or has expired the time
	// of the frame, because of another writer, a clock that went back, or a horizon that moved past it.
	RelistStale RelistReason = "stale"
	// RelistRejected means the history refused a frame for good.
	RelistRejected RelistReason = "rejected"
	// RelistUnknownEnvironment means the frame named an environment that was never ensured: the host ensures it again and
	// lists the population.
	RelistUnknownEnvironment RelistReason = "unknownEnvironment"
)
