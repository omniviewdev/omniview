package actions

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// dependentsReadBound is how long a confirmation waits for the graph to count what depends on its target. A confirmation never waits on a read that is slower than this: it says that
// the graph gave no count, and asks. The review of a deletion reads under its own, longer deadline as well, and ends at whichever is sooner.
const dependentsReadBound = 5 * time.Second

// maxDependentTypeBytes bounds the name of a resource type that a count lists. A longer name, or one that is not plain display text, is left out of the list and counted in the total.
const maxDependentTypeBytes = 128

// DependentCounter counts what depends on one resource, for the confirmation of a destructive action. It reads as the person who is asked: the caller of ctx, never a wider reader, and it
// answers [access.NotCounted] for anything that kept it from an answer, so that a connection the person may not read and a connection with no history are answered alike.
type DependentCounter interface {
	CountDependents(ctx context.Context, plugin string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) access.DependentCounts
}

// SetDependents installs the counter of what depends on the target of a destructive action before the hub begins serving requests. A hub with none says that nothing was counted.
func (h *Hub) SetDependents(counter DependentCounter) { h.dependents = counter }

// CountDependents counts what depends on one resource for a confirmation, as the caller of ctx, and never for longer than the bound of a confirmation. What it returns is
// the counter's answer cut to what a question may carry (see [access.DependentCounts]); a hub with no counter, and a counter that did not answer, give [access.NotCounted].
func (h *Hub) CountDependents(ctx context.Context, plugin string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) access.DependentCounts {
	if h.dependents == nil || ctx.Err() != nil {
		return access.NotCounted()
	}
	ctx, cancel := context.WithTimeout(ctx, dependentsReadBound)
	defer cancel()
	counts := h.dependents.CountDependents(ctx, plugin, route, reference)
	if ctx.Err() != nil {
		return access.NotCounted()
	}
	return boundDependentCounts(counts)
}

// countEach counts what depends on each of the resources of one batch, under one bound for the whole batch.
func (h *Hub) countEach(ctx context.Context, plugin string, requests []resourcev2.ActionRequest) []access.DependentCounts {
	ctx, cancel := context.WithTimeout(ctx, dependentsReadBound)
	defer cancel()
	counts := make([]access.DependentCounts, len(requests))
	for i := range requests {
		counts[i] = h.CountDependents(ctx, plugin, requests[i].Route, requests[i].Reference)
	}
	return counts
}

// asksDependents says whether the confirmation of this run carries the count of what depends on its target: a destructive action on one resource instance that a window started. The
// window is the one caller that is a person; an agent's question is the relay's own, and an automation's is put to the approver of its grant.
func asksDependents(ctx context.Context, descriptor *sdkaction.Descriptor) bool {
	return humanInvocation(ctx) && descriptor.Scope == sdkaction.ScopeInstance && descriptor.Effect == sdkaction.EffectDestructive
}

// boundDependentCounts cuts an answer to what a question may carry. A count has one of two shapes, a total or the reason there is none; a type that is named by more than the bound, or in words that
// are not plain display text, is left out of the list and stays in the total.
func boundDependentCounts(counts access.DependentCounts) access.DependentCounts {
	if counts.Total == nil || counts.Total.N < 0 {
		return access.NotCounted()
	}
	total := *counts.Total
	listed := make([]access.DependentCount, 0, min(len(counts.ByType), access.MaxDependentTypes))
	omitted := counts.OmittedTypes
	for _, one := range counts.ByType {
		if one.N <= 0 {
			continue
		}
		if len(listed) >= access.MaxDependentTypes || !plainDependentType(one.Type) {
			omitted++
			continue
		}
		listed = append(listed, one)
	}
	slices.SortStableFunc(listed, func(a, b access.DependentCount) int { return strings.Compare(a.Type, b.Type) })
	return access.DependentCounts{Total: &total, ByType: listed, OmittedTypes: omitted, Partial: counts.Partial, Reason: ""}
}

func plainDependentType(name string) bool {
	if name == "" || len(name) > maxDependentTypeBytes || !utf8.ValidString(name) {
		return false
	}
	clean, ok := apperror.PublicText(name, maxDependentTypeBytes)
	return ok && clean == name
}
