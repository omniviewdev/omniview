package types

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/omniviewdev/plugin-sdk/pkg/contract"
)

// The plugin protocols this host runs, declared once. Everything that depends on the answer is derived from these two numbers and never repeated: the protocols the loader offers go-plugin and the clients it
// gives them (backend/pkg/plugin/protocol.go), the decision it makes from the number a handshake negotiated (admitProtocol), the facts of a refusal that the window words (Incompatibility), and the host's own
// sentence for it. A step that makes the host read a second protocol edits CurrentProtocolVersion, and the step that stops reading the first edits OldestProtocolVersion: there is no third place.
const (
	// OldestProtocolVersion is the oldest plugin protocol this host runs.
	OldestProtocolVersion = 1
	// CurrentProtocolVersion is the newest plugin protocol this host runs, and the one of the plugins it hosts itself (in-process backends).
	CurrentProtocolVersion = 1
)

// ProtocolRange is a closed range of plugin protocol numbers.
type ProtocolRange struct {
	Oldest int `json:"oldest"`
	Newest int `json:"newest"`
}

// AcceptedProtocols is the range of plugin protocols this host runs: a plugin that negotiates a number outside it is refused (IncompatibleError).
func AcceptedProtocols() ProtocolRange {
	return ProtocolRange{Oldest: OldestProtocolVersion, Newest: CurrentProtocolVersion}
}

// Contains reports whether protocol is in the range.
func (r ProtocolRange) Contains(protocol int) bool {
	return protocol >= r.Oldest && protocol <= r.Newest
}

// String is the range as a person reads it: "protocol 1" for a range of one, "protocols 1 to 2" for more.
func (r ProtocolRange) String() string {
	if r.Oldest == r.Newest {
		return "protocol " + strconv.Itoa(r.Newest)
	}
	return "protocols " + strconv.Itoa(r.Oldest) + " to " + strconv.Itoa(r.Newest)
}

// IncompatibleSentence is the host's sentence for a plugin built for a protocol it does not run. It says no direction (older or newer), because the person has the same two ways out in both: the plugin or Omniview
// has to change, and the window offers neither today.
const IncompatibleSentence = "This plugin was built for a different version of Omniview."

// Incompatibility is why the host refused a plugin by protocol number, or for the Omniview its manifest needs, as numbers and nothing else: public-safe values that travel to the window with the event (`plugin/unloaded`) and in the plugin's inventory
// entry, where the window words them. Nothing of go-plugin's, the plugin's or an error's text is in it.
type Incompatibility struct {
	// PluginProtocol is the plugin protocol the plugin's process negotiated: the number it said in the handshake.
	PluginProtocol int `json:"pluginProtocol"`
	// Accepted is the range of plugin protocols this host runs.
	Accepted ProtocolRange `json:"accepted"`
	// Wire says that the plugin's protocol is one of these and what it answered or reported over it is of another host's build: it refused the resource wire, or it reports a capability this host no longer has. The
	// numbers then say nothing to a person.
	Wire bool `json:"wire,omitempty"`
	// WaitsFor is the id of the plugin this one reads through, where that one needs an update and this one cannot start before it has it.
	WaitsFor string `json:"waitsFor,omitempty"`
	// MinOmniview is the oldest Omniview that runs the plugin, or the one it waits for, where this one is older (its manifest's min_ide_version). The protocol numbers then say nothing.
	MinOmniview *HostVersion `json:"minOmniview,omitempty"`
	// Contract marks a refusal by the contract.json of this plugin, or of the one it waits for. Which way it does not
	// fit, and what it lacks, are on the plugin's inventory entry (PluginInfo.unfit), not here: these facts hold no names.
	Contract bool `json:"contract,omitempty"`
	// Fit is which way, one of the check's three words (too-new, too-old, missing), so that the window says the right
	// thing before it has read the inventory again.
	Fit string `json:"fit,omitempty"`
}

// Held is a plugin that does not run because it does not fit this build, or waits for one that does not.
type Held struct {
	Why Incompatibility
	// Connections says that its manifest declares the resource capability: without it a plugin has no connections.
	Connections bool
}

// HostVersion is a release of Omniview as three numbers, so that no word of a plugin's travels in it.
type HostVersion struct {
	Major int `json:"major"`
	Minor int `json:"minor"`
	Patch int `json:"patch"`
}

// String is the release as a person reads it: 0.37 for 0.37.0, and 0.37.1.
func (v HostVersion) String() string {
	if v.Patch == 0 {
		return fmt.Sprintf("%d.%d", v.Major, v.Minor)
	}
	return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
}

// String is the host's sentence for the refusal, composed from the two numbers. It is what the log and the old shell's plugin page show; the new window words the same facts itself.
func (i Incompatibility) String() string {
	if i.WaitsFor != "" {
		if i.MinOmniview != nil {
			return "Waits for " + i.WaitsFor + ", which needs a newer Omniview."
		}
		return "Waits for " + i.WaitsFor + ", which needs an update."
	}
	if i.MinOmniview != nil {
		return "Needs Omniview " + i.MinOmniview.String() + " or newer. Update Omniview, or install an earlier version of this plugin."
	}
	if i.Wire || i.Contract {
		return IncompatibleSentence
	}
	return fmt.Sprintf("%s It uses plugin protocol %d; this Omniview accepts %s.", IncompatibleSentence, i.PluginProtocol, i.Accepted)
}

// Unfit is why a plugin's contract.json does not fit this build. It is apart from Incompatibility because it holds names,
// and the facts that travel with `plugin/unloaded` hold none.
type Unfit struct {
	// Fit is the check's word (contract.Fit: too-new, too-old, missing).
	Fit string `json:"fit"`
	// Lacks are the first of what this build does not offer, and More the number of the rest.
	Lacks []Lack `json:"lacks,omitempty"`
	More  int    `json:"more,omitempty"`
}

// Lack is one thing a plugin uses that this build does not offer: a surface, or an item of one. Needs and Has are the
// revisions where the plugin needs a later one. The names are of the format of facts, which holds no free text.
type Lack struct {
	Surface string `json:"surface"`
	Item    string `json:"item,omitempty"`
	Needs   int    `json:"needs,omitempty"`
	Has     int    `json:"has,omitempty"`
}

// IncompatibleError is the loader's typed decision that a plugin speaks a protocol this host does not run. It is found by type (IncompatibilityOf) and never by its text; its own text is the host's sentence.
type IncompatibleError struct {
	Incompatibility
	// Unfit is set where the refusal is by the plugin's contract.json; the protocol numbers then say nothing.
	Unfit *Unfit
}

func (e *IncompatibleError) Error() string {
	if e.Unfit != nil {
		words := contract.Fit(e.Unfit.Fit).Words()
		if e.WaitsFor != "" {
			return "Waits for " + e.WaitsFor + ", which " + words + "."
		}
		return "This plugin " + words + "."
	}
	return e.String()
}

// IncompatibilityOf returns the facts of a refusal by protocol number anywhere in err's chain.
func IncompatibilityOf(err error) (Incompatibility, bool) {
	var refused *IncompatibleError
	if errors.As(err, &refused) {
		return refused.Incompatibility, true
	}
	var none Incompatibility
	return none, false
}
