package signals

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"io"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// A recipe is a signal that the plugin of the subjects defines in terms of another source. That plugin is never asked for
// it. A provider of the connection that evaluates recipes of its name, the plugin's own or a bound one, serves it: the
// claim is the owner's descriptor with the evaluator's source, and the query carries the recipe. The hub reads nothing of
// an expression. The claims are derived for each read from the catalogs that the read joined, so that a binding, a catalog
// or an evaluator that is gone makes none from then on.

// sentenceNeedsSource is the host's words for a signal with a recipe that nothing of the connection evaluates.
const sentenceNeedsSource = "this signal needs a source that can evaluate it"

// publishedRecipes are the descriptors of a catalog whose recipes another source may evaluate, by signal, one for each
// signal and evaluator: a second is dropped, alone.
func publishedRecipes(descriptors []signals.Descriptor) map[string][]*signals.Descriptor {
	var out map[string][]*signals.Descriptor
	var seen map[[2]string]bool
	for i := range descriptors {
		desc := &descriptors[i]
		if desc.RecipeDropped || !desc.RecipeUsable() {
			continue
		}
		key := [2]string{desc.ID, desc.Recipe.Evaluator}
		if seen[key] {
			continue
		}
		if seen == nil {
			seen, out = make(map[[2]string]bool), make(map[string][]*signals.Descriptor)
		}
		seen[key], out[desc.ID] = true, append(out[desc.ID], desc)
	}
	return out
}

// recipeDigest says which recipe a claim is read with. It is part of what identifies a read of a pair, so that no read
// shares a batch's place, a read under way or a point with one of another recipe.
func recipeDigest(recipe *signals.Recipe) [sha256.Size]byte {
	var out [sha256.Size]byte
	hash := sha256.New()
	var length [binary.MaxVarintLen64]byte
	text := func(value string) {
		// A hash takes every byte.
		_, _ = hash.Write(length[:binary.PutUvarint(length[:], uint64(len(value)))])
		_, _ = io.WriteString(hash, value)
	}
	text(recipe.ID)
	text(recipe.Evaluator)
	text(recipe.Expression)
	text(string(recipe.Unit))
	for _, param := range recipe.Params {
		text(param.Name)
		text(param.Value)
	}
	hash.Sum(out[:0])
	return out
}

// derivation names what claims were derived for: a signal, and what of a subject decides which recipes apply to it.
type derivation struct {
	signal, provider, kind string
	connection             bool
}

// evaluation is a recipe and one evaluator that could compute it.
type evaluation struct {
	key       access.Key
	provider  *description
	desc      *signals.Descriptor
	evaluator *signals.Evaluator
}

// evaluations are the recipes that apply to the subject, each with an evaluator of the route that could compute it, in the
// order of the claims that are made of them: one for each datasource of each provider, and [MaxRecipeClaims] at most.
func (r *reader) evaluations(route routes, published []*signals.Descriptor, subject signals.QuerySubject) []evaluation {
	var possible []evaluation
	for _, desc := range published {
		if !desc.Applies.Covers(subject.Subject) {
			continue
		}
		for _, key := range route.sources {
			d := r.catalogs[key]
			for i := range d.catalog.Evaluators {
				if evaluator := &d.catalog.Evaluators[i]; evaluator.Name == desc.Recipe.Evaluator {
					possible = append(possible, evaluation{key, d, desc, evaluator})
				}
			}
		}
	}
	// The names of one datasource's evaluators differ, and so do the recipes of one signal, so that the order is whole.
	slices.SortFunc(possible, func(a, b evaluation) int {
		return cmp.Or(
			cmp.Compare(a.key.Plugin, b.key.Plugin), cmp.Compare(a.key.Connection, b.key.Connection),
			cmp.Compare(a.evaluator.Source.DatasourceUID, b.evaluator.Source.DatasourceUID),
			cmp.Compare(a.evaluator.Name, b.evaluator.Name),
		)
	})
	possible = slices.CompactFunc(possible, func(a, b evaluation) bool {
		return a.key == b.key && a.evaluator.Source.DatasourceUID == b.evaluator.Source.DatasourceUID
	})
	return possible[:min(len(possible), MaxRecipeClaims)]
}

// recipeClaims are the claims that the recipes of the owner's catalog make of the providers of its route for a signal of a
// subject. They are the one rule of who may be asked for a recipe: only a provider that the read reached, on its own
// connection, for recipes of a name that its own catalog says it evaluates. One datasource of a provider makes one claim:
// competing recipes are taken in the order of their evaluators' names, whatever order the catalogs list them in. No more
// than [MaxRecipeClaims] are made. Only what a read asks about is derived, and it is kept while the read reads.
func (r *reader) recipeClaims(owner access.Key, subject signals.QuerySubject, signal string) []candidate {
	own := r.catalogs[owner]
	if own == nil || len(own.recipes[signal]) == 0 {
		return nil
	}
	asked := derivation{signal: signal, provider: "", kind: "", connection: subject.Subject.Reference == nil}
	if ref := subject.Subject.Reference; ref != nil {
		asked.provider, asked.kind = ref.Address.Provider, ref.Address.Type
	}
	route := r.routes[owner]
	if claims, derived := route.derived[asked]; derived {
		return claims
	}
	possible := r.evaluations(route, own.recipes[signal], subject)
	claims := make([]candidate, len(possible))
	for i, e := range possible {
		derived := new(*e.desc)
		derived.Source = e.evaluator.Source
		derived.RangeReuse = e.desc.RangeReuse && e.evaluator.RangeReuse
		derived.RangeToCurrent = e.desc.RangeToCurrent && e.evaluator.RangeToCurrent
		claims[i] = candidate{
			provider: e.provider, desc: derived, failed: cmp.Or(own.failure, e.provider.failure), foreign: e.key.Plugin != owner.Plugin,
		}
	}
	if route.derived == nil {
		route.derived = make(map[derivation][]candidate)
		r.routes[owner] = route
	}
	route.derived[asked] = claims
	return claims
}

// needsSource says whether the signal is one that the subject's plugin only defines.
func (r *reader) needsSource(owner access.Key, subject signals.QuerySubject, signal string) bool {
	own := r.catalogs[owner]
	return own != nil && slices.ContainsFunc(own.recipes[signal], func(desc *signals.Descriptor) bool {
		return desc.Applies.Covers(subject.Subject)
	})
}

// inputsOf are the names of the values that a person supplies for a recipe: those of its params with no value.
func inputsOf(recipe *signals.Recipe) []string {
	if recipe == nil {
		return nil
	}
	var out []string
	for _, param := range recipe.Params {
		if param.Value == "" {
			out = append(out, param.Name)
		}
	}
	return out
}
