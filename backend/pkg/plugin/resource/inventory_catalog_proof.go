package resource

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash"
	"math"
	"reflect"
	"slices"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// inventoryCatalogProof belongs to one authorized route plan. It retains no
// provider containers, request decisions, or copy of the authority store.
type inventoryCatalogProof struct {
	digest      [sha256.Size]byte
	publication *authorityPublication
}

const (
	inventoryCatalogProofNodes  = 1 << 17
	inventoryCatalogProofBytes  = 2 << 20
	inventoryCatalogProofDepth  = 32
	inventoryCatalogDigestBlock = 4 << 10
)

var errInventoryCatalogChanged = resourcev2.NewError(scopeCodeResetRequired, "Inventory catalog content changed without a new revision.")

// errCatalogSuperseded says that a read which began later has bound something else.
var errCatalogSuperseded = resourcev2.NewError(scopeCodeResetRequired, "The catalog changed while this was read.")

func (c *controller) admitEnumerationCatalog(ctx context.Context, pluginID string, provider ResourceProvider, generation *pluginState, request resourcev2.EnumerateRequest, run *inventorySearchRun) (context.Context, resourcev2.ResourceType, error) {
	target := request.Target
	if run == nil {
		return c.admitOperationCatalog(ctx, pluginID, provider, generation, target.Route, target.Authority, target.Provider, request)
	}
	defer c.beginCatalogRead()()
	catalog, read, err := c.askCatalog(ctx, provider, resourcev2.CatalogRequest{Route: target.Route, Refresh: false})
	if err != nil {
		return ctx, resourcev2.ResourceType{}, err
	}
	expectedCatalog := &run.scope.key.catalog
	if run.proof == nil || catalog.Revision != expectedCatalog.revision {
		return c.admitFetchedOperationCatalog(ctx, pluginID, generation, target.Route, catalog, read, target.Authority, target.Provider, request, expectedCatalog)
	}
	if err = checkObservedCatalog(ctx, pluginID, target.Route, catalog); err != nil {
		return ctx, resourcev2.ResourceType{}, err
	}
	if err = c.currentGeneration(ctx, pluginID, generation); err != nil {
		return ctx, resourcev2.ResourceType{}, err
	}
	if digest, ok := inventoryCatalogFingerprint(catalog); !ok || digest != run.proof.digest {
		// An equal revision is not proof of an equal catalog. Validate the new
		// answer and hold it, but never use it to dispatch a page of the old plan.
		if err = resourcev2.ValidateCatalog(catalog); err != nil {
			return ctx, resourcev2.ResourceType{}, errors.Join(errInventoryCatalogChanged, err)
		}
		c.observeReadCatalog(ctx, pluginID, target.Route, captureCatalogAdmission(ctx, generation), catalog, read)
		// Neither the revision nor the binding says that what is held is other.
		c.heldChanged()
		return ctx, resourcev2.ResourceType{}, errInventoryCatalogChanged
	}
	current, err := c.inventoryCatalogAuthorityCurrent(ctx, generation, run)
	if err != nil {
		return ctx, resourcev2.ResourceType{}, err
	}
	if !current {
		return c.admitFetchedOperationCatalog(ctx, pluginID, generation, target.Route, catalog, read, target.Authority, target.Provider, request, expectedCatalog)
	}

	// The complete catalog was validated when the plan was admitted. SDK
	// operation admission only consults the requested descriptor; recheck
	// that descriptor and the whole request, including capability and scope.
	for i := range catalog.Types {
		if catalog.Types[i].Type == target.Type {
			catalog.Types = catalog.Types[i : i+1 : i+1]
			break
		}
	}
	descriptor, err := resourcev2.AdmitCatalogOperation(catalog, request)
	if err != nil {
		return ctx, resourcev2.ResourceType{}, err
	}
	return resourcev2.WithCatalogRevision(ctx, catalog.Revision), descriptor, nil
}

func (c *controller) inventoryCatalogAuthorityCurrent(ctx context.Context, generation *pluginState, run *inventorySearchRun) (bool, error) {
	key := run.scope.key
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if err := c.currentGenerationLocked(ctx, key.pluginID, generation); err != nil {
		return false, err
	}
	if generation.ctx.Err() != nil || generation.sourceEpoch[key.connectionID] != key.epoch ||
		!key.catalog.matches(generation.catalogBindings[key.connectionID]) {
		return false, retiredInventorySearch()
	}
	c.finite.mu.Lock()
	defer c.finite.mu.Unlock()
	resolver := c.finite.authorities[key.pluginID]
	if resolver == nil {
		return false, nil
	}
	snapshot := resolver.snapshot(key.pluginID, key.connectionID)
	return snapshot != nil && snapshot.publication == run.proof.publication &&
		snapshot.bindings[authorityType{key.provider, key.resourceKey}].Authority == key.authority, nil
}

// Fingerprint the typed catalog rather than its revision or JSON projection.
// The static type fixes field order and arity. Lengths, presence, and sequence
// order frame every value; map keys are ordered by their unescaped bytes.
// Unknown shapes or work beyond this optional proof's budget use full admission.
func inventoryCatalogFingerprint(catalog resourcev2.Catalog) ([sha256.Size]byte, bool) {
	var digest [sha256.Size]byte
	var scan inventoryCatalogDigest
	scan.hash = sha256.New()
	scan.nodes, scan.bytes = inventoryCatalogProofNodes, inventoryCatalogProofBytes
	if !scan.visit(reflect.ValueOf(catalog), 0) {
		return digest, false
	}
	scan.flush()
	scan.hash.Sum(digest[:0])
	return digest, true
}

type inventoryCatalogDigest struct {
	hash               hash.Hash
	buf                [inventoryCatalogDigestBlock]byte
	used, nodes, bytes int
}

func (s *inventoryCatalogDigest) flush() {
	_, _ = s.hash.Write(s.buf[:s.used]) // SHA-256 writes never return errors.
	s.used = 0
}

func (s *inventoryCatalogDigest) word(value uint64) {
	if len(s.buf)-s.used < binary.MaxVarintLen64 {
		s.flush()
	}
	s.used += binary.PutUvarint(s.buf[s.used:], value)
}

func (s *inventoryCatalogDigest) text(value string) bool {
	if len(value) > s.bytes {
		return false
	}
	s.bytes -= len(value)
	s.word(uint64(len(value)))
	for len(value) != 0 {
		n := copy(s.buf[s.used:], value)
		s.used += n
		value = value[n:]
		if s.used == len(s.buf) {
			s.flush()
		}
	}
	return true
}

func (s *inventoryCatalogDigest) visit(v reflect.Value, depth int) bool {
	if s.nodes == 0 || depth > inventoryCatalogProofDepth {
		return false
	}
	s.nodes--
	switch v.Kind() { //nolint:exhaustive // Other shapes cannot produce a reusable proof.
	case reflect.String:
		return s.text(v.String())
	case reflect.Bool:
		s.present(v.Bool())
	case reflect.Float64:
		s.word(math.Float64bits(v.Float()))
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		s.word(uint64(v.Int())) //nolint:gosec // The bits of the value, not a quantity: a negative number hashes as its two's complement.
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		s.word(v.Uint())
	case reflect.Pointer:
		return !s.present(!v.IsNil()) || s.visit(v.Elem(), depth+1)
	case reflect.Slice:
		return !s.present(!v.IsNil()) || s.sequence(v, depth+1)
	case reflect.Struct:
		for i := range v.NumField() {
			field := v.Field(i)
			if field.IsZero() && unchargedWhenUnset(v.Type(), v.Type().Field(i).Name) {
				s.word(0)
				continue
			}
			if !s.visit(field, depth+1) {
				return false
			}
		}
	case reflect.Map:
		return !s.present(!v.IsNil()) || s.mapEntries(v, depth+1)
	default:
		return false
	}
	return true
}

// unchargedWhenUnset names the catalog members that SDK v0.59.0 and later added. Unset, each is proved by one presence word
// and charges no node, so a catalog that does not use them costs what it cost before them; set, it is visited like any other
// member. A member that a later SDK adds to a catalog belongs here too.
func unchargedWhenUnset(owner reflect.Type, member string) bool {
	switch owner {
	case reflect.TypeFor[resourcev2.Catalog]():
		return member == "Dropped" || member == "Unread"
	case reflect.TypeFor[resourcev2.ResourceType]():
		return member == "ShortNames" || member == "Categories" || member == "Keywords" || member == "Presentation" || member == "AgentValues" || member == "DeletesContents" || member == "Plural" || member == "Writes"
	case reflect.TypeFor[resourcev2.Capability]():
		return member == "DryRun" || member == "Patch"
	}
	return false
}

func (s *inventoryCatalogDigest) present(present bool) bool {
	if present {
		s.word(1)
	} else {
		s.word(0)
	}
	return present
}

func (s *inventoryCatalogDigest) sequence(v reflect.Value, depth int) bool {
	length := v.Len()
	if length > s.nodes {
		return false
	}
	s.word(uint64(length)) //nolint:gosec // Slice length is nonnegative and bounded above.
	for i := range length {
		if !s.visit(v.Index(i), depth) {
			return false
		}
	}
	return true
}

func (s *inventoryCatalogDigest) mapEntries(v reflect.Value, depth int) bool {
	length := v.Len()
	if v.Type().Key().Kind() != reflect.String || length > s.nodes/2 {
		return false
	}
	s.word(uint64(length)) //nolint:gosec // Map length is nonnegative and bounded above.
	if length == 0 {
		return true
	}
	keys := v.MapKeys()
	remaining := s.bytes
	for _, key := range keys {
		remaining -= len(key.String())
		if remaining < 0 {
			return false
		}
	}
	slices.SortFunc(keys, func(a, b reflect.Value) int { return cmp.Compare(a.String(), b.String()) })
	for _, key := range keys {
		if !s.visit(key, depth) || !s.visit(v.MapIndex(key), depth) {
			return false
		}
	}
	return true
}
