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
//  1. The audience. A credential that a plugin issues, whose lease that is served to this plugin names the server that
//     the connection reaches (its configured http.origin). Only this plugin's own leases are read.
//  2. The sign-in. The configuration of the connection says what it signs in with (types.Connection.SignIn), a connection
//     of another plugin holds that value as a configured key, and that plugin has an issuer that the host serves, that
//     reads no credential, makes a type that the slot takes, takes every setting that the sign-in states and needs none
//     that it does not, and offers that connection as a candidate. A recipe that the host already holds of exactly that is
//     offered to be bound, and no other is made.
//
// Every way that fits is listed, up to maxSuggestionsPerSlot, in the order of the reason, the sign-in of the connection,
// and the holding plugin, connection and issuer: none is picked over another.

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

// CredentialSuggestion is one way to fill a slot that nothing is bound to. It holds ids and settings, and no material.
type CredentialSuggestion struct {
	Slot   string                     `json:"slot"`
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

// SuggestCredentials answers, for each slot of the connection that nothing is bound to, up to four ways to fill it, with
// why each is suggested. It has none for a connection or a plugin that the host does not know, for a connection whose
// bindings cannot be read, and while the credential store cannot be used. It changes nothing and tells no one.
func (s *CredentialService) SuggestCredentials(ctx context.Context, pluginID, connectionID string) ([]CredentialSuggestion, error) {
	suggestions, err := s.suggestions(keycustody.WithoutPrompts(ctx), pluginID, connectionID)
	if err != nil {
		return nil, s.failure(err)
	}
	return suggestions, nil
}

func (s *CredentialService) suggestions(ctx context.Context, pluginID, connectionID string) ([]CredentialSuggestion, error) {
	none := []CredentialSuggestion{}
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
	offers := issued.signInOffers(ctx, slots, evidence.signIns)

	found := suggestionSources{plugin: pluginID, origins: evidence.origins, recipes: recipes, offers: offers, issued: issued}
	suggestions := none
	for _, slot := range slots {
		suggestions = append(suggestions, s.waysFor(ctx, slot, found)...)
	}
	// A recipe or a binding that could not be checked because the caller gave up is not a slot with nothing to suggest.
	return suggestions, ctx.Err()
}

// suggestionSources is what the ways to fill the slots of one connection of the plugin are taken from.
type suggestionSources struct {
	plugin  string
	origins bindingPin
	recipes []IssuedCredentialInfo
	offers  []signInOffer
	issued  *IssuedCredentials
}

// waysFor are the ways to fill the slot, the audiences first and then the sign-ins.
func (s *CredentialService) waysFor(ctx context.Context, slot CredentialSlotDeclaration, from suggestionSources) []CredentialSuggestion {
	ways := slotWays{
		slot: slot.Name, list: nil,
		admits: func(id credentialhost.CredentialID) bool {
			return s.manager.CheckCredentialBinding(ctx, from.plugin, slot.Name, id) == nil
		},
	}
	for _, recipe := range from.recipes {
		if slices.Contains(slot.Accepts, recipe.Type) && from.issued.attestedFor(from.plugin, recipe.ID, from.origins) {
			ways.add(bindOf(recipe, CredentialSuggestionAudience, "", ""))
		}
	}
	for _, offer := range from.offers {
		if slices.Contains(slot.Accepts, offer.produces) {
			ways.offer(offer, from.recipes)
		}
	}
	return ways.list
}

// slotWays collects the ways to fill one slot.
type slotWays struct {
	slot string
	list []CredentialSuggestion
	// admits says whether the host would take the credential in the slot.
	admits func(credentialhost.CredentialID) bool
}

// add keeps the way unless the slot is full, holds it already, or the host would not take its credential.
func (w *slotWays) add(way CredentialSuggestion) {
	same := func(held CredentialSuggestion) bool {
		return held.Credential == way.Credential && held.IssuerPlugin == way.IssuerPlugin && held.Issuer == way.Issuer &&
			held.Candidate == way.Candidate && maps.Equal(held.Parameters, way.Parameters)
	}
	if len(w.list) == maxSuggestionsPerSlot || slices.ContainsFunc(w.list, same) || way.Credential != "" && !w.admits(way.Credential) {
		return
	}
	way.Slot, way.Parameters = w.slot, maps.Clone(way.Parameters)
	if way.Parameters == nil {
		way.Parameters = map[string]string{}
	}
	w.list = append(w.list, way)
}

// offer adds the recipes that the host holds of the offer, to be bound, and when it holds none, the offer to make one.
func (w *slotWays) offer(offer signInOffer, recipes []IssuedCredentialInfo) {
	made := false
	for _, recipe := range recipes {
		if offer.madeAs(recipe) {
			made = true
			w.add(bindOf(recipe, CredentialSuggestionSignIn, offer.plugin, offer.connection))
		}
	}
	if !made {
		w.add(CredentialSuggestion{
			Slot: "", Action: CredentialSuggestionCreate, Reason: CredentialSuggestionSignIn, Credential: "",
			IssuerPlugin: offer.plugin, Issuer: offer.issuer, Candidate: offer.connection, Parameters: offer.parameters,
			HolderPlugin: offer.plugin, HolderConnection: offer.connection,
		})
	}
}

func bindOf(recipe IssuedCredentialInfo, reason CredentialSuggestionReason, holderPlugin, holderConnection string) CredentialSuggestion {
	return CredentialSuggestion{
		Slot: "", Action: CredentialSuggestionBind, Reason: reason, Credential: recipe.ID, IssuerPlugin: recipe.IssuerPlugin,
		Issuer: recipe.Issuer, Candidate: recipe.Candidate, Parameters: recipe.Parameters, HolderPlugin: holderPlugin,
		HolderConnection: holderConnection,
	}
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
// servers that it reaches, and each way it signs in with the connections of other plugins that hold its value.
type connectionEvidence struct {
	origins bindingPin
	signIns []signInEvidence
}

type signInEvidence struct {
	parameters map[string]string
	// holders are in the order of their plugin and connection.
	holders []signInKey
}

// heldValue is the value of the key in the form of its core kind, and false for a key that the core table refuses.
func heldValue(kind, value string) (link.ConnectionKey, bool) {
	core, known := link.Core().Lookup(kind)
	if !known {
		return link.ConnectionKey{Kind: "", Value: ""}, false
	}
	normal, accepted := core.Normalize(value)
	return link.ConnectionKey{Kind: core.Name, Value: normal}, accepted
}

// evidenceOf reads the connection and, for each way it signs in, who holds that, from what the plugins list now.
func evidenceOf(lists connectionLists, pluginID, connectionID string) connectionEvidence {
	evidence := connectionEvidence{origins: nil, signIns: nil}
	var wanted []link.ConnectionKey
	lists.VisitConnections(func(plugin string, connection *types.Connection) {
		if plugin != pluginID || connection.ID != connectionID {
			return
		}
		evidence.origins = originsOf(connection)
		for _, signIn := range connection.SignIn[:min(len(connection.SignIn), link.MaxSignIns)] {
			if value, ok := heldValue(signIn.Kind, signIn.Value); ok {
				wanted = append(wanted, value)
				evidence.signIns = append(evidence.signIns, signInEvidence{parameters: maps.Clone(signIn.Parameters), holders: nil})
			}
		}
	})
	if len(wanted) == 0 {
		return evidence
	}
	holdersOf(lists, pluginID, wanted, evidence.signIns)
	return evidence
}

// holdersOf gives each sign-in the connections of plugins other than the asking one that hold its value, in the order of
// their plugin and connection. wanted is the value of each sign-in, at its index.
func holdersOf(lists connectionLists, asking string, wanted []link.ConnectionKey, signIns []signInEvidence) {
	lists.VisitConnections(func(plugin string, connection *types.Connection) {
		if plugin == asking {
			return
		}
		for _, key := range connection.Keys {
			held, ok := heldValue(key.Kind, key.Value)
			for i := range wanted {
				if ok && held == wanted[i] {
					signIns[i].holders = append(signIns[i].holders, signInKey{plugin: plugin, connection: connection.ID})
				}
			}
		}
	})
	for i := range signIns {
		slices.SortFunc(signIns[i].holders, compareSignInKeys)
		signIns[i].holders = slices.Compact(signIns[i].holders)
	}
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

func compareSignInKeys(a, b signInKey) int {
	return cmp.Or(strings.Compare(a.plugin, b.plugin), strings.Compare(a.connection, b.connection))
}

// attestedFor says whether the lease of the recipe that the host serves the plugin now was attested by its issuer for
// every one of the origins. It asks no one and starts nothing.
func (s *IssuedCredentials) attestedFor(pluginID string, id credentialhost.CredentialID, origins bindingPin) bool {
	audience, known := s.cache.AudienceOf(pluginID, id, 0)
	return known && withinAudience(origins, audience)
}

// signInOffer is a credential that an issuer of a holding plugin can make of its connection for a sign-in.
type signInOffer struct {
	plugin, issuer, connection, produces string
	parameters                           map[string]string
}

func (o signInOffer) madeAs(recipe IssuedCredentialInfo) bool {
	return recipe.IssuerPlugin == o.plugin && recipe.Issuer == o.issuer && recipe.Candidate == o.connection &&
		recipe.Type == o.produces && maps.Equal(recipe.Parameters, o.parameters)
}

// signInOffers are the offers of the sign-ins for the slots, in their order: of every holder, the issuers that the host
// serves, that read no credential, make a type that a slot takes and take the settings of the sign-in, and that say that
// they offer the holder's connection. Each issuer is asked what it offers once, all at once, under the host's deadline of
// an ask, and one that fails or does not answer offers nothing.
func (s *IssuedCredentials) signInOffers(ctx context.Context, slots []CredentialSlotDeclaration, signIns []signInEvidence) []signInOffer {
	type issuerOf struct{ plugin, issuer string }
	var possible []signInOffer
	asks := map[issuerOf]credentialProcess{}
	for _, signIn := range signIns {
		for _, holder := range signIn.holders {
			process, bound := s.processOf(holder.plugin)
			if !bound || process.issuer == nil || !validIssuedText(holder.connection) {
				continue
			}
			for _, declared := range process.declarations.Issuers {
				taken := slices.ContainsFunc(slots, func(slot CredentialSlotDeclaration) bool { return slices.Contains(slot.Accepts, declared.Produces) })
				if !taken || len(declared.Requires) != 0 || !issuerServes(process, declared, declared.Produces) ||
					checkedParameters(declared.Parameters, signIn.parameters) != nil {
					continue
				}
				asks[issuerOf{plugin: holder.plugin, issuer: declared.ID}] = process
				possible = append(possible, signInOffer{
					plugin: holder.plugin, issuer: declared.ID, connection: holder.connection, produces: declared.Produces,
					parameters: signIn.parameters,
				})
			}
		}
	}

	var (
		answered sync.WaitGroup
		mu       sync.Mutex
	)
	offered := make(map[issuerOf][]credential.Candidate, len(asks))
	for ask, process := range asks {
		answered.Go(func() {
			askCtx, cancel := s.bound(ctx)
			defer cancel()
			candidates, err := s.discover(askCtx, ask.plugin, process, ask.issuer)
			if err != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			offered[ask] = candidates
		})
	}
	answered.Wait()

	return slices.DeleteFunc(possible, func(offer signInOffer) bool {
		return !slices.ContainsFunc(offered[issuerOf{plugin: offer.plugin, issuer: offer.issuer}], func(candidate credential.Candidate) bool {
			return candidate.Key == offer.connection && candidate.Metadata.Type == offer.produces
		})
	})
}
