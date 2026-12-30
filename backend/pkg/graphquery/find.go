package graphquery

import (
	"context"
	"slices"
	"strings"
	"unicode"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Find returns the resources of one type whose names begin with a prefix, as of an instant or now, in order of scope and name, a page at a time. The caller must
// be able to read the type, and the scope when one is named: what it cannot read is not found, as a resource that was never recorded is not. A resource found as
// of an instant says whether it still exists now. A find that asks for the removed resources also returns those that did not exist at the instant and had existed
// before it, each as its last state, with the instant that state ended. Every resource of the answer is admitted again for the caller before it is returned, and
// the answer is held to what was asked: a resource of another type or scope, or whose name does not begin with the prefix, or a removal that does not fit the
// request, fails the whole call. The cursor of a page is the hub's: it is sealed for the caller and for the request it continues, and a cursor that this hub did not
// give for this caller and this request is refused as invalid.
//
// A find of a type that the connections it reaches hold in several environments reads them in the order the history lists them, one environment after another, and a page
// goes on in the next environment when the one before it ends: its cursor says which. Two connections to one cluster are one environment, and one read.
//
// A find that names labels, a key or a name matches every filter it names, and needs no type: it reads every type and every environment that the caller may read, or the one type it
// names, in one read of the history, in order of environment, type, scope and name (see [Hub.findBy]).
func (h *Hub) Find(ctx context.Context, principal invocation.Principal, request FindRequest, opts ...Option) (Matches, error) {
	if request.Count != nil {
		return h.findCounts(ctx, principal, request, opts)
	}
	unit, err := validateFind(request)
	if err != nil {
		return Matches{}, err
	}
	filtered := request.filtered()
	bind := request.bindFind
	if filtered {
		bind = request.bindBy
	}
	c, tag, cursor, err := h.openPageAt(ctx, OperationFind, principal, request.Target, request.Cursor, bind, opts, !filtered)
	live, err := c.useLive(request.At, err)
	if err != nil {
		return Matches{}, err
	}
	if request.Cursor != "" && live != (tag == liveTag) {
		return Matches{}, connectionChanged()
	}
	if live {
		if request.IncludeRemoved || request.Key != nil {
			return Matches{}, NotRecorded(request.Target.Route.Connection)
		}
		if request.Identifier != "" {
			return c.findLiveIdentifier(ctx, &request, unit)
		}
		request.Cursor = cursor
		return c.liveFind(ctx, request, unit)
	}
	if filtered {
		return c.findBy(ctx, request, unit, cursor)
	}
	environments := c.environmentsOf(unit)
	if len(environments) == 0 {
		return Matches{}, c.missingPopulation(ctx)
	}
	position := 0
	if tag != "" {
		// The cursor names the environment it goes on in, whichever place it has among the ones the call reaches now. An environment that the reach no longer holds is one the
		// page cannot go on in.
		if position = slices.IndexFunc(environments, func(environment graphhistory.Environment) bool {
			return c.hub.cursors.tagOf(&c.bound, environment) == tag
		}); position < 0 {
			return Matches{}, connectionChanged()
		}
	}
	return c.findIn(ctx, request, unit, environments, position, cursor)
}

func (c *call) missingPopulation(ctx context.Context) error {
	if c.principal.Kind() == invocation.KindPlugin {
		return c.noRecording()
	}
	return c.words(ctx, graphhistory.ErrNotFound)
}

func (r *FindRequest) bindFind(f *fields) *fields {
	return f.target(&r.Target).scope(r.Scope).text(r.Type, r.Prefix, string(r.At)).flag(r.IncludeRemoved).count(r.Limit).list(r.Attributes)
}

// findIn reads the environments of a find from the one a page goes on in, until the page holds what its limit allows or the environments end, and names what it found in the
// caller's terms.
func (c *call) findIn(ctx context.Context, request FindRequest, unit graphhistory.Unit, environments []graphhistory.Environment, position int, cursor string) (Matches, error) {
	limit := request.Limit
	if limit == 0 {
		limit = graphhistory.DefaultFindResults
	}
	var found []graphhistory.Match
	var said trust
	next, more := "", false
	for ; position < len(environments); position++ {
		asked := graphhistory.FindQuery{
			Environment: environments[position], Type: unit.Type, Scope: unit.Scope, Prefix: request.Prefix, Name: "", Labels: nil,
			Key: graphhistory.Key{Kind: "", Value: "", Relationship: ""}, At: graphhistory.Instant(request.At), Attributes: request.Attributes,
			Limit: limit - len(found), Cursor: cursor, Allow: c.reach.Allow(), IncludeRemoved: request.IncludeRemoved,
		}
		out, err := c.hub.reader.Find(ctx, asked)
		if err != nil {
			return Matches{}, c.words(ctx, err)
		}
		if err = checkBounds(len(out.Matches), MaxFindResults, out.Coverage, c.reach.Allow()); err != nil {
			return Matches{}, err
		}
		if err = checkFound(out.Matches, &asked); err != nil {
			return Matches{}, err
		}
		found = joined(found, out.Matches)
		said.add(out.Coverage, out.Truncation, out.Settled)
		cursor = ""
		if out.Next != "" {
			next, more = out.Next, true
			break
		}
		if len(found) >= limit && position+1 < len(environments) {
			position++
			more = true
			break
		}
	}
	sealed := ""
	if more {
		var err error
		if sealed, err = c.sealedIn(next, environments[position]); err != nil {
			return Matches{}, err
		}
	}
	return c.matchesOf(ctx, found, sealed, &said)
}

// joined is the matches of the reads so far with the ones of the read that followed. The first read's own list is kept as it is, and a list of more is made new: what a
// read returned is never changed.
func joined(found, more []graphhistory.Match) []graphhistory.Match {
	if found == nil {
		return more
	}
	return slices.Concat(found, more)
}

// validateFind checks what a find asks before the host is asked about it, and returns the population it looks in: the type, and the key of the scope that was
// named, which is empty for every scope.
func validateFind(request FindRequest) (graphhistory.Unit, error) {
	if err := ValidateTarget(request.Target, TargetConnection); err != nil {
		return graphhistory.Unit{}, err
	}
	filtered := request.filtered()
	var unit graphhistory.Unit
	if request.Type != "" || !filtered {
		units, err := unitsOf([]Unit{{Type: request.Type, Scope: request.Scope}})
		if err != nil {
			return graphhistory.Unit{}, err
		}
		unit = units[0]
	}
	if filtered {
		if err := validateFindBy(&request); err != nil {
			return graphhistory.Unit{}, err
		}
	}
	if !ValidText(request.Prefix) {
		return graphhistory.Unit{}, Invalid("A prefix is valid text of at most 512 bytes.")
	}
	if err := validateInstant(request.At); err != nil {
		return graphhistory.Unit{}, err
	}
	if err := validateAttributes(request.Attributes); err != nil {
		return graphhistory.Unit{}, err
	}
	// The cursor of a find that reads the environments one after another names the one it goes on in; the cursor of a find that names a filter does not.
	_, sealed, written := tagOfCursor(request.Cursor, !filtered && !strings.HasPrefix(request.Cursor, liveTag))
	if !written {
		return graphhistory.Unit{}, refusedCursor()
	}
	if err := validatePage(request.Limit, MaxFindResults, sealed); err != nil {
		return graphhistory.Unit{}, err
	}
	return unit, nil
}

// checkFound refuses an answer to a find that holds what was not asked about: a resource of another environment or type, outside the scope that was named, or
// with a name that does not begin with the prefix, and a removal that does not fit what was asked. The history is not trusted to have kept to what it was asked.
func checkFound(matches []graphhistory.Match, asked *graphhistory.FindQuery) error {
	for i := range matches {
		match := &matches[i]
		ref := match.Ref
		if (asked.Environment != "" && ref.Environment != asked.Environment) || (asked.Type != "" && ref.Type != asked.Type) || (asked.Scope != "" && ref.Scope != asked.Scope) ||
			(asked.Name != "" && ref.Name != asked.Name) || !strings.HasPrefix(ref.Name, asked.Prefix) {
			return resourcev2.NewError("INTERNAL", "Graph history returned a resource that was not asked about.")
		}
		if !removalFits(match, asked) {
			return resourcev2.NewError("INTERNAL", "Graph history returned a removal that does not fit what was asked.")
		}
		if !graphhistory.ValidText(match.Incarnation) {
			return resourcev2.NewError("INTERNAL", "Graph history named an object by more than a name of one holds.")
		}
		if err := checkFacts(match.Attributes, asked.Attributes); err != nil {
			return err
		}
	}
	return nil
}

// removalFits reports whether what a match says of its removal fits what the find asked. A resource that is not removed says nothing of one. A resource that is
// removed was asked for, and says when its last state ended: at or before the instant that was read, when one was given, and, when it names the start of a gap
// the end was found after, no later than that end.
func removalFits(match *graphhistory.Match, asked *graphhistory.FindQuery) bool {
	if !match.Removed {
		return match.RemovedAt == "" && match.RemovedGap == ""
	}
	removedAt, err := match.RemovedAt.Micros()
	if err != nil || removedAt == 0 || !asked.IncludeRemoved {
		return false
	}
	at, err := asked.At.Micros()
	if err != nil || (at != 0 && removedAt > at) {
		return false
	}
	gap, err := match.RemovedGap.Micros()
	return err == nil && gap <= removedAt
}

// drawnText reports whether every character of the text is one that is drawn or a space: it holds no control, format or line
// separator character. The history holds such text as it was recorded, and no reference carries it to a caller.
func drawnText(text string) bool {
	return strings.IndexFunc(text, func(r rune) bool { return !unicode.IsGraphic(r) }) < 0
}

// matchesOf names every match of the answer in the caller's terms and admits each of them again. The cursor is the one a window is given, sealed.
func (c *call) matchesOf(ctx context.Context, found []graphhistory.Match, next string, said *trust) (Matches, error) {
	matches := make([]Match, 0, len(found))
	for _, match := range found {
		incarnation := match.Incarnation
		if !drawnText(incarnation) {
			incarnation = ""
		}
		resource, err := c.resourceOf(ctx, match.Ref, incarnation)
		if err != nil {
			return Matches{}, err
		}
		matches = append(matches, Match{
			Resource: resource, State: NodeState(match.State), Removed: match.Removed, RemovedAt: Instant(match.RemovedAt), RemovedGap: Instant(match.RemovedGap), Attributes: match.Attributes,
		})
	}
	page, err := c.pageOfSealed(next, said.coverage, said.truncation, said.settled)
	if err != nil {
		return Matches{}, err
	}
	return Matches{Page: page, Matches: matches, Counts: nil, Live: false}, nil
}
