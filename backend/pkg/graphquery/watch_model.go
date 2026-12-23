package graphquery

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The model of a watch. A watch is one interest of one principal, and it has two parts: the changes of what the caller may read of some connections, or of the neighbourhood of
// one resource, as a feed of typed deltas, and the state that the Settings pages follow, whether recording is on and what the host's record says. A caller takes a watch with
// one call of the hub (Watch) and reads it with one (Next), which takes the cursor the caller holds and waits for a change for as long as the call may.
//
// What a window is told is no delta. The host sends it a nudge, with the token of the watch and the flags of what moved, and nothing else: no instant, no count, no resource
// and no population. A nudge reaches every window and every plugin's code in it, so it may hold nothing that a window may not already know; the delta is read with Next, under the
// principal the watch was taken with and the reach of that moment.

// WatchRequest says what a watch follows and how its caller hears of it.
type WatchRequest struct {
	// Changes is the part that follows what the caller may read: the populations of some connections, or the neighbourhood of one resource. A request without it follows no data.
	Changes *WatchChanges `json:"changes,omitempty"`
	// State is the part that follows what the host says of the history of a connection, or of every connection. A request without it follows none.
	State *WatchState `json:"state,omitempty"`
	// Notify asks that the host tells the watch's page by a nudge. A caller that reads with Next and a wait does not need one.
	Notify bool `json:"notify"`
	// Load names the page load that asks: an identifier the page made when it loaded and keeps until it is gone, at most MaxWatchLoad printable characters, and empty for a caller
	// that has no pages. The watches of one load are let go together, when the page lets go of the last or when the host is told that the load was replaced.
	Load string `json:"load"`
	// Replaces names the load this one took the place of, when the page knows it: the same tab, loaded again. The watches that load left behind are let go, so that a window that
	// is reloaded does not leave a watch for each reload.
	Replaces string `json:"replaces"`
	// Cursor continues a watch that ended, or one that another caller held: the cursor that a delta of a watch of the same changes, for the same principal, gave. The watch
	// then begins where that watch left off, and its first nudge says so at once. It is empty for a watch that begins now. A watch with no changes part takes none.
	Cursor string `json:"cursor"`
	// Findings asks to be told, by a reset (see [ResetLive]), when the open findings of what the watch follows changed: they are the person's own to see, so only a window of
	// the host that the transport authenticated is granted it, and any other caller is taken for one that did not ask. It is no detail of the runs a read is told: a feed that
	// reads trimmed is told the same, and a watch that does not ask is never told. It is part of what an entry shares, so that watches that differ in it share none.
	Findings bool `json:"findings"`
}

// WatchChanges says what a watch follows of the history: the populations that the caller may read of some connections, which the watch follows as the reach changes, or, with a
// root, the neighbourhood of one resource within what the caller may read of the connections that the root and these name.
type WatchChanges struct {
	// Connections are the connections to follow, each of them narrowed to some types when it names any. A watch with no root that names none follows every connection the
	// caller may read. A watch of a neighbourhood names the connections that its links may cross into besides the root's own, which it reads first.
	Connections []WatchConnection `json:"connections"`
	// Root follows the neighbourhood of one resource instead of the whole of the connections.
	Root *WatchRoot `json:"root,omitempty"`
	// Links is which links the read that the watch serves crosses, a host-only choice and no wire option: with [LinksAll] a change of the live key index is matched against the weak rules
	// as well as the strong ones. Any other value follows the strong rules.
	Links LinkMode `json:"-"`
	// Recorded says that the watch follows what the history records and nothing else, a host-only choice and no wire option: it takes no live interest, so no source is opened for a population that
	// the history does not record. A watch of a root tells the runs that touched its neighbourhood too, which the history records. The host sets it for the feeds that a plugin's page binds.
	Recorded bool `json:"-"`
}

// WatchConnection names a connection of a plugin, and may narrow it to some of its resource types, and to some of their scopes. Each type counts as a connection against MaxWatchTargets.
type WatchConnection struct {
	PluginID   string   `json:"pluginID"`
	Connection string   `json:"connection"`
	Types      []string `json:"types"`
	// Scope narrows what the watch follows of the connection to the populations of the scope, as a read target's scope selects them: a dimension that it leaves out means any value of
	// it, and a dimension it names with oneOf means those values. It is the scope of the resources a watcher follows, so that a change somewhere else in the connection (another
	// namespace) is told to it no more than it would be told to a caller that does not read there. A connection that observes a type as a whole, and keys no scope for it, cannot be
	// narrowed by oneOf: such a watch is refused. An empty scope follows every scope.
	Scope resourcev2.QueryScope `json:"scope,omitempty"`
}

// WatchRoot is the neighbourhood of one resource: what the changes of a window around it are, as the typed read of changes says it.
type WatchRoot struct {
	// Target names the connection and the resource. The resource is required.
	Target Target `json:"target"`
	// Up and Down are how far to follow the edges around the resource, as a neighbourhood follows them.
	Up   int `json:"up"`
	Down int `json:"down"`
	// Relationships limits the edges followed. Empty follows every relationship.
	Relationships []string `json:"relationships"`
	// Links says that the neighbourhood crosses the links that keys make, so that a change of a key of a resource of another plugin is the opening or the closing of a link.
	Links bool `json:"links"`
}

// WatchState names the connection whose recording and record a watch follows. A state that names none follows every connection the caller may read, which the Settings pages
// do: it never carries data.
type WatchState struct {
	PluginID   string `json:"pluginID"`
	Connection string `json:"connection"`
}

// Watch is a watch that was taken.
type Watch struct {
	// Token names the watch in every later call. It is random, and it proves who took the watch and nothing more: every read under it is made for the principal that took it, in
	// the reach of that moment.
	Token string `json:"token"`
	// Cursor is where the watch begins: the first Next that gives it back reads what changed after it. It is empty when the watch follows no data, or when the caller may read
	// nothing of what it follows yet, in which case the first delta says that the reach changed.
	Cursor string `json:"cursor"`
}

// StateFlags are the things a watch of state says changed since it was last read.
type StateFlags struct {
	// Recording says that what Info says of the connection changed: it connected or stopped, recording was turned on or off, a kind began to record, was interrupted or was
	// refused, its history was cleared, the history failed, its start moved, the figures of its size changed, or the person chose another promptness.
	Recording bool `json:"recording"`
	// Record says that what the host's record says of the connection changed: the questions about older details, how far their removal has gone, and the clearings of its
	// history.
	Record bool `json:"record"`
}

// ResetCause says why a watcher must read again what it follows, and not apply a delta.
type ResetCause string

// The causes of a reset. They are declared together, in one block of one file.
const (
	// ResetReach means what the caller may read of the connections the watch follows changed: a connection began to observe something, stopped, or was refused.
	ResetReach ResetCause = "reach"
	// ResetExpired means history that the watcher may hold was deleted, redacted or compacted, or the cursor is from before the history starts: what the feed would say is
	// incomplete.
	ResetExpired ResetCause = "expired"
	// ResetCleared means a person cleared the history of an environment the watch reads.
	ResetCleared ResetCause = "cleared"
	// ResetRules means the rules that join keys changed, so that links opened and closed without any write.
	ResetRules ResetCause = "rules"
	// ResetOverflow means more populations were committed at once than a notice of the history can name: the watcher reads again what it follows, as it would for a delta
	// that is as large as the history.
	ResetOverflow ResetCause = "overflow"
	// ResetLinks means the host's live key index changed what it holds of a connection the watch reads, in keys of a kind that a link the watch follows is joined through, or how far
	// the index knows a list: links that no history holds opened or closed, and no delta can hold them. The watcher reads again what it follows.
	ResetLinks ResetCause = "links"
	// ResetLive means that what the host reads beside the history changed, and no history holds what: a population that the history does not record, and that the watch follows in the source the host keeps open for it,
	// changed there, or the open findings of a node that the watch follows did. The watcher reads again what it follows. Neither the nudge nor the delta carries the change.
	ResetLive ResetCause = "live"
	// ResetUnavailable means the history became unavailable, or became available again: off, closed, or failed.
	ResetUnavailable ResetCause = "unavailable"
)

// WatchedConnection names a connection of the caller, in the caller's terms.
type WatchedConnection struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
}

// Reset says that the watcher's picture of what it follows may be stale, and that it should read it again: the delta holds no changes, and its cursor is where the watch goes on.
type Reset struct {
	Cause ResetCause `json:"cause"`
	// Connections are the connections the watch reads now, located: the ones to read again. It never names an environment.
	Connections []WatchedConnection `json:"connections"`
}

// KeyChange is a key that a resource began to carry or stopped carrying. The value of the key is not told: only the host's table of the kinds of key says whether a window may
// see one, and a delta says that a resource gained or lost a key of a kind, which is enough to read again.
type KeyChange struct {
	Kind  ChangeKind `json:"kind"`
	At    Instant    `json:"at"`
	AtGap Instant    `json:"atGap"`
	// Resource carries the key.
	Resource Resource `json:"resource"`
	// KeyKind is the kind of the key, and Relationship the relationship under which the resource refers to its value, empty when it holds it.
	KeyKind      string `json:"keyKind"`
	Relationship string `json:"relationship"`
}

// RunLink is a resource of the watch that an action run touched.
type RunLink struct {
	Resource Resource `json:"resource"`
	// Role is target, the resource the run was meant for, or affected, evidence that the run changed it.
	Role string `json:"role"`
	// Disposition is accepted or uncertain for an affected resource, and empty for a target.
	Disposition string `json:"disposition"`
}

// RunChange is an action run that touched resources a watch follows: the second kind of change, in the order of the time the run was recorded. What it says of the session that
// made it and of its parameters is for a person at a window of the host, as for every read of runs.
type RunChange struct {
	// Recorded orders the run against changes when sizing an agent reply.
	// A window's wire format carries its own At instead.
	Recorded Instant `json:"-"`
	// RunID names the run as a row of a list: see [ActionRun.RunID].
	RunID     string `json:"runID"`
	ActionID  string `json:"actionID"`
	ActorKind string `json:"actorKind"`
	// SessionLabel and ParamsHash are empty for a caller that is not shown the whole of a run.
	SessionLabel string  `json:"sessionLabel"`
	ParamsHash   string  `json:"paramsHash"`
	Started      Instant `json:"started"`
	Finished     Instant `json:"finished"`
	Outcome      string  `json:"outcome"`
	Incomplete   bool    `json:"incomplete"`
	// Links are the resources of the watch that the run touched, at most MaxWatchRunLinks: a run that touched more says so in the truncation of the delta.
	Links []RunLink `json:"links"`
}

// Delta is what changed in what a watch follows since the cursor a read was given: at most one page of the window, and the state flags that came since the watch was last read.
// It holds the changes of the resources the caller may read when it is read, and of no other: the reach is computed again for every read.
type Delta struct {
	// Cursor is where to read from next. It is the cursor to give back to Next, and the cursor to keep: the Settled of the answer, sealed for the caller, and, while a window
	// has more pages, where its next page begins. An empty Settled moves no cursor.
	Cursor string `json:"cursor"`
	// More says that the window has another page, which the next call of Next with Cursor returns without waiting.
	More bool `json:"more"`
	// Settled is the instant the answer is complete up to, for what the caller may read, and empty when the history cannot say.
	Settled    Instant      `json:"settled,omitempty"`
	Coverage   Coverage     `json:"coverage"`
	Truncation Truncation   `json:"truncation"`
	Nodes      []NodeChange `json:"nodes"`
	Edges      []EdgeChange `json:"edges"`
	Keys       []KeyChange  `json:"keys"`
	Runs       []RunChange  `json:"runs"`
	// Reset is set when the watcher must read what it follows again. A delta that has it holds no changes.
	Reset *Reset `json:"reset,omitempty"`
	// State holds what the state part of the watch has said since the last read.
	State StateFlags `json:"state"`
	// Position is the start of this projected page, for a cut follow.
	Position FollowPosition `json:"-"`
}

// quiet says that the delta tells nothing: no change, no reset, no state and no page to come.
func (d Delta) quiet() bool {
	return !d.More && d.Reset == nil && !d.State.Recording && !d.State.Record &&
		len(d.Nodes) == 0 && len(d.Edges) == 0 && len(d.Keys) == 0 && len(d.Runs) == 0
}

// EndCause says why a watch no longer exists.
type EndCause string

// The causes a watch ends. They are declared together, in one block of one file.
const (
	// EndRoom means the watch was let go of to make room for a newer page load of the same window: its page asks again.
	EndRoom EndCause = "room"
	// EndRetired means the window that held the watch was retired.
	EndRetired EndCause = "retired"
	// EndReplaced means another incarnation now holds the address of the watch's root.
	EndReplaced EndCause = "replaced"
)

// Nudge is what the host tells a window of a watch: the token and which parts have something. It carries no data and never will: no instant, no count, no resource and no
// population, because every window, and every plugin's code in it, hears every nudge. A window that hears one reads the delta with Next, under its own principal.
//
// The host tells a window that it can address the nudge as it is. A page of a browser it cannot address: what it sends there reaches every page, so it sends a nudge with nothing in it,
// which says only that something a page watches may have changed, and each page reads what it holds. Such a nudge is the zero value, and is no nudge of the registry's.
type Nudge struct {
	// Token names the watch. It is empty in a nudge that reaches every page.
	Token string `json:"token,omitempty"`
	// Data says that the changes part has something to read.
	Data bool `json:"data,omitempty"`
	// Recording and Record say that the state part has something to read.
	Recording bool `json:"recording,omitempty"`
	Record    bool `json:"record,omitempty"`
	// Ended says that the watch no longer exists, and why: the page that holds it takes another after a wait.
	Ended EndCause `json:"ended,omitempty"`
}

// MaintenanceKind says what maintenance changed in what a read returns, with no write to tell it by.
type MaintenanceKind int

// The kinds of maintenance. They are declared together, in one block of one file.
const (
	// MaintenanceExpired is the deletion, the redaction or the compaction of history: the expiry of old history, the removal of older details, an expiry for the size cap of an
	// environment.
	MaintenanceExpired MaintenanceKind = iota
	// MaintenanceCleared is the clearing of the history of an environment.
	MaintenanceCleared
	// MaintenanceRules is a change of the rules that join keys.
	MaintenanceRules
)

// Maintenance says what maintenance changed. It names the populations or the environments it touched, and a maintenance that names none touched every history.
type Maintenance struct {
	Kind         MaintenanceKind
	Populations  []graphhistory.Population
	Environments []graphhistory.Environment
}

// cause is the reset that maintenance of the kind gives the watches it concerns.
func (k MaintenanceKind) cause() ResetCause {
	switch k {
	case MaintenanceCleared:
		return ResetCleared
	case MaintenanceRules:
		return ResetRules
	case MaintenanceExpired:
	}
	return ResetExpired
}

// The flags a nudge holds, and the state a watch keeps until it is read.
type flags uint8

const (
	flagData flags = 1 << iota
	flagRecording
	flagRecord
	flagLinks
	flagLive
	flagsState = flagRecording | flagRecord
)

func (f StateFlags) bits() flags {
	var bits flags
	if f.Recording {
		bits |= flagRecording
	}
	if f.Record {
		bits |= flagRecord
	}
	return bits
}

func stateOf(bits flags) StateFlags {
	return StateFlags{Recording: bits&flagRecording != 0, Record: bits&flagRecord != 0}
}

// resets is the set of the causes of a reset that a watch has not been told of.
type resets uint8

const (
	resetReach resets = 1 << iota
	resetExpired
	resetCleared
	resetRules
	resetOverflow
	resetUnavailable
	resetLinks
	resetLive
)

func (c ResetCause) bit() resets {
	switch c {
	case ResetReach:
		return resetReach
	case ResetExpired:
		return resetExpired
	case ResetCleared:
		return resetCleared
	case ResetRules:
		return resetRules
	case ResetOverflow:
		return resetOverflow
	case ResetUnavailable:
		return resetUnavailable
	case ResetLinks:
		return resetLinks
	case ResetLive:
		return resetLive
	}
	return 0
}

// resetOrder is the order in which the causes of the reset a read reports are chosen: the one that tells a page the most comes first. A page that is told one reads again
// everything it follows, so the others are told with it.
//
//nolint:gochecknoglobals // A fixed order that nothing writes.
var resetOrder = [...]ResetCause{ResetCleared, ResetUnavailable, ResetReach, ResetRules, ResetExpired, ResetOverflow, ResetLinks, ResetLive}

// causeOf is the cause a read reports for the causes it holds: the first of resetOrder.
func (s resets) causeOf() ResetCause {
	for _, cause := range resetOrder {
		if s&cause.bit() != 0 {
			return cause
		}
	}
	return ""
}

// validLoad reports whether text can name a page load: short, and printable.
func validLoad(text string) bool {
	return len(text) <= MaxWatchLoad && !strings.ContainsFunc(text, func(r rune) bool { return !unicode.IsPrint(r) })
}

// validate refuses a request that no caller makes: a watch of nothing, a connection that is named by its plugin only, a root that is not a resource, a walk that is too deep, too
// many connections or types, a cursor that is too long, and a page load that is not a short printable text.
func (r *WatchRequest) validate() error {
	if r.Changes == nil && r.State == nil {
		return Invalid("A watch follows changes, state, or both.")
	}
	if !validLoad(r.Load) || !validLoad(r.Replaces) {
		return Invalid("A page load is a short printable text.")
	}
	if len(r.Cursor) > MaxWatchCursorBytes || !utf8.ValidString(r.Cursor) {
		return Invalid("The cursor is not one this call gave.")
	}
	if r.Changes == nil && r.Cursor != "" {
		return Invalid("A watch that follows no changes has no cursor.")
	}
	if r.State != nil {
		if err := ValidateTarget(Target{PluginID: r.State.PluginID, Route: connectionRoute(r.State.Connection), Reference: nil, page: nil}, TargetOptional); err != nil {
			return err
		}
	}
	if r.Changes != nil {
		return r.Changes.validate()
	}
	return nil
}

// CheckTargetLimit bounds the work of admitting a watch before visiting its targets or any of their types.
func (c *WatchChanges) CheckTargetLimit() error {
	left := MaxWatchTargets
	if c.Root != nil {
		left--
	}
	if len(c.Connections) <= left {
		for i := range c.Connections {
			left -= max(1, len(c.Connections[i].Types))
			if left < 0 {
				break
			}
		}
		if left >= 0 {
			return nil
		}
	}
	return Invalid("A watch names at most " + strconv.Itoa(MaxWatchTargets) + " connections, and types of a connection.")
}

func (c *WatchChanges) validate() error {
	if err := c.CheckTargetLimit(); err != nil {
		return err
	}
	for i := range c.Connections {
		connection := &c.Connections[i]
		if connection.PluginID == "" || connection.Connection == "" {
			return Invalid("Name a plugin and a connection together.")
		}
		if err := ValidateTarget(Target{PluginID: connection.PluginID, Route: connectionRoute(connection.Connection), Reference: nil, page: nil}, TargetConnection); err != nil {
			return err
		}
		for _, typ := range connection.Types {
			if typ == "" || !ValidText(typ) {
				return Invalid("A resource type is valid text.")
			}
		}
		if err := validateWatchScope(connection.Scope); err != nil {
			return err
		}
	}
	if root := c.Root; root != nil {
		if err := ValidateTarget(root.Target, TargetResource); err != nil {
			return err
		}
		if err := validateWalk(root.Up, root.Down, root.Relationships); err != nil {
			return err
		}
	}
	return nil
}

// targets lists what the watch reads, as a read names it: the connection of the root first, then the connections the watch names, each type of one a target of its own. None at
// all is every connection the caller may read.
func (c *WatchChanges) targets() []invocation.Target {
	named := make([]invocation.Target, 0, len(c.Connections)+1)
	if c.Root != nil {
		named = append(named, invocation.Target{Provider: c.Root.Target.PluginID, Connection: c.Root.Target.Route.Connection, ResourceType: "", Object: "", Action: "", Scope: nil})
	}
	for i := range c.Connections {
		connection := &c.Connections[i]
		if len(connection.Types) == 0 {
			named = append(named, invocation.Target{Provider: connection.PluginID, Connection: connection.Connection, ResourceType: "", Object: "", Action: "", Scope: nil})
			continue
		}
		for _, typ := range connection.Types {
			named = append(named, invocation.Target{Provider: connection.PluginID, Connection: connection.Connection, ResourceType: typ, Object: "", Action: "", Scope: nil})
		}
	}
	return named
}

// key writes what two watches must share to share an entry, as text that no two requests write alike: each text with its length, each list with its count.
func (c *WatchChanges) key(rk reachKey, detail Detail, findings bool) string {
	var text strings.Builder
	write := func(values ...string) {
		for _, value := range values {
			text.WriteString(strconv.Itoa(len(value)))
			text.WriteByte(':')
			text.WriteString(value)
		}
	}
	count := func(n int) {
		text.WriteString(strconv.Itoa(n))
		text.WriteByte(':')
	}
	write(rk.facts()...)
	count(int(detail))
	if findings {
		count(1)
	} else {
		count(0)
	}
	if c.Links == LinksAll {
		count(1)
	} else {
		count(0)
	}
	if c.Recorded {
		count(1)
	} else {
		count(0)
	}
	count(len(c.Connections))
	for i := range c.Connections {
		connection := &c.Connections[i]
		write(connection.PluginID, connection.Connection)
		count(len(connection.Types))
		write(connection.Types...)
		writeWatchScope(write, count, connection.Scope)
	}
	if c.Root == nil {
		count(0)
		return text.String()
	}
	count(1)
	c.Root.write(write, count)
	return text.String()
}

// write writes the root of a watch as the key of its entry does: the resource with its address and incarnation, and how it is followed.
func (r *WatchRoot) write(write func(...string), count func(int)) {
	write(r.Target.PluginID, r.Target.Route.Connection)
	address := r.Target.Reference.Address
	write(address.Provider, address.Authority, address.Type, address.ID)
	count(len(address.Scope))
	for _, entry := range address.Scope {
		write(entry.Dimension, entry.Value)
	}
	if incarnation := r.Target.Reference.Incarnation; incarnation != nil {
		count(1)
		write(*incarnation)
	} else {
		count(0)
	}
	count(r.Up)
	count(r.Down)
	count(len(r.Relationships))
	write(r.Relationships...)
	if r.Links {
		count(1)
	} else {
		count(0)
	}
}

// reachKey is what a reach depends on in the caller: its kind, the plugin and the session that the kind has, and the plugin and the connection of the grant of an automation, which is
// the one connection it reads; and never the owner or the window, so that two windows share what they read. If the rules of the reach read another fact of a caller, it goes here in
// the same change.
type reachKey struct {
	kind                         invocation.Kind
	plugin, session              string
	grantPlugin, grantConnection string
}

func reachKeyOf(principal invocation.Principal) reachKey {
	_, grantPlugin, grantConnection := principal.Grant()
	return reachKey{kind: principal.Kind(), plugin: principal.Plugin(), session: principal.Session(), grantPlugin: grantPlugin, grantConnection: grantConnection}
}

// facts lists what the key is made of as text, in the one order that everything that writes the key uses.
func (k reachKey) facts() []string {
	return []string{string(k.kind), k.plugin, k.session, k.grantPlugin, k.grantConnection}
}
