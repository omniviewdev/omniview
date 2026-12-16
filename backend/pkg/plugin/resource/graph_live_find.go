package resource

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Find does not require a relationship provider. Its population counts never start a source, and
// its listing never asks for or retains bodies, relationship declarations, or a graph of the world.
func (l *GraphLive) Find(ctx context.Context, request graphquery.LiveRequest, query graphquery.FindRequest) (graphquery.Matches, error) {
	request.Attributes = query.Attributes
	w, err := l.prepareWalk(ctx, request, false)
	if err != nil {
		return graphquery.Matches{}, err
	}
	defer w.close()
	if err = w.reserveResult(); err != nil {
		return graphquery.Matches{}, err
	}
	if query.Count != nil {
		return w.countTypes(ctx, query.Count.Types, query.Scope)
	}
	return w.find(ctx, &query)
}

func (w *liveWalk) descriptor(typ string) *resourcev2.ResourceType {
	for i := range w.catalog.Types {
		if w.catalog.Types[i].Type == typ {
			return &w.catalog.Types[i]
		}
	}
	return nil
}

func liveIdentity(descriptor *resourcev2.ResourceType, scope []resourcev2.ScopeEntry) bool {
	// A scope names one exact identity tuple. A partial tuple would list several scopes even
	// if each named dimension were queryable.
	if len(scope) != 0 && len(scope) != len(descriptor.IdentityDimensions) {
		return false
	}
	for _, entry := range scope {
		if !slices.ContainsFunc(descriptor.IdentityDimensions, func(d resourcev2.Dimension) bool { return d.Name == entry.Dimension }) {
			return false
		}
	}
	return true
}

// Listings and open sessions can inspect the exact address even when a dimension cannot be
// queried natively. Metadata counts have no addresses, so require the source itself to narrow.
func liveNativeScope(descriptor *resourcev2.ResourceType, scope []resourcev2.ScopeEntry) bool {
	for _, entry := range scope {
		if !slices.ContainsFunc(descriptor.QueryDimensions, func(d resourcev2.Dimension) bool { return d.Name == entry.Dimension }) {
			return false
		}
	}
	return true
}

// A default representation is not a listing capability. A name search can span a catalog that
// contains types available solely by individual reads; those cannot abort the other listings.
func (w *liveWalk) listable(target resourcev2.ReadTarget) bool {
	if target.Representation == "" {
		return false
	}
	if _, err := resourcev2.AdmitCatalogOperation(w.catalog, target); err == nil {
		return true
	}
	_, err := resourcev2.AdmitCatalogOperation(w.catalog, resourcev2.EnumerateRequest{Target: target, PageSize: 1, Cursor: nil})
	return err == nil
}

// The hub seals the continuation with the request and its audience. The three fields are bounded
// UTF-8 text. Lengths keep a delimiter or an escaped name from changing the continuation point.
func livePosition(ref graphhistory.Ref) string {
	return strconv.Itoa(len(ref.Type)) + ":" + ref.Type + strconv.Itoa(len(ref.Scope)) + ":" + ref.Scope + ref.Name
}

func afterLive(cursor string) (graphhistory.Ref, error) {
	var ref graphhistory.Ref
	if cursor == "" {
		return ref, nil
	}
	ref.Environment = liveEnvironment
	for _, field := range [...]*string{&ref.Type, &ref.Scope} {
		number, rest, ok := strings.Cut(cursor, ":")
		n, err := strconv.Atoi(number)
		if !ok || err != nil || n < 0 || n > len(rest) {
			return ref, resourcev2.NewError("INVALID_ARGUMENT", "Invalid live find position.")
		}
		*field, cursor = rest[:n], rest[n:]
	}
	ref.Name = cursor
	return ref, ref.Validate()
}

// A page keeps the smallest limit+1 matching names after the last name, independent of the order
// in which the sessions list them. Only projected headers still on that page outlive a visit.
type liveMatch struct {
	ref    graphhistory.Ref
	member sourceMember
}

type livePageSelection struct {
	query   *graphquery.FindRequest
	scope   string
	after   graphhistory.Ref
	matches []liveMatch
}

func (w *liveWalk) find(ctx context.Context, query *graphquery.FindRequest) (graphquery.Matches, error) {
	after, err := afterLive(query.Cursor)
	if err != nil {
		return graphquery.Matches{}, err
	}
	for i := range w.catalog.Types {
		d := &w.catalog.Types[i]
		if query.Type != "" && d.Type != query.Type || !liveIdentity(d, query.Scope) {
			continue
		}
		if err = w.addTarget(ctx, d.Type, query.Scope, true); err != nil {
			return graphquery.Matches{}, err
		}
	}
	if err = w.acquire(ctx); err != nil {
		return graphquery.Matches{}, err
	}
	selection := livePageSelection{query: query, after: after, scope: access.ScopeKey(query.Scope), matches: make([]liveMatch, 0, query.Limit+1)}
	for _, key := range w.order {
		interest := w.interests[key]
		if interest == nil {
			continue
		}
		var policy ingestType
		policy.history = w.descriptor(w.targets[key].Type).History
		population, readErr := w.live.ctrl.sources.graphPopulation(ctx, interest, func(member sourceMember) error {
			return selection.visit(ctx, w, member, &policy)
		})
		if readErr != nil {
			if w.refusing(ctx, key, interest, readErr) {
				w.notRead(key, w.targets[key], graphquery.UnreadRefused)
				continue
			}
			return graphquery.Matches{}, readErr
		}
		w.populations = append(w.populations, population)
	}
	return selection.answer(ctx, w)
}

func validLiveRef(ref graphhistory.Ref) bool { return ref.Validate() == nil }

func (s *livePageSelection) visit(ctx context.Context, w *liveWalk, member sourceMember, policy *ingestType) error {
	ref := refOf(member.header.reference.Address)
	query := s.query
	if !strings.HasPrefix(ref.Name, query.Prefix) || query.Name != "" && query.Name != ref.Name || s.scope != "" && ref.Scope != s.scope ||
		query.Cursor != "" && compareLiveRefs(ref, s.after) <= 0 || len(s.matches) > query.Limit && compareLiveRefs(ref, s.matches[query.Limit].ref) >= 0 {
		return nil
	}
	// Omit names the graph cannot continue from, as the ingest does.
	if !validLiveRef(ref) || len(query.Labels) != 0 && !liveLabelsMatch(policy, member.labels(), query.Labels) {
		return nil
	}
	if w.request.Admit != nil && w.request.Admit(ctx, member.header.reference) != nil {
		return ctx.Err()
	}
	i, exists := slices.BinarySearchFunc(s.matches, ref, func(m liveMatch, target graphhistory.Ref) int { return compareLiveRefs(m.ref, target) })
	if exists {
		return nil
	}
	if len(s.matches) > query.Limit {
		w.releaseMetadata(s.matches[query.Limit].member.retainedHeaderBytes() + liveMemberMetadataBytes)
		s.matches = s.matches[:query.Limit]
	}
	member.body, member.metadata, member.ref, member.admission = nil, nil, nil, nil
	if len(query.Attributes) == 0 {
		member.facts = nil
	}
	if !w.reserveMetadata(member.retainedHeaderBytes() + liveMemberMetadataBytes) {
		return resourcev2.NewError("RESOURCE_LIMIT", "Graph listing metadata limit reached.")
	}
	s.matches = slices.Insert(s.matches, i, liveMatch{ref: ref, member: member})
	return nil
}

func liveLabelsMatch(policy *ingestType, labels, asked map[string]string) bool {
	kept, _ := policy.graphLabels(labels)
	for key, value := range asked {
		if got, exists := kept[key]; !exists || got != value {
			return false
		}
	}
	return true
}

func (s *livePageSelection) answer(ctx context.Context, w *liveWalk) (graphquery.Matches, error) {
	var out graphquery.Matches
	// The extra match determines whether a continuation is offered.
	for _, match := range s.matches {
		w.observed[match.ref] = match.member.header
		w.contributes(match.ref)
	}
	if len(s.matches) > s.query.Limit {
		s.matches = s.matches[:s.query.Limit]
		out.Next = livePosition(s.matches[len(s.matches)-1].ref)
		out.Truncation.Truncated, out.Truncation.Causes = true, []graphquery.Cause{graphquery.CauseRows}
	}
	out.Matches = make([]graphquery.Match, 0, len(s.matches))
	for _, match := range s.matches {
		if w.facts != nil {
			w.facts[match.ref] = match.member.facts
		}
		var noRoot liveNode
		node, err := w.nodeAnswer(match.ref, noRoot, 0)
		if err != nil {
			return graphquery.Matches{}, err
		}
		// A find names the address, not a claim about which incarnation the user meant.
		node.Resource.Reference.Incarnation = nil
		var row graphquery.Match
		row.Resource, row.State, row.Attributes = node.Resource, node.State, node.Attributes
		out.Matches = append(out.Matches, row)
	}
	out.Coverage.Unread = w.gaps()
	return liveDelivery(out, w.finish(ctx))
}

func (w *liveWalk) countTypes(ctx context.Context, types []string, scope []resourcev2.ScopeEntry) (graphquery.Matches, error) {
	var out graphquery.Matches
	if len(types) > maxGraphPopulations {
		return out, resourcev2.NewError("RESOURCE_LIMIT", "Graph population limit reached.")
	}
	out.Counts = make([]graphquery.CountRow, len(types))
	read := make([]resourcev2.ReadTarget, 0, len(types))
	for i, typ := range types {
		if err := ctx.Err(); err != nil {
			return graphquery.Matches{}, err
		}
		row := &out.Counts[i]
		row.Plugin, row.Connection, row.Type = w.pluginID, w.route.Connection, typ
		descriptor := w.descriptor(typ)
		if descriptor == nil {
			row.Reason = graphquery.CountNeverRecorded
			continue
		}
		if descriptor.DefaultRepresentation == "" || !liveIdentity(descriptor, scope) {
			row.Reason = graphquery.CountPending
			continue
		}
		target, err := w.typeTarget(typ, scope)
		if err != nil {
			return graphquery.Matches{}, err
		}
		read = append(read, target)
		if err = w.countType(ctx, descriptor, target, scope, row); err != nil {
			return graphquery.Matches{}, err
		}
		if row.Count != nil && row.Count.AtLeast {
			out.Truncation = liveCutScan.truncation()
		}
	}
	if err := w.current(ctx); err != nil {
		return graphquery.Matches{}, err
	}
	// Counts do not retain source interests. Re-admit every target at the delivery boundary,
	// including the first one when a later metadata request took time.
	for i := range read {
		if _, err := w.live.boundary.Admit(ctx, w.operation, readTarget(w.pluginID, read[i])); err != nil {
			return graphquery.Matches{}, err
		}
	}
	return liveDelivery(out, ctx.Err())
}

func (w *liveWalk) countType(ctx context.Context, descriptor *resourcev2.ResourceType, target resourcev2.ReadTarget, scope []resourcev2.ScopeEntry, row *graphquery.CountRow) error {
	admitted, err := w.live.boundary.Admit(ctx, w.operation, readTarget(w.pluginID, target))
	if err != nil {
		return err
	}
	request, audience, err := sourceRequester(admitted)
	if err != nil {
		return err
	}
	var representation resourcev2.Representation
	for _, candidate := range descriptor.Representations {
		if candidate.ID == target.Representation {
			representation = candidate
			break
		}
	}
	want := sourceCover{
		pluginID: w.pluginID, window: request.Principal().Owner(), audience: audience, generation: w.admission.generation,
		binding: sourceBinding{Descriptor: *descriptor, Representation: representation, CatalogRevision: w.revision, Epoch: w.admission.epoch},
		target:  target, live: false, exact: false,
	}
	native := liveNativeScope(descriptor, scope)
	if native {
		scope = nil
	}
	count, ok := w.live.ctrl.sources.liveGraphCount(want, scope)
	if !ok && native {
		count, ok, err = w.metadataCount(admitted, target)
	}
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case resourcev2.ErrorCode(err) == scopeCodeResetRequired:
		return err
	case refusedByPlugin(err):
		row.Reason = graphquery.CountRefused
	case !ok || err != nil:
		row.Reason = graphquery.CountPending
	default:
		row.Count = &graphquery.Count{N: int(min(count, graphquery.MaxCount)), AtLeast: count > graphquery.MaxCount}
	}
	return nil
}

// Only a current, complete cover of this audience and window can stand in for a list. Count under
// the same lock that protects the snapshot. No member, body, interest or callback escapes it.
func (sc *sourceCoordinator) liveGraphCount(want sourceCover, locally []resourcev2.ScopeEntry) (uint64, bool) {
	scope := access.ScopeKey(locally)
	for _, s := range sc.coverCandidates(want, nil) {
		s.mu.Lock()
		sc.mu.Lock()
		usable := sc.sessions[s.key] == s && sc.coverUsableLocked(s, want) && s.provenance != nil && s.provenance.coverage.Enumeration == resourcev2.EnumerationExhausted
		sc.mu.Unlock()
		if !usable {
			s.mu.Unlock()
			continue
		}
		count := len(s.members)
		if scope != "" || !scopeSame(s.target.Scope, want.target.Scope) {
			count = 0
			for _, member := range s.members {
				address := &member.header.reference.Address
				if scope != "" && access.ScopeKey(address.Scope) == scope || scope == "" && addressWithinScope(*address, want.target.Scope) {
					count++
				}
			}
		}
		s.mu.Unlock()
		return uint64(count), true
	}
	return 0, false
}

// A cold sidebar asks for cardinality, not enumeration. Request the smallest native page once;
// neither follow a cursor nor confuse the length of a partial page or an estimate with an exact count.
func (w *liveWalk) metadataCount(ctx context.Context, target resourcev2.ReadTarget) (uint64, bool, error) {
	request := resourcev2.EnumerateRequest{Target: target, PageSize: 1, Cursor: nil}
	if err := resourcev2.ValidateEnumerateRequest(request); err != nil {
		return 0, false, err
	}
	descriptor, err := resourcev2.AdmitCatalogOperation(w.catalog, request)
	if err != nil {
		return 0, false, err
	}
	provider, _, opctx, cleanup, err := w.live.ctrl.operationGenerationExpected(ctx, w.pluginID, w.route, &w.admission)
	if err != nil {
		return 0, false, err
	}
	defer cleanup()
	reader, ok := provider.(resourcev2.Enumerator)
	if !ok {
		return 0, false, nil
	}
	page, err := reader.Enumerate(resourcev2.WithCatalogRevision(opctx, w.revision), request)
	if err != nil {
		return 0, false, err
	}
	if err = resourcev2.ValidateOperationResult(request, page, descriptor); err != nil {
		return 0, false, err
	}
	const exact = "exact"
	if page.Count.Kind != exact || page.Count.Value == nil {
		return 0, false, nil
	}
	count, err := strconv.ParseUint(*page.Count.Value, 10, 64)
	return count, err == nil, err
}
