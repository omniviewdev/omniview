package actions

import (
	"context"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// dependentsReadBound is how long a confirmation waits, in all, for the graph to count what depends on its targets. A confirmation never waits on a read that is slower than this: it
// says that the graph gave no count, and asks. The review of a deletion counts after its verified evidence is read, under what is left of its own deadline, and ends at whichever is sooner.
const dependentsReadBound = 5 * time.Second

// CountWait is how long a delete's question waits for what the graph says depends on its targets: the count is a courtesy, and the question goes out without it.
const CountWait = 300 * time.Millisecond

// linkReadMargin is how far inside the bound of a question its link reads are told to stop, and the question stops waiting for them, so that they never cost a count.
const linkReadMargin = 500 * time.Millisecond

// shortWaitMarginShare keeps a short wait from being all margin: the link reads of one stop no earlier than a fifth of what is left of it.
const shortWaitMarginShare = 5

// A count that never returns keeps what it holds: a place of the pool that every read of the views shares (16 reads, 8 for a window). The caller stops waiting at its bound, so the places are
// held by the reads and not by the questions, and a person who deletes again and again while the graph hangs would take the whole pool. The hub caps the counts that are still outstanding, for
// each window and in all, well below the pool and the quota of a window, so that the reads of the views always have places left. Past a cap a count is the word that the graph gave none, at once,
// and the counter is not asked.
const (
	maxOutstandingCountsPerWindow = 2
	maxOutstandingCounts          = 4
)

// countSlots counts the reads of counts that have not returned, in all and for each caller.
type countSlots struct {
	mu      sync.Mutex
	total   int
	byOwner map[invocation.Principal]int
	// freed is closed when a place is given back, for who waits for one.
	freed chan struct{}
}

// wait takes a place for a read of owner as soon as there is one, while ctx lasts.
func (s *countSlots) wait(ctx context.Context, owner invocation.Principal) bool {
	for {
		s.mu.Lock()
		if s.freed == nil {
			s.freed = make(chan struct{})
		}
		freed := s.freed
		s.mu.Unlock()
		if s.take(owner) {
			return true
		}
		select {
		case <-freed:
		case <-ctx.Done():
			return false
		}
	}
}

// take reserves a place for a read of owner, and says whether there was one.
func (s *countSlots) take(owner invocation.Principal) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.total >= maxOutstandingCounts || s.byOwner[owner] >= maxOutstandingCountsPerWindow {
		return false
	}
	if s.byOwner == nil {
		s.byOwner = make(map[invocation.Principal]int)
	}
	s.total++
	s.byOwner[owner]++
	return true
}

// give returns the place of a read that has ended.
func (s *countSlots) give(owner invocation.Principal) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.total--
	if s.freed != nil {
		close(s.freed)
		s.freed = nil
	}
	if s.byOwner[owner]--; s.byOwner[owner] <= 0 {
		delete(s.byOwner, owner)
	}
}

// maxDependentTypeBytes bounds the name of a resource type that a count lists. A longer name, or one that is not plain display text, is left out of the list and counted in the total.
const maxDependentTypeBytes = 128

// DependentCounter counts what depends on one resource, for the confirmation of a destructive action. It reads as the person who is asked: the caller of ctx, never a wider reader, and it
// answers [access.NotCounted] for anything that kept it from an answer, so that a connection the person may not read and a connection with no history are answered alike.
type DependentCounter interface {
	CountDependents(ctx context.Context, plugin string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) access.DependentCounts
}

// LinkReader reads what keys link to one resource, for the same question. A [DependentCounter] that is one too is asked both about a target, side by side and in one place of the counts that are outstanding. It reads as the person who is asked, and
// answers [access.LinksNotChecked] for anything that kept it from an answer, and nil where it read everything and nothing is linked.
type LinkReader interface {
	LinkedResources(ctx context.Context, plugin string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) *access.LinkedEvidence
}

// TargetEvidence is what the graph says of one target of a question.
type TargetEvidence struct {
	Counts access.DependentCounts
	// Linked is nil where the question carries no linked resources.
	Linked *access.LinkedEvidence
}

// SetDependents installs the counter of what depends on the target of a destructive action before the hub begins serving requests. A hub with none says that nothing was counted.
func (h *Hub) SetDependents(counter DependentCounter) { h.dependents = counter }

// DependentTarget is a resource whose dependents a confirmation counts.
type DependentTarget struct {
	Route     resourcev2.AccessRoute
	Reference resourcev2.ResourceReference
}

// Evidence is what the graph says of one resource for a confirmation, as the caller of ctx. See [Hub.EvidenceEach].
func (h *Hub) Evidence(ctx context.Context, plugin string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) TargetEvidence {
	return h.EvidenceEach(ctx, plugin, []DependentTarget{{Route: route, Reference: reference}})[0]
}

// EvidenceEach reads what depends on each of the targets, and what keys link to it, in order, as the caller of ctx, under one bound for all of them. A target whose count did not finish by then, and every target after
// it, is [access.NotCounted]. What it returns is the counter's answer cut to what a question may carry (see [access.DependentCounts]); a hub with no counter gives [access.NotCounted]. The wait
// of the caller ends at the bound whether or not the counter returns: a count that is still running is asked to stop, and keeps what it holds until it does.
func (h *Hub) EvidenceEach(ctx context.Context, plugin string, targets []DependentTarget) []TargetEvidence {
	evidence := make([]TargetEvidence, len(targets))
	links, _ := h.dependents.(LinkReader)
	for i := range evidence {
		evidence[i] = TargetEvidence{Counts: access.NotCounted(), Linked: nil}
		if links != nil {
			evidence[i].Linked = new(access.LinksNotChecked())
		}
	}
	if h.dependents == nil {
		return evidence
	}
	ctx, cancel := context.WithTimeout(ctx, h.dependentsBound)
	defer cancel()
	h.readTargets(ctx, plugin, targets, evidence, true)
	return evidence
}

// LinksEach reads what keys link to each of the targets and counts nothing, for a delete that has its yes: the count is no part of what the yes was to, and is not waited for. What the question showed of the
// links is part of it, so the read waits for a place among the outstanding ones, for as long as ctx lasts.
func (h *Hub) LinksEach(ctx context.Context, plugin string, targets []DependentTarget) []TargetEvidence {
	evidence := make([]TargetEvidence, len(targets))
	_, links := h.dependents.(LinkReader)
	for i := range evidence {
		evidence[i] = TargetEvidence{Counts: access.NotCounted(), Linked: nil}
		if links {
			evidence[i].Linked = new(access.LinksNotChecked())
		}
	}
	if !links {
		return evidence
	}
	h.readTargets(ctx, plugin, targets, evidence, false)
	return evidence
}

// readTargets asks the counter about each target in turn, and what keys link to each in turn beside it, and waits for them only as long as ctx lasts, and for the links only as long as their reads were given. The counts and the links run apart, so
// that no link read costs a count. Each runs on its own goroutine, which ends when its reads return, so that whatever it holds (a place of the graph's read pool) is held until the work is over, and the caller is not held with it. The two share one
// place of the outstanding counts, given back when both have ended. evidence holds what a read that gave nothing is answered with, and keeps it for such a read.
func (h *Hub) readTargets(ctx context.Context, plugin string, targets []DependentTarget, evidence []TargetEvidence, count bool) {
	request, _ := invocation.FromContext(ctx)
	owner := request.Principal()
	if len(targets) == 0 {
		return
	}
	// A count that finds no place is the word that the graph gave none; links that a yes is held to wait for one.
	if placed := h.countSlots.take(owner); !placed && (count || !h.countSlots.wait(ctx, owner)) {
		return
	}
	counter := h.dependents
	links, reads := counter.(LinkReader)
	var running atomic.Int32
	running.Store(readerCount(count, reads)) // Counts and links are read apart, each on a goroutine of its own.
	ended := func() {
		if running.Add(-1) == 0 {
			h.countSlots.give(owner)
		}
	}
	counted := countEach(ctx, counter, plugin, targets, count, ended)
	var linked <-chan *access.LinkedEvidence
	var linkDone <-chan struct{}
	if reads {
		deadline, _ := ctx.Deadline()
		reading, stop := context.WithDeadline(ctx, deadline.Add(-min(linkReadMargin, time.Until(deadline)/shortWaitMarginShare)))
		defer stop()
		linkDone = reading.Done()
		linked = readEach(reading, len(targets), ended, func(i int) *access.LinkedEvidence {
			return links.LinkedResources(reading, plugin, targets[i].Route, targets[i].Reference)
		})
	}
	counts, found := 0, 0
	for counted != nil || linked != nil {
		select {
		case one, open := <-counted:
			switch {
			case !open:
				counted = nil
			case ctx.Err() == nil:
				evidence[counts].Counts = boundDependentCounts(one)
				counts++
			}
		case one, open := <-linked:
			switch {
			case !open:
				linked = nil
			case ctx.Err() == nil:
				evidence[found].Linked = h.boundLinkedEvidence(one)
				found++
			}
		case <-linkDone:
			// What was answered in time is in the channel already.
			linkDone = nil
			for ; len(linked) > 0 && ctx.Err() == nil; found++ {
				evidence[found].Linked = h.boundLinkedEvidence(<-linked)
			}
			linked = nil
		case <-ctx.Done():
			return
		}
	}
}

// countEach starts the count of each target, or nothing where the targets are not counted.
func countEach(ctx context.Context, counter DependentCounter, plugin string, targets []DependentTarget, count bool, ended func()) <-chan access.DependentCounts {
	if !count {
		return nil
	}
	return readEach(ctx, len(targets), ended, func(i int) access.DependentCounts {
		return counter.CountDependents(ctx, plugin, targets[i].Route, targets[i].Reference)
	})
}

// readerCount is how many of the two reads of a question run.
func readerCount(count, links bool) int32 {
	var readers int32
	for _, runs := range []bool{count, links} {
		if runs {
			readers++
		}
	}
	return readers
}

// readEach makes n reads one after another on a goroutine of its own, until ctx ends, and sends what each answered, in order. ended is called once when no further read will be made, before the last answer is sent, so that the caller that takes it
// finds what ended gave back.
func readEach[T any](ctx context.Context, n int, ended func(), read func(int) T) <-chan T {
	answers := make(chan T, n)
	go func() {
		defer close(answers)
		for i := range n {
			if ctx.Err() != nil {
				break
			}
			answer := read(i)
			if i == n-1 {
				ended()
				answers <- answer
				return
			}
			answers <- answer
		}
		ended()
	}()
	return answers
}

// boundLinkedEvidence cuts what a reader answered to what a question may carry, and names each connection as the host's list does. A resource with a string that is not plain display text, or that is over its bound, is left out and counted; and what
// cannot be true after that is the word that nothing was checked, so that the window never refuses, and so never blocks, the question.
func (h *Hub) boundLinkedEvidence(found *access.LinkedEvidence) *access.LinkedEvidence {
	if found == nil {
		return nil
	}
	if found.Reason != "" {
		if found.Consistent() {
			return found
		}
		return new(access.LinksNotChecked())
	}
	names, _ := h.host.(interface{ ConsentConnectionName(string, string) string })
	bounded := access.LinkedEvidence{Items: nil, Omitted: found.Omitted, Partial: found.Partial, Reason: "", Every: found.Every}
	for _, item := range found.Items {
		if len(bounded.Items) == access.MaxLinkedEvidence {
			bounded.Omitted++
			continue
		}
		if names != nil && item.Connection != "" {
			// A name that a question cannot carry leaves the id of the connection.
			named := item
			named.Connection = names.ConsentConnectionName(item.Plugin, item.Connection)
			if named.Connection != "" && plainLinked(named.Connection) && (access.LinkedEvidence{Items: []access.LinkedResource{named}, Omitted: 0, Partial: false, Reason: ""}).Consistent() {
				item = named
			}
		}
		one := access.LinkedEvidence{Items: []access.LinkedResource{item}, Omitted: 0, Partial: false, Reason: ""}
		if !one.Consistent() || !plainLinked(item.Relationship) || !plainLinked(item.Plugin) || !plainLinked(item.Type) || !plainLinked(item.Connection) || !plainLinked(item.Name) {
			bounded.Omitted++
			continue
		}
		bounded.Items = append(bounded.Items, item)
	}
	if len(bounded.Items) == 0 && bounded.Omitted == 0 && !bounded.Partial {
		return nil
	}
	if !bounded.Consistent() {
		return new(access.LinksNotChecked())
	}
	return &bounded
}

// maxLinkedRunes is over every bound of a string of a linked resource, so that nothing is ever cut.
const maxLinkedRunes = 512

// plainLinked says whether a string of a linked resource is drawn as it is: plain public text that holds no secret. The bounds of its length are [access.LinkedEvidence.Consistent]'s.
func plainLinked(text string) bool {
	if text == "" {
		return true
	}
	clean, ok := apperror.PublicText(text, maxLinkedRunes)
	return ok && clean == text && agentout.Redact(text) == text
}

// countingContext ties the counts of a confirmation to the window that is asked: they stop when the window's lifetime ends. The returned function ends the tie.
func countingContext(ctx context.Context) (context.Context, func()) {
	counting, cancel := context.WithCancel(ctx)
	request, ok := invocation.FromContext(ctx)
	if !ok {
		return counting, cancel
	}
	stop := watchCancellation(request.Principal().WindowLifetime(), cancel)
	return counting, func() {
		stop()
		cancel()
	}
}

// dialogCountingContext is [countingContext] of the window's dialog, which goes out without a count that does not come in a moment.
func dialogCountingContext(ctx context.Context) (context.Context, func()) {
	counting, stop := countingContext(ctx)
	counting, cancel := context.WithTimeout(counting, CountWait)
	return counting, func() {
		cancel()
		stop()
	}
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
	seen := make(map[string]struct{}, len(counts.ByType))
	omitted := counts.OmittedTypes
	for _, one := range counts.ByType {
		if one.N <= 0 {
			continue
		}
		if _, twice := seen[one.Type]; twice || len(listed) >= access.MaxDependentTypes || !plainDependentType(one.Type) {
			omitted++
			continue
		}
		seen[one.Type] = struct{}{}
		listed = append(listed, one)
	}
	slices.SortStableFunc(listed, func(a, b access.DependentCount) int { return strings.Compare(a.Type, b.Type) })
	if len(listed) == 0 {
		listed = nil
	}
	bounded := access.DependentCounts{Total: &total, ByType: listed, OmittedTypes: omitted, Partial: counts.Partial, Reason: "", EveryType: nil}
	if omitted > 0 {
		bounded.EveryType = counts.ByType
	}
	if !bounded.Consistent() {
		// A hub that says what cannot be true is not counting: the question says so, and never carries what the window refuses.
		return access.NotCounted()
	}
	return bounded
}

func plainDependentType(name string) bool {
	if name == "" || len(name) > maxDependentTypeBytes || !utf8.ValidString(name) {
		return false
	}
	clean, ok := apperror.PublicText(name, maxDependentTypeBytes)
	return ok && clean == name
}
