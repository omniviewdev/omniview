package resource

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/utils"
	"github.com/omniviewdev/omniview/internal/appstate"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const authorityStoreName = "resource-authorities-v1"

// Store bytes are read with a 32 MiB ceiling; SDK JSON admission additionally
// enforces its document-byte, depth, node and field limits. Binding count is
// another upper bound, not a promise that every 65,536-entry store is admissible.
const maxAuthorityBindings = 65536
const maxAuthorityStoreBytes = 32 << 20

// AuthorityResolution is host identity evidence, never authorization or permission
// to share bodies, caches, or projections. Changed requires acquisition invalidation.
type AuthorityResolution struct {
	Authority   string
	Continuity  string
	Limitations []string
	Changed     bool
}

type authorityRoute struct{ Plugin, Connection, Provider, ResourceType string }
type authorityBinding struct {
	Authority string
	HasHint   bool
	Hint      resourcev2.NativeAuthorityHint
}

// authorityDiskEntry is private persistence data, not a public resource DTO.
// A sequence permits detecting duplicate routes before inserting into the map.
type authorityDiskEntry struct {
	Plugin       string                          `json:"plugin"`
	Connection   string                          `json:"connection"`
	Provider     string                          `json:"provider"`
	ResourceType string                          `json:"resourceType"`
	Authority    string                          `json:"authority"`
	Hint         *resourcev2.NativeAuthorityHint `json:"hint,omitempty"`
}

type authorityFileStore interface {
	OpenFile(string, int, os.FileMode) (*os.File, error)
	Remove(string) error
	Rename(string, string) error
}

// AuthorityResolver owns one plugin-scoped store. The controller must retain one
// resolver per store; concurrent resolver instances must not write the same store.
// Equal validated hints may share only within one coherent connection catalog.
// No native scheme is reviewed for stable continuity across routes or epochs.
// Missing hints cannot detect retargeting. Deleting local state loses continuity.
// No incarnation is inferred. Neither endpoints nor credentials are inspected.
type AuthorityResolver struct {
	mu       sync.Mutex
	root     authorityFileStore
	bindings map[authorityRoute]authorityBinding
	// published is an immutable snapshot, replaced on every change, so source
	// sessions bind link targets without the lock.
	published atomic.Pointer[authoritySnapshot]
}

type authoritySnapshot struct {
	bindings    map[authorityRoute]authorityBinding
	publication *authorityPublication
}

// A certificate can retain this unique token without keeping the snapshot's
// bindings alive. Even an empty replacement snapshot has a different token.
type authorityPublication struct{ _ byte }

// A published map is immutable. Updates install a replacement only after it
// has reached the durable store.
func (r *AuthorityResolver) publishLocked() {
	r.published.Store(&authoritySnapshot{bindings: r.bindings, publication: new(authorityPublication)})
}

// Bound is the authority the host bound to one type of a route, read without
// the resolver's lock.
func (r *AuthorityResolver) Bound(pluginID, connectionID, provider, resourceType string) (string, bool) {
	if r == nil {
		return "", false
	}
	snapshot := r.published.Load()
	if snapshot == nil {
		return "", false
	}
	binding, ok := snapshot.bindings[authorityRoute{pluginID, connectionID, provider, resourceType}]
	return binding.Authority, ok
}

func NewAuthorityResolver(root *appstate.ScopedRoot) (*AuthorityResolver, error) {
	if root == nil {
		return nil, errors.New("authority: nil plugin store")
	}
	store, err := utils.GetStore(authorityStoreName, root)
	if err != nil {
		return nil, err
	}
	defer h3Close(store, "authority_store_close")
	data, err := io.ReadAll(io.LimitReader(store, maxAuthorityStoreBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxAuthorityStoreBytes {
		return nil, errors.New("authority: store exceeds byte limit")
	}
	r := &AuthorityResolver{root: root, bindings: make(map[authorityRoute]authorityBinding)}
	if len(data) == 0 {
		r.publishLocked()
		return r, nil
	}
	// Validate before concrete decoding: depth, nodes, duplicate fields and UTF-8
	// are bounded by the canonical SDK JSON admission policy.
	if err := resourcev2.ValidateJSON(data); err != nil {
		return nil, fmt.Errorf("authority: invalid store JSON: %w", err)
	}
	if bytes.TrimSpace(data)[0] != '[' {
		return nil, errors.New("authority: store must contain an entry sequence")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var entries []authorityDiskEntry
	if err := decoder.Decode(&entries); err != nil {
		return nil, fmt.Errorf("authority: decode store: %w", err)
	}
	if len(entries) > maxAuthorityBindings {
		return nil, errors.New("authority: binding limit exceeded")
	}
	for _, entry := range entries {
		route := authorityRoute{entry.Plugin, entry.Connection, entry.Provider, entry.ResourceType}
		if route.Plugin == "" || route.Connection == "" || route.Provider == "" || route.ResourceType == "" || entry.Authority == "" {
			return nil, errors.New("authority: invalid persisted binding")
		}
		if _, duplicate := r.bindings[route]; duplicate {
			return nil, errors.New("authority: duplicate persisted route")
		}
		binding := authorityBinding{Authority: entry.Authority, HasHint: entry.Hint != nil}
		if entry.Hint != nil {
			binding.Hint = *entry.Hint
		}
		r.bindings[route] = binding
	}
	r.publishLocked()
	return r, nil
}

// ObserveCatalog atomically assigns all Types in one validated source observation.
// Nil hints remain Type-local. Equal typed hints share a host-issued backing ID
// only in this route's current catalog. A surviving member with the same typed
// hint justifies reusing its active cohort ID when Types join, leave, or return.
// With no such current member, a fresh ID is issued; historical cohorts are never
// searched or resurrected. Removed Types and replaced providers are retired.
// Saved references are never rewritten to a replacement authority.
func (r *AuthorityResolver) ObserveCatalog(pluginID, connectionID string, catalog resourcev2.Catalog) (map[string]AuthorityResolution, error) {
	if pluginID == "" || connectionID == "" || !utf8.ValidString(pluginID) || !utf8.ValidString(connectionID) {
		return nil, errors.New("authority: explicit UTF-8 plugin and connection required")
	}
	if err := resourcev2.ValidateCatalog(catalog); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	replacement, results, err := planAuthorityCatalog(r.bindings, pluginID, connectionID, catalog)
	if err != nil || replacement == nil {
		return results, err
	}
	if err := r.persist(replacement); err != nil {
		return nil, err
	}
	return results, nil
}

func planAuthorityCatalog(bindings map[authorityRoute]authorityBinding, pluginID, connectionID string, catalog resourcev2.Catalog) (map[authorityRoute]authorityBinding, map[string]AuthorityResolution, error) {
	previous := make(map[authorityRoute]authorityBinding)
	for route, binding := range bindings {
		if route.Plugin == pluginID && route.Connection == connectionID {
			previous[route] = binding
		}
	}
	if len(bindings)-len(previous)+len(catalog.Types) > maxAuthorityBindings {
		return nil, nil, errors.New("authority: binding limit exceeded")
	}
	type hintGroup struct {
		Hint        resourcev2.NativeAuthorityHint
		HasHint     bool
		UnknownType string
	}
	groups := make(map[hintGroup][]string)
	for _, descriptor := range catalog.Types {
		group := hintGroup{UnknownType: descriptor.Type}
		if descriptor.NativeAuthorityHint != nil {
			group = hintGroup{Hint: *descriptor.NativeAuthorityHint, HasHint: true}
		}
		groups[group] = append(groups[group], descriptor.Type)
	}
	next := make(map[authorityRoute]authorityBinding, len(catalog.Types))
	results := make(map[string]AuthorityResolution, len(catalog.Types))
	for group, resourceTypes := range groups {
		authority := ""
		reuse := true
		for _, resourceType := range resourceTypes {
			old, exists := previous[authorityRoute{pluginID, connectionID, catalog.Provider, resourceType}]
			if !exists || old.HasHint != group.HasHint || old.Hint != group.Hint {
				continue
			}
			if authority == "" {
				authority = old.Authority
			} else if authority != old.Authority {
				reuse = false
			}
		}
		if !reuse || authority == "" {
			id, err := uuid.NewRandom()
			if err != nil {
				return nil, nil, fmt.Errorf("authority: issue ID: %w", err)
			}
			authority = "local:" + id.String()
		}
		for _, resourceType := range resourceTypes {
			route := authorityRoute{pluginID, connectionID, catalog.Provider, resourceType}
			next[route] = authorityBinding{Authority: authority, HasHint: group.HasHint, Hint: group.Hint}
			old, existed := previous[route]
			results[resourceType] = authorityResult(authority, existed && old.Authority != authority)
		}
	}
	if maps.Equal(previous, next) {
		return nil, results, nil
	}
	replacement := make(map[authorityRoute]authorityBinding, len(bindings)-len(previous)+len(next))
	for route, binding := range bindings {
		if route.Plugin != pluginID || route.Connection != connectionID {
			replacement[route] = binding
		}
	}
	maps.Copy(replacement, next)
	return replacement, results, nil
}

func authorityResult(id string, changed bool) AuthorityResolution {
	return AuthorityResolution{Authority: id, Continuity: resourcev2.ContinuityConnectionLocal, Changed: changed, Limitations: []string{
		"Connection-local identity only; equal hints share only within the current catalog and aliases remain isolated.",
		"Continuity requires this local store; unreported retargeting cannot be detected.",
	}}
}

// Catalog admission stages writes and fsync outside the host admission locks.
func (r *AuthorityResolver) stage(bindings map[authorityRoute]authorityBinding) (string, error) {
	entries := make([]authorityDiskEntry, 0, len(bindings))
	for route, binding := range bindings {
		entry := authorityDiskEntry{Plugin: route.Plugin, Connection: route.Connection, Provider: route.Provider, ResourceType: route.ResourceType, Authority: binding.Authority}
		if binding.HasHint {
			hint := binding.Hint
			entry.Hint = &hint
		}
		entries = append(entries, entry)
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return "", err
	}
	if len(data) > maxAuthorityStoreBytes {
		return "", errors.New("authority: store exceeds byte limit")
	}
	// Never write state that the bounded reader would reject after restart.
	if err := resourcev2.ValidateJSON(data); err != nil {
		return "", fmt.Errorf("authority: store JSON limit: %w", err)
	}
	temp := authorityStoreName + "." + uuid.NewString() + ".tmp"
	file, err := r.root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	if _, err = file.Write(data); err != nil {
		file.Close()
		r.root.Remove(temp)
		return "", err
	}
	if err = file.Sync(); err != nil {
		file.Close()
		r.root.Remove(temp)
		return "", err
	}
	if err = file.Close(); err != nil {
		r.root.Remove(temp)
		return "", err
	}
	return temp, nil
}

// install serializes the final replacement per plugin, never across plugins.
// Caller holds r.mu and has checked the snapshot used to prepare temp.
func (r *AuthorityResolver) install(temp string, bindings map[authorityRoute]authorityBinding) error {
	if err := r.root.Rename(temp, authorityStoreName); err != nil {
		return err
	}
	r.bindings = bindings
	r.publishLocked()
	return nil
}

func (r *AuthorityResolver) persist(bindings map[authorityRoute]authorityBinding) error {
	temp, err := r.stage(bindings)
	if err != nil {
		return err
	}
	defer r.root.Remove(temp)
	return r.install(temp, bindings)
}

// InvalidateConnection retires every provider binding for an explicitly changed
// route. Retargeting must not reuse authority merely because its hint is equal.
// A failed durable write leaves the old in-memory bindings unchanged.
func (r *AuthorityResolver) InvalidateConnection(pluginID, connectionID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.invalidateConnectionLocked(pluginID, connectionID)
}

func (r *AuthorityResolver) invalidateConnectionLocked(pluginID, connectionID string) error {
	var replacement map[authorityRoute]authorityBinding
	for route := range r.bindings {
		if route.Plugin == pluginID && route.Connection == connectionID {
			if replacement == nil {
				replacement = maps.Clone(r.bindings)
			}
			delete(replacement, route)
		}
	}
	if replacement == nil {
		return nil
	}
	return r.persist(replacement)
}

// hasUnprovenRestartBindings reports assignments requiring retirement before a
// new native source generation can use this route. Persisted hints alone carry
// no reviewed cross-restart continuity proof, including reliable hints.
func (r *AuthorityResolver) hasUnprovenRestartBindings(pluginID, connectionID string) bool {
	for route := range r.published.Load().bindings {
		if route.Plugin == pluginID && route.Connection == connectionID {
			return true
		}
	}
	return false
}

// Matches checks a current host-issued binding without creating identity state.
func (r *AuthorityResolver) Matches(pluginID, connectionID, provider, resourceType, authority string) bool {
	bound, exists := r.Bound(pluginID, connectionID, provider, resourceType)
	return exists && authority != "" && bound == authority
}
