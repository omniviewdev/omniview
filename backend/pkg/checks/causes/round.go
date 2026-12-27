// Package causes links findings to those that cause them, as checks declare it with explains: for each open finding that
// a cause can explain it reads, backwards along the related binding, which objects the finding's subject stands under,
// and says the links of a connection to the list of problems. Nothing is read for a connection with no open cause.
//
// What could not be read is counted, by why, and links nothing: it is never said that such a problem has no cause.
package causes

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/problemsource"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
)

const (
	// quiet is how long after a finding changes a round starts, which gathers those that change with it.
	quiet = 250 * time.Millisecond
	// again is how often a connection with a cause looks for findings whose objects changed with no transition.
	again = time.Second
	// lingers is how long a link is still said after one of its ends is no longer open: the list may hear of that later
	// than the linker saw it, and only then keeps the link for as long as the end cools down.
	lingers = time.Second
	// grace is how much earlier than its cause a fault may have begun and still be under it: clocks differ, and what
	// fails with a thing can be seen to before the thing is.
	grace = time.Minute
	// holdFor is the longest that the list holds a new problem back for its cause to be read.
	holdFor = 2 * time.Second
	// readTimeout ends one read of the graph.
	readTimeout = 5 * time.Second
	// An answer is read again after fresh. One that was not read, or is of an object that changed since, is read again
	// after retry and no sooner.
	fresh = 5 * time.Minute
	retry = 30 * time.Second
	// moved is retry for a read that failed because what it walks changed under it.
	moved = 2 * time.Second
	// readsInFlight is how many reads run at once over all connections. One connection has one.
	readsInFlight = 2
	// window tells the links of this source from those of other producers of checks.
	window = "causes"
)

// Host is what the linker asks about connections. [resource.CheckHost] implements it.
type Host interface {
	Connected(pluginID, connection string) bool
	Findings(pluginID, connection string, query checks.Query) checks.Snapshot
}

// Graph reads the graph as the host. [resource.GraphCauses] is one.
type Graph interface {
	Linked(ctx context.Context, request graphquery.LinkedRequest) (graphquery.Linked, error)
}

// Links is the list the links are said to.
type Links interface {
	Link(source problems.Source, links []problems.Link, unread map[string]int)
}

// Config is what the linker stands on. Every member is required.
type Config struct {
	Host   Host
	Checks eval.Checks
	Graph  Graph
	Links  Links
	// Read is told that the causes of findings of a connection were read, or that the list must hold them no longer. It
	// must not block.
	Read func(pluginID, connection string)
}

type connection struct{ plugin, id string }

// question is one walk from one finding.
type question struct{ walk, finding string }

// answer is what was read for a question, of a finding as it was then. good is when its ends were last read.
type answer struct {
	of       *checks.Finding
	at, good time.Time
	reached
}

// state is what is held of one connection. The fields after releaseAt are of the round that runs, and need no lock.
type state struct {
	timer          *time.Timer
	due            time.Time
	running, stale bool
	// settled are the findings that a round has been over, which the list holds back no longer, and release tells the
	// list when the holding of the first of the others ends, at releaseAt.
	settled   map[string]bool
	release   *time.Timer
	releaseAt time.Time

	answers map[question]answer
	// said are the open findings that the links were last said of, and linked that there were any.
	said   []*checks.Finding
	linked bool
	// links are the links said last, and ended since when those of them have been said that lost an end.
	links []problems.Link
	ended map[pair]time.Time
	// again is when what was due for no new finding was last read.
	again time.Time
}

// pair names the two ends of a link of one connection.
type pair struct{ to, from string }

// Linker reads why and links findings. It is safe for concurrent use.
type Linker struct {
	config Config
	ctx    context.Context
	cancel context.CancelFunc
	slots  chan struct{}

	mu          sync.Mutex
	closed      bool
	connections map[connection]*state
	rounds      sync.WaitGroup
}

// New returns a linker over the ports of config. It reads nothing until it is told of a change.
func New(ctx context.Context, config Config) *Linker {
	ctx, cancel := context.WithCancel(ctx)
	return &Linker{ //nolint:exhaustruct // Nothing is linked yet.
		config: config, ctx: ctx, cancel: cancel, slots: make(chan struct{}, readsInFlight),
		connections: map[connection]*state{},
	}
}

// Changed says that the findings of a connection may be others. It returns at once.
func (l *Linker) Changed(pluginID, connectionID string) {
	if connectionID == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if of := (connection{pluginID, connectionID}); !l.closed {
		l.schedule(of, l.state(of), quiet)
	}
}

// Close stops the rounds and waits for those that run.
func (l *Linker) Close() {
	l.mu.Lock()
	l.closed = true
	for _, st := range l.connections {
		if st.timer != nil {
			st.timer.Stop()
		}
		if st.release != nil {
			st.release.Stop()
		}
	}
	l.mu.Unlock()
	l.cancel()
	l.rounds.Wait()
}

// state is that of a connection. mu is held.
func (l *Linker) state(of connection) *state {
	st := l.connections[of]
	if st == nil {
		st = &state{answers: map[question]answer{}, settled: map[string]bool{}} //nolint:exhaustruct // Nothing runs yet.
		l.connections[of] = st
	}
	return st
}

// schedule has a round of a connection start within after. A round that is due sooner stays. mu is held.
func (l *Linker) schedule(of connection, st *state, after time.Duration) {
	due := time.Now().Add(after)
	if st.timer != nil {
		if !st.due.After(due) {
			return
		}
		st.timer.Stop()
	}
	st.due, st.timer = due, time.AfterFunc(after, func() { l.run(of) })
}

// run does the round of a connection that is due. While one runs, however often another comes due, one follows it.
func (l *Linker) run(of connection) {
	l.mu.Lock()
	st := l.connections[of]
	if l.closed || st == nil {
		l.mu.Unlock()
		return
	}
	st.timer = nil
	if st.running {
		st.stale = true
		l.mu.Unlock()
		return
	}
	st.running = true
	l.rounds.Add(1)
	l.mu.Unlock()
	defer l.rounds.Done()

	more := l.round(of, st)

	l.mu.Lock()
	defer l.mu.Unlock()
	st.running = false
	switch {
	case l.closed:
	case st.stale:
		st.stale = false
		l.schedule(of, st, quiet)
	case more:
		l.schedule(of, st, again)
	}
}

// round links the findings of a connection as they are, and says whether to look again though none makes a transition.
func (l *Linker) round(of connection, st *state) bool {
	if !l.config.Host.Connected(of.plugin, of.id) {
		l.say(of, st, nil, nil)
		clear(st.answers)
		st.said = nil
		return false
	}
	found := l.open(of)
	plan := l.plan(found)
	if len(plan.findings) > eval.MaxLinkFindings {
		l.say(of, st, nil, map[string]int{problems.UnreadOverLimit: len(plan.explained)})
		l.settle(of, st, plan, found)
		// Nothing is planned of so many again until the findings change.
		return false
	}
	// With nothing read and no finding another, the links are what they were.
	if !l.ask(of, st, plan) && slices.Equal(st.said, found) && len(st.ended) == 0 {
		return len(plan.walks) > 0
	}
	// What was read of a connection that closed meanwhile is not said.
	if !l.config.Host.Connected(of.plugin, of.id) || l.ctx.Err() != nil {
		return false
	}
	// What recovered while it was read links nothing.
	now := l.open(of)
	links, unread := l.declared(st, plan, now)
	l.say(of, st, st.linger(l.records(of, now, links), now), unread)
	l.settle(of, st, plan, found)
	st.said = now
	return len(plan.walks) > 0 || len(st.ended) > 0
}

// linger adds to the links of now those said before that lost an end among the open findings, for lingers.
func (st *state) linger(out []problems.Link, open []*checks.Finding) []problems.Link {
	if len(st.links) == 0 {
		return out
	}
	live := make(map[string]bool, len(open))
	for _, f := range open {
		live[problemsource.FindingKey+f.ID] = true
	}
	still := make(map[pair]bool, len(out))
	for _, link := range out {
		still[pair{link.To.Key, link.From.Key}] = true
	}
	ended := map[pair]time.Time{}
	for _, link := range st.links {
		ends := pair{link.To.Key, link.From.Key}
		// A link of two findings that are open and that is not declared now is no link.
		if still[ends] || live[ends.to] && live[ends.from] {
			continue
		}
		since, ok := st.ended[ends]
		if !ok {
			since = time.Now()
		}
		if time.Since(since) < lingers {
			ended[ends] = since
			out = append(out, link)
		}
	}
	st.ended = ended
	return out
}

// open are the findings of a connection that a link can be of.
func (l *Linker) open(of connection) []*checks.Finding {
	var out []*checks.Finding
	var every checks.Query
	for f := range l.config.Host.Findings(of.plugin, of.id, every).All() {
		if f.State == checks.StateOpen {
			out = append(out, f)
		}
	}
	return out
}

// taken is a walk and the findings it starts from.
type taken struct {
	walk
	findings []*checks.Finding
}

// via is a related binding of a check.
type via struct{ check, binding string }

// plan is what one round has to read.
type plan struct {
	// walks are the walks to take, by their keys, and by says which each binding takes.
	walks map[string]*taken
	by    map[via]string
	// causes are the findings of checks that explain others, and explained the findings that one of them can explain.
	causes    []*checks.Finding
	explained map[string]*checks.Finding
	// findings are both, each once.
	findings map[string]*checks.Finding
	// oneWay are the findings explained by a binding that cannot be taken backwards.
	oneWay map[string]bool
}

// classes are the class and the explains of the check of a finding.
func (l *Linker) declaration(f *checks.Finding) (check.Check, bool) {
	c, ok := l.config.Checks.Check(f.Check)
	if !ok {
		return check.Check{}, false //nolint:exhaustruct // No check, nothing declared.
	}
	return c.Data(), true
}

// matches says that a class is the one a pattern of explains names: itself, or one under a pattern that ends in .*.
func matches(pattern, class string) bool {
	if prefix, under := strings.CutSuffix(pattern, ".*"); under {
		return strings.HasPrefix(class, prefix+".")
	}
	return class != "" && class == pattern
}

// plan finds the causes among the open findings, what they can explain, and the walks between them.
func (l *Linker) plan(open []*checks.Finding) plan {
	out := plan{
		walks: map[string]*taken{}, by: map[via]string{}, causes: nil, explained: map[string]*checks.Finding{},
		findings: map[string]*checks.Finding{}, oneWay: map[string]bool{},
	}
	classes, declared, types := l.causes(&out, open)
	for _, id := range slices.Sorted(maps.Keys(declared)) {
		data := declared[id]
		slices.Sort(types[id])
		for _, explain := range data.Explains {
			if related := data.Bind[explain.Via].Related; related != nil {
				back, ok := backwards(related, types[id])
				out.explain(via{id, explain.Via}, explain.Class, back, ok, open, classes)
			}
		}
	}
	return out
}

// causes notes the open findings of checks that explain others, and gives the class of every finding, what each of
// those checks declares, and the types of its findings.
func (l *Linker) causes(
	out *plan, open []*checks.Finding,
) (map[*checks.Finding]string, map[string]check.Check, map[string][]string) {
	classes, declared, types := map[*checks.Finding]string{}, map[string]check.Check{}, map[string][]string{}
	for _, f := range open {
		data, ok := l.declaration(f)
		if !ok {
			continue
		}
		classes[f] = data.Class
		if len(data.Explains) == 0 {
			continue
		}
		declared[f.Check] = data
		out.causes, out.findings[f.ID] = append(out.causes, f), f
		if !slices.Contains(types[f.Check], f.Type) {
			types[f.Check] = append(types[f.Check], f.Type)
		}
	}
	return classes, declared, types
}

// explain adds the findings of a class that a binding explains: each is walked from, where the binding can be taken
// backwards.
func (p *plan) explain(
	binding via, class string, back walk, ok bool, open []*checks.Finding, classes map[*checks.Finding]string,
) {
	for _, f := range open {
		if !matches(class, classes[f]) || ok && back.from != "" && f.Type != back.from {
			continue
		}
		p.explained[f.ID], p.findings[f.ID] = f, f
		if ok {
			p.want(binding, back, f)
		} else {
			p.oneWay[f.ID] = true
		}
	}
}

// want adds a finding to the walk that a binding takes.
func (p *plan) want(binding via, back walk, f *checks.Finding) {
	key := back.key()
	p.by[binding] = key
	of := p.walks[key]
	if of == nil {
		of = &taken{walk: back, findings: nil}
		p.walks[key] = of
	}
	if !slices.Contains(of.findings, f) {
		of.findings = append(of.findings, f)
	}
}

// changed says that the object of a finding was read anew since the finding was as old was.
func changed(old, now *checks.Finding) bool {
	if old == now {
		return false
	}
	if !now.Versioned() {
		return true
	}
	return !old.ReadAt().Equal(now.ReadAt()) || old.ID != now.ID
}

// ask reads what is not known of the walks of a plan, forgets what no walk asks any more, and says whether it read
// anything or forgot an answer.
func (l *Linker) ask(of connection, st *state, p plan) bool {
	kept := make(map[question]answer, len(st.answers))
	read := false
	causes, splits := opening(p.causes), maxSplits
	// Each read lists what it walks, so that what can wait is read together, at most once in retry.
	wait := waiting{gather: time.Since(st.again) >= retry, gathered: false}
	for _, key := range slices.Sorted(maps.Keys(p.walks)) {
		t := p.walks[key]
		unknown := st.unknown(key, t, causes, kept, &wait)
		if len(unknown) == 0 {
			continue
		}
		read = true
		at := time.Now()
		for i, got := range l.read(l.ctx, of, t.walk, unknown, &splits) {
			q := question{key, unknown[i].ID}
			// What the graph still answers of a cause that was just made again is not yet known to be none.
			if got.unread == "" && behind(got.ends, causes) {
				got.unread = unreadChanged
			}
			good := at
			// A link that was read is held while its reading again fails: one missed read takes nothing apart. It is
			// still to be read, and after the next miss it stands no longer.
			// What is stale cannot be read for as long as that lasts, and stays as it was.
			before, ok := st.answers[q]
			if ok && got.unread != "" && len(got.ends) == 0 && (unknown[i].Stale != nil || time.Since(before.good) <= fresh+2*retry) {
				got.ends, good = before.ends, before.good
			}
			kept[q] = answer{of: unknown[i], at: at, good: good, reached: got}
		}
	}
	if wait.gathered {
		st.again = time.Now()
	}
	read = read || len(kept) != len(st.answers)
	st.answers = kept
	return read
}

// waiting says whether a round reads what can wait, and whether it did.
type waiting struct{ gather, gathered bool }

// unknown are the findings of a walk that are to be read now. What is held of the others is kept.
func (st *state) unknown(key string, t *taken, causes []cause, kept map[question]answer, wait *waiting) []*checks.Finding {
	var out []*checks.Finding
	for _, f := range t.findings {
		q := question{key, f.ID}
		known, ok := st.answers[q]
		when := dueNow
		if ok {
			when = due(known, f)
		}
		if when != dueNow && remade(known, causes) {
			when = dueNow
		}
		if when == dueNow || when == dueLater && wait.gather {
			wait.gathered = wait.gathered || when == dueLater
			out = append(out, f)
			continue
		}
		kept[q] = known
	}
	return out
}

// dueness says when an answer is to be read again.
type dueness int

const (
	notDue dueness = iota
	// dueLater is read when what else can wait is read too.
	dueLater
	dueNow
)

// due says when an answer is to be read again, for a finding as it is now. An object that changes all the time can
// wait, but one made anew under its name cannot.
func due(known answer, f *checks.Finding) dueness {
	age := time.Since(known.at)
	// Answers that grow old one by one would else be read one by one.
	if age > fresh {
		return dueLater
	}
	if age < retry {
		was, _ := endOf(known.of.Reference)
		is, _ := endOf(f.Reference)
		if was != is || known.unread == unreadChanged && age >= moved {
			return dueNow
		}
		return notDue
	}
	if known.unread != "" || changed(known.of, f) {
		return dueLater
	}
	return notDue
}

// cause is the object of an open cause, and when its finding last opened.
type cause struct {
	end
	opened time.Time
}

func opening(findings []*checks.Finding) []cause {
	out := make([]cause, 0, len(findings))
	for _, f := range findings {
		if e, ok := endOf(f.Reference); ok {
			out = append(out, cause{end: e, opened: opened(f)})
		}
	}
	return out
}

// behind says that a walk got to an object under whose name a cause was just opened, of an object made since.
func behind(ends []end, causes []cause) bool {
	for _, one := range causes {
		if time.Since(one.opened) >= retry {
			continue
		}
		for _, got := range ends {
			if got.address == one.address && !got.is(one.end) {
				return true
			}
		}
	}
	return false
}

// remade says that an answer got to an object that has since been made again, under its name, and is now a cause.
func remade(known answer, causes []cause) bool {
	for _, one := range causes {
		if !one.opened.After(known.at) {
			continue
		}
		for _, got := range known.ends {
			if got.address == one.address && !got.is(one.end) {
				return true
			}
		}
	}
	return false
}

// declared are the links that the checks declare between the findings that are still open, and how many problems have
// causes that were not read, by why.
func (l *Linker) declared(st *state, p plan, open []*checks.Finding) ([]eval.Link, map[string]int) {
	live := make(map[string]bool, len(open))
	for _, f := range open {
		live[f.ID] = true
	}
	related := relations(st, p, live)
	findings := make([]eval.LinkedFinding, 0, len(p.findings))
	for _, id := range slices.Sorted(maps.Keys(p.findings)) {
		if f := p.findings[id]; live[id] {
			findings = append(findings, eval.LinkedFinding{
				Check: f.Check, Class: "", Subject: f.Key, Part: f.Part, Fingerprint: f.ID, Related: related[id],
			})
		}
	}
	links, err := eval.DeclaredLinks(l.config.Checks, findings)
	if err != nil {
		return nil, map[string]int{problems.UnreadOverLimit: len(p.explained)}
	}
	return links, unread(st, p, live, links)
}

// relations are, by cause and binding, the subjects that the walks found under each live cause.
func relations(st *state, p plan, live map[string]bool) map[string]map[string][]string {
	at := map[string][]*checks.Finding{}
	for _, f := range p.causes {
		if e, ok := endOf(f.Reference); ok && live[f.ID] {
			at[e.address] = append(at[e.address], f)
		}
	}
	related := map[string]map[string][]string{}
	for binding, key := range p.by {
		for _, symptom := range p.walks[key].findings {
			if !live[symptom.ID] {
				continue
			}
			for _, got := range st.answers[question{key, symptom.ID}].ends {
				relateEnd(related, at[got.address], got, binding, symptom)
			}
		}
	}
	return related
}

// relateEnd notes that a walk of a binding from a symptom got to an object, under each cause of the binding's check that
// is on it.
func relateEnd(
	related map[string]map[string][]string, on []*checks.Finding, got end, binding via, symptom *checks.Finding,
) {
	for _, cause := range on {
		if e, _ := endOf(cause.Reference); cause.Check == binding.check && cause.ID != symptom.ID && got.is(e) && !before(symptom, cause) {
			relate(related, cause.ID, binding.binding, symptom.Key)
		}
	}
}

// before says that the fault of symptom began clearly before that of cause, so that the one is not why of the other.
// A check says when a fault began as its evidence since. A cause that says none is not compared, for it is often found
// long after its fault began; a problem that says none began no later than it opened.
func before(symptom, cause *checks.Finding) bool {
	why, said := since(cause)
	if !said {
		return false
	}
	// Both times are no earlier than the fault: a thing that fails again and again says when it last did.
	if first := opened(cause); first.Before(why) {
		why = first
	}
	of, said := since(symptom)
	if first := opened(symptom); !said || first.Before(of) {
		of = first
	}
	return of.Before(why.Add(-grace))
}

// since is when a finding says its fault began.
func since(f *checks.Finding) (time.Time, bool) {
	at := slices.IndexFunc(f.Evidence, func(item check.EvidenceItem) bool { return item.Name == "since" })
	var out time.Time
	if at < 0 || out.UnmarshalJSON(f.Evidence[at].Value) != nil || out.IsZero() {
		return time.Time{}, false
	}
	return out, true
}

// relate notes that the binding of a cause reached a subject.
func relate(related map[string]map[string][]string, cause, binding, subject string) {
	of := related[cause]
	if of == nil {
		of = map[string][]string{}
		related[cause] = of
	}
	if !slices.Contains(of[binding], subject) {
		of[binding] = append(of[binding], subject)
	}
}

// unread counts, by why, the problems that no link was made to and whose causes were not all read.
func unread(st *state, p plan, live map[string]bool, links []eval.Link) map[string]int {
	why := map[string]string{}
	for id := range p.oneWay {
		why[id] = unreadOneWay
	}
	for q, got := range st.answers {
		if got.unread != "" {
			why[q.finding] = got.unread
		}
	}
	for _, link := range links {
		if link.Kind == eval.LinkCauses {
			delete(why, link.To)
		}
	}
	out := map[string]int{}
	for id, reason := range why {
		if live[id] {
			out[reason]++
		}
	}
	return out
}

// records are the links between findings as links between their records.
func (l *Linker) records(of connection, found []*checks.Finding, links []eval.Link) []problems.Link {
	source := problems.Source{Name: problemsource.Name, Plugin: of.plugin, Connection: of.id, Window: ""}
	record := func(finding string) problems.Ref {
		return problems.Ref{Source: source, Key: problemsource.FindingKey + finding}
	}
	var reasons map[string]*checks.Finding
	var out []problems.Link
	for _, link := range links {
		if link.Kind != eval.LinkCauses {
			continue
		}
		if reasons == nil {
			reasons = make(map[string]*checks.Finding, len(found))
			for _, f := range found {
				reasons[f.ID] = f
			}
		}
		out = append(out, problems.Link{
			To: record(link.To), From: record(link.From), Thing: nil, Kind: problems.LinkCauses, Weak: false,
			Reason: l.reason(reasons[link.From], link.Reason),
		})
	}
	return out
}

// say publishes the links of a connection, in one go.
func (l *Linker) say(of connection, st *state, out []problems.Link, unread map[string]int) {
	st.links = out
	if len(out) == 0 {
		st.ended = nil
	}
	if len(out) == 0 && len(unread) == 0 && !st.linked {
		return
	}
	st.linked = len(out) > 0 || len(unread) > 0
	source := problems.Source{Name: problemsource.Name, Plugin: of.plugin, Connection: of.id, Window: window}
	l.config.Links.Link(source, out, unread)
}

// reason is the sentence of an explains of a cause, filled as its last firing filled it, or "" where it did not.
func (l *Linker) reason(cause *checks.Finding, written string) string {
	if cause == nil {
		return ""
	}
	data, ok := l.declaration(cause)
	if !ok {
		return ""
	}
	for i, explain := range data.Explains {
		if reasons := cause.Reasons(); explain.Reason == written && i < len(reasons) {
			return reasons[i]
		}
	}
	return ""
}

// settle has the list hold back no longer what a round has been over, and tells it where that changes what it holds.
func (l *Linker) settle(of connection, st *state, p plan, found []*checks.Finding) {
	settled := make(map[string]bool, len(found))
	for _, f := range found {
		settled[f.ID] = true
	}
	l.mu.Lock()
	more := false
	for id := range settled {
		more = more || !st.settled[id]
	}
	st.settled = settled
	l.mu.Unlock()
	// With no cause nothing was held.
	if more && len(p.causes) > 0 {
		l.config.Read(of.plugin, of.id)
	}
}

// opened is when a finding last opened.
func opened(f *checks.Finding) time.Time {
	for _, step := range slices.Backward(f.Transitions) {
		if step.Kind == checks.TransitionOpened || step.Kind == checks.TransitionReopened {
			return step.At
		}
	}
	return f.FirstSeen
}

// Holding says which findings of a connection the list should list a little later: those that an open cause of live
// can explain and that no round has been over, for no longer than holdFor after they opened. It is nil where live has
// no cause.
func (l *Linker) Holding(pluginID, connectionID string, live checks.Snapshot) func(*checks.Finding) bool {
	var patterns []string
	for f := range live.All() {
		if data, ok := l.declaration(f); ok && f.State == checks.StateOpen {
			for _, explain := range data.Explains {
				if !slices.Contains(patterns, explain.Class) {
					patterns = append(patterns, explain.Class)
				}
			}
		}
	}
	if len(patterns) == 0 {
		return nil
	}
	of := connection{pluginID, connectionID}
	return func(f *checks.Finding) bool {
		data, ok := l.declaration(f)
		left := time.Until(opened(f).Add(holdFor))
		if !ok || left <= 0 || !slices.ContainsFunc(patterns, func(pattern string) bool { return matches(pattern, data.Class) }) {
			return false
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.closed {
			return false
		}
		st := l.state(of)
		if st.settled[f.ID] {
			return false
		}
		l.releaseIn(of, st, left)
		return true
	}
}

// releaseIn has the list told after left, or sooner where it is to be already, that what it holds back may be listed.
// mu is held.
func (l *Linker) releaseIn(of connection, st *state, left time.Duration) {
	at := time.Now().Add(left)
	if st.release != nil {
		if !st.releaseAt.After(at) {
			return
		}
		st.release.Stop()
	}
	var timer *time.Timer
	timer = time.AfterFunc(left, func() {
		l.mu.Lock()
		if st.release == timer {
			st.release = nil
		}
		l.mu.Unlock()
		l.config.Read(of.plugin, of.id)
	})
	st.release, st.releaseAt = timer, at
}
