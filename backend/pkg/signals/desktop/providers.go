package desktop

import "context"

// FixedConnection is a connection of a plugin that the host fixes: the plugin has no resource connections, so that no
// other list holds it.
type FixedConnection struct {
	ID   string `json:"connection"`
	Name string `json:"name"`
}

// ProviderAnswer is a plugin that serves signals.
type ProviderAnswer struct {
	PluginID string `json:"pluginId"`
	Name     string `json:"name"`
	// Connections are those that the host fixes, and empty for a plugin whose connections are listed as its resources'.
	Connections []FixedConnection `json:"connections"`
}

// ProvidersAnswer is the plugins that serve signals, in the order of their ids.
type ProvidersAnswer struct {
	Providers []ProviderAnswer `json:"providers"`
}

// Providers answers the plugins that serve signals and the connections that the host fixes for them.
func (s *Service) Providers(ctx context.Context) (*ProvidersAnswer, error) {
	if _, err := s.window(ctx); err != nil {
		return nil, err
	}
	out := &ProvidersAnswer{Providers: []ProviderAnswer{}}
	if s.config.Providers != nil {
		listed, err := s.config.Providers()
		if err != nil {
			return nil, err
		}
		out.Providers = append(out.Providers, listed...)
	}
	return out, nil
}
