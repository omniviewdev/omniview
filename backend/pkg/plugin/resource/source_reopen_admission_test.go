package resource

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ownerPolicy admits every principal it has not revoked. A test can act when the host next asks about one, before the host is answered.
type ownerPolicy struct {
	mu      sync.Mutex
	revoked map[string]bool
	asked   map[string]func() error
}

func (p *ownerPolicy) revoke(owner string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.revoked[owner] = true
}

// next runs act when the host next asks about owner. An error from act is the answer.
func (p *ownerPolicy) next(owner string, act func() error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asked[owner] = act
}

// atQuestion runs act when the host asks about owner for the nth time from now, before the host is answered.
func (p *ownerPolicy) atQuestion(owner string, n int, act func()) {
	p.next(owner, func() error {
		if n > 1 {
			p.atQuestion(owner, n-1, act)
		} else {
			act()
		}
		return nil
	})
}

// openingCall is how many questions about the call that carries a reopen end with the one that admits the open: the first of the call as a reader, the second of it
// again as the one to carry the open, the third of the open.
const openingCall = 3

// duringOpener runs during in the first open that it is asked for, before the plugin is.
type duringOpener struct {
	resourcev2.SourceStreamOpener
	during func(context.Context) error
	used   atomic.Bool
}

func (o *duringOpener) OpenSourceStream(ctx context.Context, request resourcev2.SourceOpenRequest) (resourcev2.SourceStream, error) {
	if o.used.CompareAndSwap(false, true) {
		if err := o.during(ctx); err != nil {
			return nil, err
		}
	}
	return o.SourceStreamOpener.OpenSourceStream(ctx, request)
}

// during has the next open of the session run act first.
func during(s *sourceSession, act func(context.Context) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.opener = &duringOpener{SourceStreamOpener: s.opener, during: act}
}

// openedAs is the principal that the plugin was asked to open as.
func openedAs(t *testing.T, open scriptedSourceOpen) invocation.Principal {
	t.Helper()
	request, ok := invocation.FromContext(open.ctx)
	require.True(t, ok)
	return request.Principal()
}

// hold keeps the next question about owner waiting: the first channel is closed when the host asks, and a send on the second answers it.
func (p *ownerPolicy) hold(owner string) (<-chan struct{}, chan<- error) {
	in, out := make(chan struct{}), make(chan error)
	p.next(owner, func() error {
		close(in)
		return <-out
	})
	return in, out
}

func (p *ownerPolicy) authorize(principal invocation.Principal, _ string, _ invocation.Target) error {
	p.mu.Lock()
	act := p.asked[principal.Owner()]
	delete(p.asked, principal.Owner())
	p.mu.Unlock()
	if act != nil {
		if err := act(); err != nil {
			return err
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.revoked[principal.Owner()] {
		return errReaderRefused
	}
	return nil
}

func withOwnerPolicy(ctrl *controller) *ownerPolicy {
	policy := &ownerPolicy{revoked: make(map[string]bool), asked: make(map[string]func() error)}
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(policy.authorize))
	return policy
}

// agentCalls issues n calls of one agent session.
func agentCalls(t *testing.T, ctrl *controller, n int) []*invocation.Scope {
	t.Helper()
	calls := make([]*invocation.Scope, n)
	for i := range calls {
		call := invocation.ForAgent("agent-session")
		t.Cleanup(func() { ctrl.RetireSourceOwner(call.Principal().Owner()) })
		calls[i] = call
	}
	return calls
}

// holdCollection is an interest in the widgets' collection that holds no view, as a graph read of a call holds one.
func holdCollection(t *testing.T, ctrl *controller, caller *invocation.Scope, target resourcev2.ReadTarget) *sourceInterest {
	t.Helper()
	return holdCollectionIn(caller.Context(t.Context()), t, ctrl, target)
}

// holdCollectionIn is holdCollection for a call of the context ctx.
func holdCollectionIn(ctx context.Context, t *testing.T, ctrl *controller, target resourcev2.ReadTarget) *sourceInterest {
	t.Helper()
	admitted, err := ctrl.admit(ctx, viewdata.OperationOpen, readTarget("p1", target))
	require.NoError(t, err)
	interest, err := ctrl.sources.acquire(admitted, "p1", target, "ifSupported")
	require.NoError(t, err)
	require.NoError(t, ctrl.sources.attachReadInterest(interest))
	return interest
}

// readsWidget says whether the interest reads the widget of the id in what its session holds.
func readsWidget(t *testing.T, interest *sourceInterest, target resourcev2.ReadTarget, id string) bool {
	t.Helper()
	key, err := sourceReferenceKey(resourcev2.ResourceReference{Address: pointWidgetAddress(target, id)})
	require.NoError(t, err)
	found := false
	require.NoError(t, interest.view(interest.ctx, func(snapshot *sourceReadSnapshot) error {
		row, readErr := snapshot.getMember(key)
		if readErr == nil {
			found = row.member.header != nil
			row.member.release()
		}
		return readErr
	}))
	return found
}

// requireNoSession requires that the coordinator holds no source and no reader of one.
func requireNoSession(t *testing.T, ctrl *controller) {
	t.Helper()
	ctrl.sources.mu.Lock()
	defer ctrl.sources.mu.Unlock()
	require.Empty(t, ctrl.sources.interests, "no reader is left")
	require.Empty(t, ctrl.sources.sessions, "and no source, not even a lingering one")
}

// widgetCollection is a binding of the widgets' collection, which the session of the widgets reads and follows.
func widgetCollection(target resourcev2.ReadTarget) viewdata.ResourcesBinding {
	return viewdata.ResourcesBinding{
		Plugin: "p1", Connection: target.Route.Connection, Type: pointWidgetType, Scope: target.Scope,
		Representation: target.Representation, Updates: viewdata.UpdatesIfSupported, First: viewdata.FirstNone,
	}
}

// answerWidgets answers the next open of the widgets' collection with a complete snapshot of the widgets.
func answerWidgets(t *testing.T, provider *scriptedSourceProvider, ids ...string) scriptedSourceOpen {
	t.Helper()
	open := sourceNextOpen(t, provider)
	require.Nil(t, open.request.Point)
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: pointWidgetObservations(open.request.Target, "first", ids...)}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	return open
}

// followWidget follows the widget w1 for the caller of ctx: an interest that holds no view. answer plays the plugin while the follow waits for its baseline. It returns
// what the follow is told.
func followWidget(ctx context.Context, t *testing.T, ctrl *controller, target resourcev2.ReadTarget, answer func()) <-chan error {
	t.Helper()
	follow := viewdata.FollowRecord{Plugin: "p1", Route: target.Route, Reference: resourcev2.ResourceReference{Address: pointWidgetAddress(target, "w1")}}
	changes := make(chan error, 32)
	type followed struct {
		stop func()
		err  error
	}
	done := make(chan followed, 1)
	go func() {
		stop, err := (&readHost{c: ctrl}).FollowRecord(ctx, follow, func(err error) { changes <- err })
		done <- followed{stop: stop, err: err}
	}()
	answer()
	result := <-done
	require.NoError(t, result.err)
	t.Cleanup(result.stop)
	synctest.Wait()
	return changes
}

// followNotices takes everything a follow has been told so far.
func followNotices(changes <-chan error) []error {
	var all []error
	for {
		select {
		case err := <-changes:
			all = append(all, err)
		default:
			return all
		}
	}
}

// requireFollowRefused requires that the follow ended with the host's refusal, and was told nothing after it.
func requireFollowRefused(t *testing.T, changes <-chan error) {
	t.Helper()
	all := followNotices(changes)
	require.NotEmpty(t, all, "the follow is told that it ended")
	requireCode(t, "FORBIDDEN", all[len(all)-1])
}

func backoffElapses(open scriptedSourceOpen) {
	open.stream.Close()
	time.Sleep(sourceReopenBackoff[len(sourceReopenBackoff)-1])
	synctest.Wait()
}

// A collection session that lost its stream is opened again after a backoff only for readers that may still read it: a reader revoked while the session waits is
// retired, and the plugin is not asked again. The page has not listened to this view yet, so no delivery asks about its reader: the open itself must.
func TestACollectionSessionIsNotOpenedAgainForAReaderRevokedDuringItsBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		reader, ctx := windowScope(t, ctrl)
		opened := openAs(ctx, t, ctrl, widgetCollection(target.Target))
		open := answerWidgets(t, provider, "w1")
		synctest.Wait()

		open.stream.Close()
		synctest.Wait()
		policy.revoke(reader.Principal().Owner())
		time.Sleep(sourceReopenBackoff[len(sourceReopenBackoff)-1])
		synctest.Wait()
		noOpens(t, provider, "a reopen for a reader revoked during the backoff")
		require.Nil(t, viewOf(ctrl, opened.ViewID), "the revoked reader is retired")
	})
}

// A lingering session has no reader, so nobody can be asked whether it may be read: it is not opened again for nobody.
func TestALingeringCollectionSessionIsNotOpenedAgainForNobody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		_, ctx := windowScope(t, ctrl)
		opened := openBinding(ctx, t, ctrl, widgetCollection(target.Target))
		open := answerWidgets(t, provider, "w1")
		synctest.Wait()
		require.NoError(t, ctrl.ViewArm().Close(ctx, opened.ViewID))
		synctest.Wait()

		backoffElapses(open)
		noOpens(t, provider, "a reconnect of a collection that nobody reads")
	})
}

// An agent's session is opened as the call that opened it, and the relay forgets a call that returns. A refusal is one interest's own: the reconnect is made as a
// call that is still admitted, and that call reads on, whether the first call lost the collection or only ended.
func TestAReopenKeepsTheCallsTheHostStillAdmits(t *testing.T) {
	for name, ended := range map[string]bool{"the first call lost its access": false, "the first call ended": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
				policy := withOwnerPolicy(ctrl)
				calls := agentCalls(t, ctrl, 3)
				first := holdCollection(t, ctrl, calls[0], target.Target)
				open := answerWidgets(t, provider, "w1")
				second := holdCollection(t, ctrl, calls[1], target.Target)
				synctest.Wait()
				noOpens(t, provider, "the second call joins the first one's session")

				if ended {
					ctrl.sources.releaseInterest(first)
				}
				policy.revoke(calls[0].Principal().Owner())
				backoffElapses(open)

				again := answerWidgets(t, provider, "w1", "w2")
				synctest.Wait()
				request, ok := invocation.FromContext(again.ctx)
				require.True(t, ok)
				require.Equal(t, calls[1].Principal(), request.Principal(), "the source is opened as the call that is admitted")
				require.NoError(t, second.readEnd())
				require.True(t, readsWidget(t, second, target.Target, "w2"), "and that call reads what the source reads now")
				if !ended {
					requireCode(t, "FORBIDDEN", first.readEnd())
				}

				third := holdCollection(t, ctrl, calls[2], target.Target)
				noOpens(t, provider, "a later call joins the session")
				require.True(t, readsWidget(t, third, target.Target, "w2"))
			})
		})
	}
}

// The host is asked about the readers one after another, and they change while it answers: a reader that joins meanwhile is asked too, before the source is opened.
func TestAReaderThatJoinsWhileAReopenIsCheckedIsAskedToo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		holder, _ := windowScope(t, ctrl)
		held := holdCollection(t, ctrl, holder, target.Target)
		open := answerWidgets(t, provider, "w1")
		synctest.Wait()

		asked, answer := policy.hold(holder.Principal().Owner())
		backoffElapses(open)
		<-asked
		joiner, _ := windowScope(t, ctrl)
		joined := holdCollection(t, ctrl, joiner, target.Target)
		policy.revoke(joiner.Principal().Owner())
		answer <- nil
		synctest.Wait()

		answerWidgets(t, provider, "w1")
		synctest.Wait()
		requireCode(t, "FORBIDDEN", joined.readEnd())
		require.NoError(t, held.readEnd())
		noOpens(t, provider, "one open")
	})
}

// A refusal is of the open it was asked for. One that is answered after another open has begun retires nobody.
func TestARefusalAnsweredForAnAbandonedOpenRetiresNobody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		holder, ctx := windowScope(t, ctrl)
		held := holdCollection(t, ctrl, holder, target.Target)
		open := answerWidgets(t, provider, "w1")
		synctest.Wait()

		asked, answer := policy.hold(holder.Principal().Owner())
		backoffElapses(open)
		<-asked
		require.NoError(t, held.session.refresh(ctx))
		answerWidgets(t, provider, "w1")
		synctest.Wait()
		answer <- errReaderRefused
		synctest.Wait()

		require.NoError(t, held.readEnd(), "the reader admitted for the open that was made reads on")
		noOpens(t, provider, "the abandoned open is not made")
	})
}

// The call that the source is opened as is asked last, so that one that lost the collection while the host answered about the others does not carry the open.
func TestTheCallThatOpensTheSourceAgainIsAskedAfterTheOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		calls := agentCalls(t, ctrl, 2)
		first := holdCollection(t, ctrl, calls[0], target.Target)
		open := answerWidgets(t, provider, "w1")
		second := holdCollection(t, ctrl, calls[1], target.Target)
		synctest.Wait()

		asked, answer := policy.hold(calls[1].Principal().Owner())
		backoffElapses(open)
		<-asked
		policy.revoke(calls[0].Principal().Owner())
		answer <- nil
		synctest.Wait()

		again := answerWidgets(t, provider, "w1")
		synctest.Wait()
		request, ok := invocation.FromContext(again.ctx)
		require.True(t, ok)
		require.Equal(t, calls[1].Principal(), request.Principal())
		requireCode(t, "FORBIDDEN", first.readEnd())
		require.NoError(t, second.readEnd())
	})
}

// A source whose readers never stop coming while the host is asked about them is not opened on an answer that is not of them all, nor asked about for ever: after
// many times it is given up, and its readers, told to read again, open one of their own.
func TestAReopenThatKeepsGainingReadersIsGivenUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		holder, _ := windowScope(t, ctrl)
		held := []*sourceInterest{holdCollection(t, ctrl, holder, target.Target)}
		open := answerWidgets(t, provider, "w1")
		synctest.Wait()

		var join func(owner string)
		join = func(owner string) {
			policy.next(owner, func() error {
				joiner, _ := windowScope(t, ctrl)
				held = append(held, holdCollection(t, ctrl, joiner, target.Target))
				join(joiner.Principal().Owner())
				return nil
			})
		}
		join(holder.Principal().Owner())
		backoffElapses(open)

		noOpens(t, provider, "an open for readers that were not all asked about")
		require.Len(t, held, 1+maxOpenReruns, "one reader joined in each round")
		for _, interest := range held {
			requireCode(t, "RESET_REQUIRED", interest.readEnd())
		}
		later, _ := windowScope(t, ctrl)
		reacquired := holdCollection(t, ctrl, later, target.Target)
		answerWidgets(t, provider, "w1")
		synctest.Wait()
		require.True(t, readsWidget(t, reacquired, target.Target, "w1"))
	})
}

// The host's last word on a call is the one for the open itself. A call refused there lost what it was asked about, and is a reader no longer.
func TestACallRefusedAsTheOpenIsAdmittedIsNoLongerAReader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		calls := agentCalls(t, ctrl, 2)
		first := holdCollection(t, ctrl, calls[0], target.Target)
		open := answerWidgets(t, provider, "w1")
		second := holdCollection(t, ctrl, calls[1], target.Target)
		synctest.Wait()

		policy.atQuestion(calls[0].Principal().Owner(), openingCall, func() { policy.revoke(calls[0].Principal().Owner()) })
		backoffElapses(open)

		again := answerWidgets(t, provider, "w1")
		synctest.Wait()
		require.Equal(t, calls[1].Principal(), openedAs(t, again))
		requireCode(t, "FORBIDDEN", first.readEnd())
		require.NoError(t, second.readEnd())
	})
}

// A reader that asked for less than its source reads cannot carry the open of all of it, and keeps what it asked for.
func TestACallThatMayNotOpenAllOfItsSourceKeepsWhatItAskedFor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		withOwnerPolicy(ctrl)
		calls := agentCalls(t, ctrl, 2)
		narrow := holdCollection(t, ctrl, calls[0], target.Target)
		open := answerWidgets(t, provider, "w1")
		holdCollection(t, ctrl, calls[1], target.Target)
		synctest.Wait()

		ctrl.sources.mu.Lock()
		narrow.target.Scope = resourcev2.QueryScope{oneOfScope("team", "blue"), {Dimension: "name", Match: resourcev2.ScopeAny}}
		ctrl.sources.mu.Unlock()
		everything := readTarget("p1", target.Target).Scope["query-scope"]
		ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(principal invocation.Principal, _ string, at invocation.Target) error {
			if principal == calls[0].Principal() && at.Scope["query-scope"] == everything {
				return errReaderRefused
			}
			return nil
		}))
		backoffElapses(open)

		again := answerWidgets(t, provider, "w1")
		synctest.Wait()
		require.Equal(t, calls[1].Principal(), openedAs(t, again))
		require.NoError(t, narrow.readEnd())
		require.True(t, readsWidget(t, narrow, target.Target, "w1"))
	})
}

// What the host answered of a reader holds for the readers there were then: when another comes, each is asked again.
func TestAReaderThatJoinsHasEveryReaderAskedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		holder, _ := windowScope(t, ctrl)
		held := holdCollection(t, ctrl, holder, target.Target)
		open := answerWidgets(t, provider, "w1")
		synctest.Wait()

		// The host admits the reader once more, and revokes it right after.
		owner := holder.Principal().Owner()
		asked, answer := make(chan struct{}), make(chan struct{})
		policy.next(owner, func() error {
			policy.atQuestion(owner, 1, func() { policy.revoke(owner) })
			close(asked)
			<-answer
			return nil
		})
		backoffElapses(open)
		<-asked
		joiner, _ := windowScope(t, ctrl)
		joined := holdCollection(t, ctrl, joiner, target.Target)
		close(answer)
		synctest.Wait()

		answerWidgets(t, provider, "w1")
		synctest.Wait()
		requireCode(t, "FORBIDDEN", held.readEnd())
		require.NoError(t, joined.readEnd())
	})
}

// A call that ends once the host has admitted its open does not make it: another call that holds the source does.
func TestACallThatEndsAsItsOpenIsAdmittedDoesNotCarryIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		calls := agentCalls(t, ctrl, 2)
		ctx, end := context.WithCancel(calls[0].Context(t.Context()))
		defer end()
		holdCollectionIn(ctx, t, ctrl, target.Target)
		open := answerWidgets(t, provider, "w1")
		second := holdCollection(t, ctrl, calls[1], target.Target)
		synctest.Wait()

		policy.atQuestion(calls[0].Principal().Owner(), openingCall, end)
		backoffElapses(open)

		again := answerWidgets(t, provider, "w1")
		synctest.Wait()
		require.Equal(t, calls[1].Principal(), openedAs(t, again))
		require.NoError(t, second.readEnd())
		noOpens(t, provider, "one open")
	})
}

// An open that is being made as a call is abandoned when the call ends, and made as another.
func TestAnOpenIsAbandonedWhenItsCallEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		withOwnerPolicy(ctrl)
		calls := agentCalls(t, ctrl, 2)
		ctx, end := context.WithCancel(calls[0].Context(t.Context()))
		defer end()
		first := holdCollectionIn(ctx, t, ctrl, target.Target)
		open := answerWidgets(t, provider, "w1")
		second := holdCollection(t, ctrl, calls[1], target.Target)
		synctest.Wait()

		during(first.session, func(opening context.Context) error {
			<-opening.Done()
			return opening.Err()
		})
		backoffElapses(open)
		noOpens(t, provider, "the open is being made")
		end()
		synctest.Wait()

		again := answerWidgets(t, provider, "w1")
		synctest.Wait()
		require.Equal(t, calls[1].Principal(), openedAs(t, again))
		require.NoError(t, second.readEnd())
	})
}

// A call revoked while its open is being made does not keep the stream: it is closed, and the source is opened as another.
func TestAStreamOpenedAsACallRevokedMeanwhileIsClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		calls := agentCalls(t, ctrl, 2)
		first := holdCollection(t, ctrl, calls[0], target.Target)
		open := answerWidgets(t, provider, "w1")
		second := holdCollection(t, ctrl, calls[1], target.Target)
		synctest.Wait()

		during(first.session, func(context.Context) error {
			policy.revoke(calls[0].Principal().Owner())
			return nil
		})
		backoffElapses(open)

		revoked := sourceNextOpen(t, provider)
		require.Equal(t, calls[0].Principal(), openedAs(t, revoked))
		again := answerWidgets(t, provider, "w1")
		synctest.Wait()
		require.True(t, streamClosed(revoked))
		require.Equal(t, calls[1].Principal(), openedAs(t, again))
		requireCode(t, "FORBIDDEN", first.readEnd())
		require.NoError(t, second.readEnd())
	})
}

// A call that ends while the host is asked about its stream for the last time does not keep it: it is closed, and the source is opened as another.
func TestACallThatEndsDuringTheLastCheckOfItsStreamDoesNotKeepIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		calls := agentCalls(t, ctrl, 2)
		ctx, end := context.WithCancel(calls[0].Context(t.Context()))
		defer end()
		first := holdCollectionIn(ctx, t, ctrl, target.Target)
		open := answerWidgets(t, provider, "w1")
		second := holdCollection(t, ctrl, calls[1], target.Target)
		synctest.Wait()

		// The next question about the call once the plugin is being asked is the host's check of the stream; the call ends while it is answered.
		during(first.session, func(context.Context) error {
			policy.atQuestion(calls[0].Principal().Owner(), 1, end)
			return nil
		})
		backoffElapses(open)

		ended := sourceNextOpen(t, provider)
		require.Equal(t, calls[0].Principal(), openedAs(t, ended))
		again := answerWidgets(t, provider, "w1")
		synctest.Wait()
		require.True(t, streamClosed(ended))
		require.Equal(t, calls[1].Principal(), openedAs(t, again))
		require.NoError(t, second.readEnd())
	})
}

// certifyingPolicy is ownerPolicy with the certification the host's relay gives of its windows and of the host itself: it admits them whatever they ask.
type certifyingPolicy struct{ *ownerPolicy }

func (p certifyingPolicy) Authorize(principal invocation.Principal, operation string, at invocation.Target) error {
	return p.authorize(principal, operation, at)
}

func (certifyingPolicy) Unconditional(principal invocation.Principal) bool {
	return principal.Kind() == invocation.KindWindow || principal.Kind() == invocation.KindHost
}

// A page that starts opens one list from many places at once. Windows are admitted whatever they ask, so however many of them come while the source is first opened,
// and take their views, the source is opened.
func TestWindowsThatJoinAFirstOpenNeverGiveItUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, events, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := certifyingPolicy{withOwnerPolicy(ctrl)}
		ctrl.boundary = invocation.NewBoundary(policy)
		binding := widgetCollection(target.Target)

		// Each window that is asked about has one more open a view of the list while the host answers.
		var (
			joined  []viewdata.Opened
			windows []context.Context
			join    func()
		)
		join = func() {
			scope, ctx := windowScope(t, ctrl)
			joined, windows = append(joined, openAs(ctx, t, ctrl, binding)), append(windows, ctx)
			if len(joined) < 2*maxOpenAdmissionRounds {
				policy.atQuestion(scope.Principal().Owner(), 1, join)
			}
		}
		first, ctx := windowScope(t, ctrl)
		// The first question is the one that admits the reader, the second the first open's.
		policy.atQuestion(first.Principal().Owner(), 2, join)
		admitted, err := ctrl.admit(ctx, viewdata.OperationOpen, readTarget("p1", target.Target))
		require.NoError(t, err)
		reader, err := ctrl.sources.acquireBinding(admitted, "p1", target.Target, "ifSupported", binding, false)
		require.NoError(t, err)
		require.NoError(t, ctrl.sources.attachReadInterest(reader))
		synctest.Wait()

		require.NoError(t, reader.readEnd())
		require.Len(t, joined, 2*maxOpenAdmissionRounds)
		answerWidgets(t, provider, "w1")
		synctest.Wait()
		for i, view := range joined {
			require.NoError(t, ctrl.ViewArm().Sync(windows[i], view.ViewID))
		}
		synctest.Wait()
		for _, view := range joined {
			require.Equal(t, viewdata.PhaseReady, lastState(t, events, view).Phase)
		}
		noOpens(t, provider, "one open for them all")
	})
}

// A plugin's page opens one list from several panels at once. Its readers could be refused, so each that comes has all of them asked again, but a reader that comes
// is no loss: the source is opened.
func TestReadersThatJoinAFirstOpenDoNotGiveItUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		panel := func() *invocation.Scope {
			scope := invocation.ForPlugin("p1")
			t.Cleanup(func() { ctrl.RetireSourceOwner(scope.Principal().Owner()) })
			return scope
		}
		// The panels that come while the host answers: each is held where the host is asked, and nowhere else.
		var joined []*sourceInterest
		var join func()
		join = func() {
			next := panel()
			// The first question about a reader admits it; the second is the open's.
			if len(joined)+1 < 2*maxOpenAdmissionRounds {
				policy.atQuestion(next.Principal().Owner(), 2, join)
			}
			joined = append(joined, holdCollection(t, ctrl, next, target.Target))
		}
		first := panel()
		policy.atQuestion(first.Principal().Owner(), 2, join)
		reader := holdCollection(t, ctrl, first, target.Target)
		synctest.Wait()

		require.Len(t, joined, 2*maxOpenAdmissionRounds)
		for _, interest := range append(joined, reader) {
			require.NoError(t, interest.readEnd())
		}
		answerWidgets(t, provider, "w1")
		synctest.Wait()
		require.True(t, readsWidget(t, joined[len(joined)-1], target.Target, "w1"))
		noOpens(t, provider, "one open for them all")
	})
}

// Readers that are lost while the host is asked about them are what the rounds bound: as many rounds with a loss as that are asked again, one more gives the source
// up.
func TestAReopenThatKeepsLosingReadersIsGivenUp(t *testing.T) {
	for name, losses := range map[string]int{"as many as the rounds": maxOpenAdmissionRounds, "one more": maxOpenAdmissionRounds + 1} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
				policy := withOwnerPolicy(ctrl)
				holder, _ := windowScope(t, ctrl)
				held := holdCollection(t, ctrl, holder, target.Target)
				open := answerWidgets(t, provider, "w1")
				others := make([]*sourceInterest, losses)
				for i := range others {
					other, _ := windowScope(t, ctrl)
					others[i] = holdCollection(t, ctrl, other, target.Target)
				}
				synctest.Wait()

				// Each time the host is asked about the holder, one of the others leaves.
				var lose func()
				lose = func() {
					ctrl.sources.releaseInterest(others[0])
					if others = others[1:]; len(others) != 0 {
						policy.atQuestion(holder.Principal().Owner(), 1, lose)
					}
				}
				policy.atQuestion(holder.Principal().Owner(), 1, lose)
				backoffElapses(open)

				require.Empty(t, others, "each loss had the holder asked again")
				if losses > maxOpenAdmissionRounds {
					noOpens(t, provider, "an open after one loss too many")
					requireCode(t, "RESET_REQUIRED", held.readEnd())
					return
				}
				answerWidgets(t, provider, "w1")
				synctest.Wait()
				require.NoError(t, held.readEnd())
			})
		})
	}
}

// A reader that a recovery refuses before it reads is told the host's refusal when it does.
func TestAReaderRefusedByARecoveryBeforeItReadsIsToldSo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		holder, ctx := windowScope(t, ctrl)
		admitted, err := ctrl.admit(ctx, viewdata.OperationOpen, readTarget("p1", target.Target))
		require.NoError(t, err)
		interest, err := ctrl.sources.acquire(admitted, "p1", target.Target, "ifSupported")
		require.NoError(t, err)
		answerWidgets(t, provider, "w1")
		synctest.Wait()

		policy.revoke(holder.Principal().Owner())
		recoverRoute(ctrl)
		synctest.Wait()

		requireCode(t, "FORBIDDEN", ctrl.sources.attachReadInterest(interest))
	})
}

// A follow that the host refuses lets go of its source at once, and the source that no other reader holds closes: it does not linger for a reader that was refused.
func TestARefusedFollowReleasesItsSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		follower, ctx := windowScope(t, ctrl)
		var open scriptedSourceOpen
		changes := followWidget(ctx, t, ctrl, target.Target, func() { open = answerWidgets(t, provider, "w1") })
		followNotices(changes)

		policy.revoke(follower.Principal().Owner())
		upserted(open, pointWidgetObservations(open.request.Target, "second", "w1")[0])
		synctest.Wait()

		requireFollowRefused(t, changes)
		require.True(t, streamClosed(open), "the plugin's stream is closed")
		requireNoSession(t, ctrl)
	})
}

// A follow waits for its source before it says what the record was: a follower that loses the collection meanwhile follows nothing.
func TestAFollowRefusedWhileItsSourceIsReadIsNotOpened(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		follower, ctx := windowScope(t, ctrl)
		follow := viewdata.FollowRecord{Plugin: "p1", Route: target.Target.Route, Reference: resourcev2.ResourceReference{Address: pointWidgetAddress(target.Target, "w1")}}
		done := make(chan error, 1)
		go func() {
			stop, err := (&readHost{c: ctrl}).FollowRecord(ctx, follow, func(error) {})
			if err == nil {
				stop()
			}
			done <- err
		}()
		open := sourceNextOpen(t, provider)
		synctest.Wait()

		policy.revoke(follower.Principal().Owner())
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: pointWidgetObservations(open.request.Target, "first", "w1")}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()

		requireCode(t, "FORBIDDEN", <-done)
		require.True(t, streamClosed(open))
		requireNoSession(t, ctrl)
	})
}

// The host asks the plugin for nothing that nobody is left to read, a session that has left the coordinator included.
func TestASessionThatNobodyHoldsAsksThePluginForNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		opener := &blockedSourceOpener{entered: make(chan struct{}), cancelled: make(chan struct{})}
		s := sourceDirectTestSession(t, opener, resourcev2.SourceModeSnapshot)
		s.run()
		synctest.Wait()
		defer s.close()
		select {
		case <-opener.entered:
			t.Fatal("the plugin was asked to open a source that nobody reads")
		default:
		}
	})
}

// An interest that holds no view is asked again before the session is opened again for it, as a view is.
func TestAFollowOfACollectionIsNotOpenedAgainForAFollowerRevokedDuringItsBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		follower, ctx := windowScope(t, ctrl)
		var open scriptedSourceOpen
		changes := followWidget(ctx, t, ctrl, target.Target, func() { open = answerWidgets(t, provider, "w1") })

		open.stream.Close()
		synctest.Wait()
		followNotices(changes)
		policy.revoke(follower.Principal().Owner())
		time.Sleep(sourceReopenBackoff[len(sourceReopenBackoff)-1])
		synctest.Wait()
		noOpens(t, provider, "a reopen for a follower revoked during the backoff")
		requireFollowRefused(t, changes)
	})
}

// The session that another reader keeps open is opened again for it, and the follower that the host no longer admits is dropped with the host's refusal.
func TestAReopenedCollectionDropsTheViewlessInterestItNoLongerAdmits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, events, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		viewer, follower := invocation.ForAgent("agent-session"), invocation.ForAgent("agent-session")
		for _, call := range []*invocation.Scope{viewer, follower} {
			t.Cleanup(func() { ctrl.RetireSourceOwner(call.Principal().Owner()) })
		}
		// A follow names no representation, so this view of the object names none either: the two read one session.
		binding := pointWidgetBinding(target.Target, "w1")
		binding.Representation = ""
		opened := openBinding(viewer.Context(t.Context()), t, ctrl, binding)
		open := answerWidgets(t, provider, "w1")
		synctest.Wait()
		changes := followWidget(follower.Context(t.Context()), t, ctrl, target.Target, func() {})
		noOpens(t, provider, "the follow joins the session of the view")

		open.stream.Close()
		synctest.Wait()
		followNotices(changes)
		policy.revoke(follower.Principal().Owner())
		time.Sleep(sourceReopenBackoff[len(sourceReopenBackoff)-1])
		synctest.Wait()

		answerWidgets(t, provider, "w1")
		synctest.Wait()
		require.Equal(t, viewdata.PhaseReady, lastState(t, events, opened).Phase, "the reader the host admits reads on")
		requireFollowRefused(t, changes)
		require.False(t, viewOf(ctrl, opened.ViewID).session.hasOwner(follower.Principal().Owner()), "the refused interest is dropped")
	})
}

// A follow holds no view and is read again at every change: it is asked again before each read, as a follow of a point read is.
func TestAFollowOfACollectionEndsWhenItsFollowerLosesTheCollection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target, _ := pointWidgetsCatalogFixture(t, false)
		policy := withOwnerPolicy(ctrl)
		follower, ctx := windowScope(t, ctrl)
		var open scriptedSourceOpen
		changes := followWidget(ctx, t, ctrl, target.Target, func() { open = answerWidgets(t, provider, "w1") })
		followNotices(changes)

		policy.revoke(follower.Principal().Owner())
		upserted(open, pointWidgetObservations(open.request.Target, "second", "w1")[0])
		synctest.Wait()
		requireFollowRefused(t, changes)
	})
}

// A follow that the plugin refuses to watch ends with the plugin's terminal outcome, whether it sends the record first or not. It is never opened as a snapshot,
// which a page would read as ready: not by a refresh, not by a recovery of its binding, and not by a later reader.
func TestAPointFollowThatThePluginRefusesToWatchIsNeverReadAsASnapshot(t *testing.T) {
	for name, tc := range map[string]struct {
		code     string
		snapshot bool
		phase    viewdata.Phase
	}{
		"the record, then forbidden":   {code: "FORBIDDEN", snapshot: true, phase: viewdata.PhaseDenied},
		"forbidden":                    {code: "FORBIDDEN", phase: viewdata.PhaseDenied},
		"the record, then unsupported": {code: "UNSUPPORTED", snapshot: true, phase: viewdata.PhaseFailed},
		"unsupported":                  {code: "UNSUPPORTED", phase: viewdata.PhaseFailed},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, events, provider, target, _ := pointWidgetsCatalogFixture(t, true)
				_, ctx := windowScope(t, ctrl)
				refuse := func() scriptedSourceOpen {
					open := sourceNextOpen(t, provider)
					require.Equal(t, resourcev2.SourceModeSnapshotAndUpdates, open.request.Mode, "a follow is opened to follow")
					beginPoint(open)
					if tc.snapshot {
						sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: pointWidgetObservations(open.request.Target, "first", "w1")}})
						sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
					}
					sourceSend(open.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: tc.code, Message: "watch refused"}})
					synctest.Wait()
					return open
				}
				ended := func(view viewdata.Opened, why string) {
					state := lastState(t, events, view)
					require.Equal(t, tc.phase, state.Phase, why)
					require.NotNil(t, state.Error, why)
				}

				opened := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
				// A finished read is ready and stale: a page would show a record that nobody follows as one it was given.
				neverStale := func(view viewdata.Opened) {
					for _, emitted := range events.EventsWithKey(view.ViewID) {
						if state := requireSourceViewEvent(t, emitted).State; state != nil {
							require.False(t, state.Phase == viewdata.PhaseReady && state.Freshness == viewdata.FreshnessStale, "ready and stale: %+v", *state)
						}
					}
				}
				refuse()
				ended(opened, "the refused follow")
				time.Sleep(sourceReopenBackoff[len(sourceReopenBackoff)-1])
				synctest.Wait()
				noOpens(t, provider, "a refused follow is not opened again by the host")

				require.NoError(t, ctrl.ViewArm().Refresh(ctx, opened.ViewID))
				refuse()
				ended(opened, "a refresh of the refused follow")

				recoverRoute(ctrl)
				synctest.Wait()
				refuse()
				noOpens(t, provider, "after the recovery")
				ended(opened, "the recovered follow")
				require.Equal(t, tc.code, lastState(t, events, opened).Error.Code, "the plugin's own code")
				neverStale(opened)

				require.NoError(t, ctrl.ViewArm().Close(ctx, opened.ViewID))
				later := openBinding(ctx, t, ctrl, pointWidgetBinding(target.Target, "w1"))
				refuse()
				ended(later, "a later reader")
				neverStale(later)
			})
		})
	}
}
