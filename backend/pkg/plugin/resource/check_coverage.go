package resource

import (
	"cmp"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// CheckCoverageReason says why a type that checks read is not fully read.
type CheckCoverageReason string

const (
	// CheckCoverageWaiting says the type has not been listed yet.
	CheckCoverageWaiting CheckCoverageReason = "waiting"
	// CheckCoverageUnsupported says the host does not follow the type for what wants it.
	CheckCoverageUnsupported CheckCoverageReason = "unsupported"
	// CheckCoverageDenied says the access to the type was refused.
	CheckCoverageDenied CheckCoverageReason = "denied"
	// CheckCoverageUnavailable says the type could not be read.
	CheckCoverageUnavailable CheckCoverageReason = "unavailable"
	// CheckCoverageOverLimit says the host holds no more background reads.
	CheckCoverageOverLimit CheckCoverageReason = "over-limit"
	// CheckCoverageIncomplete says the source listed only part of the type.
	CheckCoverageIncomplete CheckCoverageReason = "incomplete"
	// CheckCoverageNoBody says a check reads bodies, which are not read.
	CheckCoverageNoBody CheckCoverageReason = "no-body"
)

// CheckTypeCoverage is a type that checks read and that is not fully read.
type CheckTypeCoverage struct {
	Type   string
	Reason CheckCoverageReason
}

// CheckConnectionCoverage is what the checks of a connection covered. A type is covered only when the connection is
// neither off nor unread and Types does not name it.
type CheckConnectionCoverage struct {
	// Off says no check runs on the connection.
	Off bool
	// Unread says why which types the checks want is not known, or none of them is read: empty once the catalog is read.
	Unread CheckCoverageReason
	// Types are ordered by name. While Unread is set they name what the checks that are on read, as the checks write it,
	// a wildcard or a prefix among them, and the types known from an earlier catalog.
	Types []CheckTypeCoverage
	// Engine is what the engine counted: nothing for a connection it does not watch.
	Engine checks.Coverage
}

// Coverage says what the checks of a connection read, computed from its table when asked.
func (h *CheckHost) Coverage(pluginID, connection string) CheckConnectionCoverage {
	var coverage CheckConnectionCoverage
	key := ingestConnectionKey{pluginID: pluginID, connection: connection}
	if !h.enabled(key) {
		coverage.Off = true
		return coverage
	}
	held := h.tableOf(key)
	coverage.Unread = held.unread
	if coverage.Unread == "" && (!held.applied || held.observed == nil) {
		coverage.Unread = CheckCoverageWaiting
	}
	types := held.types
	h.followed(types, held.followers)
	if held.observed != nil {
		// What the packs want since the table was computed is not read yet.
		if held.applied && held.catalog != nil {
			for typ := range checkTable(*held.catalog, h.feed.patterns(*held.observed)) {
				if _, computed := types[typ]; !computed {
					types[typ] = CheckCoverageWaiting
				}
			}
		}
		coverage.Engine = h.engine.Coverage(held.observed.ID)
	}
	if coverage.Unread != "" {
		// An empty list would read as all covered.
		h.wanted(types, key, coverage.Unread)
	}
	for typ, reason := range types {
		if reason != "" {
			coverage.Types = append(coverage.Types, CheckTypeCoverage{Type: typ, Reason: reason})
		}
	}
	slices.SortFunc(coverage.Types, func(a, b CheckTypeCoverage) int { return cmp.Compare(a.Type, b.Type) })
	return coverage
}

// heldTable is what a connection holds of its table at one instant.
type heldTable struct {
	observed  *checks.Connection
	catalog   *resourcev2.Catalog
	applied   bool
	unread    CheckCoverageReason
	types     map[string]CheckCoverageReason
	followers map[string]*checkFollower
}

func (h *CheckHost) tableOf(key ingestConnectionKey) heldTable {
	held := heldTable{
		observed: nil, catalog: nil, applied: false, unread: CheckCoverageUnavailable,
		types: make(map[string]CheckCoverageReason), followers: make(map[string]*checkFollower),
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.connections[key]
	if c == nil {
		return held
	}
	held.observed, held.catalog, held.applied, held.unread = c.observed, c.catalog, c.applied, c.unread
	for typ, entry := range c.table {
		if entry.follower != nil {
			held.followers[typ] = entry.follower
		}
		held.types[typ] = entry.reason
	}
	return held
}

// followed puts what each follower says of its type.
func (h *CheckHost) followed(types map[string]CheckCoverageReason, followers map[string]*checkFollower) {
	for typ, f := range followers {
		f.mu.Lock()
		reason := f.reason
		f.mu.Unlock()
		if reason == "" && h.feed.wantsBody(f.connection, typ) {
			reason = CheckCoverageNoBody
		}
		types[typ] = reason
	}
}

// wanted names what the checks that are on read of a connection, as the checks write it, and is not named yet.
func (h *CheckHost) wanted(types map[string]CheckCoverageReason, key ingestConnectionKey, reason CheckCoverageReason) {
	document := h.store.For(key.pluginID, key.connection)
	for _, target := range h.engine.Targets(key.pluginID) {
		if types[target.Type] == "" && document.Check(target.Check, h.development).Enabled {
			types[target.Type] = reason
		}
	}
}
