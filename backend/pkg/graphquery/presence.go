package graphquery

import (
	"context"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// Presence is what the host asks of the history for its own upkeep, and no caller's: whether the history holds a type of an environment that the host named itself.
// It is not a read for a caller: it names no principal, reaches no connection and shows nothing to a window, and what it asks about is a whole type of one
// environment, which the reach of a caller would not allow. So it is not part of the [Hub], whose every read names a principal and is held to what that principal may
// read (a test holds the hub's methods to it); it is a type of its own, made over the reader by the host, and handed to the service that keeps the history and to
// nothing that reads it for a window.
type Presence struct{ reader Reader }

// NewPresence returns the host's own question over the history.
func NewPresence(reader Reader) *Presence { return &Presence{reader: reader} }

// Open asks whether the history is open, so that what keeps it may be asked to do its work. Whether the person has the history on is the settings' to say, and it is asked of them.
// What the history fails with is the caller's to class and report: it is returned as it came.
func (p *Presence) Open(ctx context.Context) (bool, error) {
	info, err := p.reader.Info(ctx)
	if err != nil {
		return false, err
	}
	return info.Available, nil
}

// Holds asks whether the history holds a resource of a type of an environment, one that exists or one that was removed, as of an instant. A page with no match and a
// cursor is a read that the bound on its work ended: it cannot rule the type out, so it counts as holding it.
func (p *Presence) Holds(ctx context.Context, environment graphhistory.Environment, resourceType string, at graphhistory.Instant) (bool, error) {
	result, err := p.reader.Find(ctx, graphhistory.FindQuery{
		Environment: environment, Type: resourceType, Scope: "", Prefix: "", Name: "", Labels: nil, Key: graphhistory.Key{Kind: "", Value: "", Relationship: ""},
		At: at, Limit: 1, Cursor: "", Allow: []graphhistory.Population{{Environment: environment, Type: resourceType, Scope: ""}}, IncludeRemoved: true,
	})
	if errors.Is(err, graphhistory.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return len(result.Matches) > 0 || result.Next != "", nil
}
