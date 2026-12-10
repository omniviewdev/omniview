package resource

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"
)

const (
	maxResourceEditorStatusRows   = 16
	maxResourceEditorTerminalRows = 8
	maxResourceEditorLogs         = 32
	maxResourceEditorTombstones   = 32
	resourceEditorStatusTTL       = 2 * time.Minute
)

// ResourceEditorStatus is a bounded native fact about one editor document. A
// Wails event only wakes the reader and is never evidence of this fact.
type ResourceEditorStatus struct {
	Sequence uint32 `json:"sequence"`
	Command  string `json:"command"`
	Receipt  string `json:"sourceReceipt"`
	Attempt  uint32 `json:"attempt,omitempty"`
	Dirty    *bool  `json:"dirty,omitempty"`
}

type resourceEditorLog struct {
	mu        sync.Mutex
	rows      [maxResourceEditorStatusRows]ResourceEditorStatus
	durable   [maxResourceEditorTerminalRows]ResourceEditorStatus
	draft     ResourceEditorStatus // latest sealed dirty fact, unaffected by relayout
	source    ResourceEditorStatus // latest native source transition
	lastWrite ResourceEditorStatus
	impact    ResourceEditorStatus // latest terminal that could have mutated the resource
	positions struct{ row, durable uint32 }
	next, gap uint32
	retired   time.Time // guarded by the editor registry
}

type resourceEditorTombstone struct {
	id        string
	lastWrite ResourceEditorStatus
	impact    ResourceEditorStatus
}

func (w *resourceEditorWindow) tombstone(id string) *resourceEditorTombstone {
	for i := range w.expired {
		if w.expired[i].id == id {
			return &w.expired[i]
		}
	}
	return nil
}

func (r *resourceEditors) expireLogLocked(key resourceEditorKey, log *resourceEditorLog) {
	delete(r.logs, key)
	if w := r.windows[key.owner]; w != nil {
		log.mu.Lock()
		lastWrite, impact := log.lastWrite, log.impact
		log.mu.Unlock()
		if lastWrite.Sequence != 0 {
			next := &w.expired[w.expireNext]
			w.expireGap = w.expireGap || next.id != ""
			*next = resourceEditorTombstone{id: key.id, lastWrite: lastWrite, impact: impact}
			w.expireNext = (w.expireNext + 1) % len(w.expired)
		}
	}
}

func (l *resourceEditorLog) record(status ResourceEditorStatus) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.next++
	status.Sequence = l.next
	switch status.Command {
	case "writePending", "writeRejected":
		l.lastWrite = status
	case "applied", "outcomeUnknown":
		l.lastWrite, l.impact = status, status
	}
	switch status.Command {
	case "writePending", "writeRejected", "applied", "outcomeUnknown", "readDenied", "withdrawn":
		i := l.positions.durable % maxResourceEditorTerminalRows
		l.gap = l.durable[i].Sequence
		l.durable[i] = status
		l.positions.durable++
	case "draft":
		l.draft = status
	case "stale", "refreshNeeded":
		l.source = status
	default:
		i := l.positions.row % maxResourceEditorStatusRows
		l.rows[i] = status
		l.positions.row++
	}
}

func (l *resourceEditorLog) since(after uint32) []ResourceEditorStatus {
	l.mu.Lock()
	defer l.mu.Unlock()
	if after >= l.next {
		return []ResourceEditorStatus{}
	}
	out := make([]ResourceEditorStatus, 0, min(l.next-after, 3+maxResourceEditorStatusRows+maxResourceEditorTerminalRows))
	if l.gap > after {
		out = append(out, ResourceEditorStatus{Sequence: l.gap, Command: "statusGap"})
	}
	if l.draft.Sequence > after {
		out = append(out, l.draft)
	}
	if l.source.Sequence > after {
		out = append(out, l.source)
	}
	for _, row := range l.rows {
		if row.Sequence > after {
			out = append(out, row)
		}
	}
	for _, row := range l.durable {
		if row.Sequence > after {
			out = append(out, row)
		}
	}
	slices.SortFunc(out, func(a, b ResourceEditorStatus) int { return cmp.Compare(a.Sequence, b.Sequence) })
	return out
}

func (r *resourceEditors) pruneLogsLocked() {
	now := time.Now()
	var oldest resourceEditorKey
	var since time.Time
	for key, log := range r.logs {
		if log.retired.IsZero() {
			continue
		}
		if now.Sub(log.retired) >= resourceEditorStatusTTL {
			r.expireLogLocked(key, log)
		} else if since.IsZero() || log.retired.Before(since) {
			oldest, since = key, log.retired
		}
	}
	if len(r.logs) >= maxResourceEditorLogs && !since.IsZero() {
		r.expireLogLocked(oldest, r.logs[oldest])
	}
}

func (r *resourceEditors) status(key resourceEditorKey, after uint32) []ResourceEditorStatus {
	r.mu.Lock()
	log := r.logs[key]
	if log != nil && !log.retired.IsZero() && time.Since(log.retired) >= resourceEditorStatusTTL {
		r.expireLogLocked(key, log)
		log = nil
	}
	if log == nil {
		defer r.mu.Unlock()
		if after == ^uint32(0) {
			return nil
		}
		expired := ResourceEditorStatus{Sequence: after + 1, Command: "statusExpired"}
		if w := r.windows[key.owner]; w != nil {
			if old := w.tombstone(key.id); old != nil {
				impact := old.impact
				if old.lastWrite.Command == "writePending" {
					impact = old.lastWrite
				}
				if impact.Sequence > after {
					impact.Command = "expiredWrite"
					return []ResourceEditorStatus{impact}
				}
				if old.lastWrite.Command == "writeRejected" && old.lastWrite.Sequence > after {
					expired.Sequence = old.lastWrite.Sequence + 1
					return []ResourceEditorStatus{old.lastWrite, expired}
				}
			} else if w.expireGap {
				expired.Command = "statusGap"
			}
		}
		return []ResourceEditorStatus{expired}
	}
	r.mu.Unlock()
	return log.since(after)
}

// ResourceEditorStatus reads native presentation facts for the invoking window
// alone. It exposes neither a draft nor a capability to edit or apply.
func (s *ServiceWrapper) ResourceEditorStatus(ctx context.Context, sessionID string, after uint32) ([]ResourceEditorStatus, error) {
	c, _ := s.Ctrl.(*controller)
	_, _, owner, err := s.admitResourceEditor(ctx, c, "resource.ResourceEditorStatus")
	if err != nil {
		return nil, publicResourceChangeError(err)
	}
	if !validEditorID(sessionID) {
		return []ResourceEditorStatus{}, nil
	}
	return c.editors.status(resourceEditorKey{owner, sessionID}, after), nil
}

func (s *resourceEditorSession) notice(status ResourceEditorStatus) {
	s.log.record(status)
	s.wake()
}

func (s *resourceEditorSession) notifyReceipt(command, receipt string) {
	s.notice(ResourceEditorStatus{Command: command, Receipt: receipt})
}

func (s *resourceEditorSession) notify(command string) {
	s.mu.Lock()
	var receipt string
	if s.snapshot != nil {
		receipt = s.snapshot.receipt()
	}
	s.mu.Unlock()
	s.notifyReceipt(command, receipt)
}
