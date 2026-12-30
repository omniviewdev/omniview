package plugin

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/credentialhost"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/plugin-sdk/pkg/credential"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// Suggestions of ways to fill the slots of a connection that nothing is bound to. A suggestion is computed when it is
// asked for, from what the host holds then, and nothing is kept of it. It is never a grant: it writes nothing, binds
// nothing, asks a person nothing and asks no issuer for a lease. A person accepts one with CreateIssuedCredential and
// SetCredentialBinding, which ask what they always ask. There are two reasons to suggest a way:
//
//  1. The sign-in. The configuration of the connection says what it signs in with (types.Connection.SignIn), a connection
//     of another plugin holds that value as a configured key, and that plugin has an issuer that the host serves, that
//     reads no credential, makes a type that the slot takes, takes every setting that the sign-in states and needs none
//     that it does not, and offers that connection as a candidate. A recipe that the host already holds of exactly that is
//     offered to be bound, and no other is made.
//  2. The audience. A credential that a plugin issues, whose lease that is served to this plugin now names the server that
//     the connection reaches (its configured http.origin). Only this plugin's own leases are read.
//
// The sign-in comes first: an audience says which server a credential is for and not who it signs in as, so that of
// several roles on one server it would put another identity before the one that the configuration states. A credential
// that fits for both is one way, of the sign-in.
//
// Every way that fits counts, and a slot is given up to maxSuggestionsPerSlot of them with the number left out: none is
// picked over another. So that no plugin takes the places of another, each issuing plugin is given one place before any is
// given a second (slotWays.pick).
//
// A plugin says what its connections hold and how many it has, so what is gathered is bounded by what issuers offer and
// not by it: the issuers that fit are found and asked first, and only the holders that one of them offers are kept.

// maxSuggestionsPerSlot is the most ways that one slot is given.
const maxSuggestionsPerSlot = 4

// CredentialSuggestionAction says what accepting a suggestion does.
type CredentialSuggestionAction string

const (
	// CredentialSuggestionBind: bind the slot to a credential that the host has already (SetCredentialBinding).
	CredentialSuggestionBind CredentialSuggestionAction = "bind"
	// CredentialSuggestionCreate: make a credential that a plugin issues (CreateIssuedCredential) and bind the slot to it.
	CredentialSuggestionCreate CredentialSuggestionAction = "create"
)

// CredentialSuggestionReason says why a way to fill a slot is suggested.
type CredentialSuggestionReason string

const (
	// CredentialSuggestionAudience: the issuer of a credential that the host holds says that it is for the server that the
	// connection reaches.
	CredentialSuggestionAudience CredentialSuggestionReason = "audience"
	// CredentialSuggestionSignIn: the configuration of the connection signs in with what a connection of another plugin
	// holds, and that plugin issues a credential of it.
	CredentialSuggestionSignIn CredentialSuggestionReason = "sign-in"
)

// CredentialSlotSuggestions are the ways to fill one slot that nothing is bound to.
type CredentialSlotSuggestions struct {
	Slot string                 `json:"slot"`
	Ways []CredentialSuggestion `json:"ways"`
	// LeftOut is how many more ways fit the slot than Ways holds.
	LeftOut int `json:"leftOut"`
	// Unanswered says that an issuer that could have had a way for the slot did not say what it offers, so that Ways may
	// lack one. A slot with no way and no such issuer is not listed.
	Unanswered bool `json:"unanswered"`
}

// CredentialSuggestion is one way to fill a slot. It holds ids and settings, and no material.
type CredentialSuggestion struct {
	Action CredentialSuggestionAction `json:"action"`
	Reason CredentialSuggestionReason `json:"reason"`
	// Credential is the credential to bind, and is empty when one is to be made.
	Credential credentialhost.CredentialID `json:"credential"`
	// IssuerPlugin, Issuer, Candidate and Parameters are what the credential is made of, or is to be made of.
	IssuerPlugin string            `json:"issuerPlugin"`
	Issuer       string            `json:"issuer"`
	Candidate    string            `json:"candidate"`
	Parameters   map[string]string `json:"parameters"`
	// HolderPlugin and HolderConnection are the connection that holds what this one signs in with, and are empty for an
	// audience.
	HolderPlugin     string `json:"holderPlugin"`
	HolderConnection string `json:"holderConnection"`
}

// connectionLists is what the plugins list of their connections (resource.Controller).
type connectionLists interface {
	// VisitConnections calls visit with each connection of each plugin, in no order. visit keeps no pointer, changes
	// nothing and calls nothing that lists.
	VisitConnections(visit func(pluginID string, connection *types.Connection))
}

// SuggestCredentials answers, for each slot of the connection that nothing is bound to and something fits, up to four ways
// to fill it, with why each is suggested, and how many more there are. It has none for a connection or a plugin that the
// host does not know, for a connection whose bindings cannot be read, and while the credential store cannot be used. It
// changes nothing and tells no one.
func (s *CredentialService) SuggestCredentials(ctx context.Context, pluginID, connectionID string) ([]CredentialSlotSuggestions, error) {
	suggestions, err := s.suggestions(keycustody.WithoutPrompts(ctx), pluginID, connectionID)
	if err != nil {
		return nil, s.failure(err)
	}
	return suggestions, nil
}

func (s *CredentialService) suggestions(ctx context.Context, pluginID, connectionID string) ([]CredentialSlotSuggestions, error) {
	none := []CredentialSlotSuggestions{}
	stored, issued := s.manager.StoredCredentials(), s.manager.IssuedCredentials()
	if stored == nil || issued == nil {
		return none, nil
	}
	switch status, _, read := stored.records.status(ctx); {
	case !read:
		return nil, ctx.Err()
	case !status.Usable:
		return none, nil
	}
	slots, err := s.unboundSlots(ctx, pluginID, connectionID)
	if err != nil || len(slots) == 0 {
		return none, err
	}
	evidence := evidenceOf(s.manager, pluginID, connectionID)
	if len(evidence.origins) == 0 && len(evidence.signIns) == 0 {
		return none, nil
	}
	recipes, err := issued.List(ctx)
	if err != nil {
		return nil, err
	}
	issuers, unanswered := issued.issuersThatFit(ctx, slots, evidence.signIns, holdingPlugins(s.manager, pluginID, evidence.signIns))
	found := newSuggestionSources(pluginID, evidence, recipes, issuers, holdersAmong(s.manager, pluginID, evidence.signIns, issuers), issued)

	suggestions := none
	for _, slot := range slots {
		ways, leftOut := s.waysFor(ctx, slot, found)
		silent := slices.ContainsFunc(unanswered, func(produces string) bool { return slices.Contains(slot.Accepts, produces) })
		if len(ways) != 0 || silent {
			suggestions = append(suggestions, CredentialSlotSuggestions{Slot: slot.Name, Ways: ways, LeftOut: leftOut, Unanswered: silent})
		}
	}
	// A recipe or a binding that could not be checked because the caller gave up is not a slot with nothing to suggest.
	return suggestions, ctx.Err()
}

// unboundSlots are the slots that the plugin declares and the connection has nothing bound to, and none when a record of
// its bindings cannot be read: what a person chose is then not known.
func (s *CredentialService) unboundSlots(ctx context.Context, pluginID, connectionID string) ([]CredentialSlotDeclaration, error) {
	slots := s.manager.CredentialDeclarations(pluginID).Slots
	if len(slots) == 0 || connectionID == "" {
		return nil, nil
	}
	bindings, err := s.manager.CredentialBindings(ctx, pluginID, connectionID)
	if err != nil || slices.ContainsFunc(bindings, func(binding CredentialBinding) bool { return binding.Damaged }) {
		return nil, err
	}
	return slices.DeleteFunc(slices.Clone(slots), func(slot CredentialSlotDeclaration) bool {
		return slices.ContainsFunc(bindings, func(binding CredentialBinding) bool { return binding.Slot == slot.Name })
	}), nil
}

// connectionEvidence is what the configuration of one connection says that a suggestion can rest on: the origins of the
// servers that it reaches, and the ways it signs in, each once.
type connectionEvidence struct {
	origins bindingPin
	signIns []signInEvidence
}

// signInEvidence is one way the connection signs in: the value, and the settings that go with it. There are at most
// link.MaxSignIns of them, so a set of them is the bits of a signInSet.
type signInEvidence struct {
	value      link.ConnectionKey
	parameters map[string]string
}

// signInSet is a set of the sign-ins of a connection, by their index.
type signInSet uint8

func (set signInSet) has(i int) bool { return set&(1<<i) != 0 }

// heldValue is the value of the key in the form of its core kind, and false for a key that the core table refuses.
func heldValue(kind, value string) (link.ConnectionKey, bool) {
	core, known := link.Core().Lookup(kind)
	if !known {
		return link.ConnectionKey{Kind: "", Value: ""}, false
	}
	normal, accepted := core.Normalize(value)
	return link.ConnectionKey{Kind: core.Name, Value: normal}, accepted
}

// evidenceOf reads what the connection says, from what the plugins list now.
func evidenceOf(lists connectionLists, pluginID, connectionID string) connectionEvidence {
	evidence := connectionEvidence{origins: nil, signIns: nil}
	lists.VisitConnections(func(plugin string, connection *types.Connection) {
		if plugin != pluginID || connection.ID != connectionID {
			return
		}
		evidence.origins = originsOf(connection)
		for _, signIn := range connection.SignIn[:min(len(connection.SignIn), link.MaxSignIns)] {
			value, ok := heldValue(signIn.Kind, signIn.Value)
			same := func(held signInEvidence) bool {
				return held.value == value && maps.Equal(held.parameters, signIn.Parameters)
			}
			if ok && !slices.ContainsFunc(evidence.signIns, same) {
				evidence.signIns = append(evidence.signIns, signInEvidence{value: value, parameters: maps.Clone(signIn.Parameters)})
			}
		}
	})
	return evidence
}

// originsOf are the origins of the servers that the configuration of the connection says it reaches.
func originsOf(connection *types.Connection) bindingPin {
	var origins bindingPin
	for _, key := range connection.Keys {
		if held, ok := heldValue(key.Kind, key.Value); ok && held.Kind == link.KindHTTPOrigin {
			origins = append(origins, held.Value)
		}
	}
	return origins
}

// heldBy are the sign-ins whose value the connection holds as a configured key.
func heldBy(connection *types.Connection, signIns []signInEvidence) signInSet {
	var held signInSet
	for _, key := range connection.Keys {
		value, ok := heldValue(key.Kind, key.Value)
		for i := range signIns {
			if ok && value == signIns[i].value {
				held |= 1 << i
			}
		}
	}
	return held
}

// holdingPlugins are the plugins, other than the asking one, of which some connection holds the value of a sign-in, each
// with the sign-ins whose value it holds.
func holdingPlugins(lists connectionLists, asking string, signIns []signInEvidence) map[string]signInSet {
	holding := map[string]signInSet{}
	if len(signIns) == 0 {
		return holding
	}
	lists.VisitConnections(func(plugin string, connection *types.Connection) {
		if plugin == asking {
			return
		}
		if held := heldBy(connection, signIns); held != 0 {
			holding[plugin] |= held
		}
	})
	return holding
}

// fittingIssuer is an issuer that can sign in as some of the sign-ins say, and the connections that it says it offers.
type fittingIssuer struct {
	plugin, issuer, produces string
	// fits are the sign-ins whose value the plugin holds and whose settings the issuer takes.
	fits    signInSet
	offered map[string]bool
}

// issuersThatFit are the issuers of the holding plugins that the host serves, that read no credential, make a type that a
// slot takes and take the settings of a sign-in, in the order of their plugin and declaration. Each is asked once what it
// offers, all at once, under the host's deadline of an ask. One that fails or does not answer is left out, and the type
// that it makes is among the second answer.
func (s *IssuedCredentials) issuersThatFit(
	ctx context.Context, slots []CredentialSlotDeclaration, signIns []signInEvidence, holding map[string]signInSet,
) ([]fittingIssuer, []string) {
	var (
		fitting  []fittingIssuer
		asked    []credentialProcess
		silent   []string
		answered sync.WaitGroup
	)
	for _, plugin := range slices.Sorted(maps.Keys(holding)) {
		process, bound := s.processOf(plugin)
		if !bound || process.issuer == nil {
			continue
		}
		for _, declared := range process.declarations.Issuers {
			taken := slices.ContainsFunc(slots, func(slot CredentialSlotDeclaration) bool { return slices.Contains(slot.Accepts, declared.Produces) })
			if !taken || len(declared.Requires) != 0 || !issuerServes(process, declared, declared.Produces) {
				continue
			}
			if fits := settingsTaken(declared, signIns, holding[plugin]); fits != 0 {
				fitting = append(fitting, fittingIssuer{plugin: plugin, issuer: declared.ID, produces: declared.Produces, fits: fits, offered: nil})
				asked = append(asked, process)
			}
		}
	}
	for i := range fitting {
		answered.Go(func() { fitting[i].offered = s.offeredBy(ctx, asked[i], fitting[i]) })
	}
	answered.Wait()
	for _, issuer := range fitting {
		if issuer.offered == nil {
			silent = append(silent, issuer.produces)
		}
	}
	return slices.DeleteFunc(fitting, func(issuer fittingIssuer) bool { return len(issuer.offered) == 0 }), silent
}

// settingsTaken are the sign-ins, of those in held, whose settings the issuer takes: every one that is stated, and it
// requires no other.
func settingsTaken(declared credential.IssuerDeclaration, signIns []signInEvidence, held signInSet) signInSet {
	var taken signInSet
	for i, signIn := range signIns {
		if held.has(i) && checkedParameters(declared.Parameters, signIn.parameters) == nil {
			taken |= 1 << i
		}
	}
	return taken
}

// offeredBy are the connections that the issuer says it offers to make its type of, and none when it does not say.
func (s *IssuedCredentials) offeredBy(ctx context.Context, process credentialProcess, issuer fittingIssuer) map[string]bool {
	ctx, cancel := s.bound(ctx)
	defer cancel()
	candidates, err := s.discover(ctx, issuer.plugin, process, issuer.issuer)
	if err != nil {
		return nil
	}
	offered := make(map[string]bool, len(candidates))
	for _, candidate := range candidates {
		if candidate.Metadata.Type == issuer.produces && validIssuedText(candidate.Key) {
			offered[candidate.Key] = true
		}
	}
	return offered
}

// holdersAmong are the connections that hold the value of a sign-in and that an issuer of their plugin offers, each with
// the sign-ins whose value it holds. There are no more of them than the issuers offer, however many a plugin lists.
func holdersAmong(lists connectionLists, asking string, signIns []signInEvidence, issuers []fittingIssuer) map[signInKey]signInSet {
	holders := map[signInKey]signInSet{}
	if len(issuers) == 0 {
		return holders
	}
	lists.VisitConnections(func(plugin string, connection *types.Connection) {
		offers := func(issuer fittingIssuer) bool { return issuer.plugin == plugin && issuer.offered[connection.ID] }
		if plugin == asking || !slices.ContainsFunc(issuers, offers) {
			return
		}
		if held := heldBy(connection, signIns); held != 0 {
			holders[signInKey{plugin: plugin, connection: connection.ID}] |= held
		}
	})
	return holders
}

// attestedFor says whether the lease of the recipe that the host serves the plugin now was attested by its issuer for
// every one of the origins. It asks no one and starts nothing.
func (s *IssuedCredentials) attestedFor(pluginID string, id credentialhost.CredentialID, origins bindingPin) bool {
	audience, known := s.cache.AudienceOf(pluginID, id, 0)
	return known && withinAudience(origins, audience)
}

// recipeOf names what a recipe is made of, its settings aside.
type recipeOf struct{ plugin, issuer, candidate string }

// suggestionSources is what the ways to fill the slots of one connection are taken from.
type suggestionSources struct {
	// plugin is the plugin of the connection that the ways are for.
	plugin  string
	signIns []signInEvidence
	issuers []fittingIssuer
	holders map[signInKey]signInSet
	// order are the holders in the order of their plugin and connection.
	order []signInKey
	// attested are the recipes whose audience holds the server of the connection, in the order the host lists them.
	attested []IssuedCredentialInfo
	// made are the recipes of each issuer and candidate.
	made map[recipeOf][]IssuedCredentialInfo
}

func newSuggestionSources(
	pluginID string, evidence connectionEvidence, recipes []IssuedCredentialInfo, issuers []fittingIssuer,
	holders map[signInKey]signInSet, issued *IssuedCredentials,
) suggestionSources {
	from := suggestionSources{
		plugin: pluginID, signIns: evidence.signIns, issuers: issuers, holders: holders, attested: nil, made: map[recipeOf][]IssuedCredentialInfo{},
		order: slices.SortedFunc(maps.Keys(holders), func(a, b signInKey) int {
			return cmp.Or(strings.Compare(a.plugin, b.plugin), strings.Compare(a.connection, b.connection))
		}),
	}
	for _, recipe := range recipes {
		if issued.attestedFor(pluginID, recipe.ID, evidence.origins) {
			from.attested = append(from.attested, recipe)
		}
		of := recipeOf{plugin: recipe.IssuerPlugin, issuer: recipe.Issuer, candidate: recipe.Candidate}
		from.made[of] = append(from.made[of], recipe)
	}
	return from
}

// waysFor are the ways to fill the slot that it is given, and how many more fit it.
func (s *CredentialService) waysFor(ctx context.Context, slot CredentialSlotDeclaration, from suggestionSources) ([]CredentialSuggestion, int) {
	ways := slotWays{
		plugins: nil, of: map[string][]CredentialSuggestion{}, total: 0,
		admits: func(id credentialhost.CredentialID) bool {
			return s.manager.CheckCredentialBinding(ctx, from.plugin, slot.Name, id) == nil
		},
	}
	// The sign-ins come first, and say which recipes they suggested: an audience does not suggest one again.
	suggested := map[credentialhost.CredentialID]bool{}
	for _, holder := range from.order {
		for _, issuer := range from.issuers {
			if issuer.plugin != holder.plugin || !issuer.offered[holder.connection] || !slices.Contains(slot.Accepts, issuer.produces) {
				continue
			}
			ways.signIn(issuer, holder.connection, from.settingsOf(holder, issuer), from.made, suggested)
		}
	}
	for _, recipe := range from.attested {
		if slices.Contains(slot.Accepts, recipe.Type) && !suggested[recipe.ID] {
			ways.bind(recipe, CredentialSuggestionAudience, "", "")
		}
	}
	return ways.pick()
}

// settingsOf are the settings, each once, of the sign-ins that the holder holds the value of and the issuer takes.
func (from suggestionSources) settingsOf(holder signInKey, issuer fittingIssuer) []map[string]string {
	var settings []map[string]string
	for i, signIn := range from.signIns {
		same := func(held map[string]string) bool { return maps.Equal(held, signIn.parameters) }
		if from.holders[holder].has(i) && issuer.fits.has(i) && !slices.ContainsFunc(settings, same) {
			settings = append(settings, signIn.parameters)
		}
	}
	return settings
}

// slotWays collects the ways to fill one slot: it counts them all and keeps, of each issuing plugin, no more than a slot
// is given.
type slotWays struct {
	// plugins are the issuing plugins in the order their first way came, and of the ways kept of each.
	plugins []string
	of      map[string][]CredentialSuggestion
	total   int
	// admits says whether the host would take the credential in the slot.
	admits func(credentialhost.CredentialID) bool
}

// add counts the way and keeps it while its plugin has a place for it.
func (w *slotWays) add(way CredentialSuggestion) {
	w.total++
	kept, known := w.of[way.IssuerPlugin]
	if !known {
		w.plugins = append(w.plugins, way.IssuerPlugin)
	}
	if len(kept) == maxSuggestionsPerSlot {
		return
	}
	way.Parameters = maps.Clone(way.Parameters)
	if way.Parameters == nil {
		way.Parameters = map[string]string{}
	}
	w.of[way.IssuerPlugin] = append(kept, way)
}

// bind adds the way that binds the recipe, when the host would take it in the slot.
func (w *slotWays) bind(recipe IssuedCredentialInfo, reason CredentialSuggestionReason, holderPlugin, holderConnection string) {
	if !w.admits(recipe.ID) {
		return
	}
	w.add(CredentialSuggestion{
		Action: CredentialSuggestionBind, Reason: reason, Credential: recipe.ID, IssuerPlugin: recipe.IssuerPlugin,
		Issuer: recipe.Issuer, Candidate: recipe.Candidate, Parameters: recipe.Parameters, HolderPlugin: holderPlugin,
		HolderConnection: holderConnection,
	})
}

// signIn adds, for each of the settings, the recipes that the host holds of the issuer's connection with them, to be
// bound, and when it holds none, the way that makes one. suggested is told each recipe that fits.
func (w *slotWays) signIn(
	issuer fittingIssuer, connection string, settings []map[string]string, made map[recipeOf][]IssuedCredentialInfo,
	suggested map[credentialhost.CredentialID]bool,
) {
	for _, parameters := range settings {
		held := false
		for _, recipe := range made[recipeOf{plugin: issuer.plugin, issuer: issuer.issuer, candidate: connection}] {
			if recipe.Type != issuer.produces || !maps.Equal(recipe.Parameters, parameters) {
				continue
			}
			held, suggested[recipe.ID] = true, true
			w.bind(recipe, CredentialSuggestionSignIn, issuer.plugin, connection)
		}
		if !held {
			w.add(CredentialSuggestion{
				Action: CredentialSuggestionCreate, Reason: CredentialSuggestionSignIn, Credential: "",
				IssuerPlugin: issuer.plugin, Issuer: issuer.issuer, Candidate: connection, Parameters: parameters,
				HolderPlugin: issuer.plugin, HolderConnection: connection,
			})
		}
	}
}

// pick gives each plugin one place before any gets a second, and says how many ways are left out.
func (w *slotWays) pick() ([]CredentialSuggestion, int) {
	var picked []CredentialSuggestion
	for round := range maxSuggestionsPerSlot {
		for _, plugin := range w.plugins {
			if round < len(w.of[plugin]) && len(picked) < maxSuggestionsPerSlot {
				picked = append(picked, w.of[plugin][round])
			}
		}
	}
	return picked, w.total - len(picked)
}
