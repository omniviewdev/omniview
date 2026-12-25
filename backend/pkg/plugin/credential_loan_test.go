package plugin

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

var _ hubsignals.SignIns = (*DatasourceSignIns)(nil)

const lentOrigin = "https://metrics.example:443"

func address(t *testing.T, text string) *url.URL {
	t.Helper()
	u, err := url.Parse(text)
	require.NoError(t, err)
	return u
}

// leased reads the token of a datasource as the provider does for a request to the address.
func (f *builtinFixture) leased(datasource, slot, to string) (string, error) {
	f.t.Helper()
	lease, release, err := f.port().Lease(f.t.Context(), datasource, slot, address(f.t, to))
	if err != nil {
		require.Nil(f.t, release)
		require.Nil(f.t, lease.Material)
		return "", err
	}
	defer release()
	return string(lease.Material["token"]), nil
}

// A datasource that is not saved has nothing bound. Its lease is the one that the host lends it, for the slot and the origin of one test.
func TestALentSignInIsForOneDatasourceSlotAndOriginUntilItEnds(t *testing.T) {
	for name, typed := range map[string]bool{"saved": false, "typed": true} {
		t.Run(name, func(t *testing.T) {
			f := newBuiltinFixture(t)
			signIns := NewDatasourceSignIns(f.pm)
			require.True(t, signIns.Lends(builtinID))
			assert.False(t, signIns.Lends("another"))
			id, typeID, material := string(f.token("t-one")), "", credential.Material(nil)
			if typed {
				id, typeID, material = "", credential.TypeBearer, credential.Bearer([]byte("t-one"))
				require.NoError(t, signIns.Typed(builtinID, builtinSlot, typeID, material))
			}
			_, err := f.leased("fresh", builtinSlot, "https://metrics.example/api")
			require.Error(t, err, "nothing is bound and nothing lent")

			end, err := signIns.Lend(builtinID, "fresh", builtinSlot, lentOrigin, id, typeID, material)
			require.NoError(t, err)
			for range 2 {
				got, leaseErr := f.leased("fresh", builtinSlot, "https://metrics.example/api/v1/query")
				require.NoError(t, leaseErr)
				require.Equal(t, "t-one", got)
			}
			for what, to := range map[string]string{
				"another host": "https://elsewhere.example/api", "another port": "https://metrics.example:8443/api",
				"another scheme": "http://metrics.example/api", "another port of the scheme": "https://metrics.example:80/api",
			} {
				_, err = f.leased("fresh", builtinSlot, to)
				require.Error(t, err, what)
			}
			_, err = f.leased("fresh", "other", "https://metrics.example/api")
			require.Error(t, err, "another slot")
			_, err = f.leased("another", builtinSlot, "https://metrics.example/api")
			require.Error(t, err, "another datasource")

			end()
			end()
			_, err = f.leased("fresh", builtinSlot, "https://metrics.example/api")
			require.Error(t, err, "dead after the call")
			bindings, err := f.pm.CredentialBindings(t.Context(), builtinID, "")
			require.NoError(t, err)
			require.Empty(t, bindings, "a loan writes nothing")
		})
	}
}

func TestALoanEndsWithTheActivation(t *testing.T) {
	f := newBuiltinFixture(t)
	signIns := NewDatasourceSignIns(f.pm)
	end, err := signIns.Lend(builtinID, "fresh", builtinSlot, lentOrigin, string(f.token("t-one")), "", nil)
	require.NoError(t, err)
	defer end()
	old := f.port()
	f.pm.retireCredential(builtinID)
	_, _, err = old.Lease(t.Context(), "fresh", builtinSlot, address(t, "https://metrics.example/api"))
	require.Error(t, err)
}

func TestASignInThatIsSetUpIsKeptBoundAndRemovedByItsID(t *testing.T) {
	f := newBuiltinFixture(t)
	signIns := NewDatasourceSignIns(f.pm)
	saved := string(f.token("t-saved"))
	said, err := signIns.Saved(t.Context(), builtinID, builtinSlot, saved)
	require.NoError(t, err)
	require.NotEmpty(t, said.Name)
	assert.Equal(t, credential.TypeBearer, said.Type)
	assert.False(t, said.Created.IsZero())
	assert.Equal(t, uint64(1), said.Revision)
	_, err = signIns.Saved(t.Context(), builtinID, builtinSlot, "gone")
	require.Equal(t, hubsignals.ClassNotFound, hubsignals.ClassOf(err))
	err = signIns.Typed(builtinID, builtinSlot, credential.TypeBearer, credential.Material{"other": []byte("x")})
	require.Equal(t, hubsignals.ClassInvalid, hubsignals.ClassOf(err))
	err = signIns.Typed(builtinID, "nowhere", credential.TypeBearer, credential.Bearer([]byte("x")))
	require.Equal(t, hubsignals.ClassInvalid, hubsignals.ClassOf(err))

	id, err := signIns.NewID(t.Context())
	require.NoError(t, err)
	require.NotEmpty(t, id)
	require.NoError(t, signIns.Keep(t.Context(), id, credential.TypeBearer, "typed one", credential.Bearer([]byte("t-typed"))))
	require.Error(t, signIns.Keep(t.Context(), saved, credential.TypeBearer, "over", credential.Bearer([]byte("t-over"))), "nothing is written over")
	require.NoError(t, signIns.Bind(t.Context(), builtinID, "made", builtinSlot, id))
	requireSecret(t, f.port(), "made", "t-typed")

	signIns.Unbind(t.Context(), builtinID, "made")
	_ = requireNoSecret(t, f.port(), "made")
	require.NoError(t, signIns.Discard(t.Context(), id))
	require.NoError(t, signIns.Discard(t.Context(), id), "one that is not there")
	require.Error(t, signIns.Bind(t.Context(), builtinID, "made", builtinSlot, id))
	require.NoError(t, signIns.Bind(t.Context(), builtinID, "other", builtinSlot, saved))
	requireSecret(t, f.port(), "other", "t-saved")
}

// A datasource of a set-up that is not finished is given no lease, whatever is bound to it.
func TestADatasourceThatIsNotFinishedIsNotLeased(t *testing.T) {
	f := newBuiltinFixture(t)
	signIns := NewDatasourceSignIns(f.pm)
	id := string(f.token("t-one"))
	require.NoError(t, signIns.Bind(t.Context(), builtinID, "made", builtinSlot, id))
	unfinished := true
	signIns.Withhold(func(plugin, datasource string) bool { return unfinished && plugin == builtinID && datasource == "made" })
	_ = requireNoSecret(t, f.port(), "made")
	unfinished = false
	requireSecret(t, f.port(), "made", "t-one")
}
