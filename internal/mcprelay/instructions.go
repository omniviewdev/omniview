package mcprelay

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
)

// Only the host writes outside the envelopes, including their source and kind attributes.
const (
	hostTextMax     = 2 << 10
	pluginTextMax   = 1 << 10 // the complete encoded body, including field labels
	pluginFieldMax  = 64      // each encoded display name and version
	instructionsMax = 8 << 10 // including all framing

	// Even a long list must leave room for the first plugins' text. The list may use any space left over.
	listReserveMax    = 512
	pluginHeaderLead  = "\n\nPlugin "
	pluginHeaderTrail = " (data follows):\n"
	unshownHeader     = "\n\nText is not shown for the following plugin IDs:\n"
	countLead         = "\n\n"
	countTrail        = " plugins not shown."
)

func quoteInstruction(body string) string {
	return agentout.Quote(agentout.Source{Plugin: "plugin", Kind: "instructions", Connection: ""}, body)
}

// IDs are 1–63 lowercase ASCII letters or digits, with single dots or hyphens allowed inside.
// Reject rather than rewriting an ID into another plugin's name.
func validInstructionID(id string) bool {
	const maxID = 63
	if len(id) == 0 || len(id) > maxID {
		return false
	}
	for i := range len(id) {
		c := id[i]
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			continue
		}
		if i == 0 || i == len(id)-1 || c != '-' && (c != '.' || id[i-1] == '.') {
			return false
		}
	}
	return true
}

// PluginText is the text of one plugin as the composer is given it. The fields are the plugin's own; the composer treats
// every one of them as data.
type PluginText struct {
	// PluginID is the plugin's canonical ID. The composer counts invalid IDs without printing them.
	PluginID string
	// DisplayName is the name that a person reads for the plugin.
	DisplayName string
	// Version is the version of the plugin.
	Version string
	// Text is what the plugin tells an agent.
	Text string
}

// InstructionSource gives the composer the text of the plugins that may be shown.
// The PR that serves the instructions resource will add a pointer to it for unshown plugins.
type InstructionSource interface {
	// PluginTexts must return a cached, immutable snapshot without blocking. Include each plugin that is on in both
	// the agent policy and the plugin manager and has a valid pack once. The composer orders them.
	PluginTexts() []PluginText
	// Subscribe calls changed after PluginTexts changed, and answers the function that stops it.
	Subscribe(changed func()) func()
}

// composeInstructions keeps the host whole and admits plugins in ID order. An oversized body is listed, never cut.
// Count the IDs first so we need not build any more blocks once the next one will not fit the total budget.
func composeInstructions(plugins []PluginText) string {
	sorted := make([]*PluginText, 0, len(plugins))
	listBytes, skipped := 0, 0
	for i := range plugins {
		p := &plugins[i]
		if !validInstructionID(p.PluginID) {
			skipped++
			continue
		}
		if strings.TrimSpace(p.Text) != "" {
			sorted = append(sorted, p)
			listBytes += len(p.PluginID) + 1
		}
	}
	if len(sorted) == 0 && skipped == 0 {
		return hostText()
	}
	slices.SortFunc(sorted, func(a, b *PluginText) int { return strings.Compare(a.PluginID, b.PluginID) })

	var out strings.Builder
	out.Grow(instructionsMax)
	out.WriteString(hostText())
	envelopeBytes := len(quoteInstruction(""))
	unshown, listBytes := admit(&out, sorted, listBytes, skipped, envelopeBytes)
	writeUnshown(&out, unshown, listBytes, skipped, envelopeBytes)
	return out.String()
}

// listBytes includes a newline per ID. Only the separators between IDs will be written.
func tailBytes(listBytes, skipped, envelopeBytes int) int {
	size := 0
	if listBytes > 0 {
		size = len(unshownHeader) + envelopeBytes + listBytes - 1
	}
	if skipped > 0 {
		size += len(countLead) + len(strconv.Itoa(skipped)) + len(countTrail)
	}
	return size
}

func admit(out *strings.Builder, sorted []*PluginText, listBytes, skipped, envelopeBytes int) ([]*PluginText, int) {
	unshown := sorted[:0]
	for i, p := range sorted {
		remaining := listBytes - len(p.PluginID) - 1
		reserve := min(listReserveMax, tailBytes(remaining, skipped, envelopeBytes))
		ordinal := strconv.Itoa(i - len(unshown) + 1)
		room := instructionsMax - out.Len() - reserve - len(pluginHeaderLead) - len(ordinal) - len(pluginHeaderTrail) - envelopeBytes
		body, size := pluginBlock(p, room)
		if size > pluginTextMax {
			unshown = append(unshown, p)
			continue
		}
		if size > room {
			return append(unshown, sorted[i:]...), listBytes
		}
		out.WriteString(pluginHeaderLead)
		out.WriteString(ordinal)
		out.WriteString(pluginHeaderTrail)
		out.WriteString(quoteInstruction(body))
		listBytes = remaining
	}
	return unshown, listBytes
}

// writeUnshown fits whole IDs in one envelope. Count any that do not fit along with invalid IDs.
func writeUnshown(out *strings.Builder, unshown []*PluginText, listBytes, skipped, envelopeBytes int) {
	room := instructionsMax - out.Len()
	if tailBytes(listBytes, skipped, envelopeBytes) > room {
		// Reserve the count before filling the remainder with whole IDs.
		room -= tailBytes(0, skipped+len(unshown), envelopeBytes)
		listBytes = 0
		for i, p := range unshown {
			next := listBytes + len(p.PluginID) + 1
			if tailBytes(next, 0, envelopeBytes) > room {
				skipped += len(unshown) - i
				unshown = unshown[:i]
				break
			}
			listBytes = next
		}
	}
	if len(unshown) > 0 {
		var ids strings.Builder
		ids.Grow(listBytes - 1)
		for i, p := range unshown {
			if i > 0 {
				ids.WriteByte('\n')
			}
			ids.WriteString(p.PluginID)
		}
		out.WriteString(unshownHeader)
		out.WriteString(quoteInstruction(ids.String()))
	}
	if skipped > 0 {
		out.WriteString(countLead)
		out.WriteString(strconv.Itoa(skipped))
		out.WriteString(countTrail)
	}
}

// instructionField measures each field as Quote will write it. Plain also keeps a terminal sequence in one field
// from consuming the start of the next. Printable ASCII without a tag opener needs no intermediate copy.
func instructionField(value string) string {
	value = agentout.Redact(value)
	for i := range len(value) {
		if c := value[i]; c < ' ' && c != '\n' && c != '\t' || c >= 0x7f || c == '<' {
			return agentout.Plain(value)
		}
	}
	return value
}

// pluginBlock returns the encoded size even when the body would not fit. Each field starts after a fixed label,
// so no tag can span fields. Quote adds only the fixed envelope to the already cleaned and escaped body.
func pluginBlock(p *PluginText, room int) (string, int) {
	const idLabel, textLabel = "ID: ", "\nText: "
	text := instructionField(p.Text)
	size := len(idLabel) + len(p.PluginID) + len(textLabel) + len(text)
	if size > pluginTextMax {
		return "", size
	}
	nameLabel, name := "\nName: ", instructionField(p.DisplayName)
	if name == "" || len(name) > pluginFieldMax {
		nameLabel, name = "", ""
	}
	versionLabel, version := "\nVersion: ", instructionField(p.Version)
	if version == "" || len(version) > pluginFieldMax {
		versionLabel, version = "", ""
	}
	size += len(nameLabel) + len(name) + len(versionLabel) + len(version)
	if size > min(pluginTextMax, room) {
		return "", size
	}
	return idLabel + p.PluginID + nameLabel + name + versionLabel + version + textLabel + text, size
}

// currentInstructions is the text that the relay composed last.
func (r *Relay) currentInstructions() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.instructionsText
}

// instructionsChanged records that the source changed, and asks for the coalesced pass that composes.
func (r *Relay) instructionsChanged() {
	r.instructionsDirty.Store(true)
	r.requestDiscovery()
}

// Discovery holds resyncMu until all passes finish, including during shutdown. Bound the wait for the source by
// the pass's own context. A stalled source can leave at most one outstanding read; it can never publish a late result.
func (r *Relay) recomposeInstructions(ctx context.Context) {
	if !r.instructionsDirty.Swap(false) {
		return
	}
	if ctx.Err() != nil || r.instructionsReading.Swap(true) {
		r.instructionsDirty.Store(true)
		return
	}
	var plugins []PluginText
	var failed bool
	done := make(chan struct{})
	go func() {
		defer func() {
			failed = recover() != nil
			r.instructionsReading.Store(false)
			close(done)
		}()
		plugins = r.instructionSource.PluginTexts()
	}()
	select {
	case <-ctx.Done():
		r.instructionsDirty.Store(true)
		return
	case <-done:
		if failed {
			r.log.Warnw(ctx, "mcp relay: instruction source panicked; keeping previous instructions")
			return
		}
	}
	if ctx.Err() != nil {
		r.instructionsDirty.Store(true)
		return
	}
	text := composeInstructions(plugins)
	r.mu.Lock()
	r.instructionsText = text
	r.mu.Unlock()
}
