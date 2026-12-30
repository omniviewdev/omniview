package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/extmanifest"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/extplace"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/typeselect"
)

// The bounds of a command's facts, which arrive from the window and not from a manifest.
const (
	commandFactStringLimit = 4096
	commandFactListLimit   = 64
	commandFactItemLimit   = 256
)

// resourceReading is the host's own reading of a resource a window shows, each label test of it, and the declaration of
// its type in the catalog held.
type resourceReading interface {
	ReadShown(ctx context.Context, pluginID, connectionID, key string, tests []resource.LabelTest, facts []string) (resource.ShownAnswers, error)
	HeldType(pluginID, connection, typ string) (resourcev2.ResourceType, bool)
}

// commandDefinition is what a point and an offer both say that a command's question depends on.
type commandDefinition struct {
	kind, label string
	fields      map[string]string
	optional    []string
	// reads is whether it carries a schema or reads links, which no menu declaration does.
	reads bool
}

const endpointLimit = extensionSegmentLimit + len("/") + extensionSegmentLimit

func pointDefinition(point *extmanifest.Point) commandDefinition {
	return commandDefinition{kind: point.Kind, label: point.Label, fields: point.Fields, optional: point.Optional, reads: point.Schema != nil}
}

func offerDefinition(offer *extmanifest.Offer) commandDefinition {
	return commandDefinition{kind: offer.Kind, label: offer.Label, fields: offer.Fields, optional: offer.Optional, reads: offer.Schema != nil || offer.Linked != nil}
}

// ResolveExtensionCommand ties a command offer to the owner's live menu point
// and checks that its projected input is eligible for the binding. It reads no
// contributor code and cannot dispatch a command or grant resource authority.
func (pm *pluginManager) ResolveExtensionCommand(ctx context.Context, request actions.CommandRequest) (actions.CommandContract, bool) {
	var denied actions.CommandContract
	if owner, _, _ := strings.Cut(request.Point, "/"); owner == extplace.HostOwner {
		return pm.resolveHostCommand(ctx, request)
	}
	ownerID, pointID, ok := extensionEndpoint(request.Point)
	if !ok {
		return denied, false
	}
	contributorID, offerID, ok := extensionEndpoint(request.Offer)
	if !ok || offerID == "default" {
		return denied, false
	}
	owner := pm.currentInstall(ownerID, request.OwnerGeneration)
	contributor := pm.currentInstall(contributorID, request.ContributorGeneration)
	if owner == nil || contributor == nil {
		return denied, false
	}
	ownerManifest, ownerDigest, ok := pm.extensionCommandManifest(owner)
	if !ok {
		return denied, false
	}
	contributorManifest, contributorDigest, ok := pm.contributorCommandManifest(owner, contributor, ownerManifest, ownerDigest)
	if !ok {
		return denied, false
	}
	point := extensionOne(ownerManifest.Points, func(p *extmanifest.Point) bool { return p.ID == pointID })
	offer := extensionOne(contributorManifest.Offers, func(o *extmanifest.Offer) bool { return o.ID == offerID })
	binding := extensionCommandBindingOf(contributorManifest.Bindings, request.Point, offerID)
	if point == nil || offer == nil || binding == nil || !extensionCommandPlacement(point.Placement) ||
		point.Contract == nil || !extensionCommandProtocol(point.Protocol, ownerID) || point.Protocol != offer.Protocol {
		return denied, false
	}
	pointSays, offerSays := pointDefinition(point), offerDefinition(offer)
	if !pointSays.commanding(extplace.KindMenu) || !offerSays.commanding(extplace.KindMenu) {
		return denied, false
	}
	pointOptional, ok := pointSays.commandFacts()
	if !ok {
		return denied, false
	}
	offerOptional, ok := offerSays.commandFacts()
	if !ok || !maps.Equal(point.Fields, offer.Fields) || !maps.Equal(pointOptional, offerOptional) {
		return denied, false
	}
	question := commandQuestion(offer.Action)
	if question == nil || !extensionCommandInput(offer, offerOptional, binding, request.Input) {
		return denied, false
	}

	// Asset reads do not hold recordsMu. Do not associate bytes read while a
	// plugin changed with the retired load (or with its replacement).
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	if !pm.extensionCurrentLocked(ownerID, owner) || !pm.extensionCurrentLocked(contributorID, contributor) {
		return denied, false
	}
	contract := commandContract(offer, question, pm.records[contributorID].Metadata.Name)
	contract.ManifestDigest = [2][sha256.Size]byte{ownerDigest, contributorDigest}
	contract.OwnerLife, contract.ContributorLife = owner.life, contributor.life
	return contract, true
}

// contributorCommandManifest is the manifest of the contributor, which is the owner's where one plugin is both.
func (pm *pluginManager) contributorCommandManifest(
	owner, contributor *extensionInstall, held *extmanifest.Manifest, digest [sha256.Size]byte,
) (*extmanifest.Manifest, [sha256.Size]byte, bool) {
	if owner == contributor {
		return held, digest, true
	}
	return pm.extensionCommandManifest(contributor)
}

// resolveHostCommand is ResolveExtensionCommand for an offer at a point the host declares. The host has no manifest: the catalogue defines the point, so the facts it supplies and
// which of them are optional are its entry's, and the generation of the build of the catalogue is the owner's, so that a question confirmed for one build is not one for another. An item
// offer carries no definition of its own (extplace.Read leaves one out), and one that does is not the offer the host publishes. The owner lives as long as the plugin manager.
func (pm *pluginManager) resolveHostCommand(ctx context.Context, request actions.CommandRequest) (actions.CommandContract, bool) {
	var denied actions.CommandContract
	entry, ok := extplace.LookupHostPoint(request.Point)
	contributorID, offerID, valid := extensionEndpoint(request.Offer)
	life := pm.ctx
	if !ok || !valid || offerID == "default" || life == nil || !entry.Takes(extplace.ActionCommand) || request.OwnerGeneration != extplace.HostGeneration {
		return denied, false
	}
	contributor := pm.currentInstall(contributorID, request.ContributorGeneration)
	if contributor == nil {
		return denied, false
	}
	manifest, digest, ok := pm.extensionCommandManifest(contributor)
	if !ok {
		return denied, false
	}
	offer := extensionOne(manifest.Offers, func(o *extmanifest.Offer) bool { return o.ID == offerID })
	binding := extensionCommandBindingOf(manifest.Bindings, request.Point, offerID)
	if offer == nil || binding == nil || offer.Protocol != entry.HostPoint.Protocol || len(offer.Fields) != 0 || offer.Optional != nil {
		return denied, false
	}
	if says := offerDefinition(offer); !says.commanding(entry.Kind) {
		return denied, false
	}
	offer.Fields = entry.Facts
	optional := make(map[string]bool, len(entry.Optional))
	for _, fact := range entry.Optional {
		optional[fact] = true
	}
	// The fields of the set of facts that the offer names come with the point's, and an object may have none of one.
	if set := offer.Facts; set != nil {
		offer.Fields = maps.Clone(entry.Facts)
		for field, kind := range set.Fields {
			offer.Fields[field], optional[field] = kind, true
		}
	}
	question := commandQuestion(offer.Action)
	if question == nil || !extensionCommandInput(offer, optional, binding, request.Input) {
		return denied, false
	}
	// The menu of a resource is chosen on one, which the host reads itself. It is read before the lock: the read may ask
	// the resource's plugin for its catalog.
	var on commandSubject
	if entry.Kind == extplace.KindMenu && entry.Names != "" {
		if on, ok = pm.commandResource(ctx, offer, binding, request); !ok {
			return denied, false
		}
	}

	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	if !pm.extensionCurrentLocked(contributorID, contributor) {
		return denied, false
	}
	contract := commandContract(offer, question, pm.records[contributorID].Metadata.Name)
	contract.TargetLabel, contract.TargetPlugin, contract.TargetType, contract.TargetScope = on.name, on.plugin, on.typ, on.scope
	contract.TargetKind = on.kind
	contract.ManifestDigest = [2][sha256.Size]byte{sha256.Sum256([]byte(extplace.HostGeneration)), digest}
	contract.OwnerLife, contract.ContributorLife = life, contributor.life
	return contract, true
}

// commandContract is what the native question is asked from: its words, what it is for and who offers it. The caller adds what it was resolved against: the manifests (for a point the host declares, the
// build of the catalogue and the contributor's manifest) and the loads, so that an answer is for the same question and is withdrawn with either load.
func commandContract(offer *extmanifest.Offer, question *extmanifest.Confirm, contributorName string) actions.CommandContract {
	return actions.CommandContract{
		Title: question.Title, Body: question.Body, Verb: question.Verb, Label: offer.Label,
		ContributorName: contributorName, Destructive: question.Destructive != nil,
		ManifestDigest: [2][sha256.Size]byte{}, OwnerLife: nil, ContributorLife: nil,
	}
}

func (pm *pluginManager) extensionCommandManifest(install *extensionInstall) (*extmanifest.Manifest, [sha256.Size]byte, bool) {
	var zero [sha256.Size]byte
	published := install.manifestDigest.Load()
	if published == nil {
		return nil, zero, false
	}
	data, err := pm.readInstallAsset(install, extensionManifestFile, extensionManifestLimit)
	if err != nil || sha256.Sum256(data) != *published {
		return nil, zero, false
	}
	manifest, ok := commandManifest(data, install.id)
	if !ok {
		return nil, zero, false
	}
	return manifest, *published, true
}

// commandManifest reads the manifest of the plugin `id`, or says that no command's question can be asked from it. What the host does not understand of it, or refuses by its own rules, is not in the answer (extplace.Read).
func commandManifest(data []byte, id string) (*extmanifest.Manifest, bool) {
	manifest, _, err := extplace.Read(data)
	if err != nil || manifest.ID != id {
		return nil, false
	}
	return manifest, true
}

// extensionOne is the one item that matches, or nil when none does or more than one.
func extensionOne[T any](items []T, matches func(*T) bool) *T {
	var match *T
	for i := range items {
		if matches(&items[i]) {
			if match != nil {
				return nil
			}
			match = &items[i]
		}
	}
	return match
}

func extensionCommandBindingOf(bindings []extmanifest.Binding, point, offer string) *extmanifest.Binding {
	return extensionOne(bindings, func(b *extmanifest.Binding) bool { return b.Target == point && b.Offer == offer })
}

// extensionCommandPlacement reports whether a point's placement takes commands: the catalogue says which placements do.
func extensionCommandPlacement(placement string) bool {
	entry, found := extplace.Lookup(placement)
	return found && entry.Takes(extplace.ActionCommand)
}

func extensionCommandProtocol(protocol, owner string) bool {
	endpoint, major, versioned := strings.Cut(protocol, "@")
	provider, _, valid := extensionEndpoint(endpoint)
	if !versioned || !valid || provider != owner || len(major) < 1 || len(major) > 9 || major[0] == '0' {
		return false
	}
	for i := range len(major) {
		if major[i] < '0' || major[i] > '9' {
			return false
		}
	}
	return true
}

// commanding reports whether a declaration is one that a command's question can be asked for: of the kind its placement takes, with a label a menu can show, and with no schema or read
// of its own.
func (d commandDefinition) commanding(kind string) bool {
	return d.kind == kind && extensionCommandText(d.label) && !d.reads
}

// commandFacts reads the facts a point or an offer of an owner declares, and which of them it says are optional.
func (d commandDefinition) commandFacts() (map[string]bool, bool) {
	if d.fields == nil {
		return nil, false
	}
	for field, kind := range d.fields {
		if !extensionSegment(field) || kind != "string" && kind != "number" && kind != "list" {
			return nil, false
		}
	}
	if d.optional == nil {
		return nil, true
	}
	if len(d.optional) == 0 || len(d.optional) > len(d.fields) {
		return nil, false
	}
	optional := make(map[string]bool, len(d.optional))
	for _, field := range d.optional {
		if d.fields[field] == "" || optional[field] {
			return nil, false
		}
		optional[field] = true
	}
	return optional, true
}

// commandQuestion is the question of a command's action, or nil when the action asks none. A command's action carries no member of another kind of action.
func commandQuestion(action *extmanifest.Action) *extmanifest.Confirm {
	if action == nil || action.Kind != "command" || action.Confirm == nil || action.Point != nil || action.Offer != nil || action.ID != nil {
		return nil
	}
	q := action.Confirm
	if !extensionCommandText(q.Title) || !extensionCommandText(q.Body) || !extensionCommandText(q.Verb) || q.Destructive != nil && !*q.Destructive {
		return nil
	}
	return q
}

// extensionCommandText reports whether a text is one a person can read something of. The shape of the manifest bounds its length.
func extensionCommandText(value string) bool {
	return strings.TrimFunc(value, func(r rune) bool { return r == '\ufeff' || unicode.IsSpace(r) }) != ""
}

func extensionCommandWithinUnits(text string, remaining int) bool {
	for _, r := range text {
		remaining -= utf16.RuneLen(r)
		if remaining < 0 {
			return false
		}
	}
	return true
}

func extensionCommandInput(offer *extmanifest.Offer, optional map[string]bool, binding *extmanifest.Binding, input map[string]json.RawMessage) bool {
	if offer.Requests == nil || input == nil || len(offer.Requests) > len(offer.Fields) || len(input) > len(offer.Requests) {
		return false
	}
	facts := make(map[string]any, len(offer.Requests))
	present := 0
	for _, field := range offer.Requests {
		kind := offer.Fields[field]
		if _, duplicate := facts[field]; duplicate || kind == "" {
			return false
		}
		data, ok := input[field]
		if !ok && !optional[field] {
			return false
		}
		var value any
		if ok {
			if jsonv2.Unmarshal(data, &value) != nil || !extensionCommandFact(kind, value) {
				return false
			}
			present++
		}
		facts[field] = value
	}
	return present == len(input) && commandConditions(binding, facts)
}

func extensionCommandFact(kind string, value any) bool {
	switch kind {
	case "string":
		text, ok := value.(string)
		return ok && extensionCommandWithinUnits(text, commandFactStringLimit)
	case "number":
		number, ok := value.(float64)
		return ok && !math.IsNaN(number) && !math.IsInf(number, 0)
	case "list":
		list, ok := value.([]any)
		if !ok || len(list) > commandFactListLimit {
			return false
		}
		for _, item := range list {
			text, isString := item.(string)
			if !isString || !extensionCommandWithinUnits(text, commandFactItemLimit) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// commandConditions reports whether the facts meet every condition of a binding on a field. A condition's field is tested once. A condition on a link, on the resource's type or on what the connection
// serves, or on a label of the resource, is the window's to hold: it decides what a menu offers and grants nothing.
func commandConditions(binding *extmanifest.Binding, facts map[string]any) bool {
	if binding.When == nil {
		return true
	}
	seen := make(map[string]bool, len(binding.When))
	for _, condition := range binding.When {
		if windowCondition(condition) {
			continue
		}
		if condition.Linked != nil || condition.Type != nil || condition.Serves != nil || condition.Label != nil ||
			condition.Field == nil || seen[*condition.Field] || !commandCondition(condition, facts[*condition.Field]) {
			return false
		}
		seen[*condition.Field] = true
	}
	return len(binding.When) != 0
}

// windowCondition reports whether a condition is one test that the window holds by itself: `linked`, `type`, `serves` or
// `label` (with or without `equals`) and nothing else with it.
func windowCondition(condition extmanifest.Comparison) bool {
	if condition.Field != nil || condition.Includes != nil || condition.Equals != nil && condition.Label == nil {
		return false
	}
	held := 0
	for _, has := range []bool{condition.Linked != nil, condition.Type != nil, condition.Serves != nil, condition.Label != nil} {
		if has {
			held++
		}
	}
	return held == 1
}

func commandCondition(condition extmanifest.Comparison, fact any) bool {
	if list, ok := fact.([]any); ok {
		return condition.Equals == nil && condition.Includes != nil && slices.Contains(list, any(*condition.Includes))
	}
	var value any
	if fact == nil || condition.Includes != nil || jsonv2.Unmarshal(condition.Equals, &value) != nil {
		return false
	}
	switch wanted := value.(type) {
	case string:
		return fact == wanted
	case float64:
		return fact == wanted
	default:
		return false
	}
}

// extensionEndpoint parses the name of a point or an offer of a plugin, such as owner/tabs.
func extensionEndpoint(name string) (string, string, bool) {
	if len(name) > endpointLimit {
		return "", "", false
	}
	owner, local, ok := strings.Cut(name, "/")
	return owner, local, ok && extensionOwnerID(owner) && extensionSegment(local)
}

// commandSubject is what the host read of the resource a command is chosen on, as the question says it.
type commandSubject struct {
	plugin, name, typ, kind string
	scope                   []string
}

// commandResource holds a command of a resource's menu to what the host itself reads of the resource: the window names
// the resource by its address key and every fact it sends has to be the host's, the `type` and `label` tests of the
// binding are tested again, as is that the resource is of the set of facts that the offer names, and what comes back is what the question says of the resource: the host's name for it, or its
// id where it has none that can be shown. A `serves` or `linked` test stays the window's: it decides what a menu offers and
// grants nothing.
func (pm *pluginManager) commandResource(ctx context.Context, offer *extmanifest.Offer, binding *extmanifest.Binding, request actions.CommandRequest) (commandSubject, bool) {
	var none commandSubject
	at := request.Target.Resource
	if pm.resources == nil || at == nil || request.Target.Connection == "" {
		return none, false
	}
	tests, ok := commandLabelTests(binding)
	if !ok {
		return none, false
	}
	var named []string
	if set := offer.Facts; set != nil {
		for _, field := range offer.Requests {
			if _, of := set.Fields[field]; of {
				named = append(named, field)
			}
		}
	}
	answers, err := pm.resources.ReadShown(ctx, at.Plugin, request.Target.Connection, at.Key, tests, named)
	if err != nil || answers.Resource == nil || len(answers.Labels) != len(tests) ||
		slices.ContainsFunc(answers.Labels, func(answer resource.LabelAnswer) bool { return answer != resource.LabelYes }) {
		return none, false
	}
	held := answers.Resource
	incarnation := held.Reference.Incarnation
	if incarnation == nil || request.Target.ScopeKey != *incarnation || !commandTypeHolds(binding, held.Reference.Address) ||
		offer.Facts != nil && !commandSetHolds(offer.Facts, at.Plugin, held.Reference.Address) {
		return none, false
	}
	facts := resourceCommandFacts(at, request.Target.Connection, held)
	for field, data := range request.Input {
		var said any
		if jsonv2.Unmarshal(data, &said) != nil || !reflect.DeepEqual(said, facts[field]) {
			return none, false
		}
	}
	name := held.Name
	if apperror.CleanDisplayText(name) == "" {
		name = held.Reference.Address.ID
	}
	declared, _ := pm.resources.HeldType(at.Plugin, request.Target.Connection, held.Reference.Address.Type)
	return commandSubject{plugin: at.Plugin, name: name, typ: held.Reference.Address.Type, kind: declared.DisplayName, scope: held.Scope}, true
}

// commandLabelTests are the label tests of a binding, as the host is asked them.
func commandLabelTests(binding *extmanifest.Binding) ([]resource.LabelTest, bool) {
	var tests []resource.LabelTest
	for _, condition := range binding.When {
		if condition.Label == nil {
			continue
		}
		test := resource.LabelTest{Label: *condition.Label, Equals: nil}
		if condition.Equals != nil {
			var value string
			if jsonv2.Unmarshal(condition.Equals, &value) != nil {
				return nil, false
			}
			test.Equals = &value
		}
		tests = append(tests, test)
	}
	return tests, true
}

// commandTypeHolds reports whether the type of the resource is one that each `type` test of a binding names.
func commandTypeHolds(binding *extmanifest.Binding, address resourcev2.ResourceAddress) bool {
	for _, condition := range binding.When {
		if condition.Type != nil && !slices.ContainsFunc(condition.Type, func(s extmanifest.Selector) bool {
			return s.Provider == address.Provider && typeselect.Matches(s.Type, address.Type)
		}) {
			return false
		}
	}
	return true
}

// commandSetHolds reports whether the resource is one that a set of facts is of: the set is of the plugin whose resource
// it is, and names its type.
func commandSetHolds(set *extmanifest.FactSet, plugin string, address resourcev2.ResourceAddress) bool {
	owner, _, _ := strings.Cut(set.Protocol, "/")
	return owner == plugin && slices.ContainsFunc(set.Types, func(s extmanifest.Selector) bool {
		return s.Provider == address.Provider && typeselect.Matches(s.Type, address.Type)
	})
}

// resourceCommandFacts are the facts of a point of a resource from the host's own reading, as a command's input decodes:
// what the host has none of is absent.
func resourceCommandFacts(at *actions.CommandResource, connection string, held *resource.ShownResource) map[string]any {
	address := held.Reference.Address
	facts := map[string]any{
		"plugin": at.Plugin, "connection": connection, "resourceKey": at.Key,
		"resourceType": "type:" + address.Provider + "/" + address.Type, "provider": address.Provider, "type": address.Type, "id": address.ID,
	}
	if held.Name != "" {
		facts["name"] = held.Name
	}
	if held.Version != "" {
		facts["version"] = held.Version
	}
	if held.Scope != nil {
		scope := make([]any, len(held.Scope))
		for i, item := range held.Scope {
			scope[i] = item
		}
		facts["scope"] = scope
	}
	// A fact of a set never has the name of one of the point.
	for name, value := range held.Facts {
		if _, of := facts[name]; !of {
			facts[name] = value
		}
	}
	return facts
}
