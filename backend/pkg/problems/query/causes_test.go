package query

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

func connection() problems.Source {
	return problems.Source{Name: "checks", Plugin: "fixture-plugin", Connection: "c1"}
}

// machine is a problem of a thing that others run on.
func machine(name string) problems.Record {
	return problems.Record{
		Key: name, Severity: severity.Fatal, Label: "Machine is not ready", Title: name + " is not ready.", SourceName: "Fixture", TargetName: name,
		Subject: problems.Subject{Kind: problems.SubjectResource, Plugin: "fixture-plugin", Connection: "c1", AddressKey: name},
		Labels:  map[string]string{"check": "machine", "type": "machines"},
	}
}

func worker(name, owner string) problems.Record { return pod(name, owner, "pull", "c1", "shop") }

func ref(record problems.Record) problems.Ref {
	return problems.Ref{Source: connection(), Key: record.Key}
}

// under says that each of the symptoms is caused by the head.
func under(head problems.Record, symptoms ...problems.Record) []problems.Link {
	out := make([]problems.Link, len(symptoms))
	for i := range symptoms {
		out[i] = problems.Link{To: ref(symptoms[i]), From: ref(head), Kind: problems.LinkCauses, Reason: "it runs on it"}
	}
	return out
}

// listed publishes records of one connection into a new list.
func listed(t testing.TB, records ...problems.Record) *problems.Registry {
	t.Helper()
	r := problems.New(nil)
	t.Cleanup(r.Close)
	r.Publish(connection(), records, nil)
	return r
}

func asked(t testing.TB, r *problems.Registry, access Access, text string, change func(*Query)) Answer {
	t.Helper()
	q, err := Parse(text, time.Now(), time.UTC)
	require.NoError(t, err)
	q.Fold = true
	if change != nil {
		change(&q)
	}
	answer, err := Search(r.Snapshot(), access, q, "", 500)
	require.NoError(t, err)
	return answer
}

// drawn is each row as "target", with "xN" for a folded one, "+N" for a cause and "^name" for the cause it names.
func drawn(answer Answer) []string {
	out := make([]string, len(answer.Rows))
	for i, row := range answer.Rows {
		out[i] = row.TargetName
		fold := answer.Folds[i]
		if fold.Count > 1 {
			out[i] += " x" + strconv.Itoa(fold.Count)
		}
		if fold.Under > 0 {
			out[i] += " +" + strconv.Itoa(fold.Under)
		}
		if fold.Cause != nil {
			out[i] += " ^" + fold.Cause.Head.TargetName
		}
	}
	return out
}

func within(group string) func(*Query) { return func(q *Query) { q.Group = group } }

func TestALostMachineAndItsHundredProblemsAreOneRow(t *testing.T) {
	head := machine("node-7")
	var symptoms []problems.Record
	for i := range 100 {
		symptoms = append(symptoms, worker("w"+strconv.Itoa(i), "o"+strconv.Itoa(i%40)))
	}
	r := listed(t, append([]problems.Record{head}, symptoms...)...)
	r.Link(connection(), under(head, symptoms...), nil)

	answer := asked(t, r, all(), "", nil)
	require.Equal(t, []string{"node-7 +100"}, drawn(answer))
	assert.Equal(t, 1, answer.Open)
	assert.Equal(t, 1, answer.Total)
	assert.Equal(t, 100, answer.UnderTotal)
	// A chip lists problems, so it counts every one.
	assert.Equal(t, []Count{{"error", 100}, {"fatal", 1}}, []Count{answer.Facets.Severity[1], answer.Facets.Severity[0]})

	// Under the cause the problems are folded by owner, and each of those opens once more.
	inside := asked(t, r, all(), "", within(answer.Folds[0].Group))
	require.Len(t, inside.Rows, 40)
	sum := 0
	for _, fold := range inside.Folds {
		sum += fold.Count
		require.NotNil(t, fold.Cause)
	}
	assert.Equal(t, 100, sum)
	owner := asked(t, r, all(), "", func(q *Query) { q.Group, q.Fold = inside.Rows[0].Group, false })
	assert.Len(t, owner.Rows, inside.Folds[0].Count)
	// Each is found by search: the cause does not match, so it stands alone.
	assert.Equal(t, []string{"w17 ^node-7"}, drawn(asked(t, r, all(), "w17", nil)))
}

func TestProblemsInACircleAreRowsOfTheirOwn(t *testing.T) {
	a, b := machine("a"), machine("b")
	r := listed(t, a, b)
	r.Link(connection(), append(under(a, b), under(b, a)...), nil)
	answer := asked(t, r, all(), "", nil)
	assert.Equal(t, []string{"a ^b", "b ^a"}, drawn(answer))
	assert.Equal(t, 2, answer.Open)
	assert.Zero(t, answer.UnderTotal)
}

func TestACauseThatIsNotListedGroupsNothing(t *testing.T) {
	head := machine("node-7-hidden")
	symptoms := []problems.Record{worker("w1", ""), worker("w2", "")}
	rows := []string{"w1", "w2"}
	stand := func(t *testing.T, change func(*problems.Registry, *problems.Record)) *problems.Registry {
		t.Helper()
		changed := head
		r := listed(t, append([]problems.Record{head}, symptoms...)...)
		r.Link(connection(), under(head, symptoms...), nil)
		change(r, &changed)
		r.Publish(connection(), append([]problems.Record{changed}, symptoms...), nil)
		return r
	}
	targets := func(answer Answer) []string {
		var out []string
		for i, row := range answer.Rows {
			require.Zero(t, answer.Folds[i].Under)
			out = append(out, row.TargetName)
		}
		return out
	}
	t.Run("snoozed", func(t *testing.T) {
		r := stand(t, func(r *problems.Registry, record *problems.Record) {
			require.NoError(t, r.Snooze(connection(), record.Key, time.Time{}))
		})
		answer := asked(t, r, all(), "-is:snoozed -is:suppressed", nil)
		assert.Equal(t, rows, targets(answer))
		assert.Equal(t, 2, answer.Open)
	})
	t.Run("suppressed", func(t *testing.T) {
		r := stand(t, func(_ *problems.Registry, record *problems.Record) { record.State = problems.StateSuppressed })
		answer := asked(t, r, all(), "-is:snoozed -is:suppressed", nil)
		assert.Equal(t, rows, targets(answer))
		assert.Equal(t, 2, answer.Open)
	})
	t.Run("not the caller's to see", func(t *testing.T) {
		r := stand(t, func(*problems.Registry, *problems.Record) {})
		access := all()
		access.Record = func(record *problems.Record) bool { return record.Key != head.Key }
		for _, text := range []string{"", "is:symptom", "caused-by:hidden", "is:root"} {
			answer := asked(t, r, access, text, nil)
			encoded := everyByte(answer)
			assert.NotContains(t, encoded, "hidden", text)
			assert.NotContains(t, encoded, "it runs on it", text)
			if text == "" {
				assert.Equal(t, rows, targets(answer))
				assert.Equal(t, 2, answer.Open)
			} else {
				assert.Empty(t, answer.Rows, text)
			}
		}
	})
	t.Run("not asked for", func(t *testing.T) {
		r := stand(t, func(*problems.Registry, *problems.Record) {})
		assert.Equal(t, []string{"w1 ^node-7-hidden", "w2 ^node-7-hidden"}, drawn(asked(t, r, all(), "name:w", nil)))
	})
}

// everyByte is every text that an answer holds, what its pointers point to among them.
func everyByte(answer Answer) string {
	var out strings.Builder
	fmt.Fprintf(&out, "%+v %+v", answer.Facets, answer.Cursor)
	for i, row := range answer.Rows {
		fold := answer.Folds[i]
		fmt.Fprintf(&out, " %+v %+v", *row, fold)
		if fold.Cause != nil {
			fmt.Fprintf(&out, " %+v %+v", *fold.Cause, *fold.Cause.Head)
		}
		if fold.Thing != nil {
			fmt.Fprintf(&out, " %+v", *fold.Thing)
		}
	}
	return out.String()
}

func TestAStaleCauseKeepsItsPlaceAndItsGroup(t *testing.T) {
	head, symptom, other := machine("node-7"), worker("w1", ""), machine("zed")
	r := listed(t, head, symptom, other)
	r.Link(connection(), under(head, symptom), nil)
	before := asked(t, r, all(), "", nil)
	require.Equal(t, []string{"node-7 +1", "zed"}, drawn(before))

	head.Stale = true
	r.Publish(connection(), []problems.Record{head, symptom, other}, nil)
	stale := asked(t, r, all(), "", nil)
	require.Equal(t, []string{"node-7 +1", "zed"}, drawn(stale))
	assert.Equal(t, before.Folds[0].Group, stale.Folds[0].Group)
	assert.Zero(t, stale.Unsure)
	assert.Equal(t, 2, stale.Open)

	// Only where everything under it is unsure too does the group move.
	symptom.Stale = true
	r.Publish(connection(), []problems.Record{head, symptom, other}, nil)
	unsure := asked(t, r, all(), "", nil)
	require.Equal(t, []string{"zed", "node-7 +1"}, drawn(unsure))
	assert.Equal(t, 1, unsure.Unsure)
	assert.Equal(t, 1, unsure.Open)
}

func TestAnOwnerGoesUnderACauseWhenAllItsPartsDo(t *testing.T) {
	head := machine("node-7")
	a, b, c := worker("w-a", "web"), worker("w-b", "web"), worker("w-c", "web")
	r := listed(t, head, a, b, c)
	r.Link(connection(), under(head, a, b, c), nil)
	whole := asked(t, r, all(), "", nil)
	require.Equal(t, []string{"node-7 +3"}, drawn(whole))
	assert.Equal(t, []string{"w-a x3 ^node-7"}, drawn(asked(t, r, all(), "", within(whole.Folds[0].Group))))

	r.Link(connection(), under(head, a, b), nil)
	part := asked(t, r, all(), "", nil)
	// One part outside, and the owner stays its own row, which names no cause that not every part has.
	assert.Equal(t, []string{"node-7", "w-a x3"}, drawn(part))
	assert.Zero(t, part.UnderTotal)
	assert.Equal(t, 4, part.Open, "an owner fold with no cause counts as it did")
}

func TestACauseThatComesLateMovesNoRow(t *testing.T) {
	head := machine("node-9")
	x, y := worker("a-first", ""), worker("m-second", "")
	other := worker("z-last", "")
	r := listed(t, x, y, other)
	before := asked(t, r, all(), "", nil)
	require.Equal(t, []string{"a-first", "m-second", "z-last"}, drawn(before))
	asOf := func(q *Query) { q.AsOf = before.Revision }

	r.Publish(connection(), []problems.Record{head, x, y, other}, nil)
	r.Link(connection(), under(head, x, y), nil)
	late := asked(t, r, all(), "", asOf)
	// The cause is a new row with its count, and no other row moved.
	require.Equal(t, []string{"node-9 +2", "a-first ^node-9", "m-second ^node-9", "z-last"}, drawn(late))
	assert.Equal(t, 2, late.Open, "the tab is right at once")
	assert.Equal(t, 2, late.Total)

	// What was not on screen yet goes to its place at once.
	born := worker("b-born", "")
	r.Publish(connection(), []problems.Record{head, x, y, other, born}, nil)
	r.Link(connection(), under(head, x, y, born), nil)
	assert.Equal(t, []string{"node-9 +3", "a-first ^node-9", "m-second ^node-9", "z-last"}, drawn(asked(t, r, all(), "", asOf)))

	// An act asks for the list as it is now.
	assert.Equal(t, []string{"node-9 +3", "z-last"}, drawn(asked(t, r, all(), "", nil)))
}

func TestPagesGiveEachRowOnceWhileAGroupForms(t *testing.T) {
	var records []problems.Record
	for i := range 1200 {
		records = append(records, worker(fmt.Sprintf("w%04d", i), ""))
	}
	for i := range 6 {
		records = append(records, worker(fmt.Sprintf("x%04d", i), "owner"))
	}
	r := listed(t, records...)
	q, err := Parse("", time.Now(), time.UTC)
	require.NoError(t, err)
	q.Fold = true
	seen := map[string]int{}
	cursor := ""
	for page := 0; ; page++ {
		answer, failed := Search(r.Snapshot(), all(), q, cursor, 500)
		require.NoError(t, failed)
		for _, row := range answer.Rows {
			seen[row.TargetName]++
		}
		if cursor = answer.Cursor; cursor == "" {
			break
		}
		if page == 0 {
			head := machine("node-7")
			records = append(records, head)
			r.Publish(connection(), records, nil)
			// Rows that were given and rows that were not.
			r.Link(connection(), under(head, records[10], records[11], records[900], records[1100]), nil)
		}
	}
	for i := range 1200 {
		assert.Equal(t, 1, seen[fmt.Sprintf("w%04d", i)], "w%04d", i)
	}
	assert.Equal(t, 1, seen["x0000"])
}

func TestWhatIsProbableIsNamedAndNeverFolds(t *testing.T) {
	head, symptom := machine("node-7"), worker("w1", "")
	r := listed(t, head, symptom)
	links := under(head, symptom)
	links[0].Weak = true
	r.Link(connection(), links, nil)
	answer := asked(t, r, all(), "", nil)
	require.Equal(t, []string{"node-7", "w1 ^node-7"}, drawn(answer))
	assert.True(t, answer.Folds[1].Cause.Weak)
	assert.Equal(t, 2, answer.Open)
	assert.Empty(t, asked(t, r, all(), "is:symptom", nil).Rows)
}

func TestOneCauseIsDrawnForAProblemWithTwo(t *testing.T) {
	cause, owner, symptom := machine("node-7"), machine("web"), worker("w1", "")
	owner.Severity, cause.Severity = severity.Fatal, severity.Info
	r := listed(t, cause, owner, symptom)
	r.Link(connection(), []problems.Link{
		{To: ref(symptom), From: ref(owner), Kind: problems.LinkPartOf},
		{To: ref(symptom), From: ref(cause), Kind: problems.LinkCauses},
	}, nil)
	// A cause comes before an owner, however severe.
	assert.Equal(t, []string{"web", "node-7 +1"}, drawn(asked(t, r, all(), "", nil)))

	// Then the more severe of two causes; a chain is flat, under the top.
	r.Link(connection(), append(under(owner, symptom, cause), under(cause, symptom)...), nil)
	assert.Equal(t, []string{"web +2"}, drawn(asked(t, r, all(), "", nil)))
}

func thing(links []problems.Link) []problems.Link {
	missing := problems.Thing{
		Key: "c1/shop/db-password", TypeName: "Setting", Name: "db-password", State: "missing", Plugin: "fixture-plugin", Connection: "c1",
	}
	for i := range links {
		links[i].Thing, links[i].From = &missing, problems.Ref{}
	}
	return links
}

func TestACauseThatIsNoProblemHeadsTwoRowsOrMore(t *testing.T) {
	a, b, c := worker("w-a", "web"), worker("w-b", "web"), worker("w-c", "api")
	r := listed(t, a, b, c)
	// One row says it already.
	r.Link(connection(), thing(under(a, a, b)), nil)
	require.Equal(t, []string{"w-c", "w-a x2"}, drawn(asked(t, r, all(), "", nil)))

	r.Link(connection(), thing(under(a, a, b, c)), nil)
	answer := asked(t, r, all(), "", nil)
	require.Equal(t, []string{"db-password +3"}, drawn(answer))
	require.NotNil(t, answer.Folds[0].Thing)
	assert.Equal(t, "missing", answer.Folds[0].Thing.State)
	assert.Equal(t, severity.Error, answer.Rows[0].Severity)
	assert.Equal(t, 1, answer.Open)
	assert.Equal(t, 1, answer.Total)
	assert.Equal(t, 3, answer.UnderTotal)
	assert.Equal(t, []string{"w-c ^db-password", "w-a x2 ^db-password"}, drawn(asked(t, r, all(), "", within(answer.Folds[0].Group))))
	// A search that does not match the thing lists what is under it.
	assert.Equal(t, []string{"w-c ^db-password"}, drawn(asked(t, r, all(), "w-c", nil)))
}

// One part of an owner outside, and the owner is its own row: a thing that is then left with one row is no cause, and
// what names it goes where its next cause is.
func TestAThingLeftWithOneRowGroupsNothing(t *testing.T) {
	head, a, b, single := machine("node-7"), worker("w-a", "web"), worker("w-b", "web"), worker("w-c", "api")
	r := listed(t, head, a, b, single)
	links := append(thing(under(head, a, single)), under(head, single)...)
	links[len(links)-1].Kind = problems.LinkPartOf
	r.Link(connection(), links, nil)
	assert.Equal(t, []string{"node-7 +1", "w-a x2"}, drawn(asked(t, r, all(), "", nil)))
}

func TestTheWordsOfCauses(t *testing.T) {
	top, middle, bottom, lone := machine("node-7"), machine("middle"), worker("w1", ""), worker("lone", "")
	r := listed(t, top, middle, bottom, lone)
	r.Link(connection(), append(under(top, middle), under(middle, bottom)...), nil)
	for text, want := range map[string][]string{
		"is:root": {"node-7"},
		// The top is not asked for, so what it causes heads what that one causes in turn, and names it.
		"is:symptom":        {"middle +1 ^node-7"},
		"-is:symptom":       {"node-7", "lone"},
		"caused-by:node-7":  {"middle +1 ^node-7"},
		"caused-by:MIDD":    {"w1 ^middle"},
		"-caused-by:node":   {"node-7", "lone"},
		"is:symptom middle": {"middle ^node-7"},
	} {
		assert.ElementsMatch(t, want, drawn(asked(t, r, all(), text, nil)), text)
	}
}

func TestACauseThatIsDeletedHeadsItsGroupForAMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		head, going, staying := machine("node-7"), worker("w-going", ""), worker("w-staying", "")
		r := listed(t, head, going, staying)
		r.Link(connection(), under(head, going, staying), nil)
		r.Publish(connection(), []problems.Record{going, staying}, []string{head.Key})
		// The source that linked says the link no longer: the group holds while its cause is shown.
		r.Link(connection(), nil, nil)
		held := asked(t, r, all(), "", nil)
		require.Equal(t, []string{"node-7 +2"}, drawn(held))
		assert.Equal(t, problems.StateResolving, held.Rows[0].State)

		// One that ends meanwhile leaves with the cause.
		time.Sleep(30 * time.Second)
		r.Publish(connection(), []problems.Record{staying}, nil)
		require.Equal(t, []string{"node-7 +2"}, drawn(asked(t, r, all(), "", nil)))
		time.Sleep(31 * time.Second)
		synctest.Wait()
		assert.Equal(t, []string{"w-staying"}, drawn(asked(t, r, all(), "", nil)))
		resolved, _ := r.Resolved(time.Time{})
		require.Len(t, resolved, 1, "what was deleted did not resolve")
		assert.Equal(t, going.Key, resolved[0].Record.Key)
	})
}

func TestADeletedProblemWithNothingUnderItLeavesAtOnce(t *testing.T) {
	head, symptom := machine("node-7"), worker("w1", "")
	r := listed(t, head, symptom)
	r.Link(connection(), under(head, symptom), nil)
	r.Publish(connection(), nil, []string{head.Key, symptom.Key})
	assert.Empty(t, r.Snapshot().Records)
}

// happening is a random list: what was published and linked, what one record of it the caller does not see, and what
// is searched.
type happening struct {
	records []problems.Record
	links   []problems.Link
	hidden  string
	text    string
}

func happen(random *rand.Rand) happening {
	owners := []string{"", "", "web", "api"}
	out := happening{records: make([]problems.Record, 2+random.IntN(12)), links: nil, hidden: "", text: ""}
	for i := range out.records {
		out.records[i] = worker("w"+strconv.Itoa(i), owners[random.IntN(len(owners))])
		out.records[i].Severity = severity.All()[3+random.IntN(3)]
		out.records[i].Stale = random.IntN(8) == 0
		if random.IntN(8) == 0 {
			out.records[i].State = problems.StateSuppressed
		}
	}
	one := func() problems.Record { return out.records[random.IntN(len(out.records))] }
	for range random.IntN(16) {
		link := under(one(), one())
		switch random.IntN(8) {
		case 0:
			link[0].Weak = true
		case 1:
			link[0].Kind = problems.LinkPartOf
		case 2:
			link = thing(link)
		case 3:
			link[0].From.Key = "not listed"
		}
		out.links = append(out.links, link...)
	}
	if random.IntN(3) == 0 {
		out.hidden = one().Key
	}
	out.text = []string{"", "", "-is:suppressed", "severity:>=error", "is:symptom", "name:w1"}[random.IntN(6)]
	return out
}

func (h *happening) access() Access {
	access := all()
	access.Record = func(record *problems.Record) bool { return record.Key != h.hidden }
	return access
}

// everywhere counts how often each record is in a search: as a row, or under one that is a cause.
func everywhere(t *testing.T, r *problems.Registry, access Access, text string, answer Answer) map[string]int {
	t.Helper()
	seen := map[string]int{}
	under := 0
	for i, row := range answer.Rows {
		fold := answer.Folds[i]
		if fold.Thing == nil {
			seen[row.Key]++
		}
		if fold.Under == 0 {
			continue
		}
		members := asked(t, r, access, text, func(q *Query) { q.Fold, q.Group = false, fold.Group })
		require.Len(t, members.Rows, fold.Under)
		under += len(members.Rows)
		for _, member := range members.Rows {
			seen[member.Key]++
		}
	}
	require.Equal(t, under, answer.UnderTotal)
	return seen
}

// Whatever is linked and whatever has happened, every problem the caller sees is a row or under one row, once, and the
// order in which the facts were said does not change the answer.
func TestEveryProblemIsListedOnce(t *testing.T) {
	const runs = 10_000
	unfolded := func(q *Query) { q.Fold = false }
	for seed := range uint64(runs) {
		random := rand.New(rand.NewPCG(seed, 7))
		h := happen(random)
		access := h.access()
		first := listedInOrder(t, h.records, h.links, random)
		answer := asked(t, first, access, h.text, unfolded)
		seen := everywhere(t, first, access, h.text, answer)
		q, err := Parse(h.text, time.Now(), time.UTC)
		require.NoError(t, err)
		causes := problems.CausesOf(first.Snapshot(), access.Record)
		for _, record := range first.Snapshot().Records {
			want := 0
			if access.Record(record) && q.Match(record) && q.matchCauses(record, causes) {
				want = 1
			}
			require.Equal(t, want, seen[record.Key], "seed %d: %q %s in %v", seed, h.text, record.Key, drawn(answer))
		}
		slices.SortFunc(h.records, func(a, b problems.Record) int { return strings.Compare(b.Key, a.Key) })
		again := asked(t, listedInOrder(t, h.records, h.links, random), access, h.text, unfolded)
		require.Equal(t, drawn(answer), drawn(again), "seed %d", seed)
		require.Equal(t, [3]int{answer.Open, answer.Total, answer.Unsure}, [3]int{again.Open, again.Total, again.Unsure}, "seed %d", seed)
		first.Close()
	}
}

// listedInOrder publishes records and links, the links shuffled.
func listedInOrder(t testing.TB, records []problems.Record, links []problems.Link, random *rand.Rand) *problems.Registry {
	t.Helper()
	r := listed(t, records...)
	shuffled := slices.Clone(links)
	random.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
	r.Link(connection(), shuffled, nil)
	return r
}

// large is n problems, a tenth of them causes of the others where grouped is set.
func large(b *testing.B, n int, grouped bool) *problems.Registry {
	b.Helper()
	records := make([]problems.Record, n)
	for i := range records {
		records[i] = worker("w"+strconv.Itoa(i), "o"+strconv.Itoa(i/4))
	}
	r := listed(b, records...)
	if !grouped {
		return r
	}
	var links []problems.Link
	for i := range records {
		if head := i - i%100; head != i {
			links = append(links, under(records[head], records[i])...)
		}
	}
	// A source links no more than the list holds of one.
	for at := 0; at < len(links); at += 10_000 {
		source := connection()
		source.Window = strconv.Itoa(at)
		r.Link(source, links[at:min(at+10_000, len(links))], nil)
	}
	return r
}

func BenchmarkArrange(b *testing.B) {
	for _, n := range []int{2_000, 20_000} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			snapshot := large(b, n, true).Snapshot()
			access := all().Record
			if len(problems.Arrange(snapshot, access, 0).Groups) == 0 {
				b.Fatal("nothing is grouped")
			}
			b.ReportAllocs()
			for b.Loop() {
				problems.Arrange(snapshot, access, 0)
			}
		})
	}
}

func BenchmarkSearchGrouped(b *testing.B) {
	for _, text := range []string{"", "w1", "is:symptom"} {
		b.Run("q="+text, func(b *testing.B) {
			snapshot := large(b, 20_000, true).Snapshot()
			q, err := Parse(text, now, time.UTC)
			require.NoError(b, err)
			q.Fold = true
			b.ReportAllocs()
			for b.Loop() {
				_, _ = Search(snapshot, all(), q, "", 0)
			}
		})
	}
}
