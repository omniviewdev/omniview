package graphhistorytest

import (
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// clearEnvironment clears an environment in as many steps as it takes, and returns the fence of the pass: the instant its history starts at.
func (k *kit) clearEnvironment(environment graphhistory.Environment) graphhistory.Instant {
	k.t.Helper()
	request := graphhistory.ClearRequest{Environment: environment, Before: "", MaxRows: 0, Abandon: false}
	for range attempts {
		result, err := k.b.Clear(k.ctx, request)
		k.must("Clear", err)
		request.Before = result.Before
		if !result.More {
			return request.Before
		}
	}
	k.t.Fatalf("a clear of an environment did not end in %d steps", attempts)
	return ""
}

// farWorld is two referrers of one environment that refer to a value that a holder of another environment held for a time, and what the history of that other
// environment forgot of it: the holder stopped holding the value and the environment was cleared, so that no key of it remains and its history starts after the
// time. at is an instant at which the referrers were linked to the holder, and from one before the holder was recorded.
type farWorld struct {
	k         *kit
	near, far graphhistory.Population
	r0, r1    graphhistory.Ref
	from, at  graphhistory.Instant
	fence     graphhistory.Instant
}

func (k *kit) farWorld() *farWorld {
	far := k.otherEnvironment()
	world := &farWorld{
		k: k, near: k.pop(typeReferrers), far: graphhistory.Population{Environment: far, Type: typeHolders, Scope: ""},
		r0: ref(k.pop(typeReferrers), nameR0), r1: ref(k.pop(typeReferrers), nameR1), from: "", at: "", fence: "",
	}
	k.rules(ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong))
	k.list(world.near, keyed("", nameR0, "1", referring(kindID, valueV1)), keyed("", nameR1, "1", referring(kindID, valueV1)))
	world.from = k.mark()
	k.list(world.far, keyed("", nameH0, "1", held(kindID, valueV1)))
	world.at = k.mark()
	k.give(world.far, []graphhistory.Upsert{keyed("", nameH0, "1")})
	k.settle()
	world.fence = k.clearEnvironment(far)
	k.list(world.far, upsert("", nameH0, "1"))
	k.settle()
	return world
}

func sentenceLinkedReadsDependOnEveryEnvironmentOfTheList(t T, harness Harness) {
	k := start(t, harness)
	w := k.farWorld()
	// A read of the time when the referrers were linked to the holder crosses a link that the history of the other environment forgot with its keys. Neither end of
	// the link is returned, so no node of the answer is of that environment, and what says that the history of the read reaches before its start is the list: the
	// read depends on the start of the history of every environment that the list holds.
	reads := []struct {
		name string
		read func(allow []graphhistory.Population, links bool) graphhistory.Coverage
	}{
		{"a neighbourhood", func(allow []graphhistory.Population, links bool) graphhistory.Coverage {
			return k.neighbourhoodOf(allow, w.r0, w.at, 1, 1, links).Coverage
		}},
		{"a path", func(allow []graphhistory.Population, links bool) graphhistory.Coverage {
			return k.path(graphhistory.PathQuery{
				From: w.r0, To: w.r1, Direction: graphhistory.PathAny, At: w.at, MaxHops: 0, Relationships: nil, Links: links, Allow: allow,
			}).Coverage
		}},
		{"the changes around a resource", func(allow []graphhistory.Population, links bool) graphhistory.Coverage {
			return k.changesAround(allow, w.r0, w.from, "", links).Coverage
		}},
		{"a diff", func(allow []graphhistory.Population, links bool) graphhistory.Coverage {
			return k.diff(allow, w.r0, w.from, "", links).Coverage
		}},
		{"a linked read", func(allow []graphhistory.Population, links bool) graphhistory.Coverage {
			query := linkedQuery(allow, []graphhistory.Ref{w.r0}, typeHolders)
			query.At, query.Links = w.at, links
			return k.linked(query).Coverage
		}},
	}
	both, near := []graphhistory.Population{w.near, w.far}, []graphhistory.Population{w.near}
	for _, reading := range reads {
		if coverage := reading.read(both, true); !coverage.BeforeHistoryStart || compareInstants(coverage.HistoryStart, w.fence) < 0 {
			t.Errorf("%s that crosses links, of an instant before the history of the environment that holds what the keys join starts, at %s, says %+v", reading.name, w.fence, coverage)
		}
		if coverage := reading.read(both, false); coverage.BeforeHistoryStart {
			t.Errorf("%s that crosses no links says it reaches before the history start: %+v", reading.name, coverage)
		}
		// A list that does not hold the environment says nothing of the history of it.
		if coverage := reading.read(near, true); coverage.BeforeHistoryStart {
			t.Errorf("%s that crosses links, of a list that leaves out the other environment, says it reaches before the history start: %+v", reading.name, coverage)
		}
	}
}
