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
		return w.countTypes(ctx, query.Count.Types, query.Scope, graphhistory.MaxCountScan)
	}
	return w.find(ctx, &query)
}

// routeCatalog validated the complete catalog, including uniqueness and all
// key declarations, before this walk. SDK operation admission validates its
// catalog again. Give it the requested type and all catalog-wide declarations
// rather than revalidating every unrelated type for every row of a sidebar.
// Keep the full catalog for the observation digest and delivery checks.
func (w *liveWalk) typeCatalog(typ string) resourcev2.Catalog {
	catalog := w.catalog
	for i := range catalog.Types {
		if catalog.Types[i].Type == typ {
			catalog.Types = catalog.Types[i : i+1 : i+1]
			return catalog
		}
	}
	catalog.Types = nil
	return catalog
}

func (w *liveWalk) descriptor(typ string) *resourcev2.ResourceType {
	catalog := w.typeCatalog(typ)
	if len(catalog.Types) == 0 {
		return nil
	}
	return &catalog.Types[0]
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
	catalog := w.typeCatalog(target.Type)
	if _, err := resourcev2.AdmitCatalogOperation(catalog, target); err == nil {
		return true
	}
	_, err := resourcev2.AdmitCatalogOperation(catalog, resourcev2.EnumerateRequest{Target: target, PageSize: 1, Cursor: nil})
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
	// Find asks for one population per type. Read them in page order so candidates
	// from this population can only replace each other, never a prior type's rows.
	slices.SortFunc(w.order, func(a, b string) int {
		return strings.Compare(w.targets[a].Type, w.targets[b].Type)
	})
	selection := livePageSelection{query: query, after: after, scope: access.ScopeKey(query.Scope), matches: make([]liveMatch, 0, query.Limit+1)}
	for _, key := range w.order {
		interest := w.interests[key]
		if interest == nil {
			continue
		}
		before, charge := len(selection.matches), w.metadataUsed
		var policy ingestType
		policy.history = w.descriptor(w.targets[key].Type).History
		population, readErr := w.live.ctrl.sources.graphPopulation(ctx, interest, func(member sourceMember) error {
			return selection.visit(ctx, w, member, &policy)
		})
		if readErr != nil {
			if w.refusing(ctx, key, interest, readErr) {
				clear(selection.matches[before:])
				selection.matches = selection.matches[:before]
				w.releaseMetadata(w.metadataUsed - charge)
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

// A metadata response has only a target to re-admit. An open listing also has
// a particular session, owner and revision to check after the other requests.
type liveCountRead struct {
	cover     sourceCover
	session   *sourceSession
	watermark sourceReadWatermark
}

func (w *liveWalk) countTypes(ctx context.Context, types []string, scope []resourcev2.ScopeEntry, remaining int) (graphquery.Matches, error) {
	var out graphquery.Matches
	if len(types) > maxGraphPopulations {
		return out, resourcev2.NewError("RESOURCE_LIMIT", "Graph population limit reached.")
	}
	out.Counts = make([]graphquery.CountRow, len(types))
	read := make([]liveCountRead, len(types))
	n := 0
	for i, typ := range types {
		if err := ctx.Err(); err != nil {
			return graphquery.Matches{}, err
		}
		row := &out.Counts[i]
		row.Plugin, row.Connection, row.Type = w.pluginID, w.route.Connection, typ
		catalog := w.typeCatalog(typ)
		if len(catalog.Types) == 0 {
			row.Reason = graphquery.CountNeverRecorded
			continue
		}
		descriptor := &catalog.Types[0]
		if descriptor.DefaultRepresentation == "" || !liveIdentity(descriptor, scope) {
			row.Reason = graphquery.CountPending
			continue
		}
		target, err := w.descriptorTarget(descriptor, scope)
		if err != nil {
			return graphquery.Matches{}, err
		}
		if err = w.countType(ctx, &catalog, target, scope, row, &read[n], &remaining); err != nil {
			return graphquery.Matches{}, err
		}
		n++
		if row.Count != nil && row.Count.AtLeast {
			out.Truncation = liveCutScan.truncation()
		}
	}
	if err := w.current(ctx); err != nil {
		return graphquery.Matches{}, err
	}
	return liveDelivery(out, w.checkCounts(ctx, read[:n]))
}

func (w *liveWalk) checkCounts(ctx context.Context, read []liveCountRead) error {
	for i := range read {
		if _, err := w.live.boundary.Admit(ctx, w.operation, readTarget(w.pluginID, read[i].cover.target)); err != nil {
			return err
		}
	}
	for i := range read {
		if !read[i].current(w.live.ctrl.sources) {
			return resourcev2.NewError("UNAVAILABLE", "The graph count listing is no longer current.")
		}
	}
	return ctx.Err()
}

func (r *liveCountRead) current(sc *sourceCoordinator) bool {
	s := r.session
	if s == nil {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readWatermarkLocked() == r.watermark && r.usableLocked(sc, s)
}

func (r *liveCountRead) usableLocked(sc *sourceCoordinator, s *sourceSession) bool {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.sessions[s.key] == s && r.cover.fits(s.target) && sc.coverCurrentLocked(s, r.cover)
}

func (w *liveWalk) countType(ctx context.Context, catalog *resourcev2.Catalog, target resourcev2.ReadTarget, scope []resourcev2.ScopeEntry, row *graphquery.CountRow, read *liveCountRead, remaining *int) error {
	descriptor := &catalog.Types[0]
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
	read.cover = sourceCover{
		pluginID: w.pluginID, window: request.Principal().Owner(), audience: audience, generation: w.admission.generation,
		binding: sourceBinding{Descriptor: *descriptor, Representation: representation, CatalogRevision: w.revision, Epoch: w.admission.epoch},
		target:  target, live: false, exact: true,
	}
	native := liveNativeScope(descriptor, scope)
	if native {
		scope = nil
	}
	if count, ok := read.openCount(ctx, w.live.ctrl.sources, scope, remaining); ok {
		row.Count = &count
		return ctx.Err()
	}
	if !native {
		row.Reason = graphquery.CountPending
		return ctx.Err()
	}
	count, ok, err := w.metadataCount(admitted, catalog, target)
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

// No interest or row escapes the session lock. A token is useful only for
// validating this count; it cannot keep a retired view alive or readable.
func (r *liveCountRead) openCount(ctx context.Context, sc *sourceCoordinator, locally []resourcev2.ScopeEntry, remaining *int) (graphquery.Count, bool) {
	for _, s := range sc.coverCandidates(r.cover, nil) {
		s.mu.Lock()
		if !r.usableLocked(sc, s) {
			s.mu.Unlock()
			continue
		}
		r.session, r.watermark = s, s.readWatermarkLocked()
		count := r.countLocked(ctx, access.ScopeKey(locally), remaining)
		s.mu.Unlock()
		return count, true
	}
	var none graphquery.Count
	return none, false
}

func (r *liveCountRead) countLocked(ctx context.Context, localScope string, remaining *int) graphquery.Count {
	s := r.session
	if localScope == "" && scopeSame(s.target.Scope, r.cover.target.Scope) {
		return graphquery.Count{N: min(len(s.members), graphquery.MaxCount), AtLeast: len(s.members) > graphquery.MaxCount}
	}
	var count graphquery.Count
	for _, member := range s.members {
		if ctx.Err() != nil || *remaining == 0 {
			count.AtLeast = true
			break
		}
		*remaining--
		address := &member.header.reference.Address
		if localScope != "" && access.ScopeKey(address.Scope) != localScope || localScope == "" && !addressWithinScope(*address, r.cover.target.Scope) {
			continue
		}
		if count.N == graphquery.MaxCount {
			count.AtLeast = true
			break
		}
		count.N++
	}
	return count
}

// A cold sidebar asks for cardinality, not enumeration. Request the smallest native page once;
// neither follow a cursor nor confuse the length of a partial page or an estimate with an exact count.
func (w *liveWalk) metadataCount(ctx context.Context, catalog *resourcev2.Catalog, target resourcev2.ReadTarget) (uint64, bool, error) {
	request := resourcev2.EnumerateRequest{Target: target, PageSize: 1, Cursor: nil}
	if err := resourcev2.ValidateEnumerateRequest(request); err != nil {
		return 0, false, err
	}
	descriptor, err := resourcev2.AdmitCatalogOperation(*catalog, request)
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
