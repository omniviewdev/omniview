package signals

import (
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// Cache entries own exactly one pair. Even a single row must not retain a coalesced provider frame's
// other subjects, including abandoned demand. Response limits count only the SDK Size of the frames.
type pairResult struct {
	// Store an admitted numeric row as scalars, not four one-element columns. A status,
	// promoted sample, series or page keeps its frames.
	sample   *numericSample
	frames   []signals.Frame
	bytes    int
	points   int
	refused  bool
	explicit bool
	next     string // Provider text stays inside the hub. Only Read can seal it.
}

func (r *pairResult) add(frame signals.Frame) {
	r.frames = append(r.frames, frame)
	r.bytes += frame.Size()
	if frame.Meta.Kind == signals.KindSeries {
		r.points += frame.Rows
	}
}

func failureResult(kind signals.Kind, failure Class) *pairResult {
	row := failure.row()
	return noDataResult(kind, row.Status, row.Sentence)
}

func noDataResult(kind signals.Kind, status signals.Status, message string) *pairResult {
	result := new(pairResult)
	result.add(signals.NoData(kind, status, message))
	return result
}

type cachedPair struct {
	key        pairKey
	result     *pairResult
	received   int64 // Host receipt in the same microseconds as the requested grid.
	expires    time.Time
	reusable   bool
	promotable bool
	background bool
	charge     int
	used       uint64
	revision   uint64

	older, newer           *cachedPair
	olderRange, newerRange *cachedPair
}

// All callers look up the same pairs. Separate LRU lists let a background insert evict only
// background entries, without scanning the cache. The series index stays in receipt order:
// a hit cannot make old evidence win, extend its lifetime or change its class.
type pairCache struct {
	pairs       map[pairKey]*cachedPair
	ranges      map[pairKey]*cachedPair
	ordinary    cacheLRU
	background  cacheLRU
	firstExpiry time.Time
	sequence    uint64
}

type cacheChain struct {
	oldest, newest *cachedPair
}

type cacheLRU struct {
	cacheChain
	entries, bytes int
}

// A single enqueue holds mu throughout. Its unique pairs are visited once, so hits can be
// detached as we go and spliced onto the two LRU tails once, even on an early return.
type cacheRead struct {
	*pairCache
	// forBackground is the class of the reader whose pairs are looked up (reader.cachesAsBackground).
	forBackground                bool
	ordinaryHits, backgroundHits cacheChain
}

func (c *cacheRead) finish() {
	c.ordinary.append(c.ordinaryHits)
	c.background.append(c.backgroundHits)
}

func (c *pairCache) class(background bool) *cacheLRU {
	if background {
		return &c.background
	}
	return &c.ordinary
}

func (c *pairCache) bytes() int { return c.ordinary.bytes + c.background.bytes }

func (q *cacheLRU) unlink(e *cachedPair) {
	if e.older == nil {
		q.oldest = e.newer
	} else {
		e.older.newer = e.newer
	}
	if e.newer == nil {
		q.newest = e.older
	} else {
		e.newer.older = e.older
	}
}

func (q *cacheChain) append(tail cacheChain) {
	if tail.oldest == nil {
		return
	}
	tail.oldest.older = q.newest
	tail.newest.newer = nil
	if q.newest == nil {
		q.oldest = tail.oldest
	} else {
		q.newest.newer = tail.oldest
	}
	q.newest = tail.newest
}

// touch makes a hit the most recently used of its class. A hit of an ordinary reader takes a background entry into the
// ordinary class, where background inserts no longer evict it; no hit moves one the other way.
func (c *cacheRead) touch(e *cachedPair) {
	c.sequence++
	e.used = c.sequence
	c.class(e.background).unlink(e)
	if e.background && !c.forBackground {
		c.background.entries--
		c.background.bytes -= e.charge
		c.ordinary.entries++
		c.ordinary.bytes += e.charge
		e.background = false
	}
	hits := &c.ordinaryHits
	if e.background {
		hits = &c.backgroundHits
	}
	hits.append(cacheChain{e, e})
}

func (c *pairCache) remove(key pairKey) {
	e := c.pairs[key]
	q := c.class(e.background)
	q.unlink(e)
	q.entries--
	q.bytes -= e.charge
	delete(c.pairs, key)
	if key.window.kind != signals.KindSeries {
		return
	}
	if e.olderRange != nil {
		e.olderRange.newerRange = e.newerRange
	}
	switch {
	case e.newerRange != nil:
		e.newerRange.olderRange = e.olderRange
	case e.olderRange != nil:
		c.ranges[key.withoutWindow()] = e.olderRange
	default:
		delete(c.ranges, key.withoutWindow())
	}
}

func (c *pairCache) clear() {
	var empty pairCache
	*c = empty
}

func (c *pairCache) invalidate(key access.Key) {
	for id := range c.pairs {
		if id.owner == key || id.provider == key {
			c.remove(id)
		}
	}
}

// The exact map key includes both routes, source, epoch, full subject identity, signal, bounds,
// grid and age. A catalog revision uniquely identifies the immutable descriptor for that signal
// and source. Only an unchanged numeric ask can use the original admission; the SDK limits are
// constant and Reader limits still apply after projection. Never extend that proof to a new grid,
// a promotion, a clipped or merged result, or even a fresh catalog with the same epoch.
func (c *cacheRead) lookup(p *demand, now time.Time) (*pairResult, bool) {
	entry := c.pairs[p.key]
	if entry != nil {
		if entry.valid(p, now) {
			c.touch(entry)
			return entry.result, p.key.window.kind != signals.KindNumeric || entry.revision != p.revision
		}
		c.remove(p.key)
	}
	if p.desc.RangeToCurrent && p.key.window.current.MaxSampleAge > 0 {
		return c.promote(p, now), true
	}
	return nil, false
}

// Even a provider that failed to bump its epoch cannot substitute a value of another unit.
func (e *cachedPair) valid(p *demand, now time.Time) bool {
	if !now.Before(e.expires) {
		return false
	}
	if row := e.result.sample; row != nil {
		return row.spec.Unit == p.desc.Unit
	}
	frame := &e.result.frames[0]
	return frame.Meta.Status != signals.StatusOK || frame.Fields[valueField].Unit == p.desc.Unit
}

// Charge the key even when its text also occurs in a frame. An explicit absence has no
// subject table, and a pair with several labelled series owns a full set of columns for each.
func (key *pairKey) textBytes() int {
	s, id := &key.source, &key.subject
	return len(key.owner.Plugin) + len(key.owner.Connection) + len(key.provider.Plugin) + len(key.provider.Connection) +
		len(s.PluginID) + len(s.ConnectionID) + len(s.ProviderID) + len(s.DatasourceUID) + len(s.DatasourceKind) +
		len(id.plugin) + len(id.connection) + len(id.address) + len(id.incarnation) + len(id.partKind) + len(id.partName) +
		len(key.epoch) + len(key.signal)
}

func (c *pairCache) store(p *demand, result *pairResult, now time.Time, background bool) {
	key := p.key
	if key.window.rows.Limit != 0 || result.refused {
		return
	}
	status, count := signals.StatusOK, 1
	if result.sample == nil {
		status, count = result.frames[0].Meta.Status, len(result.frames)
	}
	// An explicit status may settle the exact read, never an overlapping one. In particular an
	// exact current absence takes precedence over a range. Do not cache a synthetic failure.
	absence := key.window.kind == signals.KindNumeric && p.desc.RangeToCurrent && status == signals.StatusMissing
	cacheStatus := result.explicit && (p.reusable() || absence)
	if status != signals.StatusOK && !cacheStatus {
		return
	}
	until := now.Add(CacheTTL)
	if key.window.current.MaxSampleAge != 0 && result.sample != nil {
		until = currentExpiry(p, result.sample, until)
		if !now.Before(until) {
			return
		}
	}
	charge := result.bytes + key.textBytes() + count*cacheFrameBytes
	if !c.makeRoom(p, now, charge, background) {
		return
	}
	e := new(cachedPair)
	e.key, e.result, e.received, e.expires = key, result, now.UnixMicro(), until
	c.sequence++
	e.background, e.charge, e.used, e.revision = background, charge, c.sequence, p.revision
	q := c.class(background)
	q.entries++
	q.bytes += charge
	c.pairs[key] = e
	q.append(cacheChain{e, e})
	c.firstExpiry = earlier(c.firstExpiry, until)
	if key.window.kind == signals.KindSeries {
		e.reusable, e.promotable = p.reusable(), p.desc.RangeToCurrent
		c.indexRange(e)
	}
}

func (c *pairCache) indexRange(e *cachedPair) {
	if c.ranges == nil {
		c.ranges = make(map[pairKey]*cachedPair)
	}
	base := e.key.withoutWindow()
	e.olderRange = c.ranges[base]
	if e.olderRange != nil {
		e.olderRange.newerRange = e
	}
	c.ranges[base] = e
}

func currentExpiry(p *demand, row *numericSample, until time.Time) time.Time {
	read := p.key.window.current
	if row.noValue {
		// A source can also report explicit absence as a numeric row without an observation.
		// A stale observation, however, must not seed another read.
		if !p.desc.RangeToCurrent || int(row.code) != signals.StatusMissing.Code() {
			return time.Time{}
		}
		if row.noTime {
			return until
		}
		if row.at < read.At-read.MaxSampleAge.Microseconds() {
			return time.Time{}
		}
	}
	if row.noTime {
		return time.Time{}
	}
	return earlier(until, time.UnixMicro(row.at).Add(read.MaxSampleAge))
}

func (c *pairCache) makeRoom(p *demand, now time.Time, size int, background bool) bool {
	if size > CacheBytes || (background && size > backgroundCacheBytes) {
		return false
	}
	if c.pairs == nil {
		c.pairs = make(map[pairKey]*cachedPair)
	} else if old := c.pairs[p.key]; old != nil {
		if background && !old.background && old.valid(p, now) {
			return false // A fresh tail read cannot take ownership of a window's still-live range.
		}
		c.remove(p.key)
	}
	if !c.full(size, background) {
		return true
	}
	if !now.Before(c.firstExpiry) {
		c.expire(now)
	}
	// If even an empty background list would not suffice, keep it and skip this insertion.
	if background && (c.ordinary.entries >= CacheEntries || c.ordinary.bytes+size > CacheBytes) {
		return false
	}
	for c.full(size, background) {
		victim := c.background.oldest
		if ordinary := c.ordinary.oldest; !background && (victim == nil || (ordinary != nil && ordinary.used < victim.used)) {
			victim = ordinary
		}
		c.remove(victim.key)
	}
	return true
}

// MaxSampleAge can expire a newer row before an older one. Sweep only under pressure and
// only when something could have expired. No timer, and at most one sweep for a whole job.
func (c *pairCache) expire(now time.Time) {
	c.firstExpiry = time.Time{}
	for key, entry := range c.pairs {
		if !now.Before(entry.expires) {
			c.remove(key)
		} else {
			c.firstExpiry = earlier(c.firstExpiry, entry.expires)
		}
	}
}

func (c *pairCache) full(size int, background bool) bool {
	return len(c.pairs) >= CacheEntries || c.bytes()+size > CacheBytes ||
		(background && (c.background.entries >= backgroundCacheEntries || c.background.bytes+size > backgroundCacheBytes))
}

// A job has one partition. Only the subject and signal vary; the full cross-job cache key
// would repeat both routes, the source, epoch and window on every insertion and lookup.
type resultKey struct {
	subject subjectKey
	signal  string
}

type jobResults map[resultKey]*pairResult

func (key *pairKey) resultKey() resultKey { return resultKey{key.subject, key.signal} }

// split handles only Admit's output. A provider-wide status has no fields identifying a particular
// pair: it can explain missing answers, but it can never replace an admitted value for another pair.
func (j *job) split(admitted Admitted, failure Class, next string) jobResults {
	base := j.pairs[0].key
	if base.window.keep != 0 {
		return splitPage(base, admitted, next, failure)
	}
	results := make(jobResults, len(j.pairs))
	var missing *pairResult
	for i := range admitted.Frames {
		frame := &admitted.Frames[i]
		if frame.Meta.Status != signals.StatusOK {
			if missing == nil {
				missing = noDataResult(base.window.kind, frame.Meta.Status, frame.Meta.Message)
				missing.frames[0].Meta.Truncated = signals.Cut(frame.Meta.Truncated.Causes...)
				missing.refused = len(admitted.Refused) != 0
				missing.explicit = true
			}
			continue
		}
		if frame.Meta.Kind == signals.KindNumeric {
			splitNumeric(results, base.owner.Connection, frame)
			continue
		}
		addFrame(results, base, frame, next != "")
	}
	// A refused series might belong to a pair that also received good series. Those good frames
	// can answer their original request, but are not proof of complete coverage.
	if base.window.kind == signals.KindSeries && len(admitted.Refused) != 0 {
		for _, result := range results {
			result.refused = true
		}
	}
	if failure != "" || len(results) == len(j.pairs) {
		return results
	}
	if missing == nil {
		missing = failureResult(base.window.kind, ClassNotFound)
	}
	for _, p := range j.pairs {
		key := p.key.resultKey()
		if results[key] == nil {
			results[key] = missing
		}
	}
	return results
}

func addFrame(results jobResults, key pairKey, frame *signals.Frame, more bool) {
	if frame.Meta.Kind == signals.KindSeries {
		key.signal = frame.Fields[valueField].Name
		key.subject = entryID(&frame.Meta.Subjects[0])
		key.subject.connection = key.owner.Connection
	}
	own := cloneFrame(frame)
	for n := range own.Meta.Subjects {
		own.Meta.Subjects[n].Subject.Route.Connection = key.owner.Connection
	}
	if more {
		own.Meta.Truncated = signals.Cut(append(own.Meta.Truncated.Causes, signals.CauseRows)...)
	}
	id := key.resultKey()
	if results[id] == nil {
		results[id] = new(pairResult)
	}
	results[id].add(own)
}

// Only the immutable header is shared across entries. It has no references to a provider's
// columns or subject table, so keeping one pair never pins another subject's data.
type numericHeader struct {
	spec   signals.NumericSpec
	causes []signals.Cause
}

type numericSample struct {
	*numericHeader
	entry           signals.SubjectEntry
	value           float64
	at              int64
	code            uint16
	noValue, noTime bool
}

func numericHeaderOf(frame *signals.Frame) *numericHeader {
	value := &frame.Fields[valueField]
	return &numericHeader{
		spec: signals.NumericSpec{
			Source: frame.Meta.Source, Stream: nil, Rows: 0, Signal: value.Name, Display: value.Display,
			Unit: value.Unit, IdentityScope: frame.Meta.IdentityScope,
		},
		causes: slices.Clone(frame.Meta.Truncated.Causes),
	}
}

func sampleAt(frame *signals.Frame, i int, header *numericHeader) *numericSample {
	entry := frame.Meta.Subjects[frame.Fields[subjectField].Refs[i]]
	entry.N = 0
	return &numericSample{
		numericHeader: header,
		entry:         entry,
		value:         frame.Fields[valueField].Numbers[i],
		at:            frame.Fields[observedAtField].Times[i],
		code:          frame.Fields[statusField].Codes[i],
		noValue:       frame.Fields[valueField].IsNull(i),
		noTime:        frame.Fields[observedAtField].IsNull(i),
	}
}

// Charge the SDK Size of a one-row frame, including each null bitmap. The column widths and
// metadata are constant across all rows, so ask the SDK for them once without copying the data.
func numericBytes(frame *signals.Frame) int {
	one := *frame
	one.Rows, one.Meta.Subjects = 1, nil
	var fields [observedAtField + 1]signals.Field
	copy(fields[:], frame.Fields)
	one.Fields = fields[:]
	fields[subjectField].Refs = fields[subjectField].Refs[:1]
	fields[valueField].Numbers = fields[valueField].Numbers[:1]
	fields[statusField].Codes = fields[statusField].Codes[:1]
	fields[observedAtField].Times = fields[observedAtField].Times[:1]
	for i := range fields {
		fields[i].Valid = nil
	}
	return one.Size()
}

func splitNumeric(results jobResults, connection string, frame *signals.Frame) {
	if frame.Rows == 0 {
		return
	}
	header, size := numericHeaderOf(frame), numericBytes(frame)
	for i := range frame.Rows {
		row := sampleAt(frame, i, header)
		row.entry.Subject = cloneSubject(row.entry.Subject)
		row.entry.Subject.Route.Connection = connection
		var table signals.Frame
		table.Meta.Subjects = []signals.SubjectEntry{row.entry}
		result := new(pairResult)
		result.sample, result.bytes = row, size+table.Size()
		if row.noValue {
			result.bytes++
		}
		if row.noTime {
			result.bytes++
		}
		results[resultKey{entryID(&row.entry), header.spec.Signal}] = result
	}
}

// Reserve references and scopes together only within a single outgoing request or frame.
// Cache rows use their own storage so an eviction can release one subject independently.
type ownedReference struct {
	ref         resourcev2.ResourceReference
	incarnation string
}

type subjectCopies struct {
	refs   []ownedReference
	scopes []resourcev2.ScopeEntry
}

func (b *subjectCopies) reserve(references, scopes int) {
	b.refs = make([]ownedReference, 0, references)
	b.scopes = make([]resourcev2.ScopeEntry, 0, scopes)
}

func (b *subjectCopies) clone(subject resourcev2.Subject) resourcev2.Subject {
	if ref := subject.Reference; ref != nil {
		b.refs = append(b.refs, ownedReference{ref: *ref, incarnation: ""})
		owned := &b.refs[len(b.refs)-1]
		if scope := ref.Address.Scope; scope != nil {
			start := len(b.scopes)
			b.scopes = append(b.scopes, scope...)
			owned.ref.Address.Scope = b.scopes[start:len(b.scopes):len(b.scopes)]
		}
		if ref.Incarnation != nil {
			owned.incarnation = *ref.Incarnation
			owned.ref.Incarnation = &owned.incarnation
		}
		subject.Reference = &owned.ref
	}
	if subject.Part != nil {
		subject.Part = new(*subject.Part)
	}
	return subject
}

func cloneSubject(subject resourcev2.Subject) resourcev2.Subject {
	var one subjectCopies
	return one.clone(subject)
}

// Provider, cache and caller own separate mutable storage. A caller can retain or mutate a delivered
// frame without changing any other caller's value, including a later hit.
func cloneFrame(frame *signals.Frame) signals.Frame {
	out := *frame
	meta := &out.Meta
	if meta.ObservedAt != nil {
		meta.ObservedAt = new(*meta.ObservedAt)
	}
	if meta.Window != nil {
		meta.Window = new(*meta.Window)
	}
	meta.Truncated.Causes = slices.Clone(meta.Truncated.Causes)
	meta.Subjects = slices.Clone(meta.Subjects)
	for i := range meta.Subjects {
		meta.Subjects[i].Subject = cloneSubject(meta.Subjects[i].Subject)
	}
	meta.Sources = slices.Clone(meta.Sources)
	for i := range meta.Sources {
		meta.Sources[i].Labels = slices.Clone(meta.Sources[i].Labels)
	}
	out.Fields = slices.Clone(frame.Fields)
	for i := range out.Fields {
		f := &out.Fields[i]
		f.Labels = slices.Clone(f.Labels)
		f.Valid = slices.Clone(f.Valid)
		f.Times = slices.Clone(f.Times)
		f.Numbers = slices.Clone(f.Numbers)
		f.Ints = slices.Clone(f.Ints)
		f.Blob = slices.Clone(f.Blob)
		f.Offsets = slices.Clone(f.Offsets)
		f.Bits = slices.Clone(f.Bits)
		f.Codes = slices.Clone(f.Codes)
		f.Refs = slices.Clone(f.Refs)
	}
	return out
}

// A request usually has a single source per signal. Remember the last matching group but keep
// the full spec as the grouping key: even a difference in identity scope needs a separate frame.
type numericGroups struct {
	last  [signals.MaxSignals]*numericGroup
	order []*numericGroup
	byKey map[signals.NumericSpec]*numericGroup
}

type numericGroup struct {
	spec signals.NumericSpec
	rows []*numericSample
}

// After a catalog refresh even an exact numeric hit must be admitted against the new descriptor.
// A promotion or a range assembled from fragments already has frames to check.
func (g *numericGroups) collect(result *pairResult, slot *pairSlot, q QueryRequest, subject, signal int) ([]signals.Frame, error) {
	frames := result.frames
	if row := result.sample; row != nil {
		if !slot.recheck {
			g.add(row, signal)
			return nil, nil
		}
		group := numericGroup{spec: row.spec, rows: []*numericSample{row}}
		frame, err := group.pack()
		if err != nil {
			return nil, err
		}
		frames = []signals.Frame{frame}
	}
	if slot.recheck {
		frames = checkReuse(q, subject, signal, slot.desc, frames)
	}
	return frames, nil
}

func (g *numericGroups) add(row *numericSample, signal int) {
	spec := row.spec
	group := g.last[signal]
	if group == nil || group.spec != spec {
		if g.byKey == nil {
			g.byKey = make(map[signals.NumericSpec]*numericGroup)
		}
		group = g.byKey[spec]
		if group == nil {
			group = &numericGroup{spec: spec, rows: nil}
			g.byKey[spec] = group
			g.order = append(g.order, group)
		}
		g.last[signal] = group
	}
	group.rows = append(group.rows, row)
}

// The SDK supplies the schema. Every row has already passed Admit and every subject identity
// occurs once per requested signal. Copy its validated address key rather than encoding the
// address again and building a second deduplication index. Only the new table owns its subjects.
func (g *numericGroups) appendTo(out *Answer) error {
	out.Frames = slices.Grow(out.Frames, len(g.order))
	for _, group := range g.order {
		frame, err := group.pack()
		if err != nil {
			return err
		}
		out.Frames = append(out.Frames, frame)
	}
	return nil
}

func (g *numericGroup) pack() (signals.Frame, error) {
	frame, err := signals.NewNumeric(g.spec).Frame()
	if err != nil {
		return frame, NewError(ClassTooLarge)
	}
	n := len(g.rows)
	frame.Rows = n
	frame.Meta.Subjects = make([]signals.SubjectEntry, n)
	ref, value := &frame.Fields[subjectField], &frame.Fields[valueField]
	status, observed := &frame.Fields[statusField], &frame.Fields[observedAtField]
	ref.Refs, value.Numbers = make([]uint32, n), make([]float64, n)
	status.Codes, observed.Times = make([]uint16, n), make([]int64, n)
	var refs, scopes int
	for _, row := range g.rows {
		if r := row.entry.Subject.Reference; r != nil {
			refs++
			scopes += len(r.Address.Scope)
		}
	}
	var copies subjectCopies
	copies.reserve(refs, scopes)
	var causes []signals.Cause
	var pos uint32
	for i, row := range g.rows {
		entry := row.entry
		entry.Subject = copies.clone(entry.Subject)
		entry.N, ref.Refs[i] = pos, pos
		pos++
		frame.Meta.Subjects[i] = entry
		value.Numbers[i], status.Codes[i], observed.Times[i] = row.value, row.code, row.at
		if row.noValue {
			markNull(value, i, n)
		}
		if row.noTime {
			markNull(observed, i, n)
		}
		causes = append(causes, row.causes...)
	}
	frame.Meta.Truncated = signals.Cut(causes...)
	return frame, nil
}

func markNull(field *signals.Field, i, n int) {
	if field.Valid == nil {
		field.Valid = make([]byte, (n+bitsPerByte-1)/bitsPerByte)
		for j := range n {
			field.Valid[j/bitsPerByte] |= 1 << (j % bitsPerByte)
		}
	}
	field.Valid[i/bitsPerByte] &^= 1 << (i % bitsPerByte)
}
