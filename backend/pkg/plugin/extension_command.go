package plugin

import (
	"crypto/sha256"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"maps"
	"math"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/extplace"
)

const (
	commandManifestFieldLimit = 64
	commandMenuLabelLimit     = 256
	commandQuestionTitleLimit = 120
	commandQuestionBodyLimit  = 1024
	commandQuestionVerbLimit  = 32
	commandFactStringLimit    = 4096
	commandFactListLimit      = 64
	commandFactItemLimit      = 256
	commandComparisonLimit    = 4
)

// Read only the installed manifest data that determines a command's question.
// The renderer owns placement, projection and dispatch of the chosen command.
type extensionCommandManifest struct {
	Version  int                           `json:"schemaVersion"`
	ID       string                        `json:"id"`
	Points   []extensionCommandDeclaration `json:"points"`
	Offers   []extensionCommandDeclaration `json:"offers"`
	Bindings []extensionCommandBinding     `json:"bindings"`
}

type extensionCommandDeclaration struct {
	ID          string            `json:"id"`
	Label       string            `json:"label"`
	Kind        string            `json:"kind"`
	Protocol    string            `json:"protocol"`
	Fields      map[string]string `json:"fields"`
	Optional    jsontext.Value    `json:"optional"`
	Placement   string            `json:"placement"`
	Contract    jsontext.Value    `json:"contract"`
	Schema      jsontext.Value    `json:"schema"`
	Read        jsontext.Value    `json:"read"`
	RequestRead jsontext.Value    `json:"requestRead"`
	Requests    []string          `json:"requests"`
	Action      jsontext.Value    `json:"action"`
}

type extensionCommandBinding struct {
	Offer  string         `json:"offer"`
	Target string         `json:"target"`
	When   jsontext.Value `json:"when"`
}

type extensionCommandComparison struct {
	Field    string         `json:"field"`
	Equals   jsontext.Value `json:"equals"`
	Includes jsontext.Value `json:"includes"`
}

type extensionCommandQuestion struct {
	Title       string         `json:"title"`
	Body        string         `json:"body"`
	Verb        string         `json:"verb"`
	Destructive jsontext.Value `json:"destructive"`
}

// ResolveExtensionCommand ties a command offer to the owner's live menu point
// and checks that its projected input is eligible for the binding. It reads no
// contributor code and cannot dispatch a command or grant resource authority.
func (pm *pluginManager) ResolveExtensionCommand(request actions.CommandRequest) (actions.CommandContract, bool) {
	var denied actions.CommandContract
	if owner, _, _ := strings.Cut(request.Point, "/"); owner == extplace.HostOwner {
		return pm.resolveHostCommand(request)
	}
	ownerID, pointID, ok := readEndpoint(request.Point)
	if !ok {
		return denied, false
	}
	contributorID, offerID, ok := readEndpoint(request.Offer)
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
	contributorManifest, contributorDigest := ownerManifest, ownerDigest
	if owner != contributor {
		contributorManifest, contributorDigest, ok = pm.extensionCommandManifest(contributor)
		if !ok {
			return denied, false
		}
	}
	point := extensionCommandDeclarationOf(ownerManifest.Points, pointID)
	offer := extensionCommandDeclarationOf(contributorManifest.Offers, offerID)
	binding := extensionCommandBindingOf(contributorManifest.Bindings, request.Point, offerID)
	if point == nil || offer == nil || binding == nil || !extensionCommandPlacement(point.Placement) ||
		len(point.Contract) == 0 || point.Contract[0] != '{' || !extensionCommandProtocol(point.Protocol, ownerID) || point.Protocol != offer.Protocol {
		return denied, false
	}
	if !point.commanding(extplace.KindMenu) || !offer.commanding(extplace.KindMenu) {
		return denied, false
	}
	pointOptional, ok := point.commandFacts()
	if !ok {
		return denied, false
	}
	offerOptional, ok := offer.commandFacts()
	if !ok || !maps.Equal(point.Fields, offer.Fields) || !maps.Equal(pointOptional, offerOptional) {
		return denied, false
	}
	question := offer.question()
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

// resolveHostCommand is ResolveExtensionCommand for an offer at a point the host declares. The host has no manifest: the catalogue defines the point, so the facts it supplies and
// which of them are optional are its entry's, and the generation of the build of the catalogue is the owner's, so that a question confirmed for one build is not one for another. An item
// offer carries no definition of its own (CheckHostBindings refuses one at install), and one that does is not the offer the host publishes. The owner lives as long as the plugin manager.
func (pm *pluginManager) resolveHostCommand(request actions.CommandRequest) (actions.CommandContract, bool) {
	var denied actions.CommandContract
	entry, ok := extplace.LookupHostPoint(request.Point)
	contributorID, offerID, valid := readEndpoint(request.Offer)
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
	offer := extensionCommandDeclarationOf(manifest.Offers, offerID)
	binding := extensionCommandBindingOf(manifest.Bindings, request.Point, offerID)
	if offer == nil || binding == nil || !offer.commanding(entry.Kind) || offer.Protocol != entry.HostPoint.Protocol ||
		len(offer.Fields) != 0 || len(offer.Optional) != 0 {
		return denied, false
	}
	offer.Fields = entry.Facts
	optional := make(map[string]bool, len(entry.Optional))
	for _, fact := range entry.Optional {
		optional[fact] = true
	}
	question := offer.question()
	if question == nil || !extensionCommandInput(offer, optional, binding, request.Input) {
		return denied, false
	}

	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	if !pm.extensionCurrentLocked(contributorID, contributor) {
		return denied, false
	}
	contract := commandContract(offer, question, pm.records[contributorID].Metadata.Name)
	contract.ManifestDigest = [2][sha256.Size]byte{sha256.Sum256([]byte(extplace.HostGeneration)), digest}
	contract.OwnerLife, contract.ContributorLife = life, contributor.life
	return contract, true
}

// commandContract is what the native question is asked from: its words, what it is for and who offers it. The caller adds what it was resolved against: the manifests (for a point the host declares, the
// build of the catalogue and the contributor's manifest) and the loads, so that an answer is for the same question and is withdrawn with either load.
func commandContract(offer *extensionCommandDeclaration, question *extensionCommandQuestion, contributorName string) actions.CommandContract {
	return actions.CommandContract{
		Title: question.Title, Body: question.Body, Verb: question.Verb, Label: offer.Label,
		ContributorName: contributorName, Destructive: len(question.Destructive) != 0,
		ManifestDigest: [2][sha256.Size]byte{}, OwnerLife: nil, ContributorLife: nil,
	}
}

func (pm *pluginManager) extensionCommandManifest(install *extensionInstall) (extensionCommandManifest, [sha256.Size]byte, bool) {
	var denied, manifest extensionCommandManifest
	var zero [sha256.Size]byte
	published := install.manifestDigest.Load()
	if published == nil {
		return denied, zero, false
	}
	data, err := pm.readInstallAsset(install, extensionManifestFile, extensionManifestLimit)
	if err != nil || len(data) > extensionManifestLimit || sha256.Sum256(data) != *published ||
		jsonv2.Unmarshal(data, &manifest, jsonv2.RejectUnknownMembers(true)) != nil ||
		manifest.Version != 1 || manifest.ID != install.id || manifest.Points == nil || manifest.Offers == nil || manifest.Bindings == nil ||
		len(manifest.Points) > extensionListLimit || len(manifest.Offers) > extensionListLimit || len(manifest.Bindings) > extensionListLimit {
		return denied, zero, false
	}
	return manifest, *published, true
}

func extensionCommandDeclarationOf(declarations []extensionCommandDeclaration, id string) *extensionCommandDeclaration {
	var match *extensionCommandDeclaration
	for i := range declarations {
		if declarations[i].ID == id {
			if match != nil {
				return nil
			}
			match = &declarations[i]
		}
	}
	return match
}

func extensionCommandBindingOf(bindings []extensionCommandBinding, point, offer string) *extensionCommandBinding {
	var match *extensionCommandBinding
	for i := range bindings {
		if bindings[i].Target == point && bindings[i].Offer == offer {
			if match != nil {
				return nil
			}
			match = &bindings[i]
		}
	}
	return match
}

// extensionCommandPlacement reports whether a point's placement takes commands: the catalogue says which placements do.
func extensionCommandPlacement(placement string) bool {
	entry, found := extplace.Lookup(placement)
	return found && entry.Takes(extplace.ActionCommand)
}

func extensionCommandProtocol(protocol, owner string) bool {
	endpoint, major, versioned := strings.Cut(protocol, "@")
	provider, _, valid := readEndpoint(endpoint)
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
func (d *extensionCommandDeclaration) commanding(kind string) bool {
	return d.Kind == kind && extensionCommandText(d.Label, commandMenuLabelLimit) && len(d.Schema) == 0 && len(d.Read) == 0 && len(d.RequestRead) == 0
}

// commandFacts reads the facts a point or an offer of an owner declares, and which of them it says are optional.
func (d *extensionCommandDeclaration) commandFacts() (map[string]bool, bool) {
	if d.Fields == nil || len(d.Fields) > commandManifestFieldLimit {
		return nil, false
	}
	for field, kind := range d.Fields {
		if !extensionSegment(field) || kind != "string" && kind != "number" && kind != "list" {
			return nil, false
		}
	}
	if len(d.Optional) == 0 {
		return nil, true
	}
	var fields []string
	if jsonv2.Unmarshal(d.Optional, &fields) != nil || len(fields) == 0 || len(fields) > len(d.Fields) {
		return nil, false
	}
	optional := make(map[string]bool, len(fields))
	for _, field := range fields {
		if d.Fields[field] == "" || optional[field] {
			return nil, false
		}
		optional[field] = true
	}
	return optional, true
}

func (d *extensionCommandDeclaration) question() *extensionCommandQuestion {
	var action struct {
		Kind    string                    `json:"kind"`
		Confirm *extensionCommandQuestion `json:"confirm"`
	}
	if len(d.Action) == 0 || jsonv2.Unmarshal(d.Action, &action, jsonv2.RejectUnknownMembers(true)) != nil || action.Kind != "command" || action.Confirm == nil {
		return nil
	}
	q := action.Confirm
	if !extensionCommandText(q.Title, commandQuestionTitleLimit) || !extensionCommandText(q.Body, commandQuestionBodyLimit) || !extensionCommandText(q.Verb, commandQuestionVerbLimit) ||
		len(q.Destructive) != 0 && string(q.Destructive) != "true" {
		return nil
	}
	return q
}

func extensionCommandText(value string, limit int) bool {
	return extensionCommandWithinUnits(value, limit) && strings.TrimFunc(value, func(r rune) bool { return r == '\ufeff' || unicode.IsSpace(r) }) != ""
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

func extensionCommandInput(offer *extensionCommandDeclaration, optional map[string]bool, binding *extensionCommandBinding, input map[string]json.RawMessage) bool {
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
	return present == len(input) && binding.matches(facts)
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

func (b *extensionCommandBinding) matches(facts map[string]any) bool {
	if len(b.When) == 0 {
		return true
	}
	var conditions []extensionCommandComparison
	if jsonv2.Unmarshal(b.When, &conditions, jsonv2.RejectUnknownMembers(true)) != nil || len(conditions) == 0 || len(conditions) > commandComparisonLimit {
		return false
	}
	for i, condition := range conditions {
		for _, other := range conditions[:i] {
			if condition.Field == other.Field {
				return false
			}
		}
		if !condition.matches(facts[condition.Field]) {
			return false
		}
	}
	return true
}

func (c extensionCommandComparison) matches(fact any) bool {
	if list, ok := fact.([]any); ok {
		var value any
		if len(c.Equals) != 0 || jsonv2.Unmarshal(c.Includes, &value) != nil {
			return false
		}
		wanted, isString := value.(string)
		if !isString || !extensionCommandWithinUnits(wanted, commandFactItemLimit) {
			return false
		}
		for _, item := range list {
			if item == wanted {
				return true
			}
		}
		return false
	}
	var value any
	if fact == nil || len(c.Includes) != 0 || jsonv2.Unmarshal(c.Equals, &value) != nil {
		return false
	}
	switch wanted := value.(type) {
	case string:
		return extensionCommandWithinUnits(wanted, commandFactItemLimit) && fact == wanted
	case float64:
		return fact == wanted
	default:
		return false
	}
}
