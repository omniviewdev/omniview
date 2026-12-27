package causes

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Why the causes of a problem were not read: a word each, which the window shows.
const (
	unreadNotRecorded = "not recorded"
	unreadNotObserved = "not observed"
	unreadDenied      = "denied"
	unreadNotFound    = "not found"
	unreadCut         = "cut"
	unreadLate        = "late"
	unreadFailed      = "not read"
	unreadChanged     = "changed while read"
	unreadOneWay      = "cannot be read backwards"
)

// hop is one step of a binding taken backwards: from what it reached to what it started at.
type hop struct {
	relationship string
	// depth is 1 where the root reads to what the step reaches, and -1 where that reads to the root.
	depth int
	types []string
}

// walk is a related binding of a check that explains others, taken from the findings that it explains back to the
// subjects of the check: one read for each finding that is explained, whatever the number of causes.
type walk struct {
	// from is the type of what the walk starts at, the far end of the binding, and empty for any.
	from string
	hops []hop
}

// key tells walks that read alike.
func (w walk) key() string { return fmt.Sprint(w.from, w.hops) }

// backwards is the walk of a binding of a check whose subjects are of the types of causes, or false for one that cannot
// be taken backwards: a hop before the last names no type.
func backwards(related *check.Related, causes []string) (walk, bool) {
	follow := related.Follow
	if len(follow) == 0 {
		return walk{from: "", hops: nil}, false
	}
	out := walk{from: follow[len(follow)-1].Type, hops: make([]hop, 0, len(follow))}
	for i, step := range slices.Backward(follow) {
		types := causes
		if i > 0 {
			if follow[i-1].Type == "" {
				return walk{from: "", hops: nil}, false
			}
			types = []string{follow[i-1].Type}
		}
		// An edge that was followed out ends where the walk back begins: what it reaches reads to the root.
		depth := 1
		if step.Dir == check.DirectionOut {
			depth = -1
		}
		out.hops = append(out.hops, hop{relationship: step.Rel, depth: depth, types: types})
	}
	return out, true
}

// end is one object that a walk got to.
type end struct{ address, incarnation string }

func endOf(reference resourcev2.ResourceReference) (end, bool) {
	address, err := resourcev2.AddressKey(reference.Address)
	if err != nil {
		return end{address: "", incarnation: ""}, false
	}
	out := end{address: address, incarnation: ""}
	if reference.Incarnation != nil {
		out.incarnation = *reference.Incarnation
	}
	return out, true
}

// is says that two ends are one object: of one address, and not of two incarnations.
func (e end) is(other end) bool {
	return e.address == other.address && (e.incarnation == "" || other.incarnation == "" || e.incarnation == other.incarnation)
}

// reached is what the walk from one finding got to: the objects at the far end, and why they may not be all.
type reached struct {
	ends   []end
	unread string
}

// trail is where the walk from one finding stands.
type trail struct {
	at     []resourcev2.ResourceReference
	unread string
}

// read takes a walk from each finding on a connection, with as few calls as its hops and [batches] allow. The
// answers are in the order of the findings.
func (l *Linker) read(ctx context.Context, of connection, taken walk, findings []*checks.Finding, splits *int) []reached {
	trails := make([]trail, len(findings))
	for i, f := range findings {
		trails[i] = trail{at: []resourcev2.ResourceReference{f.Reference}, unread: ""}
	}
	for _, step := range taken.hops {
		l.step(ctx, of, step, trails, splits)
	}
	out := make([]reached, len(findings))
	for i, t := range trails {
		out[i] = reached{ends: nil, unread: t.unread}
		for _, reference := range t.at {
			if e, ok := endOf(reference); ok {
				out[i].ends = append(out[i].ends, e)
			}
		}
	}
	return out
}

// next is what one hop from one object got to.
type next struct {
	to     []resourcev2.ResourceReference
	unread string
}

// step takes one hop of every trail, each object of which is read once however many trails stand on it.
func (l *Linker) step(ctx context.Context, of connection, step hop, trails []trail, splits *int) {
	var roots []resourcev2.ResourceReference
	asked := map[end]int{}
	for _, t := range trails {
		for _, reference := range t.at {
			if e, ok := endOf(reference); ok {
				if _, twice := asked[e]; !twice {
					asked[e], roots = len(roots), append(roots, reference)
				}
			}
		}
	}
	answers := l.hops(ctx, of, step, roots, splits)
	for i := range trails {
		trails[i].follow(asked, answers)
	}
}

// hops reads one hop from every root, in as many calls as it takes.
func (l *Linker) hops(ctx context.Context, of connection, step hop, roots []resourcev2.ResourceReference, splits *int) []next {
	answers := make([]next, 0, len(roots))
	late := false
	for batch := range batches(roots) {
		// A graph that answered one call late is not asked for the rest of the round: that would be minutes.
		if late {
			answers = append(answers, slices.Repeat([]next{{to: nil, unread: unreadLate}}, len(batch))...)
			continue
		}
		got := l.halving(ctx, of, step, batch, splits)
		late = got[len(got)-1].unread == unreadLate
		answers = append(answers, got...)
	}
	return answers
}

// maxScopes is the most scopes whose resources one read starts from: a live read lists each type in each of them.
const maxScopes = 32

// batches cuts roots into the reads that take them: all of a round in one walk of a live connection, as far as the
// bounds of a read allow.
func batches(roots []resourcev2.ResourceReference) iter.Seq[[]resourcev2.ResourceReference] {
	return func(yield func([]resourcev2.ResourceReference) bool) {
		start, scopes := 0, map[string]bool{}
		for i := range roots {
			scope := fmt.Sprint(roots[i].Address.Type, roots[i].Address.Scope)
			if i-start == graphquery.MaxHostRoots || !scopes[scope] && len(scopes) == maxScopes {
				if !yield(roots[start:i]) {
					return
				}
				start = i
				clear(scopes)
			}
			scopes[scope] = true
		}
		if start < len(roots) {
			yield(roots[start:])
		}
	}
}

// follow moves a trail on by a hop: asked says which answer is of each object that it stands on.
func (t *trail) follow(asked map[end]int, answers []next) {
	var at []resourcev2.ResourceReference
	for _, reference := range t.at {
		e, ok := endOf(reference)
		if !ok {
			t.unread = unreadFailed
			continue
		}
		answer := answers[asked[e]]
		at = append(at, answer.to...)
		if answer.unread != "" {
			t.unread = answer.unread
		}
	}
	t.at = at
}

// maxSplits is how many reads of one round are halved. Some limits count all that a walk lists, which no smaller read
// passes, and each try lists it anew.
const maxSplits = 8

// halving reads one hop from roots that one call takes, in halves where their answer passes a limit of a read, which
// the same call would pass again at every try. splits is what is left of [maxSplits].
func (l *Linker) halving(
	ctx context.Context, of connection, step hop, roots []resourcev2.ResourceReference, splits *int,
) []next {
	got, tooMuch := l.hop(ctx, of, step, roots)
	if !tooMuch || len(roots) == 1 || *splits == 0 {
		return got
	}
	*splits--
	const halves = 2
	half := len(roots) / halves
	first := l.halving(ctx, of, step, roots[:half], splits)
	// A graph that answered late is not asked for the rest.
	if first[len(first)-1].unread == unreadLate {
		return append(first, slices.Repeat([]next{{to: nil, unread: unreadLate}}, len(roots)-half)...)
	}
	return append(first, l.halving(ctx, of, step, roots[half:], splits)...)
}

// hop reads one hop from no more roots than one call takes, and answers for each. It says too whether the read was
// refused for the size of what it asks.
func (l *Linker) hop(ctx context.Context, of connection, step hop, roots []resourcev2.ResourceReference) ([]next, bool) {
	out := make([]next, len(roots))
	answer, err := l.call(ctx, graphquery.LinkedRequest{ //nolint:exhaustruct // Now, no attributes.
		Target: graphquery.Target{ //nolint:exhaustruct // The roots name the resources.
			PluginID: of.plugin, Route: resourcev2.AccessRoute{Connection: of.id},
		},
		Roots: roots, Types: step.types, Relationships: []string{step.relationship}, PerRoot: graphquery.MaxLinkedPerRoot,
		// What explains names is a relationship that the objects declare. A read that joins keys as well can only call a
		// live answer a lower bound, and then no cause would ever be known to be none.
		Links: graphquery.LinksOff,
	})
	for i := range out {
		switch {
		// A read that failed may have answered some of its roots before it did, and those stand.
		case err != nil && i >= len(answer.Roots):
			out[i].unread = why(err)
		case len(answer.Coverage.Skipped) > 0 || i >= len(answer.Roots):
			out[i].unread = unreadFailed
		default:
			out[i] = neighbours(of, step.depth, answer.Roots[i], answer.Coverage.Partial)
		}
	}
	return out, resourcev2.ErrorCode(err) == "RESOURCE_LIMIT" && graphquery.ReadReasonOf(err) != graphquery.ReadBusy && !apperror.IsBusy(err)
}

// call reads the graph as the host, no longer than readTimeout and no more than readsInFlight at once.
func (l *Linker) call(ctx context.Context, request graphquery.LinkedRequest) (graphquery.Linked, error) {
	select {
	case l.slots <- struct{}{}:
	case <-ctx.Done():
		return graphquery.Linked{}, fmt.Errorf("waiting to read: %w", ctx.Err())
	}
	defer func() { <-l.slots }()
	bounded, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	answer, err := l.config.Graph.Linked(bounded, request)
	if err != nil && errors.Is(bounded.Err(), context.DeadlineExceeded) {
		return answer, context.DeadlineExceeded
	}
	return answer, err //nolint:wrapcheck // The reason is read from it.
}

// neighbours are what one root links to in the direction of a hop.
func neighbours(of connection, depth int, root graphquery.LinkedRoot, partial bool) next {
	out := next{to: nil, unread: ""}
	switch {
	case !root.Found:
		out.unread = unreadNotFound
		if partial {
			out.unread = unreadNotObserved
		}
		return out
	// The count is of both directions, so a root that is cut is not known in either.
	case root.Count.AtLeast || root.Count.N > len(root.Nodes):
		out.unread = unreadCut
	}
	for _, node := range root.Nodes {
		switch {
		case node.Depth != depth:
		case node.Stub != nil:
			out.unread = unreadDenied
		// Nothing of another connection is linked, though it observes the same cluster.
		case node.Resource.PluginID == of.plugin && node.Resource.Route.Connection == of.id && node.Resource.Reference != nil:
			out.to = append(out.to, *node.Resource.Reference)
		}
	}
	if partial && out.unread == "" {
		out.unread = unreadNotObserved
	}
	return out
}

// why is the word for a read that failed.
func why(err error) string {
	reason := graphquery.ReadReasonOf(err)
	switch {
	case errors.Is(err, context.DeadlineExceeded) || reason == graphquery.ReadTimeout:
		return unreadLate
	case reason == graphquery.ReadPopulationChanged:
		return unreadChanged
	case reason == graphquery.ReadNotRecorded:
		return unreadNotRecorded
	case reason == graphquery.ReadNotObserved:
		return unreadNotObserved
	case resourcev2.ErrorCode(err) == "FORBIDDEN" || resourcev2.ErrorCode(err) == "PERMISSION_DENIED":
		return unreadDenied
	default:
		return unreadFailed
	}
}
