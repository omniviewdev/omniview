package query

import (
	"cmp"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

const standing = "-is:snoozed -is:suppressed"

func asOf(revision uint64) func(*Query) { return func(q *Query) { q.AsOf = revision } }

func TestARowStaysWhenItsCauseAppearsLater(t *testing.T) {
	t.Run("a second row names a thing", func(t *testing.T) {
		a, b := worker("w-a", "web"), worker("w-b", "api")
		r := listed(t, a)
		r.Link(connection(), thing(under(a, a)), nil)
		before := asked(t, r, all(), standing, nil)
		r.Publish(connection(), []problems.Record{a, b}, nil)
		r.Link(connection(), thing(under(a, a, b)), nil)
		assert.ElementsMatch(t, []string{"w-a ^db-password", "db-password +2"},
			drawn(asked(t, r, all(), standing, asOf(before.Revision))))
	})
	t.Run("the cause is published after its link", func(t *testing.T) {
		head, a, b := machine("node-7"), worker("a", ""), worker("b", "")
		r := listed(t, a, b)
		r.Link(connection(), under(head, a, b), nil)
		before := asked(t, r, all(), standing, nil)
		r.Publish(connection(), []problems.Record{head, a, b}, nil)
		assert.Equal(t, []string{"node-7 +2", "a ^node-7", "b ^node-7"},
			drawn(asked(t, r, all(), standing, asOf(before.Revision))))
	})
	t.Run("the cause is no longer snoozed", func(t *testing.T) {
		head, a, b := machine("node-7"), worker("a", ""), worker("b", "")
		r := listed(t, head, a, b)
		r.Link(connection(), under(head, a, b), nil)
		require.NoError(t, r.Snooze(connection(), head.Key, time.Time{}))
		before := asked(t, r, all(), standing, nil)
		require.NoError(t, r.Unsnooze(connection(), head.Key))
		after := drawn(asked(t, r, all(), standing, asOf(before.Revision)))
		assert.Subset(t, after, []string{"a ^node-7", "b ^node-7"})
	})
}

func TestACauseThatIsNewOpensWhatItsRowCounts(t *testing.T) {
	head, a, b := machine("node-7"), worker("a", ""), worker("b", "")
	r := listed(t, head, a, b)
	before := asked(t, r, all(), standing, nil)
	r.Link(connection(), under(head, a, b), nil)
	late := asked(t, r, all(), standing, asOf(before.Revision))
	require.Equal(t, 2, late.Folds[0].Under)
	inside := asked(t, r, all(), standing, func(q *Query) { q.AsOf, q.Group = before.Revision, late.Folds[0].Group })
	assert.Len(t, inside.Rows, 2)
}

func everyPage(t *testing.T, r *problems.Registry, limit int, between func()) []string {
	t.Helper()
	var out []string
	cursor := ""
	for page := 0; ; page++ {
		require.Less(t, page, 100)
		q, err := Parse(standing, now, time.UTC)
		require.NoError(t, err)
		q.Fold, q.Causes = true, true
		answer, err := Search(r.Snapshot(), all(), q, cursor, limit)
		require.NoError(t, err)
		out = append(out, drawn(answer)...)
		if cursor = answer.Cursor; cursor == "" {
			return out
		}
		if page == 0 && between != nil {
			between()
		}
	}
}

func TestPagesNeitherSkipNorRepeatACause(t *testing.T) {
	head := machine("node-7")
	head.Severity = severity.Warning
	quiet := worker("s1", "")
	quiet.Severity = severity.Warning
	records := []problems.Record{head, quiet}
	for i := range 4 {
		records = append(records, worker("e"+strconv.Itoa(i), ""))
	}

	t.Run("a worse symptom arrives", func(t *testing.T) {
		r := listed(t, records...)
		r.Link(connection(), under(head, quiet), nil)
		got := everyPage(t, r, 2, func() {
			hot := worker("a-new", "")
			r.Publish(connection(), append(slices.Clone(records), hot), nil)
			r.Link(connection(), under(head, quiet, hot), nil)
		})
		assert.Contains(t, got, "node-7 +2")
	})
	t.Run("the worst symptom leaves", func(t *testing.T) {
		hot := worker("a-hot", "")
		r := listed(t, append(slices.Clone(records), hot)...)
		r.Link(connection(), under(head, hot, quiet), nil)
		got := everyPage(t, r, 2, func() { r.Publish(connection(), records, []string{hot.Key}) })
		assert.Len(t, slices.DeleteFunc(got, func(row string) bool { return row != "node-7 +2" && row != "node-7 +1" && row != "node-7" }), 1)
	})
	t.Run("a cause inside an owner", func(t *testing.T) {
		a, b, c, z, k := worker("w-a", "web"), worker("w-b", "web"), worker("w-c", "web"), worker("z", "zz"), worker("k", "zzz")
		r := listed(t, a, b, c, z, k)
		r.Link(connection(), under(b, z), nil)
		whole := everyPage(t, r, 500, nil)
		for limit := 1; limit < 4; limit++ {
			assert.Equal(t, whole, everyPage(t, r, limit, nil), "limit %d", limit)
		}
	})
}

// A group stands where the worst under it would, also under a cause that is less severe.
func TestACauseStandsWithTheWorstUnderIt(t *testing.T) {
	head, symptom, other := machine("node-7"), worker("a", ""), worker("m", "")
	head.Severity, symptom.Severity, other.Severity = severity.Info, severity.Fatal, severity.Error
	r := listed(t, head, symptom, other)
	r.Link(connection(), under(head, symptom), nil)
	assert.Equal(t, []string{"node-7 +1", "m"}, drawn(asked(t, r, all(), "", nil)))
}

func TestAThingIsFoundByItsOwnWords(t *testing.T) {
	a, b := worker("w-a", "web"), worker("w-b", "api")
	r := listed(t, a, b)
	r.Link(connection(), thing(under(a, a, b)), nil)
	for _, text := range []string{"db-password", "name:db", "is:root"} {
		assert.Equal(t, []string{"db-password"}, drawn(asked(t, r, all(), text, nil)), text)
	}
	assert.ElementsMatch(t, []string{"w-a ^db-password", "w-b ^db-password"}, drawn(asked(t, r, all(), "caused-by:db", nil)))
}

func TestAThingTheCallerDoesNotSeeGroupsNothing(t *testing.T) {
	a, b := worker("w-a", "web"), worker("w-b", "api")
	r := listed(t, a, b)
	r.Link(connection(), thing(under(a, a, b)), nil)
	access := all()
	access.Record = func(record *problems.Record) bool { return record.Subject.Kind != problems.SubjectNone }
	answer := asked(t, r, access, "", nil)
	assert.ElementsMatch(t, []string{"w-a", "w-b"}, drawn(answer))
	assert.NotContains(t, everyByte(answer), "db-password")
}

// An owner with parts under a cause and parts put away has a row for each, and each opens its own.
func TestAnOwnerRowOpensTheMembersThatItCounts(t *testing.T) {
	head, a, b, c := machine("node-7"), worker("w-a", "web"), worker("w-b", "web"), worker("w-c", "web")
	c.State = problems.StateSuppressed
	r := listed(t, head, a, b, c)
	r.Link(connection(), under(head, a, b), nil)
	answer := asked(t, r, all(), "", nil)
	require.Equal(t, []string{"node-7 +2", "w-c"}, drawn(answer))

	inside := asked(t, r, all(), "", within(answer.Folds[0].Group))
	require.Len(t, inside.Rows, 1)
	assert.Equal(t, 2, inside.Folds[0].Count)
	assert.Len(t, asked(t, r, all(), "", within(inside.Folds[0].Group)).Rows, 2)
	outside := asked(t, r, all(), "", func(q *Query) { q.Group, q.Fold = answer.Rows[1].Group, false })
	assert.Equal(t, []string{"w-c"}, drawn(outside))
}

// A part that nobody wants to see, or that the caller does not, keeps no other part out from under its cause.
func TestAPartThatIsNotShownKeepsNoneFromItsCause(t *testing.T) {
	head, a, b := machine("node-7"), worker("w-a", "web"), worker("w-b", "web")
	r := listed(t, head, a, b)
	r.Link(connection(), under(head, a), nil)
	require.NoError(t, r.Snooze(connection(), b.Key, time.Time{}))
	assert.Contains(t, drawn(asked(t, r, all(), "", nil)), "node-7 +1")

	require.NoError(t, r.Unsnooze(connection(), b.Key))
	access := all()
	access.Record = func(record *problems.Record) bool { return record.Key != b.Key }
	assert.Equal(t, []string{"node-7 +1"}, drawn(asked(t, r, access, "", nil)))
}

func TestALinkSaidAgainIsAsOldAsItWas(t *testing.T) {
	head, a := machine("node-7"), worker("a", "")
	r := listed(t, head, a)
	r.Link(connection(), under(head, a), nil)
	before := asked(t, r, all(), "", nil)
	links := under(head, a)
	links[0].Reason = "worded again"
	r.Link(connection(), links, nil)
	assert.Equal(t, []string{"node-7 +1"}, drawn(asked(t, r, all(), "", asOf(before.Revision))))
}

func TestTheLinksOfARemovedConnectionGo(t *testing.T) {
	head, a := machine("node-7"), worker("a", "")
	other := connection()
	other.Connection = "c2"
	r := listed(t, head, a)
	r.Link(other, under(head, a), nil)
	require.Equal(t, []string{"node-7 +1"}, drawn(asked(t, r, all(), "", nil)))
	require.NoError(t, r.Forget(other.Plugin, other.Connection))
	assert.ElementsMatch(t, []string{"node-7", "a"}, drawn(asked(t, r, all(), "", nil)))
}

func TestWhatIsDeletedWithAllUnderItLeavesAtOnce(t *testing.T) {
	issuer, certificate, secret := machine("issuer"), machine("certificate"), worker("secret", "")
	chain := append(under(issuer, certificate), under(certificate, secret)...)
	keys := []string{issuer.Key, certificate.Key, secret.Key}
	for _, gone := range [][]string{keys, {keys[2], keys[1], keys[0]}} {
		r := listed(t, issuer, certificate, secret)
		r.Link(connection(), chain, nil)
		r.Publish(connection(), nil, gone)
		assert.Empty(t, drawn(asked(t, r, all(), "", nil)), "%v", gone)
	}
	r := listed(t, issuer, certificate)
	r.Link(connection(), append(under(issuer, certificate), under(certificate, issuer)...), nil)
	r.Publish(connection(), nil, keys[:2])
	assert.Empty(t, drawn(asked(t, r, all(), "", nil)))
}

// What is under what leaves with it goes with it, whichever is looked at first.
func TestAChainThatIsCoolingLeavesTogether(t *testing.T) {
	for range 50 {
		synctest.Test(t, func(t *testing.T) {
			a, b, c := machine("a"), machine("b"), worker("c", "")
			r := listed(t, a, b, c)
			defer r.Close()
			r.Link(connection(), append(under(a, b), under(b, c)...), nil)
			r.Publish(connection(), []problems.Record{b, c}, nil)
			time.Sleep(30 * time.Second)
			r.Publish(connection(), nil, nil)
			time.Sleep(31 * time.Second)
			synctest.Wait()
			require.Empty(t, drawn(asked(t, r, all(), "", nil)))
		})
	}
}

func TestTwoThingsNeverShareAnID(t *testing.T) {
	of := func(conn, key string) problems.Thing {
		return problems.Thing{Key: key, TypeName: "T", Name: conn + "/" + key, Plugin: "p", Connection: conn}
	}
	x, y := of("c\x00x", "k"), of("c", "x\x00k")
	a, b, c, d := worker("a", ""), worker("b", ""), worker("c", ""), worker("d", "")
	r := listed(t, a, b, c, d)
	first, second := under(a, a, b), under(a, c, d)
	for i := range first {
		first[i].Thing, second[i].Thing = &x, &y
	}
	r.Link(connection(), append(first, second...), nil)
	answer := asked(t, r, all(), "", nil)
	require.Len(t, answer.Folds, 2)
	assert.NotEqual(t, answer.Folds[0].Group, answer.Folds[1].Group)
}

// world is a list that things happen to at random: records of three sources, and what each source links.
type world struct {
	random *rand.Rand
	r      *problems.Registry
	said   map[problems.Source][]problems.Record
	links  map[problems.Source][]problems.Link
	hidden map[string]bool
}

func sources() []problems.Source {
	return []problems.Source{
		{Name: "checks", Plugin: "p", Connection: "c1"}, {Name: "checks", Plugin: "p", Connection: "c2"}, {Name: "connections"},
	}
}

func newWorld(seed uint64) *world {
	w := &world{
		random: rand.New(rand.NewPCG(seed, 99)), r: problems.New(nil), said: map[problems.Source][]problems.Record{},
		links: map[problems.Source][]problems.Link{}, hidden: map[string]bool{},
	}
	for i := range 1 + w.random.IntN(12) {
		s := sources()[w.random.IntN(3)]
		w.said[s] = append(w.said[s], w.record(s, "k"+strconv.Itoa(i)))
	}
	for _, s := range sources() {
		w.r.Publish(s, w.said[s], nil)
	}
	return w
}

func unique(s problems.Source, key string) string {
	return key + string(rune('x'+slices.Index(sources(), s)))
}

func (w *world) record(s problems.Source, key string) problems.Record {
	key = unique(s, key)
	record := problems.Record{
		Key: key, Severity: severity.All()[3+w.random.IntN(3)], Label: "L", Title: key + " t", SourceName: "Src",
		TargetName: string(rune('a'+w.random.IntN(5))) + key,
		Labels:     map[string]string{"check": "x", "scope.namespace": "ns", "type": "pods"},
	}
	if owner := []string{"", "", "web", "api"}[w.random.IntN(4)]; owner != "" {
		record.Labels["owner"], record.Labels["ownerKind"] = owner, "K"
	}
	record.Stale = w.random.IntN(7) == 0
	if w.random.IntN(8) == 0 {
		record.State = problems.StateSuppressed
	}
	return record
}

func (w *world) any() problems.Ref {
	var every []problems.Ref
	for _, s := range sources() {
		for _, record := range w.said[s] {
			every = append(every, problems.Ref{Source: s, Key: record.Key})
		}
	}
	if len(every) == 0 {
		return problems.Ref{}
	}
	return every[w.random.IntN(len(every))]
}

func (w *world) link() problems.Link {
	link := problems.Link{To: w.any(), From: w.any(), Kind: problems.LinkCauses}
	if w.random.IntN(3) == 0 {
		key := "t" + strconv.Itoa(w.random.IntN(2))
		link.Thing = &problems.Thing{Key: key, TypeName: "Secret", Name: "thing", Plugin: "p", Connection: "c1"}
	}
	return link
}

// begin links what there is before the list is first read.
func (w *world) begin() {
	for _, s := range sources() {
		for range w.random.IntN(8) {
			w.links[s] = append(w.links[s], w.link())
		}
		w.r.Link(s, w.links[s], nil)
	}
}

// grow only adds: a record that was not there, or links beside those that were said.
func (w *world) grow(i int) {
	s := sources()[w.random.IntN(3)]
	if w.random.IntN(2) == 0 {
		w.said[s] = append(slices.Clone(w.said[s]), w.record(s, "n"+strconv.Itoa(i)))
		w.r.Publish(s, w.said[s], nil)
		return
	}
	for range 1 + w.random.IntN(4) {
		w.links[s] = append(slices.Clone(w.links[s]), w.link())
	}
	w.r.Link(s, w.links[s], nil)
}

// step is anything that happens: links are replaced, records change and leave, and people put them away.
func (w *world) step() {
	s := sources()[w.random.IntN(3)]
	switch w.random.IntN(10) {
	case 0, 1, 2:
		w.links[s] = nil
		for range w.random.IntN(12) {
			link := w.link()
			link.Weak, link.Kind = w.random.IntN(7) == 0, []problems.LinkKind{problems.LinkCauses, problems.LinkPartOf}[w.random.IntN(2)]
			w.links[s] = append(w.links[s], link)
		}
		w.r.Link(s, w.links[s], nil)
	case 3, 4:
		if len(w.said[s]) == 0 {
			return
		}
		i := w.random.IntN(len(w.said[s]))
		var gone []string
		if w.random.IntN(2) == 0 {
			gone = []string{w.said[s][i].Key}
		}
		w.said[s] = slices.Delete(slices.Clone(w.said[s]), i, i+1)
		w.r.Publish(s, w.said[s], gone)
	case 5, 6:
		record := w.record(s, "k"+strconv.Itoa(w.random.IntN(14)))
		w.said[s] = append(slices.DeleteFunc(slices.Clone(w.said[s]), func(r problems.Record) bool { return r.Key == record.Key }), record)
		w.r.Publish(s, w.said[s], nil)
	case 7:
		ref := w.any()
		_ = w.r.Snooze(ref.Source, ref.Key, time.Time{})
	case 8:
		ref := w.any()
		_ = w.r.Unsnooze(ref.Source, ref.Key)
	case 9:
		w.hidden[w.any().Key] = w.random.IntN(2) == 0
	}
}

func (w *world) access() Access {
	access := all()
	access.Record = func(record *problems.Record) bool { return !w.hidden[record.Key] }
	return access
}

func (w *world) search(t *testing.T, snapshot problems.Snapshot, change func(*Query), cursor string, limit int) Answer {
	t.Helper()
	q, err := Parse(standing, now, time.UTC)
	require.NoError(t, err)
	q.Causes = true
	change(&q)
	answer, err := Search(snapshot, w.access(), q, cursor, limit)
	require.NoError(t, err)
	return answer
}

// names are what a row is known by: its record, and as the folded row of an owner the owner too.
func names(answer Answer, i int, folded bool) []string {
	row, fold := answer.Rows[i], answer.Folds[i]
	if fold.Thing != nil {
		return []string{"thing " + row.Key}
	}
	out := []string{row.Key}
	if folded && row.Group != "" && fold.Under == 0 {
		out = append(out, fmt.Sprint("owner ", row.Group, isUnsure(row)))
	}
	return out
}

func shareOne(a, b []string) bool {
	return slices.ContainsFunc(a, func(one string) bool { return slices.Contains(b, one) })
}

const randomRuns = 1500

func TestWhatIsOnScreenStaysWhereItIs(t *testing.T) {
	for _, folded := range []bool{false, true} {
		for seed := range uint64(randomRuns) {
			w := newWorld(seed)
			w.begin()
			first := w.r.Snapshot()
			onScreen := func(q *Query) { q.Fold, q.AsOf = folded, first.Revision }
			before := w.search(t, first, onScreen, "", 500)
			w.grow(0)
			w.grow(1)
			after := w.search(t, w.r.Snapshot(), onScreen, "", 500)
			at := 0
			for i := range before.Rows {
				for at < len(after.Rows) && !shareOne(names(before, i, folded), names(after, at, folded)) {
					at++
				}
				require.Less(t, at, len(after.Rows), "seed %d fold=%v: %v became %v", seed, folded, drawn(before), drawn(after))
				at++
			}
			w.r.Close()
		}
	}
}

func TestPagesGiveEveryRowOnceWhileTheListGrows(t *testing.T) {
	for _, folded := range []bool{false, true} {
		for seed := range uint64(randomRuns) {
			w := newWorld(seed)
			w.begin()
			view := func(q *Query) { q.Fold = folded }
			start := w.search(t, w.r.Snapshot(), view, "", 500)
			limit := 1 + w.random.IntN(3)
			given, rows := w.pages(t, view, folded, limit, seed)
			for i := range start.Rows {
				of := names(start, i, folded)
				require.True(t, slices.ContainsFunc(of, func(name string) bool { return given[name] }),
					"seed %d fold=%v: %v is on no page", seed, folded, of)
			}
			for name, times := range rows {
				require.Equal(t, 1, times, "seed %d fold=%v: %s", seed, folded, name)
			}
			w.r.Close()
		}
	}
}

// pages reads a list page after page while things are added to it: the names that were given, and how often each row
// was.
func (w *world) pages(t *testing.T, view func(*Query), folded bool, limit int, seed uint64) (map[string]bool, map[string]int) {
	t.Helper()
	given, rows := map[string]bool{}, map[string]int{}
	for cursor, page := "", 0; ; page++ {
		require.Less(t, page, 200, "seed %d", seed)
		answer := w.search(t, w.r.Snapshot(), view, cursor, limit)
		for i := range answer.Rows {
			of := names(answer, i, folded)
			rows[of[len(of)-1]]++
			for _, name := range of {
				given[name] = true
			}
		}
		if cursor = answer.Cursor; cursor == "" {
			return given, rows
		}
		if page < 3 && w.random.IntN(2) == 0 {
			w.grow(page)
		}
	}
}

// Every problem that is asked for is a row or is opened under one, each cause opens what its row counts, and pages add
// up to the whole, now and as of an earlier revision.
func TestNothingIsHiddenWhateverHappens(t *testing.T) {
	for seed := range uint64(randomRuns) {
		w := newWorld(seed)
		for range 1 + w.random.IntN(5) {
			w.step()
		}
		earlier := w.r.Snapshot().Revision
		for range 1 + w.random.IntN(5) {
			w.step()
		}
		snapshot := w.r.Snapshot()
		for _, revision := range []uint64{0, earlier} {
			for _, folded := range []bool{false, true} {
				view := func(q *Query) { q.Fold, q.AsOf = folded, revision }
				answer := w.search(t, snapshot, view, "", 500)
				w.opensAll(t, snapshot, answer, view, seed)
				paged := []string{}
				for cursor, limit := "", 1+w.random.IntN(3); ; {
					page := w.search(t, snapshot, view, cursor, limit)
					paged = append(paged, drawn(page)...)
					if cursor = page.Cursor; cursor == "" {
						break
					}
				}
				require.Equal(t, drawn(answer), paged, "seed %d asOf=%d fold=%v", seed, revision, folded)
			}
		}
		w.r.Close()
	}
}

func (w *world) opensAll(t *testing.T, snapshot problems.Snapshot, answer Answer, view func(*Query), seed uint64) {
	t.Helper()
	there := map[string]bool{}
	open := func(group string) []*problems.Record {
		return w.search(t, snapshot, func(q *Query) { view(q); q.Fold, q.Group = false, group }, "", 500).Rows
	}
	for i, row := range answer.Rows {
		fold := answer.Folds[i]
		there[row.Key] = true
		if fold.Count > 1 {
			for _, member := range open(cmp.Or(fold.Group, row.Group)) {
				there[member.Key] = true
			}
		}
		if fold.Under > 0 {
			members := open(fold.Group)
			require.Len(t, members, fold.Under, "seed %d: %v", seed, drawn(answer))
			for _, member := range members {
				there[member.Key] = true
			}
		}
	}
	for _, record := range snapshot.Records {
		asked := w.access().Record(record) && record.State != problems.StateSnoozed && record.State != problems.StateSuppressed
		require.True(t, !asked || there[record.Key], "seed %d: %s is nowhere in %v", seed, record.Key, drawn(answer))
	}
}

// Sixteen causes of one problem are held, and no seventeenth.
func TestACauseTooManyIsNotHeld(t *testing.T) {
	symptom := worker("sym", "")
	records := []problems.Record{symptom}
	var links []problems.Link
	for i := range 17 {
		head := machine(fmt.Sprintf("m%02d", i))
		records = append(records, head)
		link := under(head, symptom)
		link[0].Weak = true
		links = append(links, link...)
	}
	r := listed(t, records...)
	r.Link(connection(), links, nil)
	assert.Contains(t, drawn(asked(t, r, all(), "caused-by:m00", nil)), "sym ^m00")
	assert.Empty(t, drawn(asked(t, r, all(), "caused-by:m16", nil)))
}

func TestALinkBackToACauseOnScreenMakesNoCircle(t *testing.T) {
	head := machine("node-7")
	r := listed(t, head)
	before := asked(t, r, all(), "", nil)
	born := worker("a", "")
	r.Publish(connection(), []problems.Record{head, born}, nil)
	r.Link(connection(), append(under(head, born), under(born, head)...), nil)
	// The head keeps its row and names what now causes it too.
	assert.Equal(t, []string{"node-7 +1 ^a"}, drawn(asked(t, r, all(), "", asOf(before.Revision))))
}

// An owner that stays out of its cause takes that cause from under it, which ends what made another owner whole.
func TestAnOwnerIsNeverPartedByWhatAnotherOneKeepsOut(t *testing.T) {
	head := machine("node-7")
	x, y := worker("x", "one"), worker("y", "one")
	s, other := worker("s", "two"), worker("t", "two")
	r := listed(t, head, x, y, s, other)
	r.Link(connection(), append(under(head, x), under(y, s)...), nil)
	answer := asked(t, r, all(), "", nil)
	assert.Zero(t, answer.UnderTotal, "%v", drawn(answer))
}

func TestTheChoiceBetweenTwoThingsHoldsWhenAnotherSourceNamesOne(t *testing.T) {
	a, b := worker("w-a", "web"), worker("w-b", "api")
	named := func(key string) []problems.Link {
		links := under(a, a, b)
		for i := range links {
			links[i].Thing = &problems.Thing{Key: key, TypeName: "Secret", Name: key, Plugin: "p", Connection: "c1"}
		}
		return links
	}
	later, earlier := problems.Source{Name: "connections"}, connection()
	r := listed(t, a, b)
	r.Link(later, append(named("first"), named("second")...), nil)
	require.Equal(t, []string{"first +2"}, drawn(asked(t, r, all(), "", nil)))
	r.Link(earlier, named("second"), nil)
	assert.Equal(t, []string{"first +2"}, drawn(asked(t, r, all(), "", nil)))
}

// A symptom with two causes goes under the second when the first is put away: that one comes to stand before where the
// page before ended, and is listed all the same.
func TestASecondCauseIsOnAPage(t *testing.T) {
	one, two := machine("node-1"), machine("node-2")
	one.Severity, two.Severity = severity.Error, severity.Warning
	hot, own1, own2 := worker("pod-hot", ""), worker("pod-1", ""), worker("pod-2", "")
	hot.Severity, own1.Severity, own2.Severity = severity.Fatal, severity.Warning, severity.Warning
	r := listed(t, one, two, hot, own1, own2, worker("x1", ""), worker("x2", ""))
	r.Link(connection(), append(under(one, hot, own1), under(two, hot, own2)...), nil)
	got := everyPage(t, r, 2, func() { require.NoError(t, r.Snooze(connection(), one.Key, time.Time{})) })
	assert.Contains(t, got, "node-2 +2")
}

// A cause that was missed and takes the last place of a page sends the next page back to none of the rows before it.
func TestAMissedCauseAtTheEndOfAPageRepeatsNothing(t *testing.T) {
	of := func(name string, level severity.Severity) problems.Record {
		out := worker(name, "")
		out.Severity, out.Stale = level, true
		return out
	}
	var records []problems.Record
	for i := range 7 {
		records = append(records, of("s"+strconv.Itoa(i), severity.Fatal))
	}
	records = append(records, of("q1", severity.Info), of("q2", severity.Info), of("q3", severity.Info))
	for limit := 2; limit < 8; limit++ {
		r := listed(t, records...)
		got := everyPage(t, r, limit, func() {
			a, b := worker("late-a", ""), worker("late-b", "")
			a.Severity, b.Severity = severity.Warning, severity.Warning
			r.Publish(connection(), append(slices.Clone(records), a, b), nil)
			r.Link(connection(), thing(under(a, a, b)), nil)
		})
		seen := map[string]bool{}
		for _, row := range got {
			assert.False(t, seen[row], "limit %d: %s twice in %v", limit, row, got)
			seen[row] = true
		}
	}
}

func TestAThingThatIsNewToTheListOnScreenIsARowOfIt(t *testing.T) {
	a, b := worker("w-a", "web"), worker("w-b", "api")
	r := listed(t, a, b)
	before := asked(t, r, all(), standing, nil)
	r.Link(connection(), thing(under(a, a, b)), nil)
	assert.Contains(t, drawn(asked(t, r, all(), standing, asOf(before.Revision))), "db-password +2")
}

func TestAMemberThatJoinsAGivenOwnerRowIsNotGivenAgain(t *testing.T) {
	a, b, z := worker("w-a", "web"), worker("w-b", "web"), worker("z", "zz")
	r := listed(t, a, b, z)
	got := everyPage(t, r, 1, func() {
		r.Publish(connection(), []problems.Record{a, b, worker("w-c", "web"), z}, nil)
	})
	assert.Equal(t, []string{"w-a x2", "z"}, got)
}

func TestAnOwnerRowDoesNotOpenThePartThatHeadsACause(t *testing.T) {
	a, b, x := worker("w-a", "web"), worker("w-b", "web"), worker("x", "api")
	r := listed(t, a, b, x)
	r.Link(connection(), under(a, x), nil)
	group := ""
	for _, record := range r.Snapshot().Records {
		if record.Key == a.Key {
			group = record.Group
		}
	}
	opened := asked(t, r, all(), standing, func(q *Query) { q.Group, q.Fold = group, false })
	assert.Equal(t, []string{"w-b"}, drawn(opened))
}

func TestAThingWithNothingEvaluatedUnderItCountsAsUnsure(t *testing.T) {
	a, b := worker("w-a", "web"), worker("w-b", "api")
	a.Stale, b.Stale = true, true
	r := listed(t, a, b)
	r.Link(connection(), thing(under(a, a, b)), nil)
	answer := asked(t, r, all(), standing, nil)
	assert.Equal(t, [2]int{1, 1}, [2]int{answer.Total, answer.Unsure}, "%v", drawn(answer))
}

func TestALinkThatBecomesSureMovesNoRow(t *testing.T) {
	head, a := machine("node-7"), worker("a", "")
	r := listed(t, head, a)
	links := under(head, a)
	links[0].Weak = true
	r.Link(connection(), links, nil)
	before := asked(t, r, all(), standing, nil)
	r.Link(connection(), under(head, a), nil)
	assert.Contains(t, drawn(asked(t, r, all(), standing, asOf(before.Revision))), "a ^node-7")
}
