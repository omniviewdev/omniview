package plugin

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

type routeDocuments map[string][]byte

func (d routeDocuments) Load(name string, _ int) ([]byte, error) { return d[name], nil }
func (d routeDocuments) Save(name string, document []byte) error {
	d[name] = document
	return nil
}

type allows struct{}

func (allows) ApproveConfig(context.Context, hubsignals.ConfigQuestion) error { return nil }

// The hub over the real port and the real credential records: a source is tried with a typed sign-in that only its test can read, set up with one
// that the port then reads, and a set-up that stopped in the middle leaves no credential in the store after the next start.
func TestASourceIsTriedAndSetUpThroughTheRealPortAndStore(t *testing.T) {
	f := newBuiltinFixture(t)
	form := signals.Form{
		Fields:          []signals.SettingField{{Name: "url", Display: "URL", Type: signals.SettingURL}},
		CredentialSlots: []signals.CredentialSlot{{Name: builtinSlot}},
		Types: []signals.SourceType{{
			ID: "prom", Name: "Prometheus", Fields: []signals.SourceField{{Name: "url", Required: true}}, TriesSignIn: true,
		}},
	}
	provider := hubtest.NewConfigFake(form)
	var tried []string
	crashes := false
	provider.OnConfigure(func(_ context.Context, request signals.ConfigureRequest) (signals.ConfigureResponse, error) {
		switch {
		case request.Test != nil:
			token, err := f.leased(request.Test.ID, request.Test.CredentialSlot, "https://metrics.example/api/v1/query")
			require.NoError(t, err)
			tried = append(tried, request.Test.ID+" "+token)
		case request.Save != nil && crashes:
			panic("the host stops here")
		}
		return signals.ConfigureResponse{}, nil
	})
	documents := routeDocuments{}
	start := func() *hubsignals.Hub {
		saved, err := hubsignals.NewSaved(documents)
		require.NoError(t, err)
		h, err := hubsignals.New(hubsignals.Config{
			Providers: hubtest.Providers{builtinID: provider}, Policy: hubtest.Policy(nil), Approver: allows{}, Saved: saved,
		})
		require.NoError(t, err)
		t.Cleanup(h.Close)
		h.SetSignIns(t.Context(), NewDatasourceSignIns(f.pm))
		OnBoundSecretChange(f.pm, h.SignInChanged)
		return h
	}
	window := invocation.NewScope(invocation.KindWindow).Principal()
	source := hubsignals.SourceCall{
		Plugin: builtinID, Connection: "default",
		Source: signals.Datasource{
			Name: "main", Type: "prom", CredentialSlot: builtinSlot, Values: []signals.SettingValue{{Name: "url", Value: "https://metrics.example/api"}},
		},
		SignIn:  &hubsignals.SignIn{Type: credential.TypeBearer, Name: "typed", Material: credential.Bearer([]byte("t-typed"))},
		Current: func() error { return nil },
		Names:   func(access.Key) (string, string, error) { return "Fixture", "Fixture", nil },
	}
	stored := func() int {
		list, err := f.pm.StoredCredentials().List(t.Context())
		require.NoError(t, err)
		return len(list)
	}

	h := start()
	_, err := h.TrySource(t.Context(), window, source)
	require.NoError(t, err)
	require.Len(t, tried, 1)
	id := tried[0][:36]
	assert.Equal(t, id+" t-typed", tried[0])
	_ = requireNoSecret(t, f.port(), id)
	assert.Zero(t, stored(), "a test keeps nothing")

	made, err := h.SetUpSource(t.Context(), window, hubsignals.SetUpCall{SourceCall: source})
	require.NoError(t, err)
	requireSecret(t, f.port(), made.ID, "t-typed")
	assert.Equal(t, 1, stored())

	crashes = true
	assert.Panics(t, func() { _, _ = h.SetUpSource(t.Context(), window, hubsignals.SetUpCall{SourceCall: source}) })
	assert.Equal(t, 2, stored(), "the typed sign-in was kept before the host stopped")
	start()
	assert.Equal(t, 1, stored(), "and is removed when the host starts, with no plugin asked")
}
