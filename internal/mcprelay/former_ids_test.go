package mcprelay

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

// identitiesOf reads connections as a test writes them: "now<before,older" is a connection its plugin lists with former ids,
// "now" one with none, and "+now" one that the host's profiles added.
func identitiesOf(specs ...string) []resource.ConnectionIdentity {
	identities := make([]resource.ConnectionIdentity, len(specs))
	for i, spec := range specs {
		listed, added := strings.CutPrefix(spec, "+")
		id, former, claims := strings.Cut(listed, "<")
		identities[i] = resource.ConnectionIdentity{ID: id, Stated: !added, Added: added}
		if claims {
			identities[i].FormerIDs = strings.Split(former, ",")
		}
	}
	return identities
}

// claim lists specs as the connections of widgets, a plugin that states former ids (identitiesOf).
func (r renaming) claim(t *testing.T, specs ...string) {
	t.Helper()
	settle(r.relay)
	identities := identitiesOf(specs...)
	connections := make([]sdktypes.Connection, len(identities))
	added := map[string]bool{}
	for i, identity := range identities {
		connections[i] = sdktypes.Connection{ID: identity.ID, Name: "Widgets " + identity.ID, FormerIDs: identity.FormerIDs}
		added["widgets/"+identity.ID] = identity.Added
	}
	r.hub.claiming, r.hub.added = map[string]bool{"widgets": true}, added
	r.hub.connections["widgets"] = connections
	r.lent["gadgets/widgets"] = connections
	rediscover(r.relay)
}

// documentStore counts the saves of the relay's document, and fails them while failing is set.
type documentStore struct {
	memoryStore
	saves   atomic.Int32
	failing atomic.Bool
}

func (s *documentStore) SaveMCPRelayConfig(cfg any) error {
	if s.failing.Load() {
		return errors.New("the document cannot be saved")
	}
	s.saves.Add(1)
	return s.memoryStore.SaveMCPRelayConfig(cfg)
}

// saved is the document as a host that knows nothing of former ids reads it.
func (s *documentStore) saved(t *testing.T) map[string]ConnectionPolicy {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	var document struct {
		Connections map[string]map[string]ConnectionPolicy `json:"connections"`
	}
	require.NoError(t, json.Unmarshal(s.data, &document))
	return document.Connections["widgets"]
}

func newClaiming(t *testing.T, configure func(*Options), ids ...string) (renaming, *documentStore) {
	t.Helper()
	store := new(documentStore)
	r := newRenaming(t, func(o *Options) {
		o.Store = store
		if configure != nil {
			configure(o)
		}
	}, ids...)
	require.NoError(t, r.service.SetGraphReads(r.settingsCtx, true))
	return r, store
}

// Which saved rows stand for a connection, one case for each row of H4's decision.
func TestWhichSavedRowsStandForAConnection(t *testing.T) {
	read := resourceGroupTools("widgets", "Widgets")[0]
	require.True(t, read.ReadOnly)
	blocked := ConnectionPolicy{Access: actions.AccessBlocked}
	allowed := ConnectionPolicy{Access: actions.AccessAllowed}
	preset := func(name string) ConnectionPolicy { return ConnectionPolicy{Policy: Policy{Preset: name}} }
	tool := func(override ToolOverride) ConnectionPolicy {
		return ConnectionPolicy{Policy: Policy{ToolOverrides: map[string]ToolOverride{read.MCPName: override}}}
	}
	type answer struct{ reach, enabled, confirm bool }
	open := answer{reach: true, enabled: true}
	shut := answer{}
	for name, c := range map[string]struct {
		rows         map[string]ConnectionPolicy
		listed       []resource.ConnectionIdentity
		ask          string
		blockDefault bool
		want         answer
	}{
		"the row of a former id":             {rows: map[string]ConnectionPolicy{"alpha": blocked}, listed: identitiesOf("now<alpha"), ask: "now", want: shut},
		"the preset none of one":             {rows: map[string]ConnectionPolicy{"alpha": preset(actions.PresetNone)}, listed: identitiesOf("now<alpha"), ask: "now", want: answer{reach: true}},
		"a preset of the person's":           {rows: map[string]ConnectionPolicy{"alpha": preset("mine")}, listed: identitiesOf("now<alpha"), ask: "now", want: answer{reach: true}},
		"a disabled tool":                    {rows: map[string]ConnectionPolicy{"alpha": tool(ToolOverride{Enabled: new(false)})}, listed: identitiesOf("now<alpha"), ask: "now", want: answer{reach: true}},
		"a required confirmation":            {rows: map[string]ConnectionPolicy{"alpha": tool(ToolOverride{Confirm: new(true)})}, listed: identitiesOf("now<alpha"), ask: "now", want: answer{reach: true, enabled: true, confirm: true}},
		"the second former id":               {rows: map[string]ConnectionPolicy{"older": blocked}, listed: identitiesOf("now<alpha,older"), ask: "now", want: shut},
		"a row nobody claims waits":          {rows: map[string]ConnectionPolicy{"gone": blocked}, listed: identitiesOf("now<alpha"), ask: "now", want: open},
		"two claimers, the first":            {rows: map[string]ConnectionPolicy{"alpha": blocked}, listed: identitiesOf("one<alpha", "two<alpha"), ask: "one", want: shut},
		"two claimers, the second":           {rows: map[string]ConnectionPolicy{"alpha": blocked}, listed: identitiesOf("one<alpha", "two<alpha"), ask: "two", want: shut},
		"an allowance is not inherited":      {rows: map[string]ConnectionPolicy{"alpha": allowed}, listed: identitiesOf("now<alpha"), ask: "now", blockDefault: true, want: shut},
		"the own row wins":                   {rows: map[string]ConnectionPolicy{"alpha": blocked, "now": allowed}, listed: identitiesOf("now<alpha"), ask: "now", want: open},
		"a claim of a listed id":             {rows: map[string]ConnectionPolicy{"real": blocked}, listed: identitiesOf("evil<real", "real"), ask: "evil", want: open},
		"the own id claimed":                 {rows: map[string]ConnectionPolicy{"now": allowed, "alpha": blocked}, listed: identitiesOf("now<now,alpha"), ask: "now", want: open},
		"an override kept under the old id":  {rows: map[string]ConnectionPolicy{"alpha": blocked}, listed: identitiesOf("now<alpha", "+alpha"), ask: "now", want: shut},
		"an added connection claims nothing": {rows: map[string]ConnectionPolicy{"gone": blocked}, listed: identitiesOf("now", "+mine"), ask: "mine", want: shut},
		"a renamed connection is new":        {rows: map[string]ConnectionPolicy{"alpha": blocked}, listed: identitiesOf("renamed<renamed"), ask: "renamed", want: open},
		"no trait, an unmatched rule":        {rows: map[string]ConnectionPolicy{"gone": blocked}, listed: []resource.ConnectionIdentity{{ID: "now"}}, ask: "now", want: shut},
		"no trait, a listed rule":            {rows: map[string]ConnectionPolicy{"other": blocked}, listed: []resource.ConnectionIdentity{{ID: "now"}, {ID: "other"}}, ask: "now", want: open},
		"a connection that is not listed":    {rows: map[string]ConnectionPolicy{"other": blocked}, listed: identitiesOf("other"), ask: "unknown", want: shut},
		"before any read":                    {rows: map[string]ConnectionPolicy{"other": blocked}, ask: "unknown", want: shut},
		"no rows":                            {listed: identitiesOf("now<alpha"), ask: "now", want: open},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := DefaultConfig("token")
			cfg.Global.Preset = actions.PresetAll
			cfg.BlockConnectionsByDefault = c.blockDefault
			cfg.UserPresets["mine"] = UserPreset{Tools: []string{"widgets_other"}}
			cfg.Connections["widgets"] = c.rows
			// A claim is of the plugin's own connections: this row of another plugin's is under an id that is claimed.
			cfg.Connections["sprockets"] = map[string]ConnectionPolicy{"unclaimed": blocked}
			if c.listed != nil {
				cfg.ids = viewOf(map[string][]resource.ConnectionIdentity{"widgets": c.listed})
			}
			require.Equal(t, c.want, answer{
				reach:   cfg.ConnectionAccess("widgets", c.ask),
				enabled: cfg.ConnectionEnabled("widgets", c.ask, read),
				confirm: cfg.ConnectionEnabled("widgets", c.ask, read) && cfg.Confirm("widgets", c.ask, read),
			})
		})
	}
}

// A block saved for a connection holds under the id its plugin lists it with now, for every path of an agent, and no other
// connection of the plugin gets it.
func TestABlockFollowsTheConnectionToItsNewID(t *testing.T) {
	r, store := newClaiming(t, nil, "alpha", "beta")
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)

	r.claim(t, "alpha-1111111111<alpha", "beta<beta")
	r.access(t, "gadgets", "widgets", "alpha-1111111111", actions.AccessAllowed)
	rediscover(r.relay)
	session := r.connect(t, nil)

	listed := listedConnections(t, session, "widgets")
	require.Len(t, listed, 1)
	require.Equal(t, "beta", listed[0].ID)
	require.NotContains(t, toolNames(t, session), "gadgets_borrow", "borrowed use")
	require.False(t, graphReadable(r.relay, "widgets", "alpha-1111111111"), "graph reads")
	require.True(t, graphReadable(r.relay, "widgets", "beta"), "the rule is alpha's alone")
	text, failed := callText(t, session, "widgets_inspect", inspectArgs("alpha-1111111111"))
	require.True(t, failed, text)
	require.Empty(t, r.hub.received())
	require.Equal(t, actions.AccessBlocked, store.saved(t)["alpha-1111111111"].Access, "kept under the new id")
	require.Equal(t, actions.AccessBlocked, store.saved(t)["alpha"].Access, "no row is moved")

	// The source of the connection goes, and the host's override keeps it: it claims nothing, and stays blocked.
	r.claim(t, "+alpha-1111111111", "beta")
	require.False(t, graphReadable(r.relay, "widgets", "alpha-1111111111"))
}

func TestAClosedConnectionIsWrittenOnceAndAgainAfterAFailedSave(t *testing.T) {
	r, store := newClaiming(t, nil, "alpha")
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, Scope{PluginID: "widgets", ConnectionID: "alpha"}, actions.PresetNone))

	saves := store.saves.Load()
	store.failing.Store(true)
	r.claim(t, "alpha-1111111111<alpha")
	require.False(t, graphReadable(r.relay, "widgets", "alpha-1111111111"))
	cfg := relaySettingsConfig(r.relay)
	require.Equal(t, actions.PresetNone, cfg.Connections["widgets"]["alpha-1111111111"].Preset, "held in memory")
	require.Equal(t, saves, store.saves.Load())

	store.failing.Store(false)
	for range 100 {
		r.claim(t, "alpha-1111111111<alpha")
	}
	require.Equal(t, saves+1, store.saves.Load(), "saved by the next read, and only once")
	require.Equal(t, actions.PresetNone, store.saved(t)["alpha-1111111111"].Preset)
}

func TestAPluginThatStatesNoFormerIDsGetsNoWrite(t *testing.T) {
	r, store := newClaiming(t, nil, "alpha")
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	saves := store.saves.Load()
	r.list(t, "alpha-1111111111")
	require.False(t, graphReadable(r.relay, "widgets", "alpha-1111111111"))
	require.Equal(t, saves, store.saves.Load())
}

// The update of a plugin over a document that v0.36.0 saved: what was blocked and restricted stays so under the new ids, the
// old rows are saved as they were, and the block is written beside them for a host that reads no claims.
func TestTheUpgradeKeepsWhatWasSaved(t *testing.T) {
	saved := DefaultConfig("saved-token")
	saved.BorrowedConnections = nil // v0.36.0 saved none.
	saved.Global.Preset = actions.PresetAll
	saved.Connections["widgets"] = map[string]ConnectionPolicy{
		"alpha": {Access: actions.AccessBlocked, Policy: Policy{ToolOverrides: map[string]ToolOverride{}}},
		"beta":  {Policy: Policy{Preset: actions.PresetReadOnly, ToolOverrides: map[string]ToolOverride{}}},
	}
	document, err := json.Marshal(saved)
	require.NoError(t, err)
	store := &documentStore{memoryStore: memoryStore{data: document}}
	r := newRenaming(t, func(o *Options) { o.Store = store }, "alpha", "beta")
	require.NoError(t, r.service.SetGraphReads(r.settingsCtx, true))

	r.claim(t, "alpha-1111111111<alpha", "beta-2222222222<beta")

	require.False(t, graphReadable(r.relay, "widgets", "alpha-1111111111"))
	cfg := relaySettingsConfig(r.relay)
	for _, tool := range resourceGroupTools("widgets", "Widgets") {
		require.Equal(t, tool.ReadOnly, cfg.ConnectionEnabled("widgets", "beta-2222222222", tool), tool.MCPName)
	}
	var document036 struct {
		Connections map[string]map[string]json.RawMessage `json:"connections"`
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	require.NoError(t, json.Unmarshal(store.data, &document036))
	rows := document036.Connections["widgets"]
	for id, row := range saved.Connections["widgets"] {
		before, marshalErr := json.Marshal(row)
		require.NoError(t, marshalErr)
		require.JSONEq(t, string(before), string(rows[id]), id)
	}
	require.Contains(t, string(rows["alpha-1111111111"]), `"access":"blocked"`)
	require.NotContains(t, rows, "beta-2222222222", "a preset that is not none is computed and never written")
}

// A block set after the update holds through a downgrade, and every access choice of the person's reaches the former row.
func TestAnAccessChoiceIsWrittenUnderTheFormerID(t *testing.T) {
	r, store := newClaiming(t, nil, "alpha-1111111111")
	r.claim(t, "alpha-1111111111<alpha")
	require.Empty(t, store.saved(t), "no row, no write")

	r.access(t, "widgets", "", "alpha-1111111111", actions.AccessBlocked)
	require.Equal(t, actions.AccessBlocked, store.saved(t)["alpha"].Access)
	r.access(t, "widgets", "", "alpha-1111111111", actions.AccessAllowed)
	require.Equal(t, actions.AccessAllowed, store.saved(t)["alpha"].Access)
	r.access(t, "widgets", "", "alpha-1111111111", actions.AccessInherit)
	require.Equal(t, actions.AccessInherit, store.saved(t)["alpha"].Access)
	rediscover(r.relay)
	require.True(t, graphReadable(r.relay, "widgets", "alpha-1111111111"))
}

func TestDefaultOnAnInheritedBlockAsksAndTwoClaimersStayBlocked(t *testing.T) {
	var asked []string
	var allow atomic.Bool
	approver := settingsApproverFunc(func(_ context.Context, request access.Confirmation) (bool, error) {
		asked = append(asked, request.MCPName)
		return allow.Load(), nil
	})
	allow.Store(true)
	r, store := newClaiming(t, func(o *Options) { o.Broker = actions.NewBroker(approver) }, "alpha")
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	r.claim(t, "one<alpha")

	asked, saves := nil, store.saves.Load()
	allow.Store(false)
	require.Error(t, r.service.SetConnectionAccess(r.settingsCtx, "widgets", "", "one", actions.AccessInherit))
	require.Equal(t, []string{"relay.settings.connection-access"}, asked)
	require.Equal(t, saves, store.saves.Load(), "denied writes nothing")

	allow.Store(true)
	r.claim(t, "one<alpha", "two<alpha")
	r.access(t, "widgets", "", "one", actions.AccessInherit)
	rediscover(r.relay)
	require.False(t, graphReadable(r.relay, "widgets", "one"))
	require.False(t, graphReadable(r.relay, "widgets", "two"))
	require.Equal(t, actions.AccessBlocked, store.saved(t)["alpha"].Access, "no write while two claim it")

	r.claim(t, "one<alpha")
	r.access(t, "widgets", "", "one", actions.AccessInherit)
	require.True(t, graphReadable(r.relay, "widgets", "one"), "the sole claimer's choice reaches the rule")
}

// A claim is the plugin's word: one that names the id of a listed connection never edits that connection's row.
func TestAClaimOfAListedIDNeverWritesItsRow(t *testing.T) {
	r, store := newClaiming(t, nil, "real")
	r.access(t, "widgets", "", "real", actions.AccessBlocked)
	r.claim(t, "evil<real", "real")
	r.access(t, "widgets", "", "evil", actions.AccessAllowed)
	require.Equal(t, actions.AccessBlocked, store.saved(t)["real"].Access)
	require.False(t, graphReadable(r.relay, "widgets", "real"))
}

// The person decides about one claimer: a second one that is listed meanwhile would be allowed by the same write. This one has
// an access of its own, so its arrival writes nothing, which would withdraw the question by itself.
func TestASecondClaimerDuringAQuestionWithdrawsTheWrite(t *testing.T) {
	var r renaming
	var during atomic.Bool
	approver := settingsApproverFunc(func(context.Context, access.Confirmation) (bool, error) {
		if during.CompareAndSwap(true, false) {
			r.claim(t, "one<alpha", "two<alpha")
		}
		return true, nil
	})
	var store *documentStore
	r, store = newClaiming(t, func(o *Options) { o.Broker = actions.NewBroker(approver) }, "alpha")
	r.claim(t, "one<alpha", "two")
	r.access(t, "widgets", "", "two", actions.AccessAllowed)
	r.claim(t, "alpha")
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	r.claim(t, "one<alpha")
	during.Store(true)
	require.Error(t, r.service.SetConnectionAccess(r.settingsCtx, "widgets", "", "one", actions.AccessAllowed))
	require.False(t, during.Load())
	require.Equal(t, actions.AccessBlocked, store.saved(t)["alpha"].Access)
}

// What the person sets to closed on the new id is under the former one at once, before the connections are read again.
func TestAPresetNoneIsWrittenUnderTheFormerIDAtOnce(t *testing.T) {
	r, store := newClaiming(t, nil, "one")
	r.claim(t, "one<alpha")
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, Scope{PluginID: "widgets", ConnectionID: "one"}, actions.PresetNone))
	require.Equal(t, actions.PresetNone, store.saved(t)["alpha"].Preset)
}

// A document can hold an allowance of the new id beside a block of the old one, from before the host read claims. Default then
// changes no answer for the connection, and still drops a block, so it asks.
func TestAChoiceThatDropsABlockOfAFormerIDAsks(t *testing.T) {
	var asked []string
	var deny atomic.Bool
	approver := settingsApproverFunc(func(_ context.Context, request access.Confirmation) (bool, error) {
		asked = append(asked, request.MCPName)
		return !deny.Load(), nil
	})
	saved := DefaultConfig("saved-token")
	saved.Connections["widgets"] = map[string]ConnectionPolicy{
		"alpha": {Access: actions.AccessBlocked}, "one": {Access: actions.AccessAllowed},
	}
	document, err := json.Marshal(saved)
	require.NoError(t, err)
	store := &documentStore{memoryStore: memoryStore{data: document}}
	r := newRenaming(t, func(o *Options) { o.Store, o.Broker = store, actions.NewBroker(approver) }, "one")
	r.claim(t, "one<alpha")
	asked = nil
	deny.Store(true)
	require.Error(t, r.service.SetConnectionAccess(r.settingsCtx, "widgets", "", "one", actions.AccessInherit))
	require.Equal(t, []string{"relay.settings.connection-access"}, asked)
}

// A list that gives a connection a rule requiring confirmation ends a running call that was admitted without one, and every
// read of content, which may have read of any connection. A list that only adds a connection ends neither.
func TestAReadThatRequiresAConfirmationEndsWhatWasAdmittedWithoutIt(t *testing.T) {
	tool := resourceGroupTools("widgets", "Widgets")[0]
	cfg := DefaultConfig("token")
	cfg.Enabled = true
	cfg.Global.Preset = actions.PresetAll
	cfg.Connections["widgets"] = map[string]ConnectionPolicy{"alpha": {Policy: Policy{
		ToolOverrides: map[string]ToolOverride{tool.MCPName: {Confirm: new(true)}},
	}}}
	cfg.ids = listedAs(map[string][]string{"widgets": {"alpha", "beta"}})
	require.True(t, cfg.ConnectionEnabled("widgets", "beta", tool))
	for name, c := range map[string]struct {
		next []string
		ends bool
	}{
		"a connection is added":            {next: []string{"alpha", "beta", "gamma"}},
		"the rule comes to the connection": {next: []string{"alpha-1111111111", "beta"}, ends: true},
	} {
		t.Run(name, func(t *testing.T) {
			authority := NewAuthority()
			authority.UpdatePolicy(cfg)
			authority.UpdateCatalog([]ToolInfo{tool})
			admit := func(call *authorityCall) context.Context {
				ctx, cancel := context.WithCancel(t.Context())
				t.Cleanup(cancel)
				call.principal = invocation.ForAgent(uuid.NewString()).Principal()
				call.ctx, call.cancel, call.bound = ctx, cancel, true
				authority.mu.Lock()
				defer authority.mu.Unlock()
				call.epoch, call.policy = authority.epoch, authority.policy
				authority.calls[call.principal.Owner()] = call
				return ctx
			}
			content := admit(&authorityCall{read: &readBinding{}})
			call := admit(&authorityCall{tool: tool, connection: "beta"})
			next := cfg
			next.ids = listedAs(map[string][]string{"widgets": c.next})
			authority.narrow(next)
			require.Equal(t, c.ends, call.Err() != nil, "the tool call")
			require.Equal(t, c.ends, content.Err() != nil, "the content read")
		})
	}
}

// What a connection lent to a plugin had restricted under its old id is restricted under the new one.
func TestARestrictionCarriedToALoanFollowsTheFormerID(t *testing.T) {
	read := resourceGroupTools("widgets", "Widgets")[0]
	cfg := DefaultConfig("token")
	cfg.Global.Preset = actions.PresetAll
	cfg.LegacyConnections = map[string]map[string]ConnectionPolicy{"gadgets": {"alpha": {Policy: Policy{
		Preset: actions.PresetReadOnly, ToolOverrides: map[string]ToolOverride{read.MCPName: {Confirm: new(true)}},
	}}}}
	cfg.ids = viewOf(map[string][]resource.ConnectionIdentity{"widgets": identitiesOf("now<alpha")})
	scope := Scope{PluginID: "gadgets", OwnerID: "widgets", ConnectionID: "now"}
	require.Equal(t, actions.PresetReadOnly, cfg.effectivePreset(scope))
	require.NoError(t, cfg.SetConnectionAccess(scope, actions.AccessAllowed))
	row := cfg.BorrowedConnections["gadgets"]["widgets"]["now"]
	require.Equal(t, actions.PresetReadOnly, row.Preset)
	require.True(t, *row.ToolOverrides[read.MCPName].Confirm)
}

// A list that changes one plugin's answers ends the calls whose answer changed and no other, and leaves a person's question
// open.
func TestAReadEndsOnlyTheCallsWhoseAnswerChanged(t *testing.T) {
	r := newRenaming(t, nil, "alpha", "beta")
	r.hub.connections["sprockets"] = []sdktypes.Connection{{ID: "s1"}, {ID: "s2"}}
	rediscover(r.relay)
	r.access(t, "sprockets", "", "s1", actions.AccessBlocked)
	release, done := heldCall(t, r, "beta")

	started, decide := make(chan struct{}), make(chan bool)
	r.relay.broker = actions.NewBroker(settingsApproverFunc(func(ctx context.Context, _ access.Confirmation) (bool, error) {
		close(started)
		select {
		case allowed := <-decide:
			return allowed, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}))
	asked := make(chan error, 1)
	go func() {
		asked <- r.service.SetConnectionAccess(r.settingsCtx, "widgets", "", "alpha", actions.AccessAllowed)
	}()
	receiveRelay(t, started)
	// sprockets lists s1 under another id: s2 inherits its block now.
	r.hub.connections["sprockets"] = []sdktypes.Connection{{ID: "s1-new"}, {ID: "s2"}}
	rediscover(r.relay)
	require.False(t, graphReadable(r.relay, "sprockets", "s2"))
	select {
	case decide <- false: // An approval would be a new policy, which ends every call.
	case askErr := <-asked:
		t.Fatalf("the question was withdrawn: %v", askErr)
	}
	require.ErrorContains(t, receiveRelay(t, asked), "approval")
	close(release)
	reply := receiveRelay(t, done)
	text, failed := toolText(t, reply.result, reply.err)
	require.False(t, failed, text)
}
