package query

import (
	"cmp"
	"context"
	"sort"
	"strings"

	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/common/types/traits"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog/celtypes"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// This caps retained projection payload per candidate. The host separately
// bounds full JSON encoding, including escaping, identity, and provenance.
const maxProjectionPayloadBytes = 65536

const heapArity = 2

// ProjectedValue distinguishes an absent path from a reachable null.
type ProjectedValue struct {
	State string            `json:"state"`
	Value *resourcev2.Value `json:"value,omitempty"`
}

// FiniteRow carries only selected values and the identity and provenance the
// host needs for delivery. SourceRevision is opaque, never an order key.
type FiniteRow struct {
	AddressKey     string
	Reference      resourcev2.ResourceReference
	SourceRevision *string
	Values         map[string]ProjectedValue
}

// FiniteWindow consumes one complete admitted scan sequentially. It counts
// every match and retains at most pageSize candidates in a max-heap.
type FiniteWindow struct {
	plan    *FinitePlan
	top     []windowEntry
	kinds   [maxFiniteOrderTerms]orderKind
	visited int
	count   uint64
	cost    uint64
	failure error
}

type orderKind uint8

const (
	orderNumber orderKind = iota + 1
	orderString
	orderTimestamp
)

type orderValue interface {
	ref.Val
	traits.Comparer
}

type orderKey struct {
	value orderValue
	rank  int8
}

type windowEntry struct {
	row          FiniteRow
	keys         [maxFiniteOrderTerms]orderKey
	payloadBytes int
}

// NewWindow starts a fresh count and bounded top-k window for this plan.
func (p *FinitePlan) NewWindow() *FiniteWindow {
	window := new(FiniteWindow)
	window.plan = p
	return window
}

// Add takes one owned record from the frozen scan, after full schema and
// document coverage admission, regardless of whether the record will match.
// addressKey is the canonical address key supplied by the same snapshot.
func (w *FiniteWindow) Add(ctx context.Context, addressKey string, record resourcev2.Record) error {
	if w.failure == nil {
		w.failure = w.add(ctx, addressKey, record)
		if w.failure != nil {
			w.top = nil
		}
	}
	return w.failure
}

func (w *FiniteWindow) add(ctx context.Context, addressKey string, record resourcev2.Record) error {
	if err := ctx.Err(); err != nil {
		return contextError(err)
	}
	if w.visited == maxFiniteRows {
		return limit("finite query exceeds row scan limit")
	}
	w.visited++
	match, matchErr := w.match(ctx, record.Body)
	if matchErr != nil {
		return matchErr
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return contextError(ctxErr)
	}
	if !match {
		return nil
	}
	var entry windowEntry
	entry.row = FiniteRow{AddressKey: addressKey, Reference: record.Reference, SourceRevision: record.SourceRevision, Values: nil}
	if err := w.readOrderKeys(&entry, record.Body); err != nil {
		return err
	}
	w.count++
	if len(w.top) == w.plan.pageSize && w.compare(&entry, &w.top[0]) >= 0 {
		return nil
	}
	if min(len(w.top)+1, w.plan.pageSize)*len(w.plan.projection) > maxProjectedValues {
		return limit("finite result exceeds projection value limit")
	}
	w.project(&entry, record.Body)
	w.retain(entry)
	return nil
}

func (w *FiniteWindow) readOrderKeys(entry *windowEntry, body resourcev2.Value) error {
	for i, term := range w.plan.order {
		v, present := term.path.lookup(body)
		switch {
		case !present:
			entry.keys[i].rank = term.missingRank
			continue
		case v.Kind == kindNull:
			entry.keys[i].rank = term.nullRank
			continue
		}
		kind := orderNumber
		switch v.Kind {
		case kindString:
			kind = orderString
		case kindTimestamp:
			kind = orderTimestamp
		}
		if w.kinds[i] != 0 && w.kinds[i] != kind {
			return unsupported("finite order cannot mix timestamps and strings")
		}
		w.kinds[i] = kind
		native, err := celtypes.ToCEL(v)
		if err != nil {
			return err
		}
		key, ok := native.(orderValue)
		if !ok {
			return invalid("order value is not comparable")
		}
		entry.keys[i].value = key
	}
	return nil
}

func (w *FiniteWindow) project(entry *windowEntry, body resourcev2.Value) {
	values := make(map[string]ProjectedValue, len(w.plan.projection))
	for _, selection := range w.plan.projection {
		v, present := selection.path.lookup(body)
		entry.payloadBytes += len(selection.id) + len(v.String) + len(v.Int) + len(v.Uint) + len(v.Timestamp)
		if entry.payloadBytes > maxProjectionPayloadBytes {
			// Keep the order key, not an oversized projection. Fail only if
			// this candidate survives the scan and belongs in the page.
			return
		}
		switch {
		case !present:
			values[selection.id] = ProjectedValue{State: stateAbsent, Value: nil}
		case v.Kind == kindNull:
			values[selection.id] = ProjectedValue{State: kindNull, Value: nil}
		default:
			values[selection.id] = ProjectedValue{State: valueToken, Value: &v}
		}
	}
	entry.row.Values = values
}

func (w *FiniteWindow) compare(a, b *windowEntry) int {
	for i, term := range w.plan.order {
		ka, kb := a.keys[i], b.keys[i]
		if ka.rank != kb.rank {
			return cmp.Compare(ka.rank, kb.rank)
		}
		if ka.rank == 0 {
			// Admitted keys share an order domain. CEL's pinned comparer handles
			// mixed exact integers and binary64 without a lossy cast.
			order, ok := ka.value.Compare(kb.value).(types.Int)
			if !ok {
				panic("incompatible admitted order values")
			}
			c := int(order)
			if c != 0 {
				if term.desc {
					return -c
				}
				return c
			}
		}
	}
	// The single target is constant. Address then incarnation is the rest
	// of the canonical tie-break; absence precedes any admitted incarnation.
	if c := strings.Compare(a.row.AddressKey, b.row.AddressKey); c != 0 {
		return c
	}
	var ai, bi string
	if a.row.Reference.Incarnation != nil {
		ai = *a.row.Reference.Incarnation
	}
	if b.row.Reference.Incarnation != nil {
		bi = *b.row.Reference.Incarnation
	}
	return strings.Compare(ai, bi)
}

func (w *FiniteWindow) retain(entry windowEntry) {
	if len(w.top) < w.plan.pageSize {
		i := len(w.top)
		w.top = append(w.top, entry)
		for i > 0 {
			parent := (i - 1) / heapArity
			if w.compare(&w.top[parent], &entry) >= 0 {
				break
			}
			w.top[i] = w.top[parent]
			i = parent
		}
		w.top[i] = entry
		return
	}
	i := 0
	for child := 1; child < len(w.top); child = heapArity*i + 1 {
		if right := child + 1; right < len(w.top) && w.compare(&w.top[child], &w.top[right]) < 0 {
			child = right
		}
		if w.compare(&entry, &w.top[child]) >= 0 {
			break
		}
		w.top[i] = w.top[child]
		i = child
	}
	w.top[i] = entry
}

// Result consumes the finished window, applying the payload budget only to
// final winners. No body or compound projected value survives a row visit.
func (w *FiniteWindow) Result(ctx context.Context) ([]FiniteRow, uint64, error) {
	defer func() { w.top = nil }()
	if w.failure != nil {
		return nil, 0, w.failure
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, contextError(err)
	}
	var payloadBytes int
	for i := range w.top {
		payloadBytes += w.top[i].payloadBytes
		if payloadBytes > maxProjectionPayloadBytes {
			return nil, 0, limit("finite result exceeds projection payload limit")
		}
	}
	sort.Slice(w.top, func(i, j int) bool { return w.compare(&w.top[i], &w.top[j]) < 0 })
	rows := make([]FiniteRow, len(w.top))
	for i := range w.top {
		rows[i] = w.top[i].row
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, contextError(err)
	}
	return rows, w.count, nil
}
