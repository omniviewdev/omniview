package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/keycustody"
	coresettings "github.com/omniviewdev/omniview/internal/settings"
	"github.com/omniviewdev/omniview/internal/version"
	logging "github.com/omniviewdev/plugin-sdk/log"
	regclient "github.com/omniviewdev/registry"
)

const (
	// sharedRegistryID is the id of the registry of plugins shared with the person. A plugin installed from it records this id in its provenance.
	sharedRegistryID   = "shared"
	sharedRegistryName = "Shared with you"
	sharedRegistryPath = "/v1/shared"
	sharedRegistryFile = "plugin-shared-registry.json"

	sharedRequestTimeout = 30 * time.Second
	// sharedAccessMargin is how long before its end an access token is renewed.
	sharedAccessMargin = time.Minute
	// sharedRetryAfter is when a renewal that was told to wait is asked again. The registry ends a connection that somebody else took over only on
	// that second question, a minute after the first.
	sharedRetryAfter = 65 * time.Second
	// sharedPollSlower is what RFC 8628 adds to the interval on "slow_down".
	sharedPollSlower = 5 * time.Second
)

// sharedRegistryHome is the one marketplace that a person signs in to. A test build may name another with -ldflags "-X".
//
//nolint:gochecknoglobals // -X sets only a package variable.
var sharedRegistryHome = coresettings.DefaultRegistryURL

//nolint:revive,staticcheck // Complete sentences, shown on the Plugins page.
var (
	errSharedSignedOut = &registryKeyringError{is: errors.New("signed out of the shared registry"), sentence: "Sign in on the Plugins page to use the plugins shared with you."}
	errSharedBusy      = &registryKeyringError{is: errors.New("shared registry renewal deferred"), sentence: "Omniview could not renew its sign-in yet. It tries again in a minute."}
	errSharedElsewhere = errors.New("Set the plugin registry URL in Settings back to its default to use the plugins shared with you.")
	errSharedNoVault   = errors.New("Sign in from the desktop app.")
	errSharedOff       = errors.New("Signing in is not available now. Try again later.")
	errSharedStart     = errors.New("Could not start the sign-in on the marketplace. Try again later.")
)

// SharedSignIn is a sign-in that waits for the person's answer in the browser.
type SharedSignIn struct {
	Code      string    `json:"code"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// SharedRegistry is the registry of plugins shared with the person, as the Plugins page shows it.
type SharedRegistry struct {
	// Registry is nil while the person is signed out.
	Registry *Registry `json:"registry"`
	Username string    `json:"username"`
	// SignIn is the sign-in under way.
	SignIn *SharedSignIn `json:"signIn"`
	// Unavailable says why nobody can sign in here.
	Unavailable string `json:"unavailable"`
	// Message says how the last sign-in ended, where it did not succeed, or that it ran out.
	Message string `json:"message"`
}

// sharedRecord is what is kept of a sign-in, without a secret.
type sharedRecord struct {
	// Account names the refresh token in the keychain. Each sign-in has a random one, so that no two profiles share a token.
	Account  string `json:"account"`
	Username string `json:"username"`
}

// noSharedRecord is signed out.
func noSharedRecord() sharedRecord { return sharedRecord{Account: "", Username: ""} }

type sharedRenewal struct {
	done   chan struct{}
	access string
	err    error
}

type sharedAttempt struct {
	view   SharedSignIn
	cancel context.CancelFunc
}

// sharedAccess is the person's sign-in to the plugins shared with them. The refresh token is in the keychain and the access token only here.
type sharedAccess struct {
	pm      *pluginManager
	tokens  keycustody.RegistryTokenStore
	home    string // The address of the marketplace.
	auth    *regclient.Client
	changed func()
	now     func() time.Time
	after   func(time.Duration, func()) // Runs a function later.

	// keyMu orders what writes the keychain and the file, so that a renewal cannot store a token for a sign-in that has ended. It is taken before the others.
	keyMu sync.Mutex

	mu       sync.Mutex
	record   sharedRecord // Its zero value is signed out.
	access   string
	renewed  time.Time // When access was issued.
	until    time.Time // When access is renewed.
	renewal  *sharedRenewal
	retrying bool
	attempt  *sharedAttempt
	message  string

	// clientMu is held by an installation that publishes, as registrySet.mu is.
	clientMu sync.RWMutex
	client   *registry.Client // nil while signed out.
}

func newSharedAccess(pm *pluginManager, tokens keycustody.RegistryTokenStore, home string, changed func()) *sharedAccess {
	direct := &http.Client{
		Transport: version.Transport(home, http.DefaultTransport),
		Timeout:   sharedRequestTimeout,
		// A redirect must not carry a token to another place.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	s := &sharedAccess{ //nolint:exhaustruct // Signed out until the file says otherwise.
		pm: pm, tokens: tokens, home: home, changed: changed,
		// Without the monotonic reading, which stands still while the computer sleeps and the token's life does not.
		now:   func() time.Time { return time.Now().Round(0) },
		after: func(wait time.Duration, run func()) { time.AfterFunc(wait, run) },
		auth:  regclient.NewClient(regclient.WithBaseURL(home), regclient.WithHTTPClient(direct)),
	}
	if record, ok := readSharedRecord(pm.stateRoot); ok {
		s.record, s.client = record, s.newClient()
	}
	return s
}

func (s *sharedAccess) newClient() *registry.Client {
	client := registry.NewSessionClient(s.home+sharedRegistryPath, s.token, s.replace).
		WithHostReleaseChannel(s.pm.registryClient.HostReleaseChannel())
	if s.pm.logger != nil {
		client.WithLogger(s.pm.logger.Named("registry"))
	}
	return client
}

// atHome reports whether the main registry is the default one: the plugins shared with a person belong to it.
func (s *sharedAccess) atHome() bool {
	return s.pm.primaryRegistry().URL == registryDisplayURL(s.home)
}

// open returns the client while the person is signed in. The description holds whenever the main registry is the default one.
func (s *sharedAccess) open() (*registry.Client, Registry, bool) {
	if !s.atHome() {
		return nil, Registry{}, false //nolint:exhaustruct // There is none.
	}
	description := Registry{
		ID: sharedRegistryID, Name: sharedRegistryName, URL: registryDisplayURL(s.home + sharedRegistryPath),
		PublicKey: "", HasToken: true, Builtin: false, Source: "",
	}
	s.clientMu.RLock()
	defer s.clientMu.RUnlock()
	if s.client != nil {
		description.Source, _ = s.client.SourceSnapshot()
	}
	return s.client, description, true
}

func (s *sharedAccess) state() SharedRegistry {
	client, description, home := s.open()
	s.mu.Lock()
	defer s.mu.Unlock()
	state := SharedRegistry{Registry: nil, Username: "", SignIn: nil, Unavailable: "", Message: s.message}
	switch {
	case !home:
		state.Unavailable = errSharedElsewhere.Error()
		return state
	case !s.tokens.Available():
		state.Unavailable = errSharedNoVault.Error()
		return state
	case client != nil:
		state.Registry, state.Username = &description, s.record.Username
	}
	if s.attempt != nil {
		view := s.attempt.view
		state.SignIn = &view
	}
	return state
}

// token returns an access token, and renews it first when it is about to end. Its caller may stop waiting; the renewal goes on.
func (s *sharedAccess) token(ctx context.Context) (string, error) {
	s.mu.Lock()
	if s.record.Account == "" {
		s.mu.Unlock()
		return "", errSharedSignedOut
	}
	if s.access != "" && s.now().Before(s.until) {
		defer s.mu.Unlock()
		return s.access, nil
	}
	renewal := s.renewal
	if renewal == nil {
		renewal = &sharedRenewal{done: make(chan struct{}), access: "", err: nil}
		s.renewal = renewal
		go s.renew(context.WithoutCancel(ctx), renewal, s.record.Account)
	}
	s.mu.Unlock()
	select {
	case <-renewal.done:
		return renewal.access, renewal.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// replace is asked for another token when the registry refused one. A token that is new is refused for another reason than its age.
func (s *sharedAccess) replace(ctx context.Context, refused string) (string, error) {
	s.mu.Lock()
	if s.access == refused {
		if age := s.now().Sub(s.renewed); age >= 0 && age < sharedAccessMargin {
			s.mu.Unlock()
			return refused, nil
		}
		s.access = ""
	}
	s.mu.Unlock()
	return s.token(ctx)
}

func (s *sharedAccess) renew(ctx context.Context, renewal *sharedRenewal, account string) {
	ctx, cancel := context.WithTimeout(ctx, registryPromptTimeout+sharedRequestTimeout)
	defer cancel()
	renewal.access, renewal.err = s.renewOnce(ctx, account)
	s.mu.Lock()
	if s.renewal == renewal {
		s.renewal = nil
	}
	s.mu.Unlock()
	close(renewal.done)
}

func (s *sharedAccess) renewOnce(ctx context.Context, account string) (string, error) {
	keychain := keycustody.RegistryReadContext(ctx, s.tokens)
	refresh, err := s.tokens.Get(keychain, account)
	switch {
	case errors.Is(err, keycustody.ErrNoKey), errors.Is(err, keycustody.ErrDamaged):
		s.end(ctx, account, "The sign-in is missing from the system keychain. Sign in again.")
		return "", errSharedSignedOut
	case err != nil:
		return "", registryKeychainError(err)
	}
	access, err := s.auth.RenewRegistryAccess(ctx, refresh)
	var refusal *regclient.DeviceAuthError
	switch {
	case errors.As(err, &refusal) && refusal.Code == regclient.AuthInvalidGrant:
		s.end(ctx, account, "Your sign-in ended. Sign in again.")
		return "", errSharedSignedOut
	case errors.As(err, &refusal) && refusal.Code == regclient.AuthSlowDown:
		s.retryLater()
		return "", errSharedBusy
	case err != nil:
		// Whatever the answer was, it was none about the person or a plugin, and must not read as one.
		s.warn(ctx, "could not renew the sign-in to shared plugins", sharedReadError(err))
		return "", errSharedFailed
	}

	s.keyMu.Lock()
	defer s.keyMu.Unlock()
	if s.account() != account {
		return "", errSharedSignedOut
	}
	// Using the new access token retires the old refresh token, so the new one is stored first.
	if err = s.tokens.Set(keychain, account, access.RefreshToken); err != nil {
		return "", registryKeychainError(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keepLocked(access)
	return s.access, nil
}

func (s *sharedAccess) keepLocked(access *regclient.RegistryAccess) {
	life := time.Duration(access.ExpiresIn) * time.Second
	s.access, s.renewed = access.AccessToken, s.now()
	s.until = s.renewed.Add(max(life-sharedAccessMargin, life/2)) //nolint:mnd // Half of a life that is shorter than the margin.
}

func (s *sharedAccess) account() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.record.Account
}

func (s *sharedAccess) retryLater() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.retrying {
		return
	}
	s.retrying = true
	s.after(sharedRetryAfter, func() {
		s.mu.Lock()
		s.retrying = false
		s.mu.Unlock()
		_, _ = s.token(context.Background()) // What it finds is in the state, or found again by the next read.
	})
}

// end signs out here, if the sign-in is still that of account. The installed plugins stay.
func (s *sharedAccess) end(ctx context.Context, account, message string) {
	s.keyMu.Lock()
	if s.account() != account {
		s.keyMu.Unlock()
		return
	}
	if err := s.tokens.Delete(keycustody.WithoutPrompts(ctx), account); err != nil {
		s.warn(ctx, "could not delete an ended sign-in from the keychain", err)
	}
	s.signedOutLocked(ctx, message)
	s.keyMu.Unlock()
	s.changed()
}

// signedOutLocked forgets the sign-in. Its caller holds keyMu.
func (s *sharedAccess) signedOutLocked(ctx context.Context, message string) {
	if err := writeSharedRecord(s.pm.stateRoot, noSharedRecord()); err != nil {
		s.warn(ctx, "could not remove the sign-in to shared plugins", err)
	}
	s.swapLocked(noSharedRecord(), nil, message)
}

// swapLocked replaces the sign-in, which is saved already. Its caller holds keyMu.
func (s *sharedAccess) swapLocked(record sharedRecord, access *regclient.RegistryAccess, message string) {
	s.mu.Lock()
	s.record, s.access, s.message = record, "", message
	if access != nil {
		s.keepLocked(access)
	}
	s.mu.Unlock()
	var client *registry.Client
	if record.Account != "" {
		client = s.newClient()
	}
	s.clientMu.Lock()
	s.client = client
	s.clientMu.Unlock()
}

func (s *sharedAccess) warn(ctx context.Context, message string, err error) {
	if s.pm.logger != nil {
		telemetryutil.LogError(ctx, s.pm.logger, logging.LevelWarn, message, err)
	}
}

// start begins a sign-in, or returns the one under way.
func (s *sharedAccess) start(ctx context.Context) (SharedSignIn, error) {
	if !s.atHome() {
		return SharedSignIn{}, errSharedElsewhere
	}
	if !s.tokens.Available() {
		return SharedSignIn{}, errSharedNoVault
	}
	s.mu.Lock()
	if s.attempt != nil {
		defer s.mu.Unlock()
		return s.attempt.view, nil
	}
	s.mu.Unlock()

	begun := s.now()
	reply, err := s.auth.AuthorizeRegistryAccess(ctx, computerName())
	if err != nil {
		var refused *regclient.APIError
		if errors.As(err, &refused) && refused.StatusCode == http.StatusServiceUnavailable {
			return SharedSignIn{}, errSharedOff
		}
		return SharedSignIn{}, errSharedStart
	}
	page, err := approvalPage(s.home, reply.VerificationURI, reply.UserCode)
	if err != nil {
		return SharedSignIn{}, errSharedStart
	}
	expires := begun.Add(time.Duration(reply.ExpiresIn) * time.Second)
	wait, cancel := context.WithDeadline(context.WithoutCancel(ctx), expires)
	attempt := &sharedAttempt{view: SharedSignIn{Code: reply.UserCode, URL: page, ExpiresAt: expires.UTC()}, cancel: cancel}
	s.mu.Lock()
	if s.attempt != nil { // Another window was faster.
		defer s.mu.Unlock()
		cancel()
		return s.attempt.view, nil
	}
	s.attempt, s.message = attempt, ""
	s.mu.Unlock()
	go s.await(wait, attempt, reply.DeviceCode, time.Duration(max(reply.Interval, 1))*time.Second)
	s.changed()
	return attempt.view, nil
}

// await asks until the person has answered, the code ran out or the sign-in was canceled.
func (s *sharedAccess) await(ctx context.Context, attempt *sharedAttempt, deviceCode string, interval time.Duration) {
	defer attempt.cancel()
	const ranOut = "The code ran out. Sign in again to get a new one."
	for {
		pause := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			pause.Stop()
			s.finish(attempt, ranOut)
			return
		case <-pause.C:
		}
		// An answer under way is waited for, also when the sign-in is canceled: it may connect, and is then ended again.
		access, err := s.auth.RedeemRegistryAccess(context.WithoutCancel(ctx), deviceCode)
		var refusal *regclient.DeviceAuthError
		switch {
		case err == nil:
			s.connect(context.WithoutCancel(ctx), attempt, access)
			return
		case !errors.As(err, &refusal), refusal.Code == regclient.AuthPending:
			// Nobody has answered, or the marketplace could not be asked.
		case refusal.Code == regclient.AuthSlowDown:
			interval += sharedPollSlower
		case refusal.Code == regclient.AuthDenied:
			s.finish(attempt, "The sign-in was declined in the browser.")
			return
		case refusal.Code == regclient.AuthInvalidGrant:
			// The code was used, by a request whose answer was lost.
			s.finish(attempt, "The sign-in did not finish. Sign in again.")
			return
		default:
			s.finish(attempt, ranOut)
			return
		}
	}
}

// finish ends an attempt that did not sign anybody in. A canceled one is no longer the current one, and says nothing.
func (s *sharedAccess) finish(attempt *sharedAttempt, message string) {
	s.mu.Lock()
	current := s.attempt == attempt
	if current {
		s.attempt, s.message = nil, message
	}
	s.mu.Unlock()
	if current {
		s.changed()
	}
}

func (s *sharedAccess) isCurrent(attempt *sharedAttempt) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.attempt == attempt
}

func (s *sharedAccess) connect(ctx context.Context, attempt *sharedAttempt, access *regclient.RegistryAccess) {
	ctx, cancel := context.WithTimeout(ctx, registryPromptTimeout)
	defer cancel()
	record := sharedRecord{Account: uuid.NewString(), Username: ""}
	s.keyMu.Lock()
	if !s.isCurrent(attempt) {
		s.keyMu.Unlock()
		s.revoke(ctx, access.AccessToken)
		return
	}
	err := s.tokens.Set(ctx, record.Account, access.RefreshToken)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		err = errRegistryLocked // Nobody answered the keychain's prompt.
	case err != nil:
		err = registryKeychainError(err)
	default:
		err = writeSharedRecord(s.pm.stateRoot, record)
	}
	// Taking the attempt decides: the person may have canceled while the keychain asked them.
	s.mu.Lock()
	canceled := s.attempt != attempt
	if !canceled {
		s.attempt = nil
	}
	previous, used := s.record, s.access
	if err != nil && !canceled {
		s.message = err.Error()
	}
	s.mu.Unlock()
	if err != nil || canceled {
		if saveErr := writeSharedRecord(s.pm.stateRoot, previous); saveErr != nil {
			s.warn(ctx, "could not restore the sign-in to shared plugins", saveErr)
		}
		s.keyMu.Unlock()
		s.changed()
		_ = s.forget(ctx, record.Account, access.AccessToken)
		return
	}
	s.swapLocked(record, access, "")
	s.keyMu.Unlock()
	s.changed()
	if previous.Account != "" {
		_ = s.forget(ctx, previous.Account, used)
	}
	s.readName(ctx, record)
	s.changed()
}

// readName keeps the person's name, which is only shown. Reading it also takes the new tokens into use.
func (s *sharedAccess) readName(ctx context.Context, record sharedRecord) {
	client, _, _ := s.open()
	if client == nil {
		return
	}
	name, err := client.Username(ctx)
	if err != nil {
		return
	}
	s.keyMu.Lock()
	defer s.keyMu.Unlock()
	if s.account() != record.Account {
		return
	}
	record.Username = name
	s.mu.Lock()
	s.record = record
	s.mu.Unlock()
	if err = writeSharedRecord(s.pm.stateRoot, record); err != nil {
		s.warn(ctx, "could not save the sign-in to shared plugins", err)
	}
}

// cancel gives up the sign-in under way.
func (s *sharedAccess) cancel() {
	s.mu.Lock()
	attempt := s.attempt
	s.attempt = nil
	s.mu.Unlock()
	if attempt != nil {
		attempt.cancel()
		s.changed()
	}
}

// signOut always ends the sign-in here, and on the marketplace if that can be reached.
func (s *sharedAccess) signOut(ctx context.Context) {
	s.cancel()
	s.keyMu.Lock()
	s.mu.Lock()
	account, used := s.record.Account, s.access
	s.mu.Unlock()
	if account == "" {
		s.keyMu.Unlock()
		return
	}
	s.signedOutLocked(ctx, "")
	s.keyMu.Unlock()
	s.changed()
	if s.forget(ctx, account, used) {
		return
	}
	s.mu.Lock()
	if s.record.Account == "" && s.attempt == nil {
		s.message = "Signed out here, but the system keychain kept the old sign-in. Disconnect this computer in Connected apps on the marketplace."
	}
	s.mu.Unlock()
	s.changed()
}

// forget deletes the refresh token of a sign-in that is no longer used, and ends its connection with that or with access, which may be empty.
// It reports whether nothing usable is left in the keychain.
func (s *sharedAccess) forget(ctx context.Context, account, access string) bool {
	token, err := s.tokens.Get(keycustody.RegistryReadContext(ctx, s.tokens), account)
	if err != nil {
		token = access
	}
	deleteErr := s.tokens.Delete(ctx, account)
	if deleteErr != nil {
		s.warn(ctx, "could not delete a sign-in from the keychain", deleteErr)
	}
	revoked := token != "" && s.revoke(ctx, token)
	return deleteErr == nil || revoked
}

func (s *sharedAccess) revoke(ctx context.Context, token string) bool {
	// The keychain may have used up the time of its caller.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sharedRequestTimeout)
	defer cancel()
	err := s.auth.RevokeRegistryAccess(ctx, token)
	if err != nil {
		s.warn(ctx, "could not end a sign-in on the marketplace", sharedReadError(err))
	}
	return err == nil
}

var (
	errSharedDenied   = &registryKeyringError{is: errors.New("shared registry denied access"), sentence: "Sign in again to see this plugin."}
	errSharedGone     = &registryKeyringError{is: errors.New("plugin not shared"), sentence: "This plugin is not shared with you."}
	errSharedNoLonger = &registryKeyringError{is: errors.New("shared build not offered"), sentence: "This build is no longer offered. Refresh the list."}
	errSharedFailed   = &registryKeyringError{is: errors.New("shared registry unavailable"), sentence: "Could not reach the marketplace. Try again."}
)

// sharedReadError is registryReadError for the registry of shared plugins, which has no token or address to check in Settings.
func sharedReadError(err error) error {
	var response *regclient.APIError
	switch safe := registryReadError(err); {
	case !errors.As(err, &response):
		if safe == errRegistryRequest { //nolint:errorlint // The one general sentence.
			return errSharedFailed
		}
		return safe
	case response.StatusCode == http.StatusUnauthorized, response.StatusCode == http.StatusForbidden:
		return errSharedDenied
	case response.StatusCode == http.StatusNotFound:
		return errSharedGone
	default:
		return errSharedFailed
	}
}

// sharedDownloadError is sharedReadError for the files of one build. Their server refuses too, so only the clear answers of the marketplace are taken as such.
func sharedDownloadError(err error) error {
	var response *regclient.APIError
	if !errors.As(err, &response) {
		return err // It is about the package, or has words of its own.
	}
	switch response.StatusCode {
	case http.StatusNotFound:
		return errSharedNoLonger
	case http.StatusUnauthorized:
		return errSharedDenied
	default:
		return errSharedFailed
	}
}

// approvalPage is the address where the person approves the code. The marketplace names it, and it must be its own.
func approvalPage(marketplace, address, code string) (string, error) {
	page, err := url.Parse(address)
	if err != nil {
		return "", err
	}
	home, err := url.Parse(marketplace)
	if err != nil {
		return "", err
	}
	if page.Scheme != home.Scheme || page.Hostname() != home.Hostname() || page.User != nil {
		return "", errSharedStart
	}
	page.RawQuery, page.Fragment = url.Values{"code": {code}}.Encode(), ""
	return page.String(), nil
}

// computerName is what tells the person's computers apart in Connected apps.
func computerName() string {
	name, err := os.Hostname()
	if err != nil || net.ParseIP(name) != nil {
		return ""
	}
	name, _, _ = strings.Cut(name, ".")
	return name
}

// readSharedRecord returns the kept sign-in. A file that cannot be read is signed out: signing in writes it again.
func readSharedRecord(root *appstate.ScopedRoot) (sharedRecord, bool) {
	const limit = 4 << 10
	var record sharedRecord
	file, err := root.OpenFile(sharedRegistryFile, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return record, false
	}
	defer file.Close()
	if info, statErr := file.Stat(); statErr != nil || !info.Mode().IsRegular() {
		return record, false
	}
	data, err := io.ReadAll(io.LimitReader(file, limit))
	if err != nil || json.Unmarshal(data, &record) != nil || uuid.Validate(record.Account) != nil {
		return noSharedRecord(), false
	}
	return record, true
}

func writeSharedRecord(root *appstate.ScopedRoot, record sharedRecord) error {
	if record.Account == "" {
		if err := root.Remove(sharedRegistryFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errRegistrySettings
		}
		return nil
	}
	return writeRegistryFile(root, sharedRegistryFile, record)
}
