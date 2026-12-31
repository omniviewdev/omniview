// Package union keeps the connections of one list: which of them are read, which come next, and why the others give no rows. It reads nothing itself. A [Host] opens the reader of a
// connection and says how the connection stands, and the package decides when to ask it.
//
// It connects nothing. A connection that is not connected is named with that reason, and is read once somebody else has connected it.
package union

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
)

const (
	// MaxOpens is how many connections the host opens at a time, for all lists together.
	MaxOpens = 8
	// endLimit is how long an open that was given up keeps its place, if it does not end with its context.
	endLimit = time.Second
	// AnswerLimit is how long a connection has for its first sign, and ListLimit for its first whole list.
	AnswerLimit = 10 * time.Second
	ListLimit   = time.Minute
	// retryFirst is how long a connection that did not answer is left alone, twice as long each time after, and retryMost the longest.
	retryFirst = 5 * time.Second
	retryMost  = time.Minute
	// waking is how long after a silence a refusal is not believed: a system that starts again refuses each read until it has read its own rules.
	waking = time.Minute
	// spare is the part of a list, as its divisor, that stays free where one that gave way comes back.
	spare = 20
)

// CodeUnreadable is the code of a connection that failed because the host cannot read a row that it gave. The row would be as it was, so it is tried again only when a person asks.
const CodeUnreadable = "ROW_UNREADABLE"

// Standing is how a connection stands. An empty State is one that can be read.
type Standing struct {
	State viewdata.UnionState
	Code  string
	Since time.Time
}

// Progress is what a reader says of its connection. State is reading, ready, denied, tooLarge or failed.
type Progress struct {
	State viewdata.UnionState
	Code  string
	// Answered says that the connection gave a sign.
	Answered bool
	// Rows are those it has, and of one that is reading those that it has read so far, or zero.
	Rows     int
	Complete bool
	// Since is when the rows were so, of a connection that stopped answering.
	Since time.Time
}

// Reader reads one connection.
type Reader interface {
	// Opened is the view that gives the rows.
	Opened() viewdata.Opened
	// Close ends it. Nothing that it held is told after.
	Close()
}

// Watch is what a reader tells of itself. Each call is short and waits for nothing: the host makes them under its own locks.
type Watch interface {
	// Admit asks whether so many rows may be told for the first time.
	Admit(rows int) bool
	Tell(progress Progress)
	// Moved says that the reader is bound to something else now, and Ended that it is over.
	Moved()
	Ended()
}

// Host opens the connections.
type Host interface {
	Standing(connection string) Standing
	// Open makes the reader of a connection, for as long as ctx lasts at most. The reader outlives ctx.
	Open(ctx context.Context, connection string, watch Watch) (Reader, error)
	// Failure says what an error of Open means.
	Failure(err error) Progress
}

// Opens are the places for connections that are being opened, which the lists of a host share. Who asked first has one first: a list asks in its own order. LOCK: mu is a leaf.
type Opens struct {
	mu    sync.Mutex
	taken int
	queue []chan struct{}
}

// NewOpens makes them.
func NewOpens() *Opens { return &Opens{mu: sync.Mutex{}, taken: 0, queue: nil} }

// ask answers a channel that is closed once the place is there. Each is given back, had or not.
func (o *Opens) ask() chan struct{} {
	place := make(chan struct{})
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.taken == MaxOpens {
		o.queue = append(o.queue, place)
		return place
	}
	o.taken++
	close(place)
	return place
}

func (o *Opens) giveBack(place chan struct{}) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if at := slices.Index(o.queue, place); at >= 0 {
		o.queue = slices.Delete(o.queue, at, at+1)
		return
	}
	if len(o.queue) == 0 {
		o.taken--
		return
	}
	close(o.queue[0])
	o.queue = slices.Delete(o.queue, 0, 1)
}

// Member is a connection of the list, by its name.
type Member struct{ Connection, Name string }

// Set is the connections of one list. LOCK: mu is a leaf. No call of the host is made under it.
type Set struct {
	host    Host
	opens   *Opens
	maxRows int
	// changed is told of each change of what Members says, also under locks of the host: it only notes it.
	changed func()
	after   func(time.Duration, func()) func() bool
	ctx     context.Context
	cancel  context.CancelFunc

	wake chan struct{}
	done chan struct{}

	mu      sync.Mutex
	members []*member
	// closing are the readers that the set let go of and that are to be closed.
	closing []Reader
}

type member struct {
	set *Set
	// Member names the connection, which stays as it was made and is read without the lock. Only its name changes.
	Member
	over  bool
	stand Standing
	// at counts the attempts: what an earlier one says is nothing.
	attempt uint64
	// busy says that an open runs, also one that was given up: there is one at a time.
	busy   bool
	cancel context.CancelFunc
	reader Reader
	// told is what the reader said last. gave says that it gave rows, and whole that how many it has is known; until then loading is how many it has read.
	told        Progress
	gave, whole bool
	loading     int
	// needs is how much room one takes that gave way.
	needs int
	// silent is when it answered again last, or was silent still.
	silent time.Time
	// ended says that the connection is not tried again before a person asks, or it was away.
	ended    bool
	failures int
	stop     func() bool
	waits    bool
}

// New makes a set of no connections.
func New(host Host, opens *Opens, maxRows int, changed func()) *Set {
	return newSet(host, opens, maxRows, changed, viewdata.AfterFunc)
}

func newSet(host Host, opens *Opens, maxRows int, changed func(), after func(time.Duration, func()) func() bool) *Set {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Set{
		host: host, opens: opens, maxRows: maxRows, changed: changed, after: after, ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1), done: make(chan struct{}),
		mu: sync.Mutex{}, members: nil, closing: nil,
	}
	go s.run()
	return s
}

// Read has the set read these connections and no others. Those that it reads already go on. again tries those that gave no rows once more.
func (s *Set) Read(members []Member, over []Member, again bool) {
	s.mu.Lock()
	held := make(map[string]*member, len(s.members))
	for _, m := range s.members {
		held[m.Connection] = m
	}
	next := make([]*member, 0, len(members)+len(over))
	for i, one := range slices.Concat(members, over) {
		m := held[one.Connection]
		if m == nil {
			m = &member{set: s, Member: one} //nolint:exhaustruct // Nothing is known of it.
		}
		delete(held, one.Connection)
		m.Name, m.over = one.Name, i >= len(members)
		if m.over {
			m.startOver()
		}
		next = append(next, m)
	}
	changed := !slices.Equal(next, s.members)
	s.members = next
	for _, m := range held {
		m.letGo()
		m.stopRetry()
	}
	for _, m := range next {
		// Another set of connections leaves other room.
		if again || changed && m.told.State == viewdata.UnionTooLarge {
			m.forget()
		}
	}
	s.mu.Unlock()
	s.look()
}

// Look has the set ask again how its connections stand.
func (s *Set) Look() { s.look() }

func (s *Set) look() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Close ends every reader. It returns once they are closed, and does not wait for a connection that is being opened.
func (s *Set) Close() {
	s.mu.Lock()
	for _, m := range s.members {
		m.letGo()
		m.stopRetry()
	}
	s.members = nil
	s.mu.Unlock()
	s.cancel()
	<-s.done
	s.sweep()
}

// Members is how the connections stand now.
func (s *Set) Members() []viewdata.UnionMember {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]viewdata.UnionMember, len(s.members))
	for i, m := range s.members {
		out[i] = m.says()
	}
	return out
}

func (m *member) says() viewdata.UnionMember {
	out := viewdata.UnionMember{Connection: m.Connection, Name: m.Name, State: viewdata.UnionWaiting, Code: "", Since: time.Time{}, Rows: 0, Complete: false, MaySameAs: "", View: nil}
	switch {
	case m.over:
		out.State = viewdata.UnionOverCount
		return out
	case m.stand.State != "" && (m.stand.State != viewdata.UnionStale || m.reader == nil):
		if out.State, out.Code = m.stand.State, m.stand.Code; out.State == viewdata.UnionStale {
			out.State = viewdata.UnionNoAnswer // It holds nothing that could be old.
		}
		return out
	case m.told.State != "":
		out.State, out.Code = m.told.State, m.told.Code
	}
	if m.reader == nil && out.State == viewdata.UnionReady {
		out.State = viewdata.UnionReading // The open has not returned with the view yet.
	}
	if m.reader != nil {
		out.View = new(m.reader.Opened())
		out.Rows, out.Complete = m.told.Rows, m.told.Complete
		since := m.told.Since
		if m.stand.State == viewdata.UnionStale {
			since = m.stand.Since
		}
		if !since.IsZero() && out.State == viewdata.UnionReady {
			out.State, out.Since = viewdata.UnionStale, since
		}
	}
	return out
}

// letGo ends what the member reads. The caller holds mu, and looks after.
func (m *member) letGo() {
	m.attempt++
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	if m.reader != nil {
		m.set.closing = append(m.set.closing, m.reader)
		m.reader = nil
	}
	m.gave, m.whole, m.loading, m.needs = false, false, 0, 0
	var nothing Progress
	m.told = nothing
}

func (m *member) stopRetry() {
	if m.stop != nil {
		m.stop()
		m.stop = nil
	}
	m.waits = false
}

// forget has a member that gives no rows tried again. The caller holds mu.
func (m *member) forget() {
	if m.reader != nil && (m.told.State == viewdata.UnionReady || m.told.State == viewdata.UnionReading) || m.cancel != nil {
		return
	}
	m.startOver()
}

// startOver lets go of the member with all that came of its attempts, so that the next one is made as soon as it may be read. The caller holds mu.
func (m *member) startOver() {
	m.letGo()
	m.stopRetry()
	m.ended, m.failures = false, 0
}

func (s *Set) run() {
	defer close(s.done)
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.wake:
		}
		s.stands()
		s.settle()
		s.sweep()
		if s.ctx.Err() == nil {
			s.changed()
		}
	}
}

// owes says that readers wait to be closed.
func (s *Set) owes() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.closing) != 0
}

// sweep closes the readers that were let go of.
func (s *Set) sweep() {
	s.mu.Lock()
	closing := s.closing
	s.closing = nil
	s.mu.Unlock()
	for _, reader := range closing {
		reader.Close()
	}
}

// stands asks how each connection stands, and takes the rows of one away that may not be shown any more.
func (s *Set) stands() {
	s.mu.Lock()
	members := slices.Clone(s.members)
	s.mu.Unlock()
	for _, m := range members {
		stand := s.host.Standing(m.Connection)
		s.mu.Lock()
		m.heard()
		if stand.State != "" && stand.State != viewdata.UnionStale {
			m.startOver()
		}
		m.stand = stand
		s.mu.Unlock()
	}
}

// settle opens the connections that can be read and are not.
func (s *Set) settle() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return
	}
	for _, m := range s.returns() {
		m.forget()
	}
	for _, m := range s.members {
		if m.over || m.stand.State != "" || m.reader != nil || m.busy || m.ended || m.waits {
			continue
		}
		m.open()
	}
}

// reads says that the member gives rows, or is about to.
func (m *member) reads() bool { return m.reader != nil || m.cancel != nil }

// open begins an attempt. The caller holds mu.
func (m *member) open() {
	m.attempt++
	ctx, cancel := context.WithCancel(m.set.ctx)
	m.busy, m.cancel = true, cancel
	m.told = Progress{State: viewdata.UnionWaiting, Code: "", Answered: false, Rows: 0, Complete: false, Since: time.Time{}}
	w := &watch{member: m, attempt: m.attempt, settled: make(chan struct{}), answered: make(chan struct{}), isAnswered: false, isSettled: false}
	go m.read(ctx, cancel, w, m.set.opens.ask())
}

// read is one attempt: it waits for a place, opens the connection, and keeps the place until the first list is there or is not to come.
func (m *member) read(ctx context.Context, cancel context.CancelFunc, w *watch, place chan struct{}) {
	s := m.set
	select {
	case <-place:
	case <-ctx.Done():
		s.opens.giveBack(place)
		cancel()
		m.free()
		return
	}
	w.say(func() { m.told.State = viewdata.UnionReading })
	s.changed()
	opened := make(chan struct{})
	go func() {
		// A plugin that hangs keeps this goroutine, and not the place.
		defer m.free()
		defer close(opened)
		reader, err := s.host.Open(ctx, m.Connection, w)
		m.took(w, reader, err)
	}()
	timedOut := !w.wait(ctx, opened)
	if timedOut {
		w.say(func() {
			m.letGo()
			m.told.State = viewdata.UnionNoAnswer
			m.retryLater()
		})
		s.look()
	}
	cancel()
	if timedOut {
		grace := time.NewTimer(endLimit)
		defer grace.Stop()
		select {
		case <-opened:
		case <-grace.C:
		}
	}
	s.opens.giveBack(place)
}

// free says that the attempt holds nothing of the host any more: another may begin.
func (m *member) free() {
	m.set.mu.Lock()
	m.busy = false
	m.set.mu.Unlock()
	m.set.look()
}

// took keeps the reader that an open made, unless the attempt is over.
func (m *member) took(w *watch, reader Reader, err error) {
	s := m.set
	kept := w.say(func() {
		if err == nil {
			m.reader = reader
		} else {
			m.failed(s.host.Failure(err))
		}
	})
	if !kept && reader != nil {
		reader.Close()
	}
	if err != nil {
		w.settle()
	}
}

// heard notes that the member is silent still, before what is known of it changes. The caller holds mu.
func (m *member) heard() {
	if m.stand.State == viewdata.UnionStale || !m.told.Since.IsZero() {
		m.silent = time.Now()
	}
}

// failed keeps why the member gives no rows. The caller holds mu.
func (m *member) failed(why Progress) {
	m.heard()
	gave := m.gave
	m.letGo()
	m.told = Progress{State: why.State, Code: why.Code, Answered: false, Rows: 0, Complete: false, Since: time.Time{}}
	switch why.State { //nolint:exhaustive // Every other state can pass.
	case viewdata.UnionDenied, viewdata.UnionNeedsSignIn:
		if gave {
			m.told.State = viewdata.UnionAccessLost
		}
		if why.State == viewdata.UnionDenied && !m.silent.IsZero() && time.Since(m.silent) < waking {
			m.retryLater()
			return
		}
		m.ended = true
	case viewdata.UnionTooLarge, viewdata.UnionKindNotServed:
		m.ended = true
	case viewdata.UnionFailed:
		if m.ended = why.Code == CodeUnreadable; !m.ended {
			m.retryLater()
		}
	default:
		m.retryLater()
	}
}

// retryLater has the member tried again after a while, which is longer each time. The caller holds mu.
func (m *member) retryLater() {
	m.stopRetry()
	wait := retryMost
	if m.failures < 4 { //nolint:mnd // 5, 10, 20 and 40 seconds.
		wait = retryFirst << m.failures
	}
	m.failures++
	m.waits = true
	m.stop = m.set.after(wait, func() {
		m.set.mu.Lock()
		m.waits, m.stop = false, nil
		m.set.mu.Unlock()
		m.set.look()
	})
}
