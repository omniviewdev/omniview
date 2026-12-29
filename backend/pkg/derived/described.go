package derived

import (
	"encoding/json"
	"slices"
	"strings"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A window shows things that are no resource of any session yet: a chart that nobody installed. It asks for the visual of
// one by what it would be, `like:<provider>/<type>?<facts>`, where the facts are a JSON object of texts and lists of
// texts. The thing is held as an entity of its type while a window watches the key, so the person's rules, the packs and
// the artwork apply to it as they do to a real one, and follow their changes. It has no name, no labels and no lineage.
//
// With no facts (`?{}`) the key means some object of the type, and is answered with the type's default. With facts it is
// one particular thing, which only a rule, its logo or an owner styles: the page draws its own fallback for the rest.
//
// The facts are a page's words. They can name an artwork address, so that address passes every check that one of a
// resource passes (visualassets), it is asked for only behind the same switch, and only for a provider that a plugin of
// this host brought.

// DescribedKeyPrefix starts the key of a described thing.
const DescribedKeyPrefix = "like:"

const (
	maxDescribedFacts = 8
	maxDescribedItems = 16
	maxDescribedName  = 64
	// maxDescribedKeys bounds how many of them one window watches at once.
	maxDescribedKeys = 1024
)

// parseDescribed reads the key of a described thing.
func parseDescribed(key string) (string, string, *FactSet, bool) {
	rest, ok := cutPrefix(key, DescribedKeyPrefix)
	if !ok {
		return "", "", nil, false
	}
	target, encoded, hasFacts := strings.Cut(rest, "?")
	provider, typ, hasType := strings.Cut(target, "/")
	if !hasFacts || !hasType || provider == "" || typ == "" {
		return "", "", nil, false
	}
	var given map[string]json.RawMessage
	if json.Unmarshal([]byte(encoded), &given) != nil || given == nil || len(given) > maxDescribedFacts {
		return "", "", nil, false
	}
	said := make(map[string]resourcev2.FactValue, len(given))
	for name, raw := range given {
		value, valid := describedFact(raw)
		if !valid || name == "" || len(name) > maxDescribedName {
			return "", "", nil, false
		}
		said[name] = value
	}
	return provider, typ, retainFactsAndParts(&resourcev2.DerivedFacts{Facts: said, Parts: nil, Links: nil}), true
}

func describedFact(raw json.RawMessage) (resourcev2.FactValue, bool) {
	fits := func(text string) bool { return len(text) <= resourcev2.MaxFactTextBytes }
	var text string
	if json.Unmarshal(raw, &text) == nil && raw[0] == '"' {
		return resourcev2.StringFact(text), fits(text)
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil && len(list) != 0 && len(list) <= maxDescribedItems {
		return resourcev2.StringsFact(list), !slices.ContainsFunc(list, func(item string) bool { return !fits(item) })
	}
	var none resourcev2.FactValue
	return none, false
}

// describe holds the thing of a key that a window began to watch. The answer of the watch tells its style, so no change is
// sent for it.
func (e *Engine) describe(key string) {
	provider, typ, facts, ok := parseDescribed(key)
	if !ok || e.entities[key] != nil {
		return
	}
	n := new(entity)
	n.key, n.visualKey, n.provider, n.typ, n.facts, n.described = key, key, provider, typ, facts, true
	e.entities[key] = n
	of := n.typeOf()
	if e.byType[of] == nil {
		e.byType[of] = map[*entity]struct{}{}
	}
	e.byType[of][n] = struct{}{}
	e.followLogo(n)
	if url, named := text(n, chartIconFact); named {
		e.borrowed[url]++
	}
	n.flags = flagUser | flagPack
	sink := e.sink
	e.sink = nil
	e.settle(n)
	e.sink = sink
}

// followLogo keeps the index of the entities whose facts name a logo of their own.
func (e *Engine) followLogo(n *entity) {
	if _, named := text(n, chartIconFact); named {
		e.logos[n] = struct{}{}
	} else {
		delete(e.logos, n)
	}
}

// logoOf is the address of the logo that n's own chart brings, when it is what n shows: neither a rule of the person nor one of a pack
// gives n its icon, but for a pack's rule that goes by nothing but the name of the chart. Anybody can give a chart any
// name, so what the chart itself brings says more. Nothing is asked for while something else is shown.
func (e *Engine) logoOf(n *entity, user, pack *classified, parent *inherited) string {
	url, named := text(n, chartIconFact)
	if !named || (n.described && !e.brought(n.provider)) {
		return ""
	}
	if icon := iconOf(user, pack, parent); icon.set() && !icon.rule.byChartName {
		return ""
	}
	return url
}

// giveBack tells the artwork when the last described thing with a logo is gone.
func (e *Engine) giveBack(n *entity) {
	url, named := text(n, chartIconFact)
	if !named {
		return
	}
	if e.borrowed[url]--; e.borrowed[url] > 0 {
		return
	}
	delete(e.borrowed, url)
	if e.opts.Artwork != nil {
		e.opts.Artwork.Return(url)
	}
}

// brought reports whether a plugin of this host brought the provider: a catalog or a visual pack of one names it.
func (e *Engine) brought(provider string) bool {
	_, known := e.providers[provider]
	return known
}

// bring notes a provider, and lets the things described before it was known show their logos.
func (e *Engine) bring(provider string) {
	if e.brought(provider) {
		return
	}
	e.providers[provider] = struct{}{}
	for n := range e.logos {
		if n.described && n.provider == provider {
			e.enqueue(n, flagDirty)
		}
	}
}
