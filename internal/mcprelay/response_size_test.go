package mcprelay

import (
	"context"
	"encoding/json"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/tools"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"
)

func responseBytes(n int) step {
	return func(ctx context.Context, s *ServiceWrapper) error { return s.SetResponseBytes(ctx, n) }
}

// TestResponseSizeOnlyAnAbsentKeyTakesTheDefault: a document that has no size, or a response with no bytes, is 32 KiB; one that has a
// size says what it says; a null, a zero and a size outside what a person may set are refused and are not read as the default.
func TestResponseSizeOnlyAnAbsentKeyTakesTheDefault(t *testing.T) {
	const head = `{"enabled":false,"port":9590,"token":"saved-token","global":{"preset":"read-only","toolOverrides":{}},` +
		`"pluginEnabled":{},"userPresets":{},"connections":{}`
	for _, c := range []struct {
		name     string
		response string
		want     int
		refused  string
	}{
		{"there is no response", ``, agentout.DefaultResponseBytes, ""},
		{"a response has no bytes", `,"response":{}`, agentout.DefaultResponseBytes, ""},
		{"the least", `,"response":{"bytes":8192}`, agentout.MinPersonBytes, ""},
		{"the most", `,"response":{"bytes":262144}`, agentout.MaxResponseBytes, ""},
		{"a size between", `,"response":{"bytes":65536}`, 65536, ""},
		{"a response that is null", `,"response":null`, 0, "response is null"},
		{"bytes that are null", `,"response":{"bytes":null}`, 0, "response.bytes is null"},
		{"bytes that are zero", `,"response":{"bytes":0}`, 0, "stored config is invalid: response bytes 0"},
		{"bytes below the least", `,"response":{"bytes":8191}`, 0, "stored config is invalid: response bytes 8191"},
		{"bytes above the most", `,"response":{"bytes":262145}`, 0, "stored config is invalid: response bytes 262145"},
		{"bytes that are negative", `,"response":{"bytes":-1}`, 0, "stored config is invalid: response bytes -1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			relay := New(Options{
				Log: logging.NewNop(), Store: &memoryStore{data: []byte(head + c.response + "}")}, Tools: &fakeTools{},
				Connections: &fakeConnections{}, Version: "test",
			})
			t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })
			err := relay.loadConfig()
			if c.refused != "" {
				require.ErrorContains(t, err, c.refused)
				require.False(t, relay.loaded, "a document that is refused is not loaded")
				return
			}
			require.NoError(t, err)
			require.Equal(t, c.want, relaySettingsConfig(relay).Response.Bytes)
		})
	}

	t.Run("a document that this version saved", func(t *testing.T) {
		saved := DefaultConfig("saved-token")
		saved.Response.Bytes = 131072
		encoded, err := json.Marshal(saved)
		require.NoError(t, err)
		relay := New(Options{Log: logging.NewNop(), Store: &memoryStore{data: encoded}, Tools: &fakeTools{}, Connections: &fakeConnections{}, Version: "test"})
		t.Cleanup(func() { require.NoError(t, relay.ServiceShutdown()) })
		require.NoError(t, relay.loadConfig())
		require.Equal(t, 131072, relaySettingsConfig(relay).Response.Bytes)
	})

	t.Run("the document of an older relay", func(t *testing.T) {
		_, service, _ := keysRelayOver(t, olderDocument, nil)
		require.Equal(t, agentout.DefaultResponseBytes, service.GetConfig().ResponseBytes)
	})
}

// TestResponseSizeAChangeAsksOnlyWhenItRaises: raising the size asks the person in the native window, and a refusal leaves the document
// and its revision as they were. Lowering it, and setting it to what it is, ask no one; the second saves nothing and moves no revision.
// A size that a person may not set is refused.
func TestResponseSizeAChangeAsksOnlyWhenItRaises(t *testing.T) {
	store := &countingStore{memoryStore: &memoryStore{}}
	relay, service, ctx := keysRelayWith(t, store, nil)
	require.Equal(t, agentout.DefaultResponseBytes, service.GetConfig().ResponseBytes)

	refusing := &askedBroker{answer: false}
	relay.broker = refusing.broker()
	savesBefore, revision := store.saves.Load(), configRevisionOf(relay)
	require.ErrorContains(t, service.SetResponseBytes(ctx, 65536), "approval denied")
	require.Equal(t, agentout.DefaultResponseBytes, service.GetConfig().ResponseBytes, "a refused raise changes nothing")
	require.Equal(t, savesBefore, store.saves.Load())
	require.Equal(t, revision, configRevisionOf(relay))
	asked := refusing.questions()
	require.Len(t, asked, 1)
	require.Equal(t, settingsConfirmationPrefix+"response-bytes", asked[0].MCPName)
	require.Equal(t, "Replies to AI tools go from 32 KiB to 64 KiB. "+
		"Clients with the relay credential may be sent larger replies of what they are already allowed to read.", asked[0].Message)
	require.Equal(t, map[string]string{"scope": "Reply size in bytes", "before": "32768", "after": "65536"}, detailsOf(t, asked[0]))

	relay.broker = nil
	require.ErrorContains(t, service.SetResponseBytes(ctx, 65536), "approval unavailable")
	require.Equal(t, agentout.DefaultResponseBytes, service.GetConfig().ResponseBytes)

	person := &askedBroker{answer: true}
	relay.broker = person.broker()
	require.NoError(t, service.SetResponseBytes(ctx, 65536))
	require.Equal(t, 65536, service.GetConfig().ResponseBytes)
	require.Len(t, person.questions(), 1)
	require.Greater(t, store.saves.Load(), savesBefore)

	revision = configRevisionOf(relay)
	require.NoError(t, service.SetResponseBytes(ctx, 16384), "lowering applies at once")
	require.Equal(t, 16384, service.GetConfig().ResponseBytes)
	require.Greater(t, configRevisionOf(relay), revision)

	revision, saves := configRevisionOf(relay), store.saves.Load()
	require.NoError(t, service.SetResponseBytes(ctx, 16384), "a change that changes nothing is no change")
	require.Equal(t, revision, configRevisionOf(relay), "it moves no revision")
	require.Equal(t, saves, store.saves.Load(), "and saves nothing")
	require.Len(t, person.questions(), 1, "lowering and no change asked no one")

	for _, size := range []int{0, -1, agentout.MinPersonBytes - 1, agentout.MaxResponseBytes + 1} {
		require.ErrorContains(t, service.SetResponseBytes(ctx, size), "response bytes "+strconv.Itoa(size), "a size that a person may not set is refused")
		require.Equal(t, 16384, service.GetConfig().ResponseBytes)
	}
	require.Len(t, person.questions(), 1, "and asks no one")

	var saved Config
	require.True(t, func() bool { found, err := store.LoadMCPRelayConfig(&saved); require.NoError(t, err); return found }())
	require.Equal(t, 16384, saved.Response.Bytes, "the size is in the document")
}

// TestResponseSizeTheQuestionSaysBothSizesOnItsFace: the person reads the two numbers in the message, not only in the details.
func TestResponseSizeTheQuestionSaysBothSizesOnItsFace(t *testing.T) {
	for _, c := range []struct {
		name          string
		to            int
		prepare       step
		wantSentence  string
		wantAfterSize string
	}{
		{"the default to the most", agentout.MaxResponseBytes, nil, "Replies to AI tools go from 32 KiB to 256 KiB. ", "262144"},
		{"the least to the default", agentout.DefaultResponseBytes, responseBytes(agentout.MinPersonBytes), "Replies to AI tools go from 8 KiB to 32 KiB. ", "32768"},
		{"a size that is not whole KiB", 100000, nil, "Replies to AI tools go from 32 KiB to 100000 bytes. ", "100000"},
	} {
		t.Run(c.name, func(t *testing.T) {
			relay, service, ctx := keysRelay(t)
			if c.prepare != nil {
				require.NoError(t, c.prepare(ctx, service))
			}
			person := &askedBroker{answer: true}
			relay.broker = person.broker()
			require.NoError(t, service.SetResponseBytes(ctx, c.to))
			asked := person.questions()
			require.Len(t, asked, 1)
			require.Equal(t, c.wantSentence+"Clients with the relay credential may be sent larger replies of what they are already allowed to read.", asked[0].Message)
			require.Equal(t, c.wantAfterSize, detailsOf(t, asked[0])["after"], "the details are as they were")
		})
	}
}

// TestResponseSizeAnApprovalIsForTheSizeThatWasAskedFor: a question for 256 KiB is open when one for 64 KiB is made, and the person
// refuses the first and approves the second. Only 64 KiB applies, and the refusal of one size does not stand for the other. The
// broker puts one question to the person at a time, so the second is shown after the first is answered.
func TestResponseSizeAnApprovalIsForTheSizeThatWasAskedFor(t *testing.T) {
	relay, service, ctx := keysRelay(t)
	asked := make(chan access.Confirmation, 2)
	answers := map[string]chan bool{"262144": make(chan bool, 1), "65536": make(chan bool, 1)}
	relay.broker = actions.NewBroker(settingsApproverFunc(func(ctx context.Context, req access.Confirmation) (bool, error) {
		var details map[string]string
		if err := json.Unmarshal([]byte(req.ArgumentsJSON), &details); err != nil {
			return false, err
		}
		asked <- req
		select {
		case answer := <-answers[details["after"]]:
			return answer, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}))

	largest := make(chan error, 1)
	go func() { largest <- service.SetResponseBytes(ctx, agentout.MaxResponseBytes) }()
	require.Equal(t, "262144", detailsOf(t, awaitSettingsEvent(t, asked))["after"])
	smaller := make(chan error, 1)
	go func() { smaller <- service.SetResponseBytes(ctx, 65536) }()

	answers["262144"] <- false
	require.ErrorContains(t, awaitSettingsEvent(t, largest), "approval denied")
	require.Equal(t, "65536", detailsOf(t, awaitSettingsEvent(t, asked))["after"])
	answers["65536"] <- true
	require.NoError(t, awaitSettingsEvent(t, smaller))
	require.Equal(t, 65536, relaySettingsConfig(relay).Response.Bytes, "what was approved is what applies")
}

// TestResponseSizeAMissingSizeIsTheLeastThatAPersonCanSet: a call that carries no admitted size is a bug, and the smallest reply is the
// safe one. A policy that holds no size, a read that was not admitted and a context with no call all answer it.
func TestResponseSizeAMissingSizeIsTheLeastThatAPersonCanSet(t *testing.T) {
	var unbound BoundRead
	require.Equal(t, agentout.MinPersonBytes, unbound.Budget().ResponseBytes)
	empty := Config{}
	require.Equal(t, agentout.MinPersonBytes, BoundRead{config: &empty}.Budget().ResponseBytes, "a document with no size")

	a, _, _, ctx := authorityFixture(t)
	require.Equal(t, agentout.MinPersonBytes, a.responseBytes(t.Context()), "a context with no call")
	_, call, err := a.BindRead(ctx, ResourcesRead, string(AreaContext), "", nil)
	require.NoError(t, err)
	require.Equal(t, agentout.DefaultResponseBytes, call.Budget().ResponseBytes, "a read that was admitted has the person's size")
}

// TestResponseSizeACallerThatIsNotTheWindowOfThePersonChangesNothing: a lowering is as much a change as a raise.
func TestResponseSizeACallerThatIsNotTheWindowOfThePersonChangesNothing(t *testing.T) {
	relay, service, ctx := keysRelay(t)
	person := &askedBroker{answer: true}
	relay.broker = person.broker()
	revision := configRevisionOf(relay)
	for _, size := range []int{agentout.MinPersonBytes, agentout.DefaultResponseBytes, agentout.MaxResponseBytes} {
		require.ErrorIs(t, service.SetResponseBytes(t.Context(), size), errSettingsWindow)
	}
	require.Equal(t, agentout.DefaultResponseBytes, service.GetConfig().ResponseBytes)
	require.Equal(t, revision, configRevisionOf(relay))
	require.Empty(t, person.questions())
	require.NoError(t, service.SetResponseBytes(ctx, agentout.MinPersonBytes))
}

// TestResponseSizeABoundReadHoldsTheSizeItWasAdmittedUnder: the budget of a read is the person's setting as it stood when the read was
// admitted. The update of the policy cancels that read, and the next one has the new size.
func TestResponseSizeABoundReadHoldsTheSizeItWasAdmittedUnder(t *testing.T) {
	a, cfg, _, ctx := authorityFixture(t)
	_, first, err := a.BindRead(ctx, ResourcesRead, string(AreaContext), "", nil)
	require.NoError(t, err)
	require.Equal(t, agentout.Budget{ResponseBytes: agentout.DefaultResponseBytes, ItemLimit: 0}, first.Budget())

	cfg.Response.Bytes = 131072
	a.UpdatePolicy(cfg)
	require.Equal(t, agentout.DefaultResponseBytes, first.Budget().ResponseBytes, "a read answers as it was admitted")
	_, second, err := a.BindRead(ctx, ResourcesRead, string(AreaContext), "", nil)
	require.NoError(t, err)
	require.Equal(t, agentout.Budget{ResponseBytes: 131072, ItemLimit: 0}, second.Budget())

	cfg.Response.Bytes = agentout.MinPersonBytes
	a.UpdatePolicy(cfg)
	_, third, err := a.BindRead(ctx, ResourcesRead, string(AreaContext), "", nil)
	require.NoError(t, err)
	require.Equal(t, agentout.MinPersonBytes, third.Budget().ResponseBytes)

	var unbound BoundRead
	require.Equal(t, agentout.MinPersonBytes, unbound.Budget().ResponseBytes, "a read that the authority did not admit has the least size")
}

// sizeFamily is a host family whose one read says which reply size its handler's context carries.
type sizeFamily struct {
	seen     atomic.Int64
	listener func()
}

func (*sizeFamily) ID() string   { return ident.HostPlugin }
func (*sizeFamily) Name() string { return "Omniview" }

func (f *sizeFamily) Tools() []actions.MCPHostTool {
	return []actions.MCPHostTool{{
		Descriptor: sdkaction.Descriptor{ID: "omniview/fixture.size.v1", Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil)},
		Handler: func(ctx context.Context, _ json.RawMessage) (actions.MCPHostResult, error) {
			f.seen.Store(int64(agentout.ResponseBytesFrom(ctx)))
			return actions.MCPHostResult{Result: sdktools.TextResult("ok"), Outcome: sdkaction.OutcomeSucceeded}, nil
		},
	}}
}

func (f *sizeFamily) Subscribe(changed func()) func() {
	f.listener = changed
	return func() {}
}

// TestResponseSizeReachesAHostHandlerInItsContext: a host family that sizes its own reply reads the number that the relay does, as it
// stands when the call is admitted.
func TestResponseSizeReachesAHostHandlerInItsContext(t *testing.T) {
	family := &sizeFamily{}
	h := hostHarness(t, family, map[string]tools.PluginTools{})
	h.relay.resync()
	session := h.connect(t, nil)

	text, isError := callText(t, session, "omniview_fixture_size", nil)
	require.False(t, isError, text)
	require.Equal(t, int64(agentout.DefaultResponseBytes), family.seen.Load(), "the default is what the person has not changed")

	require.NoError(t, h.service.SetResponseBytes(h.settingsCtx, 196608))
	text, isError = callText(t, session, "omniview_fixture_size", nil)
	require.False(t, isError, text)
	require.Equal(t, int64(196608), family.seen.Load(), "a raise reaches the next call")

	require.NoError(t, h.service.SetResponseBytes(h.settingsCtx, agentout.MinPersonBytes))
	_, isError = callText(t, session, "omniview_fixture_size", nil)
	require.False(t, isError)
	require.Equal(t, int64(agentout.MinPersonBytes), family.seen.Load(), "and a lowering the one after it")
}
