package types

import (
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

// ArchiveProvenance is an install receipt issued by the host, never by plugin.yaml.
// A zero receipt means that the origin of this installation was not recorded.
type ArchiveProvenance struct {
	Kind           string `json:"kind"`
	RegistryID     string `json:"registryID,omitempty"`
	RegistryName   string `json:"registryName,omitempty"`
	RegistryURL    string `json:"registryURL,omitempty"`
	VerifiedSHA256 string `json:"verifiedSHA256,omitempty"`
}

const (
	ArchiveLocal    = "local"
	ArchiveRegistry = "registry"
)

// PluginInfo is the host-owned, frontend-safe plugin inventory descriptor.
type PluginInfo struct {
	sdktypes.PluginInfo
	Origin            string            `json:"origin"`
	FrontendModule    string            `json:"frontendModule"`
	ReleaseChannel    string            `json:"releaseChannel"`
	Revision          string            `json:"revision"`
	InstalledAt       time.Time         `json:"installedAt,omitzero"`
	ArchiveProvenance ArchiveProvenance `json:"archiveProvenance,omitzero"`
	DeclarationsKnown bool              `json:"declarationsKnown"`
	// IconURL is where the host serves the plugin's own icon, an address on the window's origin: the image the manifest names in `icon_url` (a path in
	// the package), read from the installed package or from the source of a development link, whether or not the plugin runs. Empty: it declares none,
	// or its file cannot serve as one. It is made by the inventory reads (ListPlugins, GetPlugin) and by no other call that returns a PluginInfo.
	IconURL string `json:"iconUrl,omitempty"`
	// HasPage is known only for a package that ships an extension manifest and for a development link whose dev server has answered
	// (true or false as the project says; false while it has not, so that nothing is loaded before its first generation; true for a
	// dev server that is not served by the preset, so that the window loads the page and says why there is none). A route-less
	// package does not require discovery or evaluation of an ordinary page entry.
	HasPage   *bool            `json:"hasPage,omitempty"`
	Extension *ExtensionSource `json:"extension,omitempty"`
	// Incompatible is set on a plugin the host refused because its process speaks a plugin protocol the host does not run: the two numbers the window words itself, and no text.
	Incompatible *Incompatibility `json:"incompatible,omitempty"`
	// Unfit says how the plugin, or the one it waits for, does not fit this build, where its contract.json is why.
	Unfit *Unfit `json:"unfit,omitempty"`
	// Lends are the types of its connections that the plugin lends to others, each once, as the SDK reads its exports
	// (config.ConnectionExport.Pairs): the window shows these and reads no grant of the manifest itself.
	Lends []LentType `json:"lends,omitempty"`
	// Fits says that the plugin's contract.json was judged when it was loaded and everything it uses is here. False is
	// not a refusal: it was not judged.
	Fits bool `json:"fits,omitempty"`
	// UndeclaredCapabilities lists the capabilities the running process reports and its manifest does not declare. The host does not activate them. The names come from the host's own capability list, never from plugin text, and the window words the notice itself.
	UndeclaredCapabilities []capability.Capability `json:"undeclaredCapabilities,omitempty"`
	// UnservedCapabilities lists the capabilities that the running process reports and its manifest declares, and that this host serves nothing for (HostServes). The window words the notice itself.
	UnservedCapabilities []capability.Capability `json:"unservedCapabilities,omitempty"`
	// RefusedRequirements are the connection requirements that give less than they ask now: an optional one that gives
	// nothing or a part, and a required one of which the owner does not export all. Like IconURL, it is made by the inventory
	// reads (ListPlugins, GetPlugin).
	RefusedRequirements []RefusedRequirement `json:"refusedRequirements,omitempty"`
	// ConnectionAccess is what each connection requirement of the manifest gives, made by the inventory reads. It is what a
	// page shows: no window works it out from the manifest.
	ConnectionAccess []ConnectionAccess `json:"connectionAccess,omitempty"`
	// IDRefused is set on a plugin the host refused because its ID breaks the plugin ID rule: the rule's sentence, never the ID. The window words the refusal itself and draws no Retry.
	IDRefused *IDRefusal `json:"idRefused,omitempty"`
	// Interrupted is set on a plugin whose installation was cut off and that the start could not end: it is held back until a person ends
	// it (ResolveInterruptedInstall). InterruptedRestorable or InterruptedRemovable.
	Interrupted string `json:"interrupted,omitempty"`
	// InterruptedProcess says that it is held back, or also held back, because a process of it may still run: nothing of it moves while one may.
	InterruptedProcess *InterruptedProcess `json:"interruptedProcess,omitempty"`
	// ExtensionsOff is true when the host started with every UI extension turned off (OMNIVIEW_DISABLE_UI_EXTENSIONS=1): it publishes no
	// extension source for any plugin, whatever the settings say. The Extensions page says so; it is the only way a window can know.
	ExtensionsOff bool `json:"extensionsOff,omitempty"`
}

// AccessPair is an operation on a type of an owner, as the manifest of the plugin that asks writes them.
type AccessPair struct {
	Operation string `json:"operation"`
	Type      string `json:"type"`
	// Partly says of a group that the owner exports some of it.
	Partly bool `json:"partly,omitempty"`
}

// ConnectionAccess is what a plugin gets of one owner's connections: the pairs that the grant of the two manifests
// gives, made by the function that makes the grant. Empty pairs mean that nothing is given.
type ConnectionAccess struct {
	Plugin string       `json:"plugin"`
	Pairs  []AccessPair `json:"pairs"`
}

// RefusedRequirement is a connection requirement that gives less than it asks: its owner's id, the host's own code, and
// the pairs that the owner does not offer.
type RefusedRequirement struct {
	Plugin string `json:"plugin"`
	Code   string `json:"code"`
	// Missing are the asked pairs that the owner does not export; empty where the reason is another.
	Missing []AccessPair `json:"missing,omitempty"`
}

// IDRefusal is why the host refused a plugin by its ID: the sentence of the rule that the ID breaks (ident.CheckPluginID), which holds no text of the ID. It rides the plugin's inventory entry
// (PluginInfo.IDRefused); the event that tells the window the load failed carries only a code (plugin.UnloadIDRefused).
type IDRefusal struct {
	Rule string `json:"rule"`
}

// InterruptedProcess is the process that may still use what an interrupted installation left. Every plugin's program has the same file name, so both are what tells it apart; they are empty where the record of it cannot be read.
type InterruptedProcess struct {
	PID  int    `json:"pid,omitempty"`
	Path string `json:"path,omitempty"`
}

// KeptPluginFiles are the folders under the plugins directory that hold what recoveries of one plugin's interrupted installations set aside.
type KeptPluginFiles struct {
	PluginID string `json:"pluginID"`
	// Name is the plugin's name as a package that was kept says it, for one that is no longer listed; empty where none was kept.
	Name    string   `json:"name,omitempty"`
	Folders []string `json:"folders"`
	// Stays are those of Folders that the uninstall under way leaves: an uninstall deletes the others.
	Stays []string `json:"stays,omitempty"`
}

// What a person can do about an installation that was cut off and that the start could not end.
const (
	// InterruptedRestorable says that the version the installation replaced is there to put back, or the plugin can be removed.
	InterruptedRestorable = "restore"
	// InterruptedRemovable says that the plugin can only be removed.
	InterruptedRemovable = "remove"
)

// ExtensionSource is the extension manifest of one load of a running plugin. Generation is a random token the host
// issues on every load: a reload, an update or a rebuild gives the plugin a new one, and everything bound to the old
// one is dropped. It carries static facts, not authority to load or run a module.
type ExtensionSource struct {
	Generation string `json:"generation"`
	Manifest   string `json:"manifest,omitempty"`
	Error      string `json:"error,omitempty"`
}

// PluginRecord is the host-side runtime state for a managed plugin.
// It holds both persisted configuration and runtime-only fields.
type PluginRecord struct {
	// Persisted fields.
	ID                string                `json:"id"`
	Phase             lifecycle.PluginPhase `json:"phase"`
	Metadata          config.PluginMeta     `json:"metadata"`
	Enabled           bool                  `json:"enabled"`
	DevMode           bool                  `json:"devMode"`
	DevPath           string                `json:"devPath,omitempty"`
	LastError         string                `json:"lastError,omitempty"`
	ErrorCount        int                   `json:"errorCount"`
	InstalledAt       time.Time             `json:"archiveInstalledAt,omitzero"`
	ReleaseChannel    string                `json:"releaseChannel,omitempty"`
	ArchiveProvenance ArchiveProvenance     `json:"archiveProvenance,omitzero"`
	// UnfitReleases are the releases this app build refused (8 at most); a good install drops them.
	UnfitReleases []UnfitRelease `json:"unfitReleases,omitempty"`

	// Runtime-only fields (not persisted).
	Origin         string                        `json:"-"`
	FrontendModule string                        `json:"-"`
	Revision       string                        `json:"-"` // Identity of the inventory snapshot's package record.
	StateMachine   *lifecycle.PluginStateMachine `json:"-"`
	Backend        PluginBackend                 `json:"-"`
	// FailedBackend is the backend of the start that failed this record, so that a report that its process crashed is
	// known to be of this load.
	FailedBackend PluginBackend           `json:"-"`
	Capabilities  []capability.Capability `json:"-"`
	// UndeclaredCapabilities are the capabilities on the host's list that the process reported and the manifest does not declare. They are not active.
	UndeclaredCapabilities []capability.Capability `json:"-"`
	// UnservedCapabilities is PluginInfo.UnservedCapabilities of this load.
	UnservedCapabilities []capability.Capability `json:"-"`
	ProtocolVersion      int                     `json:"-"`
	// Incompatible is why the host refused the plugin's protocol, when it did: set when the failed record is stored, never persisted (the next load decides again).
	Incompatible *Incompatibility `json:"-"`
	// Unfit goes with Incompatible where the refusal is by a contract.json. It is not changed after it is set.
	Unfit *Unfit `json:"-"`
	// Fits is PluginInfo.Fits of this load.
	Fits bool `json:"-"`
	// IDRefused is why the host refused the plugin's ID, when it did: set when the failed record is stored, never persisted (the next load decides again).
	IDRefused *IDRefusal `json:"-"`
	// Interrupted is what a person can do about an installation of this plugin that was cut off. Never persisted: the recovery marker decides it again at the next start.
	Interrupted string `json:"-"`
	// InterruptedProcess goes with Interrupted, and is not persisted either.
	InterruptedProcess *InterruptedProcess `json:"-"`
	// Durable is what the state file held of a plugin that the host refused, kept as it was: a refusal is a runtime fact, so it is written back unchanged (with the person's enablement), never as the failed record it is in memory.
	Durable *PluginStateRecord `json:"-"`
}

// ToInfo converts the host-side record to a frontend-safe PluginInfo.
func (r *PluginRecord) ToInfo() PluginInfo {
	phase := string(r.Phase)
	if r.StateMachine != nil {
		phase = string(r.StateMachine.Phase())
	}
	origin := r.Origin
	if origin == "" {
		origin = "external"
	}
	info := PluginInfo{
		Lends:  lentTypes(r.Metadata),
		Origin: origin, FrontendModule: r.FrontendModule, ReleaseChannel: r.ReleaseChannel,
		Revision: r.Revision, InstalledAt: r.InstalledAt, ArchiveProvenance: r.ArchiveProvenance, DeclarationsKnown: r.Metadata.Capabilities != nil,
		HasPage: nil, Extension: nil, ExtensionsOff: false, Incompatible: nil, Unfit: r.Unfit, Fits: r.Fits, IDRefused: nil, Interrupted: r.Interrupted, InterruptedProcess: r.InterruptedProcess, UndeclaredCapabilities: slices.Clone(r.UndeclaredCapabilities), UnservedCapabilities: slices.Clone(r.UnservedCapabilities), RefusedRequirements: nil, ConnectionAccess: nil, PluginInfo: sdktypes.PluginInfo{
			ID:           r.ID,
			Metadata:     r.Metadata,
			Phase:        phase,
			Enabled:      r.Enabled,
			DevMode:      r.DevMode,
			DevPath:      r.DevPath,
			Capabilities: r.Capabilities,
			LastError:    r.LastError,
		},
	}
	CloneThemeDeclarations(&info.Metadata)
	if r.Incompatible != nil {
		facts := *r.Incompatible
		info.Incompatible = &facts
	}
	if r.IDRefused != nil {
		refusal := *r.IDRefused
		info.IDRefused = &refusal
	}
	return info
}

// CloneThemeDeclarations detaches mutable SDK theme metadata from its source.
func CloneThemeDeclarations(meta *config.PluginMeta) {
	meta.Roles = slices.Clone(meta.Roles)
	for i := range meta.Roles {
		meta.Roles[i].Default = maps.Clone(meta.Roles[i].Default)
	}
	if meta.Themes != nil {
		themes := *meta.Themes
		themes.Families = slices.Clone(themes.Families)
		meta.Themes = &themes
	}
}

// NewPluginRecord creates a record with a state machine, not an installation.
func NewPluginRecord(id string, meta config.PluginMeta, initialPhase lifecycle.PluginPhase) *PluginRecord {
	return &PluginRecord{
		ID:              id,
		Phase:           initialPhase,
		Metadata:        meta,
		Enabled:         true,
		DevMode:         false,
		DevPath:         "",
		LastError:       "",
		ErrorCount:      0,
		Revision:        uuid.NewString(),
		StateMachine:    lifecycle.NewPluginStateMachine(id, initialPhase),
		Backend:         nil,
		FailedBackend:   nil,
		Capabilities:    nil,
		ProtocolVersion: 0,
		Incompatible:    nil,
		Unfit:           nil,
		Fits:            false,
		IDRefused:       nil,
		Durable:         nil,
	}
}

// PluginStateRecord is the subset of PluginRecord that gets persisted to disk.
// Archive transactions record archiveInstalledAt. Legacy installedAt values
// were last-load timestamps and must not be presented as installation dates.
type PluginStateRecord struct {
	ID                string                `json:"id"`
	Phase             lifecycle.PluginPhase `json:"phase"`
	Metadata          config.PluginMeta     `json:"metadata"`
	Enabled           bool                  `json:"enabled"`
	DevMode           bool                  `json:"devMode"`
	DevPath           string                `json:"devPath,omitempty"`
	LastError         string                `json:"lastError,omitempty"`
	ErrorCount        int                   `json:"errorCount"`
	InstalledAt       time.Time             `json:"archiveInstalledAt,omitzero"`
	ReleaseChannel    string                `json:"releaseChannel,omitempty"`
	ArchiveProvenance ArchiveProvenance     `json:"archiveProvenance,omitzero"`
	// UnfitReleases are the releases this app build refused (8 at most); a good install drops them.
	UnfitReleases []UnfitRelease `json:"unfitReleases,omitempty"`
}

// ToStateRecord converts a PluginRecord to its persistable form.
func (r *PluginRecord) ToStateRecord() PluginStateRecord {
	if r.Durable != nil {
		return *r.Durable
	}
	return PluginStateRecord{
		ID:                r.ID,
		Phase:             r.Phase,
		Metadata:          r.Metadata,
		Enabled:           r.Enabled,
		DevMode:           r.DevMode,
		DevPath:           r.DevPath,
		LastError:         r.LastError,
		ErrorCount:        r.ErrorCount,
		InstalledAt:       r.InstalledAt,
		ReleaseChannel:    r.ReleaseChannel,
		ArchiveProvenance: r.ArchiveProvenance,
		UnfitReleases:     r.UnfitReleases,
	}
}

// UnfitRelease is a release that did not fit: the package by its checksum, which way (contract.Fit), and the offer of
// the app build that said so (contractindex.Build), and that build itself.
type UnfitRelease struct {
	Version  string `json:"version"`
	Checksum string `json:"checksum"`
	Fit      string `json:"fit"`
	Build    string `json:"build"`
	// App is the version and commit of that app build: a later one may judge the same offer better.
	App string `json:"app"`
}

// LentType is one type pattern of an export, and whether any grant lends changing it.
type LentType struct {
	Type    string `json:"type"`
	Changes bool   `json:"changes,omitempty"`
}

func lentTypes(meta config.PluginMeta) []LentType {
	if meta.Exports == nil || meta.Exports.Connections == nil {
		return nil
	}
	var lent []LentType
	at := map[string]int{}
	for _, pair := range meta.Exports.Connections.Pairs() {
		i, listed := at[pair.ResourceType]
		if !listed {
			i = len(lent)
			at[pair.ResourceType] = i
			lent = append(lent, LentType{Type: pair.ResourceType, Changes: false})
		}
		// An export of every type never lends changing them.
		lent[i].Changes = lent[i].Changes || pair.Operation == "update" && pair.ResourceType != "*"
	}
	return lent
}
