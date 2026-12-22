package actions

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"time"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ActionObservation is native continuity evidence for a type's advertised
// actions. A preview also pins the exact request without retaining its values.
// Neither a discovery nor a preview conveys execution authority.
type ActionObservation struct {
	registry *Registry
	key      descriptorEvidenceKey
	// slot is the entry that the observation was read into.
	slot        *descriptorEvidenceSlot
	revision    *descriptorEvidence
	requestHash string
}

// Lifetime is the lifetime of the plugin instance that the advertisement came from, as a context that only says when it ends (no
// values, no access to the provider). It is nil for an observation that has none. A holder that waits on the person's answer ends
// with it: a plugin replaced under the same ids is not the one that was asked about.
func (o ActionObservation) Lifetime() context.Context {
	if o.key.stamp.Generation == nil {
		return nil
	}
	return lifetimeOnly{o.key.stamp.Generation}
}

type lifetimeOnly struct{ source context.Context }

func (l lifetimeOnly) Deadline() (time.Time, bool) { return l.source.Deadline() }
func (l lifetimeOnly) Done() <-chan struct{}       { return l.source.Done() }
func (l lifetimeOnly) Err() error                  { return l.source.Err() }
func (lifetimeOnly) Value(any) any                 { return nil }

type actionObservationContextKey struct{}

// WithActionObservation binds an advertisement to native action admission.
// It cannot replace invocation authorization or the exact descriptor pin.
func WithActionObservation(ctx context.Context, observation ActionObservation) context.Context {
	return context.WithValue(ctx, actionObservationContextKey{}, observation)
}

type descriptorEvidenceKey struct {
	plugin string
	route  resourcev2.AccessRoute
	typ    string
	stamp  Stamp
}

func evidenceKey(key registryType, stamp Stamp) descriptorEvidenceKey {
	return descriptorEvidenceKey{plugin: key.plugin, route: key.route, typ: key.typ, stamp: stamp}
}

type actionEvidence struct {
	fingerprint [sha256.Size]byte
	epoch       uint64
}

type descriptorEvidence struct {
	byID map[string]actionEvidence
}

type descriptorEvidenceSlot struct {
	// contradicted says that a listing removed the entry (contradictLocked).
	contradicted bool
	revision     *descriptorEvidence
	seen         time.Time
}

type descriptorRead struct {
	key      descriptorEvidenceKey
	slot     *descriptorEvidenceSlot
	revision *descriptorEvidence
}

type descriptorReadResult struct {
	version      descriptorRead
	list         []sdkaction.Descriptor
	fingerprints map[string]actionEvidence
	reset        bool
}

func (r *Registry) readDescriptorEvidence(ctx context.Context, source Source, provider resourcev2.ActionCatalog, key descriptorEvidenceKey, catalog Catalog) (descriptorReadResult, error) {
	var read descriptorReadResult
	if err := verifyActionCatalog(ctx, source, key.route, catalog); err != nil {
		return read, err
	}
	read.version = r.beginDescriptorRead(key)
	list, reset, err := fetchActionDescriptors(ctx, source, provider, key.route, key.typ, catalog)
	read.list, read.reset = list, reset
	if err != nil {
		return read, err
	}
	read.fingerprints, err = fingerprintDescriptors(list)
	return read, err
}

// observeDescriptors records uncached reads, without letting those views warm
// owner-specific execution entries or expose their discovery contexts.
func (r *Registry) observeDescriptors(ctx context.Context, source Source, provider resourcev2.ActionCatalog, key descriptorEvidenceKey, catalog Catalog) ([]sdkaction.Descriptor, ActionObservation, error) {
	read, err := r.readDescriptorEvidence(ctx, source, provider, key, catalog)
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if err != nil {
		if read.reset {
			r.retireDescriptorReadLocked(read.version)
		}
		return nil, ActionObservation{}, err
	}
	observed, err := r.publishDescriptorReadLocked(read.version, read.fingerprints, now)
	if err != nil {
		return nil, ActionObservation{}, err
	}
	return read.list, observed, nil
}

func (r *Registry) beginDescriptorRead(key descriptorEvidenceKey) descriptorRead {
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	slot := r.observations[key]
	if slot == nil {
		slot = &descriptorEvidenceSlot{revision: nil, seen: now, contradicted: false}
		keepRegistryEntry(r.observations, key, slot, registryTypeLimit, func(e *descriptorEvidenceSlot) time.Time { return e.seen })
	}
	return descriptorRead{key: key, slot: slot, revision: slot.revision}
}

// Digest only admitted metadata, once per acquisition rather than per menu or
// execution. Raw declarations and caller views stay in their own caches.
func fingerprintDescriptors(list []sdkaction.Descriptor) (map[string]actionEvidence, error) {
	var fingerprints map[string]actionEvidence
	if len(list) != 0 {
		fingerprints = make(map[string]actionEvidence, len(list))
	}
	for i := range list {
		encoded, err := json.Marshal(&list[i])
		if err != nil {
			return nil, actionProtocolError("Invalid advertised action descriptor.")
		}
		fingerprints[list[i].ID] = actionEvidence{fingerprint: sha256.Sum256(encoded), epoch: 0}
	}
	return fingerprints, nil
}

// A late response cannot replace a newer observation. An identical validated
// read can join the current revision; unchanged IDs retain their own epochs
// even when another action changes.
func (r *Registry) publishDescriptorReadLocked(read descriptorRead, fingerprints map[string]actionEvidence, now time.Time) (ActionObservation, error) {
	if r.observations[read.key] != read.slot {
		return ActionObservation{}, errRegistryChanged
	}
	slot := read.slot
	if sameDescriptorEvidence(slot.revision, fingerprints) {
		slot.seen = now
		return ActionObservation{registry: r, key: read.key, slot: slot, revision: slot.revision, requestHash: ""}, nil
	}
	if slot.revision != read.revision {
		return ActionObservation{}, errRegistryChanged
	}
	r.version++
	for id, evidence := range fingerprints {
		evidence.epoch = r.version
		if slot.revision != nil {
			if previous, present := slot.revision.byID[id]; present && previous.fingerprint == evidence.fingerprint {
				evidence.epoch = previous.epoch
			}
		}
		fingerprints[id] = evidence
	}
	slot.revision, slot.seen = &descriptorEvidence{byID: fingerprints}, now
	return ActionObservation{registry: r, key: read.key, slot: slot, revision: slot.revision, requestHash: ""}, nil
}

func sameDescriptorEvidence(revision *descriptorEvidence, next map[string]actionEvidence) bool {
	if revision == nil || len(revision.byID) != len(next) {
		return false
	}
	for id, evidence := range next {
		if previous, present := revision.byID[id]; !present || previous.fingerprint != evidence.fingerprint {
			return false
		}
	}
	return true
}

// contradictedLocked says that a listing removed the entry that the observation was read into.
func (o ActionObservation) contradictedLocked() bool { return o.slot != nil && o.slot.contradicted }

// An empty ID is a list lookup: the complete advertisement must still match.
func (o ActionObservation) currentLocked(id string) bool {
	if o.revision == nil {
		return false
	}
	slot := o.registry.observations[o.key]
	if slot == nil || slot.revision == nil {
		return false
	}
	if id == "" {
		return slot.revision == o.revision
	}
	return slot.revision.byID[id].epoch == o.revision.byID[id].epoch
}

func (o ActionObservation) listCurrent() bool { return o.current("") }

// current says whether the shared descriptor evidence of the action id (of the whole list, for ""), which this observation was
// read from, is still the registry's: no window has replaced or retired it since.
func (o ActionObservation) current(id string) bool {
	o.registry.mu.Lock()
	defer o.registry.mu.Unlock()
	return o.currentLocked(id)
}

func (o ActionObservation) checkAgainst(actual ActionObservation, id string) error {
	if o.registry == nil || o.registry != actual.registry || o.key != actual.key || o.revision == nil || actual.revision == nil {
		return errRegistryChanged
	}
	approved, current := o.revision.byID[id], actual.revision.byID[id]
	if approved.epoch == 0 || current.epoch == 0 || approved.fingerprint != current.fingerprint {
		return errRegistryChanged
	}
	o.registry.mu.Lock()
	defer o.registry.mu.Unlock()
	if !o.currentLocked(id) {
		return errRegistryChanged
	}
	return nil
}

// History intentionally omits private parameters. For continuity we need every
// parameter, so hash the SDK's canonical target (including incarnation), action
// and tagged input under a separate, registry-private key. Include the actual
// descriptor passed to the provider as well as the registry's declaration.
// The host assigns an operation ID only after recording the previewed run.
func (r *Registry) previewRequestHash(request resourcev2.ActionRequest) (string, error) {
	request.OperationID = ""
	encoded, err := request.MarshalJSON()
	if err != nil {
		return "", err
	}
	return r.previewKey().hash(encoded), nil
}

func (o ActionObservation) checkRequest(input resourcev2.ActionRequest) error {
	if o.requestHash != "" {
		hash, err := o.registry.previewRequestHash(input)
		if err != nil || hash != o.requestHash {
			return errRegistryChanged
		}
	}
	return o.checkAgainst(o, input.Action)
}

func (r *Registry) requiredObservation(ctx context.Context, key registryType, input *resourcev2.ActionRequest) (ActionObservation, error) {
	approved, attached := ctx.Value(actionObservationContextKey{}).(ActionObservation)
	if !attached {
		return approved, nil
	}
	if approved.registry != r || approved.key != evidenceKey(key, approved.key.stamp) {
		return ActionObservation{}, errRegistryChanged
	}
	return approved, approved.checkRequest(*input)
}

func (r *Registry) retireEvidenceLocked(key descriptorEvidenceKey) {
	sameRoute := func(other descriptorEvidenceKey) bool {
		return other.plugin == key.plugin && other.route == key.route && other.stamp == key.stamp
	}
	for other := range r.observations {
		if sameRoute(other) {
			delete(r.observations, other)
		}
	}
	for listing := range r.listings {
		listing.retired = listing.retired || sameRoute(listing.key)
	}
}

// A read whose entry a listing removed retires the route all the same: the reset it met is the route's, and the listing
// took only what it contradicted.
func (r *Registry) retireDescriptorReadLocked(read descriptorRead) {
	if read.slot.revision == read.revision && (r.observations[read.key] == read.slot || read.slot.contradicted) {
		r.retireEvidenceLocked(read.key)
	}
}

// contradictLocked removes the entry of key, which a listing found to be wrong: what rests on it fails closed, and a read
// under way that holds it is refused. The entry is marked, so that a reset that such a read or a plan of it meets later is
// still acted on.
func (r *Registry) contradictLocked(key descriptorEvidenceKey) {
	if slot := r.observations[key]; slot != nil {
		slot.contradicted = true
		delete(r.observations, key)
	}
}
