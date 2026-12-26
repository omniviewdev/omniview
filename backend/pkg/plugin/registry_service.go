package plugin

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	"github.com/omniviewdev/omniview/internal/keycustody"
	regclient "github.com/omniviewdev/registry"
)

const EventRegistriesChanged = "plugin/registries_changed"

const registryPromptTimeout = 2 * time.Minute

func registryPromptContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), registryPromptTimeout)
}

// RegistryService is the host-only Settings and private registry binding.
type RegistryService struct {
	set       *registrySet
	authorize func(context.Context) bool
}

func NewRegistryService(manager Manager, authorize func(context.Context) bool) *RegistryService {
	pm, ok := manager.(*pluginManager)
	if !ok {
		panic("private registries require the host plugin manager")
	}
	set := newRegistrySet(pm, keycustody.NewRegistryTokenStore())
	pm.registries = set
	return &RegistryService{set: set, authorize: authorize}
}

type RegistryList struct {
	Registries     []Registry `json:"registries"`
	CanStoreTokens bool       `json:"canStoreTokens"`
}

func (s *RegistryService) permitted(ctx context.Context) error {
	if !s.authorize(ctx) {
		return errors.New("Only the local Omniview window can access private registries.") //nolint:revive,staticcheck // Shown directly to the caller.
	}
	return ctx.Err()
}

func (s *RegistryService) ListRegistries(ctx context.Context) (RegistryList, error) {
	if err := s.permitted(ctx); err != nil {
		return RegistryList{}, err
	}
	if err := s.set.loadErr; err != nil {
		return RegistryList{}, err
	}
	entries := s.set.snapshot()
	list := RegistryList{
		Registries: make([]Registry, 1, len(entries)+1), CanStoreTokens: s.set.tokens.Available(),
	}
	list.Registries[0] = s.set.pm.primaryRegistry()
	for _, entry := range entries {
		list.Registries = append(list.Registries, entry.description())
	}
	return list, nil
}

// SaveRegistry adds a new registry with an empty source, or edits the current source.
func (s *RegistryService) SaveRegistry(ctx context.Context, source, name, endpoint, publicKey string) error {
	if err := s.permitted(ctx); err != nil {
		return err
	}
	if _, err := s.set.save(source, name, endpoint, publicKey); err != nil {
		return err
	}
	s.changed()
	return nil
}

// SetRegistryToken adds or replaces a token; an empty token removes it.
func (s *RegistryService) SetRegistryToken(ctx context.Context, source, token string) error {
	if err := s.permitted(ctx); err != nil {
		return err
	}
	// Once an explicitly requested keychain operation begins, finish the state
	// transition even if the Settings document closes while the keychain asks.
	prompt, cancel := registryPromptContext(ctx)
	defer cancel()
	if err := s.set.setToken(prompt, source, token); err != nil {
		return err
	}
	s.changed()
	return nil
}

func (s *RegistryService) RemoveRegistry(ctx context.Context, source string) error {
	if err := s.permitted(ctx); err != nil {
		return err
	}
	prompt, cancel := registryPromptContext(ctx)
	defer cancel()
	if err := s.set.remove(prompt, source); err != nil {
		return err
	}
	s.changed()
	return nil
}

func (s *RegistryService) changed() {
	s.set.pm.emitter.Emit(EventRegistriesChanged, nil)
}

// client is the client of the source for a read that the window asks for, and the context of that read: it is a person's.
func (s *RegistryService) client(ctx context.Context, source string) (*registry.Client, context.Context, error) {
	if err := s.permitted(ctx); err != nil {
		return nil, ctx, err
	}
	if source == "" {
		return nil, ctx, registry.ErrRegistryChanged
	}
	client, _, err := s.set.pm.registryClientForSource(ctx, source)
	if err != nil {
		return nil, ctx, err
	}
	person := keycustody.ByAPerson().Context(ctx)
	if err = s.set.pm.askForToken(person, client); err != nil {
		return nil, ctx, registryReadError(err)
	}
	return client, person, nil
}

// Registry and HTTP client errors can include response bodies or signed URLs.
func registryReadError(err error) error {
	if err == nil {
		return nil
	}
	var keyring *registryKeyringError
	if errors.As(err, &keyring) {
		return keyring // A fixed sentence of the keystore.
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errRegistrySlow
	}
	for _, safe := range []error{
		context.Canceled, errRegistryNoToken, errRegistryLocked, errRegistryNoVault, errRegistryDamaged,
		errRegistryToken,
	} {
		if errors.Is(err, safe) {
			return safe
		}
	}
	var response *regclient.APIError
	if errors.As(err, &response) {
		switch response.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return errors.New("The registry denied access. Check its token in Settings.") //nolint:revive,staticcheck // Safe registry guidance displayed verbatim.
		case http.StatusNotFound:
			return errors.New("The registry did not find this package.") //nolint:revive,staticcheck // Safe registry guidance displayed verbatim.
		}
	}
	return errors.New("The registry request failed. Check the registry URL and try again.") //nolint:revive,staticcheck // Safe registry guidance displayed verbatim.
}

func (s *RegistryService) ListRegistryPlugins(ctx context.Context, source string) ([]registry.AvailablePlugin, error) {
	client, ctx, err := s.client(ctx, source)
	if err != nil {
		return nil, err
	}
	plugins, err := client.ListPlugins(ctx)
	// "Official" is Omniview's word: a registry that a person added cannot say it of its own plugins.
	if client != s.set.pm.registryClient {
		for i := range plugins {
			plugins[i].Official = false
		}
	}
	return plugins, registryReadError(err)
}

func (s *RegistryService) GetRegistryReleaseHistory(ctx context.Context, source, pluginID, channel string, page int) (RegistryReleaseHistory, error) {
	client, ctx, err := s.client(ctx, source)
	if err != nil {
		return RegistryReleaseHistory{}, err
	}
	history, err := s.set.pm.registryReleaseHistory(ctx, client, pluginID, channel, page)
	return history, registryReadError(err)
}

func (s *RegistryService) ListRegistryChannels(ctx context.Context, source, pluginID string) ([]string, error) {
	client, ctx, err := s.client(ctx, source)
	if err != nil {
		return nil, err
	}
	channels, err := client.ListChannels(ctx, pluginID)
	if err != nil {
		return nil, registryReadError(err)
	}
	active := make([]string, 0, len(channels))
	for _, channel := range channels {
		if channel.Status == "active" {
			active = append(active, channel.Channel)
		}
	}
	return active, nil
}

func (s *RegistryService) GetRegistryReadme(ctx context.Context, source, pluginID string) (string, error) {
	client, ctx, err := s.client(ctx, source)
	if err != nil {
		return "", err
	}
	readme, err := client.GetPluginReadme(ctx, pluginID)
	return readme, registryReadError(err)
}

func (s *RegistryService) GetRegistryReviews(ctx context.Context, source, pluginID string, page int) ([]registry.Review, error) {
	client, ctx, err := s.client(ctx, source)
	if err != nil {
		return nil, err
	}
	reviews, err := client.GetPluginReviews(ctx, pluginID, page)
	return reviews, registryReadError(err)
}
