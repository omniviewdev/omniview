package resource

import (
	"context"
	"sync"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type admissionBatchContextKey struct{}

type admissionBatchKey struct {
	plugin     string
	route      resourcev2.AccessRoute
	generation *pluginState
	epoch      sourceEpochSnapshot
	typ        string
}

type admissionBatch struct {
	mu      sync.Mutex
	entries map[admissionBatchKey]ancillaryCatalogAdmission
}

func (b *admissionBatch) lookup(key admissionBatchKey) (ancillaryCatalogAdmission, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.entries[key]
	return entry, ok
}

func (b *admissionBatch) store(key admissionBatchKey, entry ancillaryCatalogAdmission) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.entries == nil {
		b.entries = make(map[admissionBatchKey]ancillaryCatalogAdmission)
	}
	b.entries[key] = entry
}

func admissionBatchFrom(ctx context.Context) *admissionBatch {
	batch, _ := ctx.Value(admissionBatchContextKey{}).(*admissionBatch)
	return batch
}

// WithAdmissionBatch scopes reference admissions made with the returned context
// to one sequential admission pass: the route catalog, its validation and the
// authority resolution for a resource type are acquired once and shared by the
// admissions that follow. Every reference is still individually authorized,
// address-checked and generation-fenced.
// The batch does not coordinate overlapping admissions, so never share it between
// goroutines. Discard the context when the pass completes; never retain it
// across deliveries, where a catalog or authority may have changed.
func WithAdmissionBatch(ctx context.Context) context.Context {
	batch, _ := WithReleasableAdmissionBatch(ctx)
	return batch
}

// WithReleasableAdmissionBatch is WithAdmissionBatch for a caller that keeps an admitted context after its pass. A
// context holds its batch for as long as it lives, with the catalogs that the batch read: release drops them when the
// pass completes. It drops nothing of a batch that ctx already had, which is its maker's to release.
func WithReleasableAdmissionBatch(ctx context.Context) (context.Context, func()) {
	if admissionBatchFrom(ctx) != nil {
		return ctx, func() {}
	}
	batch := &admissionBatch{mu: sync.Mutex{}, entries: nil}
	return context.WithValue(ctx, admissionBatchContextKey{}, batch), batch.release
}

func (b *admissionBatch) release() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.entries = nil
}
