package resource

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"sync"

	"go.opentelemetry.io/otel/attribute"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/appstate"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// connectionIdentities is what the host keeps of who each connection is: the name a person gave it (connection_names.go) and how it looks
// (connection_looks.go). The locks of both are their own, and none of them is held across a call into the controller.
type connectionIdentities struct {
	c     *controller
	names *connectionNames
	looks *connectionLooks
	// saves holds one slot for each plugin (chan struct{}): it is taken while a name and a look are saved as one, and by the plugin's stop.
	saves sync.Map
}

func newConnectionIdentities(c *controller, logger logging.Logger) *connectionIdentities {
	storeFn := func(pluginID string) (*appstate.ScopedRoot, error) { return c.pluginStoreFn(pluginID) }
	i := &connectionIdentities{c: c, names: newConnectionNames(logger, storeFn), looks: nil, saves: sync.Map{}}
	i.looks = newConnectionLooks(logger, storeFn, i.keep)
	return i
}

// connectionIdentitiesOf are the identities that the host's own controller keeps.
func connectionIdentitiesOf(ctrl Controller) (*connectionIdentities, error) {
	implementation, ok := ctrl.(*controller)
	if !ok {
		return nil, errors.New("the identities of connections are kept by the host's resource controller")
	}
	return implementation.identities, nil
}

// start reads what is kept for a plugin that starts, before its connections are listed.
func (i *connectionIdentities) start(pluginID string) {
	i.names.start(pluginID)
	i.looks.start(pluginID)
}

// settle ends what is being changed for a plugin that stops: a change that is running ends before this returns, or is called off before it
// touches the file if the disk makes the stop give up waiting, and none begins until the plugin starts again. A name and a look that are
// saved as one are both saved first.
func (i *connectionIdentities) settle(pluginID string) {
	ctx, cancel := context.WithTimeout(context.Background(), i.looks.quitWait)
	defer cancel()
	if release, err := i.saveAlone(ctx, pluginID); err == nil {
		defer release()
	}
	i.looks.settle(pluginID)
	i.names.settle(pluginID)
}

// saveAlone waits until no name and look of the plugin are being saved as one, and keeps it so until release.
func (i *connectionIdentities) saveAlone(ctx context.Context, pluginID string) (func(), error) {
	slot, _ := i.saves.LoadOrStore(pluginID, make(chan struct{}, 1))
	saving, _ := slot.(chan struct{})
	select {
	case saving <- struct{}{}:
		return func() { <-saving }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// forget is what the removal of a connection does, in no time; flush writes it. claims are those from before the removal.
func (i *connectionIdentities) forget(pluginID, connectionID string, claims formerClaims) {
	i.names.forget(pluginID, connectionID)
	i.forgetLook(pluginID, connectionID, claims)
}

func (i *connectionIdentities) flush(pluginID string) {
	i.names.flush(pluginID)
	i.looks.flush(pluginID)
}

func (i *connectionIdentities) erase(pluginID string) error {
	err := errors.Join(i.names.erase(pluginID), i.looks.erase(pluginID))
	if err == nil {
		i.restyle(pluginID) // It lists none, and none is on file.
	}
	return err
}

// listed says, when it is asked, whether the plugin lists the connection.
func (i *connectionIdentities) listed(pluginID, connectionID string) func() bool {
	return func() bool {
		return slices.ContainsFunc(i.c.getConnections(pluginID), func(connection types.Connection) bool { return connection.ID == connectionID })
	}
}

// running says why nothing of a plugin's connections can be changed now, or nil.
func (i *connectionIdentities) running(pluginID string) error {
	_, err := i.c.getProvider(pluginID)
	if err != nil {
		if p := i.names.existing(pluginID); p != nil && p.stopped.Load() {
			return pluginRestarting(pluginID)
		}
	}
	return err
}

// ConnectionIdentityChange is what a person changed of who a connection is. What is absent was not changed and stays as it is, whoever
// changed it since.
type ConnectionIdentityChange struct {
	// Name is the name that a person typed, and empty gives the connection its source's own name back.
	Name *string `json:"name,omitempty"`
	// Was is the name that Name replaces, empty for the source's own.
	Was string `json:"was,omitempty"`
	// Look is all that is chosen of its look now, and Revision that of the look it replaces.
	Look     *derived.ConnectionLook `json:"look,omitempty"`
	Revision string                  `json:"revision,omitempty"`
}

// lookRevision is a short text that differs for every two looks.
func lookRevision(look derived.ConnectionLook) string {
	const short = 16
	text, err := json.Marshal(look)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:short])
}

// SetIdentity saves what a person changed of the name and the look of a connection: all of it, or nothing. It answers nil when it is
// saved, also when it was before. When another change came first, it answers the name and the look as they are now, with nothing saved.
// Both are kept by the host and are not sent to the plugin. The windows are told once. The two are two files, so an application that is
// killed between the writes has the new name with the old look; the same save again completes it.
func (i *connectionIdentities) SetIdentity(ctx context.Context, pluginID, connectionID string, change ConnectionIdentityChange) (*ConnectionLookState, error) {
	const operation = "resource.SetConnectionIdentity"
	ctx, end := h3StartOperation(ctx, operation, attribute.String("plugin_id", pluginID), telemetryutil.ConnectionID(connectionID))
	var now *ConnectionLookState
	err := i.withLook(ctx, operation, pluginID, connectionID, func(ctx context.Context) error {
		err := i.setIdentity(ctx, pluginID, connectionID, change)
		if !errors.Is(err, errLookMoved) {
			return err
		}
		i.restyle(pluginID) // The change that came first may not be told yet.
		state, err := i.lookState(pluginID, connectionID, "")
		now = &state
		return err
	})
	end(&err)
	if err != nil {
		return nil, err
	}
	return now, nil
}

// setIdentity is SetIdentity once the call is admitted. The name and the look are two files: what can be refused is looked at before
// either is written, and the name, which is written first, is put back when the look is refused after all.
func (i *connectionIdentities) setIdentity(ctx context.Context, pluginID, connectionID string, change ConnectionIdentityChange) error {
	release, err := i.saveAlone(ctx, pluginID)
	if err != nil {
		return err
	}
	defer release()
	change, err = i.acceptedChange(pluginID, connectionID, change)
	if err != nil {
		return err
	}
	var was string
	renamed := false
	if change.Name != nil {
		was, renamed, err = i.names.replace(ctx, pluginID, connectionID, *change.Name, &change.Was, i.listed(pluginID, connectionID))
		if errors.Is(err, errStoreStopped) {
			return pluginRestarting(pluginID)
		}
		if err == nil && !renamed && was != *change.Name {
			err = errLookMoved
		}
		if err != nil {
			return err
		}
	}
	restyled := false
	if change.Look != nil {
		restyled, err = i.chooseLook(ctx, pluginID, connectionID, func(now connectionLook) (connectionLook, error) {
			if now.ConnectionLook != *change.Look && lookRevision(now.ConnectionLook) != change.Revision {
				return now, errLookMoved
			}
			now.ConnectionLook = *change.Look
			return now, nil
		})
		if err != nil && renamed {
			i.unname(ctx, pluginID, connectionID, *change.Name, was)
		}
	}
	// A name that was put back is told too: a list that was sent in between has the other.
	if renamed {
		i.c.emitConnectionSync(pluginID)
	} else if restyled {
		i.restyle(pluginID)
	}
	return err
}

// acceptedChange is a change as it is kept, or why nothing of it can be. It writes nothing.
func (i *connectionIdentities) acceptedChange(pluginID, connectionID string, change ConnectionIdentityChange) (ConnectionIdentityChange, error) {
	if err := i.running(pluginID); err != nil {
		return change, err
	}
	if !i.listed(pluginID, connectionID)() {
		return change, apperror.ConnectionNotFound(pluginID, connectionID)
	}
	if change.Name != nil {
		name, err := acceptedConnectionName(*change.Name)
		if err != nil {
			return change, err
		}
		change.Name = &name
	}
	if change.Look == nil {
		return change, nil
	}
	look, err := canonicalConnectionLook(*change.Look)
	if err != nil {
		return change, err
	}
	if look.Asset != "" && !i.stored(look.Asset) {
		return change, pictureGone()
	}
	if now := i.looks.chosen(pluginID, connectionID, lookUseOf(i.lookClaims(pluginID))); now != look && lookRevision(now) != change.Revision {
		return change, errLookMoved
	}
	change.Look = &look
	return change, nil
}

// unname puts back the name that a change replaced, unless another has come since. It is done also for a request that has ended.
func (i *connectionIdentities) unname(ctx context.Context, pluginID, connectionID, name, was string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), i.names.quitWait)
	defer cancel()
	if _, _, err := i.names.replace(ctx, pluginID, connectionID, was, &name, func() bool { return true }); err != nil {
		i.names.logger.Warnw(ctx, "the name of a connection stays changed although its look was refused", "pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
	}
}

// ConnectionTiles draws connections for the host's questions: by what the host and the person say of a connection, and never by what a
// plugin says. small answers a stored image, which goes along as the page of a question can ask for none.
func ConnectionTiles(ctrl Controller, small func(asset string) ([]byte, bool)) func(connection access.ConnectionRef) *access.ConnectionTile {
	return func(connection access.ConnectionRef) *access.ConnectionTile {
		implementation, ok := ctrl.(*controller)
		if !ok || implementation.visuals == nil {
			return nil
		}
		style, asset := implementation.visuals.HostStyle(connection.Plugin, connection.Connection)
		if style == nil {
			return nil
		}
		tile := &access.ConnectionTile{Letters: style.Letters, Icon: style.Icon, Src: "", Mask: false, Tone: string(style.Tone)}
		if asset != "" {
			if data, stored := small(asset); stored {
				tile.Src, tile.Mask = "data:image/png;base64,"+base64.StdEncoding.EncodeToString(data), style.Mode == visuals.ModeMask
			}
		}
		return tile
	}
}
