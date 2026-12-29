package derived

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/visualassets"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// loadedPack is a pack with its assets stored.
type loadedPack struct {
	pack   *visuals.Pack
	assets map[string]*assetRef
	issues []Issue
	// failure is set for a pack file that did not parse; it contributes nothing.
	failure string
	file    string
}

// typeEntry is one compiled pack type style.
type typeEntry struct {
	provider string
	pattern  string
	spec     specificity
	pack     string
	index    int
	style    visuals.Style
	asset    *assetRef
	// user: the person's own, which goes before a pack's of the same specificity.
	user bool
}

func (t *typeEntry) hasIcon() bool { return t.style.Icon != "" || t.asset != nil }

// typeInfo is a resource type the store knows: from a catalog, an entity or a pack that names it.
type typeInfo struct {
	provider  string
	typ       string
	visualKey string
	label     string
	facts     []resourcev2.FactField
	dims      []string
	parts     []string
	style     *VisualStyle
	// met says that a catalog or an entity told of the type. One that only a pack names is styled and nothing else.
	met bool
	// declared says that a catalog told of the type, and history is its rule of what may be said of its labels.
	declared bool
	history  *resourcev2.HistoryPolicy
}

// namedEntity is a connection or a folder.
type namedEntity struct {
	key    string
	kind   visuals.TargetKind
	plugin string
	id     string
	name   string
	labels map[string]string
	look   NamedLook // of a connection
	saved  bool      // from the host's file, not from a list of its plugin
	user   *classified
	pack   *classified
	style  *VisualStyle
}

// Lookup reads a connection or folder fact: name, plugin, id and labels.
func (n *namedEntity) Lookup(field string) (Value, bool) {
	switch field {
	case nameFact:
		return stringValue(n.name), true
	case "plugin":
		return stringValue(n.plugin), true
	case "id":
		return stringValue(n.id), true
	case labelsFact:
		if n.labels != nil {
			return dictValue(n.labels), true
		}
	}
	return absent()
}

// NamedInput describes a connection or folder for SetConnections and SetFolders.
type NamedInput struct {
	ID     string
	Name   string
	Labels map[string]string
	// Look is how a connection is drawn beside the rules. A folder has none.
	Look NamedLook
}

// PackFailure is a declared pack file that did not load.
type PackFailure struct {
	File    string
	Message string
}

// SetUserRules applies the person's rule document. The images saved rules
// reference are retained under visualassets.UserRoot; unsaved rules retain
// nothing (Options.UnsavedRules).
func (e *Engine) SetUserRules(rules Rules, issues []Issue) {
	e.retainPictures(rules)
	e.mu.Lock()
	packs := !slices.Equal(e.disabled, rules.disabled) || !slices.Equal(e.userRules.overrides.types, rules.overrides.types)
	e.userRules, e.userRead = rules, slices.Clone(issues)
	e.disabled = slices.Clone(rules.disabled)
	e.recompileUser()
	if changes := rules.overrides.packChanges(e.user); packs || !maps.Equal(e.changes, changes) {
		e.changes = changes
		e.recompilePacks()
	}
	e.unlockAndWake()
}

// SettingsUnread says whether the documents that are applied stand in for saved
// ones that could not be read.
func (e *Engine) SettingsUnread(unread bool) {
	e.mu.Lock()
	changed, rules := e.settingsUnread != unread, e.userRules
	e.settingsUnread = unread
	e.mu.Unlock()
	if changed {
		e.retainPictures(rules)
	}
}

// heldPictures are the images that a document named when it was last read.
type heldPictures struct {
	named []string
	read  bool
}

// hold is the one rule for a document that names images: while it cannot be
// read, those it named last stay. False when it was never read: nobody knows
// then what it names, and nothing may be collected.
func (h *heldPictures) hold(named []string, unreadable bool) ([]string, bool) {
	if !unreadable {
		h.named, h.read = named, true
	}
	return h.named, h.read
}

// retainPictures tells the store what the person's documents name, once that is
// known of each.
func (e *Engine) retainPictures(rules Rules) {
	if e.opts.Assets == nil || e.opts.UnsavedRules {
		return
	}
	var none Overrides
	e.mu.Lock()
	ruled, rulesKnown := e.rulePictures.hold(rules.With(none).AssetIDs(), rules.unreadable || e.settingsUnread)
	typed, typesKnown := e.typePictures.hold(rules.overrides.AssetIDs(), rules.overrides.unreadable || e.settingsUnread)
	e.mu.Unlock()
	if rulesKnown && typesKnown {
		e.opts.Assets.Retain(visualassets.UserRoot, slices.Concat(ruled, typed))
	}
}

// recompileUser compiles the person's rules: after a change of them, and of the
// packs, whose images one of them may use.
func (e *Engine) recompileUser() {
	inputs := make([]compiledRule, 0, len(e.userRules.rules))
	for i := range e.userRules.rules {
		rule := &e.userRules.rules[i]
		inputs = append(inputs, compiledRule{rule: rule, pack: "", asset: e.userAsset(rule.Style.Asset)})
	}
	next, failures := compileRules(inputs, tierUser, e.user)
	e.userIssues = slices.Clone(e.userRead)
	for _, failure := range failures {
		e.userIssues = append(e.userIssues, Issue{Rule: e.userRules.indexOf(failure.id), ID: failure.id, Message: failure.message})
	}
	e.swapRules(tierUser, next)
}

// userAsset is the stored image a rule of the person's names, a mask when a pack
// ships it as one.
func (e *Engine) userAsset(id string) *assetRef {
	if id == "" || e.opts.Assets == nil {
		return nil
	}
	stored, ok := e.opts.Assets.Lookup(id)
	if !ok {
		return nil
	}
	mode := visuals.ModeImage
	for _, packs := range e.packs {
		for _, held := range packs {
			for _, asset := range held.assets {
				if asset.id == id && asset.mode == visuals.ModeMask {
					mode = visuals.ModeMask
				}
			}
		}
	}
	return &assetRef{id: stored.ID, url: stored.URL, mode: mode}
}

// userEntries are type styles of the person's among the packs'.
func (e *Engine) userEntries(types []TypeRule) []typeEntry {
	entries := make([]typeEntry, 0, len(types))
	for i, own := range types {
		entries = append(entries, typeEntry{provider: own.Target.Provider, pattern: own.Target.Type, spec: specOf(own.Target.Type),
			pack: "", index: i, style: own.Style, asset: e.userAsset(own.Style.Asset), user: true})
	}
	return entries
}

// SetPluginPacks replaces the packs a plugin ships (nil when it unloads). Pack
// images are stored, and retained under "pack:<id>", before the store changes.
func (e *Engine) SetPluginPacks(ctx context.Context, plugin string, packs []visuals.Pack, failures []PackFailure) {
	loaded := make([]*loadedPack, 0, len(packs)+len(failures))
	for i := range packs {
		pack := &packs[i]
		held := &loadedPack{pack: pack, assets: make(map[string]*assetRef, len(pack.Assets)), issues: nil, failure: "", file: ""}
		ids := make([]string, 0, len(pack.Assets))
		for _, asset := range pack.Assets {
			if e.opts.Assets == nil {
				continue
			}
			stored, err := e.opts.Assets.Put(ctx, asset.File, asset.Data, visualassets.Side)
			if err != nil {
				held.issues = append(held.issues, Issue{Rule: -1, ID: "", Message: fmt.Sprintf("Asset %q could not be stored: %s.", asset.ID, err)})
				continue
			}
			held.assets[asset.ID] = &assetRef{id: stored.ID, url: stored.URL, mode: asset.Mode}
			ids = append(ids, stored.ID)
		}
		if e.opts.Assets != nil {
			e.opts.Assets.Retain("pack:"+pack.ID, ids)
		}
		pack.Assets = nil // the bytes are stored; keep no copy
		loaded = append(loaded, held)
	}
	applyGraphBudget(loaded)
	for _, failure := range failures {
		loaded = append(loaded, &loadedPack{pack: nil, assets: nil, issues: nil, failure: failure.Message, file: failure.File})
	}
	e.mu.Lock()
	for _, old := range e.packs[plugin] {
		if old.pack != nil && !slices.ContainsFunc(loaded, func(next *loadedPack) bool { return next.pack != nil && next.pack.ID == old.pack.ID }) &&
			e.opts.Assets != nil {
			e.opts.Assets.Retain("pack:"+old.pack.ID, nil)
		}
	}
	if len(loaded) == 0 {
		delete(e.packs, plugin)
	} else {
		e.packs[plugin] = loaded
	}
	for _, held := range loaded {
		if held.pack == nil {
			continue
		}
		for i := range held.pack.Types {
			e.bring(held.pack.Types[i].Target.Provider)
		}
		for i := range held.pack.Rules {
			e.bring(held.pack.Rules[i].Target.Provider)
		}
	}
	e.recompilePacks()
	e.recompileUser()
	e.unlockAndWake()
}

// enabledPacks lists the loaded packs the person did not turn off, by id.
func (e *Engine) enabledPacks() []*loadedPack {
	var out []*loadedPack
	for _, packs := range e.packs {
		for _, held := range packs {
			if held.pack != nil && !slices.Contains(e.disabled, held.pack.ID) {
				out = append(out, held)
			}
		}
	}
	slices.SortFunc(out, comparePackID)
	return out
}

func comparePackID(a, b *loadedPack) int { return strings.Compare(a.pack.ID, b.pack.ID) }

func (e *Engine) recompilePacks() {
	enabled := e.enabledPacks()
	var inputs []compiledRule
	entries := e.userEntries(e.userRules.overrides.types)
	for _, held := range enabled {
		pack := held.pack
		for i := range pack.Connections {
			if rule := e.changes[pack.Connections[i].ID].apply(&pack.Connections[i]); rule != nil {
				inputs = append(inputs, compiledRule{rule: rule, pack: pack.ID, asset: held.assets[rule.Style.Asset]})
			}
		}
		for i := range pack.Rules {
			if rule := e.changes[pack.Rules[i].ID].apply(&pack.Rules[i]); rule != nil {
				inputs = append(inputs, compiledRule{rule: rule, pack: pack.ID, asset: held.assets[rule.Style.Asset]})
			}
		}
		entries = append(entries, held.typeEntries()...)
	}
	next, failures := compileRules(inputs, tierPack, e.pack)
	for _, held := range enabled {
		held.issues = slices.DeleteFunc(held.issues, func(issue Issue) bool { return issue.ID != "" })
	}
	for _, failure := range failures {
		for _, held := range enabled {
			if held.pack.ID == failure.pack {
				held.issues = append(held.issues, Issue{Rule: ruleIndex(held.pack, failure.id), ID: failure.id, Message: failure.message})
			}
		}
	}
	e.swapRules(tierPack, next)
	e.setTypeEntries(entries, compileGraphHints(enabled))
}

func (held *loadedPack) typeEntries() []typeEntry {
	entries := make([]typeEntry, 0, len(held.pack.Types))
	for i, entry := range held.pack.Types {
		entries = append(entries, typeEntry{provider: entry.Target.Provider, pattern: entry.Target.Type, spec: specOf(entry.Target.Type),
			pack: held.pack.ID, index: i, style: entry.Style, asset: held.assets[entry.Style.Asset], user: false})
	}
	return entries
}

func ruleIndex(p *visuals.Pack, id string) int {
	return slices.IndexFunc(p.Rules, func(rule visuals.Rule) bool { return rule.ID == id })
}

func (r Rules) indexOf(id string) int {
	at := slices.IndexFunc(r.rules, func(rule visuals.Rule) bool { return rule.ID == id })
	if at < 0 || at >= len(r.index) {
		return -1
	}
	return r.index[at]
}

// swapRules installs a recompiled tier and requeues only what it can affect:
// the entities (and parts) a changed rule matched before or matches now. It
// scans the members of the types a changed rule targets. Rule changes are rare
// person or pack-load actions: the scan runs on the settings commit or the pack
// loader, under the store lock and never under a source session's lock, and the
// requeued entities resolve on the worker.
func (e *Engine) swapRules(level tier, next *ruleset) {
	prev := e.user
	if level == tierPack {
		prev = e.pack
	}
	changed := changedRules(prev, next)
	if level == tierUser {
		e.user = next
	} else {
		e.pack = next
	}
	if len(changed) == 0 {
		return
	}
	clear(e.rules)
	flag := flagUser
	if level == tierPack {
		flag = flagPack
	}
	for key, members := range e.byType {
		own, parts := changedFor(changed, key)
		if len(own) == 0 && len(parts) == 0 {
			continue
		}
		for n := range members {
			e.requeueChanged(n, flag, own, parts)
		}
	}
	for _, all := range []map[string]*namedEntity{e.named, e.saved} {
		for _, named := range all {
			if slices.ContainsFunc(changed, func(rule *crule) bool { return namedTarget(rule.source.Target, named) }) {
				e.resolveNamed(named, true)
			}
		}
	}
}

// changedFor is the changed rules that target key's type: those of the entity
// and those of its parts.
func changedFor(changed []*crule, key typeKey) ([]*crule, []*crule) {
	var own, parts []*crule
	for _, rule := range changed {
		target := rule.source.Target
		if target.Connection != nil || target.Folder != nil || target.Provider != key.provider || !matchesPattern(target.Type, key.typ) {
			continue
		}
		if rule.source.Part == "" {
			own = append(own, rule)
		} else {
			parts = append(parts, rule)
		}
	}
	return own, parts
}

// requeueChanged reclassifies n when a changed rule of its own (old or new)
// matches it, and each part a changed part rule matches.
func (e *Engine) requeueChanged(n *entity, flag uint8, own, parts []*crule) {
	if slices.ContainsFunc(own, func(rule *crule) bool { return rule.test(n) }) {
		e.enqueue(n, flag)
	}
	if _, release := e.releases[n]; release && len(own) != 0 {
		e.invalidateRelease(n)
	}
	for _, part := range n.parts {
		if slices.ContainsFunc(parts, func(rule *crule) bool {
			return rule.source.Part == part.facts.Category && rule.test(part.facts)
		}) {
			part.reclass = true
			e.enqueue(n, flagParts)
		}
	}
}

func namedTarget(target visuals.Target, named *namedEntity) bool {
	switch named.kind {
	case visuals.TargetConnection:
		return target.Connection != nil && target.Connection.Plugin == named.plugin
	case visuals.TargetFolder:
		return target.Folder != nil && target.Folder.Plugin == named.plugin
	case visuals.TargetResource:
	}
	return false
}

// changedRules lists the old and new versions of every added, removed or
// changed rule; unchanged rules keep their object across compiles.
func changedRules(prev, next *ruleset) []*crule {
	var out []*crule
	for id, rule := range next.rules {
		old := prev.rules[id]
		if old != rule {
			out = append(out, rule)
			if old != nil {
				out = append(out, old)
			}
		}
	}
	for id, rule := range prev.rules {
		if _, kept := next.rules[id]; !kept {
			out = append(out, rule)
		}
	}
	return out
}

func (e *Engine) setTypeEntries(entries []typeEntry, graphs graphIndex) {
	sameDefaults := slices.EqualFunc(e.entries, entries, func(a, b typeEntry) bool {
		return a.provider == b.provider && a.pattern == b.pattern && a.pack == b.pack && a.index == b.index && a.style == b.style && sameAsset(a.asset, b.asset) && a.user == b.user
	})
	previous := e.graphHints
	if graphs.reuse(previous) && sameDefaults {
		return
	}
	e.graphHints = graphs
	if !sameDefaults {
		e.entries = entries
		e.indexTypeEntries()
		clear(e.defaults)
		e.forgetUnnamedTypes()
	}
	for _, info := range e.sortedKnown() {
		if !sameDefaults || graphs[info.provider] != previous[info.provider] {
			e.refreshTypeStyle(info, previous)
		}
	}
	if sameDefaults {
		return // Graph-only changes never invalidate entity bindings.
	}
	// Each type that a pack names exactly is known, so that a window draws it before any catalog or entity told of it.
	for key := range e.exact {
		e.addType(key.provider, key.typ)
	}
	for _, members := range e.byType {
		for n := range members {
			// A described thing answers with its type's default, which may only now exist.
			if n.style != nil || n.described {
				e.enqueue(n, flagDirty)
			}
		}
	}
}

// indexTypeEntries lets the default of a type be merged without a look at the entries of every other type.
func (e *Engine) indexTypeEntries() {
	e.exact, e.wide = make(map[typeKey][]*typeEntry, len(e.entries)), nil
	for i := range e.entries {
		entry := &e.entries[i]
		if entry.spec == specExact {
			key := typeKey{provider: entry.provider, typ: entry.pattern, part: ""}
			e.exact[key] = append(e.exact[key], entry)
		} else {
			e.wide = append(e.wide, entry)
		}
	}
}

// forgetUnnamedTypes drops the types that only a pack named and none names any more, and tells the windows that their
// styles are gone. The caller holds e.mu for writing.
func (e *Engine) forgetUnnamedTypes() {
	for key, info := range e.known {
		if info.met || e.exact[key] != nil {
			continue
		}
		delete(e.known, key)
		delete(e.typeKeys, info.visualKey)
		if info.style != nil {
			e.styles.release(info.style)
			if e.sink != nil {
				e.sink.Changed(sharedChange(info.visualKey, nil))
			}
		}
	}
}

func sameAsset(a, b *assetRef) bool { return a == b || a != nil && b != nil && *a == *b }

// reaches reports whether an entry styles a type: it covers it, and no entry
// names the type more closely.
func (t *typeEntry) reaches(entries []typeEntry, provider, typ string) bool {
	covers := func(entry *typeEntry) bool { return entry.provider == provider && matchesPattern(entry.pattern, typ) }
	if !covers(t) {
		return false
	}
	for i := range entries {
		if entries[i].spec < t.spec && covers(&entries[i]) {
			return false
		}
	}
	return true
}

// defaultFor is the type default of one type, per property.
func (e *Engine) defaultFor(provider, typ string) *typeDefault {
	key := typeKey{provider: provider, typ: typ, part: ""}
	if held, ok := e.defaults[key]; ok {
		return held
	}
	out := mergeDefaults(e.exact[key], e.wide, provider, typ)
	e.defaults[key] = out
	return out
}

// mergeDefaults takes each property from the best entry that covers the type
// and sets it; nil when no entry sets anything.
func mergeDefaults(exact, wide []*typeEntry, provider, typ string) *typeDefault {
	var icon, tone, identity *typeEntry
	take := func(entry *typeEntry) {
		if entry.hasIcon() && betterEntry(entry, icon) {
			icon = entry
		}
		if entry.style.Tone != "" && betterEntry(entry, tone) {
			tone = entry
		}
		if entry.style.Identity != "" && betterEntry(entry, identity) {
			identity = entry
		}
	}
	for _, entry := range exact {
		take(entry)
	}
	for _, entry := range wide {
		if entry.provider == provider && matchesPattern(entry.pattern, typ) {
			take(entry)
		}
	}
	if icon == nil && tone == nil && identity == nil {
		return nil
	}
	out := &typeDefault{glyph: "", asset: nil, tone: "", identity: ""}
	if icon != nil {
		out.glyph, out.asset = icon.style.Icon, icon.asset
	}
	if tone != nil {
		out.tone = tone.style.Tone
	}
	if identity != nil {
		out.identity = identity.style.Identity
	}
	return out
}

func betterEntry(a, b *typeEntry) bool {
	if b == nil {
		return true
	}
	if a.spec != b.spec {
		return a.spec < b.spec
	}
	if a.user != b.user {
		return a.user
	}
	if order := strings.Compare(a.pack, b.pack); order != 0 {
		return order < 0
	}
	return a.index < b.index
}

// knowType records that a catalog or an entity told of a type. The caller holds e.mu for writing.
func (e *Engine) knowType(provider, typ string) *typeInfo {
	info := e.addType(provider, typ)
	info.met = true
	return info
}

func (e *Engine) addType(provider, typ string) *typeInfo {
	key := typeKey{provider: provider, typ: typ, part: ""}
	if info := e.known[key]; info != nil {
		return info
	}
	info := &typeInfo{provider: provider, typ: typ, visualKey: TypeKeyPrefix + provider + "/" + typ, label: "", facts: nil, dims: nil, parts: nil, style: nil, met: false, declared: false, history: nil}
	e.known[key] = info
	e.typeKeys[info.visualKey] = info
	e.refreshTypeStyle(info, nil)
	return info
}

func (e *Engine) knowPart(provider, typ, category string) {
	info := e.knowType(provider, typ)
	if !slices.Contains(info.parts, category) {
		info.parts = append(info.parts, category)
		slices.Sort(info.parts)
	}
}

func (e *Engine) refreshTypeStyle(info *typeInfo, previous graphIndex) {
	defaults := e.defaultFor(info.provider, info.typ)
	var value resolved
	value.graph = e.graphHints.project(info.provider, info.typ, previous)
	if defaults != nil {
		value.glyph, value.asset, value.tone, value.identity = defaults.glyph, defaults.asset, defaults.tone, defaults.identity
	}
	if e.styles.swap(&info.style, value, !defaults.empty() || value.graph != nil) && e.sink != nil {
		e.sink.Changed(sharedChange(info.visualKey, info.style))
	}
}

// sharedChange is a change of a type, connection or folder binding, which
// every window gets.
func sharedChange(key string, style *VisualStyle) Change {
	return Change{Key: key, Entity: "", Style: style, Shared: true, holders: nil, route: routeAll}
}

// ObserveCatalog records the types a route's catalog declares, with their
// labels and fact schemas, so types are styled before any is read. A revision
// already seen for the route costs one map lookup.
func (e *Engine) ObserveCatalog(plugin, connection string, catalog resourcev2.Catalog) {
	route := catalogRoute{plugin: plugin, connection: connection}
	e.mu.RLock()
	seen := e.catalogs[route] == catalog.Revision && catalog.Revision != ""
	e.mu.RUnlock()
	if seen {
		return
	}
	e.mu.Lock()
	defer e.unlockAndWake()
	e.catalogs[route] = catalog.Revision
	e.bring(catalog.Provider)
	for i := range catalog.Types {
		descriptor := &catalog.Types[i]
		info := e.knowType(catalog.Provider, descriptor.Type)
		info.declare(descriptor.History)
		var dims []string
		for _, dimension := range descriptor.IdentityDimensions {
			dims = append(dims, dimension.Name)
		}
		for _, dimension := range descriptor.QueryDimensions {
			if !slices.Contains(dims, dimension.Name) {
				dims = append(dims, dimension.Name)
			}
		}
		if info.label == descriptor.DisplayName && slices.Equal(info.dims, dims) && slices.Equal(info.facts, descriptor.Facts) {
			continue
		}
		info.label, info.dims, info.facts = descriptor.DisplayName, dims, slices.Clone(descriptor.Facts)
	}
}

// SetConnections replaces one plugin's connections. The first report of a
// plugin's connections also reads its folders (SetFolderSource).
func (e *Engine) SetConnections(plugin string, connections []NamedInput) {
	e.mu.Lock()
	e.setNamedLocked(visuals.TargetConnection, plugin, connections)
	e.mu.Unlock()
	e.loadFoldersOnce(plugin)
}

// SetFolders replaces one plugin's connection folders.
func (e *Engine) SetFolders(plugin string, folders []NamedInput) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.setNamedLocked(visuals.TargetFolder, plugin, folders)
}

func (e *Engine) setNamedLocked(kind visuals.TargetKind, plugin string, inputs []NamedInput) {
	prefix := ConnectionKeyPrefix
	if kind == visuals.TargetFolder {
		prefix = FolderKeyPrefix
	}
	present := make(map[string]bool, len(inputs))
	for _, input := range inputs {
		key := prefix + plugin + "/" + input.ID
		present[key] = true
		named := e.named[key]
		if named == nil {
			named = &namedEntity{key: key, kind: kind, plugin: plugin, id: input.ID, name: "", labels: nil, look: input.Look, saved: false, user: nil, pack: nil, style: nil}
			e.named[key] = named
		} else if named.name == input.Name && named.look == input.Look && sameDict(named.labels, input.Labels) {
			continue
		}
		named.name, named.labels, named.look = input.Name, input.Labels, input.Look
		e.resolveNamed(named, true)
	}
	for key, named := range e.named {
		if named.kind == kind && named.plugin == plugin && !present[key] {
			delete(e.named, key)
			if named.style != nil {
				e.styles.release(named.style)
				if e.sink != nil {
					e.sink.Changed(sharedChange(key, e.savedStyle(key)))
				}
			}
		}
	}
}

func (e *Engine) resolveNamed(named *namedEntity, reclassify bool) {
	if reclassify {
		user, pack := e.user.conns, e.pack.conns
		if named.kind == visuals.TargetFolder {
			user, pack = e.user.folders, e.pack.folders
		}
		named.user = e.classify(single(user[named.plugin]), named, nil, named.user)
		named.pack = e.classify(single(pack[named.plugin]), named, nil, named.pack)
	}
	said, look := resolveDirect(named.user, named.pack), named.look
	if named.saved && e.unsure(named) {
		var nothing resolved
		said, look.Hue = nothing, ""
	}
	value := e.wear(said, look)
	if e.styles.swap(&named.style, value, value.above) {
		e.tellNamed(named, named.style)
	}
}

func single(b *bucket) []*bucket {
	if b == nil {
		return nil
	}
	return []*bucket{b}
}

// sortedKnown lists the known types by provider and type.
func (e *Engine) sortedKnown() []*typeInfo {
	out := make([]*typeInfo, 0, len(e.known))
	for _, info := range e.known {
		out = append(out, info)
	}
	slices.SortFunc(out, func(a, b *typeInfo) int {
		return cmp.Or(strings.Compare(a.provider, b.provider), strings.Compare(a.typ, b.typ))
	})
	return out
}
