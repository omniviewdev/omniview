package resource

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/typeselect"
)

// CheckCoverageReason says why a type that checks read is not fully read.
type CheckCoverageReason string

const (
	// CheckCoverageWaiting says the type has not been listed yet.
	CheckCoverageWaiting CheckCoverageReason = "waiting"
	// CheckCoverageUnsupported says the host does not follow the type for what wants it.
	CheckCoverageUnsupported CheckCoverageReason = "unsupported"
	// CheckCoverageDenied says the access to the type was refused.
	CheckCoverageDenied CheckCoverageReason = "denied"
	// CheckCoverageUnavailable says the type could not be read.
	CheckCoverageUnavailable CheckCoverageReason = "unavailable"
	// CheckCoverageOverLimit says the host holds no more background reads.
	CheckCoverageOverLimit CheckCoverageReason = "over-limit"
	// CheckCoverageIncomplete says the source listed only part of the type.
	CheckCoverageIncomplete CheckCoverageReason = "incomplete"
	// CheckCoverageNoBody says a check reads bodies, which are not read.
	CheckCoverageNoBody CheckCoverageReason = "no-body"
	// CheckCoverageWithheld says the type withholds label values, which its bodies would tell: they are not read.
	CheckCoverageWithheld CheckCoverageReason = "withheld-labels"
	// CheckCoverageNoProvider says the plugin of the connection serves no signals.
	CheckCoverageNoProvider CheckCoverageReason = "no-provider"
	// CheckCoverageNotConnected says a source that a person saved for the connection is not connected.
	CheckCoverageNotConnected CheckCoverageReason = "not-connected"
	// CheckCoverageOff says no check runs on the connection. Only [CheckConnectionCoverage.Uncovered] says it.
	CheckCoverageOff CheckCoverageReason = "off"
	// CheckCoverageTurnedOff says every check of the type is off, and a person turned one of them off. Only [CheckConnectionCoverage.Uncovered] says it.
	CheckCoverageTurnedOff CheckCoverageReason = "turned-off"
	// CheckCoverageNoCheck says no check targets the type, or only ones that ship off. Only [CheckConnectionCoverage.Uncovered] says it.
	CheckCoverageNoCheck CheckCoverageReason = "no-check"
	// CheckCoverageNotLent says that a check of another plugin targets the type and it is not lent to it.
	CheckCoverageNotLent CheckCoverageReason = "not-lent"
	// CheckCoverageNotFollowed says that only a check of another plugin targets the type, and nothing else reads what
	// it needs.
	CheckCoverageNotFollowed CheckCoverageReason = "not-followed"
)

// CheckTypeCoverage is a type that checks read and that is not fully read.
type CheckTypeCoverage struct {
	Type   string
	Reason CheckCoverageReason
}

// CheckTypeSkip is a type that is read and that some checks do not judge: it is sensitive, and they reach it by a
// wildcard or a prefix.
type CheckTypeSkip struct {
	Type   string
	Checks []string
}

// CheckTypeDimensions is how the objects of a type are scoped.
type CheckTypeDimensions struct {
	Type  string
	Names []string
}

// CheckConnectionCoverage is what the checks of a connection covered. A type is covered only when the connection is
// neither off nor unread and Types does not name it.
//
// Coverage is what a consumer may take as proof, within two limits. A finding that was withdrawn is never one whose
// subject is gone: nothing was seen of it. A covered type does not say that each check has judged it: Skipped names the
// checks that never do, and the engine's row of a check says what it has judged.
type CheckConnectionCoverage struct {
	// runs says whether a check counts for a type: nil where every check does.
	runs func(check, typ string) bool
	// Off says no check runs on the connection.
	Off bool
	// Unread says why which types the checks want is not known, or none of them is read: empty once the catalog is read.
	Unread CheckCoverageReason
	// Types are ordered by name. While Unread is set they name what the checks that are on read, as the checks write it,
	// a wildcard or a prefix among them, and the types known from an earlier catalog.
	Types []CheckTypeCoverage
	// Skipped are ordered by type, and the checks of each by id.
	Skipped []CheckTypeSkip
	// TurnedOff are the types of the catalog that checks target and every one of those checks is off, one of them by a
	// person's choice, ordered by name. A type whose checks all ship off is not one: nobody turned anything off.
	TurnedOff []string
	// Reads are what the checks that are on target, of the connection's provider once that is known: those of its plugin,
	// and of the plugins that it lends to, of which only the ones that [CheckConnectionCoverage.Counts] says count.
	Reads []checks.Target
	// Sources are the sources of signals that keep something from the checks, ordered by check, binding and reason.
	Sources []CheckSourceCoverage
	// Engine is what the engine counted: nothing for a connection it does not watch.
	Engine checks.Coverage
	// Absent are the types that checks name and the connection does not have, ordered by name: its catalog lists neither them nor, in Unread, a selector that would hold them. That is known, where every other gap is not. Only while the catalog is
	// read. Types names them too, as unsupported.
	Absent []string
	// Dimensions say how the objects of each type that the catalog lists and a check that is on reads are scoped, in the catalog's order.
	Dimensions []CheckTypeDimensions
	// NotRun are the checks of other plugins that are on and do not run on a type, ordered by type and check. Only the
	// Checks page lists them, and no verdict counts them. A type that only checks of other plugins target, none of which
	// runs, is one of Types: nothing looks at it.
	NotRun []CheckNotRun
}

// CheckWatched is a connection whose findings are served, and the id the engine knows it by.
type CheckWatched struct{ PluginID, Connection, Provider, ID string }

// CheckConnectionID is the id the engine knows a connection by. With no provider it sorts just before every id of the
// connection, and between the same ids of other connections.
func CheckConnectionID(pluginID, connection, provider string) string {
	// Each part says its length, so no connection's id begins with another's.
	return fmt.Sprintf("%d:%s%d:%s%s", len(pluginID), pluginID, len(connection), connection, provider)
}

// Watched lists the connections whose findings are served: the ones that are connected, that checks read, and that the
// engine watches. A connection leaves the list before what narrowed it returns.
func (h *CheckHost) Watched() []CheckWatched {
	h.mu.Lock()
	watched := make([]CheckWatched, 0, len(h.connections))
	for key := range h.connections {
		if c := h.liveLocked(key); c != nil && c.observed != nil {
			watched = append(watched, CheckWatched{PluginID: key.pluginID, Connection: key.connection, Provider: c.observed.Provider, ID: c.observed.ID})
		}
	}
	h.mu.Unlock()
	return slices.DeleteFunc(watched, func(one CheckWatched) bool {
		return !h.enabled(ingestConnectionKey{pluginID: one.PluginID, connection: one.Connection})
	})
}

// CheckRead is a connection that checks read, and whether they have said all they first find of it.
type CheckRead struct {
	PluginID, Connection string
	Answered             bool
	// Off says that the checks of the connection are turned off, and read nothing of it.
	Off bool
}

// Reads lists the connections that are connected and that a check reads, in order. One is answered when every type the
// checks follow of it has had its first pass, or says why it is not read: until then an empty list of problems says
// nothing of it.
func (h *CheckHost) Reads() []CheckRead {
	h.mu.Lock()
	live := make([]ingestConnectionKey, 0, len(h.connections))
	for key := range h.connections {
		if h.liveLocked(key) != nil {
			live = append(live, key)
		}
	}
	h.mu.Unlock()
	slices.SortFunc(live, func(a, b ingestConnectionKey) int {
		return cmp.Or(strings.Compare(a.pluginID, b.pluginID), strings.Compare(a.connection, b.connection))
	})
	reads := make([]CheckRead, 0, len(live))
	for _, key := range live {
		coverage := h.Coverage(key.pluginID, key.connection)
		// Checks that are turned off for a connection whose plugin has some: nobody looks there, and that is said.
		if h.noCheckIsOn(key, &coverage) {
			reads = append(reads, CheckRead{PluginID: key.pluginID, Connection: key.connection, Answered: true, Off: true})
			continue
		}
		if coverage.Off || len(coverage.Reads) == 0 {
			continue
		}
		reads = append(reads, CheckRead{PluginID: key.pluginID, Connection: key.connection, Answered: h.answered(key, &coverage), Off: false})
	}
	return reads
}

// noCheckIsOn says that the plugin of a connection has checks and none of them is on for it: the one switch of the
// connection is off, or each check is. A check of another plugin reads nothing that these do not.
func (h *CheckHost) noCheckIsOn(key ingestConnectionKey, coverage *CheckConnectionCoverage) bool {
	if coverage.Off {
		return len(h.engine.Targets(key.pluginID)) != 0
	}
	if slices.ContainsFunc(coverage.Reads, func(target checks.Target) bool { return checkOwner(target.Check.ID) == key.pluginID }) {
		return false
	}
	on, off := h.targets(key, h.tableOf(key).observed)
	return len(on) == 0 && len(off) != 0
}

func (h *CheckHost) answered(key ingestConnectionKey, coverage *CheckConnectionCoverage) bool {
	if coverage.Unread == CheckCoverageWaiting ||
		slices.ContainsFunc(coverage.Types, func(one CheckTypeCoverage) bool { return one.Reason == CheckCoverageWaiting }) ||
		slices.ContainsFunc(coverage.Engine.Rows, func(row checks.CoverageRow) bool {
			return row.First && !row.Quarantined && len(row.Refused) == 0
		}) {
		return false
	}
	// A type is listed before the engine begins its first pass, which is when it has a row.
	return len(coverage.Engine.Rows) != 0 || len(h.tableOf(key).followers) == 0
}

// servedID is the id the engine knows a connection by, while its findings are served: it is connected, checks read it,
// and the engine watches it.
func (h *CheckHost) servedID(key ingestConnectionKey) (string, bool) {
	id := ""
	h.mu.Lock()
	if c := h.liveLocked(key); c != nil && c.observed != nil {
		id = c.observed.ID
	}
	h.mu.Unlock()
	return id, id != "" && h.enabled(key)
}

// Serves says whether the findings of a connection are served: what Watched lists, of one connection.
func (h *CheckHost) Serves(pluginID, connection string) bool {
	_, served := h.servedID(ingestConnectionKey{pluginID: pluginID, connection: connection})
	return served
}

// Findings answers the findings of a connection that the query asks for, and none for a connection that is not served.
// The connection of the query is the host's to say.
func (h *CheckHost) Findings(pluginID, connection string, query checks.Query) checks.Snapshot {
	id, served := h.servedID(ingestConnectionKey{pluginID: pluginID, connection: connection})
	if !served {
		return checks.Snapshot{}
	}
	query.Connection = id
	return h.engine.Findings(query)
}

// Undecided counts the checks of a served connection that could not decide of the subject of key.
func (h *CheckHost) Undecided(pluginID, connection, typ, key string) int {
	id, served := h.servedID(ingestConnectionKey{pluginID: pluginID, connection: connection})
	if !served {
		return 0
	}
	return h.engine.Undecided(id, typ, key)
}

// TypeNames are the names the catalog of a connected connection has for a type: the display name, then the first short
// names. They are empty for what is not known.
func (h *CheckHost) TypeNames(pluginID, connection, typ string) [3]string {
	var names [3]string
	var catalog *resourcev2.Catalog
	h.mu.Lock()
	if c := h.liveLocked(ingestConnectionKey{pluginID: pluginID, connection: connection}); c != nil {
		// A catalog that is held is never written to.
		catalog = c.state.catalog
	}
	h.mu.Unlock()
	if catalog == nil {
		return names
	}
	for i := range catalog.Types {
		if descriptor := &catalog.Types[i]; descriptor.Type == typ {
			names[0] = descriptor.DisplayName
			copy(names[1:], descriptor.ShortNames)
			break
		}
	}
	return names
}

// TypeNamed is the one type of a connected connection that has a display name, or "" where none or several have it.
func (h *CheckHost) TypeNamed(pluginID, connection, name string) string {
	var catalog *resourcev2.Catalog
	h.mu.Lock()
	if c := h.liveLocked(ingestConnectionKey{pluginID: pluginID, connection: connection}); c != nil {
		// A catalog that is held is never written to.
		catalog = c.state.catalog
	}
	h.mu.Unlock()
	if catalog == nil || name == "" {
		return ""
	}
	found := ""
	for i := range catalog.Types {
		if descriptor := &catalog.Types[i]; descriptor.DisplayName == name {
			if found != "" && found != descriptor.Type {
				return ""
			}
			found = descriptor.Type
		}
	}
	return found
}

// CheckSettings is what holds of each of the checks on a connection. While checks do not read the connection none is
// enabled, and each keeps the severity and the parameters a person set.
func (h *CheckHost) CheckSettings(pluginID, connection string, infos []checks.CheckInfo) []checks.CheckSettings {
	enabled := h.enabled(ingestConnectionKey{pluginID: pluginID, connection: connection})
	document := h.store.For(pluginID, connection)
	chosen := make([]checks.CheckSettings, len(infos))
	for i, info := range infos {
		chosen[i] = document.Check(info, h.development)
		chosen[i].Enabled = chosen[i].Enabled && enabled
	}
	return chosen
}

// said is what a follower says of the coverage of its type. f.mu is held.
func (f *checkFollower) saidLocked() CheckCoverageReason {
	reason := f.reason
	if reason == "" {
		reason = f.bodyReason
	}
	// A type of which every body that was asked for failed admission has none.
	if reason == "" && f.admissions != nil && f.admissions.read.Load() == 0 && f.admissions.refused.Load() != 0 {
		reason = CheckCoverageNoBody
	}
	return reason
}

// say changes what a follower holds, and announces it when what it says of its type is another.
func (f *checkFollower) say(change func()) {
	f.mu.Lock()
	before := f.saidLocked()
	change()
	after := f.saidLocked()
	f.mu.Unlock()
	if before != after {
		f.conn.host.announceCoverage(f.conn.key)
	}
}

func (h *CheckHost) announceCoverage(key ingestConnectionKey) {
	if h.covered != nil {
		h.covered()
	}
	h.notify(key)
}

// announce tells that the coverage of the connection changed, if it did since it was last told: whether it is watched,
// what is unread, which types are followed and why the others are not. A follower tells of its own type. Only the
// connection's goroutine calls it.
func (c *checkConnection) announce() {
	h := c.host
	enabled := h.enabled(c.key)
	h.mu.Lock()
	table := []string{strconv.FormatBool(enabled) + " " + strconv.FormatBool(c.observed != nil), string(c.state.unread)}
	for typ, entry := range c.table {
		table = append(table, fmt.Sprintf("%q %s %p", typ, entry.reason, entry.follower))
	}
	h.mu.Unlock()
	slices.Sort(table[2:])
	if told := strings.Join(table, "\n"); told != c.told {
		c.told = told
		h.announceCoverage(c.key)
	}
}

// Coverage says what the checks of a connection read, computed from its table when asked.
func (h *CheckHost) Coverage(pluginID, connection string) CheckConnectionCoverage {
	var coverage CheckConnectionCoverage
	key := ingestConnectionKey{pluginID: pluginID, connection: connection}
	if !h.enabled(key) {
		coverage.Off = true
		return coverage
	}
	held := h.tableOf(key)
	coverage.Unread = held.unread
	if coverage.Unread == "" && (!held.applied || held.observed == nil) {
		coverage.Unread = CheckCoverageWaiting
	}
	types := held.types
	h.followed(types, held.followers)
	// What the checks that are on read, whatever the engine or the table know of them yet. What the connection's own read
	// is what the connection reads: a check of another plugin runs on no more.
	own, off := h.targets(key, held.observed)
	lent := h.lentTargets(key, held.observed)
	coverage.Reads = append(slices.Clip(own), lent...)
	h.mu.Lock()
	if c := h.liveLocked(key); c != nil {
		coverage.NotRun = c.notRunLocked(lent)
		coverage.runs = c.runsLocked(held.observed)
	}
	h.mu.Unlock()
	if held.catalog != nil {
		nameWanted(types, held.catalog, own)
		document := h.store.For(key.pluginID, key.connection)
		coverage.TurnedOff = turnedOff(held.catalog, own, slices.DeleteFunc(slices.Clone(off), func(target checks.Target) bool {
			return !document.TurnedOff(target.Check.ID)
		}))
		coverage.Skipped = checkSkips(held.catalog, held.followers, own)
		coverage.Dimensions = typeDimensions(held.catalog, own)
		if coverage.Unread == "" {
			coverage.Absent = absentTypes(held.catalog, coverage.Reads, off)
		}
	}
	// What the engine counted stands only beside the table it was counted under.
	if held.applied && held.observed != nil {
		coverage.Engine = h.engine.Coverage(held.observed.ID)
		// A check of another plugin that runs nowhere any more is stopped nowhere that matters.
		coverage.Engine.Quarantines = slices.DeleteFunc(coverage.Engine.Quarantines, func(one checks.Quarantine) bool {
			owner := checkOwner(one.Check)
			return owner != key.pluginID && owner != userChecks && !h.feed.runsSomewhere(*held.observed, one.Check)
		})
		coverage.Sources = h.sourcesOf(held.observed.ID)
	}
	if coverage.Unread != "" {
		// An empty list would read as all covered.
		nameUnread(types, own, coverage.Unread)
	}
	for typ, reason := range types {
		if reason != "" {
			coverage.Types = append(coverage.Types, CheckTypeCoverage{Type: typ, Reason: reason})
		}
	}
	slices.SortFunc(coverage.Types, func(a, b CheckTypeCoverage) int { return cmp.Compare(a.Type, b.Type) })
	return coverage
}

// nameWanted names as waiting what the checks want of a catalog and the table does not hold.
func nameWanted(types map[string]CheckCoverageReason, catalog *resourcev2.Catalog, targets []checks.Target) {
	patterns := make([]string, len(targets))
	for i := range targets {
		patterns[i] = targets[i].Type
	}
	for typ := range checkTable(*catalog, patterns, nil) {
		if _, computed := types[typ]; !computed {
			types[typ] = CheckCoverageWaiting
		}
	}
}

// nameUnread names, while a connection is unread, what each check targets, as the check writes it.
func nameUnread(types map[string]CheckCoverageReason, targets []checks.Target, reason CheckCoverageReason) {
	for _, target := range targets {
		if types[target.Type] == "" {
			types[target.Type] = reason
		}
	}
}

// heldTable is what a connection holds of its table at one instant.
type heldTable struct {
	observed  *checks.Connection
	catalog   *resourcev2.Catalog
	applied   bool
	unread    CheckCoverageReason
	types     map[string]CheckCoverageReason
	followers map[string]*checkFollower
}

func (h *CheckHost) tableOf(key ingestConnectionKey) heldTable {
	held := heldTable{
		observed: nil, catalog: nil, applied: false, unread: CheckCoverageUnavailable,
		types: make(map[string]CheckCoverageReason), followers: make(map[string]*checkFollower),
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.liveLocked(key)
	if c == nil {
		return held
	}
	held.observed, held.catalog, held.applied, held.unread = c.observed, c.state.catalog, c.state.applied, c.state.unread
	// A revision that is known and not yet read may hold what nothing follows.
	if held.unread == "" && held.catalog != nil && c.seen != "" && c.seen != held.catalog.Revision {
		held.unread = CheckCoverageWaiting
	}
	for typ, entry := range c.table {
		if entry.follower != nil {
			held.followers[typ] = entry.follower
		}
		held.types[typ] = entry.reason
	}
	return held
}

// followed puts what each follower says of its type.
func (h *CheckHost) followed(types map[string]CheckCoverageReason, followers map[string]*checkFollower) {
	for typ, f := range followers {
		f.mu.Lock()
		reason := f.saidLocked()
		f.mu.Unlock()
		types[typ] = reason
	}
}

// targets lists what the loaded checks of the connection's own plugin read of it, of its provider once that is known:
// first what those that are on read, then what those that are off would. These alone say what is read of a connection.
func (h *CheckHost) targets(key ingestConnectionKey, observed *checks.Connection) ([]checks.Target, []checks.Target) {
	var on, off []checks.Target
	document := h.store.For(key.pluginID, key.connection)
	for _, target := range h.engine.Targets(key.pluginID) {
		chosen := document.Check(target.Check, h.development)
		target.Severity = chosen.Severity
		switch {
		case observed != nil && target.Provider != observed.Provider:
		case chosen.Enabled:
			on = append(on, target)
		default:
			off = append(off, target)
		}
	}
	return on, off
}

// lentTargets lists what the checks that are on of the plugins that a connection lends to target, of its provider once
// that is known.
func (h *CheckHost) lentTargets(key ingestConnectionKey, observed *checks.Connection) []checks.Target {
	var on []checks.Target
	document := h.store.For(key.pluginID, key.connection)
	for _, plugin := range h.Lenders(key.pluginID, key.connection) {
		for _, target := range h.engine.Targets(plugin) {
			chosen := document.Check(target.Check, h.development)
			target.Severity = chosen.Severity
			// A check of a plugin for connections of its own says nothing of another's.
			if chosen.Enabled && (observed == nil || target.Provider == observed.Provider) {
				on = append(on, target)
			}
		}
	}
	return on
}

// turnedOff names the types of a catalog that no check that is on reads and one that is off would.
func turnedOff(catalog *resourcev2.Catalog, on, off []checks.Target) []string {
	if len(off) == 0 {
		return nil
	}
	reads := func(targets []checks.Target, typ string) bool {
		return slices.ContainsFunc(targets, func(target checks.Target) bool { return checkPatternMatches(target.Type, typ) })
	}
	var types []string
	for i := range catalog.Types {
		if typ := catalog.Types[i].Type; !reads(on, typ) && reads(off, typ) {
			types = append(types, typ)
		}
	}
	slices.Sort(types)
	return types
}

// typeDimensions says how the objects of each type of a catalog that a check that is on reads are scoped.
func typeDimensions(catalog *resourcev2.Catalog, on []checks.Target) []CheckTypeDimensions {
	var types []CheckTypeDimensions
	for i := range catalog.Types {
		descriptor := &catalog.Types[i]
		if !slices.ContainsFunc(on, func(target checks.Target) bool { return checkPatternMatches(target.Type, descriptor.Type) }) {
			continue
		}
		names := make([]string, len(descriptor.IdentityDimensions))
		for j, dimension := range descriptor.IdentityDimensions {
			names[j] = dimension.Name
		}
		types = append(types, CheckTypeDimensions{Type: descriptor.Type, Names: names})
	}
	return types
}

// absentTypes names the types that checks name and a catalog says are not there: it lists neither them nor, in Unread, a selector that would hold them.
func absentTypes(catalog *resourcev2.Catalog, lists ...[]checks.Target) []string {
	var types []string
	for _, targets := range lists {
		for i := range targets {
			typ := targets[i].Type
			if strings.Contains(typ, "*") || slices.ContainsFunc(catalog.Unread, func(selector string) bool { return typeselect.Matches(selector, typ) }) {
				continue
			}
			listed := false
			for j := 0; j < len(catalog.Types) && !listed; j++ {
				listed = catalog.Types[j].Type == typ
			}
			if !listed {
				types = append(types, typ)
			}
		}
	}
	slices.Sort(types)
	return slices.Compact(types)
}

// checkSkips names, for each sensitive type that is read, the checks that reach it without naming it.
func checkSkips(catalog *resourcev2.Catalog, followed map[string]*checkFollower, targets []checks.Target) []CheckTypeSkip {
	var skips []CheckTypeSkip
	for i := range catalog.Types {
		descriptor := &catalog.Types[i]
		if followed[descriptor.Type] == nil || descriptor.History == nil || !descriptor.History.Sensitive {
			continue
		}
		var ids []string
		for _, target := range targets {
			if target.Type != descriptor.Type && checkPatternMatches(target.Type, descriptor.Type) {
				ids = append(ids, target.Check.ID)
			}
		}
		if len(ids) != 0 {
			slices.Sort(ids)
			skips = append(skips, CheckTypeSkip{Type: descriptor.Type, Checks: ids})
		}
	}
	slices.SortFunc(skips, func(a, b CheckTypeSkip) int { return cmp.Compare(a.Type, b.Type) })
	return skips
}

// Readers are the checks that are on and count for a type, by a target that matches it. Of a type that none counts for,
// they are the ones that target it, which is why it is named at all. The type of an unread connection is a target as a
// check writes it.
func (c *CheckConnectionCoverage) Readers(typ string) []checks.Target {
	var counted, targeting []checks.Target
	for i := range c.Reads {
		if !checkPatternMatches(c.Reads[i].Type, typ) {
			continue
		}
		targeting = append(targeting, c.Reads[i])
		if c.Counts(c.Reads[i].Check.ID, typ) {
			counted = append(counted, c.Reads[i])
		}
	}
	if len(counted) == 0 {
		return targeting
	}
	return counted
}

// Uncovered says why the checks of the connection do not cover a type, and is empty where they do, which alone lets no
// finding of an object of it read as nothing wrong: checks are on for the connection, what it holds is read, some check
// that is on counts for the type, and no gap names the type. The findings section of a resource asks the same (coverage.ts),
// but for a type that no check targets.
func (c *CheckConnectionCoverage) Uncovered(typ string) CheckCoverageReason {
	switch {
	case c.Off:
		return CheckCoverageOff
	case c.Unread != "":
		return c.Unread
	case slices.Contains(c.TurnedOff, typ):
		return CheckCoverageTurnedOff
	}
	for _, one := range c.Types {
		if one.Type == typ {
			return one.Reason
		}
	}
	// The page of a type that no check counts for says nothing of checks, and so claims nothing. An answer in words has to
	// say it.
	if c.Checks(typ) == 0 {
		return CheckCoverageNoCheck
	}
	return ""
}

// Unjudged counts the checks of a type that are known not to have judged an object of it: the ones that are stopped or
// refused, or that judged nothing of the type. judged says whether a check has a finding on the object, and so judged it.
// The engine counts by type and check and names no object here: one that a check missed, or cannot decide of, among
// others that it judged is not known.
func (c *CheckConnectionCoverage) Unjudged(typ string, judged func(check string) bool) int {
	count := 0
	for i := range c.Engine.Rows {
		row := &c.Engine.Rows[i]
		missed := row.Quarantined || len(row.Refused) > 0 ||
			row.Cleared == 0 && row.Fired == 0 && (row.Skipped > 0 || len(row.Unknown) > 0)
		if row.Type == typ && missed && !judged(row.Check) && c.Counts(row.Check, typ) {
			count++
		}
	}
	return count
}

// Counts says whether a check counts for a type. Every check of the connection's own plugin, and of the person, does,
// whatever became of it. A check of another plugin does only where it runs ([checkConnection.count]).
func (c *CheckConnectionCoverage) Counts(check, typ string) bool {
	return c.runs == nil || c.runs(check, typ)
}

// CountingWhere sets which checks count for a type, as [CheckHost.Coverage] does, for a test of what reads a coverage.
func (c *CheckConnectionCoverage) CountingWhere(runs func(check, typ string) bool) { c.runs = runs }

// Checks counts the checks that are on for a type.
func (c *CheckConnectionCoverage) Checks(typ string) int {
	count := 0
	for _, target := range c.Reads {
		if checkPatternMatches(target.Type, typ) && c.Counts(target.Check.ID, typ) {
			count++
		}
	}
	return count
}

// Pending says whether a check of a type that is covered has not finished its first pass over it, so that no finding of
// that check says nothing yet. judged is as for [CheckConnectionCoverage.Unjudged].
func (c *CheckConnectionCoverage) Pending(typ string, judged func(check string) bool) bool {
	return slices.ContainsFunc(c.Reads, func(target checks.Target) bool {
		id := target.Check.ID
		if !checkPatternMatches(target.Type, typ) || judged(id) || !c.Counts(id, typ) {
			return false
		}
		i := slices.IndexFunc(c.Engine.Rows, func(row checks.CoverageRow) bool { return row.Type == typ && row.Check == id })
		if i < 0 {
			return true
		}
		row := &c.Engine.Rows[i]
		return row.First && !row.Quarantined && len(row.Refused) == 0
	})
}

// CheckPresence says what checks have seen of one object.
type CheckPresence int

const (
	// CheckObjectUnknown says nothing can be said of the object: its type is not listed.
	CheckObjectUnknown CheckPresence = iota
	// CheckObjectHeld says the checks hold the object.
	CheckObjectHeld
	// CheckObjectGone says they held it and it was removed.
	CheckObjectGone
	// CheckObjectUnseen says they have not judged the object: it has not reached them yet or they are at it, or the type is
	// listed whole and it went while nothing of the type was read.
	CheckObjectUnseen
)

// Subject is what checks hold of one object of a connection, by the key of its address and the incarnation that the
// caller knows it by, empty for one that it knows none of: the key that its findings are kept under, where it is held,
// and what was seen of it.
func (h *CheckHost) Subject(pluginID, connection, typ, addressKey, incarnation string) (string, CheckPresence) {
	var follower *checkFollower
	h.mu.Lock()
	if c := h.liveLocked(ingestConnectionKey{pluginID: pluginID, connection: connection}); c != nil {
		if entry, held := c.table[typ]; held {
			follower = entry.follower
		}
	}
	h.mu.Unlock()
	if follower == nil {
		return "", CheckObjectUnknown
	}
	var asked *string
	if incarnation != "" {
		asked = &incarnation
	}
	follower.mu.Lock()
	defer follower.mu.Unlock()
	if follower.rows == nil {
		return "", CheckObjectUnknown
	}
	row, held := follower.rows[addressKey]
	if held && sameObject(row.subject.Reference.Incarnation, asked) {
		// The publication that brought it in has not ended, so the engine may not have judged it.
		if row.since > follower.published {
			return "", CheckObjectUnseen
		}
		return row.subject.Key, CheckObjectHeld
	}
	if was, removed := follower.left[addressKey]; removed && sameObject(was.incarnation, asked) {
		return "", CheckObjectGone
	}
	if follower.part && !held {
		return "", CheckObjectUnknown
	}
	return "", CheckObjectUnseen
}

// sameObject says that two incarnations of one address are not known to be of two objects.
func sameObject(a, b *string) bool { return a == nil || b == nil || *a == "" || *b == "" || *a == *b }
