// Package host connects the organization store with the rest of the host: the systems behind connections and the installed plugins.
package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/organization"
	"github.com/omniviewdev/omniview/backend/pkg/organization/imports"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/data"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	settingsstore "github.com/omniviewdev/omniview/internal/settings/store"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// Names are what a person reads for a plugin and for a connection.
type Names struct {
	App        func(pluginID string) string
	Connection func(pluginID, connectionID, source string) string
}

// Open opens what the person said of their connections. Nil: a file is there that cannot be read at all, and the host runs without it and
// leaves it as it is.
func Open(
	stateRoot, channel string, settings *settingsstore.Store, names Names, log logging.Logger,
) *organization.Service {
	options := organization.Options{Dir: stateRoot, Channel: channel, Settings: nil, Logger: log, AppName: names.App, ConnectionName: names.Connection,
		Keepers: []string{imports.Kubernetes}, // until its documents move into the host
	}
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

// Environments answers for the host's questions what the windows say of the environment of a connection. The service is asked for at each
// question, and without one nothing of a connection can be read.
func Environments(service func() *organization.Service) func(connection access.ConnectionRef) *access.ConnectionEnvironment {
	return func(connection access.ConnectionRef) *access.ConnectionEnvironment {
		said := organization.KeptWord{Word: organization.UnknownWord, Whole: "", Production: nil, Doubt: "", Unread: true}
		if from := service(); from != nil {
			said = from.Environment(connection.Plugin, connection.Connection)
		}
		if said.Word == "" {
			return nil
		}
		doubt := string(said.Doubt)
		if said.Unread {
			doubt = access.DoubtUnread
		}
		return &access.ConnectionEnvironment{Word: said.Word, Whole: said.Whole, Production: said.Production, Doubt: doubt}
	}
}

// listedConnections is what the resource controller tells of the systems behind its connections.
type listedConnections interface {
	OnConnectionsListed(listed func(pluginID string, listed []resource.Listed))
	OnConnectionsUnread(unread func(pluginID string))
	OnConnectionRenamed(renamed func(pluginID string))
	OnSystemSeen(seen func(pluginID, connectionID string, keys []link.ConnectionKey))
	OnConnectionRemoved(removed func(pluginID, connectionID string) func() error)
}

// shownConnections is what the windows show of the connections.
type shownConnections interface {
	OnChange(changed func(pluginID string))
	Visit(pluginID string, visit func(name string, connection *types.Connection, connected bool))
}

// Follow has the service keep evidence of which system is behind each connection, from the first listing on. A removal erases nothing: the card of
// the connection is put away.
func Follow(resources listedConnections, shown shownConnections, service *organization.Service, log logging.Logger) {
	if service == nil {
		return
	}
	resources.OnConnectionsListed(func(pluginID string, listed []resource.Listed) {
		said := make([]organization.Listed, len(listed))
		for i, one := range listed {
			said[i] = organization.Listed{
				Connection: one.ID, Name: one.Name, Former: one.Former, Target: one.Target, Keys: one.Keys,
				Override: one.Override, Secrets: one.Secrets, Version: one.Version,
				Facts: organization.Facts{Provider: one.Facts.Provider, Account: one.Facts.Account, Region: one.Facts.Region, Kind: one.Facts.Kind},
			}
		}
		service.Listed(pluginID, said)
	})
	resources.OnConnectionsUnread(service.Unread)
	resources.OnConnectionRenamed(service.Renamed)
	resources.OnSystemSeen(service.SystemSeen)
	service.Shows(func(pluginID string) []organization.Shown { return shownOf(shown, pluginID) })
	shown.OnChange(service.ShownAgain)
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

// shownOf is what the rules of the folders of the Kubernetes plugin are made of. Nothing else of a connection is taken: its labels hold addresses and users too.
func shownOf(connections shownConnections, pluginID string) []organization.Shown {
	if pluginID != imports.Kubernetes {
		return nil
	}
	var shown []organization.Shown
	connections.Visit(pluginID, func(name string, connection *types.Connection, connected bool) {
		label := func(key string) string {
			text, _ := connection.Labels[key].(string)
			return text
		}
		shown = append(shown, organization.Shown{
			Connection: connection.ID, Name: name, Description: connection.Description, Platform: imports.PlatformWords(strings.TrimSpace(label("kubernetes.platform"))), Region: label("cloud.region"),
			Source: label("kubeconfig.path"), Connected: connected,
		})
	})
	return shown
}

// Plugins is the service as the host tells it which plugins there are. Nothing is erased: what a person said is theirs.
type Plugins struct {
	service *organization.Service
	kept    *Kept
}

// NewPlugins tells service, and kept of a plugin that is installed. Both may be nil.
func NewPlugins(service *organization.Service, kept *Kept) Plugins {
	return Plugins{service: service, kept: kept}
}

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
		o.kept.read(pluginID)
	}
	return nil
}

// pluginStates is what the host knows of how its plugins run.
type pluginStates interface {
	PluginEnabled(id string) (enabled, installed bool)
	GetPlugin(id string) (plugintypes.PluginInfo, error)
}

// Stand says how each plugin runs, after each change of it.
func (o Plugins) Stand(plugins pluginStates) {
	if o.service == nil {
		return
	}
	o.service.Stand(func(id string) organization.Standing {
		enabled, installed := plugins.PluginEnabled(id)
		if !installed {
			return organization.StandingNone // After a safe start no plugin has a record.
		}
		if !enabled {
			return organization.StandingOff
		}
		info, err := plugins.GetPlugin(id)
		if err != nil {
			return ""
		}
		phase := lifecycle.PluginPhase(info.Phase)
		if phase == lifecycle.PhaseRunning || phase == lifecycle.PhaseDegraded {
			return organization.StandingRunning
		}
		if phase == lifecycle.PhaseFailed || phase == lifecycle.PhaseBuildFailed {
			return organization.StandingFailed
		}
		if phase == lifecycle.PhaseInstalled || phase == lifecycle.PhaseStopped {
			return organization.StandingNone
		}
		return organization.StandingStarting
	})
}

// Settled says that the host has started its plugins, or could not.
func (o Plugins) Settled(plugins pluginStates) {
	if o.service != nil {
		o.service.Settled()
		o.Stand(plugins)
	}
}

// Installed asks which plugins are installed once the host has started them. One that is not started, or failed to, is installed all the same.
func (o Plugins) Installed(is func(id string) bool) {
	if o.service != nil {
		o.service.Installed(is)
	}
}

// Kept shows what the Kubernetes plugin still keeps itself of its connections. It reads the saved data of the plugin and writes none of it.
type Kept struct {
	service *organization.Service
	data    interface {
		GetSnapshot(pluginID, key string) (data.Snapshot, error)
	}
	log logging.Logger
	// reading keeps the last read the last one that is shown.
	reading sync.Mutex
	told    string
	// again is the next read after one that failed, and retries how many there were since the last good one. Nobody may write for hours, and what is shown is in doubt until then.
	again   *time.Timer
	retries int
}

// pauseAfter is how long a read that failed waits for the next one.
func pauseAfter(retries int) time.Duration {
	pauses := []time.Duration{10 * time.Second, 30 * time.Second, time.Minute, 5 * time.Minute}
	return pauses[min(retries, len(pauses)-1)]
}

// NewKept shows it in service, which may be nil. It reads nothing before ReadFrom.
func NewKept(service *organization.Service, log logging.Logger) *Kept {
	return &Kept{service: service, data: nil, log: log, reading: sync.Mutex{}, told: "", again: nil, retries: 0}
}

// ReadFrom reads what is saved now. Changed is told of what is saved from here on.
func (k *Kept) ReadFrom(saved interface {
	GetSnapshot(pluginID, key string) (data.Snapshot, error)
}) {
	k.data = saved
	k.read(imports.Kubernetes)
}

// Changed reads it again after a write of one of its keys.
func (k *Kept) Changed(change data.Changed) {
	if slices.Contains(imports.KubernetesKeys(), change.Key) {
		k.read(change.PluginID)
	}
}

// retry has it read again after a read that failed. A write that comes in between does not put that off. The caller holds reading.
func (k *Kept) retry(failed bool) {
	if !failed {
		if k.again != nil {
			k.again.Stop()
		}
		k.again, k.retries = nil, 0
		return
	}
	if k.again != nil {
		return
	}
	var mine *time.Timer
	mine = time.AfterFunc(pauseAfter(k.retries), func() {
		k.reading.Lock()
		defer k.reading.Unlock()
		if k.again != mine {
			return // A good read came first.
		}
		k.again = nil
		k.retries++
		k.readLocked()
	})
	k.again = mine
}

func (k *Kept) read(pluginID string) {
	if k == nil || k.service == nil || pluginID != imports.Kubernetes {
		return
	}
	k.reading.Lock()
	defer k.reading.Unlock()
	k.readLocked()
}

func (k *Kept) readLocked() {
	select {
	case <-k.service.Closed():
		return
	default:
	}
	const pluginID = imports.Kubernetes
	documents, failed := map[string]imports.Document{}, false
	for _, key := range imports.KubernetesKeys() {
		if stored, err := k.data.GetSnapshot(pluginID, key); err != nil || stored.Revision != "" {
			documents[key] = imports.Document{Value: stored.Value, Unreadable: err != nil}
			failed = failed || err != nil
		}
	}
	rows, report := imports.Read(documents)
	// What says nothing, as a file that somebody edits by hand, is read again as well: nobody tells when it is mended.
	k.retry(failed || len(rows.Unreadable) != 0 || slices.ContainsFunc(report, func(kind organization.Kind) bool { return kind.Refused == imports.RefusedMalformed }))
	k.service.Lay(pluginID, rows, report)
	if said := fmt.Sprintf("%+v", report); said != k.told {
		k.told = said
		k.log.Infow(context.Background(), "what a plugin keeps of its connections was read", "pluginID", pluginID, "report", said)
	}
}
