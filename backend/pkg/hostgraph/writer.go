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

// Listing is the complete list of one population of a writer: the members of one scope of its type, as the host sees them now.
type Listing struct {
	// Scope is the scope key of the population (see [graphhistory.ScopeKey]). A writer whose type has no scope lists the empty scope, which is every scope of the type.
	Scope string
	// Members are all the members of the scope, in no order. Each is a resource of the population: its name, labels, keys and edges are the history's (see
	// [graphhistory.Upsert]). The host sets the scope of each to the scope of the listing.
	Members []graphhistory.Upsert
}

// Writer is the one writer of one type of the host environment. See the package documentation for how the host runs it and how a later writer copies it.
type Writer interface {
	// Name is the name of the writer and the type of its populations: "omniview/" and a word, as "omniview/connection". No two writers have one name, so that a type
	// has one writer.
	Name() string
	// Sensitivity says what the writer may record of a member.
	Sensitivity() Sensitivity
	// Lists says what the host sees of the type now, one listing for each scope that it can vouch for: it lists a scope only when it knows every member of it, so that
	// the history closes the members of the scope that the listing leaves out, and a scope that is not listed is not claimed to hold nothing. A scope that was listed
	// and is not any more is one that the host has stopped observing: the members it recorded stay as they were last seen. The listings hold members that nothing else
	// holds, for the history takes them over. It fails only when it cannot say what the listings are: the host then records nothing, says that it lost its place (what
	// it observed of the populations is no longer known), and asks again after a wait. It never takes the failure for an empty list.
	Lists(ctx context.Context) ([]Listing, error)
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

// prepared is what the history can hold of the listings of a writer, and how many members it left out.
type prepared struct {
	listings []Listing
	// leftOut counts the members that the history cannot hold, the members that a listing named twice, and the members of a listing whose scope is not one the history
	// can hold or that another listing of the writer has.
	leftOut int
}

// prepare holds what a writer listed to what the history takes. A sensitive writer records no label and no attribute, whatever it listed; a member that is not within the
// bounds of the history, or that names a resource another member of its listing names, is left out and counted, and a listing of a scope that is not one the history can
// hold, or that another listing has, is left out whole: one bad member never costs the others. The listings and their members are filtered in place.
func prepare(sensitivity Sensitivity, listings []Listing) prepared {
	out := prepared{listings: listings[:0], leftOut: 0}
	scopes := make(map[string]struct{}, len(listings))
	for _, listing := range listings {
		_, repeated := scopes[listing.Scope]
		if _, err := graphhistory.ParseScopeKey(listing.Scope); err != nil || repeated {
			out.leftOut += max(1, len(listing.Members))
			continue
		}
		scopes[listing.Scope] = struct{}{}
		members, leftOut := keep(sensitivity, listing)
		out.leftOut += leftOut
		out.listings = append(out.listings, Listing{Scope: listing.Scope, Members: members})
	}
	return out
}

// keep returns the members of a listing that the history can hold, each in the scope of the listing, and how many it left out.
func keep(sensitivity Sensitivity, listing Listing) ([]graphhistory.Upsert, int) {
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
	return kept, leftOut
}
