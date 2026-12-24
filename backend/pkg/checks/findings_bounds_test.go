package checks_test

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// recordBound is the bound on what a finding owns without its evidence.
const recordBound = 2 << 10

// TestStoreKeepsTheLatestTransitionsAndAFindingStaysUnderTwoKiB feeds the store the longest of everything that the
// evaluator lets through: a sentence of MaxMessageBytes, a detail of MaxDetailBytes and a part of the longest text of
// the SDK. The store does not clip any of them, so the bound of 2 KiB holds because MaxTransitions is the most that fits.
func TestStoreKeepsTheLatestTransitionsAndAFindingStaysUnderTwoKiB(t *testing.T) {
	fx := newStoreFixture(t)
	longest := strings.Repeat("p", resourcev2.MaxPartTextBytes)
	subject := storeSubject(storeConnection, "subject-1")
	rule := storeCheck("rule-one")
	fires := onPart(fireOn(subject, rule, strings.Repeat("m", check.MaxMessageBytes)), longest, longest)
	clears := onPart(clearOn(subject, rule), longest, longest)
	const cycles = 6
	for range cycles {
		fx.clock.Advance(time.Minute)
		fx.apply(fires, clears)
	}
	fx.apply(fires, onPart(unknownOn(subject, rule, check.ReasonOverBudget, strings.Repeat("d", eval.MaxDetailBytes)), longest, longest))

	finding := fx.one(t, checks.Query{})
	if got := len(finding.Transitions); got != checks.MaxTransitions {
		t.Fatalf("%d transitions kept, want %d", got, checks.MaxTransitions)
	}
	for i := 1; i < len(finding.Transitions); i++ {
		if finding.Transitions[i].At.Before(finding.Transitions[i-1].At) {
			t.Fatalf("transitions are not in order: %v", finding.Transitions)
		}
	}
	if last := finding.Transitions[len(finding.Transitions)-1].Kind; last != checks.TransitionStale {
		t.Fatalf("the latest transition is %q, want the stale mark", last)
	}
	owned := ownedBytes(finding)
	t.Logf("a finding with every text at its bound owns %d bytes without its evidence", owned)
	if owned >= recordBound {
		t.Fatalf("a finding with every text at its bound owns %d bytes, want under %d", owned, recordBound)
	}
}

func TestStoreHoldsTheKeyOfASubjectOnceForAllItsFindings(t *testing.T) {
	const (
		subjects   = 100
		perSubject = 10
	)
	// build returns what a store of count findings holds, with the key of a subject counted once, and how many keys it holds.
	build := func(count int) (int, int) {
		fx := newStoreFixture(t)
		var batch []checks.Verdict
		for s := range count / perSubject {
			// A key is as long for every subject, so that the sizes of two stores compare.
			subject := storeSubject(storeConnection, strings.Repeat("k", 300)+strconv.Itoa(1000+s))
			for c := range perSubject {
				batch = append(batch, fireOn(subject, storeCheck("rule-"+strconv.Itoa(c)), "sentence"))
			}
		}
		fx.apply(batch...)
		held := 0
		distinct := make(map[*byte]struct{})
		for finding := range fx.store.Findings(checks.Query{}).All() {
			held += ownedBytes(finding)
			if _, seen := distinct[unsafe.StringData(finding.Key)]; !seen {
				distinct[unsafe.StringData(finding.Key)] = struct{}{}
				held += len(finding.Key)
			}
		}
		return held, len(distinct)
	}

	half, halfKeys := build(subjects * perSubject / 2)
	whole, wholeKeys := build(subjects * perSubject)
	if halfKeys != subjects/2 || wholeKeys != subjects {
		t.Fatalf("%d and %d distinct keys for %d and %d findings: a key is held once for each subject", halfKeys, wholeKeys, subjects*perSubject/2, subjects*perSubject)
	}
	if whole != 2*half {
		t.Fatalf("1000 findings take %d bytes and 500 take %d: the size is not linear", whole, half)
	}
}

func TestStoreOrdersFindingsBySeverityCheckSubjectPartAndConnection(t *testing.T) {
	fx := newStoreFixture(t)
	level := func(name string, rank severity.Severity) checks.FindingCheck {
		c := storeCheck(name)
		c.Severity = rank
		return c
	}
	fx.apply(
		fireOn(storeSubject("conn-b", "subject-1"), level("rule-b", severity.Warning), "a"),
		fireOn(storeSubject("conn-a", "subject-1"), level("rule-b", severity.Warning), "a"),
		fireOn(storeSubject("conn-a", "subject-2"), level("rule-a", severity.Warning), "a"),
		fireOn(storeSubject("conn-a", "subject-1"), level("rule-a", severity.Warning), "a"),
		fireOn(storeSubject("conn-a", "subject-1"), level("rule-c", severity.Info), "a"),
		fireOn(storeSubject("conn-a", "subject-9"), level("rule-z", severity.Fatal), "a"),
		onPart(fireOn(storeSubject("conn-a", "subject-1"), level("rule-d", severity.Error), "a"), "kind-a", "part-b"),
		onPart(fireOn(storeSubject("conn-a", "subject-1"), level("rule-d", severity.Error), "a"), "kind-a", "part-a"),
		fireOn(storeSubject("conn-a", "subject-1"), level("rule-d", severity.Error), "a"),
	)

	var got []string
	for finding := range fx.store.Findings(checks.Query{}).All() {
		part := "-"
		if finding.Part != nil {
			part = finding.Part.Name
		}
		got = append(got, strings.Join([]string{string(finding.Severity), finding.Check[len(storePlugin)+1:], finding.Key, part, finding.Connection}, " "))
	}
	want := []string{
		"fatal rule-z subject-9 - conn-a",
		"error rule-d subject-1 - conn-a",
		"error rule-d subject-1 part-a conn-a",
		"error rule-d subject-1 part-b conn-a",
		"warning rule-a subject-1 - conn-a",
		"warning rule-a subject-2 - conn-a",
		"warning rule-b subject-1 - conn-a",
		"warning rule-b subject-1 - conn-b",
		"info rule-c subject-1 - conn-a",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("order\n got %q\nwant %q", got, want)
	}
}

// describe renders a finding without its time, for comparing two stores.
func describe(f *checks.Finding) string {
	var cause checks.Cause
	if f.Stale != nil {
		cause = f.Stale.Cause
	}
	return fmt.Sprintf("%s %s %s %s %s %v %d %v", f.ID, f.Connection, f.Check, f.Key, f.State, cause, f.Count, stepKinds(f))
}

func TestStoreGivesTheSameFindingsWhateverTheOrderOfIndependentVerdicts(t *testing.T) {
	var verdicts []checks.Verdict
	const subjects = 40
	for s := range subjects {
		subject := storeSubject("conn-"+strconv.Itoa(s%3), "subject-"+strconv.Itoa(s))
		for c := range 3 {
			rule := storeCheck("rule-" + strconv.Itoa(c))
			switch (s + c) % 4 {
			case 0:
				verdicts = append(verdicts, fireOn(subject, rule, "sentence "+strconv.Itoa(s)))
			case 1:
				verdicts = append(verdicts, unknownOn(subject, rule, check.ReasonMissing, "fact"))
			case 2:
				verdicts = append(verdicts, clearOn(subject, rule))
			default:
				verdicts = append(verdicts, onPart(fireOn(subject, rule, "sentence"), "kind-a", "part-"+strconv.Itoa(s)))
			}
		}
	}

	summarize := func(order []checks.Verdict, batch int) []string {
		fx := newStoreFixture(t)
		for start := 0; start < len(order); start += batch {
			fx.apply(order[start:min(start+batch, len(order))]...)
		}
		var got []string
		for finding := range fx.store.Findings(checks.Query{State: checks.StateResolved}).All() {
			got = append(got, describe(finding))
		}
		for finding := range fx.store.Findings(checks.Query{}).All() {
			got = append(got, describe(finding))
		}
		return got
	}
	reference := summarize(verdicts, len(verdicts))
	shuffled := slices.Clone(verdicts)
	random := rand.New(rand.NewPCG(1, 2))
	for _, batch := range []int{1, 7, len(verdicts)} {
		random.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		if got := summarize(shuffled, batch); !slices.Equal(got, reference) {
			t.Fatalf("a shuffled order in batches of %d gave other findings", batch)
		}
	}
}

func TestSnapshotDoesNotChangeWhileTheStoreDoes(t *testing.T) {
	fx := newStoreFixture(t)
	rule := storeCheck("rule-one")
	one, two := storeSubject(storeConnection, "subject-1"), storeSubject(storeConnection, "subject-2")
	fx.apply(fireOn(one, rule, "sentence one"), fireOn(two, rule, "sentence one"))
	before := fx.store.Findings(checks.Query{})
	first := before.At(0)
	was := describe(first)

	fx.clock.Advance(time.Minute)
	fx.apply(clearOn(one, rule), fireOn(two, rule, "sentence two"), fireOn(storeSubject(storeConnection, "subject-3"), rule, "sentence one"))
	fx.store.Relist(storeConnection, storeType)
	fx.store.Withdraw(storeConnection, rule.ID)

	if before.Len() != 2 || describe(before.At(0)) != was || describe(before.At(1)) == "" {
		t.Fatalf("a snapshot changed with the store: %d findings, %s", before.Len(), describe(before.At(0)))
	}
	if first.State != checks.StateOpen || first.Message != "sentence one" || !first.LastSeen.Equal(storeEpoch()) {
		t.Fatalf("a finding that was handed out changed: %+v", first)
	}
	if after := fx.store.Findings(checks.Query{}); after.Len() != 0 {
		t.Fatalf("the store holds %d live findings after the check was withdrawn", after.Len())
	}
}

func TestFingerprintsAreTheSameInEveryStoreAndForEveryConnectionOfOneEnvironment(t *testing.T) {
	environment := []resourcev2.EnvironmentIdentity{
		{Scheme: "scheme-a", ID: "environment-1", Strength: resourcev2.EnvironmentStrong, Exclusive: false},
	}
	address := resourcev2.DurableAddress{
		Provider: storePlugin, Type: storeType, ID: "object-1",
		Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "ns-1"}},
	}
	key, durable, err := check.DurableSubjectKey(storePlugin, environment, address)
	if err != nil || !durable {
		t.Fatalf("durable key: %v, %v", durable, err)
	}
	rule := storeCheck("rule-one")
	subjectOn := func(connection string) *checks.Subject {
		subject := storeSubject(connection, "")
		subject.Key = key
		return subject
	}

	var ids []string
	for _, connection := range []string{"conn-a", "conn-b"} {
		for range 2 {
			fx := newStoreFixture(t)
			fx.apply(fireOn(subjectOn(connection), rule, "sentence one"))
			finding := fx.one(t, checks.Query{})
			ids = append(ids, finding.ID)
			if !finding.Stable || finding.Key != key {
				t.Fatalf("a durable subject's finding: stable %v, key %q", finding.Stable, finding.Key)
			}
		}
	}
	want := check.Fingerprint(storePlugin, rule.ID, rule.Major, key, nil)
	for _, id := range ids {
		if id != want {
			t.Fatalf("ids %v, want every one to be %s", ids, want)
		}
	}

	// A subject with no durable identity has the key that holds the authority, and its finding is not stable.
	local, err := resourcev2.AddressKey(resourcev2.ResourceAddress{
		Provider: storePlugin, Authority: "authority-1", Type: storeType, ID: "object-1",
		Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "ns-1"}},
	})
	if err != nil {
		t.Fatalf("address key: %v", err)
	}
	fx := newStoreFixture(t)
	subject := subjectOn("conn-a")
	subject.Key, subject.Durable = local, false
	fx.apply(fireOn(subject, rule, "sentence one"))
	if finding := fx.one(t, checks.Query{}); finding.Stable || finding.ID == want {
		t.Fatalf("a connection-local finding: stable %v, id %s", finding.Stable, finding.ID)
	}
}

// writeRounds fires and clears the subjects of one connection in turn, relists it now and then, and ends with a firing
// on every subject.
func writeRounds(store *checks.Store, connection string, rule checks.FindingCheck, subjects, rounds int) {
	for round := range rounds {
		batch := make([]checks.Verdict, 0, subjects)
		for s := range subjects {
			subject := storeSubject(connection, "subject-"+strconv.Itoa(s))
			if (round+s)%2 == 0 {
				batch = append(batch, fireOn(subject, rule, "sentence "+strconv.Itoa(round)))
			} else {
				batch = append(batch, clearOn(subject, rule))
			}
		}
		store.Apply(batch)
		if round%10 == 0 {
			store.Relist(connection, storeType)
			store.Settle(connection, storeType)
		}
	}
	final := make([]checks.Verdict, 0, subjects)
	for s := range subjects {
		final = append(final, fireOn(storeSubject(connection, "subject-"+strconv.Itoa(s)), rule, "final"))
	}
	store.Apply(final)
}

// inOrder reports whether a snapshot is in the order of its checks and then its subjects, as every one of these is.
func inOrder(snapshot checks.Snapshot) bool {
	for i := 1; i < snapshot.Len(); i++ {
		prev, next := snapshot.At(i-1), snapshot.At(i)
		if prev.Check > next.Check || (prev.Check == next.Check && prev.Key > next.Key) {
			return false
		}
	}
	return true
}

// readUntil reads the store, as a window would, until stop is closed.
func readUntil(t *testing.T, store *checks.Store, stop <-chan struct{}) {
	for {
		select {
		case <-stop:
			return
		default:
		}
		if !inOrder(store.Findings(checks.Query{State: checks.StateResolved})) {
			t.Error("a snapshot is out of order")
			return
		}
		_ = store.Coverage("conn-0")
		store.Expire()
	}
}

func TestStoreHoldsUnderConcurrentWritersAndReaders(t *testing.T) {
	store := checks.NewStore(t.Context(), memports.NewClock(storeEpoch()), new(memports.Sink))
	t.Cleanup(store.Close)
	rule := storeCheck("rule-one")
	const (
		connections = 4
		subjects    = 20
		rounds      = 100
	)

	var writers, readers sync.WaitGroup
	stop := make(chan struct{})
	for c := range connections {
		writers.Go(func() { writeRounds(store, "conn-"+strconv.Itoa(c), rule, subjects, rounds) })
	}
	for range 2 {
		readers.Go(func() { readUntil(t, store, stop) })
	}
	writers.Wait()
	close(stop)
	readers.Wait()
	store.Flush()

	if stats := store.Stats(); stats.Open != connections*subjects || stats.Queued != 0 || stats.Delivering != 0 {
		t.Fatalf("after every writer finished: %+v", stats)
	}
	for c := range connections {
		if got := store.Open("conn-"+strconv.Itoa(c), rule.ID); got != subjects {
			t.Fatalf("conn-%d holds %d open findings, want %d", c, got, subjects)
		}
	}
}
