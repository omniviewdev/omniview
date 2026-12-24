package plugin

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/credentialstore"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// toldSecretChanges records what OnBoundSecretChange is told.
func toldSecretChanges(manager Manager) *[]string {
	told := []string{}
	OnBoundSecretChange(manager, func(pluginID, connectionID, datasource string) {
		told = append(told, pluginID+"/"+connectionID+"/"+datasource)
	})
	return &told
}

func TestANewSecretOfACredentialIsANewSignInOfTheDatasourcesThatUseIt(t *testing.T) {
	f := newBuiltinFixture(t)
	id, other := f.token("t-one"), f.token("t-other")
	service := NewCredentialService(f.pm, &testRecordingEmitter{}, &answeringApprover{answer: nil}, nil)
	for datasource, used := range map[string]string{"one": string(id), "two": string(id), "three": string(other)} {
		_, err := service.SetCredentialBinding(t.Context(), builtinID, datasource, builtinSlot, used, BindingApplyModeNextStart)
		require.NoError(t, err)
	}
	told := toldSecretChanges(f.pm)

	_, err := service.RenameCredential(t.Context(), string(id), "another name")
	require.NoError(t, err)
	require.Empty(t, *told, "a name is not a sign-in")

	_, err = service.ReplaceCredentialMaterial(t.Context(), string(id), materialOf(t, map[string]string{"token": "t-new"}))
	require.NoError(t, err)
	require.Equal(t, []string{builtinID + "//one", builtinID + "//two"}, *told)

	*told = (*told)[:0]
	require.NoError(t, service.DeleteCredential(t.Context(), string(id)))
	require.Equal(t, []string{builtinID + "//one", builtinID + "//two"}, *told)
}

func TestANewSecretOfACredentialIsANewSignInOfTheConnectionsThatUseIt(t *testing.T) {
	f := newIssuedService(t)
	f.declareChained()
	ctx := t.Context()
	session := f.createToken(issuerTwo, "the-session")
	shared := f.create(bindingPluginA, credential.TypeBearer, tokenMaterial("the-shared"))
	connOne, connTwo, connThree := bindingConnection("one"), bindingConnection("two"), bindingConnection("three")
	made, err := f.service.CreateIssuedCredential(ctx, chainedRequest(map[string]string{"session": string(session)}))
	require.NoError(t, err)
	_, err = f.service.SetCredentialBinding(ctx, bindingPluginA, connOne, api, string(shared), BindingApplyModeNextStart)
	require.NoError(t, err)
	_, err = f.service.SetCredentialBinding(ctx, issuerTwo, connTwo, api, string(session), BindingApplyModeNextStart)
	require.NoError(t, err)
	_, err = f.service.SetCredentialBinding(ctx, bindingPluginA, connThree, api, string(made.ID), BindingApplyModeNextStart)
	require.NoError(t, err)
	told := toldSecretChanges(f.pm)

	_, err = f.service.ReplaceCredentialMaterial(ctx, string(shared), materialOf(t, map[string]string{"token": "the-next"}))
	require.NoError(t, err)
	require.Equal(t, []string{bindingPluginA + "/" + connOne + "/"}, *told)

	*told = (*told)[:0]
	_, err = f.service.ReplaceCredentialMaterial(ctx, string(session), materialOf(t, map[string]string{"token": "the-next"}))
	require.NoError(t, err)
	require.ElementsMatch(t, []string{issuerTwo + "/" + connTwo + "/", bindingPluginA + "/" + connThree + "/"}, *told,
		"also what is bound to a credential that is issued from it")
}

func TestAResetOfTheStoreSaysThatEverythingMayHaveChanged(t *testing.T) {
	f := newBuiltinFixture(t)
	id := f.token("t-one")
	service := NewCredentialService(f.pm, &testRecordingEmitter{}, &answeringApprover{answer: nil}, nil)
	_, err := service.SetCredentialBinding(t.Context(), builtinID, "one", builtinSlot, string(id), BindingApplyModeNextStart)
	require.NoError(t, err)
	told := toldSecretChanges(f.pm)

	_, err = service.ResetCredentialStore(t.Context(), "")
	require.Error(t, err)
	require.Empty(t, *told, "a reset that was not confirmed erases nothing")

	_, err = service.ResetCredentialStore(t.Context(), CredentialStoreEraseEverything)
	require.NoError(t, err)
	require.Equal(t, []string{"//"}, *told)
}

// unlistable is a store whose records cannot be listed once something was written to it.
type unlistable struct {
	recordStore
	armed, fails *atomic.Bool
}

func (u unlistable) Put(ctx context.Context, record credentialstore.Record) error {
	err := u.recordStore.Put(ctx, record)
	u.fails.Store(u.armed.Load())
	return err
}

func (u unlistable) ListWithDamaged(ctx context.Context, owner string, kind credentialstore.Kind) ([]credentialstore.Summary, error) {
	if u.fails.Load() {
		return nil, errors.New("the disk is gone")
	}
	return u.recordStore.ListWithDamaged(ctx, owner, kind)
}

func TestWhatIsBoundThatCannotBeListedSaysThatEverythingMayHaveChanged(t *testing.T) {
	f := newBuiltinFixture(t)
	armed := new(atomic.Bool)
	f.held = unlistable{recordStore: f.held, armed: armed, fails: new(atomic.Bool)}
	id := f.token("t-one")
	service := NewCredentialService(f.pm, &testRecordingEmitter{}, &answeringApprover{answer: nil}, nil)
	told := toldSecretChanges(f.pm)
	armed.Store(true)

	_, err := service.ReplaceCredentialMaterial(t.Context(), string(id), materialOf(t, map[string]string{"token": "t-new"}))

	require.NoError(t, err)
	require.Equal(t, []string{"//"}, *told)
}

func TestASignInOfAConnectionIsANewSignInOfWhatIsIssuedForIt(t *testing.T) {
	f := newIssuedService(t)
	f.declareChained()
	ctx := t.Context()
	session := f.createToken(issuerTwo, "the-session")
	made, err := f.service.CreateIssuedCredential(ctx, chainedRequest(map[string]string{"session": string(session)}))
	require.NoError(t, err)
	connThree := bindingConnection("three")
	_, err = f.service.SetCredentialBinding(ctx, bindingPluginA, connThree, api, string(made.ID), BindingApplyModeNextStart)
	require.NoError(t, err)
	told := toldSecretChanges(f.pm)
	signedIn := SignInEnded{ID: "s", PluginID: issuerTwo, ConnectionID: "ttl60s", Outcome: SignInSignedIn, Code: "", Detail: ""}

	signInWindows{service: f.service}.ended(signedIn, ErrSignInNotApproved)
	require.Empty(t, *told, "a sign-in that failed changes nothing")

	signInWindows{service: f.service}.ended(signedIn, nil)
	require.Equal(t, []string{issuerTwo + "/ttl60s/", bindingPluginA + "/" + connThree + "/"}, *told)
}
