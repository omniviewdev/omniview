package exec

import (
	"bytes"
	"maps"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/internal/shellenv"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A shell inside a resource is started by its provider, in a command of the provider's own (the handler's DefaultCommand), so the host cannot
// choose the shell. It tells the provider which shells the person wants tried, and reads which one started:
//
//   - remoteShellsLabel is the session label in which the host sends the setting terminal.remoteShells, the shells to try in order, separated
//     by spaces. A provider that does not read it ignores it.
//   - A provider's command may report the shell it chose as its very first output: ESC ] 6973 ; omniview-shell ; key=value ... BEL, with the
//     keys shell (the name it tried), path (where the resource has it), target (the file the path resolves to) and missing (the names it tried
//     before, which the resource does not have, separated by commas). The host reads the report only at the start of the session's output, where
//     only the provider's command writes, removes it, and gives it to the window. A report anywhere else is output, which a terminal ignores.
const (
	settingRemoteShells = "terminal.remoteShells"
	remoteShellsLabel   = "omniview.shells"
)

// withRemoteShells is labels with the shells the person wants tried in a session inside a resource. No settings is the default list. The labels
// of the caller are not changed.
func (c *controller) withRemoteShells(labels map[string]string) (map[string]string, error) {
	value := shellenv.DefaultRemoteShells
	if c.settingsProvider != nil {
		var err error
		if value, err = c.settingsProvider.GetString(settingRemoteShells); err != nil {
			return nil, resourcev2.NewError("UNAVAILABLE", "Cannot read the Remote Shells setting.")
		}
	}
	shells, err := shellenv.RemoteShells(value)
	if err != nil {
		return nil, resourcev2.NewError("INVALID_REQUEST", "The Remote Shells setting is not a list of shells. Correct it in Settings.")
	}
	labels = maps.Clone(labels)
	if labels == nil {
		labels = make(map[string]string, 1)
	}
	labels[remoteShellsLabel] = strings.Join(shells, " ")
	return labels, nil
}

// ResourceShellIdentity is what a provider's command said of the shell it started inside the resource.
type ResourceShellIdentity struct {
	// Name is the shell as it was tried: `bash`, `sh`, or a path.
	Name string `json:"name"`
	// Path is where the resource has it.
	Path string `json:"path"`
	// Target is the file that Path resolves to when it is another one (/bin/sh to /bin/busybox). Empty otherwise.
	Target string `json:"target,omitempty"`
	// Missing are the shells tried before it, in order, which the resource does not have.
	Missing []string `json:"missing,omitempty"`
}

const shellReportPrefix = "\x1b]6973;omniview-shell;"

// shellReportLimit is the most bytes a report may take, terminator included.
const shellReportLimit = 1024

// takeShellReport reads the report that data starts with, and returns what follows it. Data that does not start with a whole, valid report is
// returned as it is, with no identity: a terminal draws nothing of an OSC sequence it does not know.
func takeShellReport(data []byte) (*ResourceShellIdentity, []byte) {
	if len(data) < len(shellReportPrefix) || string(data[:len(shellReportPrefix)]) != shellReportPrefix {
		return nil, data
	}
	end := bytes.IndexByte(data[:min(len(data), shellReportLimit)], '\a')
	if end < 0 {
		return nil, data
	}
	identity := parseShellReport(string(data[len(shellReportPrefix):end]))
	if identity == nil {
		return nil, data
	}
	return identity, data[end+1:]
}

func parseShellReport(fields string) *ResourceShellIdentity {
	var identity ResourceShellIdentity
	for field := range strings.SplitSeq(fields, ";") {
		key, value, ok := strings.Cut(field, "=")
		if !ok || !reportValue(value) {
			return nil
		}
		switch key {
		case "shell":
			identity.Name = value
		case "path":
			identity.Path = value
		case "target":
			identity.Target = value
		case "missing":
			if value != "" {
				identity.Missing = strings.Split(value, ",")
			}
		}
	}
	if identity.Name == "" || identity.Path == "" || slices.Contains(identity.Missing, "") {
		return nil
	}
	if identity.Target == identity.Path {
		identity.Target = ""
	}
	return &identity
}

// reportValue says that a value of a report is made only of the characters of shell names and paths, and of the commas between names.
func reportValue(value string) bool {
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("._+-/,", r) {
			return false
		}
	}
	return true
}

// identify takes the provider's report from the first output of a shell, which is the replay and then the frames, in that order. It returns the output
// without the report, and false (with the output unchanged) while the output may be a report of which the rest has not come: the caller holds it until
// more comes, or until the shell ends (end), when it is output as it is. Protected by controller.mu.
func (o *shellOutput) identify(data []byte, end bool) ([]byte, bool) {
	if o.examined || len(data) == 0 {
		return data, true
	}
	if !end && partialShellReport(data) {
		return data, false
	}
	o.examined = true
	o.shell, data = takeShellReport(data)
	return data, true
}

// partialShellReport says that data may be the start of a report: it starts as one does, has no terminator, and is under the limit.
func partialShellReport(data []byte) bool {
	n := min(len(data), len(shellReportPrefix))
	return string(data[:n]) == shellReportPrefix[:n] && len(data) < shellReportLimit && bytes.IndexByte(data, '\a') < 0
}

// takeShell is the identity the window has not been given yet. Protected by controller.mu.
func (o *shellOutput) takeShell() *ResourceShellIdentity {
	if o.shell == nil || o.shellSent {
		return nil
	}
	o.shellSent = true
	return o.shell
}
