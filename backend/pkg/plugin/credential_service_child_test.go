package plugin

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// serviceChain is the credential service over a manager that has a real store on a temp root, a key custody, and a plugin that runs
// as a child process and leases what is stored for it.
type serviceChain struct {
	*bindingChain
	svc    *CredentialService
	events *testRecordingEmitter
}

func newServiceChain(t *testing.T) *serviceChain {
	t.Helper()
	return serviceOver(newBindingChain(t))
}

func serviceOver(c *bindingChain) *serviceChain {
	events := &testRecordingEmitter{}
	return &serviceChain{bindingChain: c, svc: NewCredentialService(c.pm, events, &answeringApprover{answer: nil}), events: events}
}

// told is the payloads of the events of the name, in the order in which they were emitted.
func (s *serviceChain) told(event string) []any {
	s.t.Helper()
	var payloads []any
	for _, seen := range s.events.getEvents() {
		if seen.event == event {
			require.Len(s.t, seen.data, 1)
			payloads = append(payloads, seen.data[0])
		}
	}
	return payloads
}

// tokenRequest is a request for a credential of the plugin's token type.
func tokenRequest(t *testing.T, label, secret string) CreateCredentialRequest {
	t.Helper()
	return CreateCredentialRequest{
		Type: tokenOf(credentialPluginID), Label: label, Material: materialOf(t, map[string]string{"token": secret}),
	}
}

func declaredType(t *testing.T, declared CredentialDeclarations, id string) CredentialTypeDeclaration {
	t.Helper()
	for _, declaredType := range declared.Types {
		if declaredType.ID == id {
			return declaredType
		}
	}
	t.Fatalf("the plugin does not declare %s: %+v", id, declared.Types)
	return CredentialTypeDeclaration{}
}

// A user enters a credential for a plugin, binds it to a connection, and the connection that the plugin runs leases it: and replaces it,
// renames it, rebinds it, clears it and deletes it, with each answer of the service and each event what the user and the windows need.
func TestAUserCarriesACredentialFromEntryToARunningConnectionThroughTheService(t *testing.T) {
	c := newServiceChain(t)
	ctx := t.Context()
	const conn = "conn-1"
	plugin := credentialPluginID

	declared := c.svc.GetCredentialDeclarations(plugin)
	require.Equal(t, DeclarationsKnown, declared.Reason)
	require.Equal(t, plugin, declared.Plugin)
	require.Equal(t, maxStoredLabelBytes, declared.MaxLabelBytes)
	tokenType := declaredType(t, declared, tokenOf(plugin))
	require.Len(t, tokenType.Fields, 1)
	require.Equal(t, "token", tokenType.Fields[0].Name)
	require.True(t, tokenType.Fields[0].Secret)
	require.True(t, tokenType.Fields[0].Required)
	require.Positive(t, tokenType.Fields[0].MaxBytes)
	var accepted []string
	for _, slot := range declared.Slots {
		if slot.Name == api {
			accepted = slot.Accepts
		}
	}
	require.Contains(t, accepted, tokenOf(plugin), "the slot says which types it takes")

	require.Equal(t, CredentialStoreStatus{Usable: true, Reason: "", Recovery: StoreRecoveryNone}, c.svc.GetCredentialStoreStatus(ctx))
	listed, err := c.svc.ListCredentials(ctx, plugin)
	require.NoError(t, err)
	require.NotNil(t, listed)
	require.Empty(t, listed, "a plugin has no credential until a user enters one")

	first, err := c.svc.CreateCredential(ctx, plugin, tokenRequest(t, "work token", "secret-1"))
	require.NoError(t, err)
	require.Equal(t, CredentialInfo{
		ID: first.ID, Plugin: plugin, Type: tokenOf(plugin), Label: "work token", Created: first.Created, Updated: first.Updated,
		Revision: 1, Status: CredentialReady, Kind: CredentialKindStored,
	}, first)
	require.NotZero(t, first.Created)
	listed, err = c.svc.ListCredentials(ctx, plugin)
	require.NoError(t, err)
	require.Equal(t, []CredentialInfo{first}, listed)
	require.Equal(t, []any{CredentialChangedPayload{PluginID: plugin, CredentialID: first.ID, Change: CredentialChangeCreated}},
		c.told(EventCredentialChanged))

	result, err := c.svc.SetCredentialBinding(ctx, plugin, conn, api, string(first.ID), BindingApplyModeNextStart)
	require.NoError(t, err)
	require.Equal(t, CredentialBindingResult{Result: BindingResultNextStart}, result)
	bound := CredentialBindingView{Plugin: plugin, Connection: conn, Slot: api, Credential: first.ID, Exists: true, Status: CredentialReady}
	views, err := c.svc.ListCredentialBindings(ctx, plugin, "")
	require.NoError(t, err)
	require.Equal(t, []CredentialBindingView{bound}, views)
	require.Equal(t, []any{CredentialBindingChangedPayload{PluginID: plugin, ConnectionID: conn, Slot: api, Change: BindingChangeSet}},
		c.told(EventCredentialBindingChanged))

	require.NoError(t, c.start(conn))
	require.Equal(t, "ok:1:"+digestOf("secret-1"), c.check(conn), "the plugin's client leases what the user entered")

	replaced, err := c.svc.ReplaceCredentialMaterial(ctx, plugin, string(first.ID), materialOf(t, map[string]string{"token": "secret-2"}))
	require.NoError(t, err)
	require.Equal(t, uint64(2), replaced.Revision)
	require.Equal(t, first.ID, replaced.ID)
	require.Equal(t, "ok:2:"+digestOf("secret-2"), c.check(conn), "the running client reads the replacement, at revision 2")

	renamed, err := c.svc.RenameCredential(ctx, plugin, string(first.ID), "personal token")
	require.NoError(t, err)
	require.Equal(t, "personal token", renamed.Label)
	require.Equal(t, uint64(2), renamed.Revision, "a rename is not a change of what the credential holds")
	require.Equal(t, "ok:2:"+digestOf("secret-2"), c.check(conn))

	second, err := c.svc.CreateCredential(ctx, plugin, tokenRequest(t, "other token", "secret-3"))
	require.NoError(t, err)
	result, err = c.svc.SetCredentialBinding(ctx, plugin, conn, api, string(second.ID), BindingApplyModeNow)
	require.NoError(t, err)
	require.Equal(t, CredentialBindingResult{Result: BindingResultRestarted}, result, "the running connection was started again on the new binding")
	require.True(t, strings.HasSuffix(c.check(conn), digestOf("secret-3")), "and its client leases the other credential")

	result, err = c.svc.ClearCredentialBinding(ctx, plugin, conn, api, BindingApplyModeNow)
	require.NoError(t, err)
	require.Equal(t, BindingResultRestarted, result.Result)
	require.NotNil(t, result.Restart, "the start that the clear asked for failed for want of a credential, and the result says so")
	require.Equal(t, "UNAUTHORIZED", result.Restart.Code)
	views, err = c.svc.ListCredentialBindings(ctx, plugin, conn)
	require.NoError(t, err)
	require.NotNil(t, views)
	require.Empty(t, views, "the slot is bound to nothing")

	result, err = c.svc.SetCredentialBinding(ctx, plugin, conn, api, string(first.ID), BindingApplyModeNextStart)
	require.NoError(t, err)
	require.Equal(t, BindingResultNextStart, result.Result)
	require.NoError(t, c.svc.DeleteCredential(ctx, plugin, string(first.ID)))
	views, err = c.svc.ListCredentialBindings(ctx, plugin, conn)
	require.NoError(t, err)
	require.Equal(t, []CredentialBindingView{{Plugin: plugin, Connection: conn, Slot: api, Credential: first.ID, Exists: false, Status: ""}}, views,
		"a binding of a credential that is gone is listed, and says so")
	requireCode(t, "CREDENTIAL_UNUSABLE", c.start(conn))

	result, err = c.svc.ClearCredentialBinding(ctx, plugin, conn, api, BindingApplyModeNextStart)
	require.NoError(t, err)
	require.Equal(t, BindingResultNextStart, result.Result)
	views, err = c.svc.ListCredentialBindings(ctx, plugin, "")
	require.NoError(t, err)
	require.Empty(t, views)
	result, err = c.svc.ClearCredentialBinding(ctx, plugin, conn, api, BindingApplyModeNextStart)
	require.NoError(t, err)
	require.Equal(t, CredentialBindingResult{Result: BindingResultUnchanged}, result, "a slot that is bound to nothing is left as it is")

	kinds := func(payloads []any) []CredentialChangeKind {
		var out []CredentialChangeKind
		for _, payload := range payloads {
			changed, ok := payload.(CredentialChangedPayload)
			require.True(t, ok)
			out = append(out, changed.Change)
		}
		return out
	}
	require.Equal(t, []CredentialChangeKind{
		CredentialChangeCreated, CredentialChangeReplaced, CredentialChangeRenamed, CredentialChangeCreated, CredentialChangeDeleted,
	}, kinds(c.told(EventCredentialChanged)))
	require.Empty(t, c.told(EventCredentialStoreStatusChanged), "the store was usable throughout")
}

// A plugin whose slot accepts the AWS credential type is shown its declarations by its own SDK, because the host offers the type: the
// service lists the type with the schema that the host copies of the SDK's, a user enters a credential of it, binds it to the slot, and
// the connection that the plugin runs is served it. The material of the key is in no refusal and in no event.
func TestAUserEntersAndBindsACredentialOfTheAWSTypeThatAPluginsSlotAcceptsThroughTheService(t *testing.T) {
	const secret = "aws-secret-canary-8e52"
	c := newServiceChain(t)
	ctx := t.Context()
	plugin := credentialPluginID

	declared := c.svc.GetCredentialDeclarations(plugin)
	require.Equal(t, DeclarationsKnown, declared.Reason, "the plugin names the type in its slot, and was not refused")
	aws := declaredType(t, declared, credential.TypeAWSCredentials)
	var fields []string
	for _, field := range aws.Fields {
		fields = append(fields, fmt.Sprintf("%s secret=%t required=%t %s", field.Name, field.Secret, field.Required, field.Format))
	}
	require.Equal(t, []string{
		"access_key_id secret=false required=true aws-access-key-id",
		"secret_access_key secret=true required=true aws-secret-access-key",
		"session_token secret=true required=false aws-session-token",
	}, fields)

	_, err := c.svc.CreateCredential(ctx, plugin, CreateCredentialRequest{
		Type: credential.TypeAWSCredentials, Label: "AWS keys", Material: materialOf(t, map[string]string{"access_key_id": secret}),
	})
	refusal := asAppError(t, err)
	require.Equal(t, "CREDENTIAL_FIELD_MISSING", refusal.Code)
	require.Equal(t, "secret_access_key", refusal.Instance)
	require.NotContains(t, refusal.Error(), secret)

	created, err := c.svc.CreateCredential(ctx, plugin, CreateCredentialRequest{
		Type: credential.TypeAWSCredentials, Label: "AWS keys",
		Material: materialOf(t, map[string]string{"access_key_id": "AKIAEXAMPLE", "secret_access_key": secret}),
	})
	require.NoError(t, err)
	require.Equal(t, credential.TypeAWSCredentials, created.Type)
	result, err := c.svc.SetCredentialBinding(ctx, plugin, "conn-1", api, string(created.ID), BindingApplyModeNextStart)
	require.NoError(t, err)
	require.Equal(t, BindingResultNextStart, result.Result, "the slot accepts the type")
	require.NoError(t, c.start("conn-1"))
	require.Equal(t, "ok:1:"+digestOf(""), c.check("conn-1"), "and the plugin is served the lease, which the SDK took as one of the type")
	require.NotContains(t, fmt.Sprint(c.told(EventCredentialChanged), c.told(EventCredentialBindingChanged)), secret)
}

// The refusals of the API reach the user as typed errors with the code of the refusal, and refuse before they change anything.
func TestTheServiceRefusesWhatTheCredentialAPIRefusesWithTypedErrors(t *testing.T) {
	c := newServiceChain(t)
	ctx := t.Context()
	plugin := credentialPluginID
	first, err := c.svc.CreateCredential(ctx, plugin, tokenRequest(t, "work token", "secret-1"))
	require.NoError(t, err)
	before := c.told(EventCredentialChanged)

	wrongType := tokenRequest(t, "label", "secret-1")
	wrongType.Type = "credbind.nothing/v1"
	unknownField := CreateCredentialRequest{Type: tokenOf(plugin), Label: "label", Material: materialOf(t, map[string]string{"token": "a", "extra": "b"})}
	missing := CreateCredentialRequest{Type: tokenOf(plugin), Label: "label", Material: materialOf(t, map[string]string{})}
	longLabel := tokenRequest(t, strings.Repeat("l", maxStoredLabelBytes+1), "secret-1")
	large := tokenRequest(t, "label", strings.Repeat("v", maxMaterialFieldBytes+1))
	for name, row := range map[string]struct {
		request CreateCredentialRequest
		code    string
		field   string
	}{
		"a type that the plugin does not declare": {wrongType, "CREDENTIAL_TYPE_INVALID", ""},
		"a field that the type does not define":   {unknownField, "CREDENTIAL_FIELD_UNKNOWN", ""},
		"a required field with no value":          {missing, "CREDENTIAL_FIELD_MISSING", "token"},
		"a label that is too long":                {longLabel, "CREDENTIAL_LABEL_INVALID", ""},
		"a field that is too large":               {large, "CREDENTIAL_FIELD_TOO_LARGE", "token"},
	} {
		_, refused := c.svc.CreateCredential(ctx, plugin, row.request)
		failure := asAppError(t, refused)
		require.Equal(t, row.code, failure.Code, name)
		require.Equal(t, apperror.TypeValidation, failure.Type, name)
		require.Equal(t, row.field, failure.Instance, name)
	}

	_, err = c.svc.CreateCredential(ctx, "plugin-that-is-not-loaded", tokenRequest(t, "label", "secret-1"))
	require.Equal(t, "CREDENTIAL_PLUGIN_NOT_BOUND", asAppError(t, err).Code)
	_, err = c.svc.RenameCredential(ctx, plugin, "01234567890123456789012345", "label")
	require.Equal(t, "CREDENTIAL_NOT_FOUND", asAppError(t, err).Code)
	_, err = c.svc.ReplaceCredentialMaterial(ctx, plugin, "01234567890123456789012345", materialOf(t, map[string]string{"token": "x"}))
	require.Equal(t, "CREDENTIAL_NOT_FOUND", asAppError(t, err).Code)
	require.Equal(t, "CREDENTIAL_NOT_FOUND", asAppError(t, c.svc.DeleteCredential(ctx, plugin, "01234567890123456789012345")).Code)
	_, err = c.svc.SetCredentialBinding(ctx, plugin, "conn-1", "no-such-slot", string(first.ID), BindingApplyModeNextStart)
	require.Equal(t, "CREDENTIAL_BINDING_SLOT_UNKNOWN", asAppError(t, err).Code)
	_, err = c.svc.SetCredentialBinding(ctx, plugin, "conn-1", api, "01234567890123456789012345", BindingApplyModeNextStart)
	require.Equal(t, "CREDENTIAL_NOT_FOUND", asAppError(t, err).Code)
	_, err = c.svc.SetCredentialBinding(ctx, plugin, "", api, string(first.ID), BindingApplyModeNextStart)
	require.Equal(t, "CREDENTIAL_BINDING_CONNECTION_INVALID", asAppError(t, err).Code)

	require.Equal(t, before, c.told(EventCredentialChanged), "a refusal is told to nobody")
	require.Empty(t, c.told(EventCredentialBindingChanged))
	views, err := c.svc.ListCredentialBindings(ctx, plugin, "")
	require.NoError(t, err)
	require.Empty(t, views)
}

// A plugin that is not loaded, or declares nothing, has no declarations, and the answer says why: it is not an error.
func TestAPluginWithNothingToDeclareHasNoDeclarationsAndTheAnswerSaysWhy(t *testing.T) {
	c := serviceOver(newUnloadedBindingChain(t))
	declared := c.svc.GetCredentialDeclarations(credentialPluginID)
	require.Equal(t, CredentialDeclarations{
		Plugin: credentialPluginID, Reason: DeclarationsNotLoaded, MaxLabelBytes: maxStoredLabelBytes, Types: []CredentialTypeDeclaration{},
		Slots: []CredentialSlotDeclaration{},
	}, declared)
	require.Equal(t, DeclarationsNotLoaded, c.svc.GetCredentialDeclarations("plugin-that-is-not-installed").Reason)

	c.load()
	c.adopt()
	require.Equal(t, DeclarationsKnown, c.svc.GetCredentialDeclarations(credentialPluginID).Reason)
}

// Where the host has no key custody and no store file, which is every host today: lists answer empty, the status says that there is no
// keychain, creating is refused with the code of that, and nothing is written to the disk.
func TestAHostWithNoKeychainAndNoStoreFileAnswersEmptyAndRefusesToCreateAndWritesNothing(t *testing.T) {
	chain := newUnloadedBindingChainWith(t, false, keycustody.Unavailable{})
	chain.load()
	chain.adopt()
	c := serviceOver(chain)
	ctx := t.Context()
	root := c.cf.svc.Root()
	before := filesOf(t, root)

	require.Equal(t, CredentialStoreStatus{Usable: false, Reason: StoredReasonNoCustody, Recovery: StoreRecoveryUser}, c.svc.GetCredentialStoreStatus(ctx))
	listed, err := c.svc.ListCredentials(ctx, credentialPluginID)
	require.NoError(t, err)
	require.NotNil(t, listed)
	require.Empty(t, listed)
	views, err := c.svc.ListCredentialBindings(ctx, credentialPluginID, "")
	require.NoError(t, err)
	require.NotNil(t, views)
	require.Empty(t, views)
	require.Equal(t, DeclarationsKnown, c.svc.GetCredentialDeclarations(credentialPluginID).Reason)

	_, err = c.svc.CreateCredential(ctx, credentialPluginID, tokenRequest(t, "work token", "secret-1"))
	failure := asAppError(t, err)
	require.Equal(t, "CREDENTIAL_NO_KEYCHAIN", failure.Code)
	require.Equal(t, apperror.TypeCredentialStoreUnavailable, failure.Type)
	require.Equal(t, 424, failure.Status)
	_, err = c.svc.SetCredentialBinding(ctx, credentialPluginID, "conn-1", api, "01234567890123456789012345", BindingApplyModeNextStart)
	require.Equal(t, "CREDENTIAL_NOT_FOUND", asAppError(t, err).Code, "a host that holds no credential has none to bind")

	require.Equal(t, before, filesOf(t, root), "no file was made: not the store, not its key, not a list")
	require.Empty(t, c.events.getEvents(), "nothing changed, so nothing is told")
}

// A store that cannot be used says why, whether that clears by itself, and tells the windows when it changes, once.
func TestAStoreThatCannotBeUsedIsToldWithItsReasonAndTheWindowsAreToldOfEachChange(t *testing.T) {
	c := newServiceChain(t)
	ctx := t.Context()
	first, err := c.svc.CreateCredential(ctx, credentialPluginID, tokenRequest(t, "work token", "secret-1"))
	require.NoError(t, err)
	require.Equal(t, CredentialStoreStatus{Usable: true, Reason: "", Recovery: StoreRecoveryNone}, c.svc.GetCredentialStoreStatus(ctx))
	require.Empty(t, c.told(EventCredentialStoreStatusChanged), "the first reading is not a change")

	unlock := c.lock()
	status := c.svc.GetCredentialStoreStatus(ctx)
	require.False(t, status.Usable)
	require.NotEmpty(t, status.Reason)
	require.NotEqual(t, StoreRecoveryNone, status.Recovery)
	require.Equal(t, []any{status}, c.told(EventCredentialStoreStatusChanged))
	require.Equal(t, status, c.svc.GetCredentialStoreStatus(ctx))
	require.Len(t, c.told(EventCredentialStoreStatusChanged), 1, "the same state is told once")

	_, err = c.svc.ListCredentials(ctx, credentialPluginID)
	failure := asAppError(t, err)
	require.Equal(t, apperror.TypeCredentialStoreUnavailable, failure.Type)
	require.Equal(t, 424, failure.Status)
	_, err = c.svc.RenameCredential(ctx, credentialPluginID, string(first.ID), "label")
	require.Equal(t, apperror.TypeCredentialStoreUnavailable, asAppError(t, err).Type)

	unlock()
	require.Equal(t, CredentialStoreStatus{Usable: true, Reason: "", Recovery: StoreRecoveryNone}, c.svc.GetCredentialStoreStatus(ctx))
	require.Len(t, c.told(EventCredentialStoreStatusChanged), 2)
}

// Material that a user enters is in no return value, event, log line, error, span or file that the host makes: not the type, not the
// field names, not the label, and not the value, which is on the disk only encrypted.
func TestWhatAUserEntersAsMaterialLeavesTheHostNowhere(t *testing.T) {
	exporter := installCaptureSpans(t)
	c := newServiceChain(t)
	debug := installRecordingLogger(c.pm)
	ctx := t.Context()
	plugin := credentialPluginID
	const labelSentinel = "label-sentinel-3b8e51f7a2"
	var seen []string
	see := func(name string, values ...any) {
		for _, value := range values {
			encoded, err := json.Marshal(value)
			require.NoError(t, err, name)
			seen = append(seen, fmt.Sprintf("%s: %v|%+v|%#v|%s", name, value, value, value, encoded))
		}
	}

	created, err := c.svc.CreateCredential(ctx, plugin, tokenRequest(t, labelSentinel, serviceSentinel))
	require.NoError(t, err)
	see("created", created)
	replaced, err := c.svc.ReplaceCredentialMaterial(ctx, plugin, string(created.ID), materialOf(t, map[string]string{"token": serviceSentinel + "-2"}))
	require.NoError(t, err)
	see("replaced", replaced)
	listed, err := c.svc.ListCredentials(ctx, plugin)
	require.NoError(t, err)
	see("listed", listed)
	result, err := c.svc.SetCredentialBinding(ctx, plugin, "conn-1", api, string(created.ID), BindingApplyModeNow)
	require.NoError(t, err)
	see("result", result)
	views, err := c.svc.ListCredentialBindings(ctx, plugin, "")
	require.NoError(t, err)
	see("views", views)
	require.NoError(t, c.start("conn-1"))
	see("declarations", c.svc.GetCredentialDeclarations(plugin), c.svc.GetCredentialStoreStatus(ctx))

	for name, request := range map[string]CreateCredentialRequest{
		"a type that is the sentinel": {Type: serviceSentinel, Label: "label", Material: materialOf(t, map[string]string{"token": serviceSentinel})},
		"a field that is the sentinel": {
			Type: tokenOf(plugin), Label: "label", Material: materialOf(t, map[string]string{"token": "x", serviceSentinel: serviceSentinel}),
		},
		"a value that is too large": {
			Type: tokenOf(plugin), Label: "label", Material: materialOf(t, map[string]string{"token": serviceSentinel + strings.Repeat("v", maxMaterialFieldBytes)}),
		},
		"a field that is missing": {
			Type: tokenOf(plugin), Label: serviceSentinel, Material: materialOf(t, map[string]string{"other": serviceSentinel}),
		},
	} {
		_, refused := c.svc.CreateCredential(ctx, plugin, request)
		require.Error(t, refused, name)
		see(name, refused)
		seen = append(seen, refused.Error(), fmt.Sprintf("%+v", asAppError(t, refused).Err))
	}
	_, err = c.svc.ReplaceCredentialMaterial(ctx, plugin, serviceSentinel, materialOf(t, map[string]string{"token": serviceSentinel}))
	require.Error(t, err)
	seen = append(seen, err.Error())

	for _, seenEvent := range c.events.getEvents() {
		see("event "+seenEvent.event, seenEvent.data...)
	}
	for _, record := range append(c.cf.sink.Records(), debug.Records()...) {
		seen = append(seen, fmt.Sprintf("log %s %v", record.Message, record.Fields))
	}
	for _, span := range exporter.GetSpans() {
		seen = append(seen, fmt.Sprintf("span %+v", span))
	}
	for _, rendered := range seen {
		require.NotContains(t, rendered, serviceSentinel)
	}
	require.Contains(t, strings.Join(seen, "\n"), labelSentinel, "the label is metadata, and the lists return it: the scan can see what is there")

	// On the disk the value is only ever encrypted: no file of the state root holds it, and none holds a field name or a type that
	// was entered as text.
	require.NoError(t, filepath.WalkDir(c.cf.svc.Root(), func(path string, entry os.DirEntry, err error) error {
		require.NoError(t, err)
		if entry.IsDir() {
			return nil
		}
		content, err := os.ReadFile(path)
		require.NoError(t, err)
		require.NotContains(t, string(content), serviceSentinel, path)
		require.NotContains(t, string(content), labelSentinel, "the label is sealed at rest: %s", path)
		return nil
	}))
}

// A change that was made is told as made, with what the host knew of the credential before it, when the store cannot be read again
// right after it (the keychain locks between the write and the read-back): nothing is invented, and nobody retries a committed write.
func TestAChangeThatWasMadeIsToldAsMadeWhenTheStoreCannotBeReadAgainRightAfterIt(t *testing.T) {
	c := newServiceChain(t)
	ctx := t.Context()
	plugin := credentialPluginID
	first, err := c.svc.CreateCredential(ctx, plugin, tokenRequest(t, "work token", "secret-1"))
	require.NoError(t, err)

	var unlock func()
	lockedByTheWrite := func(_ credentialstore.Record, next func() error) error {
		written := next()
		if unlock == nil {
			unlock = c.lock()
		}
		return written
	}
	c.hooks().hooks(nil, lockedByTheWrite)
	renamed, err := c.svc.RenameCredential(ctx, plugin, string(first.ID), "personal token")
	require.NoError(t, err, "a rename that was made is not a failure")
	require.NotNil(t, unlock, "the keychain locked after the write")
	require.Equal(t, CredentialInfo{
		ID: first.ID, Plugin: plugin, Type: tokenOf(plugin), Label: "personal token", Created: first.Created, Updated: renamed.Updated,
		Revision: 1, Status: CredentialReady, Kind: CredentialKindStored,
	}, renamed, "the rename keeps the type, the revision and the status that the host knew")
	require.False(t, renamed.Updated.Before(first.Updated))
	unlock()
	listed, err := c.svc.ListCredentials(ctx, plugin)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Equal(t, "personal token", listed[0].Label, "and the rename is in the store")

	unlock = nil
	c.hooks().hooks(nil, lockedByTheWrite)
	replaced, err := c.svc.ReplaceCredentialMaterial(ctx, plugin, string(first.ID), materialOf(t, map[string]string{"token": "secret-2"}))
	require.NoError(t, err, "a replacement that was made is not a failure")
	require.NotNil(t, unlock, "the keychain locked after the write")
	require.Equal(t, CredentialInfo{
		ID: first.ID, Plugin: plugin, Type: tokenOf(plugin), Label: "personal token", Created: first.Created, Updated: replaced.Updated,
		Revision: 2, Status: CredentialReady, Kind: CredentialKindStored,
	}, replaced, "the replacement is at the revision that it made, with the label and the type that the host knew")
	unlock()
	listed, err = c.svc.ListCredentials(ctx, plugin)
	require.NoError(t, err)
	require.Equal(t, uint64(2), listed[0].Revision, "and the replacement is in the store")
}
