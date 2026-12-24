package plugin

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/credential/protocol"
	"github.com/omniviewdev/plugin-sdk/pkg/sdk"
)

// The presentation of a plugin that declares it, over the real wire: a process (credential_bind_child_test.go) that declares it through
// the SDK, which the host's client reads, and what the credential service then tells (credential.presentation.v1).

// presentedCredentialOpts are the declarations of the plugin of credentialModePresentation: a login that extends a canonical type, a token,
// a slot that takes both, and an issuer with parameters and an input, each with its words.
func presentedCredentialOpts(id string) credential.PluginOpts {
	login, token := id+".login/v1", id+".token/v1"
	validate := func(context.Context, credential.Material) error { return nil }
	return credential.PluginOpts{
		Types: []credential.Type{
			{
				ID: login, Extends: credential.TypeBasic, Validate: validate,
				Title: "Acme login", Description: "An account of the Acme service.", Category: credential.CategoryLogin, Icon: "lock",
				Groups: []credential.FieldGroup{{Name: "account", Title: "Account"}, {Name: "advanced", Title: "Advanced", Collapsed: true}},
				Fields: []credential.Field{
					{Name: "username", Required: true, Label: "Account name", Help: "The name that you sign in with.", Placeholder: "alice@example.com", Group: "account", Order: 1},
					{Name: "password", Secret: true, Required: true, Group: "account", Order: 2},
					{
						Name: "region", Format: credential.FormatAWSRegion, Label: "Region", Help: "Where the account lives.", Placeholder: "us-east-1",
						Group: "advanced", Default: "us-east-1", Choices: []credential.Choice{{Value: "us-east-1", Label: "US East"}, {Value: "eu-west-1", Label: "EU West"}},
					},
					{Name: "notes", Multiline: true, Label: "Notes", Group: "advanced"},
				},
			},
			{
				ID: token, Validate: validate,
				Title: "Acme token", Description: "A token of the Acme service.", Category: credential.CategoryToken, Icon: "key-round",
				Fields: []credential.Field{{Name: "token", Secret: true, Required: true, Label: "Token", Help: "From the Acme console.", Placeholder: "acme_..."}},
			},
		},
		Issuers: []credential.Issuer{{
			ID: "robot", Produces: token, Revocation: credential.TTLBound,
			Title: "Acme robot", Description: "Makes a token for a robot account.", Category: credential.CategoryToken, Icon: "key-round",
			Requires: []credential.Slot{{Name: "account", Accepts: []string{login}, Title: "Account", Description: "The account that the robot acts for."}},
			Parameters: []credential.Field{
				{
					Name: "role", Required: true, Format: credential.FormatText, Label: "Role", Help: "What the robot may do.", Placeholder: "reader",
					Default: "reader", Order: 2, Choices: []credential.Choice{{Value: "reader", Label: "Reader"}, {Value: "writer", Label: "Writer"}},
				},
				{Name: "lifetime", Format: credential.FormatDuration, Label: "Lifetime", Order: 1},
			},
			Discover: credential.OneCandidate("candidate", credential.Metadata{Type: token, IdentityLabel: "robot"}),
			Issue: func(context.Context, credential.IssueRequest) (credential.IssueResult, error) {
				return nil, errors.New("this plugin issues nothing")
			},
		}},
		Slots: []credential.Slot{{Name: "api", Accepts: []string{token, login}, Title: "API access", Description: "What the connection signs in with."}},
	}
}

// servePresentedCredential serves the plugin of credentialModePresentation through the SDK.
func servePresentedCredential(t *testing.T, id string) {
	t.Helper()
	p := sdk.NewPlugin(sdk.PluginOpts{ID: id})
	require.NoError(t, credential.RegisterPlugin(p, presentedCredentialOpts(id)))
	p.Serve()
}

// presentedField is a field of the plugin's login as the service tells it: the SDK's own words for what the plugin leaves out of a field
// that it repeats (a canonical type's), and the plugin's for the rest.
func presentedField(overrides CredentialFieldDeclaration) CredentialFieldDeclaration {
	if overrides.Choices == nil {
		overrides.Choices = []CredentialChoice{}
	}
	overrides.MaxBytes = maxMaterialFieldBytes
	return overrides
}

func presentedExpectations(t *testing.T) (CredentialTypeDeclaration, CredentialTypeDeclaration) {
	t.Helper()
	username, password := canonicalField(t, credential.TypeBasic, "username"), canonicalField(t, credential.TypeBasic, "password")
	login := CredentialTypeDeclaration{
		ID: credentialPluginID + ".login/v1", Origin: CredentialTypeOriginPlugin, Owner: credentialPluginID,
		Title: "Acme login", Description: "An account of the Acme service.", Category: "login", Icon: "lock",
		Groups: []CredentialFieldGroup{{Name: "account", Title: "Account"}, {Name: "advanced", Title: "Advanced", Collapsed: true}},
		Fields: []CredentialFieldDeclaration{
			presentedField(CredentialFieldDeclaration{
				Name: "username", Required: true, Format: username.Format, Label: "Account name", Help: "The name that you sign in with.",
				Placeholder: "alice@example.com", Group: "account", Order: 1,
			}),
			presentedField(CredentialFieldDeclaration{
				Name: "password", Secret: true, Required: true, Format: password.Format, Label: password.Label, Group: "account", Order: 2,
			}),
			presentedField(CredentialFieldDeclaration{
				Name: "region", Format: "aws-region", Label: "Region", Help: "Where the account lives.", Placeholder: "us-east-1", Group: "advanced",
				Default: "us-east-1", Choices: []CredentialChoice{{Value: "us-east-1", Label: "US East"}, {Value: "eu-west-1", Label: "EU West"}},
			}),
			presentedField(CredentialFieldDeclaration{Name: "notes", Multiline: true, Label: "Notes", Group: "advanced"}),
		},
	}
	token := CredentialTypeDeclaration{
		ID: credentialPluginID + ".token/v1", Origin: CredentialTypeOriginPlugin, Owner: credentialPluginID,
		Title: "Acme token", Description: "A token of the Acme service.", Category: "token", Icon: "key-round",
		Groups: []CredentialFieldGroup{},
		Fields: []CredentialFieldDeclaration{
			presentedField(CredentialFieldDeclaration{
				Name: "token", Secret: true, Required: true, Label: "Token", Help: "From the Acme console.", Placeholder: "acme_...",
			}),
		},
	}
	return login, token
}

// A plugin that declares presentation reaches the credential service with all of it, as the plugin wrote it: every title, description,
// category and glyph, each field's label, help, example, group, default, choices and order, the groups and their order, the slot's and
// the input's words, and the issuer's with the presentation of each parameter. A type that it makes of a canonical one has the words that
// it leaves out from its base, and every type of the plugin says whose words they are.
func TestAPluginThatDeclaresPresentationReachesTheCredentialServiceWithAllOfItIntact(t *testing.T) {
	pm, _, _ := newCredentialBindManager(t)
	installCredentialPlugin(t, pm, credentialModePresentation)
	loadCredentialPlugin(t, pm)
	service := NewCredentialService(pm, &testRecordingEmitter{}, nil, nil)
	login, token := presentedExpectations(t)

	declared := service.GetCredentialDeclarations(credentialPluginID)
	issuers := service.ListCredentialIssuers()

	require.Equal(t, DeclarationsKnown, declared.Reason)
	require.Equal(t, []CredentialTypeDeclaration{login, token}, declared.Types)
	require.Equal(t, []CredentialSlotDeclaration{{
		Name: "api", Accepts: []string{token.ID, login.ID}, Title: "API access", Description: "What the connection signs in with.",
	}}, declared.Slots)
	require.Equal(t, []CredentialIssuer{{
		Plugin: credentialPluginID, Issuer: "robot", Produces: token.ID, Serving: true, Reason: IssuerReasonNone,
		Title: "Acme robot", Description: "Makes a token for a robot account.", Category: "token", Icon: "key-round",
		Parameters: []CredentialIssuerParameter{
			{
				Name: "role", Required: true, Format: "text", Label: "Role", Help: "What the robot may do.", Placeholder: "reader", Default: "reader", Order: 2,
				Choices: []CredentialChoice{{Value: "reader", Label: "Reader"}, {Value: "writer", Label: "Writer"}},
			},
			{Name: "lifetime", Format: "duration", Label: "Lifetime", Order: 1, Choices: []CredentialChoice{}},
		},
		Inputs: []CredentialIssuerInput{{Name: "account", Accepts: []string{login.ID}, Title: "Account", Description: "The account that the robot acts for."}},
	}}, issuers)
}

// credentialPredating is the backend of a plugin's real process whose client does not offer credential.presentation.v1 to it. A plugin that
// never hears the feature offered neither names it nor sends any, which is what a plugin built before SDK v0.35.0 does with an offer that
// names it: the host agrees none, and is told what that plugin declares without any. (The SDK's own tests run a real v0.34.0 peer against
// the current one, in both directions.)
type credentialPredating struct{ plugintypes.PluginBackend }

func (b *credentialPredating) DetectCapabilities() ([]string, error) {
	detector, ok := b.PluginBackend.(plugintypes.CapabilityDetector)
	if !ok {
		return nil, errors.New("the process's backend does not detect capabilities")
	}
	return detector.DetectCapabilities()
}

func (b *credentialPredating) Dispense(name string) (any, error) {
	raw, err := b.PluginBackend.Dispense(name)
	client, isClient := raw.(credentialClient)
	if name != credential.PluginID || err != nil || !isClient {
		return raw, err
	}
	return &credentialPredatingClient{credentialClient: client}, nil
}

type credentialPredatingClient struct{ credentialClient }

func (c *credentialPredatingClient) Negotiate(ctx context.Context, offer []protocol.Feature) ([]protocol.Feature, error) {
	return c.credentialClient.Negotiate(ctx, slices.DeleteFunc(slices.Clone(offer), func(feature protocol.Feature) bool {
		return feature == protocol.FeaturePresentation
	}))
}

// predateCredentialPresentation makes every process that the manager makes a credentialPredating one.
func predateCredentialPresentation(pm *pluginManager) {
	pm.backendFactory = func(meta config.PluginMeta, location string) (plugintypes.PluginBackend, error) {
		// createBackend asks the factory first, so the process is made with the factory out of the way, and the factory is put back.
		factory := pm.backendFactory
		pm.backendFactory = nil
		defer func() { pm.backendFactory = factory }()
		backend, err := pm.createBackend(meta.ID, meta, location)
		if err != nil {
			return nil, err
		}
		return &credentialPredating{PluginBackend: backend}, nil
	}
}

// A plugin that predates presentation still loads and is bound, and the service tells its types, slots and issuers as it told them before
// presentation existed: with no word of the plugin's, the SDK's words for the canonical types that it takes and the fields that its types
// inherit from them, and each of its own types as one that it declares.
func TestAPluginThatPredatesPresentationStillLoadsAndIsToldWithNoWordsOfItsOwn(t *testing.T) {
	pm, _, _ := newCredentialBindManager(t)
	installCredentialPlugin(t, pm, credentialModePresentation)
	predateCredentialPresentation(pm)
	loadCredentialPlugin(t, pm)
	service := NewCredentialService(pm, &testRecordingEmitter{}, nil, nil)
	login, token := presentedExpectations(t)

	client := requireBoundCredential(t, pm, credentialPluginID).client
	agreed, err := client.Negotiate(t.Context(), credentialOffer())
	require.NoError(t, err, "the plugin is bound, and a second offer is told what the first agreed")
	require.NotContains(t, agreed, protocol.FeaturePresentation, "it never named it")
	require.Contains(t, agreed, protocol.FeatureParameters, "and the rest is agreed as before")
	declared := service.GetCredentialDeclarations(credentialPluginID)
	issuers := service.ListCredentialIssuers()

	require.Equal(t, DeclarationsKnown, declared.Reason)
	require.Len(t, declared.Types, 2)
	unworded := func(declared CredentialTypeDeclaration) CredentialTypeDeclaration {
		declared.Title, declared.Description, declared.Category, declared.Icon, declared.Groups = "", "", "", "", []CredentialFieldGroup{}
		declared.Fields = slices.Clone(declared.Fields)
		return declared
	}
	username, password := canonicalField(t, credential.TypeBasic, "username"), canonicalField(t, credential.TypeBasic, "password")
	wantLogin := unworded(login)
	wantLogin.Fields = []CredentialFieldDeclaration{
		presentedField(CredentialFieldDeclaration{
			Name: "username", Required: true, Format: username.Format, Label: username.Label, Placeholder: username.Placeholder,
		}),
		presentedField(CredentialFieldDeclaration{Name: "password", Secret: true, Required: true, Format: password.Format, Label: password.Label}),
		presentedField(CredentialFieldDeclaration{Name: "region", Format: "aws-region"}),
		presentedField(CredentialFieldDeclaration{Name: "notes", Multiline: true}),
	}
	wantToken := unworded(token)
	wantToken.Fields = []CredentialFieldDeclaration{presentedField(CredentialFieldDeclaration{Name: "token", Secret: true, Required: true})}
	require.Equal(t, []CredentialTypeDeclaration{wantLogin, wantToken}, declared.Types)
	require.Equal(t, []CredentialSlotDeclaration{{Name: "api", Accepts: []string{token.ID, login.ID}}}, declared.Slots)
	require.Equal(t, []CredentialIssuer{{
		Plugin: credentialPluginID, Issuer: "robot", Produces: token.ID, Serving: true, Reason: IssuerReasonNone,
		Parameters: []CredentialIssuerParameter{
			{Name: "role", Required: true, Format: "text", Choices: []CredentialChoice{}},
			{Name: "lifetime", Format: "duration", Choices: []CredentialChoice{}},
		},
		Inputs: []CredentialIssuerInput{{Name: "account", Accepts: []string{login.ID}}},
	}}, issuers)
}
