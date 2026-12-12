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
	primaryMarketplaceID = "marketplace"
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
	errRegistryKey      = errors.New("Enter a 64-character hexadecimal Ed25519 public key, or leave it blank to use Omniview's marketplace keys.")
	errRegistryExists   = errors.New("A registry already uses that URL.")
	errRegistryEdited   = errors.New("The registry changed. Reopen its settings and try again.")
	errRegistryToken    = errors.New("Enter a valid bearer token (up to 2048 characters).")
	errRegistryNoToken  = errors.New("The registry token is missing from the system keychain. Save it again in Settings.")
	errRegistryLocked   = errors.New("The system keychain is locked or denied access. Unlock it and try again.")
	errRegistryNoVault  = errors.New("The system keychain is not available on this host.")
)

// MarketplaceRegistry describes a configured source without returning its token.
// ID survives restarts; Source fences requests to one client and trust policy.
type MarketplaceRegistry struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	PublicKey string `json:"publicKey"`
	HasToken  bool   `json:"hasToken"`
	Builtin   bool   `json:"builtin"`
	Source    string `json:"source"`
}

type marketplaceRegistryConfig struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	PublicKey string `json:"publicKey"`
	HasToken  bool   `json:"hasToken"`
}

func (c marketplaceRegistryConfig) account() string {
	// Both the endpoint and the independently assigned ID must match before
	// a client can retrieve the token, even if the profile's file is edited.
	sum := sha256.Sum256([]byte(c.ID + "\n" + c.URL))
	return hex.EncodeToString(sum[:])
}

type configuredRegistry struct {
	config marketplaceRegistryConfig
	client *registry.Client
}

func (entry configuredRegistry) description() MarketplaceRegistry {
	cfg := entry.config
	source, _ := entry.client.SourceSnapshot()
	return MarketplaceRegistry{
		ID: cfg.ID, Name: cfg.Name, URL: cfg.URL, PublicKey: cfg.PublicKey, HasToken: cfg.HasToken, Builtin: false, Source: source,
	}
}

type marketplaceRegistrySet struct {
	pm     *pluginManager
	tokens keycustody.RegistryTokenStore

	// Never hold the snapshot lock while the keychain may prompt or disk I/O runs.
	editMu  sync.Mutex
	mu      sync.RWMutex
	listed  []configuredRegistry
	loadErr error
}

func newMarketplaceRegistrySet(pm *pluginManager, tokens keycustody.RegistryTokenStore) *marketplaceRegistrySet {
	configs, loadErr := readMarketplaceRegistries(pm.stateRoot)
	s := &marketplaceRegistrySet{
		pm: pm, tokens: tokens, editMu: sync.Mutex{}, mu: sync.RWMutex{}, listed: nil, loadErr: loadErr,
	}
	for _, cfg := range configs {
		s.listed = append(s.listed, s.entry(cfg))
	}
	return s
}

func (s *marketplaceRegistrySet) entry(cfg marketplaceRegistryConfig) configuredRegistry {
	var read func(context.Context) (string, error)
	if cfg.HasToken {
		account := cfg.account()
		read = func(ctx context.Context) (string, error) {
			token, err := s.tokens.Get(keycustody.WithoutPrompts(ctx), account)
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

func (s *marketplaceRegistrySet) snapshot() []configuredRegistry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.listed // Published slices and clients are never mutated.
}

func (s *marketplaceRegistrySet) publish(entries []configuredRegistry) error {
	configs := make([]marketplaceRegistryConfig, len(entries))
	for i, entry := range entries {
		configs[i] = entry.config
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := writeMarketplaceRegistries(s.pm.stateRoot, configs); err != nil {
		return err
	}
	s.listed = entries
	return nil
}

func (s *marketplaceRegistrySet) save(source, name, endpoint, publicKey string) (MarketplaceRegistry, error) {
	cfg, err := marketplaceRegistryOf(name, endpoint, publicKey)
	if err != nil {
		return MarketplaceRegistry{}, err
	}
	s.editMu.Lock()
	defer s.editMu.Unlock()
	if s.loadErr != nil {
		return MarketplaceRegistry{}, s.loadErr
	}
	primary := s.pm.primaryMarketplace()
	if cfg.URL == primary.URL {
		return MarketplaceRegistry{}, errRegistryExists
	}
	current := s.snapshot()
	index := indexOfRegistrySource(current, source)
	if source != "" && index < 0 {
		return MarketplaceRegistry{}, errRegistryEdited
	}
	for i, entry := range current {
		if i != index && entry.config.URL == cfg.URL {
			return MarketplaceRegistry{}, errRegistryExists
		}
	}
	next := slices.Clone(current)
	switch source {
	case "":
		if len(current) >= maxPrivateRegistries {
			return MarketplaceRegistry{}, errRegistryLimit
		}
		cfg.ID = uuid.NewString()
		next = append(next, s.entry(cfg))
		index = len(next) - 1
	default:
		old := current[index].config
		if cfg.URL != old.URL {
			return MarketplaceRegistry{}, errors.New("Add a new registry to use a different URL. Tokens stay with their original registry.") //nolint:revive,staticcheck // Shown as a complete instruction in registry settings.
		}
		cfg.ID, cfg.HasToken = old.ID, old.HasToken
		next[index] = s.entry(cfg)
	}
	return next[index].description(), s.publish(next)
}

func (s *marketplaceRegistrySet) setToken(ctx context.Context, source, value string) error {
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

func (s *marketplaceRegistrySet) remove(ctx context.Context, source string) error {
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

func (s *marketplaceRegistrySet) edited(ctx context.Context, source string) ([]configuredRegistry, int, error) {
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

func (pm *pluginManager) primaryMarketplace() MarketplaceRegistry {
	pm.syncRegistryURL()
	source, endpoint := pm.registryClient.SourceSnapshot()
	return MarketplaceRegistry{
		ID: primaryMarketplaceID, Name: "Omniview Marketplace", URL: marketplaceDisplayURL(endpoint),
		PublicKey: "", HasToken: false, Builtin: true, Source: source,
	}
}

func (pm *pluginManager) marketplaceClientForSource(ctx context.Context, source string) (*registry.Client, MarketplaceRegistry, error) {
	if err := ctx.Err(); err != nil {
		return nil, MarketplaceRegistry{}, err
	}
	primary := pm.primaryMarketplace()
	if source == "" || source == primary.Source {
		return pm.registryClient, primary, nil
	}
	if pm.marketplaceRegistries != nil {
		for _, entry := range pm.marketplaceRegistries.snapshot() {
			if desc := entry.description(); desc.Source == source {
				return entry.client, desc, nil
			}
		}
	}
	return nil, MarketplaceRegistry{}, registry.ErrMarketplaceChanged
}

// lockMarketplaceSource fences durable publication against removing or changing
// the reviewed source. Acquire it before recordsMu and release it before emitting
// events. For the primary source, Developer settings commits publish to the
// provider independently. This applies one coherent provider snapshot at lease
// entry and fences later client reconfiguration, not the provider's disk write.
func (pm *pluginManager) lockMarketplaceSource(ctx context.Context, source string) (func(), error) {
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

	if set := pm.marketplaceRegistries; set != nil {
		set.mu.RLock()
		for _, entry := range set.listed {
			stamp, _ := entry.client.SourceSnapshot()
			if source == stamp {
				return set.mu.RUnlock, nil
			}
		}
		set.mu.RUnlock()
	}
	return nil, registry.ErrMarketplaceChanged
}

func (pm *pluginManager) marketplaceClientForPlugin(ctx context.Context, pluginID string) (*registry.Client, MarketplaceRegistry, error) {
	if err := ctx.Err(); err != nil {
		return nil, MarketplaceRegistry{}, err
	}
	pm.recordsMu.RLock()
	var id, endpoint string
	if record := pm.records[pluginID]; record != nil {
		id, endpoint = record.ArchiveProvenance.RegistryID, record.ArchiveProvenance.RegistryURL
	}
	pm.recordsMu.RUnlock()
	if id == "" || id == primaryMarketplaceID {
		client, primary, err := pm.marketplaceClientForSource(ctx, "")
		if err == nil && id != "" && endpoint != primary.URL {
			return nil, MarketplaceRegistry{}, registry.ErrMarketplaceChanged
		}
		return client, primary, err
	}
	if pm.marketplaceRegistries != nil {
		for _, entry := range pm.marketplaceRegistries.snapshot() {
			if entry.config.ID == id && entry.config.URL == endpoint {
				return entry.client, entry.description(), nil
			}
		}
	}
	return nil, MarketplaceRegistry{}, registry.ErrMarketplaceChanged
}

func marketplaceRegistryOf(name, endpoint, publicKey string) (marketplaceRegistryConfig, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxRegistryName || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
		return marketplaceRegistryConfig{}, errRegistryName
	}
	endpoint, err := normalizeMarketplaceURL(endpoint)
	if err != nil {
		return marketplaceRegistryConfig{}, err
	}
	publicKey = strings.ToLower(strings.TrimSpace(publicKey))
	if publicKey != "" {
		if decoded, decodeErr := hex.DecodeString(publicKey); decodeErr != nil || len(decoded) != ed25519.PublicKeySize {
			return marketplaceRegistryConfig{}, errRegistryKey
		}
	}
	return marketplaceRegistryConfig{ID: "", Name: name, URL: endpoint, PublicKey: publicKey, HasToken: false}, nil
}

func normalizeMarketplaceURL(endpoint string) (string, error) {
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
	port, err := normalizeMarketplacePort(u)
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

func normalizeMarketplacePort(u *url.URL) (string, error) {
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

func marketplaceDisplayURL(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || (u.Scheme != registryHTTPS && u.Scheme != registryHTTP) {
		return ""
	}
	u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""
	display := u.String()
	if normalized, normalizeErr := normalizeMarketplaceURL(display); normalizeErr == nil {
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

func registryKeychainError(err error) error {
	switch {
	case errors.Is(err, keycustody.ErrNoKey):
		return errRegistryNoToken
	case errors.Is(err, keycustody.ErrLocked):
		return errRegistryLocked
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	default:
		return errRegistryNoVault
	}
}

func readMarketplaceRegistries(root *appstate.ScopedRoot) ([]marketplaceRegistryConfig, error) {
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
	var configs []marketplaceRegistryConfig
	if json.Unmarshal(data, &configs) != nil || len(configs) > maxPrivateRegistries {
		return nil, errRegistrySettings
	}
	ids, endpoints := make(map[string]bool, len(configs)), make(map[string]bool, len(configs))
	for _, cfg := range configs {
		fields, fieldErr := marketplaceRegistryOf(cfg.Name, cfg.URL, cfg.PublicKey)
		if fieldErr != nil || fields.Name != cfg.Name || fields.URL != cfg.URL || fields.PublicKey != cfg.PublicKey ||
			uuid.Validate(cfg.ID) != nil || ids[cfg.ID] || endpoints[cfg.URL] {
			return nil, errRegistrySettings
		}
		ids[cfg.ID], endpoints[cfg.URL] = true, true
	}
	return configs, nil
}

func writeMarketplaceRegistries(root *appstate.ScopedRoot, configs []marketplaceRegistryConfig) error {
	data, err := json.Marshal(configs)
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
	if err = root.Rename(name, registrySettingsFile); err != nil {
		return errRegistrySettings
	}
	name = ""
	return nil
}
