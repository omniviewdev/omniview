package desktop

import (
	"context"

	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
)

// FoundSource is something in a connection that looks like a data source. Address is empty where a person has to type it, and Inside then says that it is
// reached only inside the cluster; else it is not known. ID is what its plugin knows it by, sent back to hide it, and ObjectKind the kind of object that it was
// found as; each is absent where the plugin says none.
type FoundSource struct {
	Type       string `json:"type"`
	Name       string `json:"name"`
	Where      string `json:"where"`
	Address    string `json:"address"`
	Inside     bool   `json:"inside"`
	ID         string `json:"id,omitempty"`
	ObjectKind string `json:"objectKind,omitempty"`
}

// FoundAnswer is what was found in a connection. More says that it holds more than are said, Hidden is how many of them a person hid, and ReadKinds are the
// kinds of object that were read for it: none says nothing of kinds.
//
// Served is false for a plugin that looks for no data sources, and Known is false where one that does could not say what is there: neither says that there is none.
type FoundAnswer struct {
	Served    bool          `json:"served"`
	Known     bool          `json:"known"`
	Sources   []FoundSource `json:"sources"`
	More      bool          `json:"more"`
	Hidden    int           `json:"hidden"`
	ReadKinds []string      `json:"readKinds,omitempty"`
}

type hideRequest struct {
	PluginID   string            `json:"pluginId"`
	Connection string            `json:"connection"`
	Found      []hub.FoundObject `json:"found"`
}

// FoundSources answers what the connection's plugin says looks like a data source, less what a person hid. Nothing that was found is contacted.
func (s *Service) FoundSources(ctx context.Context, request string) (*FoundAnswer, error) {
	var in connectionRequest
	caller, err := s.admitted(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	found, err := s.config.Hub.FindSources(ctx, caller, in.key())
	if err != nil {
		return nil, appError(err)
	}
	out := &FoundAnswer{
		Served: found.Served, Known: found.Known,
		Sources: make([]FoundSource, 0, len(found.Sources)), More: found.More, Hidden: found.Hidden, ReadKinds: found.ReadKinds,
	}
	for _, one := range found.Sources {
		out.Sources = append(out.Sources, FoundSource{
			Type: one.Type, Name: one.Name, Where: one.Where, Address: one.Address, Inside: one.Inside, ID: one.ID, ObjectKind: one.ObjectKind,
		})
	}
	return out, nil
}

// HideFound remembers that a person hid these of what was found in the connection.
func (s *Service) HideFound(ctx context.Context, request string) error {
	var in hideRequest
	caller, err := s.admitted(ctx, request, &in)
	if err != nil {
		return err
	}
	if err = s.config.Hub.HideFound(ctx, caller, connectionRequest{PluginID: in.PluginID, Connection: in.Connection}.key(), in.Found); err != nil {
		return appError(err)
	}
	return nil
}

// ShowFound brings back what a person hid of what was found in the connection.
func (s *Service) ShowFound(ctx context.Context, request string) error {
	var in connectionRequest
	caller, err := s.admitted(ctx, request, &in)
	if err != nil {
		return err
	}
	if err = s.config.Hub.ShowFound(ctx, caller, in.key()); err != nil {
		return appError(err)
	}
	return nil
}
