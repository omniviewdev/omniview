package links

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// changes collects what the index tells, in order.
type changes struct {
	told []Change
}

func (c *changes) note(change Change) { c.told = append(c.told, change) }

// take returns what was told since it was last asked, and forgets it.
func (c *changes) take() []Change {
	told := c.told
	c.told = nil
	return told
}

func TestAListTellsItsKeysWhenItEndsAndNotWhileItIsUnderWay(t *testing.T) {
	x := newOpen(t)
	var told changes
	x.OnChange(told.note)
	source := polled("east", "gadgets", 1)

	x.Follow(source)
	x.Begin(source, "")
	x.Part(source, "", []graphextract.KeyMember{member("g-1", holds(kindSerial, "sn-1"), refers(kindHost, "a.example", relUses))})
	assert.Empty(t, told.take(), "a type that is followed, and a list that is under way, change nothing that a read is told of")

	x.End(source, "", true, epoch())
	assert.Equal(t, []Change{{Plugin: "acme", Connection: "east", Type: "gadgets", Kinds: []string{kindHost, kindSerial}, State: true}}, told.take(),
		"a list that lands tells the kinds of the keys it made, once, and that the type was listed")

	x.Reset(source, "", graphhistory.ResetStopped)
	assert.Empty(t, told.take(), "the gap after a list is no change")

	x.Begin(source, "")
	x.Part(source, "", []graphextract.KeyMember{member("g-1", holds(kindSerial, "sn-1"), refers(kindHost, "a.example", relUses))})
	x.End(source, "", true, epoch().Add(time.Minute))
	assert.Equal(t, []Change{{Plugin: "acme", Connection: "east", Type: "gadgets", Kinds: nil, State: true}}, told.take(),
		"a list that found what the index held says that it landed, with the time it is as of, and no key")
}

func TestAnUpdateTellsTheKindsOfTheKeysThatChangedAndNothingWhenNoneDid(t *testing.T) {
	x := newOpen(t)
	source := from("east", "gadgets", 1)
	list(x, source, epoch(), member("g-1", holds(kindSerial, "sn-1"), refers(kindHost, "a.example", relUses)))
	var told changes
	x.OnChange(told.note)

	x.Update(source, "", []graphextract.KeyMember{member("g-1", holds(kindSerial, "sn-1"), refers(kindHost, "a.example", relUses))}, nil)
	assert.Empty(t, told.take(), "an update that says what the index holds changes nothing")

	x.Update(source, "", []graphextract.KeyMember{member("g-1", holds(kindSerial, "sn-1"), refers(kindHost, "b.example", relUses))}, nil)
	assert.Equal(t, []Change{{Plugin: "acme", Connection: "east", Type: "gadgets", Kinds: []string{kindHost}, State: false}}, told.take(), "a key that went and a key that came are of one kind, told once")

	x.Update(source, "", []graphextract.KeyMember{member("g-2", holds(kindToken, "tk-1"))}, []graphextract.KeyGone{{Scope: "", Name: "g-1"}})
	assert.Equal(t, []Change{{Plugin: "acme", Connection: "east", Type: "gadgets", Kinds: []string{kindHost, kindSerial, kindToken}, State: false}}, told.take(), "a frame is one change whatever it holds")

	x.Update(source, "", nil, []graphextract.KeyGone{{Scope: "", Name: "never"}})
	assert.Empty(t, told.take(), "what went and was not held changes nothing")
}

func TestLinkIndexReportsOnlyActualRemovalsWhenAReplacementCannotFit(t *testing.T) {
	limits := open()
	limits.ConnectionBytes = costOf(t, 1)
	x := bounded(t, limits)
	source := from("east", "gadgets", 1)
	list(x, source, epoch(), numbered(1, 1)...)
	require.Len(t, hits(x, kindSerial, "sn-1"), 1)
	var told changes
	x.OnChange(told.note)

	x.Update(source, "", []graphextract.KeyMember{member("g-1", holds(kindSerial, "sn-1"), holds(kindHost, "a.example"))}, nil)

	assert.Empty(t, hits(x, kindSerial, "sn-1"))
	assert.Empty(t, hits(x, kindHost, "a.example"))
	assert.Equal(t, []Change{{Plugin: "acme", Connection: "east", Type: "gadgets", Kinds: []string{kindSerial}}}, told.take())
}

func TestAListThatFailsAndASourceThatEndsAreTold(t *testing.T) {
	x := newOpen(t)
	source := polled("east", "gadgets", 1)
	list(x, source, epoch(), member("g-1", holds(kindSerial, "sn-1")))
	var told changes
	x.OnChange(told.note)

	x.Begin(source, "")
	x.Part(source, "", []graphextract.KeyMember{member("g-2", holds(kindHost, "a.example"))})
	x.Reset(source, "", graphhistory.ResetContinuityLost)
	assert.Equal(t, []Change{{Plugin: "acme", Connection: "east", Type: "gadgets", Kinds: []string{kindHost}, State: true}}, told.take(),
		"a list that failed tells the keys it did make, and that it failed")

	x.Reset(source, "", graphhistory.ResetOverflow)
	assert.Empty(t, told.take(), "a type that failed fails once")

	x.Forget(source)
	assert.Equal(t, []Change{{Plugin: "acme", Connection: "east", Type: "gadgets", Kinds: []string{kindHost, kindSerial}, State: true}}, told.take(),
		"a source that ends tells the keys that went with it")
}

func TestASourceThatTakesATypeOverTellsWhatTheOlderOneHeldAsGone(t *testing.T) {
	x := newOpen(t)
	list(x, from("east", "gadgets", 1), epoch(), member("g-1", holds(kindSerial, "sn-1")))
	var told changes
	x.OnChange(told.note)

	x.Follow(from("east", "gadgets", 2))

	assert.Equal(t, []Change{{Plugin: "acme", Connection: "east", Type: "gadgets", Kinds: []string{kindSerial}, State: false}}, told.take())
}

func TestTheHandlerIsCalledAfterTheLocksAreLetGoAndMayReadAndFeedTheIndex(t *testing.T) {
	x := newOpen(t)
	source := from("east", "gadgets", 1)
	var seen []TypeState
	x.OnChange(func(change Change) {
		seen = x.States(nil)
		if change.Type == "gadgets" {
			// A handler that feeds the index waits for nothing: the lock of the connection that told it is let go.
			x.Follow(from("east", "widgets", 2))
		}
		_ = x.Lookup(DigestOf(kindSerial, "sn-1"), nil)
	})

	list(x, source, epoch(), member("g-1", holds(kindSerial, "sn-1")))

	require.Len(t, seen, 1, "the handler read the index, which was no longer locked, and found the type that told it as it was when it was told")
	assert.Equal(t, Indexed, seen[0].Phase)
	assert.Len(t, x.States(nil), 2, "and what it fed is in the index: the handler waited for nothing")
	x.OnChange(nil)
	list(x, from("east", "gadgets", 1), epoch().Add(time.Minute), member("g-1", holds(kindSerial, "sn-1b")))
}

func TestAnIndexThatNobodyListensTo(t *testing.T) {
	x := newOpen(t)
	list(x, from("east", "gadgets", 1), epoch(), member("g-1", holds(kindSerial, "sn-1")))
	x.Update(from("east", "gadgets", 1), "", nil, []graphextract.KeyGone{{Scope: "", Name: "g-1"}})
	x.Forget(from("east", "gadgets", 1))

	assert.Empty(t, x.States(nil), "an index with no handler collects nothing and works as it does with one")
}
