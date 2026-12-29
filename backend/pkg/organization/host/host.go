// Package host connects the organization store with the rest of the host: the systems behind connections and the installed plugins.
package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/organization"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

// Open opens what the person said of their connections. Nil: a file is there that cannot be read at all, and the host runs without it and
// leaves it as it is.
func Open(
	stateRoot, channel string, settings *settingsstore.Store, log logging.Logger,
) *organization.Service {
	options := organization.Options{Dir: stateRoot, Channel: channel, Settings: nil, Logger: log}
	if settings != nil {
		options.Settings = settings
	}
	service, err := organization.Open(options)
	if err != nil {
		fmt.Fprintln(os.Stderr, "warning: what you organized cannot be read, and is left as it is:", organization.Cause(err))
		return nil
	}
	return service
}

// Stage puts what the person said of their connections into the profile that another channel starts with, as the document of the source is
// opened: the newest sound one, and without the text of what was deleted, which only an undo needs. It reports whether there is one. A damaged one
// is not carried: an empty one that says so is. One that cannot be read at all is not carried either, and does not stop the switch.
func Stage(source, staging string) (bool, error) {
	opening, err := organization.StageForChannel(source, staging, time.Now())
	if errors.Is(err, organization.ErrUnreadable) {
		fmt.Fprintln(os.Stderr, "warning: the organization file of the other channel cannot be read and was not copied:", organization.Cause(err))
		return false, nil
	}
	if err != nil {
		return false, err
	}
	switch opening.State {
	case organization.StateNew:
		return false, nil
	case organization.StateMissing: // Only of a stored recovery.
	case organization.StateLost:
		fmt.Fprintln(os.Stderr, "warning: the organization file of the other channel is damaged and was not copied")
	case organization.StateRecovered:
		fmt.Fprintln(os.Stderr, "warning: the organization file of the other channel is damaged; an earlier copy of it was used, and what was changed after it is missing")
	case organization.StateSound, organization.StateNewer:
	}
	return true, nil
}

// listedConnections is what the resource controller tells of the systems behind its connections.
type listedConnections interface {
	OnConnectionsListed(listed func(pluginID string, listed []resource.Listed))
	OnSystemSeen(seen func(pluginID, connectionID string, keys []link.ConnectionKey))
	OnConnectionRemoved(removed func(pluginID, connectionID string) func() error)
}

// Follow has the service keep evidence of which system is behind each connection, from the first listing on. A removal erases nothing: the card of
// the connection is put away.
func Follow(resources listedConnections, service *organization.Service, log logging.Logger) {
	if service == nil {
		return
	}
	resources.OnConnectionsListed(func(pluginID string, listed []resource.Listed) {
		said := make([]organization.Listed, len(listed))
		for i, one := range listed {
			said[i] = organization.Listed{
				Connection: one.ID, Name: one.Name, Former: one.Former, Target: one.Target, Keys: one.Keys,
				Override: one.Override, Secrets: one.Secrets, Version: one.Version,
			}
		}
		service.Listed(pluginID, said)
	})
	resources.OnSystemSeen(service.SystemSeen)
	resources.OnConnectionRemoved(func(pluginID, connectionID string) func() error {
		putAway := service.Removed(pluginID, connectionID)
		return func() error {
			// The connection is removed all the same, and nothing of it is left behind: the removal does not fail for it.
			if err := putAway(); err != nil {
				log.Errorw(context.Background(), "the card of a removed connection could not be put away",
					"pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
			}
			return nil
		}
	})
}

// Plugins is the service as the host tells it which plugins there are. Nothing is erased: what a person said is theirs.
type Plugins struct{ service *organization.Service }

// NewPlugins tells service, which may be nil.
func NewPlugins(service *organization.Service) Plugins { return Plugins{service: service} }

func (o Plugins) OnPluginUninstalled(_ context.Context, pluginID string) error {
	if o.service != nil {
		o.service.Uninstalled(pluginID)
	}
	return nil
}

// OnPluginFirstInstall is told before a plugin is installed that is not. A failure of the installation is told as an uninstall.
func (o Plugins) OnPluginFirstInstall(_ context.Context, pluginID string) error {
	if o.service != nil {
		o.service.Installing(pluginID)
	}
	return nil
}

// Installed asks which plugins are installed once the host has started them. One that is not started, or failed to, is installed all the same.
func (o Plugins) Installed(is func(id string) bool) {
	if o.service != nil {
		o.service.Installed(is)
	}
}
