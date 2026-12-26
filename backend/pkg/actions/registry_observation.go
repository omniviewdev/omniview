package actions

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ActionObservation is native continuity evidence for a type's advertised
// actions. A preview also pins the exact request without retaining its values.
// Neither a discovery nor a preview conveys execution authority.
type ActionObservation struct {
	registry    *Registry
	key         descriptorEvidenceKey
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
	revision *descriptorEvidence
	seen     time.Time
}

type descriptorRead struct {
	key descriptorEvidenceKey
	// slot is the entry the read began with, and revision what it held then, nil if it had no answer.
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
	var err error
	read.list, read.fingerprints, read.reset, err = r.answerDescriptors(ctx, source, provider, key, catalog)
	return read, err
}

// answerDescriptors asks the provider for the descriptors of key and fingerprints an answer that is a valid advertisement.
// One that cannot then be held to the route (the source moved, or the caller gave up) is given to no one, and is still
// compared with the evidence, which rule 4 (publishDescriptorReadLocked) only removes.
func (r *Registry) answerDescriptors(
	ctx context.Context, source Source, provider resourcev2.ActionCatalog, key descriptorEvidenceKey, catalog Catalog,
) ([]sdkaction.Descriptor, map[string]actionEvidence, bool, error) {
	list, reset, err := askActionDescriptors(ctx, provider, key.route, key.typ, catalog, r.log)
	if err != nil {
		return nil, nil, reset, err
	}
	fingerprints, err := fingerprintDescriptors(list)
	if err != nil {
		return nil, nil, false, err
	}
	if err = verifyActionCatalog(ctx, source, key.route, catalog); err != nil {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.removeContradictedLocked(key, fingerprints)
		return nil, nil, false, err
	}
	return list, fingerprints, false, nil
}

// removeContradictedLocked is rule 4 for an answer that is recorded nowhere: an entry of key that holds another answer is
// removed. An entry with no answer yet holds nothing to compare with.
func (r *Registry) removeContradictedLocked(key descriptorEvidenceKey, fingerprints map[string]actionEvidence) {
	if slot := r.observations[key]; slot != nil && slot.revision != nil && !sameDescriptorEvidence(slot.revision, fingerprints) {
		delete(r.observations, key)
	}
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
			r.retireEvidenceLocked(key)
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
		slot = &descriptorEvidenceSlot{revision: nil, seen: now}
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

// What a read of the descriptors of a type does to the evidence when it ends. A read is a recording one (a discovery that
// observes, the read of a run's plan) or a listing, which records nothing; a plan that its provider rejects has met a reset
// too. The rules fail closed: a reset or a removal ends approvals, and the person is asked again.
//
//  1. Its result equals the entry: nothing changes.
//  2. There is no entry: a recording read records, a listing does nothing.
//  3. Its result differs from the entry, and it is a recording read that saw this revision of the entry when it began: it
//     advances the entry, and the approvals of the actions that did not change stand.
//  4. Its result differs from the entry in any other case (another revision, or an entry made after the read began): the
//     entry is removed. A recording read is refused. A listing records nothing, so its answer is safe and is given.
//  5. It met a provider reset: the evidence of the whole route under the read's source stamp is retired, always. A reset
//     under an old stamp retires nothing that is current.
//
// A recording read makes its entry when it begins, and an entry with no answer yet is no entry to compare with. A recording
// read whose entry is gone when it ends records nothing and is refused: what it began with was retired or removed.
//
// An answer that may not be recorded (its flight was retired, its route catalog replaced, or it could not be held to the
// route once it was there) is compared all the same: what it contradicts is removed.
//
// Unchanged IDs retain their own epochs even when another action changes.
func (r *Registry) publishDescriptorReadLocked(read descriptorRead, fingerprints map[string]actionEvidence, now time.Time) (ActionObservation, error) {
	slot := r.observations[read.key]
	// An empty entry that is not the read's own was made after what it began with was gone.
	if slot == nil || slot.revision == nil && slot != read.slot {
		return ActionObservation{}, errRegistryChanged
	}
	if sameDescriptorEvidence(slot.revision, fingerprints) {
		slot.seen = now
		return ActionObservation{registry: r, key: read.key, revision: slot.revision, requestHash: ""}, nil
	}
	if slot.revision != read.revision {
		delete(r.observations, read.key)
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
	return ActionObservation{registry: r, key: read.key, revision: slot.revision, requestHash: ""}, nil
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
	// Neither is of what was asked: the host adds the revision of the first dry run between the two.
	request.OperationID, request.ExpectedRevision = "", nil
	encoded, err := request.MarshalJSON()
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, r.previewKey())
	_, _ = mac.Write(encoded)
	var sum [sha256.Size]byte
	return hex.EncodeToString(mac.Sum(sum[:0])), nil
}

func newPreviewKey() []byte {
	key := make([]byte, sha256.Size)
	// crypto/rand.Read fills the key or terminates the process.
	_, _ = rand.Read(key)
	return key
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
	for other := range r.observations {
		if other.plugin == key.plugin && other.route == key.route && other.stamp == key.stamp {
			delete(r.observations, other)
		}
	}
}
