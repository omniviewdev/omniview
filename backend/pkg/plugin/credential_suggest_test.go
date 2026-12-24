package plugin

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

const (
	acmePlugin    = "acme"
	widgetsPlugin = "widgets"
	gadgetsPlugin = "gadgets"
	widgetIssuer  = "widget-token"
	acmeCluster   = "cluster-one"
	acmeServer    = "https://one.example.test:6443"
	sharedProfile = "team@0123456789abcdef"
)

// listedConnections is what the plugins list, visited in no order, as the controller visits it.
type listedConnections map[string][]types.Connection

func (l listedConnections) VisitConnections(visit func(string, *types.Connection)) {
	for plugin, connections := range l {
		for i := range connections {
			visit(plugin, &connections[i])
		}
	}
}

func widgetDeclaration() credential.IssuerDeclaration {
	return credential.IssuerDeclaration{
		ID: widgetIssuer, Produces: credential.TypeBearer, Revocation: credential.TTLBound,
		Parameters: []credential.Field{{Name: "cluster", Required: true}, {Name: "region", Required: true}, {Name: "role"}},
	}
}

func signInParameters() map[string]string {
	return map[string]string{"cluster": "c1", "region": "r1", "role": "role-one"}
}

func holderOf(id string) types.Connection {
	return types.Connection{ID: id, Keys: []link.ConnectionKey{{Kind: link.KindAWSProfile, Value: sharedProfile}}}
}

type suggestFixture struct {
	*bindingFixture
	client  *scriptedIssuerClient
	lists   listedConnections
	events  *testRecordingEmitter
	service *CredentialService
}

// newSuggestFixture is a host where a connection of acme signs in with a profile that the connection "team" of widgets
// holds, and widgets issues a token of it.
func newSuggestFixture(t *testing.T, change ...func(*credential.IssuerDeclaration)) *suggestFixture {
	t.Helper()
	return suggestOver(t, newBindingFixture(t), change...)
}

func suggestOver(t *testing.T, f *bindingFixture, change ...func(*credential.IssuerDeclaration)) *suggestFixture {
	t.Helper()
	declared := widgetDeclaration()
	for _, apply := range change {
		apply(&declared)
	}
	s := &suggestFixture{
		bindingFixture: f,
		client:         &scriptedIssuerClient{candidates: candidatesOf(credential.TypeBearer, "team")},
		lists: listedConnections{
			acmePlugin: {{
				ID:     acmeCluster,
				Keys:   []link.ConnectionKey{{Kind: link.KindHTTPOrigin, Value: acmeServer}},
				SignIn: link.SignIns{{Kind: link.KindAWSProfile, Value: sharedProfile, Parameters: signInParameters()}},
			}},
			widgetsPlugin: {holderOf("team")},
		},
		events: &testRecordingEmitter{},
	}
	f.install(acmePlugin, bindingInventory(acmePlugin))
	s.issuerPlugin(widgetsPlugin, declared, s.client)
	f.pm.credentialBinds.listed = s.lists
	s.service = NewCredentialService(f.pm, s.events, &answeringApprover{answer: nil}, nil)
	return s
}

func (s *suggestFixture) issuerPlugin(id string, declared credential.IssuerDeclaration, client issuerClient) {
	s.t.Helper()
	s.install(id, credential.Inventory{Issuers: []credential.IssuerDeclaration{declared}})
	b := &s.pm.credentialBinds
	b.mu.Lock()
	defer b.mu.Unlock()
	process := b.processes[id]
	process.issuer = client
	b.processes[id] = process
}

func (s *suggestFixture) suggest() []CredentialSlotSuggestions {
	s.t.Helper()
	got, err := s.service.SuggestCredentials(s.t.Context(), acmePlugin, acmeCluster)
	require.NoError(s.t, err)
	require.NotNil(s.t, got, "a list is a list on the wire")
	return got
}

func (s *suggestFixture) recipe(parameters map[string]string) credentialhost.CredentialID {
	s.t.Helper()
	id, err := s.pm.IssuedCredentials().Create(s.t.Context(), NewIssuedCredential{
		IssuerPlugin: widgetsPlugin, Issuer: widgetIssuer, Candidate: "team", Label: "a token", Parameters: parameters,
	})
	require.NoError(s.t, err)
	return id
}

// forAPI is the answer that gives the ways to the slot "api", with none left out.
func forAPI(ways ...CredentialSuggestion) []CredentialSlotSuggestions {
	return []CredentialSlotSuggestions{{Slot: api, Ways: ways, LeftOut: 0}}
}

func createSuggestion(holder, connection string) CredentialSuggestion {
	return CredentialSuggestion{
		Action: CredentialSuggestionCreate, Reason: CredentialSuggestionSignIn, Credential: "",
		IssuerPlugin: holder, Issuer: widgetIssuer, Candidate: connection, Parameters: signInParameters(),
		HolderPlugin: holder, HolderConnection: connection,
	}
}

// writeNothing is a manager that fails the test on a change of a binding.
type writeNothing struct {
	Manager
	t *testing.T
}

func (m writeNothing) SetCredentialBinding(
	context.Context, string, string, string, credentialhost.CredentialID, BindingApply,
) (BindingOutcome, error) {
	m.t.Error("a suggestion bound a slot")
	return BindingOutcome{}, nil
}

func (m writeNothing) ClearCredentialBinding(context.Context, string, string, string, BindingApply) (BindingOutcome, error) {
	m.t.Error("a suggestion cleared a slot")
	return BindingOutcome{}, nil
}

// Every read of the records that a suggestion makes is one that raises no dialog.
func (m writeNothing) CredentialBindings(ctx context.Context, pluginID, connectionID string) ([]CredentialBinding, error) {
	if keycustody.PromptsAllowed(ctx) {
		m.t.Error("a suggestion read the bindings where a person could be asked")
	}
	return m.Manager.CredentialBindings(ctx, pluginID, connectionID)
}

func TestASignInThatAnotherPluginHoldsSuggestsACredentialOfItsIssuerAndWritesNothing(t *testing.T) {
	s := newSuggestFixture(t)
	front := s.hooked()
	front.hooks(nil, func(credentialstore.Record, func() error) error {
		t.Error("a suggestion wrote a record")
		return nil
	})
	front.hookDelete(func(string, func() error) error {
		t.Error("a suggestion deleted a record")
		return nil
	})
	s.service = NewCredentialService(writeNothing{Manager: s.pm, t: t}, s.events, nil, nil)

	require.Equal(t, forAPI(createSuggestion(widgetsPlugin, "team")), s.suggest())

	require.Empty(t, s.client.asked(), "no lease is asked for")
	require.Empty(t, s.events.events, "and nothing is told")
}

func TestARecipeOfTheSameIssuerCandidateAndSettingsIsOfferedInsteadOfAnother(t *testing.T) {
	s := newSuggestFixture(t)
	other := signInParameters()
	delete(other, "role")
	s.recipe(other)
	require.Equal(t, forAPI(createSuggestion(widgetsPlugin, "team")), s.suggest(),
		"a recipe with other settings signs in as another identity")

	first, second := s.recipe(signInParameters()), s.recipe(signInParameters())

	bind := func(id credentialhost.CredentialID) CredentialSuggestion {
		suggestion := createSuggestion(widgetsPlugin, "team")
		suggestion.Action, suggestion.Credential = CredentialSuggestionBind, id
		return suggestion
	}
	got := s.suggest()
	require.Len(t, got, 1)
	require.ElementsMatch(t, []CredentialSuggestion{bind(first), bind(second)}, got[0].Ways, "two that fit are both shown")
}

func TestNothingIsSuggestedThatWouldNotSignInAsTheConfigurationSays(t *testing.T) {
	type declaration = credential.IssuerDeclaration
	for name, c := range map[string]struct {
		issuer func(*declaration)
		host   func(*suggestFixture)
	}{
		"an issuer that cannot take the role": {issuer: func(d *declaration) { d.Parameters = d.Parameters[:2] }},
		"a required parameter that the sign-in does not state": {issuer: func(d *declaration) {
			d.Parameters = append(d.Parameters, credential.Field{Name: "account", Required: true})
		}},
		"an issuer that reads a credential": {issuer: func(d *declaration) {
			d.Requires = []credential.Slot{{Name: "session", Accepts: []string{credential.TypeBearer}}}
		}},
		"an issuer that asks a person": {issuer: func(d *declaration) {
			d.Interaction = []credential.PromptKind{credential.KindDeviceCode}
		}},
		"a type that no slot takes": {issuer: func(d *declaration) { d.Produces = "widgets.other/v1" }},
		"an issuer that does not offer the connection": {host: func(s *suggestFixture) {
			s.client.candidates = candidatesOf(credential.TypeBearer, "another")
		}},
		"a candidate of another type": {host: func(s *suggestFixture) {
			s.client.candidates = candidatesOf(credential.TypeBasic, "team")
		}},
		"an issuer that fails to say what it offers": {host: func(s *suggestFixture) {
			s.client.discoverErr = context.DeadlineExceeded
		}},
		"an issuer that does not run": {host: func(s *suggestFixture) {
			require.NoError(s.t, s.pm.UnloadPlugin(widgetsPlugin))
		}},
		"the value is held by the connection's own plugin alone": {host: func(s *suggestFixture) {
			s.lists[acmePlugin] = append(s.lists[acmePlugin], holderOf("team"))
			delete(s.lists, widgetsPlugin)
		}},
		"no connection holds the value": {host: func(s *suggestFixture) {
			s.lists[widgetsPlugin][0].Keys[0].Value = "other@0123456789abcdef"
		}},
		"the connection states no way to sign in": {host: func(s *suggestFixture) { s.lists[acmePlugin][0].SignIn = nil }},
		"the connection is not listed":            {host: func(s *suggestFixture) { s.lists[acmePlugin][0].ID = "another" }},
		"the slot is bound": {host: func(s *suggestFixture) {
			s.set(acmePlugin, acmeCluster, api, s.createToken(acmePlugin, "a-token"))
		}},
		"a record of the bindings that cannot be read": {host: func(s *suggestFixture) {
			s.set(acmePlugin, acmeCluster, bindingSlotNarrow, s.createLogin(acmePlugin))
			damage := &recordDamage{ids: map[string]struct{}{}}
			damage.mark(bindingRecordID(acmePlugin, acmeCluster))
			s.held = &damagingStore{recordStore: s.held, damage: damage}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			var changes []func(*declaration)
			if c.issuer != nil {
				changes = append(changes, c.issuer)
			}
			s := newSuggestFixture(t, changes...)
			if c.host != nil {
				c.host(s)
			}

			require.Empty(t, s.suggest())
		})
	}
}

// A binding of another connection is no binding of this one.
func TestASlotIsSuggestedForWhileOtherConnectionsAreBound(t *testing.T) {
	s := newSuggestFixture(t)
	s.set(acmePlugin, "another", api, s.createToken(acmePlugin, "a-token"))

	require.Len(t, s.suggest(), 1)
}

func TestManyHoldersGiveFourSuggestionsInAStableOrder(t *testing.T) {
	s := newSuggestFixture(t)
	s.lists[widgetsPlugin] = nil
	var ids []string
	for i := range 40 {
		id := fmt.Sprintf("team-%02d", i)
		ids = append(ids, id)
		s.lists[widgetsPlugin] = append(s.lists[widgetsPlugin], holderOf(id))
	}
	slices.Reverse(s.lists[widgetsPlugin])
	s.client.candidates = candidatesOf(credential.TypeBearer, ids...)
	var want []CredentialSuggestion
	for _, id := range ids[:4] {
		want = append(want, createSuggestion(widgetsPlugin, id))
	}

	require.Equal(t, []CredentialSlotSuggestions{{Slot: api, Ways: want, LeftOut: 36}}, s.suggest())
}

// hangingIssuer never says what it offers.
type hangingIssuer struct{ *scriptedIssuerClient }

func (hangingIssuer) Discover(ctx context.Context, _ string) ([]credential.Candidate, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestAnIssuerThatHangsDropsOnlyItsOwnSuggestion(t *testing.T) {
	s := newSuggestFixture(t)
	s.issuerPlugin(gadgetsPlugin, widgetDeclaration(), hangingIssuer{s.client})
	s.lists[gadgetsPlugin] = []types.Connection{holderOf("team")}

	synctest.Test(t, func(t *testing.T) {
		began := time.Now()
		got, err := s.service.SuggestCredentials(t.Context(), acmePlugin, acmeCluster)

		require.NoError(t, err)
		require.Equal(t, forAPI(createSuggestion(widgetsPlugin, "team")), got)
		require.Equal(t, issuedDiscoverTimeout, time.Since(began), "the hanging ask ends at the host's deadline of an ask")
	})
}

func TestACredentialWhoseAudienceHoldsTheServerOfTheConnectionIsSuggestedFromTheLeasesOfItsPluginAlone(t *testing.T) {
	s := newSuggestFixture(t)
	s.lists[acmePlugin][0].SignIn = nil
	id := s.recipe(signInParameters())
	s.client.issue = func(credential.IssueRequest) (credential.IssueResult, error) {
		lease := credential.Issued(credential.Material{"token": []byte("tok")}, credential.Until(time.Now().Add(time.Hour)))
		lease.Target = pinOrigins(t, acmeServer)
		return lease, nil
	}
	cache := s.pm.IssuedCredentials().Cache()
	take := func(plugin string) {
		lease, err := cache.Lease(t.Context(), who(plugin), id)
		require.NoError(t, err)
		cache.Release(lease)
	}
	require.Empty(t, s.suggest(), "nothing is known of the audience of a recipe that no lease was made of")
	take(widgetsPlugin)
	require.Empty(t, s.suggest(), "the lease of another plugin says nothing to this one")

	take(acmePlugin)

	require.Equal(t, forAPI(CredentialSuggestion{
		Action: CredentialSuggestionBind, Reason: CredentialSuggestionAudience, Credential: id,
		IssuerPlugin: widgetsPlugin, Issuer: widgetIssuer, Candidate: "team", Parameters: signInParameters(),
		HolderPlugin: "", HolderConnection: "",
	}), s.suggest())

	s.lists[acmePlugin][0].Keys[0].Value = "https://elsewhere.example.test:6443"
	require.Empty(t, s.suggest(), "a connection that reaches another server")
}

func TestALockedStoreSuggestsNothingAndAsksNoOne(t *testing.T) {
	f, keychain := newKeychainFixture(t)
	s := suggestOver(t, f)
	// Something is stored, so that the store needs its key to be opened.
	s.createToken(acmePlugin, "a-token")
	require.Len(t, s.suggest(), 1)
	keychain.lock()
	f.held = f.open(t.Context())
	keychain.forgetDialogs()

	require.Empty(t, s.suggest())

	require.Zero(t, keychain.raised(), "a suggestion is read without a prompt")
}

func TestASuggestionsSettingsAreItsOwnCopy(t *testing.T) {
	s := newSuggestFixture(t)
	want := maps.Clone(signInParameters())

	s.suggest()[0].Ways[0].Parameters["role"] = "changed"

	require.Equal(t, want, s.lists[acmePlugin][0].SignIn[0].Parameters)
}

// A plugin whose id sorts first, with many connections that say they hold the value, takes one place before another plugin
// has its first.
func TestAPluginWithManyWaysDoesNotHideTheWayOfAnother(t *testing.T) {
	s := newSuggestFixture(t)
	var ids []string
	for i := range 40 {
		id := fmt.Sprintf("bait-%02d", i)
		ids = append(ids, id)
		s.lists[gadgetsPlugin] = append(s.lists[gadgetsPlugin], holderOf(id))
	}
	s.issuerPlugin(gadgetsPlugin, widgetDeclaration(), &scriptedIssuerClient{candidates: candidatesOf(credential.TypeBearer, ids...)})

	got := s.suggest()
	require.Len(t, got, 1)
	var holders []string
	for _, way := range got[0].Ways {
		holders = append(holders, way.HolderPlugin+"/"+way.HolderConnection)
	}

	require.Equal(t, []string{"gadgets/bait-00", "widgets/team", "gadgets/bait-01", "gadgets/bait-02"}, holders)
	require.Equal(t, 37, got[0].LeftOut)
}

// A plugin says how many connections it has. What is kept of them is what its issuers offer.
func TestOfManyHoldersOnlyThoseThatAnIssuerOffersAreKept(t *testing.T) {
	lists := listedConnections{widgetsPlugin: nil}
	for i := range 100_000 {
		lists[widgetsPlugin] = append(lists[widgetsPlugin], holderOf(fmt.Sprintf("team-%d", i)))
	}
	signIns := []signInEvidence{{value: link.ConnectionKey{Kind: link.KindAWSProfile, Value: sharedProfile}, parameters: nil}}
	issuers := []fittingIssuer{{
		plugin: widgetsPlugin, issuer: widgetIssuer, produces: credential.TypeBearer, fits: 1,
		offered: map[string]bool{"team-7": true, "team-99999": true, "not-listed": true},
	}}

	require.Len(t, holdersAmong(lists, acmePlugin, signIns, issuers), 2)
}

// A sign-in that is stated twice, and two that the same connection holds with the same settings, are one way.
func TestEqualWaysAreCountedOnce(t *testing.T) {
	s := newSuggestFixture(t)
	signIn := s.lists[acmePlugin][0].SignIn[0]
	role := link.SignIn{Kind: link.KindAWSARN, Value: "arn:aws:iam::123456789012:role/deploy", Parameters: signInParameters()}
	s.lists[acmePlugin][0].SignIn = link.SignIns{signIn, signIn, role}
	s.lists[widgetsPlugin][0].Keys = append(s.lists[widgetsPlugin][0].Keys, link.ConnectionKey{Kind: role.Kind, Value: role.Value})

	require.Equal(t, forAPI(createSuggestion(widgetsPlugin, "team")), s.suggest())
}
