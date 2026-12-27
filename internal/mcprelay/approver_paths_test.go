package mcprelay

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// relayApprover is the person: it is shown each question once, in the order the broker offers them, and answers when the test says so.
type relayApprover struct {
	asked  chan access.Confirmation
	answer chan bool
}

func newRelayApprover() *relayApprover {
	return &relayApprover{asked: make(chan access.Confirmation, 4), answer: make(chan bool, 1)}
}

func (s *relayApprover) Approve(ctx context.Context, req access.Confirmation) (bool, error) {
	select {
	case s.asked <- req:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	select {
	case approved := <-s.answer:
		return approved, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

// automationRelay is a call of an automation, which no path of the relay admits: the grant of an automation is for the host's action runs, and the relay's windows and
// agent sessions are what the relay asks about. It is made in no session and no window, as the host makes it.
func automationRelay() context.Context {
	grant := invocation.NewGrantHandle("grant-0001", "plugin", "connection")
	return invocation.ForAutomation(grant).Context(context.Background())
}

// automationNeverAnswers is the approver of an automation's grants in a test of the relay. The relay's questions are the person's: an agent's call, an edit of the
// relay's settings and the copy of its credential, so a question of the relay put to this approver fails the test, and would be approved if it were put.
func automationNeverAnswers(t *testing.T) actions.BrokerOption {
	t.Helper()
	return actions.WithAutomation(relayApproverFunc(func(context.Context, access.Confirmation) (bool, error) {
		t.Error("a question of the relay was put to the approver of an automation")
		return true, nil
	}))
}

// relayRig drives one path of the relay that asks a person, through that path's own entry point.
type relayRig struct {
	// ask starts one request of the path and yields how it ended.
	ask func() <-chan string
	// end ends what the request came from: the agent's call, or the window of a settings edit.
	end func()
	// revoke takes back what the request was admitted on while its question stands: the relay's policy, for an agent's call. Nil where a path has no such thing.
	revoke func()
	// foreign makes one request from each kind of caller that may not ask the person, and says how it ended.
	foreign map[string]func() string
	// question is the whole question the person must be shown: written out from the request, not built by the code that builds it. Its id, its
	// instant and its invocation are the broker's and the relay's own, and are checked for what they must be.
	question func() access.Confirmation
	// effects is how many times a request got through to its effect: a call of the plugin's tool, a change of the relay's policy, or a credential
	// put on the clipboard.
	effects func() int
}

// requireQuestion holds the whole question the person was shown to the one the request must produce.
func (r relayRig) requireQuestion(t *testing.T, got access.Confirmation) {
	t.Helper()
	_, err := uuid.Parse(got.ID)
	require.NoError(t, err, "the broker names each question")
	require.False(t, got.RequestedAt.IsZero(), "the broker stamps the instant it asked")
	require.NotEmpty(t, got.InvocationID)
	want := r.question()
	want.ID, want.RequestedAt, want.InvocationID = got.ID, got.RequestedAt, got.InvocationID
	require.Equal(t, want, got)
}

// relayOutcomes is what a path ends with in each case, as the relay reports it.
type relayOutcomes struct {
	approved, refused, timedOut, ended, revoked string
	// first and second are how two requests end when the second is made while the first stands unanswered and the person approves each one that
	// is shown, and effectsOfBoth is how many got through. secondShown says whether the second is always put to the person: a settings edit that
	// the first one made stale is revoked with the rest of the pending approvals, and may be revoked before or after it was shown.
	first, second string
	secondShown   bool
	effectsOfBoth int
	// foreign is how a request of each kind of caller that may not ask ends.
	foreign map[string]string
}

func relayOutcome(err error) string {
	var refusal consentError
	switch {
	case err == nil:
		return "ran"
	case errors.As(err, &refusal):
		return string(refusal)
	case errors.Is(err, context.Canceled):
		return "cancelled"
	default:
		return err.Error()
	}
}

func goRelayOutcome(run func() string) <-chan string {
	done := make(chan string, 1)
	go func() { done <- run() }()
	return done
}

// openAgentRig is an agent's call through the relay's own entry once the call is bound to its session: Confirm, then prepareAgentAttempt, which
// asks, then the dispatch of the plugin's action through the hub.
func openAgentRig(t *testing.T, person *relayApprover) relayRig {
	// authorityFixture, with a session named as the relay names one: the recorder of agent runs takes only a UUID.
	const agentSession = "05095e14-58ed-47ae-8174-d13de64b69f2"
	a := NewAuthority()
	cfg := DefaultConfig("shared-secret")
	cfg.Enabled = true
	cfg.Global.Preset = actions.PresetAll
	write := pluginDescriptor("custom", sdkaction.ScopePlugin)
	write.Effect = sdkaction.EffectWrite
	write.ParamsSchema = closedFixtureSchema(map[string]sdkaction.SchemaProperty{"input": {Type: sdkaction.SchemaString}})
	tool := agentActionTools("plugin", "plugin", []sdkaction.Descriptor{write})[0]
	a.UpdatePolicy(cfg)
	a.UpdateCatalog([]ToolInfo{tool})
	sessionLife, endSession := context.WithCancel(context.Background())
	t.Cleanup(endSession)
	t.Cleanup(a.Retire)
	session := context.WithValue(a.Authenticate(sessionLife), authoritySessionKey{},
		&authoritySession{id: agentSession, epoch: a.epoch, ctx: sessionLife, cancel: endSession})
	hub := &hubFake{declared: map[string][]sdkaction.Descriptor{"plugin": {write}}, fakeConnections: &fakeConnections{}}
	relay := &Relay{
		log: logging.NewNop(), authority: a, broker: actions.NewBroker(person, automationNeverAnswers(t)), connections: hub,
		recorder: actions.NewAgentRecorder(newRelayActivity(t), nil),
	}
	args := []byte(`{"input":"immutable"}`)
	next := args
	call, endCall := context.WithCancel(session)
	t.Cleanup(endCall)
	return relayRig{
		ask: func() <-chan string {
			sent := next
			next = []byte(`{"input":"another"}`) // the same again would take the place of the first
			bound, err := a.Bind(call, tool, "", sent)
			require.NoError(t, err)
			return goRelayOutcome(func() string {
				_, runErr := relay.runToolAttempt(context.WithValue(bound, hubPinKey{}, &hubPin{}), tool, nil, sent)
				return relayOutcome(runErr)
			})
		},
		end: endCall,
		revoke: func() {
			cfg.Global.Preset = actions.PresetNone
			a.UpdatePolicy(cfg)
		},
		foreign: map[string]func() string{
			"an unauthenticated caller": func() string {
				_, err := a.Bind(context.Background(), tool, "", args)
				return relayOutcome(err)
			},
			"a tool the relay does not publish": func() string {
				unpublished := ToolInfo{MCPName: "other_custom", PluginID: "other", Name: "custom", Scope: ScopePlugin, Status: StatusOK}
				_, err := a.Bind(session, unpublished, "", args)
				return relayOutcome(err)
			},
			"an automation": func() string {
				_, err := a.Bind(automationRelay(), tool, "", args)
				return relayOutcome(err)
			},
		},
		question: func() access.Confirmation {
			a.mu.Lock()
			defer a.mu.Unlock()
			return access.Confirmation{
				MCPName: tool.MCPName, PluginID: tool.PluginID, PluginName: tool.PluginName, CredentialID: a.credential, Kind: string(invocation.KindAgent),
				SessionID: agentSession, PolicyRevision: a.policy, CatalogRevision: a.catalog,
				Target:        invocation.Target{Provider: tool.PluginID, Connection: "", ResourceType: "", Object: "", Action: tool.Name, Scope: nil},
				ArgumentsJSON: string(args), Stage: "exact", Title: tool.MCPName, Label: "Run", Effect: "write", ProviderDeclared: true, DescriptorDigest: tool.descriptorDigest,
				Parameters: []access.Given{{Name: "input", Value: "immutable"}},
			}
		},
		effects: hub.callCount,
	}
}

// settingsRelay is a relay with its settings window, which is how the relay's own questions are asked.
func settingsRelay(t *testing.T, person *relayApprover) (*Relay, *ServiceWrapper, context.Context, func(), string) {
	relay := New(Options{
		Log: logging.NewNop(), Store: &memoryStore{}, Connections: &fakeConnections{}, Version: "test",
		Broker: actions.NewBroker(person, automationNeverAnswers(t)), Notifier: new(recordingNotifier),
	})
	require.NoError(t, relay.loadConfig())
	windows, window, closeWindow := newSettingsTestWindow(t)
	_, scope, err := windows.AdmitCaller(window)
	require.NoError(t, err)
	return relay, &ServiceWrapper{Relay: relay, Windows: windows}, window, closeWindow, scope.Principal().Owner()
}

func settingsForeign(window context.Context, run func(context.Context) string) map[string]func() string {
	return map[string]func() string{
		"an unauthenticated caller":         func() string { return run(context.Background()) },
		"a browser page":                    func() string { return run(invocation.WithPage(window, "browser-document")) },
		"a window that is not the caller's": func() string { return run(invocation.WithNativeWindowID(window, 2)) },
		"an automation":                     func() string { return run(automationRelay()) },
	}
}

func openSettingsRig(t *testing.T, person *relayApprover) relayRig {
	relay, service, window, closeWindow, owner := settingsRelay(t, person)
	revision := func() uint64 {
		relay.mu.Lock()
		defer relay.mu.Unlock()
		return relay.configRevision
	}
	started := revision()
	details := map[string]string{settingsScopeKey: Scope{}.String(), settingsBeforeKey: string(actions.PresetReadOnly), settingsAfterKey: string(actions.PresetAll)}
	arguments, err := json.Marshal(details)
	require.NoError(t, err)
	run := func(ctx context.Context) string {
		return relayOutcome(service.ApplyPreset(ctx, Scope{}, actions.PresetAll))
	}
	return relayRig{
		ask:     func() <-chan string { return goRelayOutcome(func() string { return run(window) }) },
		end:     closeWindow,
		revoke:  nil,
		foreign: settingsForeign(window, run),
		question: func() access.Confirmation {
			return access.Confirmation{
				MCPName: "relay.settings.apply-preset", Kind: string(invocation.KindWindow), SessionID: owner, PolicyRevision: started,
				Target:        invocation.Target{Provider: "", Connection: "", ResourceType: "", Object: "", Action: "relay.settings.apply-preset", Scope: details},
				ArgumentsJSON: string(arguments), Stage: "settings", Title: "Change agent tool preset",
				Message: "This preset can allow more tools now or through later global changes. Applying it clears enabled and disabled overrides in this scope.",
				Label:   "Apply preset", Effect: "write",
			}
		},
		effects: func() int { return int(revision() - started) },
	}
}

// openCredentialRig is the copy of the relay's bearer credential to the clipboard: the one question whose answer lets the credential leave the relay.
func openCredentialRig(t *testing.T, person *relayApprover) relayRig {
	relay, service, window, closeWindow, owner := settingsRelay(t, person)
	var copied atomic.Int32
	notifierOf(relay).setClipboard(func(string) bool {
		copied.Add(1)
		return true
	})
	relay.mu.Lock()
	endpoint, started := relay.endpointLocked(), relay.configRevision
	relay.mu.Unlock()
	details := map[string]string{"endpoint": endpoint, "format": "Claude CLI command"}
	arguments, err := json.Marshal(details)
	require.NoError(t, err)
	run := func(ctx context.Context) string { return relayOutcome(service.CopyClientSetup(ctx, ClientSetupClaude)) }
	return relayRig{
		ask:     func() <-chan string { return goRelayOutcome(func() string { return run(window) }) },
		end:     closeWindow,
		revoke:  nil,
		foreign: settingsForeign(window, run),
		question: func() access.Confirmation {
			return access.Confirmation{
				MCPName: "relay.settings.copy-credential", Kind: string(invocation.KindWindow), SessionID: owner, PolicyRevision: started,
				Target:        invocation.Target{Provider: "", Connection: "", ResourceType: "", Object: "", Action: "relay.settings.copy-credential", Scope: details},
				ArgumentsJSON: string(arguments), Stage: "credential", Title: "Copy agent server credential",
				Message: "Anyone with the copied credential can use the agent server as its policy allows.\n\n" +
					"The clipboard will contain it. It is taken off the clipboard after a minute, if it is still there.",
				Label: "Copy credential", Effect: "write",
			}
		},
		effects: func() int { return int(copied.Load()) },
	}
}

type relayScenario struct {
	name string
	run  func(t *testing.T, person *relayApprover, rig relayRig, want relayOutcomes)
}

func relayScenarios() []relayScenario {
	return []relayScenario{
		{"approved", relayApproved},
		{"refused", relayRefused},
		{"timed out", relayTimedOut},
		{"what the request came from ends", relayEnded},
		{"what the request was admitted on is revoked", relayRevoked},
		{"second request while one is pending", relaySecondRequest},
		{"callers that may not ask the person", relayForeignCallers},
	}
}

// nextQuestion is what the person is shown next. A request that ends without asking is a failure of its own, not a wait.
func nextQuestion(t *testing.T, person *relayApprover, done <-chan string) access.Confirmation {
	t.Helper()
	select {
	case question := <-person.asked:
		return question
	case outcome := <-done:
		t.Fatalf("the request ended without asking the person: %s", outcome)
		return access.Confirmation{}
	}
}

func relayApproved(t *testing.T, person *relayApprover, rig relayRig, want relayOutcomes) {
	done := rig.ask()
	rig.requireQuestion(t, nextQuestion(t, person, done))
	person.answer <- true
	require.Equal(t, want.approved, <-done)
	require.Equal(t, 1, rig.effects())
}

func relayRefused(t *testing.T, person *relayApprover, rig relayRig, want relayOutcomes) {
	done := rig.ask()
	nextQuestion(t, person, done)
	person.answer <- false
	require.Equal(t, want.refused, <-done)
	require.Zero(t, rig.effects(), "a refused request got through")
}

func relayTimedOut(t *testing.T, person *relayApprover, rig relayRig, want relayOutcomes) {
	done := rig.ask()
	nextQuestion(t, person, done)
	time.Sleep(2 * time.Minute)
	require.Equal(t, want.timedOut, <-done)
	require.Zero(t, rig.effects(), "a request nobody answered got through")
}

func relayEnded(t *testing.T, person *relayApprover, rig relayRig, want relayOutcomes) {
	done := rig.ask()
	nextQuestion(t, person, done)
	rig.end()
	require.Equal(t, want.ended, <-done)
	require.Zero(t, rig.effects(), "a request whose caller was gone got through")
}

func relayRevoked(t *testing.T, person *relayApprover, rig relayRig, want relayOutcomes) {
	if rig.revoke == nil {
		return
	}
	done := rig.ask()
	nextQuestion(t, person, done)
	rig.revoke()
	require.Equal(t, want.revoked, <-done, "revocation must not wait for the person")
	require.Zero(t, rig.effects(), "a request whose authority was revoked got through")
}

func relaySecondRequest(t *testing.T, person *relayApprover, rig relayRig, want relayOutcomes) {
	first := rig.ask()
	nextQuestion(t, person, first)
	second := rig.ask()
	synctest.Wait()
	require.Empty(t, person.asked, "the person is asked one question at a time")
	person.answer <- true
	require.Equal(t, want.first, <-first)
	synctest.Wait()
	select {
	case <-person.asked:
		person.answer <- true
	default:
		require.False(t, want.secondShown, "the second request was not put to the person after the first")
	}
	require.Equal(t, want.second, <-second)
	require.Equal(t, want.effectsOfBoth, rig.effects())
}

func relayForeignCallers(t *testing.T, person *relayApprover, rig relayRig, want relayOutcomes) {
	require.ElementsMatch(t, slices.Collect(maps.Keys(want.foreign)), slices.Collect(maps.Keys(rig.foreign)))
	for _, kind := range slices.Sorted(maps.Keys(want.foreign)) {
		require.Equal(t, want.foreign[kind], rig.foreign[kind](), "%s", kind)
		synctest.Wait()
		require.Empty(t, person.asked, "%s was put to the person", kind)
		require.Zero(t, rig.effects(), "%s got through", kind)
	}
}

// TestEveryRelayPathThatAsksAPersonPutsItToOneApprover holds the three paths of the relay that ask a person: an agent's call, which the relay asks
// before it reaches the hub and which is run here through its own entry (the confirmation of the bound call, the question, and the dispatch to
// the plugin's tool); an edit of the relay's own settings; and the copy of its credential to the clipboard. The last two only an authenticated
// native window may ask. Each must end as it has always ended when the person approves (the question is whole, as the request makes it),
// refuses or does not answer in time, when what the request came from ends or its authority is revoked, when a second request is made while
// one stands, and when the caller is one that may not ask. Whoever asks, only the approver's yes lets a request through: every cell but the
// approved ones counts that nothing got through.
func TestEveryRelayPathThatAsksAPersonPutsItToOneApprover(t *testing.T) {
	const settingsPrefix = "mcp relay settings approval "
	paths := []struct {
		name string
		open func(*testing.T, *relayApprover) relayRig
		want relayOutcomes
	}{
		{"agent call", openAgentRig, relayOutcomes{
			approved: "ran", refused: "denied", timedOut: "timeout", ended: "cancelled", revoked: "cancelled",
			first: "ran", second: "ran", secondShown: true, effectsOfBoth: 2,
			foreign: map[string]string{
				"an unauthenticated caller": errAuthority.Error(), "a tool the relay does not publish": errAuthority.Error(),
				"an automation": errAuthority.Error(),
			},
		}},
		{"settings edit", openSettingsRig, relayOutcomes{
			approved: "ran", refused: settingsPrefix + "denied", timedOut: settingsPrefix + "timeout", ended: "cancelled",
			first: "ran", second: errSettingsStale.Error(), secondShown: false, effectsOfBoth: 1,
			foreign: map[string]string{
				"an unauthenticated caller": errSettingsWindow.Error(), "a browser page": errSettingsWindow.Error(),
				"a window that is not the caller's": errSettingsWindow.Error(), "an automation": errSettingsWindow.Error(),
			},
		}},
		{"credential copy", openCredentialRig, relayOutcomes{
			approved: "ran", refused: settingsPrefix + "denied", timedOut: settingsPrefix + "timeout", ended: "cancelled",
			first: "ran", second: "ran", secondShown: true, effectsOfBoth: 2,
			foreign: map[string]string{
				"an unauthenticated caller": errSettingsWindow.Error(), "a browser page": errSettingsWindow.Error(),
				"a window that is not the caller's": errSettingsWindow.Error(), "an automation": errSettingsWindow.Error(),
			},
		}},
	}
	for _, path := range paths {
		t.Run(path.name, func(t *testing.T) {
			for _, scenario := range relayScenarios() {
				t.Run(scenario.name, func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						person := newRelayApprover()
						rig := path.open(t, person)
						scenario.run(t, person, rig, path.want)
						synctest.Wait()
						require.Empty(t, person.asked, "a question was put to the person and not taken")
					})
				})
			}
		})
	}
}
