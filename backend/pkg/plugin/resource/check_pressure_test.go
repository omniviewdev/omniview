package resource

import (
	"context"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A limit that is not the document's own is room the host or the plugin lacks at the moment: it is asked again.
func TestASchemaRefusedForRoomIsAskedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		var reads atomic.Int32
		rig.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
			if reads.Add(1) == 1 {
				return resourcev2.SchemaBinding{}, resourcev2.NewError("RESOURCE_LIMIT", "the store is full")
			}
			return inlineSchemaBinding(checkBodySchema), nil
		}
		loadChecks(t, rig, bodyCheck("broken", `self.body.spec.mode == "broken"`, nil))
		rig.start(t, "p1", checkRigConnection)
		rig.listBody(t, checkBody("broken"))

		time.Sleep(time.Minute)
		rig.judge()

		require.NotNil(t, rig.found("broken"))
	})
}

// While the plugin does not answer for the schema of a newer catalog, what was found is not confirmed by it.
func TestATypeWhoseNewSchemaIsNotAnsweredWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := listedCanary(t)
		require.Empty(t, rig.coverage())
		rig.provider.ResolveSchemaFunc = func(ctx context.Context, _ resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
			<-ctx.Done()
			return resourcev2.SchemaBinding{}, ctx.Err()
		}

		rig.changed("r2")

		require.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageWaiting}}, rig.coverage())
	})
}

// endedInTheWithdrawal is a context that is ended for the engine's withdrawal and for nobody else.
type endedInTheWithdrawal struct{ context.Context }

func (c endedInTheWithdrawal) Err() error {
	callers := make([]uintptr, 8)
	frames := runtime.CallersFrames(callers[:runtime.Callers(2, callers)])
	for {
		frame, more := frames.Next()
		if strings.HasSuffix(frame.Function, "checks.(*Engine).WithdrawType") {
			return context.Canceled
		}
		if !more {
			return c.Context.Err()
		}
	}
}

// The answer of the withdrawal is what keeps the schema back, also for a follower that still stands after it.
func TestASchemaWhoseWithdrawalDidNotHappenIsNotKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := listedCanary(t)
		f, _ := rig.host.follower(checkRigKey(), "pods")
		hidden := f.schema
		hidden.places.Paths = append(hidden.places.Paths[:0:0], f.schema.places.Paths[:1]...)
		before := f.ctx
		f.ctx = endedInTheWithdrawal{before}

		f.adopt(hidden)

		f.ctx = before
		rig.host.mu.Lock()
		defer rig.host.mu.Unlock()
		assert.False(t, f.conn.schemas["pods"].samePlaces(hidden))
	})
}

// A catalog of another binding is committed on its own path, and tells the checks too.
func TestARevisionOfAnotherBindingTheHostCommitsReachesTheChecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		shaped := shapeCatalog(rig.provider)
		rig.start(t, "p1", checkRigConnection)
		rig.judge()
		rig.host.mu.Lock()
		before := rig.host.connections[checkRigKey()].seen
		rig.host.mu.Unlock()
		binding := bindingTestEpoch(t)
		shaped.mu.Lock()
		shaped.binding = binding
		shaped.mu.Unlock()

		_, _, _ = rig.ctrl.ObserveCatalog(testInvocationContext(), "p1", resourcev2.AccessRoute{Connection: checkRigConnection})
		synctest.Wait()

		rig.host.mu.Lock()
		defer rig.host.mu.Unlock()
		require.NotEqual(t, before, rig.host.connections[checkRigKey()].seen)
	})
}
