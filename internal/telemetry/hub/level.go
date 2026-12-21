package hub

import (
	"github.com/omniviewdev/omniview/internal/telemetry/hub/janitor"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/sampling"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// LevelSource says where an effective level came from (plan 01 §2.1).
type LevelSource int

// Level sources.
const (
	// SourceSettings is the user's setting (or the default level).
	SourceSettings LevelSource = iota
	// SourcePolicy is the machine policy file.
	SourcePolicy
	// SourceEnv is OMNIVIEW_TELEMETRY or DO_NOT_TRACK.
	SourceEnv
	// SourceRemote is a gateway directive.
	SourceRemote
)

func (s LevelSource) String() string {
	switch s {
	case SourceSettings:
		return "settings"
	case SourcePolicy:
		return "policy"
	case SourceEnv:
		return "env"
	case SourceRemote:
		return "remote"
	}
	return "unknown"
}

// Reasons store writes are stopped, held in Hub.storeBlock.
const (
	blockNone int32 = iota
	blockLevelOff
	blockLowDisk
)

// levelState is the level and its subscribers. The hub's mu guards it.
type levelState struct {
	level  privacy.Level
	source LevelSource

	subs    map[int]func(privacy.Level)
	nextSub int
	// notifying is true while one goroutine delivers callbacks; pending asks it to deliver
	// again because the level changed meanwhile.
	notifying bool
	pending   bool
	delivered privacy.Level
}

func newLevelState(l privacy.Level, source LevelSource) levelState {
	return levelState{
		level:     l,
		source:    source,
		subs:      map[int]func(privacy.Level){},
		nextSub:   0,
		notifying: false,
		pending:   false,
		delivered: l,
	}
}

// Level returns the effective level.
func (h *Hub) Level() privacy.Level {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.level.level
}

// SetLevel changes the effective level and reconfigures the hub in place: the tracer turns
// noop at off, store writes stop at off, and the selector's upload mode follows the level. An
// unknown level is treated as off. Callbacks registered with OnLevel run after the change,
// outside the hub's locks; see OnLevel for their ordering.
func (h *Hub) SetLevel(l privacy.Level, source LevelSource) {
	if !l.Valid() {
		l = privacy.LevelOff
	}
	h.mu.Lock()
	changed := h.level.level != l
	h.level.level, h.level.source = l, source
	h.applyLocked()
	h.mu.Unlock()
	if changed {
		h.notify()
	}
}

// OnLevel registers fn to receive each new effective level. It is not called for the current
// level. Callbacks never run concurrently with each other, run in no particular order
// within one change, and the last call always carries the current level. They may call SetLevel: the new
// level is then delivered after the running round. A SetLevel that races with another may
// return before its callbacks have run, because the goroutine already delivering runs them.
// The returned func unregisters fn.
func (h *Hub) OnLevel(fn func(privacy.Level)) func() {
	h.mu.Lock()
	defer h.mu.Unlock()
	id := h.level.nextSub
	h.level.nextSub++
	h.level.subs[id] = fn
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.level.subs, id)
	}
}

// notify delivers level changes to the subscribers until no change is pending. Only one
// goroutine delivers at a time; others mark a change pending and return.
func (h *Hub) notify() {
	h.mu.Lock()
	if h.level.notifying {
		h.level.pending = true
		h.mu.Unlock()
		return
	}
	h.level.notifying = true
	for {
		h.level.pending = false
		lvl := h.level.level
		var fns []func(privacy.Level)
		if lvl != h.level.delivered {
			h.level.delivered = lvl
			fns = make([]func(privacy.Level), 0, len(h.level.subs))
			for _, fn := range h.level.subs {
				fns = append(fns, fn)
			}
		}
		h.mu.Unlock()
		for _, fn := range fns {
			fn(lvl)
		}
		h.mu.Lock()
		if !h.level.pending {
			h.level.notifying = false
			h.mu.Unlock()
			return
		}
	}
}

// applyLocked pushes the level and disk mode into the tracer gate, the store gate and the
// selector. Callers hold h.mu.
func (h *Hub) applyLocked() {
	lvl := h.level.level
	h.tracing.Store(lvl != privacy.LevelOff && !h.closed)
	h.links.enable(lvl == privacy.LevelLocal && !h.closed && !h.disk.StopStoreWrites)
	switch {
	case lvl == privacy.LevelOff:
		h.storeBlock.Store(blockLevelOff)
	case h.disk.StopStoreWrites:
		h.storeBlock.Store(blockLowDisk)
	default:
		h.storeBlock.Store(blockNone)
	}
	m := uploadMode(lvl)
	if old := sampling.UploadMode(h.uploadMode.Swap(int32(m))); m < old {
		h.uploadEpoch.Add(1)
	}
	h.sel.SetMode(m)
}

// setDiskMode records the janitor's disk mode and stops or resumes store writes.
func (h *Hub) setDiskMode(m janitor.Mode) {
	h.mu.Lock()
	h.disk = m
	h.applyLocked()
	h.mu.Unlock()
}

// storeBlocked returns the drop reason while store writes are stopped, or "".
func (h *Hub) storeBlocked() string {
	switch h.storeBlock.Load() {
	case blockLevelOff:
		return DropLevelOff
	case blockLowDisk:
		return DropLowDisk
	default:
		return ""
	}
}

// uploadMode maps a consent level to what the selector may upload (contract §2).
func uploadMode(l privacy.Level) sampling.UploadMode {
	switch l {
	case privacy.LevelError:
		return sampling.UploadErrors
	case privacy.LevelAll:
		return sampling.UploadAll
	case privacy.LevelOff, privacy.LevelLocal, privacy.LevelCrash:
		return sampling.UploadNone
	default:
		return sampling.UploadNone
	}
}
