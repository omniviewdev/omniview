package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/omniview/internal/version"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/contract"
	regclient "github.com/omniviewdev/registry"
)

// sharedMarket is a marketplace with the token rules of the real one: the first use of a new pair retires all others, and a
// retired refresh token that comes back ends the connection.
type sharedMarket struct {
	*httptest.Server
	t *testing.T

	mu       sync.Mutex
	issued   int
	state    map[string]string // A refresh token's: "next", "current" or "retired". An access token is "a" + it.
	approved bool
	ended    bool
	refuse   int           // Answer renewals with this status.
	code     string        // Answer renewals with this code.
	drop     bool          // Renew, and lose the reply.
	hold     chan struct{} // Renew, and answer once it is closed.
	renewals int
	requests []string
	updates  string // The answer to an update check, without its envelope.
	versions string // The answer to a list of builds, without its envelope.
	missing  bool   // Answer 404 to every read.
	noList   bool   // Answer the list without one.
}

func newSharedMarket(t *testing.T) *sharedMarket {
	t.Helper()
	m := &sharedMarket{t: t, state: map[string]string{}}
	m.Server = httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(m.Close)
	return m
}

func (m *sharedMarket) issue(state string) string {
	m.issued++
	token := fmt.Sprintf("r%d", m.issued)
	m.state[token] = state
	return fmt.Sprintf(`{"access_token":"a%s","refresh_token":"%s","expires_in":900,"connection_expires_at":"2099-01-01T00:00:00Z"}`, token, token)
}

func (m *sharedMarket) use(token string) {
	for other := range m.state {
		m.state[other] = "retired"
	}
	m.state[token] = "current"
}

func (m *sharedMarket) serve(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests = append(m.requests, r.URL.Path)
	// Signing in, renewing, reading and signing out all name the build.
	assert.Equal(m.t, version.UserAgent(), r.Header.Get("User-Agent"), r.URL.Path)
	refuse := func(status int, code string) {
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"error":%q}`, code)
	}
	var body map[string]any
	switch r.URL.Path {
	case "/v1/auth/registry/authorize":
		_, _ = fmt.Fprintf(w, `{"device_code":"d","user_code":"WDJB-MJHT","verification_uri":"%s/device","expires_in":900,"interval":1}`, m.URL)
	case "/v1/auth/registry/revoke":
		m.ended = true
	case "/v1/auth/registry/token":
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["device_code"] != nil {
			if !m.approved {
				refuse(http.StatusBadRequest, "authorization_pending")
				return
			}
			_, _ = w.Write([]byte(m.issue("current")))
			return
		}
		token, _ := body["refresh_token"].(string)
		m.renew(w, token, refuse)
	default:
		m.read(w, r)
	}
}

func (m *sharedMarket) renew(w http.ResponseWriter, token string, refuse func(int, string)) {
	m.renewals++
	switch {
	case m.refuse != 0:
		refuse(m.refuse, "invalid_grant")
		return
	case m.code != "":
		refuse(http.StatusBadRequest, m.code)
		return
	case m.ended, m.state[token] == "", m.state[token] == "retired":
		m.ended = true
		refuse(http.StatusBadRequest, "invalid_grant")
		return
	case m.state[token] == "next":
		m.use(token)
	}
	reply := m.issue("next")
	if m.drop {
		panic(http.ErrAbortHandler)
	}
	if hold := m.hold; hold != nil {
		m.mu.Unlock()
		<-hold
		m.mu.Lock()
	}
	_, _ = w.Write([]byte(reply))
}

func (m *sharedMarket) read(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, "/v1/shared/v1/") {
		http.NotFound(w, r)
		return
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer a")
	if m.ended || m.state[token] == "" || m.state[token] == "retired" {
		http.Error(w, "refused", http.StatusUnauthorized)
		return
	}
	if m.state[token] == "next" {
		m.use(token)
	}
	var answer string
	switch path := strings.TrimPrefix(r.URL.Path, "/v1/shared/v1"); {
	case m.missing:
		http.NotFound(w, r)
		return
	case path == "/me":
		answer = `"data":{"username":"priya-n"}`
	case path == "/plugins" && m.noList:
		answer = `"message":""`
	case path == "/plugins":
		answer = `"sign_in_required":true,"data":[{"id":"aws","name":"AWS","official":true,"latest_version":"0.4.5","group_names":["Design partners"],"offered_until":"2027-03-12T00:00:00Z"}]`
	case path == "/plugins/updates":
		answer = `"data":` + m.updates
	case path == "/plugins/aws/versions" && m.versions != "":
		answer = `"data":` + m.versions
	default:
		http.NotFound(w, r)
		return
	}
	_, _ = fmt.Fprintf(w, `{"success":true,%s}`, answer)
}

func (m *sharedMarket) set(change func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	change()
}

func (m *sharedMarket) count(value *int) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return *value
}

// sharedClock is the time of one sharedAccess, and what it asked to run later.
type sharedClock struct {
	mu    sync.Mutex
	at    time.Time
	later []func()
}

func (c *sharedClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *sharedClock) pass(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

type failingSetVault struct {
	registryTestVault

	fail   bool
	locked bool
	onSet  func()
	setErr error
}

func (v *failingSetVault) Get(ctx context.Context, id string) (string, error) {
	if v.locked {
		return "", keycustody.ErrLocked
	}
	return v.registryTestVault.Get(ctx, id)
}

func (v *failingSetVault) Delete(ctx context.Context, id string) error {
	if v.locked {
		return keycustody.ErrLocked
	}
	return v.registryTestVault.Delete(ctx, id)
}

func (v *failingSetVault) Set(ctx context.Context, id, token string) error {
	if v.fail {
		return keycustody.ErrLocked
	}
	if v.setErr != nil {
		return v.setErr
	}
	if v.onSet != nil {
		v.onSet()
	}
	return v.registryTestVault.Set(ctx, id, token)
}

func (v *failingSetVault) stored() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	var tokens []string
	for _, token := range v.items {
		tokens = append(tokens, token)
	}
	return tokens
}

type sharedFixture struct {
	market  *sharedMarket
	vault   *failingSetVault
	clock   *sharedClock
	pm      *pluginManager
	service *RegistryService
}

func newSharedFixture(t *testing.T) *sharedFixture {
	t.Helper()
	f := &sharedFixture{market: newSharedMarket(t), clock: &sharedClock{at: time.Now()}, pm: newTestManager(t)}
	f.vault = &failingSetVault{registryTestVault: registryTestVault{items: map[string]string{}}}
	f.pm.registryClient = registry.NewClient(f.market.URL)
	f.pm.registries = newRegistrySet(f.pm, f.vault)
	f.open()
	f.service = &RegistryService{set: f.pm.registries, authorize: func(context.Context) bool { return true }}
	return f
}

// open makes the sign-in from what is kept, as a start of the app does.
func (f *sharedFixture) open() *sharedAccess {
	shared := newSharedAccess(f.pm, f.vault, f.market.URL, func() {})
	shared.now = f.clock.now
	shared.after = func(_ time.Duration, run func()) {
		f.clock.mu.Lock()
		defer f.clock.mu.Unlock()
		f.clock.later = append(f.clock.later, run)
	}
	f.pm.registries.shared = shared
	return shared
}

func (f *sharedFixture) state(t *testing.T) SharedRegistry {
	t.Helper()
	list, err := f.service.ListRegistries(t.Context())
	require.NoError(t, err)
	require.Len(t, list.Registries, 1, "Settings does not list it")
	return list.Shared
}

func (f *sharedFixture) signIn(t *testing.T) SharedRegistry {
	t.Helper()
	f.market.set(func() { f.market.approved = true })
	_, err := f.service.StartSharedSignIn(t.Context())
	require.NoError(t, err)
	// The name is read last.
	require.Eventually(t, func() bool { return f.state(t).Username != "" }, 20*time.Second, 5*time.Millisecond)
	return f.state(t)
}

func (f *sharedFixture) list(ctx context.Context) (SharedCatalog, error) {
	_, desc, _ := f.pm.registries.shared.open()
	return f.service.ListSharedPlugins(ctx, desc.Source)
}

func TestSharedSignInListsWhatIsSharedAndKeepsItsTokenInTheKeychain(t *testing.T) {
	t.Parallel()
	f := newSharedFixture(t)
	require.Nil(t, f.state(t).Registry)
	begun, err := f.service.StartSharedSignIn(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "WDJB-MJHT", begun.Code)
	assert.Equal(t, f.market.URL+"/device?code=WDJB-MJHT", begun.URL)
	again, err := f.service.StartSharedSignIn(t.Context())
	require.NoError(t, err)
	assert.Equal(t, begun, again, "a second window joins the sign-in under way")

	state := f.signIn(t)
	assert.Equal(t, "priya-n", state.Username)
	assert.Equal(t, sharedRegistryID, state.Registry.ID)
	assert.False(t, state.Registry.Builtin)
	assert.Equal(t, []string{"r1"}, f.vault.stored())
	kept, err := f.pm.stateRoot.ReadFile(sharedRegistryFile)
	require.NoError(t, err)
	assert.NotContains(t, string(kept), "r1")

	catalog, err := f.list(t.Context())
	require.NoError(t, err)
	assert.True(t, catalog.SignInRequired)
	require.Len(t, catalog.Plugins, 1)
	assert.Equal(t, []string{"Design partners"}, catalog.Plugins[0].GroupNames)
	assert.Equal(t, "2027-03-12T00:00:00Z", catalog.Plugins[0].OfferedUntil)
	assert.False(t, catalog.Plugins[0].Official, "only the main registry says that")
}

func TestOnlyTheLocalWindowReachesTheSharedRegistry(t *testing.T) {
	t.Parallel()
	f := newSharedFixture(t)
	source := f.signIn(t).Registry.Source
	f.service.authorize = func(context.Context) bool { return false }
	ctx := t.Context()
	_, startErr := f.service.StartSharedSignIn(ctx)
	_, listErr := f.service.ListSharedPlugins(ctx, source)
	_, stateErr := f.service.ListRegistries(ctx)
	_, historyErr := f.service.GetRegistryReleaseHistory(ctx, source, "aws", "", 0)
	for name, err := range map[string]error{
		"start": startErr, "cancel": f.service.CancelSharedSignIn(ctx), "sign out": f.service.SignOutShared(ctx),
		"list": listErr, "state": stateErr, "history": historyErr,
	} {
		require.ErrorContains(t, err, "Only the local Omniview window", name)
	}
	assert.NotNil(t, f.pm.registries.shared.client, "nobody else signs the person out")
}

func TestSharedSignInSurvivesTwentyRenewalsAndRestarts(t *testing.T) {
	t.Parallel()
	f := newSharedFixture(t)
	f.signIn(t)
	for i := range 20 {
		f.clock.pass(15 * time.Minute)
		if i%3 == 0 {
			f.open()
		}
		_, err := f.list(t.Context())
		require.NoError(t, err, "renewal %d", i)
	}
	assert.Equal(t, 20, f.market.count(&f.market.renewals))
	assert.Len(t, f.vault.stored(), 1)
}

func TestSharedRenewalThatIsLostIsAskedAgain(t *testing.T) {
	t.Parallel()
	f := newSharedFixture(t)
	f.signIn(t)
	f.clock.pass(15 * time.Minute)
	f.market.set(func() { f.market.drop = true })
	_, err := f.list(t.Context())
	require.EqualError(t, err, errSharedFailed.sentence)
	f.market.set(func() { f.market.drop = false })
	_, err = f.list(t.Context())
	require.NoError(t, err)
}

func TestSharedReadsAtOnceRenewOnceAndAClosedPageDoesNotStopIt(t *testing.T) {
	t.Parallel()
	f := newSharedFixture(t)
	f.signIn(t)
	f.clock.pass(15 * time.Minute)
	hold := make(chan struct{})
	f.market.set(func() { f.market.hold = hold })
	closed, closePage := context.WithCancel(t.Context())
	gone := make(chan error, 1)
	go func() {
		_, err := f.list(closed)
		gone <- err
	}()
	require.Eventually(t, func() bool { return f.market.count(&f.market.renewals) == 1 }, 10*time.Second, time.Millisecond)
	closePage()
	require.Error(t, <-gone)
	var wait sync.WaitGroup
	for range 10 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, err := f.list(context.Background())
			assert.NoError(t, err)
		}()
	}
	close(hold)
	wait.Wait()
	assert.Equal(t, 1, f.market.count(&f.market.renewals))
}

func TestSharedTokenThatCannotBeSavedIsNotUsed(t *testing.T) {
	t.Parallel()
	f := newSharedFixture(t)
	f.signIn(t)
	f.clock.pass(15 * time.Minute)
	f.vault.fail = true
	_, err := f.list(t.Context())
	require.EqualError(t, err, errRegistryLocked.Error())
	require.NotNil(t, f.state(t).Registry, "a locked keychain is not signed out")
	f.vault.fail = false
	f.open()
	_, err = f.list(t.Context())
	require.NoError(t, err)
}

func TestOnlyInvalidGrantSignsOutOfTheSharedRegistry(t *testing.T) {
	t.Parallel()
	for _, status := range []int{403, 404, 429, 500, 502, 503} {
		f := newSharedFixture(t)
		f.signIn(t)
		f.clock.pass(15 * time.Minute)
		f.market.set(func() { f.market.refuse = status })
		_, err := f.list(t.Context())
		require.EqualError(t, err, errSharedFailed.sentence, "status %d", status)
		assert.NotNil(t, f.state(t).Registry, "status %d", status)
		assert.Len(t, f.vault.stored(), 1, "status %d", status)
		f.market.set(func() { f.market.refuse = 0 })
		_, err = f.list(t.Context())
		require.NoError(t, err, "status %d", status)
	}

	f := newSharedFixture(t)
	f.signIn(t)
	f.clock.pass(15 * time.Minute)
	f.market.set(func() { f.market.ended = true })
	_, err := f.list(t.Context())
	require.EqualError(t, err, errSharedSignedOut.sentence)
	state := f.state(t)
	assert.Nil(t, state.Registry)
	assert.Equal(t, "Your sign-in ended. Sign in again.", state.Message)
	assert.Empty(t, f.vault.stored())
}

func TestSharedAccessThatWasDisconnectedOnTheWebEndsWithTheNextRead(t *testing.T) {
	t.Parallel()
	f := newSharedFixture(t)
	f.signIn(t)
	f.clock.pass(5 * time.Minute)
	f.market.set(func() { f.market.ended = true })
	_, err := f.list(t.Context())
	require.EqualError(t, err, errSharedSignedOut.sentence)
	assert.Nil(t, f.state(t).Registry)
}

func TestSharedRenewalThatIsToldToWaitAsksAgainByItself(t *testing.T) {
	t.Parallel()
	f := newSharedFixture(t)
	f.signIn(t)
	f.clock.pass(15 * time.Minute)
	f.market.set(func() { f.market.code = "slow_down" })
	for range 3 {
		_, err := f.list(t.Context())
		require.EqualError(t, err, errSharedBusy.sentence)
	}
	require.NotNil(t, f.state(t).Registry)
	require.Len(t, f.clock.later, 1, "one question is planned, however many pages asked")
	f.market.set(func() { f.market.code, f.market.ended = "", true })
	f.clock.later[0]()
	assert.Nil(t, f.state(t).Registry, "the second question ends a connection that was taken over")
}

func TestSharedSignOutDuringARenewalKeepsNothing(t *testing.T) {
	t.Parallel()
	f := newSharedFixture(t)
	f.signIn(t)
	f.clock.pass(15 * time.Minute)
	hold := make(chan struct{})
	f.market.set(func() { f.market.hold = hold })
	read := make(chan error, 1)
	go func() {
		_, err := f.list(context.Background())
		read <- err
	}()
	require.Eventually(t, func() bool { return f.market.count(&f.market.renewals) == 1 }, 10*time.Second, time.Millisecond)
	require.NoError(t, f.service.SignOutShared(t.Context()))
	close(hold)
	require.Error(t, <-read)
	assert.Empty(t, f.vault.stored())
	assert.Nil(t, f.state(t).Registry)
	f.market.mu.Lock()
	assert.True(t, f.market.ended)
	f.market.mu.Unlock()
	assert.Nil(t, f.open().client, "a restart does not bring it back")
}

func TestSharedSignOutWithoutANetworkStillSignsOut(t *testing.T) {
	t.Parallel()
	f := newSharedFixture(t)
	f.signIn(t)
	f.market.Close()
	require.NoError(t, f.service.SignOutShared(t.Context()))
	assert.Empty(t, f.vault.stored())
	assert.Nil(t, f.state(t).Registry)
}

func TestCanceledSharedSignInConnectsNobody(t *testing.T) {
	t.Parallel()
	f := newSharedFixture(t)
	_, err := f.service.StartSharedSignIn(t.Context())
	require.NoError(t, err)
	require.NoError(t, f.service.CancelSharedSignIn(t.Context()))
	f.market.set(func() { f.market.approved = true })
	state := f.state(t)
	assert.Nil(t, state.SignIn)
	assert.Empty(t, state.Message)
	assert.Nil(t, state.Registry)
	assert.Empty(t, f.vault.stored())
}

func TestSharedRegistryIsOnlyThatOfTheDefaultMarketplace(t *testing.T) {
	t.Parallel()
	f := newSharedFixture(t)
	source := f.signIn(t).Registry.Source
	other := newSharedMarket(t)
	f.pm.registryClient.SetBaseURL(other.URL)
	state := f.state(t)
	assert.Nil(t, state.Registry)
	assert.Equal(t, errSharedElsewhere.Error(), state.Unavailable)
	_, err := f.service.ListSharedPlugins(t.Context(), source)
	require.ErrorIs(t, err, registry.ErrRegistryChanged)
	_, err = f.service.StartSharedSignIn(t.Context())
	require.ErrorIs(t, err, errSharedElsewhere)
	assert.Empty(t, other.requests)
}

func TestSharedApprovalPageMustBeTheMarketplaces(t *testing.T) {
	t.Parallel()
	page, err := approvalPage("https://mkt.omniview.dev", "https://mkt.omniview.dev/device?next=x#y", "AB-CD")
	require.NoError(t, err)
	assert.Equal(t, "https://mkt.omniview.dev/device?code=AB-CD", page)
	for _, address := range []string{
		"https://evil.test/device", "http://mkt.omniview.dev/device", "https://mkt.omniview.dev@evil.test/", "javascript:alert(1)", "",
	} {
		_, err = approvalPage("https://mkt.omniview.dev", address, "AB-CD")
		assert.Error(t, err, address)
	}
}

func (f *sharedFixture) install(version string) {
	f.pm.recordsMu.Lock()
	defer f.pm.recordsMu.Unlock()
	f.pm.records["aws"] = &plugintypes.PluginRecord{
		ID: "aws", Enabled: true, Revision: "rev", Metadata: config.PluginMeta{ID: "aws", Name: "AWS", Version: version, Capabilities: []string{"ui"}},
		ArchiveProvenance: plugintypes.ArchiveProvenance{
			Kind: plugintypes.ArchiveRegistry, RegistryID: sharedRegistryID, RegistryURL: f.market.URL + sharedRegistryPath,
		},
	}
}

func TestSharedUpdateNotices(t *testing.T) {
	t.Parallel()
	target := `"target":{"version":"0.4.0-beta.8","channel":"stable","checksum":"` + strings.Repeat("ab", 32) + `"}`
	for name, test := range map[string]struct {
		answer, blocked string
		offered         bool
	}{
		"a newer prerelease":  {`{"id":"aws","status":"update","offer":"newer",` + target + `}`, "", true},
		"up to date":          {`{"id":"aws","status":"current","offer":"current"}`, "", false},
		"access removed":      {`{"id":"aws","status":"not_found"}`, sharedEndedMessage, false},
		"sign in on the team": {`{"id":"aws","status":"sign_in_required"}`, sharedSignInMessage, false},
		"all builds expired":  {`{"id":"aws","status":"current","offer":"none","installed_withdrawn":true}`, sharedNoBuildMessage, false},
		"only an older build": {`{"id":"aws","status":"current","offer":"current","installed_withdrawn":true}`, sharedWithdrawnMessage, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newSharedFixture(t)
			f.signIn(t)
			f.install("0.4.0-beta.7")
			f.market.set(func() { f.market.updates = "[" + test.answer + "]" })
			got := f.pm.listPluginUpdates(t.Context(), true)
			assert.Empty(t, got.Failed)
			assert.Equal(t, test.offered, len(got.Available) == 1)
			if test.blocked == "" {
				assert.Empty(t, got.Blocked)
			} else if assert.Len(t, got.Blocked, 1) {
				assert.Equal(t, test.blocked, got.Blocked[0].Message)
			}
			hidden := f.pm.listPluginUpdates(t.Context(), false)
			assert.Empty(t, hidden.Available, "an agent is told nothing")
			assert.Empty(t, hidden.Blocked, "an agent is told nothing")
			assert.Empty(t, hidden.Failed, "an agent is told nothing")
		})
	}
}

// Neither a marketplace that does not answer nor one without the route may read as removed access.
func TestSharedUpdateFailuresAreNotRemovedAccess(t *testing.T) {
	t.Parallel()
	f := newSharedFixture(t)
	f.signIn(t)
	f.install("0.4.5")
	f.market.set(func() { f.market.missing = true })
	for range 2 {
		got := f.pm.listPluginUpdates(t.Context(), true)
		assert.Empty(t, got.Blocked)
		if assert.Len(t, got.Failed, 1) {
			assert.Equal(t, errSharedFailed.sentence, got.Failed[0].Message)
		}
	}
	f.market.Close()
	got := f.pm.listPluginUpdates(t.Context(), true)
	assert.Empty(t, got.Blocked)
	assert.Len(t, got.Failed, 1)
}

func TestSignedOutPersonIsToldToSignInForUpdates(t *testing.T) {
	t.Parallel()
	f := newSharedFixture(t)
	f.signIn(t)
	f.install("0.4.5")
	require.NoError(t, f.service.SignOutShared(t.Context()))
	got := f.pm.listPluginUpdates(t.Context(), true)
	assert.Empty(t, got.Failed)
	if assert.Len(t, got.Blocked, 1) {
		assert.Equal(t, sharedSignInMessage, got.Blocked[0].Message)
	}
	assert.Empty(t, f.pm.listPluginUpdates(t.Context(), false).Blocked)
}

func TestSharedRouteThatIsMissingIsNotRemovedAccess(t *testing.T) {
	t.Parallel()
	f := newSharedFixture(t)
	f.signIn(t)
	f.market.set(func() { f.market.missing = true })
	_, err := f.list(t.Context())
	require.EqualError(t, err, errSharedFailed.sentence)
	f.market.set(func() { f.market.missing, f.market.noList = false, true })
	_, err = f.list(t.Context())
	require.EqualError(t, err, errSharedFailed.sentence, "an answer without a list is not an empty one")
	_, err = f.service.GetRegistryReadme(t.Context(), f.state(t).Registry.Source, "aws")
	require.EqualError(t, err, errSharedGone.sentence)
}

func TestSharedSignOutWithALockedKeychainEndsTheConnection(t *testing.T) {
	t.Parallel()
	f := newSharedFixture(t)
	f.signIn(t)
	f.vault.locked = true
	require.NoError(t, f.service.SignOutShared(t.Context()))
	assert.True(t, f.market.ended, "the access token ends it")
	assert.Empty(t, f.state(t).Message)

	f = newSharedFixture(t)
	f.signIn(t)
	f.vault.locked = true
	f.market.Close()
	require.NoError(t, f.service.SignOutShared(t.Context()))
	state := f.state(t)
	assert.Nil(t, state.Registry)
	assert.Contains(t, state.Message, "Disconnect this computer in Connected apps")
}

func TestSharedSignInCanceledWhileTheKeychainAsksConnectsNobody(t *testing.T) {
	t.Parallel()
	f := newSharedFixture(t)
	f.vault.onSet = func() { assert.NoError(t, f.service.CancelSharedSignIn(context.Background())) }
	f.market.set(func() { f.market.approved = true })
	_, err := f.service.StartSharedSignIn(t.Context())
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		f.market.mu.Lock()
		defer f.market.mu.Unlock()
		return f.market.ended
	}, 20*time.Second, 10*time.Millisecond, "the connection is ended again")
	assert.Nil(t, f.state(t).Registry)
	assert.Empty(t, f.vault.stored())
	assert.Nil(t, f.open().client)
}

func TestSharedTimeIsThatOfTheWall(t *testing.T) {
	t.Parallel()
	f := newSharedFixture(t)
	now := newSharedAccess(f.pm, f.vault, f.market.URL, func() {}).now()
	assert.NotContains(t, now.String(), "m=", "a monotonic reading stands still while the computer sleeps")
}

func TestSharedDownloadRefusalsSayWhatToDo(t *testing.T) {
	t.Parallel()
	require.ErrorContains(t, registryDownloadError(errSharedSignedOut), "Sign in on the Plugins page")
	refused := func(status int) error { return sharedDownloadError(&regclient.APIError{StatusCode: status}) }
	require.Equal(t, errSharedNoLonger, refused(http.StatusNotFound), "a build that was withdrawn, not the plugin")
	require.Equal(t, errSharedDenied, refused(http.StatusUnauthorized))
	require.Equal(t, errSharedFailed, refused(http.StatusForbidden), "the file server's word is not about the person")
	require.ErrorIs(t, sharedDownloadError(regclient.ErrChecksumMismatch), regclient.ErrChecksumMismatch)
}

func TestSharedSignInThatNobodyLetsIntoTheKeychainSaysSo(t *testing.T) {
	t.Parallel()
	f := newSharedFixture(t)
	f.vault.setErr = context.DeadlineExceeded
	f.market.set(func() { f.market.approved = true })
	_, err := f.service.StartSharedSignIn(t.Context())
	require.NoError(t, err)
	require.Eventually(t, func() bool { return f.state(t).SignIn == nil }, 20*time.Second, 10*time.Millisecond)
	assert.Equal(t, errRegistryLocked.Error(), f.state(t).Message)
	assert.Nil(t, f.state(t).Registry)
}

// A build that this app refused once is not offered again, and an older prerelease that fits is.
func TestSharedBuildThatDidNotFitLeavesTheOlderOneThatDoes(t *testing.T) {
	t.Parallel()
	refused, fits := strings.Repeat("ab", 32), strings.Repeat("cd", 32)
	build := func(version, checksum string) string {
		return fmt.Sprintf(`{"version":%q,"channel":"stable","capabilities":["ui"],"artifacts":{%q:{"checksum":%q,"size":1}}}`,
			version, regclient.CurrentPlatform(), checksum)
	}
	f := newSharedFixture(t)
	source := f.signIn(t).Registry.Source
	f.install("0.4.0-beta.6")
	f.pm.rememberUnfit("aws", "0.4.0-beta.8", refused, string(contract.FitTooOld))
	f.market.set(func() {
		f.market.updates = `[{"id":"aws","status":"update","offer":"newer","target":{"version":"0.4.0-beta.8","channel":"stable","checksum":"` + refused + `"}}]`
		f.market.versions = "[" + build("0.4.0-beta.8", refused) + "," + build("0.4.0-beta.7", fits) + "]"
	})
	got := f.pm.listPluginUpdates(t.Context(), true)
	assert.Empty(t, got.Failed)
	if assert.Len(t, got.Available, 1) {
		assert.Equal(t, "0.4.0-beta.7", got.Available[0].Version)
	}
	if assert.Len(t, got.Blocked, 1) {
		assert.Equal(t, "0.4.0-beta.8", got.Blocked[0].Version)
	}
	history, err := f.service.GetRegistryReleaseHistory(t.Context(), source, "aws", "", 0)
	require.NoError(t, err)
	require.Len(t, history.Versions, 2)
	assert.False(t, history.Versions[0].Compatible)
	assert.True(t, history.Versions[1].Compatible)
}
