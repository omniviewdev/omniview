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
	// connections are the sorted, cut connections of the entry, and more counts those the limit left out.
	connections []string
	offline     []string
	more        int
	// family is the position of the host family that declares a host tool.
	family int
}

// firstIDsSlack is how many times its limit firstIDs holds before it cuts, so that it sorts once for each limit of ids.
const firstIDsSlack = 2

// firstIDs keeps the limit first of the ids it is given, each once, and never holds twice as many.
type firstIDs struct {
	limit int
	kept  []string
}

func (f *firstIDs) add(id string) {
	f.kept = append(f.kept, id)
	if len(f.kept) >= max(firstIDsSlack*f.limit, 1) {
		f.cut()
	}
}

func (f *firstIDs) cut() {
	slices.Sort(f.kept)
	f.kept = slices.Compact(f.kept)
	f.kept = f.kept[:min(len(f.kept), f.limit)]
}

// sorted is the ids that were kept, in order, in a slice of their own size.
func (f *firstIDs) sorted() []string {
	f.cut()
	out := make([]string, len(f.kept))
	copy(out, f.kept)
	return out
}

// part is the entries of one plugin, in the order of their ids.
type part struct {
	entries []*Entry
	omitted int
	// gaps is what is missing of the plugin.
	gaps gapSet
	// offered is, for the host's part only, the offering of each tool that one family can run.
	offered map[offering]offer
}

// gapSet is what is missing, each gap once with all that it is of.
type gapSet map[Gap]Missing

func (s *gapSet) add(gap Gap, missing Missing) {
	if *s == nil {
		*s = gapSet{}
	}
	(*s)[gap] |= missing
}

// leftOut adds an entry that has no place in the index, on each connection that it runs on.
func (s *gapSet) leftOut(entry *Entry) {
	gap := Gap{Plugin: entry.Plugin, Owner: entry.Owner, Connection: "", Type: ""}
	if entry.Resource != nil {
		gap.Type = entry.Resource.Type
	}
	missing := MissingEntries
	if entry.Lane == LaneAction {
		missing |= MissingActions
	}
	if len(entry.Connections) == 0 && len(entry.offline) == 0 {
		s.add(gap, missing)
		return
	}
	for _, connections := range [...][]string{entry.Connections, entry.offline} {
		for _, connection := range connections {
			gap.Connection = connection
			s.add(gap, missing)
		}
	}
}

// offering is one tool as a family declares it.
type offering struct{ id, digest string }

// offer is the family that offers a tool, by its position, and the generation from which it has without a break.
type offer struct {
	family int
	since  uint64
}

// declared is a descriptor that may become an entry.
type declared struct {
	descriptor  *sdkaction.Descriptor
	lane        Lane
	connections []string
	offline     []string
	more        int
}

// selection is what of one plugin's declarations the index has room for, and how many it leaves out.
type selection struct {
	actions []declared
	omitted int
	gaps    gapSet
}

// within is at most limit of the declarations that each yields, the first by id. Declarations of one id claim one name and
// are judged against each other, so an id is kept with all of its declarations or with none. It passes over them at most
// four times and holds no more than about twice limit ids to choose by. leftOut, where set, is given each of the others.
func within(limit int, each func(yield func(declared)), leftOut func(declared)) selection {
	total := 0
	each(func(declared) { total++ })
	below := ""
	if total > limit {
		below = firstLeftOut(limit, each)
	}
	out := make([]declared, 0, min(total, limit))
	each(func(d declared) {
		if total <= limit || d.descriptor.ID < below {
			out = append(out, d)
		} else if leftOut != nil {
			leftOut(d)
		}
	})
	return selection{actions: out, omitted: total - len(out), gaps: nil}
}

// firstLeftOut is the first id whose declarations, with those of the ids before it, are more than limit.
func firstLeftOut(limit int, each func(yield func(declared))) string {
	first := firstIDs{limit: limit + 1, kept: nil}
	each(func(d declared) { first.add(d.descriptor.ID) })
	ids := first.sorted()
	declarations := make(map[string]int, len(ids))
	for _, id := range ids {
		declarations[id] = 0
	}
	each(func(d declared) {
		if _, ok := declarations[d.descriptor.ID]; ok {
			declarations[d.descriptor.ID]++
		}
	})
	kept := 0
	for _, id := range ids {
		if kept += declarations[id]; kept > limit {
			return id
		}
	}
	return ""
}

// pluginPart builds the part of one plugin from the actions that its source read. previous is the part as published: what did
// not change keeps its object.
func pluginPart(plugin string, read selection, previous []*Entry, maxConnections int, generation uint64) part {
	actions := read.actions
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
		candidates = append(candidates, candidate{
			id: id, entry: entry, connections: actions[i].connections,
			offline: actions[i].offline, more: actions[i].more, family: 0,
		})
	}
	candidates = slices.DeleteFunc(candidates, func(c candidate) bool { return refused[c.entry.mcpName] })
	return part{entries: merge(candidates, previous, maxConnections, generation), omitted: read.omitted, gaps: read.gaps, offered: nil}
}

// hostEntry is the entry of one eligible tool of a family, or nil when nothing can run it: the published one when the tool
// is as it was.
func hostEntry(family string, tool *HostTool, digest string, previous []*Entry) *Entry {
	if entry := published(previous, tool.ID, digest); entry != nil && entry.Plugin == family {
		return entry
	}
	admission, admitErr := Admit(family, tool.Descriptor, HostKind)
	if admitErr != nil {
		return nil
	}
	// The relay runs no host tool whose arguments it cannot check.
	if _, inputErr := sdkaction.CompileSchema(*tool.ParamsSchema); inputErr != nil {
		return nil
	}
	return newEntry(family, LaneHost, hostLocalName(tool.ID), &tool.Descriptor, digest, admission.MCPName)
}

// hostPart builds the part of the host's families.
func hostPart(families []Family, previous part, l limits, generation uint64) part {
	total := 0
	for _, family := range families {
		total += len(family.Tools)
	}
	candidates := make([]candidate, 0, total)
	// claims counts the tools of each MCP name. Two host tools of one name are both refused.
	claims := make(map[string]int, total)
	for position, family := range families {
		for i := range family.Tools {
			tool := &family.Tools[i]
			if !Eligible(&tool.Descriptor) || tool.Handler == nil {
				continue
			}
			digest, err := sdkaction.DescriptorDigest(tool.Descriptor)
			if err != nil {
				continue
			}
			if entry := hostEntry(family.ID, tool, digest, previous.entries); entry != nil {
				claims[entry.mcpName]++
				candidates = append(candidates, candidate{id: tool.ID, entry: entry, connections: nil, offline: nil, more: 0, family: position})
			}
		}
	}
	candidates = slices.DeleteFunc(candidates, func(c candidate) bool { return claims[c.entry.mcpName] > 1 })
	// Before the cut to the index's room: the relay lists and runs a tool that the index has none for.
	offered := make(map[offering]offer, len(candidates))
	for _, c := range candidates {
		key := offering{id: c.id, digest: c.entry.Digest}
		kept, stayed := previous.offered[key]
		if !stayed || kept.family != c.family {
			kept = offer{family: c.family, since: generation}
		}
		offered[key] = kept
	}
	var omitted int
	var gaps gapSet
	if len(candidates) > l.perPlugin {
		slices.SortFunc(candidates, func(a, b candidate) int { return cmp.Compare(a.id, b.id) })
		for _, c := range candidates[l.perPlugin:] {
			gaps.leftOut(c.entry)
		}
		omitted, candidates = len(candidates)-l.perPlugin, candidates[:l.perPlugin]
	}
	return part{entries: merge(candidates, previous.entries, l.connections, generation), omitted: omitted, gaps: gaps, offered: offered}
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
		descriptor: &retained, mcpName: mcpName, variant: "",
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
		if entry := lookup(previous, name); entry != nil && entry.content() == digest {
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
		return cmp.Or(cmp.Compare(a.id, b.id), cmp.Compare(a.entry.content(), b.entry.content()))
	})
	entries := make([]*Entry, 0, len(candidates))
	for first := 0; first < len(candidates); {
		id := candidates[first].id
		end := first + 1
		for end < len(candidates) && candidates[end].id == id {
			end++
		}
		variants := candidates[first].entry.content() != candidates[end-1].entry.content()
		for first < end {
			content := candidates[first].entry
			next := first + 1
			for next < end && candidates[next].entry.content() == content.content() {
				next++
			}
			name := id
			if variants {
				name = variantID(id, content.content())
			}
			connections, more := joinedConnections(candidates[first:next], maxConnections)
			offline := joinedOffline(candidates[first:next], maxConnections)
			entries = append(entries, settle(content, name, connections, offline, more, previous, generation))
			first = next
		}
	}
	slices.SortFunc(entries, func(a, b *Entry) int { return cmp.Compare(a.ID, b.ID) })
	if slices.Equal(entries, previous) {
		return previous
	}
	return entries
}

// joinedConnections are the connections of all the candidates of one entry, sorted, each once, cut to the limit, and how
// many it left out. One candidate's are shared.
func joinedConnections(run []candidate, limit int) ([]string, int) {
	if len(run) == 1 {
		return run[0].connections, run[0].more
	}
	// Each candidate's are cut already: the union is bounded by the limit for each.
	var all []string
	more := 0
	for i := range run {
		all = append(all, run[i].connections...)
		more = max(more, run[i].more)
	}
	slices.Sort(all)
	all = slices.Compact(all)
	over := max(len(all)-limit, 0)
	joined := make([]string, len(all)-over)
	copy(joined, all)
	return joined, more + over
}

// joinedOffline are the connections that are not connected of all the candidates of one entry, sorted, each once, cut to
// the limit. One candidate's are shared.
func joinedOffline(run []candidate, limit int) []string {
	if len(run) == 1 {
		return run[0].offline
	}
	all := firstIDs{limit: limit, kept: nil}
	for i := range run {
		for _, connection := range run[i].offline {
			all.add(connection)
		}
	}
	return all.sorted()
}

// settle is the entry of content under id on connections: the published one if it says the same, else an object of this
// generation. A published object is never written.
func settle(content *Entry, id string, connections, offline []string, more int, previous []*Entry, generation uint64) *Entry {
	if old := lookup(previous, id); old != nil && old.content() == content.content() && old.MoreConnections == more &&
		slices.Equal(old.Connections, connections) && slices.Equal(old.offline, offline) && sameFacet(old.Resource, content.Resource) {
		return old
	}
	entry := content
	if content.Generation != 0 {
		changed := *content
		entry = &changed
	}
	entry.ID, entry.Connections, entry.MoreConnections, entry.Generation = id, connections, more, generation
	entry.offline = offline
	entry.words = wordsOfEntry(entry)
	return entry
}
