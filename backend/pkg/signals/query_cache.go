package signals

import (
	"slices"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// Cache entries own exactly one pair. Even a single row must not retain a coalesced provider frame's
// other subjects, including abandoned demand. The charge is the SDK Size of the retained frames.
type pairResult struct {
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

	older, newer           *cachedPair
	olderRange, newerRange *cachedPair
}

// Evict in insertion order without scanning the cache for each new row. Series also have a
// newest-first chain per exact identity except the window, shared by both kinds of range reuse.
// Only the cache holds these links. A reader keeps the immutable result, not the rest of the cache.
type pairCache struct {
	pairs          map[pairKey]*cachedPair
	ranges         map[pairKey]*cachedPair
	oldest, newest *cachedPair
	firstExpiry    time.Time
	bytes          int
}

func (c *pairCache) remove(key pairKey) {
	e := c.pairs[key]
	c.bytes -= e.result.bytes
	delete(c.pairs, key)
	if e.older == nil {
		c.oldest = e.newer
	} else {
		e.older.newer = e.newer
	}
	if e.newer == nil {
		c.newest = e.older
	} else {
		e.newer.older = e.older
	}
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
	c.pairs, c.ranges = nil, nil
	c.oldest, c.newest = nil, nil
	c.firstExpiry, c.bytes = time.Time{}, 0
}

func (c *pairCache) invalidate(key access.Key) {
	for id := range c.pairs {
		if id.owner == key || id.provider == key {
			c.remove(id)
		}
	}
}

func (c *pairCache) lookup(p *demand, now time.Time) *pairResult {
	entry, found := c.pairs[p.key]
	if found {
		if entry.valid(p, now) {
			return entry.result
		}
		c.remove(p.key)
	}
	if p.desc.RangeToCurrent && p.key.window.current.MaxSampleAge > 0 {
		return c.promote(p, now)
	}
	return nil
}

// Even a provider that failed to bump its epoch cannot substitute a value of another unit.
func (e *cachedPair) valid(p *demand, now time.Time) bool {
	frame := &e.result.frames[0]
	return now.Before(e.expires) && (frame.Meta.Status != signals.StatusOK || frame.Fields[valueField].Unit == p.desc.Unit)
}

func (c *pairCache) store(p *demand, result *pairResult, now time.Time) {
	key := p.key
	frame := &result.frames[0]
	if key.window.rows.Limit != 0 || result.refused {
		return
	}
	// An explicit status may settle the exact read, never an overlapping one. In particular an
	// exact current absence takes precedence over a range. Do not cache a synthetic failure.
	absence := key.window.kind == signals.KindNumeric && p.desc.RangeToCurrent && frame.Meta.Status == signals.StatusMissing
	cacheStatus := result.explicit && (p.reusable() || absence)
	if frame.Meta.Status != signals.StatusOK && !cacheStatus {
		return
	}
	until := now.Add(CacheTTL)
	if age := key.window.current.MaxSampleAge; age != 0 && frame.Meta.Status == signals.StatusOK {
		until = currentExpiry(p, frame, until)
		if !now.Before(until) {
			return
		}
	}
	if result.bytes > CacheBytes {
		return
	}
	if c.pairs == nil {
		c.pairs = make(map[pairKey]*cachedPair)
	} else if c.pairs[key] != nil {
		c.remove(key)
	}
	if len(c.pairs) >= CacheEntries || c.bytes+result.bytes > CacheBytes {
		c.makeRoom(now, result.bytes)
	}
	e := new(cachedPair)
	e.key, e.result, e.received, e.expires = key, result, now.UnixMicro(), until
	e.older = c.newest
	if c.newest == nil {
		c.oldest = e
	} else {
		c.newest.newer = e
	}
	c.newest, c.pairs[key] = e, e
	c.bytes += result.bytes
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

func currentExpiry(p *demand, frame *signals.Frame, until time.Time) time.Time {
	observed := &frame.Fields[observedAtField]
	if frame.Fields[valueField].IsNull(0) {
		// A source can also report explicit absence as a numeric row without an observation.
		// A stale observation, however, must not seed another read.
		read := p.key.window.current
		if !p.desc.RangeToCurrent || int(frame.Fields[statusField].Codes[0]) != signals.StatusMissing.Code() {
			return time.Time{}
		}
		if observed.IsNull(0) {
			return until
		}
		if observed.Times[0] < read.At-read.MaxSampleAge.Microseconds() {
			return time.Time{}
		}
	}
	if observed.IsNull(0) {
		return time.Time{}
	}
	return earlier(until, time.UnixMicro(observed.Times[0]).Add(p.key.window.current.MaxSampleAge))
}

// MaxSampleAge can expire a newer row before an older one. Sweep only under pressure and
// only when something could have expired. No timer, and at most one sweep for a whole job.
func (c *pairCache) makeRoom(now time.Time, size int) {
	if !now.Before(c.firstExpiry) {
		c.firstExpiry = time.Time{}
		for key, entry := range c.pairs {
			if !now.Before(entry.expires) {
				c.remove(key)
			} else {
				c.firstExpiry = earlier(c.firstExpiry, entry.expires)
			}
		}
	}
	for len(c.pairs) >= CacheEntries || c.bytes+size > CacheBytes {
		c.remove(c.oldest.key)
	}
}

// split handles only Admit's output. A provider-wide status has no fields identifying a particular
// pair: it can explain missing answers, but it can never replace an admitted value for another pair.
func (j *job) split(admitted Admitted, failure Class, next string) map[pairKey]*pairResult {
	base := j.pairs[0].key
	if base.window.keep != 0 {
		return splitPage(base, admitted, next, failure)
	}
	results := make(map[pairKey]*pairResult, len(j.pairs))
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
			splitNumeric(results, base, frame)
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
		if results[p.key] == nil {
			results[p.key] = missing
		}
	}
	return results
}

func addFrame(results map[pairKey]*pairResult, key pairKey, frame *signals.Frame, more bool) {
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
	if results[key] == nil {
		results[key] = new(pairResult)
	}
	results[key].add(own)
}

func splitNumeric(results map[pairKey]*pairResult, key pairKey, frame *signals.Frame) {
	key.signal = frame.Fields[valueField].Name
	for row, n := range frame.Fields[subjectField].Refs {
		entry := frame.Meta.Subjects[n]
		entry.N = 0
		entry.Subject = cloneSubject(entry.Subject)
		entry.Subject.Route.Connection = key.owner.Connection
		key.subject = entryID(&entry)
		one := *frame
		one.Rows = 1
		one.Meta.Subjects = []signals.SubjectEntry{entry}
		one.Meta.Truncated.Causes = slices.Clone(frame.Meta.Truncated.Causes)
		one.Fields = slices.Clone(frame.Fields)
		one.Fields[subjectField].Refs = []uint32{0}
		one.Fields[valueField].Numbers = []float64{frame.Fields[valueField].Numbers[row]}
		one.Fields[statusField].Codes = []uint16{frame.Fields[statusField].Codes[row]}
		one.Fields[observedAtField].Times = []int64{frame.Fields[observedAtField].Times[row]}
		for i := range one.Fields {
			one.Fields[i].Valid = nil
			if frame.Fields[i].IsNull(row) {
				one.Fields[i].Valid = []byte{0}
			}
		}
		result := new(pairResult)
		result.add(one)
		results[key] = result
	}
}

func cloneSubject(subject resourcev2.Subject) resourcev2.Subject {
	if ref := subject.Reference; ref != nil {
		copyRef := *ref
		copyRef.Address.Scope = slices.Clone(ref.Address.Scope)
		if ref.Incarnation != nil {
			copyRef.Incarnation = new(*ref.Incarnation)
		}
		subject.Reference = &copyRef
	}
	if subject.Part != nil {
		subject.Part = new(*subject.Part)
	}
	return subject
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

// Pack current samples in request order. Different units, identity scopes or provenance do not share
// a frame. Truncation causes from cache hits and fresh rows are deduplicated by the SDK.
type numericGroups struct {
	order []signals.NumericSpec
	rows  map[signals.NumericSpec][]*signals.Frame
}

func (g *numericGroups) add(frame *signals.Frame) {
	value := &frame.Fields[valueField]
	spec := signals.NumericSpec{
		Source: frame.Meta.Source, Stream: nil, Rows: 0, Signal: value.Name, Display: value.Display,
		Unit: value.Unit, IdentityScope: frame.Meta.IdentityScope,
	}
	if g.rows == nil {
		g.rows = make(map[signals.NumericSpec][]*signals.Frame)
	}
	if len(g.rows[spec]) == 0 {
		g.order = append(g.order, spec)
	}
	g.rows[spec] = append(g.rows[spec], frame)
}

func (g *numericGroups) appendTo(out *Answer) error {
	for _, spec := range g.order {
		rows := g.rows[spec]
		spec.Rows = len(rows)
		builder := signals.NewNumeric(spec)
		var causes []signals.Cause
		for _, row := range rows {
			entry := &row.Meta.Subjects[0]
			n, err := builder.AddSubject(entry.PluginID, cloneSubject(entry.Subject))
			if err != nil {
				return NewError(ClassTooLarge)
			}
			at := row.Fields[observedAtField].Times[0]
			if row.Fields[valueField].IsNull(0) {
				builder.NoValue(n, signals.StatusFromCode(int(row.Fields[statusField].Codes[0])), at)
			} else {
				builder.Value(n, row.Fields[valueField].Numbers[0], at)
			}
			causes = append(causes, row.Meta.Truncated.Causes...)
		}
		frame, err := builder.Frame()
		if err != nil || frame.Rows != len(rows) {
			return NewError(ClassTooLarge)
		}
		frame.Meta.Truncated = signals.Cut(causes...)
		out.Frames = append(out.Frames, frame)
	}
	return nil
}
