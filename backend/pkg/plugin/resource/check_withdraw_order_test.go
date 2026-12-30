package resource

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// endsAfter is a context that is ended once it was asked for its error a number of times.
type endsAfter struct {
	context.Context
	left atomic.Int32
}

func (c *endsAfter) Err() error {
	if c.left.Add(-1) >= 0 {
		return nil
	}
	return context.Canceled
}

// endedMidway runs do on a follower that stands when do begins and is ended before it asks again.
func endedMidway(f *checkFollower, do func()) {
	before := f.ctx
	ending := &endsAfter{Context: before}
	ending.left.Store(1)
	f.ctx = ending
	do()
	f.ctx = before
}

func modeSchema(mark, revision string) resourcev2.SchemaBinding {
	binding := inlineSchemaBinding(`{"type":"object","properties":{"spec":{"type":"object","properties":{
		"mode":{"type":"string"` + mark + `},"replicas":{"type":"integer"},
		"token":{"type":"string","writeOnly":true},
		"pin":{"type":"integer","format":"password","x-sensitive":true}}}}}`)
	binding.Revision = &revision
	return binding
}

func listedCanary(t *testing.T) *checkRig {
	t.Helper()
	rig := newCheckRig(t)
	rig.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
		return modeSchema("", "schema:r1"), nil
	}
	loadChecks(t, rig, bodyCheck("mode", `has(self.body.spec.mode)`, map[string]string{"mode": "self.body.spec.mode"}))
	rig.start(t, "p1", checkRigConnection)
	rig.listBody(t, checkBody("canary-mode"))
	require.NotNil(t, rig.found("mode"))
	return rig
}

func requireNoCanary(t *testing.T, rig *checkRig) {
	t.Helper()
	for _, state := range []checks.State{checks.StateOpen, checks.StateResolved} {
		for f := range rig.host.engine.Findings(checks.Query{State: state}).All() {
			assert.NotContains(t, fmt.Sprint(f.Evidence, f.Message), "canary")
		}
	}
}

// A withdrawal that did not happen is made by whoever takes the schema next.
func TestASchemaIsKeptOnlyOnceWhatItHidesIsWithdrawn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := listedCanary(t)
		f, _ := rig.host.follower(checkRigKey(), "pods")
		hidden := f.schema
		hidden.places.Paths = append(hidden.places.Paths[:0:0], f.schema.places.Paths[:1]...)

		endedMidway(f, func() { f.adopt(hidden) })

		rig.host.mu.Lock()
		kept := f.conn.schemas["pods"]
		rig.host.mu.Unlock()
		assert.False(t, kept.samePlaces(hidden), "the schema was kept though nothing was withdrawn")
		f.adopt(hidden)
		rig.judge()
		requireNoCanary(t, rig)
	})
}

func TestAnAuthorityIsKeptOnlyOnceWhatWasFoundUnderTheOldOneIsWithdrawn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := listedCanary(t)
		f, _ := rig.host.follower(checkRigKey(), "pods")
		rig.host.mu.Lock()
		f.conn.authorities["pods"] = "an authority of before"
		rig.host.mu.Unlock()

		endedMidway(f, func() {
			f.publish(checkPass{complete: true, rows: map[string]checkRow{}})
		})

		rig.host.mu.Lock()
		defer rig.host.mu.Unlock()
		assert.Equal(t, "an authority of before", f.conn.authorities["pods"])
	})
}

// A revision another reader committed reaches the checks, though no source session saw it.
func TestARevisionTheHostCommitsReadsTheSchemaAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := listedCanary(t)
		rig.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
			return modeSchema(`,"writeOnly":true`, "schema:r2"), nil
		}
		rig.provider.mu.Lock()
		declarations := rig.provider.declarations
		rig.provider.mu.Unlock()
		rig.provider.set("r2", declarations)

		_, _, err := rig.ctrl.ObserveCatalog(testInvocationContext(), "p1", resourcev2.AccessRoute{Connection: checkRigConnection})
		require.NoError(t, err)
		rig.judge()
		rig.answerBodies(t, checkBody("canary-mode"))

		requireNoCanary(t, rig)
	})
}

func TestASchemaRefusedForGoodWithdrawsAndIsAskedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := listedCanary(t)
		var reads atomic.Int32
		rig.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
			reads.Add(1)
			return resourcev2.SchemaBinding{}, resourcev2.NewError("UNSUPPORTED", "no schema")
		}
		rig.changed("r2")
		rig.answerBodies(t, checkBody("canary-mode"))
		time.Sleep(time.Hour)
		rig.judge()

		requireNoCanary(t, rig)
		assert.EqualValues(t, 1, reads.Load())
		assert.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageNoBody}}, rig.coverage())
	})
}

// A label that the type withholds can be read in the body, and no host knows where.
func TestATypeThatWithholdsLabelsHasNoBody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		rig.provider.declare("pods", ingestPodFacts(), &resourcev2.HistoryPolicy{Sensitive: false, WithholdLabelValues: []string{"owner"}})
		schemaOf(rig.provider, checkBodySchema)
		loadChecks(t, rig, bodyCheck("broken", `self.body.spec.mode == "broken"`, nil))
		rig.start(t, "p1", checkRigConnection)
		rig.listBody(t, checkBody("broken"))

		assert.Zero(t, rig.findings().Len())
		assert.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageWithheld}}, rig.coverage())
	})
}

func TestABodyThatDoesNotFitItsSchemaIsNotRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, checkBodySchema)
		loadChecks(t, rig, bodyCheck("mode", `has(self.body.spec.mode)`, nil))
		rig.start(t, "p1", checkRigConnection)
		body := checkBody("")
		body["spec"].Map["mode"] = resourcev2.Value{Kind: "int64", Int: "1"}
		rig.listBody(t, body)

		require.Zero(t, rig.findings().Len())
	})
}

// A follower that was ended takes no schema, and tells the engine nothing of it.
func TestAnEndedFollowerAdoptsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := listedCanary(t)
		f, _ := rig.host.follower(checkRigKey(), "pods")
		other := f.schema
		other.places.Everything = true
		ended, cancel := context.WithCancel(f.ctx)
		cancel()
		before := f.ctx
		f.ctx = ended

		f.adopt(other)

		f.ctx = before
		rig.host.mu.Lock()
		kept := f.conn.schemas["pods"]
		rig.host.mu.Unlock()
		assert.False(t, kept.places.Everything)
		require.NotNil(t, rig.found("mode"))
	})
}

// A writer that claims a type again leaves nothing declared of its bodies until the schema is read.
func TestAClaimDeclaresNothingOfTheBodies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := listedCanary(t)
		f, _ := rig.host.follower(checkRigKey(), "pods")
		env, err := rig.host.feed.Schema(t.Context(), f.connection, "pods")
		require.NoError(t, err)
		require.NotNil(t, env.Body)

		rig.host.feed.claim(f.connection, "pods", f.stands)

		env, err = rig.host.feed.Schema(t.Context(), f.connection, "pods")
		require.NoError(t, err)
		require.Nil(t, env.Body)
	})
}
