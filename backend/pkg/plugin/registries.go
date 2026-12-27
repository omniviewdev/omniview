package plugin

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/keycustody"
)

const (
	// primaryRegistryID is the id of the built-in registry. A plugin installed from it records this id in its provenance.
	primaryRegistryID    = "registry"
	registrySettingsFile = "plugin-registries.json"
	maxPrivateRegistries = 16
	maxRegistryFileBytes = 64 << 10
	maxRegistryName      = 80
	maxRegistryURL       = 1024
	registryHTTP         = "http"
	registryHTTPS        = "https"
	httpDefaultPort      = 80
	httpsDefaultPort     = 443
)

//nolint:revive,staticcheck // These errors are complete sentences shown in registry settings.
var (
	errRegistrySettings = errors.New("Could not read or save the plugin registry settings.")
	errRegistryLimit    = errors.New("Remove a registry before adding another one (maximum 16).")
	errRegistryName     = errors.New("Enter a registry name of 1 to 80 characters.")
	errRegistryURL      = errors.New("Enter an HTTPS registry URL without credentials, a query, or a fragment. HTTP is allowed only on loopback IP addresses.")
	errRegistryKey      = errors.New("Enter a 64-character hexadecimal Ed25519 public key, or leave it blank to use Omniview's registry keys.")
	errRegistryExists   = errors.New("A registry already uses that URL.")
	errRegistryEdited   = errors.New("The registry changed. Reopen its settings and try again.")
	errRegistryToken    = errors.New("Enter a valid bearer token (up to 2048 characters).")
	errRegistryNoToken  = errors.New("The registry token is missing from the system keychain. Save it again in Settings.")
	errRegistryLocked   = errors.New("The system keychain is locked or denied access. Unlock it and try again.")
	errRegistryNoVault  = errors.New("The system keychain is not available on this host.")
	errRegistryDamaged  = errors.New("The registry token in the system keychain is not one that Omniview saved. Save it again in Settings.")
	errRegistryRequest  = errors.New("The registry request failed. Check the registry URL and try again.")
	errRegistrySlow     = &registryKeyringError{is: context.DeadlineExceeded, sentence: "The registry did not answer in time. Try again."}
)

// Registry describes a configured source without returning its token.
// ID survives restarts; Source fences requests to one client and trust policy.
type Registry struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	PublicKey string `json:"publicKey"`
	HasToken  bool   `json:"hasToken"`
	Builtin   bool   `json:"builtin"`
	Source    string `json:"source"`
}

type registryConfig struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	PublicKey string `json:"publicKey"`
	HasToken  bool   `json:"hasToken"`
}

func (c registryConfig) account() string {
	// Both the endpoint and the independently assigned ID must match before
	// a client can retrieve the token, even if the profile's file is edited.
	sum := sha256.Sum256([]byte(c.ID + "\n" + c.URL))
	return hex.EncodeToString(sum[:])
}

type configuredRegistry struct {
	config registryConfig
	client *registry.Client
}

func (entry configuredRegistry) description() Registry {
	cfg := entry.config
	source, _ := entry.client.SourceSnapshot()
	return Registry{
		ID: cfg.ID, Name: cfg.Name, URL: cfg.URL, PublicKey: cfg.PublicKey, HasToken: cfg.HasToken, Builtin: false, Source: source,
	}
}

type registrySet struct {
	pm     *pluginManager
	tokens keycustody.RegistryTokenStore
	shared *sharedAccess

	// Never hold the snapshot lock while the keychain may prompt or disk I/O runs.
	editMu  sync.Mutex
	mu      sync.RWMutex
	listed  []configuredRegistry
	loadErr error
}

func newRegistrySet(pm *pluginManager, tokens keycustody.RegistryTokenStore) *registrySet {
	configs, loadErr := readRegistries(pm.stateRoot)
	s := &registrySet{
		pm: pm, tokens: tokens, shared: nil, editMu: sync.Mutex{}, mu: sync.RWMutex{}, listed: nil, loadErr: loadErr,
	}
	s.shared = newSharedAccess(pm, tokens, sharedRegistryHome, func() { pm.emitter.Emit(EventRegistriesChanged, nil) })
	for _, cfg := range configs {
		s.listed = append(s.listed, s.entry(cfg))
	}
	return s
}

func (s *registrySet) entry(cfg registryConfig) configuredRegistry {
	var read func(context.Context) (string, error)
	if cfg.HasToken {
		account := cfg.account()
		read = func(ctx context.Context) (string, error) {
			token, err := s.tokens.Get(keycustody.RegistryReadContext(ctx, s.tokens), account)
			if err != nil {
				return "", registryKeychainError(err)
			}
			if !validRegistryToken(token) {
				return "", errRegistryToken
			}
			return token, nil
		}
	}
	client := registry.NewPrivateClient(cfg.URL, cfg.PublicKey, read).
		WithHostReleaseChannel(s.pm.registryClient.HostReleaseChannel())
	if s.pm.logger != nil {
		client.WithLogger(s.pm.logger.Named("registry"))
	}
	return configuredRegistry{config: cfg, client: client}
}

func (s *registrySet) snapshot() []configuredRegistry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.listed // Published slices and clients are never mutated.
}

func (s *registrySet) publish(entries []configuredRegistry) error {
	configs := make([]registryConfig, len(entries))
	for i, entry := range entries {
		configs[i] = entry.config
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := writeRegistries(s.pm.stateRoot, configs); err != nil {
		return err
	}
	s.listed = entries
	return nil
}

func (s *registrySet) save(source, name, endpoint, publicKey string) (Registry, error) {
	cfg, err := registryConfigOf(name, endpoint, publicKey)
	if err != nil {
		return Registry{}, err
	}
	s.editMu.Lock()
	defer s.editMu.Unlock()
	if s.loadErr != nil {
		return Registry{}, s.loadErr
	}
	primary := s.pm.primaryRegistry()
	if cfg.URL == primary.URL {
		return Registry{}, errRegistryExists
	}
	current := s.snapshot()
	index := indexOfRegistrySource(current, source)
	if source != "" && index < 0 {
		return Registry{}, errRegistryEdited
	}
	for i, entry := range current {
		if i != index && entry.config.URL == cfg.URL {
			return Registry{}, errRegistryExists
		}
	}
	next := slices.Clone(current)
	switch source {
	case "":
		if len(current) >= maxPrivateRegistries {
			return Registry{}, errRegistryLimit
		}
		cfg.ID = uuid.NewString()
		next = append(next, s.entry(cfg))
		index = len(next) - 1
	default:
		old := current[index].config
		if cfg.URL != old.URL {
			return Registry{}, errors.New("Add a new registry to use a different URL. Tokens stay with their original registry.") //nolint:revive,staticcheck // Shown as a complete instruction in registry settings.
		}
		cfg.ID, cfg.HasToken = old.ID, old.HasToken
		next[index] = s.entry(cfg)
	}
	return next[index].description(), s.publish(next)
}

func (s *registrySet) setToken(ctx context.Context, source, value string) error {
	if value != "" && !validRegistryToken(value) {
		return errRegistryToken
	}
	s.editMu.Lock()
	defer s.editMu.Unlock()
	current, index, err := s.edited(ctx, source)
	if err != nil {
		return err
	}
	cfg := current[index].config
	account := cfg.account()
	if value == "" {
		if !cfg.HasToken {
			return nil
		}
		if err = s.tokens.Delete(ctx, account); err != nil {
			return registryKeychainError(err)
		}
	} else if err = s.tokens.Set(ctx, account, value); err != nil {
		return registryKeychainError(err)
	}

	wasStored := cfg.HasToken
	cfg.HasToken = value != ""
	next := slices.Clone(current)
	next[index] = s.entry(cfg)
	if wasStored == cfg.HasToken {
		// A token rotation changes the request epoch, not the persisted settings.
		s.mu.Lock()
		s.listed = next
		s.mu.Unlock()
		return nil
	}
	if err = s.publish(next); err != nil {
		if cfg.HasToken {
			// No configuration points to this newly created token.
			_ = s.tokens.Delete(ctx, account)
		}
		return err
	}
	return nil
}

func (s *registrySet) remove(ctx context.Context, source string) error {
	s.editMu.Lock()
	defer s.editMu.Unlock()
	current, index, err := s.edited(ctx, source)
	if err != nil {
		return err
	}
	cfg := current[index].config
	if cfg.HasToken {
		if err = s.tokens.Delete(ctx, cfg.account()); err != nil {
			return registryKeychainError(err)
		}
	}
	return s.publish(slices.Delete(slices.Clone(current), index, index+1))
}

func (s *registrySet) edited(ctx context.Context, source string) ([]configuredRegistry, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if s.loadErr != nil {
		return nil, 0, s.loadErr
	}
	entries := s.snapshot()
	index := indexOfRegistrySource(entries, source)
	if index < 0 {
		return nil, 0, errRegistryEdited
	}
	return entries, index, nil
}

func indexOfRegistrySource(entries []configuredRegistry, source string) int {
	return slices.IndexFunc(entries, func(entry configuredRegistry) bool {
		current, _ := entry.client.SourceSnapshot()
		return current == source
	})
}

// askForToken reads the token of the client before any request is made, where a person may be asked for it: the prompt has a
// time of its own (registryPromptTimeout), and that of the request does not begin until it is answered.
func (pm *pluginManager) askForToken(ctx context.Context, client *registry.Client) error {
	if pm.registries == nil || !keycustody.PromptsAllowed(keycustody.RegistryReadContext(ctx, pm.registries.tokens)) {
		return nil
	}
	prompt, cancel := context.WithTimeout(ctx, registryPromptTimeout)
	defer cancel()
	err := client.ReadTokenAhead(prompt)
	if err != nil && prompt.Err() != nil && ctx.Err() == nil {
		return errRegistryLocked // Nobody answered the keyring's prompt.
	}
	return err
}

func (pm *pluginManager) primaryRegistry() Registry {
	pm.syncRegistryURL()
	source, endpoint := pm.registryClient.SourceSnapshot()
	return Registry{
		ID: primaryRegistryID, Name: "Omniview Registry", URL: registryDisplayURL(endpoint),
		PublicKey: "", HasToken: false, Builtin: true, Source: source,
	}
}

func (pm *pluginManager) registryClientForSource(ctx context.Context, source string) (*registry.Client, Registry, error) {
	if err := ctx.Err(); err != nil {
		return nil, Registry{}, err
	}
	primary := pm.primaryRegistry()
	if source == "" || source == primary.Source {
		return pm.registryClient, primary, nil
	}
	if pm.registries != nil {
		for _, entry := range pm.registries.snapshot() {
			if desc := entry.description(); desc.Source == source {
				return entry.client, desc, nil
			}
		}
		if client, desc, home := pm.registries.shared.open(); home && client != nil && desc.Source == source {
			return client, desc, nil
		}
	}
	return nil, Registry{}, registry.ErrRegistryChanged
}

// lockRegistrySource fences durable publication against removing or changing
// the reviewed source. Acquire it before recordsMu and release it before emitting
// events. For the primary source, Developer settings commits publish to the
// provider independently. This applies one coherent provider snapshot at lease
// entry and fences later client reconfiguration, not the provider's disk write.
func (pm *pluginManager) lockRegistrySource(ctx context.Context, source string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	pm.registrySettingsMu.Lock()
	pm.syncRegistryURLLocked()
	current, _ := pm.registryClient.SourceSnapshot()
	if source == current {
		return pm.registrySettingsMu.Unlock, nil
	}
	pm.registrySettingsMu.Unlock()

	if set := pm.registries; set != nil {
		set.mu.RLock()
		for _, entry := range set.listed {
			stamp, _ := entry.client.SourceSnapshot()
			if source == stamp {
				return set.mu.RUnlock, nil
			}
		}
		set.mu.RUnlock()
		if set.shared.atHome() {
			set.shared.clientMu.RLock()
			if client := set.shared.client; client != nil {
				if stamp, _ := client.SourceSnapshot(); source == stamp {
					return set.shared.clientMu.RUnlock, nil
				}
			}
			set.shared.clientMu.RUnlock()
		}
	}
	return nil, registry.ErrRegistryChanged
}

func (pm *pluginManager) registryClientForPlugin(ctx context.Context, pluginID string) (*registry.Client, Registry, error) {
	if err := ctx.Err(); err != nil {
		return nil, Registry{}, err
	}
	pm.recordsMu.RLock()
	var id, endpoint string
	if record := pm.records[pluginID]; record != nil {
		id, endpoint = record.ArchiveProvenance.RegistryID, record.ArchiveProvenance.RegistryURL
	}
	pm.recordsMu.RUnlock()
	if id == "" || id == primaryRegistryID {
		client, primary, err := pm.registryClientForSource(ctx, "")
		if err == nil && id != "" && endpoint != primary.URL {
			return nil, Registry{}, registry.ErrRegistryChanged
		}
		return client, primary, err
	}
	if pm.registries != nil {
		if id == sharedRegistryID {
			client, desc, home := pm.registries.shared.open()
			switch {
			case !home || desc.URL != endpoint:
				return nil, Registry{}, registry.ErrRegistryChanged
			case client == nil:
				return nil, desc, errSharedSignedOut
			}
			return client, desc, nil
		}
		for _, entry := range pm.registries.snapshot() {
			if entry.config.ID == id && entry.config.URL == endpoint {
				return entry.client, entry.description(), nil
			}
		}
	}
	return nil, Registry{}, registry.ErrRegistryChanged
}

func registryConfigOf(name, endpoint, publicKey string) (registryConfig, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxRegistryName || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
		return registryConfig{}, errRegistryName
	}
	endpoint, err := normalizeRegistryURL(endpoint)
	if err != nil {
		return registryConfig{}, err
	}
	publicKey = strings.ToLower(strings.TrimSpace(publicKey))
	if publicKey != "" {
		if decoded, decodeErr := hex.DecodeString(publicKey); decodeErr != nil || len(decoded) != ed25519.PublicKeySize {
			return registryConfig{}, errRegistryKey
		}
	}
	return registryConfig{ID: "", Name: name, URL: endpoint, PublicKey: publicKey, HasToken: false}, nil
}

func normalizeRegistryURL(endpoint string) (string, error) {
	endpoint = strings.TrimSpace(endpoint)
	if len(endpoint) > maxRegistryURL || strings.ContainsAny(endpoint, "#?\\") {
		return "", errRegistryURL
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Opaque != "" || u.User != nil || u.Hostname() == "" || u.RawPath != "" ||
		(u.Scheme != registryHTTPS && u.Scheme != registryHTTP) ||
		strings.ContainsFunc(u.Host, func(r rune) bool { return r <= ' ' || r >= unicode.MaxASCII }) {
		return "", errRegistryURL
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme == registryHTTP && !loopbackRegistryHost(host) {
		return "", errRegistryURL
	}
	port, err := normalizeRegistryPort(u)
	if err != nil {
		return "", err
	}
	switch {
	case port != "":
		u.Host = net.JoinHostPort(host, port)
	case strings.Contains(host, ":"):
		u.Host = "[" + host + "]"
	default:
		u.Host = host
	}
	u.Path = strings.TrimRight(u.Path, "/")
	if u.Path != "" && (path.Clean(u.Path) != u.Path || strings.ContainsFunc(u.Path, func(r rune) bool { return r == '\\' || unicode.IsControl(r) })) {
		return "", errRegistryURL
	}
	normalized := u.String()
	if len(normalized) > maxRegistryURL {
		return "", errRegistryURL
	}
	return normalized, nil
}

func loopbackRegistryHost(host string) bool {
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Zone() == "" && ip.Unmap().IsLoopback()
}

func normalizeRegistryPort(u *url.URL) (string, error) {
	port := u.Port()
	if port == "" {
		if strings.HasSuffix(u.Host, ":") {
			return "", errRegistryURL
		}
		return "", nil
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 {
		return "", errRegistryURL
	}
	if (u.Scheme == registryHTTPS && number == httpsDefaultPort) || (u.Scheme == registryHTTP && number == httpDefaultPort) {
		return "", nil
	}
	return strconv.FormatUint(number, 10), nil
}

func registryDisplayURL(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || (u.Scheme != registryHTTPS && u.Scheme != registryHTTP) {
		return ""
	}
	u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""
	display := u.String()
	if normalized, normalizeErr := normalizeRegistryURL(display); normalizeErr == nil {
		return normalized
	}
	return display
}

func validRegistryToken(token string) bool {
	return len(token) > 0 && len(token) <= keycustody.MaxRegistryTokenSize && !strings.ContainsFunc(token, func(r rune) bool {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9', strings.ContainsRune("-._~+/=", r):
			return false
		default:
			return true
		}
	})
}

// registryKeyringError is a failure of the keystore that has words of its own for what is missing, which are shown in place of
// the general ones. It is still the failure that the registry code tells apart.
type registryKeyringError struct {
	is       error
	sentence string
}

func (e *registryKeyringError) Error() string { return e.sentence }

func (e *registryKeyringError) Unwrap() error { return e.is }

// inKeystoreWords is general, in the words of the keystore where it has some for err.
func inKeystoreWords(general, err error) error {
	if sentence := keycustody.Advice(err); sentence != "" {
		return &registryKeyringError{is: general, sentence: sentence}
	}
	return general
}

func registryKeychainError(err error) error {
	switch {
	case errors.Is(err, keycustody.ErrNoKey):
		return errRegistryNoToken
	case errors.Is(err, keycustody.ErrDamaged):
		return errRegistryDamaged
	case errors.Is(err, keycustody.ErrLocked):
		return inKeystoreWords(errRegistryLocked, err)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	default:
		return inKeystoreWords(errRegistryNoVault, err)
	}
}

func readRegistries(root *appstate.ScopedRoot) ([]registryConfig, error) {
	file, err := root.OpenFile(registrySettingsFile, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errRegistrySettings
	}
	defer file.Close()
	if info, statErr := file.Stat(); statErr != nil || !info.Mode().IsRegular() || info.Size() > maxRegistryFileBytes {
		return nil, errRegistrySettings
	}
	data, err := io.ReadAll(io.LimitReader(file, maxRegistryFileBytes+1))
	if err != nil || len(data) > maxRegistryFileBytes {
		return nil, errRegistrySettings
	}
	var configs []registryConfig
	if json.Unmarshal(data, &configs) != nil || len(configs) > maxPrivateRegistries {
		return nil, errRegistrySettings
	}
	ids, endpoints := make(map[string]bool, len(configs)), make(map[string]bool, len(configs))
	for _, cfg := range configs {
		fields, fieldErr := registryConfigOf(cfg.Name, cfg.URL, cfg.PublicKey)
		if fieldErr != nil || fields.Name != cfg.Name || fields.URL != cfg.URL || fields.PublicKey != cfg.PublicKey ||
			uuid.Validate(cfg.ID) != nil || ids[cfg.ID] || endpoints[cfg.URL] {
			return nil, errRegistrySettings
		}
		ids[cfg.ID], endpoints[cfg.URL] = true, true
	}
	return configs, nil
}

func writeRegistries(root *appstate.ScopedRoot, configs []registryConfig) error {
	return writeRegistryFile(root, registrySettingsFile, configs)
}

func writeRegistryFile(root *appstate.ScopedRoot, target string, content any) error {
	data, err := json.Marshal(content)
	if err != nil {
		return errRegistrySettings
	}
	name := ".plugin-registries-" + uuid.NewString()
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, privateProfileFileMode)
	if err != nil {
		return errRegistrySettings
	}
	defer func() {
		if name != "" {
			_ = root.Remove(name) // Best-effort removal of an unpublished stage.
		}
	}()
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err != nil || closeErr != nil {
		return errRegistrySettings
	}
	if err = root.Rename(name, target); err != nil {
		return errRegistrySettings
	}
	name = ""
	return nil
}
