package plugin

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// The stored credentials as the lease source of a real plugin process, with the SDK's own adapter on both sides: the process of
// credentialModeSources (credential_registry_child_test.go), which declares the types that a user enters a credential of, whose
// declarations are what the stored credentials check a credential against. What the plugin is served for a credential that
// the user entered, what it is told when that changes, and what the host takes from its report that the target rejected it.

// madeLease is the bytes of a lease that the source made: the handle and the value of each field, as the lease held them, which
// are the bytes that the source wipes when the lease is given back.
type madeLease struct {
	handle []byte
	fields [][]byte
}

// recordingStored is the stored credentials with a note of each lease that they made.
type recordingStored struct {
	*StoredCredentials
	mu   sync.Mutex
	made []madeLease
}

func (r *recordingStored) Lease(ctx context.Context, who credentialhost.Requester, id credentialhost.CredentialID) (credential.Lease, error) {
	lease, err := r.StoredCredentials.Lease(ctx, who, id)
	if err != nil {
		return lease, err
	}
	note := madeLease{handle: lease.Handle}
	for _, value := range lease.Material {
		note.fields = append(note.fields, value)
	}
	r.mu.Lock()
	r.made = append(r.made, note)
	r.mu.Unlock()
	return lease, nil
}

// storedChild is a plugin process that is bound to a registry generation whose lease source is the stored credentials of a
// real store, and that has pinned its declarations.
type storedChild struct {
	*registryHarness
	f      *storedFixture
	source *recordingStored
}

func startStoredChild(t *testing.T) *storedChild {
	t.Helper()
	f := newStoredFixture(t)
	source := &recordingStored{StoredCredentials: f.stored}
	h := startRegistryHarness(t, source)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	inventory, err := h.client.Declarations(ctx, credentialPluginID)
	require.NoError(t, err)
	f.mu.Lock()
	f.bound[credentialPluginID] = inventory
	f.mu.Unlock()
	return &storedChild{registryHarness: h, f: f, source: source}
}

// enter is a credential that the user enters for the plugin.
func (c *storedChild) enter(typeID, label string, m credential.Material) credentialhost.CredentialID {
	c.t.Helper()
	return c.f.create(credentialPluginID, typeID, label, m)
}

// replace is the user's replacement of the material of a credential, and what the credential's revision is then.
func (c *storedChild) replace(id credentialhost.CredentialID, m credential.Material) uint64 {
	c.t.Helper()
	revision, err := c.f.stored.Replace(c.t.Context(), id, m)
	require.NoError(c.t, err)
	return revision
}

func (c *storedChild) bindTo(id credentialhost.CredentialID) {
	c.t.Helper()
	c.attach("conn-1", map[string]credentialhost.CredentialID{"api": id})
}

func TestAPluginReadsACredentialTheUserEnteredAndFollowsItsReplacementsOverTheSDKsAdapter(t *testing.T) {
	c := startStoredChild(t)
	id := c.enter(c.token, "the token", tokenMaterial("secret-1"))
	c.bindTo(id)

	require.Equal(t, []string{
		"start conn-1=ok", "get conn-1=ok:1:" + digestOf("secret-1"), "watch conn-1=ok:1:ACTIVE",
	}, c.must("start conn-1", "get conn-1", "watch conn-1"), "the plugin is served what the user entered, at revision 1")

	require.EqualValues(t, 2, c.replace(id, tokenMaterial("secret-2")))
	require.Equal(t, []string{"recv conn-1=ok:2:ACTIVE", "get conn-1=ok:2:" + digestOf("secret-2")},
		c.must("recv conn-1", "get conn-1"), "the plugin is told of the replacement, and is then served the new material")
	require.EqualValues(t, 3, c.replace(id, tokenMaterial("secret-3")))
	require.Equal(t, []string{"recv conn-1=ok:3:ACTIVE"}, c.must("recv conn-1"), "and of each replacement after it, once")

	// What the host made for the plugin was wiped when the SDK gave it back: nothing of the three leases is left in memory.
	c.source.mu.Lock()
	defer c.source.mu.Unlock()
	require.Len(t, c.source.made, 2, "the source made a lease for each Get, and for nothing else")
	for n, made := range c.source.made {
		require.True(t, allZero(made.handle), "the handle of lease %d was wiped", n)
		require.NotEmpty(t, made.fields)
		for _, field := range made.fields {
			require.True(t, allZero(field), "the material of lease %d was wiped", n)
		}
	}
}

func TestAPluginIsToldThatACredentialItReadIsGoneAndIsServedNothingOverTheSDKsAdapter(t *testing.T) {
	c := startStoredChild(t)
	id := c.enter(c.token, "the token", tokenMaterial("secret-1"))
	c.bindTo(id)
	require.Equal(t, []string{"start conn-1=ok", "watch conn-1=ok:1:ACTIVE"}, c.must("start conn-1", "watch conn-1"))

	require.NoError(t, c.f.stored.Delete(t.Context(), id))

	require.Equal(t, []string{"recv conn-1=ok:2:UNBOUND"}, c.must("recv conn-1"), "the plugin is told that it is gone, at the next revision")
	require.Equal(t, "get conn-1=err:credential-required", c.must("get conn-1")[0],
		"and what it asks for is a credential that was never configured")
	c.f.stored.mu.Lock()
	defer c.f.stored.mu.Unlock()
	require.Empty(t, c.f.stored.watching, "and nothing is left subscribed")
}

func TestARejectionByThePluginMarksTheCredentialAndOnlyAReplacementServesItAgainOverTheSDKsAdapter(t *testing.T) {
	c := startStoredChild(t)
	id := c.enter(c.token, "the token", tokenMaterial("secret-1"))
	c.bindTo(id)
	require.Equal(t, []string{"start conn-1=ok", "get conn-1=ok:1:" + digestOf("secret-1"), "watch conn-1=ok:1:ACTIVE"},
		c.must("start conn-1", "get conn-1", "watch conn-1"))

	// The target rejected the lease at revision 1, which is the current one: the credential needs attention, at revision 2.
	require.Equal(t, []string{"invalidate conn-1=ok"}, c.must("invalidate conn-1"))
	require.Equal(t, []string{"recv conn-1=ok:2:NEEDS_INTERACTION"}, c.must("recv conn-1"))
	require.True(t, c.f.stored.Rejected(credentialPluginID, id), "the plugin's grant needs attention")
	info := c.f.info(credentialPluginID, id)
	require.Equal(t, CredentialReady, info.Status, "and the credential is the host's: no plugin's rejection writes it")
	require.EqualValues(t, 1, info.Revision)
	require.Equal(t, "get conn-1=err:reauthentication-required", c.must("get conn-1")[0],
		"the host does not serve it again, and the plugin is told that a sign-in is needed")
	require.Equal(t, "get conn-1=err:reauthentication-required", c.must("get conn-1")[0], "however often it asks")

	// The same report again, which the host drops, and its revision does not move.
	require.Equal(t, []string{"invalidate conn-1=ok"}, c.must("invalidate conn-1"))
	require.EqualValues(t, 1, c.f.info(credentialPluginID, id).Revision, "a rejection cannot loop")

	// The user replaces the material: the credential is served again, at a revision above the one that the grant was rejected at.
	require.EqualValues(t, 2, c.replace(id, tokenMaterial("secret-2")))
	require.Equal(t, []string{"recv conn-1=ok:3:ACTIVE", "get conn-1=ok:3:" + digestOf("secret-2")}, c.must("recv conn-1", "get conn-1"))
	require.Equal(t, CredentialReady, c.f.info(credentialPluginID, id).Status)
}

func TestARejectionOfALeaseThatAReplacementOvertookIsDroppedAndTheNewMaterialIsStillServedOverTheSDKsAdapter(t *testing.T) {
	c := startStoredChild(t)
	id := c.enter(c.token, "the token", tokenMaterial("secret-1"))
	c.bindTo(id)
	require.Equal(t, []string{"start conn-1=ok", "get conn-1=ok:1:" + digestOf("secret-1")}, c.must("start conn-1", "get conn-1"))

	// The plugin holds revision 1 and the user has replaced it: the plugin's report that the target rejected revision 1 is late.
	require.EqualValues(t, 2, c.replace(id, tokenMaterial("secret-2")))
	require.Equal(t, []string{"invalidate conn-1=ok"}, c.must("invalidate conn-1"))

	info := c.f.info(credentialPluginID, id)
	require.Equal(t, CredentialReady, info.Status, "the new material is not marked")
	require.EqualValues(t, 2, info.Revision)
	require.Equal(t, []string{"get conn-1=ok:2:" + digestOf("secret-2")}, c.must("get conn-1"))
}

func TestACredentialOfACanonicalTypeIsServedAsTheSDKChecksItOverTheSDKsAdapter(t *testing.T) {
	c := startStoredChild(t)
	bearer := c.enter(credential.TypeBearer, "a bearer token", tokenMaterial("secret-bearer"))
	basic := c.enter(credential.TypeBasic, "a user", material(map[string]string{"username": "ada", "password": "secret-password"}))
	c.attach("conn-1", map[string]credentialhost.CredentialID{"api": bearer})
	c.attach("conn-2", map[string]credentialhost.CredentialID{"api": basic})

	require.Equal(t, []string{
		"start conn-1=ok", "get conn-1=ok:1:" + digestOf("secret-bearer"),
		"start conn-2=ok", "get conn-2=ok:1:" + digestOf(""),
	}, c.must("start conn-1", "get conn-1", "start conn-2", "get conn-2"),
		"the SDK took both leases, which it checks against its own schema of each type (the second has no token field to digest)")
}

// A credential of the AWS type, which the SDK admits only of a host that negotiated it, is entered for a slot that accepts it, checked
// against the schema that the host copies of the type, and served as the SDK checks it. Nothing of the key is in what a refusal says.
func TestACredentialOfTheAWSTypeIsEnteredForASlotThatAcceptsItAndServedAsTheSDKChecksItOverTheSDKsAdapter(t *testing.T) {
	const secret = "aws-secret-canary-4c1d"
	c := startStoredChild(t)
	temporary := c.enter(credential.TypeAWSCredentials, "temporary keys",
		credential.AWSCredentials([]byte("AKIAEXAMPLE"), []byte(secret), []byte("session-token-example")))
	permanent := c.enter(credential.TypeAWSCredentials, "permanent keys", credential.AWSCredentials([]byte("AKIAEXAMPLE"), []byte(secret), nil))
	c.attach("conn-1", map[string]credentialhost.CredentialID{"api": temporary})
	c.attach("conn-2", map[string]credentialhost.CredentialID{"api": permanent})

	require.Equal(t, []string{
		"start conn-1=ok", "get conn-1=ok:1:" + digestOf(""),
		"start conn-2=ok", "get conn-2=ok:1:" + digestOf(""),
	}, c.must("start conn-1", "get conn-1", "start conn-2", "get conn-2"),
		"the SDK took both leases, which it checks against its own schema of the type (which has no token field to digest)")
	c.source.mu.Lock()
	require.Len(t, c.source.made, 2)
	require.Len(t, c.source.made[0].fields, 3, "the three fields of the type")
	require.Len(t, c.source.made[1].fields, 2, "and the one that is optional is not there when it was not entered")
	c.source.mu.Unlock()

	_, err := c.f.stored.Create(t.Context(), NewCredential{
		Type: credential.TypeAWSCredentials, Label: "no secret", Material: credential.Material{"access_key_id": []byte(secret)},
	})
	var invalid *CredentialInvalidError
	require.ErrorAs(t, err, &invalid)
	require.Equal(t, StoredReasonFieldMissing, invalid.Reason, "the schema is the SDK's: both keys are needed")
	require.Equal(t, "secret_access_key", invalid.Field)
	require.NotContains(t, err.Error(), secret)
	require.NotContains(t, frontendError(err).Error(), secret, "and what the frontend is told says nothing of the key")
}

func TestWhatAUserMayEnterIsWhatThePluginDeclaredOrAcceptsAndCheckedAgainstItsRealDeclarations(t *testing.T) {
	c := startStoredChild(t)
	ctx := t.Context()
	create := func(typeID string, m credential.Material) error {
		_, err := c.f.stored.Create(ctx, NewCredential{Type: typeID, Label: "l", Material: m})
		return err
	}
	login, jwt := credentialPluginID+".login/v1", credentialPluginID+".jwt/v1"

	require.NoError(t, create(login, material(map[string]string{"user": "u", "secret": "s"})), "a declared type, with its optional field left out")
	require.NoError(t, create(login, material(map[string]string{"user": "u", "secret": "s", "note": "n"})))
	require.NoError(t, create(jwt, material(map[string]string{"token": "t", "audience": "a"})),
		"a type that extends a canonical one has the fields of the canonical one and its own")
	require.NoError(t, create(jwt, tokenMaterial("t")))
	require.NoError(t, create(credential.TypeBasic, material(map[string]string{"username": "u", "password": "p"})),
		"a canonical type that a slot of the plugin accepts")

	for name, row := range map[string]struct {
		typeID   string
		material credential.Material
		reason   StoredReason
		field    string
	}{
		"a required field is missing":          {login, material(map[string]string{"user": "u"}), StoredReasonFieldMissing, "secret"},
		"a field of the base is missing":       {jwt, material(map[string]string{"audience": "a"}), StoredReasonFieldMissing, "token"},
		"a field that the type does not have":  {login, material(map[string]string{"user": "u", "secret": "s", "other": "x"}), StoredReasonFieldUnknown, ""},
		"a type that the plugin does not have": {credentialPluginID + ".none/v1", tokenMaterial("t"), StoredReasonType, ""},
		"a type of another plugin":             {"other.token/v1", tokenMaterial("t"), StoredReasonType, ""},
		"a canonical type no slot accepts":     {credential.TypeOpaque, material(map[string]string{"value": "v"}), StoredReasonType, ""},
	} {
		t.Run(name, func(t *testing.T) {
			var invalid *CredentialInvalidError
			require.ErrorAs(t, create(row.typeID, row.material), &invalid)
			require.Equal(t, row.reason, invalid.Reason)
			require.Equal(t, row.field, invalid.Field)
		})
	}
	infos, err := c.f.stored.List(ctx)
	require.NoError(t, err)
	require.Len(t, infos, 5, "and what was refused was not kept")
}
