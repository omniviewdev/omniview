package resource

import (
	"cmp"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
)

// CheckCoverageReason says why a type that checks read is not fully read.
type CheckCoverageReason string

const (
	// CheckCoverageWaiting says the type has not been listed yet.
	CheckCoverageWaiting CheckCoverageReason = "waiting"
	// CheckCoverageUnsupported says the type cannot be followed.
	CheckCoverageUnsupported CheckCoverageReason = "unsupported"
	// CheckCoverageDenied says the access to the type was refused.
	CheckCoverageDenied CheckCoverageReason = "denied"
	// CheckCoverageUnavailable says the source of the type could not be read.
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

// CheckConnectionCoverage is what the checks of a connection covered.
type CheckConnectionCoverage struct {
	// Off says no check runs on the connection.
	Off bool
	// Types are ordered by name.
	Types []CheckTypeCoverage
	// Engine is what the engine counted: nothing for a connection it does not watch.
	Engine checks.Coverage
}

// Coverage says what the checks of a connection read, computed when asked.
func (h *CheckHost) Coverage(pluginID, connection string) CheckConnectionCoverage {
	var coverage CheckConnectionCoverage
	key := ingestConnectionKey{pluginID: pluginID, connection: connection}
	if !h.enabled(key) {
		coverage.Off = true
		return coverage
	}
	c := h.connection(key)
	if c == nil {
		return coverage
	}
	c.mu.Lock()
	observed := c.observed
	types := make(map[string]CheckCoverageReason, len(c.refused))
	for typ, reason := range c.refused {
		types[typ] = reason
	}
	followers := make([]*checkFollower, 0, len(c.followers))
	for _, f := range c.followers {
		followers = append(followers, f)
	}
	c.mu.Unlock()
	if observed == nil {
		return coverage
	}
	for _, f := range followers {
		f.mu.Lock()
		reason := f.reason
		f.mu.Unlock()
		if reason == "" && h.feed.wantsBody(*observed, f.typ) {
			reason = CheckCoverageNoBody
		}
		if reason != "" {
			types[f.typ] = reason
		}
	}
	for typ, reason := range types {
		coverage.Types = append(coverage.Types, CheckTypeCoverage{Type: typ, Reason: reason})
	}
	slices.SortFunc(coverage.Types, func(a, b CheckTypeCoverage) int { return cmp.Compare(a.Type, b.Type) })
	coverage.Engine = h.engine.Coverage(observed.ID)
	return coverage
}
