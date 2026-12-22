package toolcatalog

import (
	"cmp"
	"slices"
	"strings"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

// candidate is one entry that a part may hold.
type candidate struct {
	// id has no variant suffix.
	id string
	// entry is what the descriptor says: a new object, or the published one whose content still holds.
	entry *Entry
	// connections are sorted, each once, and not yet cut to the limit.
	connections []string
}

// part is the entries of one plugin, in the order of their ids.
type part struct {
	entries []*Entry
	omitted int
}

// declared is a descriptor that may become an entry.
type declared struct {
	descriptor  *sdkaction.Descriptor
	lane        Lane
	connections []string
}

// pluginPart builds the part of one plugin from the actions that its source read. previous is the part as published: what did
// not change keeps its object.
func pluginPart(plugin string, actions []declared, previous []*Entry, l limits, generation uint64) part {
	var omitted int
	if len(actions) > l.perPlugin {
		slices.SortStableFunc(actions, func(a, b declared) int {
			return cmp.Or(cmp.Compare(a.lane, b.lane), cmp.Compare(a.descriptor.ID, b.descriptor.ID))
		})
		omitted, actions = len(actions)-l.perPlugin, actions[:l.perPlugin]
	}
	candidates := make([]candidate, 0, len(actions))
	// claims holds the id that claims each MCP name. Two ids of one name are both refused.
	claims := make(map[string]string, len(actions))
	refused := map[string]bool{}
	for i := range actions {
		d := actions[i].descriptor
		digest, err := sdkaction.DescriptorDigest(*d)
		if err != nil {
			continue
		}
		id := toolID(plugin, actions[i].lane, d.ID)
		entry := published(previous, id, digest)
		if entry == nil {
			admission, admitErr := Admit(plugin, AgentView(*d), PluginKind)
			if admitErr != nil {
				continue
			}
			entry = newEntry(plugin, actions[i].lane, d.ID, d, digest, admission.MCPName)
		}
		// The host's names are not a plugin's to claim.
		if plugin == ident.HostPlugin || strings.HasPrefix(entry.mcpName, ident.HostPlugin+"_") {
			continue
		}
		if claimed, ok := claims[entry.mcpName]; ok && claimed != id {
			refused[entry.mcpName] = true
		}
		claims[entry.mcpName] = id
		candidates = append(candidates, candidate{id: id, entry: entry, connections: actions[i].connections})
	}
	candidates = slices.DeleteFunc(candidates, func(c candidate) bool { return refused[c.entry.mcpName] })
	return part{entries: merge(candidates, previous, l.connections, generation), omitted: omitted}
}

// hostPart builds the part of the host's families.
func hostPart(tools []familyTool, previous []*Entry, l limits, generation uint64) part {
	candidates := make([]candidate, 0, len(tools))
	// claims counts the tools of each MCP name. Two host tools of one name are both refused.
	claims := make(map[string]int, len(tools))
	for i := range tools {
		tool := &tools[i].tool
		if !Eligible(&tool.Descriptor) || tool.Handler == nil {
			continue
		}
		digest, err := sdkaction.DescriptorDigest(tool.Descriptor)
		if err != nil {
			continue
		}
		entry := published(previous, tool.ID, digest)
		if entry == nil || entry.Plugin != tools[i].family {
			admission, admitErr := Admit(tools[i].family, tool.Descriptor, HostKind)
			if admitErr != nil {
				continue
			}
			entry = newEntry(tools[i].family, LaneHost, hostLocalName(tool.ID), &tool.Descriptor, digest, admission.MCPName)
		}
		claims[entry.mcpName]++
		candidates = append(candidates, candidate{id: tool.ID, entry: entry, connections: nil})
	}
	candidates = slices.DeleteFunc(candidates, func(c candidate) bool { return claims[c.entry.mcpName] > 1 })
	var omitted int
	if len(candidates) > l.perPlugin {
		slices.SortFunc(candidates, func(a, b candidate) int { return cmp.Compare(a.id, b.id) })
		omitted, candidates = len(candidates)-l.perPlugin, candidates[:l.perPlugin]
	}
	return part{entries: merge(candidates, previous, l.connections, generation), omitted: omitted}
}

// newEntry is what a descriptor says of an entry of the connection, plugin and host lanes. merge gives it its id, its
// connections and its generation.
func newEntry(plugin string, lane Lane, name string, d *sdkaction.Descriptor, digest, mcpName string) *Entry {
	retained := d.Clone()
	title := titleText(d.Label)
	if title == "" {
		title = titleText(name)
	}
	return &Entry{
		ID: "", Plugin: plugin, Lane: lane, Name: name, Title: title, Summary: summaryText(d.Description),
		Keywords: keywordList(d.Keywords), Resource: nil, Effect: d.Effect,
		Hints: Hints{
			ReadOnly: d.Effect == sdkaction.EffectRead, Destructive: d.Effect == sdkaction.EffectDestructive,
			Idempotent: d.Idempotent, OpenWorld: d.OpenWorld,
		},
		TrustedRead: trustedRead(lane, name, d.Effect), Scope: d.Scope, Owner: d.ConnectionOwner,
		Connections: nil, MoreConnections: 0, PolicyKey: policyKey(lane, plugin, name), Digest: digest, Generation: 0,
		descriptor: &retained, mcpName: mcpName,
	}
}

// lookup finds the entry of id in entries, which are in the order of their ids.
func lookup(entries []*Entry, id string) *Entry {
	at, found := slices.BinarySearchFunc(entries, id, func(e *Entry, id string) int { return cmp.Compare(e.ID, id) })
	if !found {
		return nil
	}
	return entries[at]
}

// published is the entry that was published for the descriptor of digest under id, alone or as a variant.
func published(previous []*Entry, id, digest string) *Entry {
	for _, name := range [...]string{id, variantID(id, digest)} {
		if entry := lookup(previous, name); entry != nil && entry.Digest == digest {
			return entry
		}
	}
	return nil
}

// merge makes the entries of the candidates: one for each id and digest, over the connections of all of them. When one id has
// several digests each takes its variant suffix. An entry whose digest and connections are those of the published one is
// that one, and a part with nothing new is previous itself.
func merge(candidates []candidate, previous []*Entry, maxConnections int, generation uint64) []*Entry {
	slices.SortStableFunc(candidates, func(a, b candidate) int {
		return cmp.Or(cmp.Compare(a.id, b.id), cmp.Compare(a.entry.Digest, b.entry.Digest))
	})
	entries := make([]*Entry, 0, len(candidates))
	for first := 0; first < len(candidates); {
		id := candidates[first].id
		end := first + 1
		for end < len(candidates) && candidates[end].id == id {
			end++
		}
		variants := candidates[first].entry.Digest != candidates[end-1].entry.Digest
		for first < end {
			content := candidates[first].entry
			next := first + 1
			for next < end && candidates[next].entry.Digest == content.Digest {
				next++
			}
			name := id
			if variants {
				name = variantID(id, content.Digest)
			}
			entries = append(entries, settle(content, name, joinedConnections(candidates[first:next]), previous, maxConnections, generation))
			first = next
		}
	}
	slices.SortFunc(entries, func(a, b *Entry) int { return cmp.Compare(a.ID, b.ID) })
	if slices.Equal(entries, previous) {
		return previous
	}
	return entries
}

// joinedConnections are the connections of all the candidates of one entry, sorted, each once. One candidate's are shared.
func joinedConnections(run []candidate) []string {
	if len(run) == 1 {
		return run[0].connections
	}
	var all []string
	for i := range run {
		all = append(all, run[i].connections...)
	}
	slices.Sort(all)
	return slices.Compact(all)
}

// settle is the entry of content under id on connections: the published one if it says the same, else an object of this
// generation. A published object is never written.
func settle(content *Entry, id string, connections []string, previous []*Entry, maxConnections int, generation uint64) *Entry {
	more := max(len(connections)-maxConnections, 0)
	connections = slices.Clip(connections[:len(connections)-more])
	if old := lookup(previous, id); old != nil && old.Digest == content.Digest && old.MoreConnections == more &&
		slices.Equal(old.Connections, connections) {
		return old
	}
	entry := content
	if content.Generation != 0 {
		changed := *content
		entry = &changed
	}
	entry.ID, entry.Connections, entry.MoreConnections, entry.Generation = id, connections, more, generation
	return entry
}
