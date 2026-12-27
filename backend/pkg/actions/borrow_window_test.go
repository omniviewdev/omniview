package actions

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// fakeBorrowing is the host's lending for one window's run: may refuses as a grant does, and end ends the loan made last, as a
// restart of the owner's connection does.
type fakeBorrowing struct {
	mu      sync.Mutex
	may     func(sdkaction.Descriptor) error
	check   error
	end     context.CancelFunc
	borrows []string
	object  func(resourcev2.ResourceAddress) (string, error)
}

func (f *fakeBorrowing) MayBorrow(_ string, descriptor sdkaction.Descriptor) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.may == nil {
		return nil
	}
	return f.may(descriptor)
}

func (f *fakeBorrowing) Borrow(ctx context.Context, consumer string, descriptor sdkaction.Descriptor, connection string, _ *resourcev2.ResourceReference) (Loan, error) {
	if err := f.MayBorrow(consumer, descriptor); err != nil {
		return Loan{}, err
	}
	loan, end := context.WithCancel(ctx)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.borrows = append(f.borrows, consumer+" borrows "+descriptor.ConnectionOwner+" "+connection)
	f.end = end
	return Loan{Context: loan, PluginName: "Acme\u202e\x07 widgets", OwnerName: "Cogs (p1)", Check: func() error {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.check
	}, Object: f.object}, nil
}

func (f *fakeBorrowing) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

func (f *fakeBorrowing) made() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.borrows...)
}

type windowBorrowRig struct {
	*borrowRig
	lending *fakeBorrowing
	person  *scriptedApprover
	windows *testWindows
}

func newWindowBorrowRig(t *testing.T) *windowBorrowRig {
	t.Helper()
	r := &windowBorrowRig{borrowRig: newBorrowRig(t), lending: &fakeBorrowing{}, person: newScriptedApprover(), windows: newTestWindows(t)}
	r.hub.SetBorrowing(r.lending)
	r.hub.SetBroker(rigBroker(r.person))
	r.hub.SetRecorder(NewRecorder(newRecorderTestService(t), nil, nil))
	return r
}

// press is a person's run of the action on the borrowed connection, as the window's service marks it.
func (r *windowBorrowRig) press(t *testing.T, id string) <-chan error {
	t.Helper()
	request := r.request(id, borrowedRoute1)
	request.ExpectedDescriptor = r.descriptor(t, id)
	ctx := WithBorrowedRoute(r.windows.caller(1))
	done := make(chan error, 1)
	go func() {
		_, err := r.hub.Action(ctx, borrowConsumer, request)
		done <- err
	}()
	return done
}

// question waits for the question of a press, and fails where the press ended with none.
func (r *windowBorrowRig) question(t *testing.T, done <-chan error) access.Confirmation {
	t.Helper()
	select {
	case asked := <-r.person.asked:
		return asked
	case err := <-done:
		t.Fatalf("the run ended with no question: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("no question and no end")
	}
	return access.Confirmation{}
}

func (r *windowBorrowRig) ranNothing(t *testing.T) {
	t.Helper()
	require.Zero(t, r.delegator.begins.Load(), "a grant was made")
	require.Zero(t, r.provider.dispatches.Load(), "the plugin was called")
}

func TestAPersonRunsAnActionOnABorrowedConnectionAfterOneQuestion(t *testing.T) {
	r := newWindowBorrowRig(t)
	for calls := range int32(2) {
		done := r.press(t, "borrow")
		asked := r.question(t, done)
		// A read with no confirmation of its own: the loan alone asks, every time.
		// A name that holds another plugin's id stays a name: the id stands apart.
		require.Equal(t, &access.Borrowed{
			Asks: "Acme widgets", AsksID: borrowConsumer, Owner: "Cogs (p1)", OwnerID: borrowOwner,
			Given: []access.Given{{Name: "name", Value: "example"}},
		}, asked.Borrowed)
		require.Equal(t, borrowConsumer, asked.PluginID)
		require.Equal(t, borrowedRoute1, asked.ConnectionID)
		require.Contains(t, asked.ArgumentsJSON, "example", "the person sees what the action was given")
		require.Equal(t, calls, r.delegator.begins.Load(), "no grant before the yes")
		r.person.answer <- true
		require.NoError(t, <-done)
	}
	require.EqualValues(t, 2, r.delegator.begins.Load(), "one grant for each call")
	require.EqualValues(t, 2, r.delegator.releases.Load())
	require.Equal(t, []string{"p1 borrows owner-plugin owner-connection", "p1 borrows owner-plugin owner-connection"}, r.lending.made())
}

func TestNoYesNoBorrowedCall(t *testing.T) {
	r := newWindowBorrowRig(t)
	done := r.press(t, "borrow")
	r.question(t, done)
	r.person.answer <- false
	require.Equal(t, actionDeclinedCode, outcomeOf(<-done))
	r.ranNothing(t)

	r.hub.SetBroker(nil)
	require.Error(t, <-r.press(t, "borrow"), "with nobody to ask")
	r.ranNothing(t)
}

func TestABorrowedRunThatNoGrantAllowsIsRefusedBeforeTheQuestion(t *testing.T) {
	r := newWindowBorrowRig(t)
	r.lending.may = func(d sdkaction.Descriptor) error {
		require.Equal(t, borrowOwner, d.ConnectionOwner)
		return resourcev2.NewError("GRANT_DENIED", "Cross-plugin connection access is not permitted.")
	}
	require.Equal(t, "GRANT_DENIED", resourcev2.ErrorCode(<-r.press(t, "borrow")))
	require.Empty(t, r.person.asked, "the person was asked")
	r.ranNothing(t)
}

// The plugin is asked for its actions with the connection's id: a run that no grant allows does not reach that.
func TestAPluginWithNoGrantIsNotAskedForItsActions(t *testing.T) {
	declared := newWindowBorrowRig(t).descriptor(t, "borrow")
	r := newWindowBorrowRig(t)
	asked := 0
	list := r.fixture.p.list
	r.fixture.p.list = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
		asked++
		return list(ctx, route, typ)
	}
	r.lending.may = func(sdkaction.Descriptor) error {
		return resourcev2.NewError("GRANT_DENIED", "Cross-plugin connection access is not permitted.")
	}
	request := r.request("borrow", borrowedRoute1)
	request.ExpectedDescriptor = declared
	_, err := r.hub.Action(WithBorrowedRoute(r.windows.caller(1)), borrowConsumer, request)
	require.Equal(t, "GRANT_DENIED", resourcev2.ErrorCode(err))
	require.Zero(t, asked, "a plugin with no grant was told of the connection")
	r.ranNothing(t)
}

func TestAGrantThatEndsBetweenTheQuestionAndTheCallRefusesIt(t *testing.T) {
	r := newWindowBorrowRig(t)
	done := r.press(t, "borrow")
	r.question(t, done)
	r.lending.set(func() {
		r.lending.check = resourcev2.NewError("GRANT_DENIED", "Cross-plugin connection access is not permitted.")
	})
	r.person.answer <- true
	require.Equal(t, "GRANT_DENIED", resourcev2.ErrorCode(<-done))
	r.ranNothing(t)
}

func TestALoanThatEndsWhileThePersonReadsEndsTheQuestion(t *testing.T) {
	r := newWindowBorrowRig(t)
	done := r.press(t, "borrow")
	r.question(t, done)
	r.lending.set(func() { r.lending.end() })
	require.Error(t, <-done)
	r.ranNothing(t)
}

func TestABorrowerCannotRunWhatItNeverDeclared(t *testing.T) {
	r := newWindowBorrowRig(t)
	request := r.request("borrow", borrowedRoute1)
	declared := r.descriptor(t, "borrow")
	for name, change := range map[string]func(*sdkaction.Descriptor){
		"an id of no action":             func(d *sdkaction.Descriptor) { d.ID, request.Action = "delete", "delete" },
		"another owner than declared":    func(d *sdkaction.Descriptor) { d.ConnectionOwner, request.Action = "stranger", "borrow" },
		"an owner it declared none with": func(d *sdkaction.Descriptor) { d.ID, request.Action = "inspect", "inspect" },
	} {
		t.Run(name, func(t *testing.T) {
			named := declared.Clone()
			change(&named)
			request.ExpectedDescriptor = &named
			_, err := r.hub.Action(WithBorrowedRoute(r.windows.caller(1)), borrowConsumer, request)
			require.Error(t, err)
			require.Empty(t, r.person.asked)
			require.Empty(t, r.lending.made())
			r.ranNothing(t)
		})
	}
}

func TestOnlyAWindowAndAnAgentBorrow(t *testing.T) {
	r := newWindowBorrowRig(t)
	request := r.request("borrow", borrowedRoute1)
	request.ExpectedDescriptor = r.descriptor(t, "borrow")
	for name, caller := range map[string]context.Context{
		"host":        invocation.HostContext(t.Context()),
		"automation":  automationScope(borrowConsumer, borrowedRoute1).Context(t.Context()),
		"plugin":      invocation.ForPlugin(borrowConsumer).Context(t.Context()),
		"plugin page": r.windows.pluginUI(1),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := r.hub.Action(WithBorrowedRoute(caller), borrowConsumer, request)
			require.Error(t, err)
			require.Empty(t, r.lending.made())
			r.ranNothing(t)
		})
	}
	// An agent keeps its own way: the relay asked, the hub does not, and nothing of the window's lending is used.
	require.NoError(t, r.dispatch(agentCaller(t), t, "borrow", borrowedRoute1))
	require.Empty(t, r.lending.made())
	require.Empty(t, r.person.asked)
}

func TestAWindowListsTheBorrowedActionsAGrantAllows(t *testing.T) {
	r := newWindowBorrowRig(t)
	window := r.windows.caller(1)
	route := resourcev2.AccessRoute{Connection: borrowedRoute1}
	ids := func(owner string) []string {
		list, err := r.hub.GetBorrowedActions(window, borrowConsumer, owner, route)
		require.NoError(t, err)
		out := []string{}
		for _, d := range list {
			out = append(out, d.ID)
		}
		return out
	}
	require.Equal(t, []string{"borrow", "borrow-quiet", "borrow-write"}, ids(borrowOwner))
	require.Empty(t, ids("stranger"))

	r.lending.may = func(d sdkaction.Descriptor) error {
		if d.Effect != sdkaction.EffectRead {
			return resourcev2.NewError("GRANT_DENIED", "No update.")
		}
		return nil
	}
	require.Equal(t, []string{"borrow", "borrow-quiet"}, ids(borrowOwner), "a write where the grant has no update")

	asked := 0
	list := r.fixture.p.list
	r.fixture.p.list = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
		asked++
		return list(ctx, route, typ)
	}
	r.lending.may = func(sdkaction.Descriptor) error { return resourcev2.NewError("GRANT_DENIED", "No grant.") }
	require.Empty(t, ids(borrowOwner))
	require.Zero(t, asked, "a plugin with no grant is not told of the connection")
}

func TestTheRecordOfABorrowedWriteNamesBothPlugins(t *testing.T) {
	r := newWindowBorrowRig(t)
	service := newRecorderTestService(t)
	r.hub.SetRecorder(NewRecorder(service, nil, nil))
	done := r.press(t, "borrow-write")
	r.question(t, done)
	r.person.answer <- true
	require.NoError(t, <-done)
	records := service.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, borrowConsumer, records[0].Source.PluginID)
	require.Empty(t, records[0].Source.ConnectionID, "the id is of the owner's connection, not of one of this plugin's")
	require.Equal(t, "Label borrow-write via owner-plugin", records[0].Presentation.Title)
}

// The log of a run on a borrowed connection ends with the connection of the plugin that lends it, which the record does not name by its id.
func TestTheLogOfABorrowedRunEndsWithTheLendersConnection(t *testing.T) {
	service := newRecorderTestService(t)
	loan := &lentRun{record: recordedOwner{owner: borrowOwner, connectionID: "lent", connection: "Lent"}}
	_, err := NewRecorder(service, nil, nil).Begin(context.WithValue(t.Context(), loanKey{}, loan), borrowConsumer, resourcev2.ActionRequest{Action: "run"}, nil, "")
	require.NoError(t, err)
	session := "3f0c1a52-8a53-4f0c-9d5e-111111111111"
	_, _, err = NewAgentRecorder(service, nil).Begin(WithRecordedOwner(t.Context(), borrowOwner, "lent", "Lent"),
		access.Confirmation{PluginID: borrowConsumer, SessionID: session, MCPName: "consumer_run", Effect: string(sdkaction.EffectWrite)})
	require.NoError(t, err)
	records := service.Snapshot().Records
	require.Len(t, records, 2)
	for _, record := range records {
		_, err = service.ReportOwnedTask(nativeActionOwnerPrefix+borrowConsumer, sdkactivity.ReportTaskRequest{ID: record.ID, Presentation: resourcev2.ActivityPresentation{
			Title: "Run", Run: &resourcev2.ActivityRun{Log: []string{"line"}},
		}})
		require.NoError(t, err)
	}
	service.EndRunLogs(borrowOwner, "lent")
	for _, record := range records {
		run, _ := service.Run(record.ID)
		require.Empty(t, run.Run.Log)
	}
}

type movedOwnerHost struct{ Host }

func (movedOwnerHost) ConnectionMoved(plugin, connection string) error {
	if plugin == borrowOwner && connection == borrowedRoute1 {
		return resourcev2.NewError("CONFLICT", "It points at another cluster.")
	}
	return nil
}

// The connection is the owner's, so what is said of it is said of the owner's.
func TestABorrowedConnectionThatMovedSaysSo(t *testing.T) {
	r := newWindowBorrowRig(t)
	r.hub.host = movedOwnerHost{r.hub.host}
	require.ErrorContains(t, <-r.press(t, "borrow"), "It points at another cluster.")
	require.Empty(t, r.lending.made())
	r.ranNothing(t)
}
