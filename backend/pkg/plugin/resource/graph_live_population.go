package resource

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The limits of the live graph. A walk reads at most maxGraphPopulations populations and holds at most maxGraphMetadataBytes of metadata and maxGraphProjectionRetainedBytes of
// retained members; every walk together holds at most maxGraphAggregateRetainedBytes of retained members, maxGraphAggregateMetadataBytes of metadata, maxGraphAggregateScratchBytes
// of scratch and maxGraphAggregateResultBytes of results. A walk reaches at most maxGraphResultItems resources, and answers within maxGraphResultBytes.
const (
	maxGraphPopulations             = 64
	maxGraphResultItems             = graphquery.MaxRelated
	maxGraphResultBytes             = graphquery.MaxLiveResultBytes
	maxGraphMetadataBytes           = 128 << 20
	maxGraphProjectionRetainedBytes = 128 << 20
	maxGraphAggregateRetainedBytes  = 256 << 20
	maxGraphAggregateScratchBytes   = 128 << 20
	maxGraphAggregateMetadataBytes  = 128 << 20
	maxGraphAggregateResultBytes    = 32 << 20
)

type graphPopulation struct {
	interest    *sourceInterest
	watermark   sourceReadWatermark
	target      resourcev2.ReadTarget
	binding     sourceBinding
	mode        string
	enumeration string
	changed     <-chan struct{}
	ledger      *sourceMemberLedger
	aggregate   *sourceMemberLedger
	retained    int
}

func (p *graphPopulation) release() {
	if p.ledger != nil {
		p.ledger.release(p.retained)
	}
	if p.aggregate != nil {
		p.aggregate.release(p.retained)
	}
	p.retained = 0
}

// Wait for cold siblings before taking the first watermark. Otherwise an update
// to a ready population while another is listing invalidates the entire walk.
// This is only a readiness barrier: graphPopulationUntil still checks access,
// failures, coverage and the snapshot of every interest before reading a row.
func (w *liveWalk) awaitListings(ctx context.Context) error {
	for _, key := range w.order {
		interest := w.interests[key]
		if interest == nil {
			continue
		}
		s := interest.session
		for !s.warm.Load() {
			s.mu.Lock()
			pending := interest.read.end == nil && (s.status.State == sourceStateOpening || s.status.State == sourceStateSnapshotting)
			changed := interest.read.notify
			s.mu.Unlock()
			if !pending {
				break
			}
			select {
			case <-ctx.Done():
				return graphquery.ReadPopulationWait.Wrap(ctx.Err())
			case <-changed:
			}
		}
	}
	return nil
}

func (sc *sourceCoordinator) graphPopulation(ctx context.Context, interest *sourceInterest, visit func(sourceMember) error) (graphPopulation, error) {
	return graphPopulationUntil(ctx, ctx, interest, visit)
}

// graphPopulationUntil waits only until wait ends. If an earlier listing stalled, a sibling that has already committed is still readable within ctx.
func graphPopulationUntil(ctx, wait context.Context, interest *sourceInterest, visit func(sourceMember) error) (graphPopulation, error) {
	var population graphPopulation
	population.interest, population.changed = interest, interest.changes()
	for {
		pending := false
		err := interest.view(ctx, func(snapshot *sourceReadSnapshot) error {
			population.watermark = snapshot.revision()
			pending = snapshot.state == sourceStateOpening || snapshot.state == sourceStateSnapshotting
			if pending {
				return nil
			}
			return population.consume(ctx, snapshot, visit)
		})
		if err != nil || !pending {
			return population, err
		}
		select {
		case <-wait.Done():
			return population, graphquery.ReadPopulationWait.Wrap(wait.Err())
		case _, ok := <-population.changed:
			if !ok {
				return population, interest.readEnd()
			}
		}
	}
}

func (p *graphPopulation) consume(ctx context.Context, snapshot *sourceReadSnapshot, visit func(sourceMember) error) error {
	if err := snapshot.err(); err != nil {
		return graphquery.ReadPopulationIncomplete.Wrap(err)
	}
	if snapshot.freshness().synchronized {
		p.enumeration = snapshot.coverage().state
	}
	if p.enumeration != readCoverageComplete {
		return graphquery.ReadPopulationIncomplete.Wrap(resourcev2.NewError(sourceReadUnavailableCode, "Graph population has no complete committed boundary."))
	}
	s := p.interest.session
	s.mu.Lock()
	if err := snapshot.checkLocked(); err != nil {
		s.mu.Unlock()
		return err
	}
	p.target = p.interest.target
	p.binding, _ = s.ctx.Value(sourceBindingKey{}).(sourceBinding)
	p.mode = snapshot.freshness().mode
	s.mu.Unlock()
	return snapshot.rangeMembers(ctx, func(row sourceReadMember) error {
		if row.stale {
			return nil
		}
		return visit(row.member)
	})
}

// graphPopulationMoved holds a population that a walk read to the session it was read from, which must still be open and one the caller may read. It says whether the members
// changed since, one of them or all in a new listing.
func (sc *sourceCoordinator) graphPopulationMoved(p graphPopulation) (bool, error) {
	s := p.interest.session
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := p.interest.readAccessLocked(); err != nil {
		return false, err
	}
	now := s.readWatermarkLocked()
	if p.watermark.epoch != now.epoch {
		return true, populationChanged()
	}
	return p.watermark != now, nil
}

// graphPopulationCurrent refuses a population whose members changed since it was read.
func (sc *sourceCoordinator) graphPopulationCurrent(p graphPopulation) error {
	moved, err := sc.graphPopulationMoved(p)
	if err == nil && moved {
		return populationChanged()
	}
	return err
}

func populationChanged() error {
	return graphquery.ReadPopulationChanged.Wrap(resourcev2.NewError("UNAVAILABLE", "Graph extraction watermark is no longer current."))
}
