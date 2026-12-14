package graphhistorytest

import (
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// needsReopen fails a sentence that asks the history to be opened again when the harness has no way to do it: a history that cannot be opened again has not shown that it keeps
// what it was given, and a sentence that was not run has not passed.
func needsReopen(t T, harness Harness, what string) {
	t.Helper()
	if harness.Reopen == nil {
		t.Fatalf("Harness.Reopen is not set, so the sentence that %s cannot be tested: a history that cannot be opened again has not passed it", what)
	}
}

// reopen closes the history of the sentence and opens it again, as a host that stops and starts does. The sentence goes on with the history that is open then, and hears
// its events as it heard those of the first.
func (k *kit) reopen() {
	k.t.Helper()
	reopened := k.h.Reopen(k.t, k.b)
	if reopened == nil {
		k.t.Fatalf("Harness.Reopen returned no backend")
	}
	reopened.SetEventHandler(k.events.add)
	k.b = reopened
}

// linkTexts lists the links that keys made, one text for each: its ends, its relationship, its sense and its interval, and the key and the rule that made it.
func linkTexts(links []graphhistory.Link) []string {
	texts := make([]string, len(links))
	for i, link := range links {
		texts[i] = link.Source.Name + " -" + link.Relationship + "-> " + link.Target.Name + ", " + string(link.Sense) + ", from " + string(link.From) + " to " + string(link.To)
		if link.Via != nil {
			texts[i] += ", made of " + link.Via.Kind + "=" + link.Via.Value + " by " + link.Via.Rule + ", " + string(link.Via.Strength)
		}
	}
	return texts
}

func sentenceRulesAreKept(t T, harness Harness) {
	needsReopen(t, harness, "the rules that join keys are kept with the history")
	k := start(t, harness)
	holders, referrers := k.pop(typeHolders), k.pop(typeReferrers)
	allow := []graphhistory.Population{holders, referrers}
	r0 := ref(referrers, nameR0)
	rule := ruleFor(kindID, graphhistory.SenseInverse, graphhistory.KeyWeak)
	k.rules(rule)
	k.give(holders, []graphhistory.Upsert{keyed("", nameH0, "1", held(kindID, valueV1))})
	k.give(referrers, []graphhistory.Upsert{keyed("", nameR0, "1", referring(kindID, valueV1))})
	k.settle()
	before := viaLinks(k.walk(allow, r0, 1, 1).Links)
	if len(before) != 1 {
		t.Fatalf("a reference to a value that a resource holds is %d links, and not one: %q", len(before), linkTexts(before))
	}

	// The history is opened again and has been sent no set: the rules that were in force when it was closed are in force, so that a read joins the keys with them and
	// drops no link, with no flag, for want of rules that the host has not sent again. The link says the sense and the strength that its rule gave it.
	k.reopen()
	wantList(t, "the links that keys made in a history that was opened again", linkTexts(viaLinks(k.walk(allow, r0, 1, 1).Links)), linkTexts(before))

	// The host sends its set when it has admitted the key kinds of its plugins. It is the set that is in force, so it changes nothing and is told to no one.
	k.quiet()
	mark := k.events.count()
	k.rules(rule)
	k.quiet()
	if k.events.namedSince(mark, holders) {
		t.Errorf("a set of rules that is the one that was kept was told as a change when the host sent it again")
	}
}

func sentenceCapIsKept(t T, harness Harness) {
	needsReopen(t, harness, "the cap of an environment is kept with the history")
	w := start(t, harness).capWorld()
	k := w.k
	full, alone := k.usage(w.capped.Environment).UsedBytes, k.usage(w.alone.Environment).UsedBytes
	if full <= alone || alone == 0 {
		t.Fatalf("an environment that holds %d versions of a resource holds %d, and one that holds one version holds %d: usage does not grow with history", capVersions, full, alone)
	}
	limit := alone + (full-alone)/capHalf
	k.must("SetCap", k.setCap(w.capped.Environment, limit))
	k.eventually("the history of the environment to fit its cap", func() bool { return k.usage(w.capped.Environment).UsedBytes <= limit })
	kept, _ := k.revisionsOf(w.capped, nameW0)

	// The history is opened again and has been given no cap: the cap is what it was, reported against what the history holds, and the history is as it was.
	k.reopen()
	if usage := k.usage(w.capped.Environment); usage.CapBytes != limit || usage.OverCap {
		t.Errorf("a history that was opened again says that an environment whose cap was %d holds %+v", limit, usage)
	}
	if left, _ := k.revisionsOf(w.capped, nameW0); !slices.Equal(left, kept) {
		t.Errorf("a history that was opened again holds the revisions %v of a resource of an environment at its cap, and not %v", left, kept)
	}

	// What is written to the environment is never refused, and the history gives way to the cap again for it.
	for i := range capWrites {
		if err := k.b.Update(w.capped, []graphhistory.Upsert{upsert("", nameW0, revisionLabel(capVersions+i))}, nil); err != nil {
			t.Fatalf("a write to an environment at its cap, after the history was opened again, was answered with %v", err)
		}
		k.pass()
	}
	k.flush()
	k.eventually("the history to fit its cap again", func() bool { return k.usage(w.capped.Environment).UsedBytes <= limit })
	if newest, _ := k.revisionsOf(w.capped, nameW0); len(newest) == 0 || newest[0] != firstRevision+capVersions+capWrites-1 {
		t.Errorf("the newest write to an environment at its cap, after the history was opened again, is not what its history holds: %v", newest)
	}
}
