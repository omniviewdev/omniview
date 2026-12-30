package hostgraph

import (
	"context"
	"fmt"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// Sensitivity says what a writer may record of a member.
type Sensitivity uint8

const (
	// Recorded says that the labels and the attributes a writer gives are recorded with its members.
	Recorded Sensitivity = iota + 1
	// Sensitive says that the writer records the identity, the keys and the relationships of its members and no label and no attribute, whatever it gives: it is the
	// promise a plugin makes by declaring a type sensitive, kept by the host for the populations it writes.
	Sensitive
)

// Valid reports whether the value is a sensitivity: a writer says which it is, and the zero value says none.
func (s Sensitivity) Valid() bool { return s == Recorded || s == Sensitive }

// Fate says what a writer says of one scope of its type.
type Fate uint8

const (
	// Listed says that the members are all there is in the scope: the host records them as a complete snapshot, so that the history closes the members of the scope that
	// the listing leaves out, and observes the scope. It is the zero value.
	Listed Fate = iota
	// Ended says that the scope is over: the host records an empty complete snapshot, so that the history closes every member it holds of the scope, and stops observing
	// the scope. What the history recorded stays as history, and ages out with it. The host owes the history the closing until it has taken it, so that a writer may forget the
	// scope as soon as it says so.
	Ended
	// Unvouched says that the writer cannot say what the scope holds now, as when its source is not running: the host writes nothing and stops observing the scope, and the
	// members stay as they were last seen. The history claims nothing of what happens meanwhile.
	Unvouched
)

// Listing is what a writer says of one scope of its type.
type Listing struct {
	// Scope is the scope key of the population (see [graphhistory.ScopeKey]).
	Scope string
	// Members are all the members of the scope when Fate is [Listed], in no order. Each is a resource of the population: its name, labels, keys and edges are the
	// history's (see [graphhistory.Upsert]). The host sets the scope of each to the scope of the listing. It is ignored for any other fate.
	Members []graphhistory.Upsert
	Fate    Fate
	// Owner names who the changes of the scope are counted against, as a plugin is for its connections: the host writes at most [ChangesPerInterval] updates of the scopes of
	// one owner in each [ChangeInterval], so that one owner's churn does not age out the history of the others in the cap they share. The empty owner is no one's, and its
	// scopes are not bounded.
	Owner string
}

// Marks counts what the host and its writers left out of what they record of the host, by why. A mark says that the record is not whole, and never what was left out: no
// name and no value is in it.
type Marks struct {
	// OverCap counts the members that a writer left out for the bound it states on what it lists.
	OverCap int
	// Withheld counts the values that a writer does not record because they are of a sensitive kind, and the history keeps no hash of one yet.
	Withheld int
	// Invalid counts the members that the history cannot hold: text it cannot take, or a name that another member of the listing has.
	Invalid int
	// KeysRefused counts the keys that a plugin listed from its own configuration and that a writer left out because the table of core kinds refuses them.
	KeysRefused int
}

// Marked is a writer that counts what it left out, which the host adds to its own count ([Host.Marks]).
type Marked interface {
	Marks() Marks
}

// Keyed is what a writer that lists nodes that hold keys also implements: it returns them, for the joins of those keys with the resources that no history holds.
type Keyed interface {
	Keyed() []Node
}

// Node is a node of the host environment that carries keys, as its writer listed it last. Whether the history holds it, and who may read it, is not said.
type Node struct {
	Type  string
	Scope string
	Name  string
	// Keys are not the caller's to change.
	Keys []graphhistory.Key
}

// Writer is the one writer of one type of the host environment. See the package documentation for how the host runs it and how a later writer copies it.
type Writer interface {
	// Name is the name of the writer and the type of its populations: "omniview/" and a word, as "omniview/connection". No two writers have one name, so that a type
	// has one writer.
	Name() string
	// Sensitivity says what the writer may record of a member.
	Sensitivity() Sensitivity
	// Lists says what the host sees now of the type, one [Listing] for each scope it has something to say of. The topic says which part of the type changed, in the words of
	// the writer: the empty topic is the whole type, and any other is the part that [Host.WakeTopic] named, so that a change of one plugin's connections lists that plugin's
	// scopes and no other. A scope that a call leaves out is left as it is. It fails only when it cannot say what the listings are: the host then records nothing, says that
	// it lost its place (what it observed of the populations is no longer known), and asks again after a wait. It never takes the failure for an empty list.
	Lists(ctx context.Context, topic string) ([]Listing, error)
	// Remembers tells the writer the scopes of its type that the history holds a live resource of, before the first listing of a run and again when the history asks for a
	// population: what an earlier run recorded, or the history refused to close, and the writer lists no more is its to end, with an [Ended] listing, and nothing else will, for
	// the history keeps live state for good.
	Remembers(scopes []string)
}

// batch is how many members one frame carries to the history.
const batch = 512

// validate refuses a set of writers that cannot be written together: a writer that is no writer of the host environment, one with no sensitivity, and a type that has two
// writers.
func validate(writers []Writer) error {
	seen := make(map[string]struct{}, len(writers))
	for _, w := range writers {
		name := w.Name()
		if !strings.HasPrefix(name, Prefix) || len(name) == len(Prefix) || !graphhistory.ValidText(name) {
			return fmt.Errorf("hostgraph: the name of a writer begins with %q and a word, and is text the history can hold", Prefix)
		}
		if !w.Sensitivity().Valid() {
			return fmt.Errorf("hostgraph: the writer %q does not say what it may record", name)
		}
		if _, repeated := seen[name]; repeated {
			return fmt.Errorf("hostgraph: the type %q has two writers", name)
		}
		seen[name] = struct{}{}
	}
	return nil
}

// prepare holds what a writer said of a scope to what the history takes, and returns how many members it left out. A sensitive writer records no label and no attribute,
// whatever it gave; a member that is not within the bounds of the history, or that names a resource another member of the listing names, is left out and counted, so that
// one bad member never costs the others. It reports false for a listing whose scope the history cannot hold: the listing is left out whole.
func prepare(sensitivity Sensitivity, listing Listing) (Listing, int, bool) {
	if _, err := graphhistory.ParseScopeKey(listing.Scope); err != nil || !graphhistory.ValidText(listing.Scope) {
		return Listing{Scope: "", Members: nil, Fate: Listed, Owner: ""}, max(1, len(listing.Members)), false
	}
	if listing.Fate != Listed {
		return Listing{Scope: listing.Scope, Members: nil, Fate: listing.Fate, Owner: listing.Owner}, 0, true
	}
	kept, leftOut := listing.Members[:0], 0
	named := make(map[string]struct{}, len(listing.Members))
	for _, member := range listing.Members {
		member.Scope = listing.Scope
		if sensitivity == Sensitive {
			member.Labels, member.WithheldLabels, member.Attributes = nil, nil, nil
		}
		if _, repeated := named[member.Name]; repeated || member.Validate() != nil {
			leftOut++
			continue
		}
		named[member.Name] = struct{}{}
		kept = append(kept, member)
	}
	return Listing{Scope: listing.Scope, Members: kept, Fate: Listed, Owner: listing.Owner}, leftOut, true
}
