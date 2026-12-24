package access

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// What a plugin may read of another plugin's connection. One function decides it, [Judge], for every reader: the calls
// of a plugin's backend through a borrowed connection, and its windows.

// LendingState says whether a type may be read.
type LendingState string

const (
	Lent           LendingState = "lent"
	LendingRefused LendingState = "refused"
	// LendingUnknown says that it cannot be told yet: the owner's catalog, which says what a type holds, is not read.
	LendingUnknown LendingState = "unknown"
)

// LendingReason says why.
type LendingReason string

const (
	// LendingOwn is the contributor's own plugin.
	LendingOwn     LendingReason = "own"
	LendingGranted LendingReason = "granted"
	// LendingNotLent is what the owner does not export and what is never lent. It is one reason, so that a borrower does
	// not learn which types of an owner are sensitive.
	LendingNotLent    LendingReason = "not-lent"
	LendingNotAsked   LendingReason = "not-asked"
	LendingNotRunning LendingReason = "not-running"
	LendingNotRead    LendingReason = "not-read"
)

// Lending is the answer of [Judge].
type Lending struct {
	State  LendingState
	Reason LendingReason
}

// Terms is what the host knows, at the time of a call, of one type and of the two plugins.
type Terms struct {
	// Running says that the owner and the contributor run as the ones the call is of.
	Running bool
	// Asked says that the contributor's manifest names the type, and Exported that the owner's exports cover it.
	Asked, Exported bool
	// Listed says that the owner's catalog of the connection has been read and says what the type holds, and NeverLent
	// that its descriptor there marks it sensitive or hidden from agents.
	Listed, NeverLent bool
}

// Judge says whether the plugin contributor may read objects of a type of owner's connection.
func Judge(contributor string, owner Key, terms Terms) Lending {
	refused := func(reason LendingReason) Lending { return Lending{State: LendingRefused, Reason: reason} }
	switch {
	case contributor == owner.Plugin:
		return Lending{State: Lent, Reason: LendingOwn}
	case !terms.Running:
		return refused(LendingNotRunning)
	case !terms.Asked:
		return refused(LendingNotAsked)
	case !terms.Exported:
		return refused(LendingNotLent)
	case !terms.Listed:
		return Lending{State: LendingUnknown, Reason: LendingNotRead}
	case terms.NeverLent:
		return refused(LendingNotLent)
	}
	return Lending{State: Lent, Reason: LendingGranted}
}

// Lenders answers the terms of a lending for one operation, from the manifests and the owner's catalog as they are now.
// It asks no plugin: what it reads, the host holds.
type Lenders interface {
	Terms(ctx context.Context, contributor string, owner Key, typ, operation string) (Terms, error)
}

// WithLending gives the policy what lends between plugins. Without it nothing is lent.
func WithLending(lenders Lenders) Option { return func(p *Policy) { p.lenders = lenders } }

// MayRead says whether contributor may read objects of one type of owner's connection: `get` for one object and for a
// linked row, `enumerate` for a list. It gives nothing by itself: who reads for a person must be let to read the
// connection too. It is never asked for a write.
func (p *Policy) MayRead(ctx context.Context, contributor invocation.Principal, owner Key, typ, operation string) Lending {
	refused := Lending{State: LendingRefused, Reason: LendingNotAsked}
	plugin := contributor.Plugin()
	if plugin == "" {
		return refused
	}
	if plugin == owner.Plugin {
		return Judge(plugin, owner, Terms{Running: false, Asked: false, Exported: false, Listed: false, NeverLent: false})
	}
	if p.lenders == nil {
		return refused
	}
	terms, err := p.lenders.Terms(ctx, plugin, owner, typ, operation)
	if err != nil {
		return Lending{State: LendingUnknown, Reason: LendingNotRead}
	}
	return Judge(plugin, owner, terms)
}
