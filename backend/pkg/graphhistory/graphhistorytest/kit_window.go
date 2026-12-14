package graphhistorytest

import (
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// datedEntries lists the changes of a page, each as the instant it is at and what it tells, in order, so that the pages of two reads can be compared as lists.
func datedEntries(nodes []graphhistory.NodeChange, links []graphhistory.LinkChange, keys []graphhistory.KeyChange) []string {
	entries := make([]string, 0, len(nodes)+len(links)+len(keys))
	for _, change := range nodes {
		entries = append(entries, string(change.At)+" "+nodeEntries([]graphhistory.NodeChange{change})[0])
	}
	for _, change := range links {
		entries = append(entries, string(change.At)+" "+linkEntries([]graphhistory.LinkChange{change})[0])
	}
	for _, change := range keys {
		entries = append(entries, string(change.At)+" "+keyEntries([]graphhistory.KeyChange{change})[0])
	}
	slices.Sort(entries)
	return entries
}

// windowRead reads one page of the changes of a window that begins after an instant and has no end of its own: the entries it holds, the cursor that goes on after
// them, and the instant its answer is complete up to.
type windowRead func(k *kit, from graphhistory.Instant, limit int, cursor string) ([]string, string, graphhistory.Instant)

// windowReads are the reads that page the changes of a window in order of time: the feed of populations, the feed of keys and the changes around a resource.
func windowReads() []struct {
	name string
	read windowRead
} {
	allow := func(k *kit) []graphhistory.Population {
		return []graphhistory.Population{k.pop(typeWidgets), k.pop("gadgets")}
	}
	return []struct {
		name string
		read windowRead
	}{
		{"the feed of populations", func(k *kit, from graphhistory.Instant, limit int, cursor string) ([]string, string, graphhistory.Instant) {
			result, err := k.populationChanges(allow(k), allow(k), from, "", limit, cursor)
			k.must("PopulationChanges", err)
			return datedEntries(result.Nodes, result.Links, result.Keys), result.Next, result.Settled
		}},
		{"the feed of keys", func(k *kit, from graphhistory.Instant, limit int, cursor string) ([]string, string, graphhistory.Instant) {
			result := k.keyChanges(allow(k), nil, from, "", limit, cursor)
			return datedEntries(nil, nil, result.Keys), result.Next, result.Settled
		}},
		{"the changes around a resource", func(k *kit, from graphhistory.Instant, limit int, cursor string) ([]string, string, graphhistory.Instant) {
			result, err := k.b.Changes(k.ctx, graphhistory.ChangesQuery{
				Root: ref(k.pop(typeWidgets), nameW0), Up: 1, Down: 1, Relationships: nil, Links: false, From: from, To: "", Limit: limit, Cursor: cursor, Allow: allow(k),
			})
			k.must("Changes", err)
			return datedEntries(result.Nodes, result.Links, result.Keys), result.Next, result.Settled
		}},
	}
}

// followWindow reads the pages of a window that has no end of its own, one change at a time, to the last, and returns what they hold, in order of text.
func (k *kit) followWindow(read windowRead, from graphhistory.Instant, cursor string) []string {
	k.t.Helper()
	var held []string
	for range attempts {
		page, next, _ := read(k, from, 1, cursor)
		held = append(held, page...)
		if cursor = next; cursor == "" {
			slices.Sort(held)
			return held
		}
	}
	k.t.Fatalf("the pages of a window did not end in %d pages", attempts)
	return held
}

func sentenceWindowsAreFixedByTheirFirstPage(t T, harness Harness) {
	if harness.Hold == nil {
		t.Fatalf("Harness.Hold is not set, so the sentence that a change that commits late belongs to the window that follows cannot be tested: a sink that cannot hold frames back for a population has not passed it")
	}
	for _, reading := range windowReads() {
		k := start(t, harness)
		widgets, gadgets := k.pop(typeWidgets), k.pop("gadgets")
		w0 := ref(widgets, nameW0)
		k.list(widgets)
		k.list(gadgets)
		k.give(widgets, []graphhistory.Upsert{keyed("", nameW0, "1", held(kindID, valueV1))})
		k.settle()
		k.give(widgets, []graphhistory.Upsert{keyed("", nameW0, "2", held(kindID, valueV2))})
		k.settle()

		// A frame of one population is held, and a frame of another that is given after it commits: the first, stamped earlier, commits when it is released.
		release := harness.Hold(t, k.b, gadgets)
		k.give(gadgets, []graphhistory.Upsert{linked("", nameG0, "1", edgeTo(w0, relOwns, graphhistory.SenseInverse))})
		k.pass()
		k.give(widgets, []graphhistory.Upsert{keyed("", nameW0, "3", held(kindID, valueV3))})
		k.eventually("the frame that is not held to be committed", func() bool {
			return len(k.historySoFar([]graphhistory.Population{widgets}, widgets, nameW0).Versions) == threeVersions
		})

		// A window that has no end of its own is read a page at a time: its first page is complete up to an instant, which the frame that is held keeps back.
		first, next, settled := reading.read(k, "", 1, "")
		if next == "" {
			t.Errorf("%s: a page of one change of a window that holds more has no cursor", reading.name)
			release()
			continue
		}
		release()
		k.eventually("the frame that was held to be committed", func() bool {
			return len(k.historySoFar([]graphhistory.Population{gadgets}, gadgets, nameG0).Versions) == 1
		})
		window := slices.Concat(first, k.followWindow(reading.read, "", next))
		slices.Sort(window)
		end := micros(t, "the Settled of the first page", settled)
		for _, entry := range window {
			if at := micros(t, "the instant of a change of the window", graphhistory.Instant(entry[:strings.IndexByte(entry, ' ')])); at > end {
				t.Errorf("%s: the pages of a window whose first page is complete up to %d hold a change at %d, which a frame that commits late can still precede", reading.name, end, at)
			}
		}

		// The window that begins where the first ended holds the rest, so that the two hold every change once.
		rest := k.followWindow(reading.read, settled, "")
		everything, _, _ := reading.read(k, "", graphhistory.MaxChangeEntries, "")
		together := slices.Concat(window, rest)
		slices.Sort(together)
		wantList(t, reading.name+": the changes of the window and of the one that follows it", together, everything)
	}
}
