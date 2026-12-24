package mcprelay

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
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
// "now" one with none, "+now" one that the host keeps after the plugin stopped listing it, and "*now" one that a person added.
func identitiesOf(specs ...string) []resource.ConnectionIdentity {
	identities := make([]resource.ConnectionIdentity, len(specs))
	for i, spec := range specs {
		listed, kept := strings.CutPrefix(spec, "+")
		listed, manual := strings.CutPrefix(listed, "*")
		id, former, claims := strings.Cut(listed, "<")
		identities[i] = resource.ConnectionIdentity{ID: id, Stated: !kept && !manual, Added: kept || manual, Manual: manual}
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
	added, manual := map[string]bool{}, map[string]bool{}
	for i, identity := range identities {
		connections[i] = sdktypes.Connection{ID: identity.ID, Name: "Widgets " + identity.ID, FormerIDs: identity.FormerIDs}
		added["widgets/"+identity.ID] = identity.Added
		manual["widgets/"+identity.ID] = identity.Manual
	}
	r.hub.claiming, r.hub.added, r.hub.manual = map[string]bool{"widgets": true}, added, manual
	r.hub.connections["widgets"] = connections
	r.lent["gadgets/widgets"] = connections
	rediscover(r.relay)
}

// documentStore counts the saves of the relay's document, and fails them while failing is set.
type documentStore struct {
	memoryStore
	saves   atomic.Int32
	failing atomic.Bool
	onSave  func()
}

func (s *documentStore) SaveMCPRelayConfig(cfg, earlier any) error {
	if s.failing.Load() {
		return errors.New("the document cannot be saved")
	}
	s.saves.Add(1)
	if s.onSave != nil {
		s.onSave()
	}
	return s.memoryStore.SaveMCPRelayConfig(cfg, earlier)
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

// allowedOver is a row that the person allowed while these former ids were blocked.
func allowedOver(ids ...string) ConnectionPolicy {
	return ConnectionPolicy{Access: actions.AccessAllowed, AllowedOver: ids}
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
		"an allowance over the block":        {rows: map[string]ConnectionPolicy{"alpha": blocked, "now": allowedOver("alpha")}, listed: identitiesOf("now<alpha"), ask: "now", want: open},
		"an allowance older than the block":  {rows: map[string]ConnectionPolicy{"alpha": blocked, "now": allowed}, listed: identitiesOf("now<alpha"), ask: "now", want: shut},
		"an allowance over one of two":       {rows: map[string]ConnectionPolicy{"alpha": blocked, "older": blocked, "now": allowedOver("alpha")}, listed: identitiesOf("now<alpha,older"), ask: "now", want: shut},
		"an allowance over an unmatched row": {rows: map[string]ConnectionPolicy{"gone": blocked, "now": allowed}, listed: []resource.ConnectionIdentity{{ID: "now"}}, ask: "now", want: open},
		"a hand-added one beside a claimer":  {rows: map[string]ConnectionPolicy{"alpha": blocked}, listed: identitiesOf("one<alpha", "*mine"), ask: "mine", want: open},
		"a hand-added one, a row unclaimed":  {rows: map[string]ConnectionPolicy{"gone": blocked}, listed: identitiesOf("one<alpha", "*mine"), ask: "mine", want: shut},
		"a kept override beside a claimer":   {rows: map[string]ConnectionPolicy{"alpha": blocked}, listed: identitiesOf("one<alpha", "+old"), ask: "old", want: shut},
		"a hand-added one's own claim":       {rows: map[string]ConnectionPolicy{"alpha": blocked}, listed: identitiesOf("*mine<alpha"), ask: "mine", want: shut},
		"a claim of a listed id":             {rows: map[string]ConnectionPolicy{"real": blocked}, listed: identitiesOf("evil<real", "real"), ask: "evil", want: shut},
		"an added connection's claim":        {rows: map[string]ConnectionPolicy{"alpha": blocked}, listed: identitiesOf("+one<alpha", "+alpha"), ask: "one", want: shut},
		"a row an added one does not claim":  {rows: map[string]ConnectionPolicy{"real": blocked}, listed: identitiesOf("*mine", "real"), ask: "mine", want: open},
		"the own id claimed":                 {rows: map[string]ConnectionPolicy{"now": allowedOver("alpha"), "alpha": blocked}, listed: identitiesOf("now<now,alpha"), ask: "now", want: open},
		"an override kept under the old id":  {rows: map[string]ConnectionPolicy{"alpha": blocked}, listed: identitiesOf("now<alpha", "+alpha"), ask: "now", want: shut},
		"an added connection claims nothing": {rows: map[string]ConnectionPolicy{"gone": blocked}, listed: identitiesOf("now", "*mine"), ask: "mine", want: shut},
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

// A block set after the update holds through a downgrade: it is written under the former id too. An allowance never is, so
// the former id keeps what was closed, and Default on the new id closes it again.
func TestABlockIsWrittenUnderTheFormerIDAndAnAllowanceIsNot(t *testing.T) {
	r, store := newClaiming(t, nil, "alpha-1111111111")
	r.claim(t, "alpha-1111111111<alpha")
	require.Empty(t, store.saved(t), "no row, no write")

	r.access(t, "widgets", "", "alpha-1111111111", actions.AccessAllowed)
	require.NotContains(t, store.saved(t), "alpha", "an allowance makes no former row")
	r.access(t, "widgets", "", "alpha-1111111111", actions.AccessBlocked)
	require.Equal(t, actions.AccessBlocked, store.saved(t)["alpha"].Access)
	r.access(t, "widgets", "", "alpha-1111111111", actions.AccessAllowed)
	require.Equal(t, actions.AccessBlocked, store.saved(t)["alpha"].Access, "nor loosens one")
	require.True(t, graphReadable(r.relay, "widgets", "alpha-1111111111"), "the new id's own row wins")
	r.access(t, "widgets", "", "alpha-1111111111", actions.AccessInherit)
	require.Equal(t, actions.AccessBlocked, store.saved(t)["alpha"].Access)
	require.False(t, graphReadable(r.relay, "widgets", "alpha-1111111111"))
}

// Default on an inherited block would change no answer, so it is refused with the reason, and asks nothing and writes nothing.
func TestDefaultNeverLiftsAnInheritedBlock(t *testing.T) {
	var asked []string
	approver := settingsApproverFunc(func(_ context.Context, request access.Confirmation) (bool, error) {
		asked = append(asked, request.MCPName)
		return true, nil
	})
	r, store := newClaiming(t, func(o *Options) { o.Broker = actions.NewBroker(approver) }, "alpha")
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	for _, listed := range [][]string{{"one<alpha"}, {"one<alpha", "two<alpha"}} {
		r.claim(t, listed...)
		asked = nil
		saves := store.saves.Load()
		err := r.service.SetConnectionAccess(r.settingsCtx, "widgets", "", "one", actions.AccessInherit)
		require.ErrorContains(t, err, "choose Allowed to lift it")
		require.Empty(t, asked)
		require.Equal(t, saves, store.saves.Load())
	}
	r.access(t, "widgets", "", "one", actions.AccessAllowed)
	require.Equal(t, []string{"relay.settings.connection-access"}, asked)
	require.True(t, graphReadable(r.relay, "widgets", "one"))
	require.False(t, graphReadable(r.relay, "widgets", "two"))
	require.Equal(t, actions.AccessBlocked, store.saved(t)["alpha"].Access)
}

// A connection can drop out of the list for a moment while another claims its id. Nothing that is then chosen for the claimer
// opens the connection when it returns: not with a rule of its own, and not under block-by-default, where it has none.
func TestAChoiceOnAClaimerNeverOpensTheConnectionItClaims(t *testing.T) {
	for name, blocked := range map[string]func(t *testing.T, r renaming){
		"a blocked connection": func(t *testing.T, r renaming) {
			t.Helper()
			r.access(t, "widgets", "", "real", actions.AccessBlocked)
		},
		"block by default and no row": func(t *testing.T, r renaming) {
			t.Helper()
			require.NoError(t, r.service.SetBlockConnectionsByDefault(r.settingsCtx, true))
		},
	} {
		for _, choice := range []string{actions.AccessAllowed, actions.AccessInherit} {
			t.Run(name+" and "+accessLabel(choice), func(t *testing.T) {
				r, _ := newClaiming(t, nil, "real")
				blocked(t, r)
				r.claim(t, "evil<real")
				_ = r.service.SetConnectionAccess(r.settingsCtx, "widgets", "", "evil", actions.AccessAllowed)
				_ = r.service.SetConnectionAccess(r.settingsCtx, "widgets", "", "evil", choice)
				r.claim(t, "evil<real", "real")
				require.False(t, graphReadable(r.relay, "widgets", "real"))
			})
		}
	}
}

// A claim is the plugin's word: one that names the id of a listed connection never edits that connection's row.
func TestAClaimOfAListedIDNeverWritesItsRow(t *testing.T) {
	r, store := newClaiming(t, nil, "real")
	r.access(t, "widgets", "", "real", actions.AccessAllowed)
	r.claim(t, "evil<real", "real")
	r.access(t, "widgets", "", "evil", actions.AccessBlocked)
	require.Equal(t, actions.AccessAllowed, store.saved(t)["real"].Access)
	require.True(t, graphReadable(r.relay, "widgets", "real"))
}

// When the plugin cannot say what it lists itself, its connections keep their claims, so that what was restricted under a
// former id stays so, also where a kept override still lists that id.
func TestAnAddedConnectionKeepsTheRestrictionsItClaims(t *testing.T) {
	read := resourceGroupTools("widgets", "Widgets")
	r, store := newClaiming(t, nil, "alpha")
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, Scope{}, actions.PresetAll))
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, Scope{PluginID: "widgets", ConnectionID: "alpha"}, actions.PresetReadOnly))
	saves := store.saves.Load()

	r.claim(t, "+alpha-1111111111<alpha", "+alpha")

	cfg := relaySettingsConfig(r.relay)
	for _, tool := range read {
		require.Equal(t, tool.ReadOnly, cfg.ConnectionEnabled("widgets", "alpha-1111111111", tool), tool.MCPName)
	}
	require.Equal(t, saves, store.saves.Load(), "only what the plugin lists itself writes")
}

// What a read takes away is gone from the policy in force before it is saved.
func TestAReadRevokesBeforeItSaves(t *testing.T) {
	r, store := newClaiming(t, nil, "now")
	require.NoError(t, r.service.SetGraphReads(r.settingsCtx, true))
	r.claim(t, "now", "gone")
	r.access(t, "widgets", "", "gone", actions.AccessBlocked)
	r.claim(t, "now")
	require.True(t, graphReadable(r.relay, "widgets", "now"))
	var reachedAtSave atomic.Bool
	store.onSave = func() { reachedAtSave.Store(graphReadable(r.relay, "widgets", "now")) }
	r.claim(t, "now<gone")
	require.False(t, graphReadable(r.relay, "widgets", "now"))
	require.False(t, reachedAtSave.Load())
}

// Allowing one claimer allows no other: a second one that is listed while the person decides stays blocked.
func TestASecondClaimerDuringAQuestionStaysBlocked(t *testing.T) {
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
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	r.claim(t, "one<alpha")
	during.Store(true)
	// The arrival writes the block on the second claimer, which withdraws the question; asked again, it is allowed.
	require.Error(t, r.service.SetConnectionAccess(r.settingsCtx, "widgets", "", "one", actions.AccessAllowed))
	r.access(t, "widgets", "", "one", actions.AccessAllowed)
	require.True(t, graphReadable(r.relay, "widgets", "one"))
	require.False(t, graphReadable(r.relay, "widgets", "two"))
	require.Equal(t, actions.AccessBlocked, store.saved(t)["alpha"].Access)
}

// What the person sets to closed on the new id is under the former one at once, before the connections are read again.
func TestAPresetNoneIsWrittenUnderTheFormerIDAtOnce(t *testing.T) {
	r, store := newClaiming(t, nil, "one")
	r.claim(t, "one<alpha")
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, Scope{PluginID: "widgets", ConnectionID: "one"}, actions.PresetNone))
	require.Equal(t, actions.PresetNone, store.saved(t)["alpha"].Preset)
}

// The connection allowed on its new id is blocked again under the old one, as an earlier release of the app would do it. The
// next read writes the block on the connection itself and drops the allowance, so that it holds when the claim goes, and the
// person may choose again, which is asked.
func TestABlockMadeAfterAnAllowanceWinsUntilThePersonChoosesAgain(t *testing.T) {
	var asked []string
	approver := settingsApproverFunc(func(_ context.Context, request access.Confirmation) (bool, error) {
		asked = append(asked, request.MCPName)
		return true, nil
	})
	r, store := newClaiming(t, func(o *Options) { o.Broker = actions.NewBroker(approver) }, "alpha")
	r.claim(t, "one<alpha")
	r.access(t, "widgets", "", "one", actions.AccessAllowed)
	r.claim(t, "alpha")
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)

	r.claim(t, "one<alpha")
	require.False(t, graphReadable(r.relay, "widgets", "one"))
	require.Equal(t, actions.AccessBlocked, store.saved(t)["one"].Access)
	require.Empty(t, store.saved(t)["one"].AllowedOver)

	// It drops out of the list and returns, and its source goes while an override keeps it, with no claim.
	r.claim(t, "two")
	require.False(t, graphReadable(r.relay, "widgets", "one"))
	r.claim(t, "+one", "two")
	require.False(t, graphReadable(r.relay, "widgets", "one"))
	r.claim(t, "one<alpha")

	asked = nil
	r.access(t, "widgets", "", "one", actions.AccessAllowed)
	require.Equal(t, []string{"relay.settings.connection-access"}, asked)
	require.True(t, graphReadable(r.relay, "widgets", "one"))
	require.Equal(t, []string{"alpha"}, store.saved(t)["one"].AllowedOver)
	require.Equal(t, actions.AccessBlocked, store.saved(t)["alpha"].Access)
}

// An allowance over a block is over that block, not over the id: once the block is lifted, a new one under the old id wins.
func TestABlockMadeAgainUnderTheOldIDWinsOverAnEarlierAllowance(t *testing.T) {
	r, store := newClaiming(t, nil, "alpha")
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	r.claim(t, "one<alpha")
	r.access(t, "widgets", "", "one", actions.AccessAllowed)
	require.Equal(t, []string{"alpha"}, store.saved(t)["one"].AllowedOver)

	r.claim(t, "alpha")
	r.access(t, "widgets", "", "alpha", actions.AccessAllowed)
	require.Empty(t, store.saved(t)["one"].AllowedOver)
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	r.claim(t, "one<alpha")
	require.False(t, graphReadable(r.relay, "widgets", "one"))
}

// A block of the connection's own, with none behind it, asks before Default drops it, also where the default blocks as well.
func TestDroppingAnOwnBlockAsks(t *testing.T) {
	var asked []string
	approver := settingsApproverFunc(func(_ context.Context, request access.Confirmation) (bool, error) {
		asked = append(asked, request.MCPName)
		return true, nil
	})
	r, _ := newClaiming(t, func(o *Options) { o.Broker = actions.NewBroker(approver) }, "alpha")
	require.NoError(t, r.service.SetBlockConnectionsByDefault(r.settingsCtx, true))
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	asked = nil
	r.access(t, "widgets", "", "alpha", actions.AccessInherit)
	require.Equal(t, []string{"relay.settings.connection-access"}, asked)
}

// What the person set on the new id is not overwritten by what it inherits.
func TestAReadWritesNoPresetOverTheConnectionsOwn(t *testing.T) {
	r, store := newClaiming(t, nil, "alpha")
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, Scope{PluginID: "widgets", ConnectionID: "alpha"}, actions.PresetNone))
	r.claim(t, "one<alpha")
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, Scope{PluginID: "widgets", ConnectionID: "one"}, actions.PresetAll))
	r.claim(t, "one<alpha")
	require.Equal(t, actions.PresetAll, store.saved(t)["one"].Preset)
}

// The default preset over an inherited None would change nothing, and is refused with the reason.
func TestTheDefaultPresetNeverLiftsAnInheritedNone(t *testing.T) {
	r, store := newClaiming(t, nil, "alpha")
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, Scope{PluginID: "widgets", ConnectionID: "alpha"}, actions.PresetNone))
	r.claim(t, "one<alpha")
	saves := store.saves.Load()
	err := r.service.ApplyPreset(r.settingsCtx, Scope{PluginID: "widgets", ConnectionID: "one"}, "")
	require.ErrorContains(t, err, "choose another preset to lift it")
	require.Equal(t, saves, store.saves.Load())
}

// None set on the new id holds for a host that reads no claims: a tool turned on for the former id is not left on.
func TestNoneOnTheNewIDTurnsOffWhatTheFormerRowHadOn(t *testing.T) {
	for name, former := range map[string]string{"a row with no preset": "", "a row already none": actions.PresetNone} {
		t.Run(name, func(t *testing.T) {
			r, store := newClaiming(t, nil, "alpha")
			alpha := Scope{PluginID: "widgets", ConnectionID: "alpha"}
			if former != "" {
				require.NoError(t, r.service.ApplyPreset(r.settingsCtx, alpha, former))
			}
			require.NoError(t, r.service.SetToolOverride(r.settingsCtx, alpha, "widgets_remove", ToolOverride{Enabled: new(true)}))
			r.claim(t, "one<alpha")
			require.NoError(t, r.service.ApplyPreset(r.settingsCtx, Scope{PluginID: "widgets", ConnectionID: "one"}, actions.PresetNone))

			row := store.saved(t)["alpha"]
			require.Equal(t, actions.PresetNone, row.Preset)
			require.Nil(t, row.ToolOverrides["widgets_remove"].Enabled)
		})
	}
}

// Where two connections claim one former id, a block of one is not written under it: the other stays open.
func TestABlockOfOneOfTwoClaimersLeavesTheOtherOpen(t *testing.T) {
	r, store := newClaiming(t, nil, "alpha")
	r.claim(t, "one<alpha", "two<alpha")
	r.access(t, "widgets", "", "one", actions.AccessBlocked)
	r.claim(t, "one<alpha", "two<alpha")
	require.True(t, graphReadable(r.relay, "widgets", "two"))
	require.NotContains(t, store.saved(t), "alpha")
}

// What the host added keeps its claim after a failed source, but its plugin does not state it: a read writes nothing on it.
func TestAReadWritesNothingForAConnectionThatIsNotStated(t *testing.T) {
	r, store := newClaiming(t, nil, "alpha")
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	r.claim(t, "+one<alpha")
	require.False(t, graphReadable(r.relay, "widgets", "one"))
	require.NotContains(t, store.saved(t), "one")
}

// Only the preset None clears what is turned on under the former id, and it leaves what is turned off there.
func TestOnlyNoneClearsTheToolsTurnedOnForAFormerID(t *testing.T) {
	r, store := newClaiming(t, nil, "alpha")
	alpha := Scope{PluginID: "widgets", ConnectionID: "alpha"}
	one := Scope{PluginID: "widgets", ConnectionID: "one"}
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, alpha, "widgets_remove", ToolOverride{Enabled: new(true)}))
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, alpha, "widgets_inspect", ToolOverride{Enabled: new(false)}))
	r.claim(t, "one<alpha")

	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, one, actions.PresetReadOnly))
	require.Equal(t, new(true), store.saved(t)["alpha"].ToolOverrides["widgets_remove"].Enabled)

	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, one, actions.PresetNone))
	require.Nil(t, store.saved(t)["alpha"].ToolOverrides["widgets_remove"].Enabled)
	require.Equal(t, new(false), store.saved(t)["alpha"].ToolOverrides["widgets_inspect"].Enabled)
}

// What the person turned on for the old id over the preset None is theirs: a read leaves it, and an earlier release still
// reads it.
func TestAReadLeavesTheToolsTurnedOnForAFormerID(t *testing.T) {
	r, store := newClaiming(t, nil, "alpha")
	alpha := Scope{PluginID: "widgets", ConnectionID: "alpha"}
	require.NoError(t, r.service.ApplyPreset(r.settingsCtx, alpha, actions.PresetNone))
	require.NoError(t, r.service.SetToolOverride(r.settingsCtx, alpha, "widgets_remove", ToolOverride{Enabled: new(true)}))
	r.claim(t, "one<alpha")
	require.Equal(t, actions.PresetNone, store.saved(t)["one"].Preset)
	require.Equal(t, new(true), store.saved(t)["alpha"].ToolOverrides["widgets_remove"].Enabled)
}

// A settings question is withdrawn when a read writes rows: the claim may be gone by the time it is answered, and the answer
// would save the document as it was before them.
func TestAReadThatWritesRowsWithdrawsAQuestion(t *testing.T) {
	r, _ := newClaiming(t, nil, "alpha", "other")
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	started, decide, withdrawn := make(chan struct{}), make(chan struct{}), make(chan struct{})
	r.relay.broker = actions.NewBroker(settingsApproverFunc(func(ctx context.Context, _ access.Confirmation) (bool, error) {
		close(started)
		<-ctx.Done()
		close(withdrawn)
		<-decide
		return true, nil // An approval returned after the question was withdrawn cannot save.
	}))
	asked := make(chan error, 1)
	go func() {
		asked <- r.service.SetConnectionAccess(r.settingsCtx, "widgets", "", "other", actions.AccessAllowed)
	}()
	receiveRelay(t, started)
	r.claim(t, "one<alpha", "other")
	receiveRelay(t, withdrawn)
	r.claim(t, "one", "other")
	close(decide)
	require.Error(t, receiveRelay(t, asked))
	require.False(t, graphReadable(r.relay, "widgets", "one"))
}

// The rows can be written after the person approved and before the answer is saved, where nothing is left to withdraw: the
// answer is stale all the same. The check that a loan still stands runs there.
func TestRowsWrittenAfterAnApprovalMakeItStale(t *testing.T) {
	r, _ := newClaiming(t, nil, "alpha", "other")
	r.access(t, "widgets", "", "alpha", actions.AccessBlocked)
	var approved, during atomic.Bool
	r.relay.broker = actions.NewBroker(settingsApproverFunc(func(context.Context, access.Confirmation) (bool, error) {
		approved.Store(true)
		return true, nil
	}))
	// The relay's discovery asks for the loans too: only the question's own asks act.
	settle(r.relay) // the discovery that the block asked for is done before the lender is replaced
	type asking struct{}
	lent := r.relay.borrowedConnections
	r.relay.borrowedConnections = func(ctx context.Context, consumer, owner string, started bool) ([]sdktypes.Connection, error) {
		if ctx.Value(asking{}) != nil && approved.Load() && during.CompareAndSwap(false, true) {
			r.claim(t, "one<alpha", "other")
			r.claim(t, "one", "other")
		}
		return lent(ctx, consumer, owner, started)
	}
	settingsCtx := context.WithValue(r.settingsCtx, asking{}, true)
	require.Error(t, r.service.SetConnectionAccess(settingsCtx, "gadgets", "widgets", "other", actions.AccessAllowed))
	require.True(t, during.Load())
	require.False(t, graphReadable(r.relay, "widgets", "one"))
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
	list := listConnectionsInfo("widgets", "Widgets")
	graph := tool
	graph.MCPName, graph.Group, graph.nativeOperations = "widgets_graph", "", []string{"graph.read"}
	// The grouped write tool asks before a delete and not before a create or an update, until a rule says so.
	groups := resourceGroupTools("widgets", "Widgets")
	write := groups[slices.IndexFunc(groups, func(tool ToolInfo) bool { return tool.Group == resourceWriteGroup })]
	mutation := func(verb string) *ToolInfo {
		resolved := write
		resolved.Resource = &ResourceBinding{Operation: opResourceMutate, Verb: verb}
		resolved.Destructive = verb == "delete"
		return &resolved
	}
	cfg.Connections["widgets"]["alpha"].ToolOverrides[write.MCPName] = ToolOverride{Confirm: new(true)}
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
			authority.UpdateCatalog([]ToolInfo{tool, list, graph, write})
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
			listing := admit(&authorityCall{tool: list})
			reading := admit(&authorityCall{tool: graph})
			creating := admit(&authorityCall{tool: write, resolved: mutation("create"), connection: "beta"})
			updating := admit(&authorityCall{tool: write, resolved: mutation("update"), connection: "beta"})
			confirmed := admit(&authorityCall{tool: write, resolved: mutation("delete"), connection: "beta", confirm: true})
			next := cfg
			next.ids = listedAs(map[string][]string{"widgets": c.next})
			authority.narrow(next)
			require.Equal(t, c.ends, call.Err() != nil, "the tool call")
			require.Equal(t, c.ends, content.Err() != nil, "the content read")
			require.Equal(t, c.ends, listing.Err() != nil, "the list of connections")
			require.Equal(t, c.ends, reading.Err() != nil, "the tool that reads the graph")
			require.Equal(t, c.ends, creating.Err() != nil, "a create")
			require.Equal(t, c.ends, updating.Err() != nil, "an update")
			require.NoError(t, confirmed.Err(), "a call the person is asked about already")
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
