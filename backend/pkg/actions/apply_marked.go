package actions

import (
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The places of an apply's objects that may be secret, by the host's one rule (see [ApplyPlan.Covered]), are hidden in every list of it as a hidden
// member is. The rule reads a whole object, so it is asked of both sides of a diff, and a place covered in either is hidden.

// covered is a tree of the covered places of one object, by member name and list index.
type covered struct {
	marked bool
	under  map[string]*covered
}

func coveredTree(paths [][]string) *covered {
	root := &covered{marked: false, under: map[string]*covered{}}
	for _, path := range paths {
		at := root
		for _, segment := range path {
			next := at.under[segment]
			if next == nil {
				next = &covered{marked: false, under: map[string]*covered{}}
				at.under[segment] = next
			}
			at = next
		}
		at.marked = true
	}
	return root
}

func (c *covered) child(token string) *covered {
	if c == nil {
		return nil
	}
	return c.under[token]
}

// markedScope is a privacy scope with the covered places of the two objects of a diff beneath it.
type markedScope struct {
	inner         ApplyScope // nil: nothing else is hidden
	before, after *covered
}

func (s markedScope) Member(token string) ApplyScope { return s.between(token, token) }

// between is the scope of an item of a list that stands at one index before and at another after.
func (s markedScope) between(was, now string) markedScope {
	var inner ApplyScope
	if s.inner != nil {
		inner = s.inner.Member(now)
	}
	return markedScope{inner: inner, before: s.before.child(was), after: s.after.child(now)}
}

func (s markedScope) Hidden() bool {
	return s.inner != nil && s.inner.Hidden() || s.before != nil && s.before.marked || s.after != nil && s.after.marked
}

func (s markedScope) Declares(name string) bool { return s.inner != nil && s.inner.Declares(name) }

// moved answers every member with one scope: the parent of an item that stands at another index than it did.
type moved struct {
	ApplyScope
	item ApplyScope
}

func (s moved) Member(string) ApplyScope { return s.item }

// scope is what may be shown of a diff of two objects, and whether no value of it may: where the rule cannot say, none is.
func (plan ApplyPlan) scope(before, after resourcev2.Value) (ApplyScope, bool) {
	if plan.Covered == nil {
		return plan.Privacy, plan.Sensitive
	}
	was, wasErr := plan.Covered(before)
	now, nowErr := plan.Covered(after)
	if wasErr != nil || nowErr != nil {
		return plan.Privacy, true
	}
	return markedScope{inner: plan.Privacy, before: coveredTree(was), after: coveredTree(now)}, plan.Sensitive
}
