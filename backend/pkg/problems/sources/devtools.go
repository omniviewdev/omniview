package sources

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/devtools"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// DevtoolsSource is the name of the source in the list.
const DevtoolsSource = "devtools"

const (
	// devPage is the page of the host that has the output of a linked plugin.
	devPage = "dev-plugins"
	// maxProblems is the most problems of one plugin that are rows, and the others bound one text of them.
	maxProblems      = 500
	maxMessageBytes  = 1000
	maxLocationBytes = 400
	maxToolBytes     = 32
	maxErrorBytes    = 480
)

// DevtoolsConfig is what the source of linked plugins needs.
type DevtoolsConfig struct {
	Registry Registry
	Plugins  func() []devtools.Plugin
}

// Devtools is the source of the problems of plugins linked from a checkout.
type Devtools struct {
	config DevtoolsConfig
	run    *runner
	// vite are the keys of the rows that Vite's problems made. It is of the one read that runs.
	vite map[string]bool
}

// NewDevtools reads the linked plugins now and after each Changed.
func NewDevtools(config DevtoolsConfig) *Devtools {
	d := &Devtools{config: config, run: newRunner()}
	d.run.serve(d.read)
	return d
}

// Changed says that a linked plugin may be in another state. It does not block.
func (d *Devtools) Changed() { d.run.changed() }

// Close ends the source.
func (d *Devtools) Close() { d.run.close() }

// bounded is a text of a tool as one clean line of at most limit bytes.
func bounded(text string, limit int) string {
	if len(text) > limit {
		for limit > 0 && !utf8.RuneStart(text[limit]) {
			limit--
		}
		text = text[:limit]
	}
	return strings.TrimSpace(clean(text))
}

// toolLabel is the word a problem is listed by: the tool that found it and how bad it is, or how bad alone.
func toolLabel(tool string, warning bool) string {
	switch tool {
	case "go-build":
		tool = "Go build"
	case "vite":
		tool = "Vite"
	case "theme":
		tool = "Theme"
	}
	how := "error"
	if warning {
		how = warningWord
	}
	if tool == "" {
		return strings.ToUpper(how[:1]) + how[1:]
	}
	return tool + " " + how
}

func (d *Devtools) read(context.Context) {
	// linked are the plugins whose problems may have been fixed: one that was stopped or unlinked fixed nothing. One is
	// true where that was seen: the plugin is ready, and every problem of it that is left is a row.
	linked := map[string]bool{}
	var records []problems.Record
	vite := map[string]bool{}
	for _, plugin := range d.config.Plugins() {
		if plugin.Phase != devtools.PhaseStopped {
			linked[plugin.ID] = plugin.Phase == devtools.PhaseReady && len(plugin.Problems) <= maxProblems
		}
		records = append(records, rows(&plugin, vite)...)
	}
	d.run.publish(d.config.Registry, sourceOf(DevtoolsSource), records, func(key string) (bool, bool) {
		id, _, _ := strings.Cut(strings.TrimPrefix(key, DevtoolsSource+":"), "\x00")
		ready, cools := linked[id]
		if d.vite[key] {
			// Nothing proves that Vite read the file again: it says a hot update before it does, and a server that was
			// started anew is ready having read nothing.
			vite[key], ready = true, false
		}
		return cools, ready
	})
	d.vite = vite
}

// rows are the rows of one linked plugin: one for each problem a tool left, and, for one that failed with none, one in
// the host's sentence. The keys of the rows of Vite's problems are put into vite.
func rows(plugin *devtools.Plugin, vite map[string]bool) []problems.Record {
	name := cmp.Or(bounded(plugin.Name, maxMessageBytes), plugin.ID)
	row := func(identity, label, title string, how severity.Severity) problems.Record {
		sum := sha256.Sum256([]byte(identity))
		return problems.Record{ //nolint:exhaustruct // A problem of a source has no resource, check or evidence.
			Key:      DevtoolsSource + ":" + plugin.ID + "\x00" + hex.EncodeToString(sum[:16]),
			Subject:  problems.Subject{Kind: problems.SubjectPage, Plugin: plugin.ID, Page: devPage}, //nolint:exhaustruct // Of a page.
			Severity: how, Label: label, Title: name + ": " + title, SourceName: name, TargetName: name,
		}
	}
	var out []problems.Record
	// seen numbers the problems that say the same, so that two that are alike are two rows.
	seen := map[string]int{}
	for _, problem := range plugin.Problems[:min(len(plugin.Problems), maxProblems)] {
		message := bounded(problem.Message, maxMessageBytes)
		if message == "" {
			continue
		}
		tool, location := bounded(problem.Source, maxToolBytes), bounded(problem.Location, maxLocationBytes)
		warning := problem.Severity == warningWord
		how := severity.Error
		if warning {
			how = severity.Warning
		}
		identity := strings.Join([]string{tool, string(how), location, message}, "\x00")
		title := message
		if location != "" {
			title += " (" + location + ")"
		}
		out = append(out, row(identity+"\x00"+strconv.Itoa(seen[identity]), toolLabel(tool, warning), title, how))
		if tool == "vite" {
			vite[out[len(out)-1].Key] = true
		}
		seen[identity]++
	}
	if sentence := bounded(plugin.Error, maxErrorBytes); len(out) == 0 && plugin.Phase == devtools.PhaseFailed && sentence != "" {
		out = append(out, row("", "Failed", sentence, severity.Error))
	}
	return out
}
