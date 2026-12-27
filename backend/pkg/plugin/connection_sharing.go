package plugin

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/connshare"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/contract"
	v2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
	"github.com/omniviewdev/plugin-sdk/pkg/typeselect"
	sdklifecycle "github.com/omniviewdev/plugin-sdk/pkg/v1/lifecycle"
)

type sharingProcess struct {
	service *connshare.Service
	stop    func()
}
type sharingState struct {
	mu        sync.Mutex
	processes map[string]*sharingProcess
	resources resource.Controller
	boundary  *invocation.Boundary
}

// delegating is the resource controller's hub, which runs a connection action that names a ConnectionOwner and asks for the
// grant of the borrowed connection after the person's consent, on the instance of the owner's connection the person approved.
// What a window's run borrows it takes through SetBorrowing, before it asks.
type delegating interface {
	SetDelegator(actions.Delegator)
	SetPlanDelegator(actions.Delegator)
	SetBorrowing(actions.Borrowing)
}

// configureConnectionSharing lends connections between plugins through resources, with each delegated call admitted by
// boundary. Without either nothing is lent.
func (pm *pluginManager) configureConnectionSharing(resources resource.Controller, boundary *invocation.Boundary) {
	if resources == nil || boundary == nil {
		return
	}
	pm.sharing = &sharingState{mu: sync.Mutex{}, resources: resources, boundary: boundary, processes: make(map[string]*sharingProcess)}
	if hub, delegates := resources.(delegating); delegates {
		hub.SetDelegator(pm.beginPinnedDelegation)
		hub.SetPlanDelegator(pm.beginPlanDelegation)
		hub.SetBorrowing(pm)
	}
	if source, ok := resources.(interface{ AddConnectionChangeHook(func(string, string)) }); ok {
		source.AddConnectionChangeHook(pm.retireConnectionRoute)
	}
}

func ownerUnavailable() error {
	return v2.NewError("OWNER_UNAVAILABLE", "The connection owner is unavailable.")
}
func grantDenied() error {
	return v2.NewError("GRANT_DENIED", "Cross-plugin connection access is not permitted.")
}
func connectionNotStarted() error {
	return v2.NewError("CONNECTION_NOT_STARTED", "The owner connection is not started.")
}

const (
	// codeDependencyCycle is why an optional requirement that lies on a cycle of requirements is left out.
	codeDependencyCycle = "DEPENDENCY_CYCLE"
	// codeNotOffered says that an optional requirement is lent without the pairs that the owner does not export.
	codeNotOffered = "NOT_OFFERED"

	operationUpdate = "update"

	// namedTypes and namedType bound what a refusal says of the types that are not offered: how many, and how long one.
	namedTypes = 3
	namedType  = 80
)

// grantConnections is the only place a grant is made. An export of every type counts: the broker and the schema
// withholding hold back from every borrower what is never lent ([access.Judge], connshare). A required connection is
// granted whole or not at all; an optional one as far as the owner exports it.
func grantConnections(consumer, owner config.PluginMeta) (config.ConnectionGrant, error) {
	return config.GrantConnections(consumer, owner, config.LendEveryType())
}

// offeredOf is what the owner's exports hold of what the consumer asks of it, whether or not that is enough to be
// granted, and the asked pairs that they do not hold, wholly or in part. It grants nothing: it says why a grant lacks
// something.
func offeredOf(consumer, owner config.PluginMeta) (config.ConnectionGrant, []config.ConnectionPair) {
	var none config.ConnectionGrant
	requirement, asked := requirementOf(consumer, owner.ID)
	if !asked {
		return none, nil
	}
	requirement.Optional = true
	consumer.Requires = &config.RequiresSpec{Connections: []config.ConnectionRequirement{requirement}}
	offered, err := grantConnections(consumer, owner)
	var refused *config.NotExportedError
	if errors.As(err, &refused) {
		return none, refused.Missing
	}
	return offered, offered.Missing()
}

// requirementOf is what meta asks of the connections of owner.
func requirementOf(meta config.PluginMeta, owner string) (config.ConnectionRequirement, bool) {
	var none config.ConnectionRequirement
	if meta.Requires == nil {
		return none, false
	}
	at := slices.IndexFunc(meta.Requires.Connections, func(one config.ConnectionRequirement) bool { return one.Plugin == owner })
	if at < 0 {
		return none, false
	}
	return meta.Requires.Connections[at], true
}

// narrowed are the patterns that the requirement asks for one of the operations, each as far as the owner exports it: the asked pattern where the pair is not
// missing, and otherwise the exports that it covers. It is never a pattern of another pair.
func narrowed(requirement config.ConnectionRequirement, missing []config.ConnectionPair, owner config.PluginMeta, operations ...string) []string {
	lacks := pairSet(missing)
	var patterns []string
	seen := map[string]bool{}
	add := func(pattern string) {
		if !seen[pattern] {
			seen[pattern] = true
			patterns = append(patterns, pattern)
		}
	}
	for _, pair := range requirement.Pairs() {
		switch {
		case !slices.Contains(operations, pair.Operation):
		case !lacks[pair]:
			add(pair.ResourceType)
		default:
			for _, exported := range exportedWithin(owner, pair) {
				add(exported)
			}
		}
	}
	return patterns
}

// exportedWithin are the patterns of the owner's exports that hold a part, and not all, of an asked pair that is missing. The export of every type covers
// every pattern, so it is never a part of one.
func exportedWithin(owner config.PluginMeta, pair config.ConnectionPair) []string {
	if owner.Exports == nil || owner.Exports.Connections == nil {
		return nil
	}
	var within []string
	for _, grant := range owner.Exports.Connections.AsGrants() {
		if !slices.Contains(grant.Operations, pair.Operation) {
			continue
		}
		for _, exported := range grant.ResourceTypes {
			if exported != "*" && typeselect.Covers(pair.ResourceType, exported) {
				within = append(within, exported)
			}
		}
	}
	return within
}

func pairSet(pairs []config.ConnectionPair) map[config.ConnectionPair]bool {
	set := make(map[config.ConnectionPair]bool, len(pairs))
	for _, pair := range pairs {
		set[pair] = true
	}
	return set
}

// operationsOf are the operations that an action of effect takes of a type: a read gets or lists it, every other effect updates it.
func operationsOf(effect sdkaction.Effect) []string {
	if effect == sdkaction.EffectRead {
		return []string{"get", "enumerate"}
	}
	return []string{operationUpdate}
}

// lentOf is what a grant between two running plugins is made of: their records and the declarations in them, which are replaced whole.
type lentOf struct {
	borrower, lender *plugintypes.PluginRecord
	requires         *config.RequiresSpec
	exports          *config.ExportsSpec
}

// lentPair is what the manifests of two running plugins give the one of the other.
type lentPair struct {
	of             lentOf
	grant, offered config.ConnectionGrant
	missing        []config.ConnectionPair
	err            error
}

// lentBetween makes the grant between two running plugins once, and answers it while neither record nor declaration changes: a lent view asks for it at
// every delivery, and a manifest may be large.
func (pm *pluginManager) lentBetween(of lentOf, borrower, lender config.PluginMeta) *lentPair {
	key := [2]string{borrower.ID, lender.ID}
	if held, ok := pm.lent.Load(key); ok {
		if pair, stored := held.(*lentPair); stored && pair.of == of {
			return pair
		}
	}
	grant, err := grantConnections(borrower, lender)
	offered, missing := offeredOf(borrower, lender)
	pair := &lentPair{of: of, grant: grant, offered: offered, missing: missing, err: err}
	pm.lent.Store(key, pair)
	return pair
}

// forgetLent drops the grants that the plugin id has a part in.
func (pm *pluginManager) forgetLent(id string) {
	pm.lent.Range(func(key, _ any) bool {
		if pair, stored := key.([2]string); stored && (pair[0] == id || pair[1] == id) {
			pm.lent.Delete(key)
		}
		return true
	})
}

// refusedGrant is the refusal of a plugin whose required connection is not granted. It names what the owner does not
// offer: the types are those of the plugin's own manifest.
func refusedGrant(owner config.PluginMeta, cause error) error {
	var refused *config.NotExportedError
	if !errors.As(cause, &refused) {
		return grantDenied()
	}
	var types []string
	seen := map[string]bool{}
	for _, pair := range refused.Missing {
		if !seen[pair.ResourceType] {
			seen[pair.ResourceType] = true
			types = append(types, pair.ResourceType)
		}
	}
	more := ""
	if len(types) > namedTypes {
		more = fmt.Sprintf(" and %d more", len(types)-namedTypes)
		types = types[:namedTypes]
	}
	for i, typ := range types {
		types[i] = shownType(typ)
	}
	return v2.NewError("GRANT_DENIED", fmt.Sprintf("%s does not offer %s%s, which this plugin requires.",
		shownName(owner.Name, owner.ID), strings.Join(types, ", "), more))
}

// shownType is a type of a manifest fit to stand in a sentence: on one line, without what turns the words around it,
// and cut.
func shownType(typ string) string {
	typ = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.IsSpace(r) {
			return -1
		}
		return r
	}, typ)
	if runes := []rune(typ); len(runes) > namedType {
		return string(runes[:namedType-1]) + "…"
	}
	return typ
}

// ownerManifest is what the manifest of the owner id says: the host's own for a plugin it has built in.
func (pm *pluginManager) ownerManifest(id string) (config.PluginMeta, error) {
	if entry, builtin := pm.builtin(id); builtin {
		return entry.Metadata, nil
	}
	return pm.installedMetadata(id)
}

// leftOnACycle says that an optional requirement of consumer on owner is left out because it lies on a cycle: owner
// requires consumer, itself or through others. Starting it would wait for the start that asks. It is read from the
// manifests alone, before any owner starts, so that every plugin of the cycle sees the same answer.
func (pm *pluginManager) leftOnACycle(consumer string, requirement config.ConnectionRequirement) bool {
	if !requirement.Optional {
		return false
	}
	seen := map[string]bool{requirement.Plugin: true}
	for next := []string{requirement.Plugin}; len(next) != 0; {
		id := next[len(next)-1]
		next = next[:len(next)-1]
		if id == consumer {
			return true
		}
		meta, err := pm.ownerManifest(id)
		if err != nil || meta.Requires == nil {
			continue
		}
		for _, further := range meta.Requires.Connections {
			if !seen[further.Plugin] {
				seen[further.Plugin] = true
				next = append(next, further.Plugin)
			}
		}
	}
	return false
}

// LendingOf says what the manifests of two plugins give the windows' lending, as the two are now: nothing unless both run.
func LendingOf(manager Manager, consumer, owner string) resource.PluginLending {
	var lending resource.PluginLending
	pm, ok := manager.(*pluginManager)
	if !ok {
		return lending
	}
	borrowing, pair := pm.runningPair(consumer, owner)
	if pair == nil {
		return lending
	}
	lending.Running = true
	lending.Requirement, _ = requirementOf(borrowing, owner)
	// A grant that cannot be made is the empty one, which allows nothing: the window is told that the type is not shared.
	lending.Offered, lending.Grant = pair.offered, pair.grant
	if exports := pair.of.exports; exports != nil && exports.Connections != nil {
		lending.Actions = exports.Connections.Actions
	}
	return lending
}

// runningPair is what the manifests of two plugins give the one of the other, with the manifest of the consumer, and no
// pair unless both run.
func (pm *pluginManager) runningPair(consumer, owner string) (config.PluginMeta, *lentPair) {
	var none config.PluginMeta
	pm.recordsMu.RLock()
	borrower, lender := pm.records[consumer], pm.records[owner]
	if borrower == nil || lender == nil || borrower.Phase != lifecycle.PhaseRunning || lender.Phase != lifecycle.PhaseRunning {
		pm.recordsMu.RUnlock()
		return none, nil
	}
	borrowing, lends := borrower.Metadata, lender.Metadata
	of := lentOf{borrower: borrower, lender: lender, requires: borrowing.Requires, exports: lends.Exports}
	pm.recordsMu.RUnlock()
	return borrowing, pm.lentBetween(of, borrowing, lends)
}

// BorrowersOf are the running plugins that are granted something of what their manifests ask of owner's connections, in
// the order of their ids.
func BorrowersOf(manager Manager, owner string) []string {
	pm, ok := manager.(*pluginManager)
	if !ok {
		return nil
	}
	pm.recordsMu.RLock()
	var asking []string
	for id, record := range pm.records {
		if _, asks := requirementOf(record.Metadata, owner); asks && record.Phase == lifecycle.PhaseRunning {
			asking = append(asking, id)
		}
	}
	pm.recordsMu.RUnlock()
	slices.Sort(asking)
	return slices.DeleteFunc(asking, func(id string) bool {
		// A grant of nothing is refused. What is asked may be a group of types, which no grant can be asked about.
		_, pair := pm.runningPair(id, owner)
		return pair == nil || pair.err != nil
	})
}

// validateDependencies detects cycles before starting any owner. It never starts a connection. An optional requirement
// that cannot be met is left out: the plugin starts, and its borrowing of that owner is refused when it asks.
func (pm *pluginManager) validateDependencies(root config.PluginMeta) error {
	visiting := map[string]bool{}
	done := map[string]bool{}
	var visit func(config.PluginMeta) error
	visit = func(meta config.PluginMeta) error {
		if visiting[meta.ID] {
			return grantDenied()
		}
		if done[meta.ID] {
			return nil
		}
		if err := meta.Validate(); err != nil {
			return grantDenied()
		}
		visiting[meta.ID] = true
		defer delete(visiting, meta.ID)
		if meta.Requires != nil {
			follow := func(requirement config.ConnectionRequirement) error {
				owner, err := pm.ownerManifest(requirement.Plugin)
				if err != nil || !slices.Contains(owner.Capabilities, string(capability.Resource)) {
					return ownerUnavailable()
				}
				if _, grantErr := grantConnections(meta, owner); grantErr != nil {
					return refusedGrant(owner, grantErr)
				}
				return visit(owner)
			}
			for _, requirement := range meta.Requires.Connections {
				if pm.leftOnACycle(meta.ID, requirement) {
					continue
				}
				if err := follow(requirement); err != nil && !requirement.Optional {
					return err
				}
			}
		}
		done[meta.ID] = true
		return nil
	}
	return visit(root)
}

// currentOwner is the manifest that a grant of the owner id is made of now: the running one's, else the installed one.
func (pm *pluginManager) currentOwner(id string) (config.PluginMeta, error) {
	pm.recordsMu.RLock()
	if record := pm.records[id]; record != nil && record.Phase == lifecycle.PhaseRunning {
		meta := record.Metadata
		pm.recordsMu.RUnlock()
		return meta, nil
	}
	pm.recordsMu.RUnlock()
	return pm.ownerManifest(id)
}

// connectionAccess is what each requirement of meta gives by the manifests as they are: the pairs it asks, without
// those that the owner does not export, a group that it exports in part said as a part, and none where no grant can be
// made. An owner that is not there gives no pair.
func (pm *pluginManager) connectionAccess(meta config.PluginMeta) []plugintypes.ConnectionAccess {
	if meta.Requires == nil {
		return nil
	}
	var access []plugintypes.ConnectionAccess
	for _, requirement := range meta.Requires.Connections {
		one := plugintypes.ConnectionAccess{Plugin: requirement.Plugin, Pairs: []plugintypes.AccessPair{}}
		var missing []config.ConnectionPair
		var within config.PluginMeta
		granted := false
		if owner, err := pm.currentOwner(requirement.Plugin); err == nil && slices.Contains(owner.Capabilities, string(capability.Resource)) {
			_, missing = offeredOf(meta, owner)
			_, err = grantConnections(meta, owner)
			granted, within = err == nil, owner
		}
		lacks := pairSet(missing)
		for _, pair := range requirement.Pairs() {
			partly := lacks[pair] && len(exportedWithin(within, pair)) != 0
			if granted && (!lacks[pair] || partly) {
				one.Pairs = append(one.Pairs, plugintypes.AccessPair{Operation: pair.Operation, Type: pair.ResourceType, Partly: partly})
			}
		}
		access = append(access, one)
	}
	return access
}

// refusedRequirements says which requirements of meta give less than they ask as things are now, and why. It reads
// manifests from disk: the caller holds no lock of the records.
func (pm *pluginManager) refusedRequirements(meta config.PluginMeta) []plugintypes.RefusedRequirement {
	if meta.Requires == nil {
		return nil
	}
	var refused []plugintypes.RefusedRequirement
	for _, requirement := range meta.Requires.Connections {
		if code, missing := pm.refusalOf(meta, requirement); code != "" {
			refused = append(refused, plugintypes.RefusedRequirement{Plugin: requirement.Plugin, Code: code, Missing: missing})
		}
	}
	return refused
}

// refusalOf is why a requirement of meta gives less than it asks, empty where it gives all, and the pairs that the
// owner does not export. Of a required one only those are said: whatever else stops it stops the plugin, which its
// own state says.
func (pm *pluginManager) refusalOf(meta config.PluginMeta, requirement config.ConnectionRequirement) (string, []plugintypes.AccessPair) {
	unless := func(code string) (string, []plugintypes.AccessPair) {
		if requirement.Optional {
			return code, nil
		}
		return "", nil
	}
	pm.recordsMu.RLock()
	record := pm.records[requirement.Plugin]
	running := record != nil && record.Phase == lifecycle.PhaseRunning
	pm.recordsMu.RUnlock()
	// The plugins of a cycle that both run borrow from each other: the cycle only keeps one from starting the other.
	if !running && pm.leftOnACycle(meta.ID, requirement) {
		return codeDependencyCycle, nil
	}
	owner, err := pm.currentOwner(requirement.Plugin)
	if err != nil || !slices.Contains(owner.Capabilities, string(capability.Resource)) {
		return unless(v2.ErrorCode(ownerUnavailable()))
	}
	_, pairs := offeredOf(meta, owner)
	missing := make([]plugintypes.AccessPair, 0, len(pairs))
	for _, pair := range pairs {
		missing = append(missing, plugintypes.AccessPair{Operation: pair.Operation, Type: pair.ResourceType, Partly: len(exportedWithin(owner, pair)) != 0})
	}
	if _, err = grantConnections(meta, owner); err != nil {
		return v2.ErrorCode(grantDenied()), missing
	}
	if !running {
		return unless(v2.ErrorCode(ownerUnavailable()))
	}
	if len(missing) != 0 {
		return codeNotOffered, missing
	}
	return "", nil
}

// startRequiredOwners starts the owners that meta borrows from. An optional one that cannot be started is left out.
func (pm *pluginManager) startRequiredOwners(meta config.PluginMeta) error {
	if meta.Requires == nil || len(meta.Requires.Connections) == 0 {
		return nil
	}
	if pm.sharing == nil {
		return ownerUnavailable()
	}
	if err := pm.validateDependencies(meta); err != nil {
		return err
	}
	states, err := pm.readPluginStateJSON()
	if err != nil {
		return ownerUnavailable()
	}
	for _, req := range meta.Requires.Connections {
		if pm.leftOnACycle(meta.ID, req) {
			continue
		}
		opts := &LoadPluginOptions{dependencyOwner: true}
		for i := range states {
			if states[i].ID == req.Plugin {
				opts.ExistingState = &states[i]
				break
			}
		}
		if startErr := pm.startRequiredOwner(meta, req.Plugin, opts); startErr != nil && !req.Optional {
			return startErr
		}
	}
	return nil
}

func (pm *pluginManager) startRequiredOwner(meta config.PluginMeta, id string, opts *LoadPluginOptions) error {
	// An owner that runs a committed installation is not loaded again: an update of it whose cleanup is still pending refuses a load.
	if err := pm.ensureOwnerRuns(id, opts); err != nil {
		var refused *plugintypes.IncompatibleError
		if errors.As(err, &refused) {
			// An owner that waits itself passes on what it waits for: that update is the one that starts them all.
			waitsFor := cmp.Or(refused.WaitsFor, id)
			if refused.Unfit != nil {
				// What the owner lacks is the owner's to list.
				return unfitRefusal(&plugintypes.Unfit{Fit: refused.Unfit.Fit, Lacks: nil, More: 0}, waitsFor)
			}
			return &plugintypes.IncompatibleError{Incompatibility: plugintypes.Incompatibility{
				PluginProtocol: plugintypes.CurrentProtocolVersion, Accepted: plugintypes.AcceptedProtocols(), Wire: false, WaitsFor: waitsFor, MinOmniview: refused.MinOmniview,
			}}
		}
		return ownerUnavailable()
	}
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	owner := pm.records[id]
	if owner == nil || owner.Phase != lifecycle.PhaseRunning || !slices.Contains(owner.Capabilities, capability.Resource) {
		return ownerUnavailable()
	}
	if _, err := grantConnections(meta, owner.Metadata); err != nil {
		return refusedGrant(owner.Metadata, err)
	}
	return nil
}

func (pm *pluginManager) ensureOwnerRuns(id string, opts *LoadPluginOptions) error {
	pm.recordsMu.RLock()
	record := pm.records[id]
	running := record != nil && record.Phase == lifecycle.PhaseRunning
	pm.recordsMu.RUnlock()
	if running {
		if recovery, err := pm.readArchiveRecovery(id); err == nil && recovery != nil && recovery.committed {
			return nil
		}
	}
	_, err := pm.LoadPlugin(id, opts)
	if err == nil && !running {
		// This load looked for no borrower: the release of the lock of the load it serves does.
		pm.recordsMu.Lock()
		pm.ownersToStartFor = append(pm.ownersToStartFor, id)
		pm.recordsMu.Unlock()
	}
	return err
}

func (pm *pluginManager) bindConnectionSharing(meta config.PluginMeta, backend plugintypes.PluginBackend) error {
	if meta.Requires == nil || len(meta.Requires.Connections) == 0 {
		return nil
	}
	if pm.sharing == nil {
		return ownerUnavailable()
	}
	resources, ok := pm.sharing.resources.(connshare.Resources)
	if !ok {
		return ownerUnavailable()
	}
	raw, err := backend.Dispense("lifecycle")
	if err != nil {
		return ownerUnavailable()
	}
	client, ok := raw.(*sdklifecycle.Client)
	if !ok {
		return ownerUnavailable()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	info, err := client.GetInfo(ctx)
	if err != nil || info.GetPluginId() != meta.ID {
		return ownerUnavailable()
	}
	if spoken := info.GetHostConnectionsVersion(); spoken < contract.HostConnectionsWire {
		// A process of an older host's build: the plugin needs an update, and the owner has no part in it.
		return &plugintypes.IncompatibleError{Incompatibility: plugintypes.Incompatibility{
			PluginProtocol: backend.NegotiatedVersion(), Accepted: plugintypes.AcceptedProtocols(), Wire: true, WaitsFor: "", MinOmniview: nil,
		}}
	} else if spoken != contract.HostConnectionsWire {
		return ownerUnavailable()
	}
	service := connshare.New(meta.ID, resources, pm.sharing.boundary)
	stop, err := client.ServeHostConnections(ctx, service)
	if err != nil {
		service.Close()
		return err
	}
	pm.sharing.mu.Lock()
	old := pm.sharing.processes[meta.ID]
	pm.sharing.processes[meta.ID] = &sharingProcess{service: service, stop: stop}
	pm.sharing.mu.Unlock()
	if old != nil {
		old.service.Close()
		old.stop()
	}
	return nil
}

func (pm *pluginManager) retireConnectionSharing(id string) {
	pm.detachConnectionSharing(id).stop()
}

func (pm *pluginManager) detachConnectionSharing(id string) callbackServer {
	pm.forgetLent(id)
	// Every end of a plugin passes here: the windows that read through it, or for it, are told no more.
	if lent, ok := pm.controllerFor(capability.Resource).(interface{ RevokeLent(string) }); ok {
		lent.RevokeLent(id)
	}
	if pm.sharing == nil {
		return nil
	}
	pm.sharing.mu.Lock()
	own := pm.sharing.processes[id]
	delete(pm.sharing.processes, id)
	others := make([]*sharingProcess, 0, len(pm.sharing.processes))
	for _, process := range pm.sharing.processes {
		others = append(others, process)
	}
	pm.sharing.mu.Unlock()
	if own != nil {
		own.service.Close()
	}
	for _, process := range others {
		process.service.RetireOwner(id)
	}
	if own == nil {
		return nil
	}
	return own.stop
}

func (pm *pluginManager) retireConnectionRoute(owner, connection string) {
	if pm.sharing == nil {
		return
	}
	pm.sharing.mu.Lock()
	processes := make([]*sharingProcess, 0, len(pm.sharing.processes))
	for _, process := range pm.sharing.processes {
		processes = append(processes, process)
	}
	pm.sharing.mu.Unlock()
	for _, process := range processes {
		process.service.RetireConnection(owner, connection)
	}
}

func (pm *pluginManager) ownerStates(ctx context.Context, owner string) ([]resource.BorrowableConnection, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	reader, ok := pm.sharing.resources.(interface {
		BorrowableConnections(string) []resource.BorrowableConnection
	})
	if !ok {
		return nil, ownerUnavailable()
	}
	return reader.BorrowableConnections(owner), nil
}

// MayBorrow is [actions.Borrowing.MayBorrow], by the manifests of the two plugins as they are now.
func (pm *pluginManager) MayBorrow(consumer string, descriptor sdkaction.Descriptor) error {
	_, err := pm.loanOf(consumer, descriptor)
	return err
}

// loanParties is what the manifests of a window's loan say: what they call the two plugins, the grant between them, and what
// the one asks of the other.
type loanParties struct {
	asks, owner string
	grant       config.ConnectionGrant
	requirement config.ConnectionRequirement
	// missing are the asked pairs that the owner does not export.
	missing []config.ConnectionPair
}

// loanOf answers the parties of a window's loan, or refuses it: both plugins run, the grant can be made, and the owner exports
// a pair of what the action takes.
func (pm *pluginManager) loanOf(consumer string, descriptor sdkaction.Descriptor) (loanParties, error) {
	var parties loanParties
	pm.recordsMu.RLock()
	source, owner := pm.records[consumer], pm.records[descriptor.ConnectionOwner]
	if source == nil || owner == nil || source.Phase != lifecycle.PhaseRunning || owner.Phase != lifecycle.PhaseRunning {
		pm.recordsMu.RUnlock()
		return parties, ownerUnavailable()
	}
	borrower, lender := source.Metadata, owner.Metadata
	of := lentOf{borrower: source, lender: owner, requires: borrower.Requires, exports: lender.Exports}
	pm.recordsMu.RUnlock()
	requirement, asked := requirementOf(borrower, descriptor.ConnectionOwner)
	pair := pm.lentBetween(of, borrower, lender)
	parties.requirement, parties.missing = requirement, pair.missing
	// An action that could reach nothing by the two manifests is neither offered nor asked about.
	if pair.err != nil || !asked || len(narrowed(requirement, pair.missing, lender, operationsOf(descriptor.Effect)...)) == 0 {
		return parties, grantDenied()
	}
	parties.asks, parties.owner, parties.grant = borrower.Name, lender.Name, pair.grant
	return parties, nil
}

// allowsChosen says whether the grant lends what an action of effect does to an object of a type: it is seen in the
// catalog, and it takes `update` to change it.
func allowsChosen(grant config.ConnectionGrant, typ string, effect sdkaction.Effect) bool {
	return grant.Allows("catalog", typ) && (effect == sdkaction.EffectRead || grant.Allows(operationUpdate, typ))
}

// lentKind is what the owner calls the type of the object at address, where its connection's catalog has that type and grant
// lends it to an action of effect.
func lentKind(grant config.ConnectionGrant, catalog v2.Catalog, address v2.ResourceAddress, effect sdkaction.Effect) (string, bool) {
	if address.Provider != catalog.Provider {
		return "", false
	}
	for _, typ := range catalog.Types {
		if typ.Type == address.Type && !resource.NeverLent(typ) && allowsChosen(grant, typ.Type, effect) {
			return cmp.Or(typ.DisplayName, typ.Type), true
		}
	}
	return "", false
}

// askedFor is the patterns that the requirement asks for one of the operations, and never a pattern of another pair, in the order written. offered says of each
// that the owner exports one of those pairs.
func (parties loanParties) askedFor(operations []string) ([]string, map[string]bool) {
	var patterns []string
	offered, lacks := map[string]bool{}, pairSet(parties.missing)
	for _, pair := range parties.requirement.Pairs() {
		if !slices.Contains(operations, pair.Operation) {
			continue
		}
		if _, listed := offered[pair.ResourceType]; !listed {
			patterns = append(patterns, pair.ResourceType)
		}
		offered[pair.ResourceType] = offered[pair.ResourceType] || !lacks[pair]
	}
	return patterns, offered
}

// lentReach is [access.Borrowed.Reach]: the types that the grant lends to an action of effect on the connection whose catalog this
// is, by name: the borrower's manifest does not choose which of them a question names first. A read reaches what it may get or enumerate, every other effect what it may update.
// A type that the catalog does not list stands by its key, as does a group of which it lists none. What the owner does not export is not named.
func lentReach(parties loanParties, catalog v2.Catalog, effect sdkaction.Effect) []string {
	operations := operationsOf(effect)
	patterns, offered := parties.askedFor(operations)
	lends := func(typ string) bool {
		return slices.ContainsFunc(operations, func(operation string) bool { return parties.grant.Allows(operation, typ) })
	}
	shared := actions.SharedTypeNames(catalog.Types)
	var reach []string
	said := make(map[string]bool)
	for _, pattern := range patterns {
		listed := false
		for i := range catalog.Types {
			typ := &catalog.Types[i]
			if !typeselect.Overlaps(pattern, typ.Type) {
				continue
			}
			listed = true
			if said[typ.Type] || resource.NeverLent(*typ) || !lends(typ.Type) {
				continue
			}
			said[typ.Type] = true
			name := cmp.Or(typ.DisplayName, typ.Type)
			if shared[typ.Type] && typ.DisplayName != "" {
				name += " (" + typ.Type + ")"
			}
			reach = append(reach, name)
		}
		if !listed && offered[pattern] {
			reach = append(reach, pattern)
		}
	}
	slices.SortFunc(reach, func(a, b string) int { return cmp.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return reach
}

// Borrow is [actions.Borrowing.Borrow]: the loan of one window's run, pinned before the person is asked as an agent's is.
func (pm *pluginManager) Borrow(
	ctx context.Context, consumer string, descriptor sdkaction.Descriptor, connection string, chosen *v2.ResourceReference,
) (actions.Loan, error) {
	var loan actions.Loan
	parties, err := pm.loanOf(consumer, descriptor)
	if err != nil {
		return loan, err
	}
	if pm.sharing == nil {
		return loan, ownerUnavailable()
	}
	resources, ok := pm.sharing.resources.(connshare.Resources)
	if !ok {
		return loan, ownerUnavailable()
	}
	states, err := pm.ownerStates(ctx, descriptor.ConnectionOwner)
	if err != nil {
		return loan, ownerUnavailable()
	}
	if !slices.ContainsFunc(states, func(state resource.BorrowableConnection) bool { return state.ID == connection && state.Started }) {
		return loan, connectionNotStarted()
	}
	// The route is watched before the owner's connection is read: a retirement after the watch began ends the question, and one
	// before it leaves an observation that the grant refuses.
	lent := pm.WatchBorrowedRoute(ctx, consumer, descriptor.ConnectionOwner, connection)
	catalog, observed, err := resources.ObserveCatalog(invocation.HostContext(lent), descriptor.ConnectionOwner, v2.AccessRoute{Connection: connection})
	if err != nil {
		return loan, err
	}
	loan.Check = func() error { return pm.MayBorrow(consumer, descriptor) }
	if chosen != nil {
		var isLent bool
		if loan.ChosenKind, isLent = lentKind(parties.grant, catalog, chosen.Address, descriptor.Effect); !isLent {
			return loan, grantDenied()
		}
		held, refused := pm.holdsChosen(descriptor.ConnectionOwner, connection, *chosen)
		if refused != nil {
			return loan, refused
		}
		loan.Check = func() error {
			now, denied := pm.loanOf(consumer, descriptor)
			if denied != nil {
				return denied
			}
			if !allowsChosen(now.grant, held.Address.Type, descriptor.Effect) {
				return grantDenied()
			}
			_, gone := pm.holdsChosen(descriptor.ConnectionOwner, connection, held)
			return gone
		}
	}
	loan.Object = func(address v2.ResourceAddress) (string, error) {
		now, denied := pm.loanOf(consumer, descriptor)
		if denied != nil {
			return "", denied
		}
		kind, isLent := lentKind(now.grant, catalog, address, descriptor.Effect)
		if !isLent {
			return "", grantDenied()
		}
		return kind, nil
	}
	loan.Context = connshare.WithOwnerPin(lent, observed)
	loan.PluginName, loan.OwnerName = parties.asks, parties.owner
	// The grant for the call is made on the catalog and the plugins read here, or not at all, so it reaches no more than this says.
	loan.Reach = lentReach(parties, catalog, descriptor.Effect)
	// What reaches nothing is not put to the person.
	if len(loan.Reach) == 0 {
		return loan, grantDenied()
	}
	return loan, nil
}

// holdsChosen refuses an object that the host itself does not hold on connection of owner, and one of another incarnation
// than chosen names. It answers chosen with the incarnation the host holds, which the call is then held to.
func (pm *pluginManager) holdsChosen(owner, connection string, chosen v2.ResourceReference) (v2.ResourceReference, error) {
	changed := v2.NewError("CONFLICT", "The object you chose is gone, or another one is in its place. Choose it again.")
	holding, ok := pm.sharing.resources.(interface {
		HeldIncarnation(pluginID, connectionID, key string) (string, bool)
	})
	key, err := v2.AddressKey(chosen.Address)
	if err != nil || !ok {
		return chosen, changed
	}
	incarnation, held := holding.HeldIncarnation(owner, connection, key)
	if !held || chosen.Incarnation != nil && *chosen.Incarnation != incarnation {
		return chosen, changed
	}
	chosen.Incarnation = &incarnation
	return chosen, nil
}

// beginPinnedDelegation is the hub's delegation. The call carries the instance of the owner's connection that the person approved
// it on (connshare.WithOwnerPin), and the grant is made on that instance or not at all: a call that carries none is refused.
func (pm *pluginManager) beginPinnedDelegation(ctx context.Context, consumer string, desc sdkaction.Descriptor, connection string) ([]byte, func(), error) {
	pinned, ok := connshare.OwnerPin(ctx)
	if !ok {
		return nil, nil, v2.DelegationNotActive()
	}
	return pm.delegate(ctx, consumer, desc, connection, pinned)
}

// beginPlanDelegation is the hub's delegation for a plan: on the pinned instance as beginPinnedDelegation, and read only
// whatever the action's effect, so that the planner's call writes nothing.
func (pm *pluginManager) beginPlanDelegation(ctx context.Context, consumer string, desc sdkaction.Descriptor, connection string) ([]byte, func(), error) {
	desc.Effect = sdkaction.EffectRead
	return pm.beginPinnedDelegation(ctx, consumer, desc, connection)
}

// WatchBorrowedRoute answers a context that ends with ctx, or when consumer can no longer borrow connection of owner: the
// connection changes or stops, the owner or the consumer stops. A consumer that borrows nothing now answers an ended context.
func (pm *pluginManager) WatchBorrowedRoute(ctx context.Context, consumer, owner, connection string) context.Context {
	var process *sharingProcess
	if pm.sharing != nil {
		pm.sharing.mu.Lock()
		process = pm.sharing.processes[consumer]
		pm.sharing.mu.Unlock()
	}
	if process == nil {
		ended, cancel := context.WithCancel(ctx)
		cancel()
		return ended
	}
	return process.service.WatchRoute(ctx, owner, v2.AccessRoute{Connection: connection})
}

func (pm *pluginManager) delegate(ctx context.Context, consumer string, desc sdkaction.Descriptor, connection string, pinned resource.Observation) ([]byte, func(), error) {
	if pm.sharing == nil {
		return nil, nil, ownerUnavailable()
	}
	pm.sharing.mu.Lock()
	process := pm.sharing.processes[consumer]
	pm.sharing.mu.Unlock()
	if process == nil {
		return nil, nil, ownerUnavailable()
	}
	pm.recordsMu.RLock()
	source := pm.records[consumer]
	owner := pm.records[desc.ConnectionOwner]
	if source == nil || owner == nil || source.Phase != lifecycle.PhaseRunning || owner.Phase != lifecycle.PhaseRunning {
		pm.recordsMu.RUnlock()
		return nil, nil, ownerUnavailable()
	}
	consumerMeta, ownerMeta := source.Metadata, owner.Metadata
	consumerDeclaration, consumerErr := json.Marshal(consumerMeta.Requires)
	ownerDeclaration, ownerErr := json.Marshal(ownerMeta.Exports)
	pm.recordsMu.RUnlock()
	if consumerErr != nil || ownerErr != nil {
		return nil, nil, grantDenied()
	}
	grant, err := grantConnections(consumerMeta, ownerMeta)
	if err != nil {
		return nil, nil, grantDenied()
	}
	validate := func() error {
		pm.sharing.mu.Lock()
		current := pm.sharing.processes[consumer] == process
		pm.sharing.mu.Unlock()
		pm.recordsMu.RLock()
		current = current && pm.records[consumer] == source && pm.records[desc.ConnectionOwner] == owner && source.Phase == lifecycle.PhaseRunning && owner.Phase == lifecycle.PhaseRunning
		currentConsumer, consumerErr := json.Marshal(source.Metadata.Requires)
		currentOwner, ownerErr := json.Marshal(owner.Metadata.Exports)
		pm.recordsMu.RUnlock()
		current = current && consumerErr == nil && ownerErr == nil && bytes.Equal(currentConsumer, consumerDeclaration) && bytes.Equal(currentOwner, ownerDeclaration)
		if !current {
			return ownerUnavailable()
		}
		states, err := pm.ownerStates(ctx, desc.ConnectionOwner)
		if err != nil {
			return ownerUnavailable()
		}
		index := slices.IndexFunc(states, func(state resource.BorrowableConnection) bool {
			return state.ID == connection
		})
		if index < 0 || !states[index].Started {
			return connectionNotStarted()
		}
		return nil
	}
	// What the borrower is told of types the owner could not read is of those it may see in the catalog, and of no other.
	requirement, _ := requirementOf(consumerMeta, desc.ConnectionOwner)
	_, missing := offeredOf(consumerMeta, ownerMeta)
	asked := narrowed(requirement, missing, ownerMeta, "catalog")
	// A read declaration only narrows the manifest grant; no effect expands it.
	return process.service.Begin(ctx, desc.ConnectionOwner, v2.AccessRoute{Connection: connection}, grant, desc.Effect == sdkaction.EffectRead, &pinned, validate, asked...)
}

// BorrowedConnections is a sanitized, grant-aware owner inventory for relay presentation.
func (pm *pluginManager) BorrowedConnections(ctx context.Context, consumer, owner string, startedOnly bool) ([]types.Connection, error) {
	if pm.sharing == nil {
		return nil, ownerUnavailable()
	}
	pm.recordsMu.RLock()
	source, provider := pm.records[consumer], pm.records[owner]
	if source == nil || provider == nil || source.Phase != lifecycle.PhaseRunning || provider.Phase != lifecycle.PhaseRunning {
		pm.recordsMu.RUnlock()
		return nil, ownerUnavailable()
	}
	_, err := grantConnections(source.Metadata, provider.Metadata)
	consumerDecl, consumerErr := json.Marshal(source.Metadata.Requires)
	ownerDecl, ownerErr := json.Marshal(provider.Metadata.Exports)
	pm.recordsMu.RUnlock()
	if consumerErr != nil || ownerErr != nil {
		return nil, grantDenied()
	}
	if err != nil {
		return nil, grantDenied()
	}
	states, err := pm.ownerStates(ctx, owner)
	if err != nil {
		return nil, fmt.Errorf("owner inventory unavailable: %w", err)
	}
	pm.recordsMu.RLock()
	current := pm.records[consumer] == source && pm.records[owner] == provider && source.Phase == lifecycle.PhaseRunning && provider.Phase == lifecycle.PhaseRunning
	currentConsumer, consumerErr := json.Marshal(source.Metadata.Requires)
	currentOwner, ownerErr := json.Marshal(provider.Metadata.Exports)
	pm.recordsMu.RUnlock()
	if !current || consumerErr != nil || ownerErr != nil || !bytes.Equal(consumerDecl, currentConsumer) || !bytes.Equal(ownerDecl, currentOwner) {
		return nil, ownerUnavailable()
	}
	out := make([]types.Connection, 0, len(states))
	for _, state := range states {
		if !startedOnly || state.Started {
			out = append(out, types.Connection{ID: state.ID, Name: state.Name})
		}
	}
	return out, nil
}
