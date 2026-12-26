package resource

import (
	"context"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ReadObservedResource is trusted host wiring, not a plugin-facing body grant.
// It returns only schema-approved scalar paths from an immutable owner source.
// Missing observations never fall back to an upstream resource Get. The guard
// must run before publishing derived results, including completed-cache hits.
func (c *controller) ReadObservedResource(ctx context.Context, pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference, paths []string) (*resourcev2.Value, func(context.Context) error, error) {
	if len(paths) == 0 || len(paths) > 16 {
		return nil, nil, resourcev2.NewError("INVALID_REQUEST", "One to sixteen public scalar paths are required.")
	}
	paths = append([]string(nil), paths...)
	for _, path := range paths {
		if _, err := observedPublicPointer(path); err != nil {
			return nil, nil, err
		}
	}
	return c.readObservedResource(ctx, "resource.Get", pluginID, route, reference, paths, nil, false)
}

// GuardObservedReference authorizes native metrics without resource.Get or a
// resource body grant. Same-incarnation updates and schema enrichment remain
// valid; source generation, owner authorization and authority retirement do not.
func (c *controller) GuardObservedReference(ctx context.Context, operation, pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference) (func(context.Context) error, error) {
	if operation != "metric.Query" && operation != "metric.Subscribe" {
		return nil, resourcev2.NewError("INVALID_REQUEST", "Unsupported observed identity operation.")
	}
	_, guard, err := c.readObservedResource(ctx, operation, pluginID, route, reference, nil, nil, true)
	return guard, err
}

type observedResourceAccess struct {
	pluginID, owner, key string
	route                resourcev2.AccessRoute
	reference            resourcev2.ResourceReference
	generation           *pluginState
	admission            ancillaryCatalogAdmission
	identityOnly         bool
}

// A receipt identifies the authorized row and schema without owning row data.
type observedResourceReceipt struct {
	session          *sourceSession
	sourceGeneration string
	revision         *sourceMemberRef
	entry            *resourcecatalog.Entry
	observation      string
}

type observedResourceSelection struct {
	receipt        observedResourceReceipt
	member         sourceMember
	representation resourcev2.Representation
}

//nolint:nonamedreturns // Deferred finishResource classifies the returned error.
func (c *controller) readObservedResource(ctx context.Context, operation, pluginID string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference, paths []string, expected *observedResourceReceipt, identityOnly bool) (_ *resourcev2.Value, _ func(context.Context) error, retErr error) {
	ctx, err := c.admit(ctx, operation, referenceTarget(pluginID, route, reference))
	if err != nil {
		return nil, nil, err
	}
	defer finishResource(ctx, &retErr)
	if err := resourcev2.ValidateGetRequest(resourcev2.GetRequest{Route: route, Reference: reference, Representation: "native"}); err != nil {
		return nil, nil, err
	}
	provider, generation, ctx, cleanup, err := c.operationGeneration(ctx, pluginID, route)
	if err != nil {
		return nil, nil, err
	}
	defer cleanup()
	ctx, admission, err := c.admitAncillaryCatalog(ctx, pluginID, provider, generation, route, reference.Address.Type, &reference)
	if err != nil {
		return nil, nil, err
	}
	catalog := admission.catalog
	var descriptor resourcev2.ResourceType
	for _, candidate := range catalog.Types {
		if candidate.Type == reference.Address.Type {
			descriptor = candidate
			break
		}
	}
	representation := descriptor.DefaultRepresentation
	if representation == "" {
		representation = "native"
	}
	if !identityOnly {
		if _, err := resourcev2.AdmitCatalogOperation(catalog, resourcev2.GetRequest{Route: route, Reference: reference, Representation: representation}); err != nil {
			return nil, nil, err
		}
	}
	scope, err := resourcev2.ScopeForAddress(reference.Address, descriptor)
	if err != nil {
		return nil, nil, err
	}
	target := resourcev2.ReadTarget{Route: route, Provider: reference.Address.Provider, Authority: reference.Address.Authority, Type: reference.Address.Type, Scope: scope, Representation: representation}
	ctx, err = c.boundary.Reauthorize(ctx, referenceQueryTarget(pluginID, target, reference))
	if err != nil {
		return nil, nil, err
	}
	principal, _ := invocation.FromContext(ctx)
	owner := principal.Principal().Owner()
	key, err := resourcev2.AddressKey(reference.Address)
	if err != nil {
		return nil, nil, err
	}
	access := observedResourceAccess{pluginID: pluginID, owner: owner, key: key, route: route, reference: reference, generation: generation, admission: admission, identityOnly: identityOnly}
	representations := []string{representation}
	if descriptor.ModelRepresentation != "" && descriptor.ModelRepresentation != representation {
		representations = append(representations, descriptor.ModelRepresentation)
	}
	return c.readObservedSource(ctx, operation, provider, &access, representations, paths, expected)
}

func (c *controller) readObservedSource(ctx context.Context, operation string, provider ResourceProvider, access *observedResourceAccess, representations, paths []string, expected *observedResourceReceipt) (*resourcev2.Value, func(context.Context) error, error) {
	selected, err := c.selectObservedSource(ctx, access, representations)
	if err != nil {
		return nil, nil, err
	}
	var projected *resourcev2.Value
	if !access.identityOnly {
		defer selected.member.release()
		projected, err = c.projectObservedMember(ctx, provider, access, &selected, paths, expected)
		if err != nil {
			return nil, nil, err
		}
	}
	receipt := &selected.receipt
	if err = c.finishObservedRead(access, receipt); err != nil {
		return nil, nil, err
	}
	if expected == nil {
		return projected, c.newObservedGuard(operation, *access, paths, *receipt), nil
	}
	if expected.session != receipt.session {
		return nil, nil, resourcev2.NewError("UNAVAILABLE", "Preferred source observation changed before delivery.")
	}
	return nil, nil, nil
}

type observedSourceCandidate struct {
	key     string
	session *sourceSession
}

func (c *controller) selectObservedSource(ctx context.Context, access *observedResourceAccess, representations []string) (observedResourceSelection, error) {
	// Never acquire session.mu under coordinator.mu: release uses the reverse.
	c.sources.mu.Lock()
	candidates := make([]observedSourceCandidate, 0, len(c.sources.sessions))
	for key, session := range c.sources.sessions {
		candidates = append(candidates, observedSourceCandidate{key: key, session: session})
	}
	c.sources.mu.Unlock()
	slices.SortFunc(candidates, func(a, b observedSourceCandidate) int { return strings.Compare(a.key, b.key) })
	if access.identityOnly {
		if err := access.checkObservedIncarnations(candidates, representations); err != nil {
			return observedResourceSelection{}, err
		}
	}
	for _, representation := range representations {
		for _, candidate := range candidates {
			selected, err := c.matchObservedSource(ctx, access, candidate.session, representation)
			if err != nil || selected.receipt.session != nil {
				return selected, err
			}
		}
	}
	return observedResourceSelection{}, resourcev2.NewError("UNAVAILABLE", "No current authorized source observation is available.")
}

// Conflicting retained incarnations cannot be ordered by representation or
// source key. Refuse identity admission until every owner source agrees.
func (a *observedResourceAccess) checkObservedIncarnations(candidates []observedSourceCandidate, representations []string) error {
	for _, candidate := range candidates {
		session := candidate.session
		session.mu.Lock()
		if !a.sessionCurrent(session) {
			session.mu.Unlock()
			continue
		}
		binding, _ := session.ctx.Value(sourceBindingKey{}).(sourceBinding)
		if !slices.Contains(representations, binding.Representation.ID) {
			session.mu.Unlock()
			continue
		}
		read := session.readMemberLocked(a.key)
		member := read.member
		if read.stale || (member.header == nil && member.ref == nil) {
			session.mu.Unlock()
			continue
		}
		if member.header == nil {
			session.mu.Unlock()
			return resourcev2.NewError("PROVIDER_ERROR", "Observed resource has no admitted identity.")
		}
		incarnation := member.header.reference.Incarnation
		session.mu.Unlock()
		if !sameIncarnation(incarnation, a.reference.Incarnation) {
			return resourcev2.NewError("RESET_REQUIRED", "Retained source observations disagree on the requested incarnation.")
		}
	}
	return nil
}

func (c *controller) matchObservedSource(ctx context.Context, access *observedResourceAccess, session *sourceSession, representation string) (observedResourceSelection, error) {
	var noMatch observedResourceSelection
	session.mu.Lock()
	defer session.mu.Unlock()
	binding, _ := session.ctx.Value(sourceBindingKey{}).(sourceBinding)
	if !access.sessionCurrent(session) || binding.Representation.ID != representation {
		return noMatch, nil
	}
	read := session.readMemberLocked(access.key)
	member := read.member
	if read.stale || member.ref == nil {
		return noMatch, nil
	}
	if member.header == nil {
		return observedResourceSelection{}, resourcev2.NewError("PROVIDER_ERROR", "Observed resource has no admitted identity.")
	}
	if !sameIncarnation(member.header.reference.Incarnation, access.reference.Incarnation) {
		return noMatch, nil
	}
	c.pluginsMu.RLock()
	err := c.currentGenerationLocked(ctx, access.pluginID, access.generation)
	if err == nil {
		err = c.checkObservedAuthorityLocked(access, session)
	}
	c.pluginsMu.RUnlock()
	if err != nil {
		return observedResourceSelection{}, err
	}
	receipt := observedResourceReceipt{session: session, sourceGeneration: session.generation, revision: nil, entry: nil, observation: ""}
	if !access.identityOnly {
		member.retain()
		receipt.revision = member.ref
	}
	return observedResourceSelection{receipt: receipt, member: member, representation: binding.Representation}, nil
}

func (c *controller) projectObservedMember(ctx context.Context, provider ResourceProvider, access *observedResourceAccess, selected *observedResourceSelection, paths []string, expected *observedResourceReceipt) (*resourcev2.Value, error) {
	bind := func() (*resourcecatalog.Entry, error) {
		return c.bindSchemaTarget(ctx, access.pluginID, access.generation, resourcev2.SchemaRequest{
			Route: access.route, Type: access.reference.Address.Type,
			Target: resourcev2.SchemaTarget{Representation: &selected.representation, Auxiliary: nil},
		}, access.admission)
	}
	receipt := &selected.receipt
	sameRow := expected != nil && receipt.session == expected.session && receipt.sourceGeneration == expected.sourceGeneration && receipt.revision == expected.revision
	if sameRow {
		entry, err := bind()
		// The same immutable row and fresh schema observation already passed
		// projection and privacy checks for the guard's exact paths.
		if err == nil && entry == expected.entry && entry.Current(expected.observation) == nil {
			receipt.entry, receipt.observation = entry, expected.observation
			return nil, ctx.Err()
		}
	}
	// Bind again after decoding: a speculative bind cannot fence authority
	// changes during the decode.
	body, err := decodeObservedBody(receipt.session, selected.member)
	if err != nil {
		return nil, err
	}
	defer receipt.session.transientLedger.release(selected.member.transient)
	receipt.entry, err = bind()
	if err != nil {
		return nil, err
	}
	schema, err := receipt.entry.Resolve(ctx, schemaBindingSource(provider), schemaDocumentSource(provider, access.route))
	if err != nil {
		return nil, err
	}
	receipt.observation = schema.Observation
	return projectObservedScalars(ctx, schema.Schema, body, paths)
}

func (a *observedResourceAccess) sessionCurrent(session *sourceSession) bool {
	return observedSessionCurrent(session, a.pluginID, a.owner, a.route, a.generation, a.admission.catalog)
}

// The caller holds the source lock for the row and source-generation checks.
func (r *observedResourceReceipt) rowCurrent(access *observedResourceAccess, row sourceReadMember) bool {
	return access.sessionCurrent(r.session) && r.session.generation == r.sourceGeneration &&
		!row.stale && row.member.header != nil && (access.identityOnly || row.member.ref == r.revision)
}

func (r *observedResourceReceipt) checkSchema() error {
	if r.entry != nil {
		return r.entry.Current(r.observation)
	}
	return nil
}

func (c *controller) checkObservedAuthorityLocked(access *observedResourceAccess, session *sourceSession) error {
	if err := c.currentGenerationLocked(session.ctx, access.pluginID, access.generation); err != nil {
		return err
	}
	if !c.referenceCurrentLocked(access.pluginID, access.route, access.reference) {
		return resourcev2.NewError("RESET_REQUIRED", "Observation authority retired.")
	}
	return nil
}

func (c *controller) finishObservedRead(access *observedResourceAccess, receipt *observedResourceReceipt) error {
	session := receipt.session
	session.mu.Lock()
	row := session.readMemberLocked(access.key)
	valid := receipt.rowCurrent(access, row) &&
		(!access.identityOnly || sameIncarnation(row.member.header.reference.Incarnation, access.reference.Incarnation))
	c.pluginsMu.RLock()
	err := c.checkObservedAuthorityLocked(access, session)
	c.pluginsMu.RUnlock()
	session.mu.Unlock()
	if err != nil {
		return err
	}
	if !valid {
		return resourcev2.NewError("UNAVAILABLE", "Source observation retired during projection.")
	}
	return receipt.checkSchema()
}

func (c *controller) newObservedGuard(operation string, access observedResourceAccess, paths []string, receipt observedResourceReceipt) func(context.Context) error {
	access.reference.Address.Scope = append([]resourcev2.ScopeEntry(nil), access.reference.Address.Scope...)
	if access.reference.Incarnation != nil {
		token := *access.reference.Incarnation
		access.reference.Incarnation = &token
	}
	return func(delivery context.Context) (retErr error) { //nolint:nonamedreturns // Deferred finishResource classifies the returned error.
		pluginID, route, reference := access.pluginID, access.route, access.reference
		delivery, err := c.admit(delivery, operation, referenceTarget(pluginID, route, reference))
		if err != nil {
			return err
		}
		defer finishResource(delivery, &retErr)
		request, ok := invocation.FromContext(delivery)
		if !ok || request.Principal().Owner() != access.owner {
			return resourcev2.NewError("FORBIDDEN", "Observation belongs to another principal.")
		}
		if _, _, err = c.readObservedResource(delivery, operation, pluginID, route, reference, paths, &receipt, access.identityOnly); err != nil {
			return err
		}
		return c.finishObservedDelivery(&access, &receipt)
	}
}

func (c *controller) finishObservedDelivery(access *observedResourceAccess, receipt *observedResourceReceipt) error {
	session := receipt.session
	session.mu.Lock()
	defer session.mu.Unlock()
	row := session.readMemberLocked(access.key)
	if !receipt.rowCurrent(access, row) {
		return resourcev2.NewError("UNAVAILABLE", "Source observation retired before projection delivery.")
	}
	if access.identityOnly && !sameIncarnation(row.member.header.reference.Incarnation, access.reference.Incarnation) {
		return resourcev2.NewError("RESET_REQUIRED", "Observed identity changed before delivery.")
	}
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if err := c.checkObservedAuthorityLocked(access, session); err != nil {
		return err
	}
	return receipt.checkSchema()
}

// The caller retains the immutable member before dropping session.mu. Decode
// and schema work run outside source locks; scratch lasts through projection.
func decodeObservedBody(session *sourceSession, member sourceMember) (resourcev2.Value, error) {
	if !session.transientLedger.reserve(member.transient) {
		return resourcev2.Value{}, resourcev2.NewError("RESOURCE_LIMIT", "Observed resource decode exceeds host limits.")
	}
	body, err := decodeSourceBody(member, nil)
	if err != nil {
		session.transientLedger.release(member.transient)
	}
	return body, err
}

func observedSessionCurrent(session *sourceSession, pluginID, owner string, route resourcev2.AccessRoute, generation *pluginState, catalog resourcev2.Catalog) bool {
	binding, ok := session.ctx.Value(sourceBindingKey{}).(sourceBinding)
	if !ok || session.pluginID != pluginID || !session.hasOwner(owner) || session.pluginGeneration != generation ||
		session.target.Route != route || session.closed || session.ctx.Err() != nil || !session.hasSnapshot ||
		(session.status.State != "following" && session.status.State != "finished") {
		return false
	}
	request := resourcev2.SourceOpenRequest{
		Target: session.target, Mode: session.mode,
		Acquisition: resourcev2.SourceAcquisition{Kind: resourcev2.SourceAcquisitionEnumerate},
		Binding:     resourcev2.RepresentationBinding{Representation: binding.Representation},
	}
	return resourcev2.CheckSourceCatalog(resourcev2.WithCatalogRevision(session.ctx, binding.CatalogRevision), catalog, request, binding.Descriptor) == nil
}

func observedPublicPointer(path string) ([]string, error) {
	if len(path) == 0 || len(path) > 1024 || path[0] != '/' {
		return nil, resourcev2.NewError("INVALID_REQUEST", "A bounded RFC6901 scalar pointer is required.")
	}
	parts := strings.Split(path[1:], "/")
	if len(parts) > 16 {
		return nil, resourcev2.NewError("RESOURCE_LIMIT", "Public scalar path nesting exceeds host limits.")
	}
	for i, part := range parts {
		for at := 0; at < len(part); at++ {
			if part[at] == '~' {
				at++
				if at >= len(part) || (part[at] != '0' && part[at] != '1') {
					return nil, resourcev2.NewError("INVALID_REQUEST", "Invalid RFC6901 escape.")
				}
			}
		}
		parts[i] = strings.NewReplacer("~1", "/", "~0", "~").Replace(part)
		normalized := normalizedMemberName(parts[i])
		if sensitiveMemberName(normalized) {
			return nil, resourcev2.NewError("FORBIDDEN", "Sensitive resource fields cannot be projected.")
		}
		if payloadMemberName(normalized, i) {
			return nil, resourcev2.NewError("FORBIDDEN", "Resource data payloads cannot be projected.")
		}
	}
	return parts, nil
}

// privateMember says that the host never shows the value of a record member with this name at this depth (0 is a member of the root), nor
// anything beneath it: its name says it holds a secret, or it is a first-level data payload.
func privateMember(name string, depth int) bool {
	normalized := normalizedMemberName(name)
	return sensitiveMemberName(normalized) || payloadMemberName(normalized, depth)
}

// secretMemberName says that a member name names a secret by either of the host's rules: its public projections'
// (privateMember) and its logs'.
func secretMemberName(name string, depth int) bool {
	return privateMember(name, depth) || agentout.SecretKey(name)
}

// Building a replacer costs far more than using it: one serves every name.
var memberNameSeparators = strings.NewReplacer("-", "", "_", "", ".", "") //nolint:gochecknoglobals // A replacer is never changed and is safe for concurrent use.

func normalizedMemberName(name string) string {
	return strings.ToLower(memberNameSeparators.Replace(name))
}

// sensitiveMemberWords are the words that make a member name sensitive wherever they appear in it, once normalized.
const sensitiveMemberWords = "secret password passwd passphrase pwd token credential kubeconfig privatekey clientkey authorization cookie"

func sensitiveMemberName(normalized string) bool {
	for word := range strings.FieldsSeq(sensitiveMemberWords) {
		if strings.Contains(normalized, word) {
			return true
		}
	}
	return false
}

func payloadMemberName(normalized string, depth int) bool {
	return depth == 0 && (normalized == "data" || normalized == "stringdata" || normalized == "binarydata")
}

func projectObservedScalars(ctx context.Context, schema *resourcecatalog.Schema, body resourcev2.Value, paths []string) (*resourcev2.Value, error) {
	if schema == nil {
		return nil, resourcev2.NewError("UNSUPPORTED", "Public scalar projection requires an available declared schema.")
	}
	result := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}
	for _, path := range paths {
		parts, err := observedPublicPointer(path)
		if err != nil {
			return nil, err
		}
		if err := approveObservedSchemaPath(ctx, schema, parts); err != nil {
			return nil, err
		}
		// A mark reaches a member by more rules than the walk of declared fields takes: a pattern, or the additional members of another branch.
		if schema.Marked(ctx, parts) {
			return nil, resourcev2.NewError("FORBIDDEN", "Sensitive schema fields cannot be projected.")
		}
		leaf := body
		for _, part := range parts {
			if leaf.Kind != "map" {
				return nil, resourcev2.NewError("INVALID_REQUEST", "Public scalar paths cannot traverse arrays or scalar values.")
			}
			var exists bool
			leaf, exists = leaf.Map[part]
			if !exists {
				return nil, resourcev2.NewError("NOT_FOUND", "Public scalar field is not observed.")
			}
		}
		switch leaf.Kind {
		case "string", "bool", "int64", "uint64", "double", "timestamp":
		default:
			return nil, resourcev2.NewError("INVALID_REQUEST", "Public projection requires a non-null scalar.")
		}
		if err := resourcev2.ValidateValue(leaf); err != nil {
			return nil, err
		}
		out := result
		for i, part := range parts {
			if i == len(parts)-1 {
				out.Map[part] = leaf
				break
			}
			next, exists := out.Map[part]
			if !exists {
				next = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{}}
				out.Map[part] = next
			}
			out = next
		}
	}
	return &result, nil
}

// Navigate supplies the catalog's branch-aware declaration and scalar typing.
// Inspect the same normalized nodes separately for inherited privacy annotations;
// neither additionalProperties nor dynamic/conditional fields confer approval.
func approveObservedSchemaPath(ctx context.Context, schema *resourcecatalog.Schema, parts []string) error {
	walk, err := walkSchema(schema).members(ctx, parts, scalarKinds)
	if err != nil {
		return err
	}
	return walk.leaf()
}

// valueKinds are the schema types, separated by spaces, that a step of a walk accepts, beside null.
type valueKinds string

const (
	objectKinds valueKinds = "object"
	listKinds   valueKinds = "array"
	scalarKinds valueKinds = "string boolean integer number"
)

func (k valueKinds) holds(kind string) bool {
	return slices.Contains(strings.Fields(string(k)), kind)
}

// schemaWalk is a position of a record that a schema declares, reached through fields that are unconditionally
// declared and pass no sensitive schema. It is a value: two steps from one position do not disturb each other.
type schemaWalk struct {
	schema     *resourcecatalog.Schema
	positions  []resourcecatalog.NodeID
	navigation []resourcecatalog.PathSegment
}

func walkSchema(schema *resourcecatalog.Schema) schemaWalk {
	return schemaWalk{schema: schema, positions: []resourcecatalog.NodeID{schema.Root}, navigation: nil}
}

// members steps through the members that parts name: every one an object but the last, which is of a kind of last.
func (w schemaWalk) members(ctx context.Context, parts []string, last valueKinds) (schemaWalk, error) {
	var err error
	for index, part := range parts {
		kinds := objectKinds
		if index == len(parts)-1 {
			kinds = last
		}
		if w, err = w.step(ctx, resourcecatalog.PathSegment{Kind: resourcecatalog.SegmentField, Name: part}, kinds); err != nil {
			return w, err
		}
	}
	return w, nil
}

// step moves into a member of an object, or into the items of a list, whose values are of one of the kinds or null.
func (w schemaWalk) step(ctx context.Context, segment resourcecatalog.PathSegment, kinds valueKinds) (schemaWalk, error) {
	if err := w.declares(ctx, segment, kinds); err != nil {
		return w, err
	}
	var next []resourcecatalog.NodeID
	err := w.scan(func(node *resourcecatalog.Node) error {
		// An embedded resource may be a Secret, and the payload of one is told by its place at the root of a record: nothing below it is named.
		if node.Embedded {
			return resourcev2.NewError("FORBIDDEN", "Embedded resources cannot be projected.")
		}
		if segment.Kind == resourcecatalog.SegmentItem {
			if node.Positional() {
				return resourcev2.NewError("FORBIDDEN", "Schema does not describe the items of this list alike.")
			}
			if node.Items != 0 {
				next = append(next, node.Items)
			}
			return nil
		}
		for _, property := range node.Properties {
			if property.Name == segment.Name {
				next = append(next, property.Node)
			}
		}
		return nil
	})
	if err != nil {
		return w, err
	}
	return schemaWalk{schema: w.schema, positions: next, navigation: append(slices.Clip(w.navigation), segment)}, nil
}

// declares refuses a step that the schema does not unconditionally declare with one of the kinds.
func (w schemaWalk) declares(ctx context.Context, segment resourcecatalog.PathSegment, kinds valueKinds) error {
	fields, err := resourcecatalog.Navigate(ctx, w.schema, w.navigation, resourcecatalog.DefaultPolicy())
	if err != nil {
		return err
	}
	if fields.Truncated {
		return resourcev2.NewError("RESOURCE_LIMIT", "Schema navigation exceeds host limits.")
	}
	var field *resourcecatalog.FieldInfo
	for i := range fields.Fields {
		candidate := &fields.Fields[i]
		if candidate.Segment.Kind == segment.Kind && candidate.Segment.Name == segment.Name {
			field = candidate
			break
		}
	}
	if field == nil || field.Applicability != resourcecatalog.ApplicabilityUnconditional || len(field.Types) == 0 {
		return resourcev2.NewError("FORBIDDEN", "Public scalar path must be unconditionally declared in the schema.")
	}
	for _, kind := range field.Types {
		if kind != "null" && !kinds.holds(kind) {
			return resourcev2.NewError("FORBIDDEN", "Schema does not approve this public scalar path.")
		}
	}
	return nil
}

// leaf refuses a position whose own schema is sensitive: leaf annotations and referenced/allOf annotations also apply.
func (w schemaWalk) leaf() error {
	return w.scan(func(*resourcecatalog.Node) error { return nil })
}

// sensitiveNode says that a schema marks its values as ones that are never projected.
func sensitiveNode(node *resourcecatalog.Node) bool {
	return node.Sensitive || node.Format == "password" || node.Format == "binary" || node.Format == "byte"
}

// scan visits every schema that applies at the position, through references and composition, and refuses one that is
// sensitive.
func (w schemaWalk) scan(visit func(*resourcecatalog.Node) error) error {
	seen := map[resourcecatalog.NodeID]bool{}
	pending := slices.Clone(w.positions)
	for len(pending) > 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		if len(seen) > resourcecatalog.DefaultPolicy().MaxNavigationVisits {
			return resourcev2.NewError("RESOURCE_LIMIT", "Schema privacy inspection exceeds host limits.")
		}
		node := &w.schema.Document.Nodes[id]
		if sensitiveNode(node) {
			return resourcev2.NewError("FORBIDDEN", "Sensitive schema fields cannot be projected.")
		}
		if err := visit(node); err != nil {
			return err
		}
		pending = append(append(append(append(pending, node.Ref), node.AllOf...), node.AnyOf...), node.OneOf...)
	}
	return nil
}
