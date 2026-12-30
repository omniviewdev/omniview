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
	// LendingNotLent is what the owner does not offer: what it does not export and what is never lent. It is one reason,
	// so that a borrower does not learn which types of an owner are sensitive.
	LendingNotLent LendingReason = "not-lent"
	// LendingNotAsked is what the borrower was not allowed: what its manifest does not ask, and what the owner offers of
	// a required connection that is not granted as a whole.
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
	// Asked says that the contributor's manifest asks the operation on the type, Exported that the owner's exports hold
	// that pair, and Granted that the grant of the two manifests allows it.
	Asked, Exported, Granted bool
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
	case !terms.Asked, terms.Exported && !terms.Granted:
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

// Lenders answers the terms of a lending of each of some types for one operation, in their order, from the manifests and
// the owner's catalog as they are now. The types are asked together, so that the manifests are read once for them all. It
// asks no plugin: what it reads, the host holds.
type Lenders interface {
	Terms(ctx context.Context, contributor string, owner Key, operation string, types []string) ([]Terms, error)
}

// WithLending gives the policy what lends between plugins. Without it nothing is lent.
func WithLending(lenders Lenders) Option { return func(p *Policy) { p.lenders = lenders } }

// MayRead says whether contributor may read objects of one type of owner's connection: `get` for one object and for a
// linked row, `enumerate` for a list. It gives nothing by itself: who reads for a person must be let to read the
// connection too. It is never asked for a write.
func (p *Policy) MayRead(ctx context.Context, contributor invocation.Principal, owner Key, typ, operation string) Lending {
	return p.MayReadEach(ctx, contributor, owner, operation, []string{typ})[0]
}

// MayReadEach is [Policy.MayRead] of each of some types of one connection, in their order, with the manifests of the two
// plugins read once for them all.
func (p *Policy) MayReadEach(ctx context.Context, contributor invocation.Principal, owner Key, operation string, types []string) []Lending {
	answers := make([]Lending, len(types))
	answer := func(one Lending) []Lending {
		for i := range answers {
			answers[i] = one
		}
		return answers
	}
	refused := Lending{State: LendingRefused, Reason: LendingNotAsked}
	plugin := contributor.Plugin()
	switch {
	case plugin == "":
		return answer(refused)
	case plugin == owner.Plugin:
		return answer(Judge(plugin, owner, Terms{Running: false, Asked: false, Exported: false, Granted: false, Listed: false, NeverLent: false}))
	case p.lenders == nil:
		return answer(refused)
	}
	terms, err := p.lenders.Terms(ctx, plugin, owner, operation, types)
	if err != nil || len(terms) != len(types) {
		return answer(Lending{State: LendingUnknown, Reason: LendingNotRead})
	}
	for i := range terms {
		answers[i] = Judge(plugin, owner, terms[i])
	}
	return answers
}
