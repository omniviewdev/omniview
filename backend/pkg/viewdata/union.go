package viewdata

import (
	"slices"
	"time"
)

// The union arm answers the bindings of the source union: one type, read in several connections of one plugin. The view of the binding tells its window which connections those are
// and how each stands. The rows of a connection come in a view of its own, an ordinary view of a resources binding that the host opened for the window: the window syncs it, and
// refreshes it, as any other. The host closes it with the union, or as soon as nothing of the connection may be shown.

// KindUnion is the kind of the event that tells a window how the connections of a union binding stand.
const KindUnion = "union"

const (
	// MaxUnionConnections is the most connections that one list reads.
	MaxUnionConnections = 14
	// MaxUnionRows is the most rows that the connections of one list give together: a window holds and sorts them all. Measured in WebKit with ten connections of Pods: with 50,000 rows a changed row is drawn after
	// 0.1 s and the page holds 0.5 to 0.8 GB, and with 100,000 after 0.26 s and 0.7 to 1.3 GB.
	MaxUnionRows = 50_000
)

// UnionState says how a connection of a list stands. Of every state but [UnionReady] and [UnionStale] the window shows no row.
type UnionState string

// The states of a connection of a list. They are declared together, in one block of one file.
const (
	// UnionWaiting: the host reads some connections at a time, and this one is not among them yet.
	UnionWaiting UnionState = "waiting"
	// UnionReading: it is being read, and has given nothing.
	UnionReading UnionState = "reading"
	// UnionReady: its rows are there and are kept current.
	UnionReady UnionState = "ready"
	// UnionStale: it stopped answering. Its rows are those of Since.
	UnionStale UnionState = "stale"
	// UnionNotConnected: it was never connected, or a person disconnected it. Reading a list connects nothing.
	UnionNotConnected UnionState = "notConnected"
	// UnionConnecting: somebody connects it now.
	UnionConnecting UnionState = "connecting"
	// UnionNeedsSignIn: it waits for a person to sign in.
	UnionNeedsSignIn UnionState = "needsSignIn"
	// UnionNoAnswer: it did not answer in time.
	UnionNoAnswer UnionState = "noAnswer"
	// UnionDenied: the person may not list the type there.
	UnionDenied UnionState = "denied"
	// UnionAccessLost: it gave rows, and the access to them ended.
	UnionAccessLost UnionState = "accessLost"
	// UnionKindNotServed: it has no such type.
	UnionKindNotServed UnionState = "kindNotServed"
	// UnionTooLarge: it holds more than the host lists of one connection, or than is left of the list.
	UnionTooLarge UnionState = "tooLarge"
	// UnionFailed: it could not be read, and Code says of what class that is.
	UnionFailed UnionState = "failed"
	// UnionMoved: its name leads to another system now, which a person has not confirmed.
	UnionMoved UnionState = "moved"
	// UnionRemoved: its plugin no longer lists it.
	UnionRemoved UnionState = "removed"
	// UnionPluginOff: its plugin does not run.
	UnionPluginOff UnionState = "pluginOff"
	// UnionOverCount: the folder has more connections than one list reads, and this one is past them.
	UnionOverCount UnionState = "overCount"
)

// Shows says that the window shows the rows of a connection in the state.
func (s UnionState) Shows() bool { return s == UnionReady || s == UnionStale }

// UnionPayload is what the union arm tells a window, whole each time.
type UnionPayload struct {
	// Members are the connections of the list, in the order in which they were chosen or stand in the folder.
	Members []UnionMember `json:"members"`
	// Name is that of the folder, and FolderGone says that it is no longer there: the list keeps the connections that it had.
	Name       string `json:"name,omitempty"`
	FolderGone bool   `json:"folderGone,omitempty"`
	// Others are the connections of the folder that are of other plugins. Unnamed counts those that nobody can name yet, and Unsure says that the rule of the folder does not say all.
	Others  []UnionOther `json:"others,omitempty"`
	Unnamed int          `json:"unnamed,omitempty"`
	Unsure  bool         `json:"unsure,omitempty"`
	// MaxRows is the most rows that the list holds: what a connection that is too large was measured by.
	MaxRows int `json:"maxRows"`
}

// UnionMember is one connection of a list.
type UnionMember struct {
	Connection string     `json:"connection"`
	Name       string     `json:"name,omitempty"`
	State      UnionState `json:"state"`
	// Code is the reviewed code of a failure, and Since is when what is shown was so, of a connection that is stale.
	Code  string    `json:"code,omitempty"`
	Since time.Time `json:"since,omitzero"`
	// Rows is how many it gave, and Complete says that those are all.
	Rows     int  `json:"rows"`
	Complete bool `json:"complete,omitempty"`
	// MaySameAs is a connection before it in the list that may lead to the same system: all that is known of the two is equal. It is a hint for a person and no proof, since a system that was restored from a copy of another
	// says the same of itself. The rows of both are told.
	MaySameAs string `json:"maySameAs,omitempty"`
	// View is the view that gives its rows, for the window to sync. A window drops the rows of a view that is no longer named.
	View *Opened `json:"view,omitempty"`
}

// UnionOther is a connection of the folder that the list does not read.
type UnionOther struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	Name       string `json:"name,omitempty"`
}

// StateOfUnion is the state of a union binding: what its connections say together. It is ready once one of them gave rows, or none is about to, and complete only when each of them gave all and the folder names them all.
func StateOfUnion(key Key, payload *UnionPayload) DataState {
	members := payload.Members
	s := DataState{
		Phase: PhaseReady, Freshness: FreshnessLive, Coverage: CoverageComplete, HeldCoverage: "", Truncated: TruncationNone, AsOf: time.Time{},
		Source: StateSource{Owner: OwnerSessions, Key: key.String()}, Error: nil,
	}
	if payload.Unnamed != 0 || payload.Unsure {
		s.Coverage = CoveragePartial
	}
	shows, coming := false, false
	for i := range members {
		m := &members[i]
		shows = shows || m.State == UnionReady || m.State == UnionStale
		coming = coming || m.State == UnionWaiting || m.State == UnionReading
		if m.State == UnionStale {
			s.Freshness = FreshnessStale
		}
		if m.State != UnionReady || !m.Complete {
			s.Coverage = CoveragePartial
		}
	}
	if !shows && coming {
		s.Phase, s.Freshness, s.Coverage = PhaseLoading, FreshnessStale, CoverageUnknown
	}
	return s
}

func (r *reader) union() Binding {
	var b UnionBinding
	readText(r, "plugin", &b.Plugin)
	readText(r, "type", &b.Type)
	readText(r, "folder", &b.Folder)
	readText(r, "representation", &b.Representation)
	if _, named := r.members["connections"]; named {
		r.value("connections", &b.Connections)
	}
	if _, named := r.members[memberScope]; named {
		r.value(memberScope, &b.Scope)
	}
	return b
}

func (b UnionBinding) validate() error {
	if err := checkText("plugin", b.Plugin, true); err != nil {
		return err
	}
	if err := checkText("type", b.Type, true); err != nil {
		return err
	}
	if err := checkText("representation", b.Representation, false); err != nil {
		return err
	}
	if err := checkText("folder", b.Folder, false); err != nil {
		return err
	}
	if (b.Folder == "") == (len(b.Connections) == 0) {
		return refuse("connections", "or a folder is required, and not both")
	}
	if len(b.Connections) > MaxUnionConnections {
		return overCap("connections", MaxUnionConnections, "entries")
	}
	for i, connection := range b.Connections {
		if err := checkText("connections", connection, true); err != nil {
			return err
		}
		if slices.Contains(b.Connections[:i], connection) {
			return refuse("connections", "names an entry twice")
		}
	}
	return checkScope(memberScope, b.Scope)
}

// SameRows says that two bindings read the same type in the same way, so that a list can go from one to the other and keep the rows of the connections that both name.
func (b UnionBinding) SameRows(other UnionBinding) bool {
	b.Connections, b.Folder, other.Connections, other.Folder = []string{"-"}, "", []string{"-"}, ""
	mine, _, err := b.checked()
	if err != nil {
		return false
	}
	theirs, _, err := other.checked()
	if err != nil {
		return false
	}
	left, leftErr := marshalBinding(mine)
	right, rightErr := marshalBinding(theirs)
	return leftErr == nil && rightErr == nil && string(left) == string(right)
}
