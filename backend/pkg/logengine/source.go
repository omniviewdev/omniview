package logengine

import (
	"slices"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// Replay is how far a source is with the lines that it already held when its stream opened.
type Replay string

const (
	// ReplayUnknown is a source that has not said, or that has nothing to replay.
	ReplayUnknown Replay = "unknown"
	// ReplayRunning is a source that sends what it held, or that opens and may be about to.
	ReplayRunning Replay = "replaying"
	// ReplayOver is a source that has caught up.
	ReplayOver Replay = "live"
)

// Source is a source of a log, as its session last reported it. A source that a line named before any report has its id as its label and is streaming.
type Source struct {
	signals.SourceInfo

	// Number is what a [Line] calls the source. It is never used again in its log.
	Number uint32
	Replay Replay
	// Retired is a source that left the session. It is listed for as long as the log holds a line of it, and so is one in the state [signals.StateRemoved].
	Retired bool
	// Changed is the [State.Sources] that the last change to the source made.
	Changed uint64
}

type source struct {
	Source
	queue

	// entries counts the numbers of the session's source table that stand for the source.
	entries int
	// spoke is true once the source has sent a line, and stated once it has sent one with a time of its own.
	spoke, stated bool
	// followed is a source that is in the session and not only in its catalog: a line named it, or it is reported as more than available.
	followed bool
	// awaited is a source that the first lines of the log waited for.
	awaited bool
	// newestLine is the number of its newest entry in the blocks.
	newestLine uint64
}

// waitedFor says whether the first lines of the log wait for what the source already held.
func (s *source) waitedFor() bool {
	return s.Replay == ReplayRunning && (s.State == signals.StateConnecting || s.State == signals.StateStreaming)
}

// replayed says that no more of the source's replay comes.
func (s *source) replayed() bool {
	return s.Replay != ReplayRunning || s.State == signals.StateEnded || s.State == signals.StateFailed || s.State == signals.StateRemoved
}

// sourceLocked returns the source with the id. One that is new has a stream, as it is a line or the end of a replay that speaks of it before any report does.
func (l *Log) sourceLocked(id string, labels []signals.Label) *source {
	if s := l.byID[id]; s != nil {
		return s
	}
	var info signals.SourceInfo
	info.ID, info.Label, info.Labels, info.State, info.Selected = id, id, labels, signals.StateStreaming, true
	l.numbered++
	s := &source{
		Source:  Source{SourceInfo: info, Number: l.numbered, Replay: ReplayUnknown, Retired: false, Changed: 0},
		queue:   queue{held: nil, newest: noKey, late: false, collecting: false, replay: 0, since: time.Time{}},
		entries: 0, spoke: false, stated: false, followed: false, awaited: false, newestLine: 0,
	}
	l.changedLocked(s)
	l.byID[id] = s
	l.sources = append(l.sources, s)
	return s
}

func (l *Log) followLocked(s *source) {
	if !s.followed {
		s.followed = true
		l.followed++
	}
}

// changedLocked notes that a reader is to be told of the source again.
func (l *Log) changedLocked(s *source) {
	l.state.Sources++
	s.Changed = l.state.Sources
}

func (l *Log) replayLocked(s *source, replay Replay) {
	if s.Replay != replay {
		s.Replay = replay
		l.changedLocked(s)
	}
}

// hearLocked takes what a report says of a source.
func (l *Log) hearLocked(info signals.SourceInfo) {
	s := l.byID[info.ID]
	opening := info.State.HoldsSlot() && (s == nil || !s.State.HoldsSlot())
	s = l.sourceLocked(info.ID, info.Labels)
	s.SourceInfo, s.Retired = info, false
	l.changedLocked(s)
	if info.State != signals.StateAvailable {
		l.followLocked(s)
	}
	// A source that opens may be about to send what it held, and is taken to until it says that it has caught up or its first line is none of that.
	if opening && !s.spoke && s.Replay != ReplayOver {
		s.Replay = ReplayRunning
	}
}

// retireLocked forgets entries of the session's source table. A source whose stream opened again has a new entry, so it leaves with the last of them.
func (l *Log) retireLocked(numbers []uint32) {
	for _, n := range numbers {
		if s := l.byEntry[n]; s != nil {
			delete(l.byEntry, n)
			s.entries--
			s.Retired = s.entries == 0
			l.changedLocked(s)
		}
	}
}

// forgetSourcesLocked drops the sources that left and have no line here any more.
func (l *Log) forgetSourcesLocked() {
	l.sources = slices.DeleteFunc(l.sources, func(s *source) bool {
		left := s.Retired || (s.State == signals.StateRemoved && !s.Pinned && s.entries == 0)
		if !left || len(s.held) > 0 || s.newestLine >= l.blocks[0].first {
			return false
		}
		delete(l.byID, s.ID)
		l.state.Sources++
		return true
	})
}
