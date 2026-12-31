package resource

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// The tests of what a narrowing ends at once, of what is known of a type until its findings are withdrawn, and of what a
// covered type proves.

func checkRigKey() ingestConnectionKey {
	return ingestConnectionKey{pluginID: "p1", connection: checkRigConnection}
}

// shapedCatalog is a plugin whose next revision a test shapes: change says what each type is in it, and whether it has it.
type shapedCatalog struct {
	mu     sync.Mutex
	change func(*resourcev2.ResourceType) bool
	// binding, when set, is the client binding of the revisions from here on.
	binding string
}

func shapeCatalog(provider *ingestProvider) *shapedCatalog {
	shaped := new(shapedCatalog)
	inner := provider.currentCatalog()
	provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog, err := inner(ctx, request)
		shaped.mu.Lock()
		defer shaped.mu.Unlock()
		if err == nil && shaped.binding != "" {
			catalog.Revision, err = resourcev2.BindCatalogRevision(shaped.binding, catalog.Revision)
		}
		if err != nil || shaped.change == nil {
			return catalog, err
		}
		catalog.Types = slices.Clone(catalog.Types)
		kept := catalog.Types[:0]
		for _, descriptor := range catalog.Types {
			if shaped.change(&descriptor) {
				kept = append(kept, descriptor)
			}
		}
		catalog.Types = kept
		return catalog, nil
	})
	return shaped
}

func (s *shapedCatalog) become(change func(*resourcev2.ResourceType) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.change = change
}

type keptSink struct {
	mu    sync.Mutex
	kinds []checks.TransitionKind
}

func (s *keptSink) Transition(_ context.Context, transition checks.Transition) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kinds = append(s.kinds, transition.Kind)
}

func (*keptSink) Quarantined(context.Context, checks.Quarantine) {}
func (*keptSink) Released(context.Context, checks.Release)       {}

func (s *keptSink) told(kind checks.TransitionKind) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.kinds, kind)
}

// holdsNoValue says that nothing the engine holds, resolved findings with it, quotes the value.
func holdsNoValue(t *testing.T, r *checkRig) {
	t.Helper()
	for _, state := range []checks.State{checks.StateOpen, checks.StateSuppressed, checks.StateResolved} {
		for f := range r.host.engine.Findings(checks.Query{State: state}).All() {
			assert.NotContains(t, f.Message, "Running")
			assert.NotContains(t, fmt.Sprint(f.Evidence), "Running")
		}
	}
}

func TestAWriterWhoseFollowerEndedPublishesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		f, _ := rig.host.follower(checkRigKey(), "pods")
		require.NotNil(t, f)
		var subject checks.Subject
		f.mu.Lock()
		for _, row := range f.rows {
			subject = row.subject
		}
		f.mu.Unlock()
		subject.Key, subject.Version = subject.Key+"-held", subject.Version+1
		population := rig.host.feed.population(f.connection, "pods")

		// The publication is held behind a scan of the type, and the follower is ended meanwhile.
		population.pass.Lock()
		published := make(chan struct{})
		go func() {
			defer close(published)
			f.writer.upsert([]checks.Subject{subject})
		}()
		f.cancel()
		population.pass.Unlock()
		<-published
		rig.judge()

		require.Equal(t, 1, rig.findings().Len())
	})
}

func TestARemovalIsErasedBeforeItsIDIsUsedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		off := false
		require.NoError(t, rig.host.store.SetCheck("p1", checkRigConnection, "p1/a", settings.Check{Enabled: &off}))

		write := rig.host.connectionRemoved("p1", checkRigConnection)
		require.Empty(t, rig.host.store.For("p1", checkRigConnection).Checks, "erased before anything is written")
		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, true))
		write()

		require.True(t, rig.host.store.Off("p1", checkRigConnection), "the new connection stays off")
	})
}

func TestTurningOffEndsAHeldCatalogReadAndOnReadsAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		gate := gateCatalog(rig.provider)
		gate.ownReads = true
		gate.hold()
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		<-gate.entered

		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, true))
		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, false))
		synctest.Wait()

		require.Len(t, gate.entered, 1, "the new read does not wait for the old one")
		gate.release()
		rig.judge()
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		require.Equal(t, 1, rig.findings().Len())
	})
}

func TestNoReadStartsAfterTurningOffReturned(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		gate := gateCatalog(rig.provider)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		allowed := rig.host.background
		// The first call asks for the connection's goroutine, the second for the change of the setting, and the third for
		// the goroutine again, which the change woke.
		held, next := make(chan struct{}), make(chan struct{})
		release := sync.OnceFunc(func() { close(next) })
		t.Cleanup(release)
		var calls atomic.Int32
		rig.host.background = func() bool {
			answer := allowed()
			switch calls.Add(1) {
			case 1:
				<-held
			case 3:
				<-next
			}
			return answer
		}
		// The connection is held between asking whether checks run and acting on it.
		rig.start(t, "p1", checkRigConnection)
		rig.background.Store(false)
		rig.host.SettingsChanged()
		before := gate.calls.Load()

		close(held)
		synctest.Wait()

		require.Equal(t, before, gate.calls.Load(), "no read starts from the answer that was")
		release()
		synctest.Wait()
	})
}

func TestARetryOfAFailedReadEndsWithTheRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		gate := gateCatalog(rig.provider)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		gate.ownReads = true
		gate.refuse(resourcev2.NewError("UNAVAILABLE", "not now"))
		gate.hold()
		rig.start(t, "p1", checkRigConnection)
		<-gate.entered
		gate.release()
		rig.judge()
		require.NotEmpty(t, rig.host.Coverage("p1", checkRigConnection).Unread)
		gate.refuse(nil)
		rig.again(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		gate.ownReads = false
		before := gate.calls.Load()

		time.Sleep(time.Minute)
		rig.judge()

		require.Equal(t, before, gate.calls.Load(), "nothing is left to retry")
	})
}

func TestAStoppingPluginIsNeitherConnectedNorCovered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)

		rig.ctrl.plugins["p1"].cancel()
		coverage := rig.host.Coverage("p1", checkRigConnection)

		require.Equal(t, CheckCoverageUnavailable, coverage.Unread)
		require.Empty(t, coverage.Engine.Rows)
	})
}

func TestASecondCloseWaitsForTheFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sink := &heldSink{resume: make(chan struct{})}
		rig := newCheckRigWith(t, nil, sink)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		open := rig.open(t, "pods")
		ingestSnapshot(open, resourcev2.EnumerationExhausted, ingestObservation(open, "one", "uid-1", nil, nil))
		synctest.Wait()
		first, second := make(chan error, 1), make(chan error, 1)
		go func() { first <- rig.host.Close() }()
		synctest.Wait()

		go func() { second <- rig.host.Close() }()
		synctest.Wait()

		require.Empty(t, second)
		close(sink.resume)
		require.NoError(t, <-first)
		require.NoError(t, <-second)
	})
}

func TestATypeThatLeftAndCameBackSensitiveKeepsNothing(t *testing.T) {
	for name, gone := range map[string]func(*resourcev2.ResourceType) bool{
		"left":       func(d *resourcev2.ResourceType) bool { return d.Type != "pods" },
		"unfollowed": func(d *resourcev2.ResourceType) bool { d.DefaultRepresentation = ""; return true },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newCheckRig(t)
				shaped := shapeCatalog(rig.provider)
				loadEvidenceCheck(t, rig.host.Engine(), "pods")
				rig.start(t, "p1", checkRigConnection)
				rig.list(t, "pods", resourcev2.EnumerationExhausted)
				require.Equal(t, 1, rig.findings().Len())

				shaped.become(gone)
				rig.changed("r2")
				shaped.become(nil)
				secretPods(rig.provider)
				rig.changed("r3")
				rig.answerAll(t)

				holdsNoValue(t, rig)
			})
		})
	}
}

func TestAChangeOfWhatIsReadWithdrawsAndResolvesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sink := new(keptSink)
		rig := newCheckRigWith(t, nil, sink)
		shaped := shapeCatalog(rig.provider)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)

		shaped.become(func(d *resourcev2.ResourceType) bool {
			d.Environment = []resourcev2.EnvironmentIdentity{{Scheme: "cluster", ID: "b", Strength: resourcev2.EnvironmentStrong}}
			return true
		})
		rig.changed("r2")
		ingestSnapshot(rig.open(t, "pods"), resourcev2.EnumerationExhausted)
		rig.judge()

		require.True(t, sink.told(checks.TransitionWithdrawn))
		require.False(t, sink.told(checks.TransitionSubjectGone))
	})
}

func TestARedeclaredLabelThatIsWithheldKeepsNoValue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		require.Empty(t, rig.host.Engine().LoadPacks("p1", []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{{
			ID: "p1/label", Version: "1.0.0", Title: "Labelled", Category: check.CategoryReliability,
			Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: "p1", Type: "pods"},
			When: `self.facts.labels["app"] != ""`, Evidence: map[string]string{"app": `self.facts.labels["app"]`}, Message: "app is {evidence.app}",
		}}}}))
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		require.Equal(t, 1, rig.findings().Len())

		rig.provider.declare("pods", []resourcev2.FactField{{Name: "phase", Kind: resourcev2.FactKindString}},
			&resourcev2.HistoryPolicy{WithholdLabelValues: []string{"app"}})
		rig.changed("r2")
		rig.answerAll(t)

		for _, state := range []checks.State{checks.StateOpen, checks.StateResolved} {
			for f := range rig.host.engine.Findings(checks.Query{State: state}).All() {
				assert.NotContains(t, f.Message, "web")
			}
		}
	})
}

func TestACheckJustTurnedOnIsNotCoveredYet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "nodes")
		off, on := false, true
		require.NoError(t, rig.host.store.SetCheck("p1", checkRigConnection, "p1/phase", settings.Check{Enabled: &off}))
		rig.start(t, "p1", checkRigConnection)
		require.Empty(t, rig.coverage())
		// The connection is held where it computes its table, so that the engine's observation alone cannot name it.
		rig.host.mu.Lock()
		changed := rig.host.changed
		rig.host.changed = nil
		rig.host.mu.Unlock()

		require.NoError(t, rig.host.store.SetCheck("p1", checkRigConnection, "p1/phase", settings.Check{Enabled: &on}))

		require.Equal(t, []CheckTypeCoverage{{Type: "nodes", Reason: CheckCoverageWaiting}}, rig.coverage())
		rig.host.mu.Lock()
		rig.host.changed = changed
		rig.host.mu.Unlock()
	})
}

func TestANewerRevisionThatIsNotReadIsWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		gate := gateCatalog(rig.provider)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		gate.ownReads = true
		gate.hold()

		rig.changed("r2")
		<-gate.entered

		require.Equal(t, CheckCoverageWaiting, rig.host.Coverage("p1", checkRigConnection).Unread)
		require.True(t, rig.read(), "the followers keep running")
		gate.release()
		rig.judge()
	})
}

// A read that answers a revision older than one observed while it ran is read again.
func TestARevisionObservedDuringAReadIsReadAfterIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		shaped := shapeCatalog(rig.provider)
		shaped.become(func(d *resourcev2.ResourceType) bool { return d.Type != "pods" })
		gate := gateCatalog(rig.provider)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		gate.ownReads, gate.late = true, true
		gate.hold()
		rig.start(t, "p1", checkRigConnection)
		<-gate.entered

		// The revision that is being answered has no pods, and the one that is observed meanwhile has.
		shaped.become(nil)
		rig.changed("r2")
		gate.release()
		rig.judge()

		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		require.Empty(t, rig.coverage())
	})
}

func TestACatalogThatChangedUnderAnOpenIsReadAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		// Nobody says that there is another revision.
		rig.provider.mu.Lock()
		rig.provider.revision = "r2"
		rig.provider.mu.Unlock()

		twoChecks(t, rig.host.Engine(), "pods", "nodes")
		rig.judge()
		time.Sleep(time.Minute)
		rig.judge()

		rig.list(t, "nodes", resourcev2.EnumerationExhausted)
		require.Empty(t, rig.coverage())
	})
}

func TestACheckThatReadsBodiesIsNamed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		require.Empty(t, rig.host.Engine().LoadPacks("p1", []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{{
			ID: "p1/body", Version: "1.0.0", Title: "Body", Category: check.CategoryReliability,
			Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: "p1", Type: "pods"},
			Needs: []check.Need{check.NeedBody}, When: `self.body.spec != null`, Message: "Has a body",
		}}}}))
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)

		require.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageNoBody}}, rig.coverage())
	})
}

// A wildcard never judges a sensitive type, also one that a check names, and the type says which checks skip it.
func TestAWildcardNeverJudgesASensitiveType(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		secretPods(rig.provider)
		twoChecks(t, rig.host.Engine(), "pods", "*")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)

		require.Equal(t, 1, rig.findings().Len())
		for f := range rig.findings().All() {
			require.Equal(t, "p1/check-a", f.Check)
		}
		require.Equal(t, []CheckTypeSkip{{Type: "pods", Checks: []string{"p1/check-b"}}},
			rig.host.Coverage("p1", checkRigConnection).Skipped)
	})
}

func TestARefusedCatalogDuringAnOpenEndsTheWholeConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		gate := gateCatalog(rig.provider)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		gate.openError = resourcev2.NewError("FORBIDDEN", "no")
		gate.failOpen.Store(1)

		twoChecks(t, rig.host.Engine(), "pods", "nodes")
		rig.judge()

		require.Equal(t, CheckCoverageDenied, rig.host.Coverage("p1", checkRigConnection).Unread)
		require.Zero(t, rig.findings().Len())
		require.False(t, rig.read())
	})
}

func TestARefusedSessionIsNotOpenedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		var mu sync.Mutex
		opens := 0
		rig.provider.refusing(func(resourcev2.SourceOpenRequest) error {
			mu.Lock()
			defer mu.Unlock()
			opens++
			return resourcev2.NewError("FORBIDDEN", "no")
		})
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.judge()

		time.Sleep(time.Hour)
		rig.judge()

		mu.Lock()
		defer mu.Unlock()
		require.Equal(t, 1, opens)
		require.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageDenied}}, rig.coverage())
	})
}

// A wake that began before a refusal was known is not a reason to ask again: what the follower was decided from has not
// changed.
func TestAWakeThatCrossesARefusalOpensNothingAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		var opens atomic.Int32
		refuse := make(chan struct{})
		rig.provider.refusing(func(resourcev2.SourceOpenRequest) error {
			opens.Add(1)
			<-refuse
			return resourcev2.NewError("FORBIDDEN", "no")
		})
		allowed := rig.host.background
		var hold atomic.Bool
		held := make(chan struct{})
		rig.host.background = func() bool {
			if hold.CompareAndSwap(true, false) {
				<-held
			}
			return allowed()
		}
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.judge()
		require.EqualValues(t, 1, opens.Load())

		// The connection's goroutine is woken and held before it decides, and the refusal arrives meanwhile.
		hold.Store(true)
		rig.host.mu.Lock()
		rig.host.connections[checkRigKey()].wake()
		rig.host.mu.Unlock()
		synctest.Wait()
		close(refuse)
		rig.judge()
		close(held)
		rig.judge()

		require.EqualValues(t, 1, opens.Load())
		require.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageDenied}}, rig.coverage())

		// A reconnect is one.
		rig.again(t, "p1", checkRigConnection)
		rig.judge()
		require.EqualValues(t, 2, opens.Load())
	})
}

func TestASessionThatGaveUpIsOpenedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		f, _ := rig.host.follower(checkRigKey(), "pods")
		f.mu.Lock()
		session := f.interest.session
		f.mu.Unlock()

		// As after the reconnects of a window are spent.
		session.mu.Lock()
		session.statusLocked(sourceStateFailed, resourcev2.NewError(scopeCodeResetRequired, "Source reconnect limit reached."))
		session.mu.Unlock()
		rig.judge()
		time.Sleep(time.Hour)
		rig.judge()

		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		require.Empty(t, rig.coverage())
	})
}

func TestAConnectionThatAListingDroppedIsNotConnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		rig.start(t, "p1", checkRigConnection)
		generation := rig.ctrl.plugins["p1"]

		rig.ctrl.profileLocks.plugin("p1").Lock()
		err := rig.ctrl.publishListedConnections(testInvocationContext(), "p1", generation, nil, nil)
		rig.ctrl.profileLocks.plugin("p1").Unlock()
		require.NoError(t, err)
		rig.judge()

		require.False(t, rig.host.Connected("p1", checkRigConnection))
	})
}

// A follower that replaces another starts with nothing: what the other published is not replayed to a new check.
func TestAReplacedFollowerLeavesNothingToReplay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		shaped := shapeCatalog(rig.provider)
		loadEvidenceCheck(t, rig.host.Engine(), "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		require.Equal(t, 1, rig.findings().Len())
		rig.provider.refusing(func(resourcev2.SourceOpenRequest) error { return resourcev2.NewError("FORBIDDEN", "no") })
		secretPods(rig.provider)
		// The type is read another way too, so that no session of it is left to be read and a new one is asked for.
		shaped.become(func(d *resourcev2.ResourceType) bool {
			d.Capabilities = slices.Clone(d.Capabilities)
			for i := range d.Capabilities {
				if d.Capabilities[i].Operation == resourcev2.OperationSourceUpdates {
					d.Capabilities[i].Guarantee = resourcev2.ContinuityGapFree
				}
			}
			return true
		})
		rig.changed("r2")
		require.Zero(t, rig.findings().Len())

		twoChecks(t, rig.host.Engine(), "pods", "*")
		rig.judge()

		require.Zero(t, rig.findings().Len())
	})
}

// A route that is bound again names its objects under another authority. Where the keys hold it, the finding of an
// object that is still there is withdrawn: it was not seen to be gone.
func TestARouteBoundAgainWithdrawsWhatItsAuthorityKeyed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sink := new(keptSink)
		rig := newCheckRigWith(t, nil, sink)
		shaped := shapeCatalog(rig.provider)
		var hint *resourcev2.NativeAuthorityHint
		shape := func(d *resourcev2.ResourceType) bool {
			d.Environment, d.NativeAuthorityHint = nil, hint
			return true
		}
		shaped.become(shape)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		first := rig.list(t, "pods", resourcev2.EnumerationExhausted)
		require.Equal(t, 1, rig.findings().Len())

		binding, err := resourcev2.NewCatalogBindingEpoch()
		require.NoError(t, err)
		shaped.mu.Lock()
		hint = &resourcev2.NativeAuthorityHint{Scheme: "cluster", ID: "again", Continuity: resourcev2.ContinuityConnectionLocal}
		shaped.binding = binding
		shaped.mu.Unlock()
		rig.changed("r2")
		// Any reader of the route has its authorities resolved, which binds it again.
		// The first read under the new binding retires what was admitted under the old one.
		route := resourcev2.AccessRoute{Connection: checkRigConnection}
		for range 2 {
			admission, catalog, readErr := rig.ctrl.routeCatalog(testInvocationContext(), "p1", route)
			require.NoError(t, readErr)
			_, err = rig.ctrl.resolveAuthority(testInvocationContext(), "p1", route, catalog, admission, "pods")
		}
		require.NoError(t, err)
		rig.judge()
		time.Sleep(time.Minute)
		rig.judge()
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		f, _ := rig.host.follower(checkRigKey(), "pods")
		require.NotNil(t, f)
		f.mu.Lock()
		authority := f.interest.target.Authority
		f.mu.Unlock()
		require.NotEqual(t, first.request.Target.Authority, authority, "the route is bound again")

		require.True(t, sink.told(checks.TransitionWithdrawn))
		require.False(t, sink.told(checks.TransitionSubjectGone))
		require.Equal(t, 1, rig.findings().Len())
	})
}

func TestAPublicationThatEndedBeforeItReachedAnObserverIsNotDelivered(t *testing.T) {
	c := checks.Connection{ID: "route", Provider: "provider"}
	f := newCheckFeed()
	sink := new(feedTestSink)
	observeFeedTest(t, f, c, []string{feedTestType}, sink)
	// The follower stands when the rows are taken, and has ended by the time the observers are told.
	var asked atomic.Int32
	writer := f.claim(c, feedTestType, func() bool { return asked.Add(1) == 1 })

	writer.snapshot([]checks.Subject{feedTestSubject(c, "a", 1)})

	sink.want(t)
}

// What a follower's read of the catalog is answered is judged as the connection's own is.
func TestACatalogThatAFollowCannotUseNarrowsTheConnection(t *testing.T) {
	for name, answer := range map[string]struct {
		fail   func(*catalogGate)
		reason CheckCoverageReason
	}{
		"unavailable": {func(g *catalogGate) { g.failOpen.Store(1 + checkCatalogTries) }, CheckCoverageUnavailable},
		"partial":     {func(g *catalogGate) { g.partialOpen.Store(true) }, CheckCoverageIncomplete},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newCheckRig(t)
				gate := gateCatalog(rig.provider)
				loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
				rig.start(t, "p1", checkRigConnection)
				rig.list(t, "pods", resourcev2.EnumerationExhausted)
				answer.fail(gate)

				twoChecks(t, rig.host.Engine(), "pods", "nodes")
				rig.judge()
				time.Sleep(5 * time.Second)
				rig.judge()

				require.Equal(t, answer.reason, rig.host.Coverage("p1", checkRigConnection).Unread)
				require.False(t, rig.read(), "no type is left fresh")
			})
		})
	}
}

// A read that fails for a moment is asked again before it costs every type of the connection.
func TestACatalogThatFailsAFollowForAMomentNarrowsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		gate := gateCatalog(rig.provider)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		gate.failOpen.Store(checkCatalogTries)

		twoChecks(t, rig.host.Engine(), "pods", "nodes")
		rig.judge()
		require.Empty(t, rig.host.Coverage("p1", checkRigConnection).Unread)
		time.Sleep(time.Minute)
		rig.judge()

		require.Zero(t, gate.failOpen.Load())
		require.Empty(t, rig.host.Coverage("p1", checkRigConnection).Unread)
		rig.list(t, "nodes", resourcev2.EnumerationExhausted)
		require.Empty(t, rig.coverage())
	})
}

// A member that the session marked stale, or lists from an earlier listing, cannot be told.
func TestAMemberThatIsNotOfThisListingCannotBeTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		f, _ := rig.host.follower(checkRigKey(), "pods")
		f.mu.Lock()
		interest, attempt := f.interest, f.attempt
		f.mu.Unlock()
		seen := 0

		require.NoError(t, interest.view(testInvocationContext(), func(snapshot *sourceReadSnapshot) error {
			return snapshot.rangeMembers(testInvocationContext(), func(member sourceReadMember) error {
				seen++
				_, _, told := f.row(member, attempt, nil)
				assert.True(t, told)
				_, _, told = f.row(member, attempt+"-later", nil)
				assert.False(t, told, "from an earlier listing")
				member.stale = true
				_, _, told = f.row(member, attempt, nil)
				assert.False(t, told, "marked stale")
				return nil
			})
		}))
		require.Equal(t, 1, seen)
	})
}

func TestAKeyThatMovedToAnotherAddressIsNotGone(t *testing.T) {
	f := new(checkFollower)
	row := func(key string) checkRow { return checkRow{receipt: "1", subject: checks.Subject{Key: key}} }
	record := func(pass checkPass, gone []string) []string {
		removed, _ := f.record(pass, gone)
		return removed
	}
	require.Empty(t, record(checkPass{rows: map[string]checkRow{"a": row("k"), "b": row("m")}}, nil))

	require.Empty(t, record(checkPass{rows: map[string]checkRow{"c": row("k")}}, []string{"a"}))
	require.Equal(t, []string{"m"}, record(checkPass{rows: map[string]checkRow{"b": row("n")}}, nil))
}

func TestAnEndedFollowerHoldsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		f, _ := rig.host.follower(checkRigKey(), "pods")

		f.cancel()

		require.False(t, rig.host.hold(f))
	})
}

// A type that a check names and the connection does not have is known to hold nothing, which every other gap is not: one that the plugin could not ask about, and one that the catalog lists, whatever keeps it from being read.
func TestATypeTheConnectionDoesNotHaveIsSaidAsAbsent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		read := rig.provider.currentCatalog()
		rig.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog, err := read(ctx, request)
			catalog.Unread = []string{"gadgets"}
			for i := range catalog.Types {
				if catalog.Types[i].Type == "pods" {
					catalog.Types[i].IdentityDimensions = []resourcev2.Dimension{{Name: "namespace"}}
					catalog.Types[i].QueryDimensions = catalog.Types[i].IdentityDimensions
					capabilities := slices.Clone(catalog.Types[i].Capabilities)
					for j := range capabilities {
						capabilities[j].Scope = resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}}
					}
					catalog.Types[i].Capabilities = capabilities
				}
			}
			return catalog, err
		})
		named := func(id, typ string) check.Check {
			return check.Check{
				ID: "p1/" + id, Version: "1.0.0", Title: "Running resource", Category: check.CategoryReliability,
				Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: "p1", Type: typ},
				When: `self.facts.phase == "Running"`, Message: "Resource is running",
			}
		}
		require.Empty(t, rig.host.Engine().LoadPacks("p1", []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{
			named("present", "pods"), named("unasked", "gadgets"), named("gone", "widgets"), named("off", "cogs"), named("any", "*"),
		}}}))
		off := false
		require.NoError(t, rig.host.store.SetCheck("p1", checkRigConnection, "p1/off", settings.Check{Enabled: &off}))
		rig.start(t, "p1", checkRigConnection)
		synctest.Wait()

		coverage := rig.host.Coverage("p1", checkRigConnection)
		require.Equal(t, []string{"cogs", "widgets"}, coverage.Absent)
		// How each type that is read is scoped, one that is not scoped among them.
		require.Contains(t, coverage.Dimensions, CheckTypeDimensions{Type: "pods", Names: []string{"namespace"}})
		require.Contains(t, coverage.Dimensions, CheckTypeDimensions{Type: "nodes", Names: []string{}})
	})
}

func TestATypeWhoseChecksShipOffIsTurnedOffOnlyOnceThePersonTurnsOneOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		of := func(id, typ string, maturity check.Maturity) check.Check {
			return check.Check{
				ID: id, Version: "1.0.0", Title: "Running resource", Category: check.CategoryReliability,
				Severity: severity.Warning, Maturity: maturity, Target: check.Target{Provider: "p1", Type: typ},
				When: `self.facts.phase == "Running"`, Message: "Resource is running",
			}
		}
		require.Empty(t, rig.host.Engine().LoadPacks("p1", []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{
			of("p1/new", "nodes", check.MaturityIncubating), of("p1/newer", "nodes", check.MaturityIncubating), of("p1/pods", "pods", check.MaturityStable),
		}}}))
		rig.start(t, "p1", checkRigConnection)
		uncovered := func() CheckCoverageReason {
			synctest.Wait()
			coverage := rig.host.Coverage("p1", checkRigConnection)
			return coverage.Uncovered("nodes")
		}
		require.Equal(t, CheckCoverageNoCheck, uncovered(), "nobody turned anything off")

		enabled := true
		require.NoError(t, rig.host.store.SetCheck("p1", checkRigConnection, "p1/new", settings.Check{Enabled: &enabled}))
		require.NotContains(t, []CheckCoverageReason{CheckCoverageNoCheck, CheckCoverageTurnedOff}, uncovered(), "a check that is on reads it")

		enabled = false
		require.NoError(t, rig.host.store.SetCheck("p1", checkRigConnection, "p1/new", settings.Check{Enabled: &enabled}))
		require.Equal(t, CheckCoverageTurnedOff, uncovered())
	})
}

func TestATypeEveryCheckOfWhichIsTurnedOffIsSaid(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		// Two checks on nodes, the second by a wildcard, which also reaches the other types.
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "nodes")
		require.Empty(t, rig.host.Engine().LoadPacks("p1", []check.Pack{{Schema: check.PackSchema, Checks: []check.Check{
			{
				ID: "p1/phase", Version: "1.0.0", Title: "Running resource", Category: check.CategoryReliability,
				Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: "p1", Type: "nodes"},
				When: `self.facts.phase == "Running"`, Message: "Resource is running",
			},
			{
				ID: "p1/all", Version: "1.0.0", Title: "Any resource", Category: check.CategoryReliability,
				Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: "p1", Type: "*"},
				When: `self.facts.phase == "Running"`, Message: "Resource is running",
			},
		}}}))
		rig.start(t, "p1", checkRigConnection)
		turnedOff := func() []string {
			synctest.Wait()
			return rig.host.Coverage("p1", checkRigConnection).TurnedOff
		}
		off := false
		require.Empty(t, turnedOff())

		require.NoError(t, rig.host.store.SetCheck("p1", checkRigConnection, "p1/phase", settings.Check{Enabled: &off}))
		require.Empty(t, turnedOff(), "another check still judges the type")

		require.NoError(t, rig.host.store.SetCheck("p1", checkRigConnection, "p1/all", settings.Check{Enabled: &off}))
		require.Contains(t, turnedOff(), "nodes")
		require.Contains(t, turnedOff(), "pods", "which only the wildcard reached")

		require.NoError(t, rig.host.store.SetCheck("p1", checkRigConnection, "p1/phase", settings.Check{}))
		require.NotContains(t, turnedOff(), "nodes")
	})
}
