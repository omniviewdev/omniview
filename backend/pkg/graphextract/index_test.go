package graphextract

import (
	"fmt"
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func holder(name string) Holder { return Holder{Type: "gizmos", Key: name} }

func widget(zone, name string, labels map[string]string) Candidate {
	return Candidate{Type: "widgets", Scope: "zone=" + zone, Name: name, Labels: labels}
}

func selectorOf(t *testing.T, raw string) Selector {
	t.Helper()
	selector, ok := parseLabelSelectorObject(gjson.Parse(raw))
	require.True(t, ok)
	return selector
}

func choose(index *Index, who Holder, origin, zone string, selector Selector) ([]string, int, bool) {
	return index.Select(who, origin, Selection{Type: "widgets", Scope: "zone=" + zone, Selector: selector}, edgeLimit)
}

func covered() *Index {
	index := NewIndex()
	index.Cover("widgets", Coverage{All: true, Scopes: nil})
	return index
}

func TestIndexAnswersASelectorFromTheMembersOfItsScope(t *testing.T) {
	index := covered()
	index.Put(widget("a", "w2", map[string]string{"role": "web", "tier": "front"}))
	index.Put(widget("a", "w1", map[string]string{"role": "web"}))
	index.Put(widget("a", "w3", map[string]string{"role": "db"}))
	index.Put(widget("b", "w4", map[string]string{"role": "web"}))

	names, total, answered := choose(index, holder("g1"), "o", "a", MatchLabels(map[string]string{"role": "web"}))
	assert.True(t, answered)
	assert.Equal(t, []string{"w1", "w2"}, names, "in the order of the names, and in one scope")
	assert.Equal(t, 2, total)

	names, _, _ = choose(index, holder("g1"), "o", "a", MatchLabels(map[string]string{"role": "web", "tier": "front"}))
	assert.Equal(t, []string{"w2"}, names, "every pair must hold")

	names, _, _ = choose(index, holder("g1"), "o", "a", MatchLabels(map[string]string{"role": "cache"}))
	assert.Empty(t, names)
	names, _, _ = choose(index, holder("g1"), "o", "a", MatchLabels(map[string]string{"unheard": "of"}))
	assert.Empty(t, names)

	names, _, _ = choose(index, holder("g1"), "o", "a", selectorOf(t, `{}`))
	assert.Equal(t, []string{"w1", "w2", "w3"}, names, "an empty selector selects every member of the scope")

	names, total, _ = index.Select(holder("g1"), "o", Selection{Type: "widgets", Scope: "zone=a", Selector: selectorOf(t, `{}`)}, 2)
	assert.Equal(t, []string{"w1", "w2"}, names, "the first by name")
	assert.Equal(t, 3, total, "of all that it selects")
}

func TestIndexAnswersNothingForAScopeItDoesNotCover(t *testing.T) {
	index := NewIndex()
	index.Put(widget("a", "w1", map[string]string{"role": "web"}))

	_, _, answered := choose(index, holder("g1"), "o", "a", selectorOf(t, `{}`))
	assert.False(t, answered, "a member it was given is not every member")

	index.Cover("widgets", Coverage{All: false, Scopes: []string{"zone=b"}})
	_, _, answered = choose(index, holder("g1"), "o", "a", selectorOf(t, `{}`))
	assert.False(t, answered)
	_, _, answered = choose(index, holder("g1"), "o", "b", selectorOf(t, `{}`))
	assert.True(t, answered, "a scope that is covered, and holds no member, is answered with none")
}

func TestIndexMarksTheHoldersAChangeOfLabelsAltersAndNoOthers(t *testing.T) {
	index := covered()
	const services = 500
	for i := range services {
		choose(index, holder(fmt.Sprintf("g%03d", i)), "o", "a", MatchLabels(map[string]string{"app": fmt.Sprintf("app-%03d", i)}))
	}
	choose(index, holder("everyone"), "o", "a", selectorOf(t, `{}`))
	choose(index, holder("no-db"), "o", "a", selectorOf(t, `{"matchExpressions":[{"key":"role","operator":"NotIn","values":["db"]}]}`))
	choose(index, holder("elsewhere"), "o", "b", MatchLabels(map[string]string{"app": "app-007"}))
	require.Empty(t, index.Drain())

	index.Put(widget("a", "w1", map[string]string{"app": "app-007", "role": "web"}))
	assert.Equal(t, []Holder{holder("everyone"), holder("g007"), holder("no-db")}, index.Drain(), "a new member is selected by the selectors that match it, and by those alone")

	index.Put(widget("a", "w1", map[string]string{"app": "app-007", "role": "web"}))
	assert.Empty(t, index.Drain(), "a member whose labels did not change alters no selection")

	index.Put(widget("a", "w1", map[string]string{"app": "app-008", "role": "web"}))
	assert.Equal(t, []Holder{holder("g007"), holder("g008")}, index.Drain(), "one label that changes moves the member from one selector to the other, and the selectors that match it before and after are not touched")

	index.Put(widget("a", "w1", map[string]string{"app": "app-008", "role": "db"}))
	assert.Equal(t, []Holder{holder("no-db")}, index.Drain(), "a label a selector tests without naming it in a pair is found too")

	index.Remove("widgets", "zone=a", "w1")
	assert.Equal(t, []Holder{holder("everyone"), holder("g008")}, index.Drain(), "a member that goes was selected by the selectors that matched it")
	index.Remove("widgets", "zone=a", "w1")
	assert.Empty(t, index.Drain(), "a member that is not there goes nowhere")
}

func TestIndexIsSafeForTheSourcesOfManyTypesToFeedAtOnce(t *testing.T) {
	index := covered()
	choose(index, holder("g1"), "o", "a", MatchLabels(map[string]string{"role": "web"}))
	var wg sync.WaitGroup
	for worker := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 200 {
				index.Put(widget("a", fmt.Sprintf("w%d-%d", worker, i%20), map[string]string{"role": "web", "n": strconv.Itoa(i)}))
				index.Drain()
				choose(index, holder("g1"), "o", "a", MatchLabels(map[string]string{"role": "web"}))
			}
		}()
	}
	wg.Wait()

	names, _, _ := choose(index, holder("g1"), "o", "a", MatchLabels(map[string]string{"role": "web"}))
	assert.Len(t, names, 80)
}

func TestIndexKeepsASelectionUntilItIsReplacedOrReleased(t *testing.T) {
	index := covered()
	index.Put(widget("a", "w1", map[string]string{"role": "web"}))

	choose(index, holder("g1"), "o", "a", MatchLabels(map[string]string{"role": "web"}))
	choose(index, holder("g1"), "o", "a", MatchLabels(map[string]string{"role": "db"}))
	index.Put(widget("a", "w1", map[string]string{"role": "db"}))
	assert.Equal(t, []Holder{holder("g1")}, index.Drain(), "a selection that was replaced is the one that counts")
	index.Put(widget("a", "w1", map[string]string{"role": "web"}))
	assert.Equal(t, []Holder{holder("g1")}, index.Drain())

	index.Unselect(holder("g1"), "o")
	index.Put(widget("a", "w1", map[string]string{"role": "db"}))
	assert.Empty(t, index.Drain(), "a selection that is no more marks nothing")

	choose(index, holder("g1"), "o", "a", MatchLabels(map[string]string{"role": "db"}))
	choose(index, holder("g1"), "other", "a", MatchLabels(map[string]string{"role": "db"}))
	index.Release(holder("g1"))
	index.Put(widget("a", "w1", map[string]string{"role": "web"}))
	assert.Empty(t, index.Drain(), "a holder that goes takes every selection of its with it")
}

func TestIndexForgetsWhatAListingDoesNotNameAgain(t *testing.T) {
	index := covered()
	index.Put(widget("a", "w1", map[string]string{"role": "web"}))
	index.Put(widget("a", "w2", map[string]string{"role": "web"}))
	choose(index, holder("g1"), "o", "a", MatchLabels(map[string]string{"role": "web"}))
	choose(index, holder("g2"), "o", "a", MatchLabels(map[string]string{"role": "web"}))
	index.Begin("gizmos")
	choose(index, holder("g2"), "o", "a", MatchLabels(map[string]string{"role": "web"}))
	index.End("gizmos")
	index.Put(widget("a", "w1", map[string]string{"role": "db"}))
	assert.Equal(t, []Holder{holder("g2")}, index.Drain(), "a holder the listing did not name again is gone")

	index.Begin("widgets")
	index.Put(widget("a", "w1", map[string]string{"role": "db"}))
	index.End("widgets")
	names, _, _ := choose(index, holder("g2"), "o", "a", selectorOf(t, `{}`))
	assert.Equal(t, []string{"w1"}, names, "a member the listing did not name again is gone")
	assert.Equal(t, []Holder{holder("g2")}, index.Drain(), "and the selectors it was in are marked")
}

func TestIndexForgetsATypeWhoseSourceEnded(t *testing.T) {
	index := covered()
	index.Put(widget("a", "w1", map[string]string{"role": "web"}))
	choose(index, holder("g1"), "o", "a", MatchLabels(map[string]string{"role": "web"}))
	require.Empty(t, index.Drain())

	index.Forget("widgets")

	assert.Equal(t, []Holder{holder("g1")}, index.Drain(), "the holders of what the source selected from are told it is gone")
	_, _, answered := choose(index, holder("g1"), "o", "a", MatchLabels(map[string]string{"role": "web"}))
	assert.False(t, answered, "and it is no longer covered")

	index.Forget("gizmos")
	index.Put(widget("a", "w1", map[string]string{"role": "web"}))
	index.Cover("widgets", Coverage{All: true, Scopes: nil})
	assert.Empty(t, index.Drain(), "the selections of a holder whose source ended are gone")
}

func TestIndexKeepsNothingOfAMemberThatWasReplaced(t *testing.T) {
	index := covered()
	for i := range 100 {
		index.Put(widget("a", "w1", map[string]string{"role": "web", "n": strconv.Itoa(i)}))
	}
	index.Remove("widgets", "zone=a", "w1")

	assert.Empty(t, index.scopes, "a scope with no member and no selection is forgotten")
}
