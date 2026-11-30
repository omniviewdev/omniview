package resource

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/extensionread"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// newBoundedHarness settles owed Gets as one read of one connection. Reads built on the same bounds share its slots and
// its memo, as the reads of one plugin generation do.
func newBoundedHarness(ctx context.Context, bounds *evidenceBounds, connection string, get getterFunc) *relatedEvidence {
	return &relatedEvidence{
		ctx: ctx, principal: "principal", route: resourcev2.AccessRoute{Connection: connection}, getter: get, bounds: bounds,
		replies: evidenceReplies{remaining: maxEvidenceTotalReplyBytes},
	}
}

// memoJobs are owed jobs that name themselves for the memo, as a read names them.
func memoJobs(ctx context.Context, n int) []*lookupJob {
	jobs := owedJobs(ctx, n)
	for _, job := range jobs {
		job.memo = verifiedCitation{principal: "principal", connection: "west", address: job.get.Reference.Address.ID, incarnation: *job.get.Reference.Incarnation}
	}
	return jobs
}

func gotten(f *brokerFixture) int {
	return f.provider.getsOf(brokerRelatedType) + f.provider.getsOf(brokerSiblingType)
}

// A Get that fails moves no bytes, so it gives back its whole reservation: a read whose first 40 Gets are refused or
// fail still verifies the other 89, where keeping each 256 KiB would have spent the 8 MiB after 32 of them.
func TestExtensionReadLookupGivesBackTheReservationOfAGetThatFailed(t *testing.T) {
	const failingFirst = 40
	for _, code := range []string{"PERMISSION_DENIED", "FORBIDDEN", "NOT_FOUND", "UNAUTHORIZED", "UNAVAILABLE", "INTERNAL"} {
		t.Run(code, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second) // a leaked slot fails an assertion instead of hanging the test
			defer cancel()
			var started atomic.Int32
			e := newLookupHarness(ctx, func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
				started.Add(1)
				index, _ := strconv.Atoi(strings.TrimPrefix(request.Reference.Address.ID, "object-"))
				if index < failingFirst {
					return resourcev2.Record{}, resourcev2.NewError(code, "private reason")
				}
				return objectRecord(request), nil
			})
			jobs := owedJobs(ctx, maxEvidenceLookups)
			e.lookup(jobs)
			allowed, refused := settled(t, jobs)
			require.EqualValues(t, maxEvidenceLookups, started.Load(), "every Get ran: none was skipped for want of reply bytes")
			require.Equal(t, maxEvidenceLookups-failingFirst, allowed)
			require.Equal(t, failingFirst, refused)
		})
	}
}

// Every read of one connection of one plugin generation shares its eight slots, however many windows and reads there
// are; another connection has slots of its own.
func TestExtensionReadLookupSharesAConnectionsSlotsAcrossReads(t *testing.T) {
	for _, tc := range []struct {
		name, other string
		peak        int64
		elapsed     time.Duration
	}{
		{"two reads of one connection", "west", evidenceLookupWorkers, 10 * time.Second},
		{"two reads of two connections", "east", 2 * evidenceLookupWorkers, 5 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				bounds := new(evidenceBounds)
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute) // a leaked slot fails an assertion instead of hanging the test
				defer cancel()
				var inflight, peak atomic.Int64
				get := func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
					raise(&peak, inflight.Add(1))
					defer inflight.Add(-1)
					time.Sleep(time.Second)
					return objectRecord(request), nil
				}
				var reads sync.WaitGroup
				start := time.Now()
				for _, connection := range []string{"west", tc.other} {
					e := newBoundedHarness(ctx, bounds, connection, get)
					jobs := owedJobs(context.Background(), 5*evidenceLookupWorkers)
					reads.Go(func() { e.lookup(jobs) })
				}
				reads.Wait()
				require.Equal(t, tc.elapsed, time.Since(start))
				require.Equal(t, tc.peak, peak.Load(), "the Gets in flight at once")
			})
		})
	}
}

// A read that finds every slot of its connection taken until its deadline margin verifies nothing and says so: its page
// is partial, and the host did not fail it.
func TestExtensionReadLookupAReadThatCannotGetASlotInTimeIsPartial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bounds := new(evidenceBounds)
		release := make(chan struct{})
		busy := newBoundedHarness(context.Background(), bounds, "west", func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
			<-release // another read keeps every slot of the connection
			return objectRecord(request), nil
		})
		var other sync.WaitGroup
		defer func() { // however the test ends, the read that holds the slots finishes
			close(release)
			other.Wait()
		}()
		other.Go(func() { busy.lookup(owedJobs(context.Background(), evidenceLookupWorkers)) })
		synctest.Wait()

		ctx, cancel := context.WithTimeout(context.Background(), extensionReadTimeout)
		defer cancel()
		var asked atomic.Int32
		starved := newBoundedHarness(ctx, bounds, "west", func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
			asked.Add(1)
			return objectRecord(request), nil
		})
		jobs := owedJobs(ctx, 10)
		start := time.Now()
		starved.lookup(jobs)
		require.Equal(t, extensionReadTimeout-evidenceDeadlineMargin, time.Since(start), "it waited for a slot until the margin")
		require.NoError(t, ctx.Err(), "and was still inside its own deadline, so it answers")
		require.Zero(t, asked.Load())
		allowed, refused := settled(t, jobs)
		require.Zero(t, allowed)
		require.Equal(t, 10, refused)
		require.True(t, starved.limited, "coverage says the Gets did not happen")
	})
}

func TestExtensionReadMemoServesOnlyTheSamePersonConnectionAndObject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var bounds evidenceBounds
		key := verifiedCitation{principal: "me", connection: "west", epoch: 3, address: "native::Related/pod-1", incarnation: "uid-1"}
		bounds.remember(key, time.Now())
		require.True(t, bounds.isVerified(key, time.Now()))
		with := func(change func(*verifiedCitation)) verifiedCitation {
			other := key
			change(&other)
			return other
		}
		for name, other := range map[string]verifiedCitation{
			"another person":                  with(func(c *verifiedCitation) { c.principal = "you" }),
			"another connection":              with(func(c *verifiedCitation) { c.connection = "east" }),
			"the connection was reconfigured": with(func(c *verifiedCitation) { c.epoch++ }),
			"another object":                  with(func(c *verifiedCitation) { c.address = "native::Related/pod-2" }),
			"a name that another object took": with(func(c *verifiedCitation) { c.incarnation = "uid-2" }),
		} {
			require.False(t, bounds.isVerified(other, time.Now()), name)
		}
		time.Sleep(evidenceMemoTTL - time.Nanosecond)
		require.True(t, bounds.isVerified(key, time.Now()), "inside its TTL")
		time.Sleep(time.Nanosecond)
		require.False(t, bounds.isVerified(key, time.Now()), "at its TTL")
	})
}

func TestExtensionReadMemoNeverHoldsMoreThanItsBoundAndMakesRoomWhenEntriesExpire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var bounds evidenceBounds
		citation := func(i int) verifiedCitation {
			return verifiedCitation{principal: "me", connection: "west", address: strconv.Itoa(i), incarnation: "uid"}
		}
		for i := range 2 * maxEvidenceMemo {
			bounds.remember(citation(i), time.Now())
		}
		require.Len(t, bounds.verified, maxEvidenceMemo)
		time.Sleep(evidenceMemoTTL + time.Second)
		bounds.remember(citation(-1), time.Now())
		require.Len(t, bounds.verified, 1, "what expired made room")
		require.True(t, bounds.isVerified(citation(-1), time.Now()))
	})
}

// Only an object the owner returned is kept. A refusal and a failure are asked again by the next read.
func TestExtensionReadMemoKeepsOnlyWhatWasVerified(t *testing.T) {
	bounds := new(evidenceBounds)
	e := newBoundedHarness(context.Background(), bounds, "west", func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
		switch request.Reference.Address.ID {
		case "object-0":
			return resourcev2.Record{}, resourcev2.NewError("PERMISSION_DENIED", "private reason")
		case "object-1":
			return resourcev2.Record{}, resourcev2.NewError("FORBIDDEN", "private reason")
		case "object-2":
			return resourcev2.Record{}, resourcev2.NewError("UNAVAILABLE", "private reason")
		}
		return objectRecord(request), nil
	})
	jobs := memoJobs(context.Background(), 6)
	e.lookup(jobs)
	for i, job := range jobs {
		require.Equal(t, i >= 3, bounds.isVerified(job.memo, time.Now()), job.get.Reference.Address.ID)
	}
}

func TestExtensionReadAVerificationIsNeverServedToAnotherPersonOrConfiguration(t *testing.T) {
	bounds := new(evidenceBounds)
	read := func(principal, connection string, epoch uint64) *relatedEvidence {
		ctx := context.WithValue(context.Background(), sourceEpochKey{}, sourceEpochSnapshot{Connection: connection, Epoch: epoch})
		return &relatedEvidence{ctx: ctx, principal: principal, route: resourcev2.AccessRoute{Connection: connection}, bounds: bounds}
	}
	verification := func(e *relatedEvidence, incarnation string) verifiedCitation {
		citation, _ := e.verification("pods/web-1", incarnation)
		return citation
	}
	bounds.remember(verification(read("me", "west", 1), "uid"), time.Now())
	served := func(e *relatedEvidence, incarnation string) bool {
		return bounds.isVerified(verification(e, incarnation), time.Now())
	}
	assert.True(t, served(read("me", "west", 1), "uid"), "the same person, connection and configuration")
	assert.False(t, served(read("you", "west", 1), "uid"), "another person")
	assert.False(t, served(read("me", "east", 1), "uid"), "another connection")
	assert.False(t, served(read("me", "west", 2), "uid"), "the connection was reconfigured")
	assert.False(t, served(read("me", "west", 1), "another-uid"), "a name that another object took")
}

// The memo and the slots live on the generation: a replaced generation starts with nothing verified and slots of its own.
func TestExtensionReadBoundsBelongToAGeneration(t *testing.T) {
	old, replacement := new(pluginState), new(pluginState)
	read := func(generation *pluginState) *relatedEvidence {
		return newRelatedEvidence(context.Background(), nil, "owner", resourcev2.ResourceReference{}, resourcev2.AccessRoute{Connection: "west"}, generation, resourcev2.Catalog{}, nil)
	}
	key := verifiedCitation{principal: "me", connection: "west", address: "a", incarnation: "u"}
	old.evidence.remember(key, time.Now())
	require.Same(t, &old.evidence, read(old).bounds)
	require.True(t, read(old).bounds.isVerified(key, time.Now()))
	require.False(t, read(replacement).bounds.isVerified(key, time.Now()), "a replaced generation verified nothing")
	require.NotEqual(t, old.evidence.slotsOf("west"), replacement.evidence.slotsOf("west"), "and has slots of its own")
}

// The second read of a selected object, from a tab mounted again or an update of the object, costs no Get for neighbors
// that did not change.
func TestExtensionReadASecondReadInsideTheTTLMakesNoGetsForNeighborsThatDidNotChange(t *testing.T) {
	f := newServiceFixture(t, serviceNeighbors(60))
	first := f.read()
	require.Equal(t, "ready", first.State)
	require.Equal(t, "complete", first.Page.Coverage)
	require.Len(t, first.Page.Rows, 62)
	require.Equal(t, 62, gotten(f), "one Get for each Pod, the slice and the Ingress")
	require.Equal(t, first, f.read(), "the same page")
	require.Equal(t, 62, gotten(f), "and not one Get for it: every neighbor was verified a moment ago")

	// A name that now belongs to another object is another citation: only it is asked for.
	f.provider.read = func(_ context.Context, in extensionread.Request) (extensionread.Page, error) {
		page := serviceNeighborPage(in, 60)
		for i := range page.Rows {
			if page.Rows[i].Row["label"] == "pod-5" {
				replacement := "pod-5-replacement"
				page.Rows[i].Neighbor.Incarnation = &replacement
			}
		}
		return page, nil
	}
	require.Equal(t, first, f.read())
	require.Equal(t, 63, gotten(f), "one Get, for the Pod that was replaced")
}

// A page that fails whatever its citations turn out to be fails before any Get: one bad row does not cost 129 of them.
func TestExtensionReadAPageThatCannotBeDisclosedCostsNoGet(t *testing.T) {
	for name, damage := range map[string]func(*extensionread.Page){
		"a row that is not scalar":   func(p *extensionread.Page) { p.Rows[4].Row = map[string]any{"label": map[string]any{"private": true}} },
		"a row with an extra field":  func(p *extensionread.Page) { p.Rows[4].Row["extra"] = 1.0 },
		"a row that cites nothing":   func(p *extensionread.Page) { p.Rows[4].Evidence = nil },
		"a coverage that is no word": func(p *extensionread.Page) { p.Coverage = "everything" },
		"more rows than a page holds": func(p *extensionread.Page) {
			for range maxRelatedRows {
				p.Rows = append(p.Rows, p.Rows[0])
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newServiceFixture(t, func(in extensionread.Request) extensionread.Page {
				page := serviceNeighborPage(in, 30)
				damage(&page)
				return page
			})
			require.Equal(t, ExtensionReadResult{State: "failed"}, f.read())
			require.Zero(t, gotten(f), "nothing was verified for a page that fails")
		})
	}
}
