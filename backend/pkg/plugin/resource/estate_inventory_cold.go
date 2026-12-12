package resource

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"maps"
	"slices"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Cold coverage visits each supported identity tuple once for a stable catalog
// and scope layout. Bound the tour separately from the number of live jobs.
// Steady-state refresh still uses the ordinary rotating partition cursor.
type estateInventoryColdCoverage struct {
	remaining  int
	partitions map[string]estateInventoryColdCursor
}

type estateInventoryColdCursor struct {
	layout [sha256.Size]byte
	walk   estateInventoryPartitionCursor
}

func (cold estateInventoryColdCoverage) pending() bool {
	return cold.remaining > 0 && len(cold.partitions) != 0
}

func (plan *estateInventoryPlan) prepareColdCoverage(batch *estateInventoryBatch) {
	if batch.rules != nil || batch.refreshOnly {
		return
	}
	if batch.catalog.mark != plan.catalog {
		plan.cold.remaining = estateInventoryMaxScopes
		return
	}
	plan.cold = estateInventoryColdCoverage{remaining: batch.cold.remaining, partitions: maps.Clone(batch.cold.partitions)}
}

// Finish the first traversal of the type catalog before admitting more
// partitions for types already planned. Then share slots only among types that
// still have cold work, keeping the route's rotation anchor.
func (plan *estateInventoryPlan) coldContinuationOrder(batch *estateInventoryBatch, types []resourcev2.ResourceType) []int {
	if batch.catalog.mark != plan.catalog || batch.typeTurn.remaining != 0 || !plan.cold.pending() {
		return nil
	}
	order := make([]int, 0, len(plan.cold.partitions))
	for i := range types {
		index := (batch.typeTurn.next + i) % len(types)
		if _, pending := plan.cold.partitions[types[index].Type]; pending {
			order = append(order, index)
		}
	}
	return order
}

func (plan *estateInventoryPlan) finishColdCoverage() {
	if plan.cold.remaining == 0 {
		if plan.typeTurn.remaining != 0 || len(plan.cold.partitions) != 0 {
			plan.partial++
			plan.typeTurn.remaining = 0
		}
		plan.cold = estateInventoryColdCoverage{}
	} else if plan.typeTurn.remaining == 0 && len(plan.cold.partitions) == 0 {
		plan.cold = estateInventoryColdCoverage{}
	}
}

func (c *controller) selectEstateInventoryColdScopes(ctx context.Context, plan *estateInventoryPlan, builder *estateInventoryPlanBuilder, typ estateInventoryType, clauses []estateInventoryClause, limit int, cursor estateInventoryColdCursor) {
	start := len(plan.scopes)
	if len(clauses) == 1 && !clauses[0].blocked && len(clauses[0].axes) == 0 {
		plan.cold.remaining--
		c.addEstateInventoryTarget(ctx, plan, builder, typ, clauses[0].scope, start, nil)
		return
	}
	layout := builder.coldScopeLayout(clauses)
	if layout != cursor.layout {
		cursor = estateInventoryColdCursor{layout: layout}
	}
	walk := newEstateInventoryWalk(clauses, cursor.walk)
	walk.cold = true
	for i, left := range walk.left {
		walk.left[i] -= min(left, walk.cursor.next[i])
	}
	for attempt := 0; attempt < limit && plan.cold.remaining != 0 && ctx.Err() == nil; attempt++ {
		scope, clause := walk.next(clauses)
		if scope == nil {
			break
		}
		plan.cold.remaining--
		// Overlapping grants can offer the same tuple. Its first eligible
		// clause owns its cold visit, even if a later clause is planned later.
		if slices.ContainsFunc(clauses[:clause], func(prior estateInventoryClause) bool { return prior.accepts(scope, true) }) {
			continue
		}
		c.addEstateInventoryTarget(ctx, plan, builder, typ, scope, start, nil)
	}
	if slices.ContainsFunc(walk.left, func(left uint64) bool { return left != 0 }) {
		kind := typ.descriptor.Type
		cursor.walk = walk.cursor
		if plan.cold.partitions == nil {
			plan.cold.partitions = make(map[string]estateInventoryColdCursor)
		}
		plan.cold.partitions[kind] = cursor
		if plan.cursors == nil {
			plan.cursors = make(map[string]estateInventoryPartitionCursor)
		}
		plan.cursors[kind] = walk.cursor
	}
}

// A catalog identifies the fixed clauses. Also bind an offset to the sorted
// discovery values, which can change without a catalog revision. Hash each
// discovered dimension at most once per plan, not once per resource type.
func (builder *estateInventoryPlanBuilder) coldScopeLayout(clauses []estateInventoryClause) [sha256.Size]byte {
	h := sha256.New()
	var number [8]byte
	for _, clause := range clauses {
		_, _ = h.Write(binary.LittleEndian.AppendUint64(number[:0], clause.count))
		shape := uint64(len(clause.axes)) << 1
		if clause.blocked {
			shape++
		}
		_, _ = h.Write(binary.LittleEndian.AppendUint64(number[:0], shape))
		for _, axis := range clause.axes {
			dimension := clause.scope[axis.index]
			if dimension.Match == resourcev2.ScopeAny {
				digest := builder.coldValuesDigest(dimension.Dimension)
				_, _ = h.Write(digest[:])
			}
		}
	}
	var result [sha256.Size]byte
	h.Sum(result[:0])
	return result
}

func (builder *estateInventoryPlanBuilder) coldValuesDigest(dimension string) [sha256.Size]byte {
	values := builder.discovered[dimension]
	if values.digest == ([sha256.Size]byte{}) {
		h := sha256.New()
		var number [8]byte
		for _, value := range values.list {
			_, _ = h.Write(binary.LittleEndian.AppendUint64(number[:0], uint64(len(value))))
			_, _ = h.Write([]byte(value))
		}
		h.Sum(values.digest[:0])
		builder.discovered[dimension] = values
	}
	return values.digest
}
