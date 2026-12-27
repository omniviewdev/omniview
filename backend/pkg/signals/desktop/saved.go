package desktop

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
)

const (
	sentenceNamesTooLong = "The names of these connections, or the values, are too long to show whole in a question, so nothing was bound."
	sentenceNoSignals    = "This connection's plugin serves no signals, so sharing its names with another plugin would do nothing."
)

// SavedConnection is a connection of a plugin.
type SavedConnection struct {
	PluginID   string `json:"pluginId"`
	Connection string `json:"connection"`
}

// SavedBinding is a provider's connection that is bound to the connection that was asked about.
type SavedBinding struct {
	Provider   SavedConnection `json:"provider"`
	Datasource string          `json:"datasource"`
	// Values are what the person gave for the inputs of recipes.
	Values []hub.BindingValue `json:"values"`
}

// BindingsAnswer is the bindings of a connection.
type BindingsAnswer struct {
	Bindings []SavedBinding `json:"bindings"`
}

type aboutRequest struct {
	About connectionRequest `json:"about"`
}

type bindingRequest struct {
	About      connectionRequest `json:"about"`
	Provider   connectionRequest `json:"provider"`
	Datasource string            `json:"datasource"`
	// Values are of AddBinding alone, as Front is: the press of a tick of the host's own form.
	Values []hub.BindingValue `json:"values"`
	Front  bool               `json:"front"`
}

type preferenceRequest struct {
	About  connectionRequest `json:"about"`
	Signal string            `json:"signal"`
	// Source is a connection, or null to remove the choice. It is kept as it was written, so that a member that is absent is not taken for null.
	Source     json.RawMessage `json:"source"`
	Datasource string          `json:"datasource"`
}

func (c connectionRequest) key() access.Key {
	return access.Key{Plugin: c.PluginID, Connection: c.Connection}
}

func (b bindingRequest) binding() hub.Binding {
	return hub.Binding{Subject: b.About.key(), Provider: b.Provider.key(), Datasource: b.Datasource, Values: b.Values}
}

// admitted admits the window that calls, and then reads its request.
func (s *Service) admitted(ctx context.Context, request string, out any) (invocation.Principal, error) {
	caller, err := s.window(ctx)
	if err != nil {
		return caller, err
	}
	return caller, decode(request, out)
}

// ListBindings answers the bindings of a connection's resources.
func (s *Service) ListBindings(ctx context.Context, request string) (*BindingsAnswer, error) {
	var in aboutRequest
	caller, err := s.admitted(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	bindings, err := s.config.Hub.ListBindings(caller, in.About.key())
	if err != nil {
		return nil, appError(err)
	}
	out := &BindingsAnswer{Bindings: make([]SavedBinding, 0, len(bindings))}
	for _, b := range bindings {
		out.Bindings = append(out.Bindings, SavedBinding{
			Provider: SavedConnection{PluginID: b.Provider.Plugin, Connection: b.Provider.Connection}, Datasource: b.Datasource,
			Values: append([]hub.BindingValue{}, b.Values...),
		})
	}
	return out, nil
}

// AddBinding lets another plugin be told of a connection's resources, after a person has allowed it.
func (s *Service) AddBinding(ctx context.Context, request string) error {
	var in bindingRequest
	caller, err := s.admitted(ctx, request, &in)
	if err != nil {
		return err
	}
	if s.config.Names == nil {
		return classError(hub.ClassUnsupported)
	}
	err = s.config.Hub.AddBinding(ctx, caller, hub.BindCall{
		Binding: in.binding(), Front: s.front(ctx, caller, in.Front),
		Names: func(key access.Key) (string, string, error) {
			return s.config.Names(ctx, key.Plugin, key.Connection)
		},
		Current: func() error {
			if !s.config.Windows.CallerCurrent(ctx, caller) {
				return classError(hub.ClassUnavailable)
			}
			return nil
		},
	})
	switch {
	case err == nil:
		return nil
	case errors.Is(err, hub.ErrQuestionTooLong):
		return sessionError(hub.ClassTooLarge, sentenceNamesTooLong)
	case errors.Is(err, hub.ErrNoSignals):
		return sessionError(hub.ClassUnsupported, sentenceNoSignals)
	}
	return datasourceError(err)
}

// RemoveBinding removes a binding, which stops at once.
func (s *Service) RemoveBinding(ctx context.Context, request string) error {
	var in bindingRequest
	caller, err := s.admitted(ctx, request, &in)
	if err != nil {
		return err
	}
	if err = s.config.Hub.RemoveBinding(ctx, caller, in.binding()); err != nil {
		return appError(err)
	}
	return nil
}

// SubjectBinding is a saved binding with the connection whose resources it names.
type SubjectBinding struct {
	About      SavedConnection `json:"about"`
	Provider   SavedConnection `json:"provider"`
	Datasource string          `json:"datasource"`
	// Values are what the person gave for the inputs of recipes.
	Values []hub.BindingValue `json:"values"`
}

// SubjectPreference is a saved preference with the connection it is of.
type SubjectPreference struct {
	About      SavedConnection `json:"about"`
	Signal     string          `json:"signal"`
	Source     SavedConnection `json:"source"`
	Datasource string          `json:"datasource"`
}

// SavedAnswer is what is saved of every connection.
type SavedAnswer struct {
	Bindings    []SubjectBinding    `json:"bindings"`
	Preferences []SubjectPreference `json:"preferences"`
}

func savedConnection(key access.Key) SavedConnection {
	return SavedConnection{PluginID: key.Plugin, Connection: key.Connection}
}

// ListSaved answers the bindings and preferences of every connection at once, from the host's own store.
func (s *Service) ListSaved(ctx context.Context) (*SavedAnswer, error) {
	caller, err := s.window(ctx)
	if err != nil {
		return nil, err
	}
	bindings, preferences, err := s.config.Hub.ListSaved(caller)
	if err != nil {
		return nil, appError(err)
	}
	out := &SavedAnswer{Bindings: make([]SubjectBinding, 0, len(bindings)), Preferences: make([]SubjectPreference, 0, len(preferences))}
	for _, b := range bindings {
		out.Bindings = append(out.Bindings, SubjectBinding{
			About: savedConnection(b.Subject), Provider: savedConnection(b.Provider), Datasource: b.Datasource,
			Values: append([]hub.BindingValue{}, b.Values...),
		})
	}
	for _, p := range preferences {
		out.Preferences = append(out.Preferences, SubjectPreference{
			About: savedConnection(p.Subject), Signal: p.Signal, Source: savedConnection(p.Source), Datasource: p.Datasource,
		})
	}
	return out, nil
}

// SetPreference saves which source serves a signal of a connection; a null source removes the choice.
func (s *Service) SetPreference(ctx context.Context, request string) error {
	var in preferenceRequest
	caller, err := s.admitted(ctx, request, &in)
	if err != nil {
		return err
	}
	preference := hub.Preference{Subject: in.About.key(), Signal: in.Signal, Source: access.Key{Plugin: "", Connection: ""}, Datasource: ""}
	if string(in.Source) != "null" {
		var source connectionRequest
		if err = decode(string(in.Source), &source); err != nil {
			return err
		}
		if source.PluginID == "" || source.Connection == "" {
			return classError(hub.ClassInvalid)
		}
		preference.Source, preference.Datasource = source.key(), in.Datasource
	}
	if err = s.config.Hub.SetPreference(ctx, caller, preference); err != nil {
		return appError(err)
	}
	return nil
}
