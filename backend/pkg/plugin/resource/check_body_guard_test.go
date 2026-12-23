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

func heldOf(f *checkFollower) sourceMember {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, row := range f.rows {
		return row.held
	}
	return sourceMember{}
}

func refsOf(m sourceMember) int {
	m.ref.mu.Lock()
	defer m.ref.mu.Unlock()
	return m.ref.refs
}

// A new revision of the catalog that changes nothing of a type's schema reads it again and replaces nothing.
func TestANewRevisionWithTheSameSchemaKeepsTheFollower(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		var reads atomic.Int32
		rig.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
			reads.Add(1)
			return inlineSchemaBinding(checkBodySchema), nil
		}
		loadChecks(t, rig, bodyCheck("broken", `self.body.spec.mode == "broken"`, nil))
		rig.start(t, "p1", checkRigConnection)
		rig.listBody(t, checkBody("broken"))
		f, _ := rig.host.follower(checkRigKey(), "pods")
		member := heldOf(f)
		before := reads.Load()
		judged := rig.host.engine.Evaluations()

		rig.changed("r2")
		time.Sleep(time.Second)
		rig.judge()

		after, _ := rig.host.follower(checkRigKey(), "pods")
		assert.Same(t, f, after)
		assert.Greater(t, reads.Load(), before, "the schema of the new revision is read")
		assert.Equal(t, member.ref, heldOf(after).ref)
		assert.Equal(t, judged, rig.host.engine.Evaluations(), "nothing is judged again")
		require.NotNil(t, rig.found("broken"))
		assert.False(t, rig.found("broken").IsStale())
		assert.Empty(t, rig.coverage())
	})
}

// What the new schema may mark sensitive is not read by the old one while the new one is on its way.
func TestNoMemberIsReadByTheOldSchemaWhileTheNewOneIsRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, checkBodySchema)
		loadChecks(t, rig, bodyCheck("mode", `has(self.body.spec.mode)`, map[string]string{"mode": "self.body.spec.mode"}))
		rig.start(t, "p1", checkRigConnection)
		open := rig.listBody(t, checkBody("fine"))
		require.NotNil(t, rig.found("mode"))

		rig.provider.ResolveSchemaFunc = func(ctx context.Context, _ resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
			<-ctx.Done()
			return resourcev2.SchemaBinding{}, ctx.Err()
		}
		rig.changed("r2")
		ingestChanged(open, ingestObservation(open, "one", "uid-1", checkBody("canary-mode"), nil))
		rig.judge()

		for f := range rig.host.engine.Findings(checks.Query{}).All() {
			assert.NotContains(t, fmt.Sprint(f.Evidence), "canary")
		}
	})
}

func TestASchemaThatArrivesAfterTheListingIsJudged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		release := make(chan struct{})
		rig.provider.ResolveSchemaFunc = func(ctx context.Context, _ resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
			select {
			case <-release:
			case <-ctx.Done():
			}
			return inlineSchemaBinding(checkBodySchema), nil
		}
		loadChecks(t, rig, bodyCheck("broken", `self.body.spec.mode == "broken"`, nil))
		rig.start(t, "p1", checkRigConnection)
		rig.listBody(t, checkBody("broken"))
		require.Zero(t, rig.findings().Len())

		close(release)
		rig.judge()

		require.NotNil(t, rig.found("broken"))
	})
}

func TestASchemaThatCouldNotBeReadIsReadAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		var reads atomic.Int32
		rig.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
			if reads.Add(1) == 1 {
				return resourcev2.SchemaBinding{}, resourcev2.NewError("UNAVAILABLE", "not now")
			}
			return inlineSchemaBinding(checkBodySchema), nil
		}
		loadChecks(t, rig, bodyCheck("broken", `self.body.spec.mode == "broken"`, nil))
		rig.start(t, "p1", checkRigConnection)
		rig.listBody(t, checkBody("broken"))

		time.Sleep(time.Minute)
		rig.judge()

		require.NotNil(t, rig.found("broken"))
		require.Empty(t, rig.coverage())
	})
}

// The declarations the engine compiled against are replaced with the schema.
func TestAMemberDeclaredByANewSchemaIsRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		zoned := func(kind, revision string) {
			rig.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
				binding := inlineSchemaBinding(`{"type":"object","properties":{"spec":{"type":"object","properties":{
					"mode":{"type":"string"},"replicas":{"type":"integer"},"zone":{"type":"` + kind + `"},
					"token":{"type":"string","writeOnly":true},
					"pin":{"type":"integer","format":"password","x-sensitive":true}}}}}`)
				binding.Revision = &revision
				return binding, nil
			}
		}
		zoned("integer", "schema:r1")
		loadChecks(t, rig, bodyCheck("zone", `self.body.spec.zone == "a"`, nil))
		rig.start(t, "p1", checkRigConnection)
		body := checkBody("fine")
		body["spec"].Map["zone"] = resourcev2.Value{Kind: "string", String: "a"}
		rig.listBody(t, body)
		require.Zero(t, rig.findings().Len())

		zoned("string", "schema:r2")
		rig.changed("r2")
		rig.answerBodies(t, body)

		require.NotNil(t, rig.found("zone"))
	})
}

func TestATypeWhoseBodiesAllFailAdmissionSaysNoBody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, checkBodySchema)
		loadChecks(t, rig, bodyCheck("broken", `self.body.spec.mode == "broken"`, nil))
		rig.start(t, "p1", checkRigConnection)
		open := rig.listBody(t, map[string]resourcev2.Value{"spec": {Kind: "string", String: "not a map"}})

		require.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageNoBody}}, rig.coverage())

		ingestChanged(open, ingestObservation(open, "one", "uid-1", checkBody("fine"), nil))
		rig.judge()
		require.Empty(t, rig.coverage(), "one that is admitted says the type is read")
	})
}

// A badge is read against the member's receipt, which any change moves: what was read between the change and its
// publication showed none, and is read again.
func TestAChangeOfTheBodyAloneWakesTheGraphOfABadgedMember(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var woken atomic.Int32
		rig := newCheckRigWith(t, func(string, string) { woken.Add(1) })
		schemaOf(rig.provider, checkBodySchema)
		loadChecks(t, rig, bodyCheck("set", `has(self.body.spec.mode)`, nil))
		rig.start(t, "p1", checkRigConnection)
		open := rig.listBody(t, checkBody("one"))
		require.NotNil(t, rig.found("set"))
		// The publication that follows a finding wakes for it once more.
		ingestChanged(open, ingestObservation(open, "one", "uid-1", checkBody("two"), nil))
		rig.judge()
		before := woken.Load()

		ingestChanged(open, ingestObservation(open, "one", "uid-1", checkBody("three"), nil))
		rig.judge()

		require.NotNil(t, rig.found("set"))
		assert.Greater(t, woken.Load(), before)
	})
}

func TestWhatARemovedOrUnreadRowHoldsIsLetGo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, checkBodySchema)
		loadChecks(t, rig, bodyCheck("broken", `self.body.spec.mode == "broken"`, nil))
		rig.start(t, "p1", checkRigConnection)
		open := rig.listBody(t, checkBody("fine"))
		f, _ := rig.host.follower(checkRigKey(), "pods")
		removed := heldOf(f)
		require.NotNil(t, removed.ref)

		reference := sourceTestRecord(open.request.Target, "one", "uid-1").Reference
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{
			{Kind: resourcev2.SourceChangeRemove, Observation: nil, Reference: &reference, SourceRevision: nil},
		}}})
		rig.judge()
		require.Zero(t, refsOf(removed), "removed")

		ingestChanged(open, ingestObservation(open, "one", "uid-2", checkBody("fine"), nil))
		rig.judge()
		kept := heldOf(f)
		require.NotNil(t, kept.ref)
		held := refsOf(kept)

		// What a read staged and the follower does not take, and what was published, are both let go.
		for _, pass := range []checkPass{{waiting: true}, {complete: false, reason: CheckCoverageIncomplete}} {
			kept.retain()
			other := kept
			pass.rows = map[string]checkRow{"staged": {receipt: "", subject: checks.Subject{}, held: other}}
			f.publish(pass)
		}
		synctest.Wait()

		require.Equal(t, held-1, refsOf(kept))
	})
}

func TestABatchWithBodiesIsForAWriterThatReadsThem(t *testing.T) {
	connection := checks.Connection{ID: "c", Provider: "p"}
	subjects := []checks.Subject{{Connection: "c", Provider: "p", Type: "t", Key: "k", BodyRevision: "1"}}

	assert.True(t, graphCheckBatchFits(connection, "t", subjects, true))
	assert.False(t, graphCheckBatchFits(connection, "t", subjects, false))
}
