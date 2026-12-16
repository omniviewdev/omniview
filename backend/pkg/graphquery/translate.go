package graphquery

import (
	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The translation from the history's terms to the caller's. It names every environment handle the history returns in the caller's terms, or fails the call:
// no handle reaches a window.

func (c *call) populationOf(population graphhistory.Population) (Population, error) {
	connection, err := c.connectionOf(graphhistory.Ref{Environment: population.Environment, Type: population.Type, Scope: population.Scope, Name: ""})
	if err != nil {
		return Population{Connection: "", Type: "", Scope: ""}, err
	}
	return Population{Connection: connection, Type: population.Type, Scope: population.Scope}, nil
}

func (c *call) coverageOf(in graphhistory.Coverage) (Coverage, error) {
	unobserved := make([]Population, len(in.Unobserved))
	for i, population := range in.Unobserved {
		located, err := c.populationOf(population)
		if err != nil {
			return Coverage{}, err
		}
		unobserved[i] = located
	}
	return Coverage{
		Partial: in.Partial, Unobserved: unobserved, UnobservedTotal: in.UnobservedTotal,
		HistoryStart: Instant(in.HistoryStart), BeforeHistoryStart: in.BeforeHistoryStart, Skipped: c.skipped(),
		Unread: nil, Indexing: nil, IndexingTotal: 0, KeysLeft: nil, Dangling: nil, Left: nil,
	}, nil
}

// skipped lists the connections the call reached for and did not read, each with why, in the order the call named them. A connection that reads is not one of them, and neither is one
// that a read that follows links added to reach the far ends of its links: the call did not ask for it, and the coverage of the links says what is known of it.
func (c *call) skipped() []Skipped {
	connections := c.reach.Connections()
	skipped := []Skipped{}
	// Boundary refusals were removed before observation. Account for them
	// like unavailable sources, but never name an unrequested connection.
	if c.principal.Kind() == invocation.KindAgent && len(c.extra) > 0 && (c.operation == OperationWatch || c.operation == OperationChanges) {
		for _, target := range c.extra {
			if len(connections) != 0 && connections[0].Plugin == target.Provider && connections[0].Connection == target.Connection {
				read := connections[0].Reason == access.Reads
				connections = connections[1:]
				if read {
					continue
				}
			}
			skipped = append(skipped, Skipped{Plugin: target.Provider, Connection: target.Connection, Reason: SkipNotPermitted})
		}
		return skipped
	}
	for i := range connections {
		connection := &connections[i]
		if c.anchor != nil && connection.Plugin != c.principal.Plugin() {
			continue
		}
		reason := connection.Reason
		if reason == access.NotConnected && c.principal.Kind() == invocation.KindAgent {
			reason = access.NotPermitted
		}
		if reason == access.NotPermitted && len(c.extra) == 0 && c.target.Route.Connection == "" {
			continue // An expansion must not name a connection that the caller cannot read.
		}
		if reason != access.Reads && !c.link.linkedOnly(connection.Key) {
			skipped = append(skipped, Skipped{Plugin: connection.Plugin, Connection: connection.Connection, Reason: SkipReason(reason)})
		}
	}
	return skipped
}

func truncationOf(in graphhistory.Truncation) Truncation {
	causes := make([]Cause, len(in.Causes))
	for i, cause := range in.Causes {
		causes[i] = Cause(cause)
	}
	return Truncation{Truncated: in.Truncated, Causes: causes}
}

// pageOf translates what every answer that pages says: the cursor, how far to trust it, which bound cut it and what it is complete up to. The cursor the history gave is
// sealed for the caller and the request it continues, and is never shown as it came.
func (c *call) pageOf(next string, coverage graphhistory.Coverage, truncation graphhistory.Truncation, settled graphhistory.Instant) (Page, error) {
	sealed, err := c.sealed(next)
	if err != nil {
		var none Page
		return none, err
	}
	return c.pageOfSealed(sealed, coverage, truncation, settled)
}

// pageOfSealed is pageOf for a cursor that is already the one a window is given.
func (c *call) pageOfSealed(sealed string, coverage graphhistory.Coverage, truncation graphhistory.Truncation, settled graphhistory.Instant) (Page, error) {
	covered, err := c.coverageOf(coverage)
	if err != nil {
		var none Page
		return none, err
	}
	if c.anchored != nil {
		settled = "" // The anchor's population includes foreign members outside this page's reach.
	}
	return Page{Next: sealed, Coverage: covered, Truncation: truncationOf(truncation), Settled: settledOf(settled)}, nil
}

// edgeSense is the one place that reads the sense of what the history returns as an edge: a window reads the relationship in the sense it has, and never has to
// guess which end an "owns" reads from. A sense the history does not define is its fault.
func edgeSense(sense graphhistory.Sense) (Sense, bool) {
	switch sense {
	case graphhistory.SenseForward:
		return SenseForward, true
	case graphhistory.SenseInverse:
		return SenseInverse, true
	case graphhistory.SenseSymmetric:
		return SenseSymmetric, true
	}
	return "", false
}

// edgeEnds returns the ends of a link in the order its relationship reads: an edge is stored on its holder, and one of the inverse sense reads from its target to
// its holder, so its ends are swapped. One of the symmetric sense reads both ways and keeps the ends it was stored with.
func edgeEnds[T any](sense Sense, held, target T) (T, T) {
	if sense == SenseInverse {
		return target, held
	}
	return held, target
}

// storedLink checks the sense of a link and that no key made it, which no read of the hub asks for: what the history returns as such is its fault.
func storedLink(link *graphhistory.Link) (Sense, error) {
	sense, valid := edgeSense(link.Sense)
	if !valid || link.Via != nil {
		return "", resourcev2.NewError("INTERNAL", "Graph history returned an edge that is not one a resource declared.")
	}
	return sense, nil
}

// keyedLink checks the sense of a link that keys made, for a read that follows them: what the history returns as one that no rule made is its fault.
func keyedLink(link *graphhistory.Link) (Sense, error) {
	sense, valid := edgeSense(link.Sense)
	if !valid || link.Via == nil {
		return "", resourcev2.NewError("INTERNAL", "Graph history returned an edge that keys did not make.")
	}
	return sense, nil
}

func versionsOf(in []graphhistory.Version) []Version {
	versions := make([]Version, len(in))
	for i := range in {
		version := &in[i]
		withheld := version.WithheldLabels
		if withheld == nil {
			withheld = []string{}
		}
		versions[i] = Version{
			From: Instant(version.From), FromGap: Instant(version.FromGap), To: Instant(version.To), ToGap: Instant(version.ToGap),
			Incarnation: version.Incarnation, Labels: version.Labels, WithheldLabels: withheld, Attributes: version.Attributes,
			EndReason: EndReason(version.EndReason), SourceRevision: version.SourceRevision,
			EventTime: Instant(version.EventTime), EndEventTime: Instant(version.EndEventTime),
		}
	}
	return versions
}
