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

// publishedRecipes are the descriptors of a catalog whose recipes another source may evaluate, one for each signal and
// evaluator: a second is dropped, alone.
func publishedRecipes(descriptors []signals.Descriptor) []*signals.Descriptor {
	var out []*signals.Descriptor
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
			seen = make(map[[2]string]bool)
		}
		seen[key], out = true, append(out, desc)
	}
	return out
}

// recipeDigest says which recipes points were read with, so that a changed one never reads old points.
func recipeDigest(published []*signals.Descriptor) [sha256.Size]byte {
	var out [sha256.Size]byte
	if len(published) == 0 {
		return out
	}
	hash := sha256.New()
	var length [binary.MaxVarintLen64]byte
	text := func(value string) {
		// A hash takes every byte.
		_, _ = hash.Write(length[:binary.PutUvarint(length[:], uint64(len(value)))])
		_, _ = io.WriteString(hash, value)
	}
	for _, desc := range published {
		recipe := desc.Recipe
		text(recipe.ID)
		text(recipe.Evaluator)
		text(recipe.Expression)
		text(string(recipe.Unit))
		_, _ = hash.Write(length[:binary.PutUvarint(length[:], uint64(len(recipe.Params)))])
		for _, param := range recipe.Params {
			text(param.Name)
			text(param.Value)
		}
	}
	hash.Sum(out[:0])
	return out
}

// recipeClaims are the claims, by signal, that the recipes of the owner's catalog make of the providers of its route. They
// are the one rule of who may be asked for a recipe: only a provider that the read reached, on its own connection, for
// recipes of a name that its own catalog says it evaluates. They are kept for one read.
func (r *reader) recipeClaims(owner access.Key) map[string][]candidate {
	route := r.routes[owner]
	own := r.catalogs[owner]
	if route.derived != nil || own == nil || len(own.recipes) == 0 {
		return route.derived
	}
	route.derived = make(map[string][]candidate, len(own.recipes))
	for _, desc := range own.recipes {
		for _, key := range route.sources {
			d := r.catalogs[key]
			for i := range d.catalog.Evaluators {
				evaluator := &d.catalog.Evaluators[i]
				if evaluator.Name != desc.Recipe.Evaluator {
					continue
				}
				derived := new(*desc)
				derived.Source = evaluator.Source
				derived.RangeReuse = desc.RangeReuse && evaluator.RangeReuse
				derived.RangeToCurrent = desc.RangeToCurrent && evaluator.RangeToCurrent
				route.derived[desc.ID] = append(route.derived[desc.ID], candidate{d, derived, cmp.Or(own.failure, d.failure)})
			}
		}
	}
	r.routes[owner] = route
	return route.derived
}

// needsSource says whether the signal is one that the subject's plugin only defines.
func (r *reader) needsSource(owner access.Key, subject signals.QuerySubject, signal string) bool {
	own := r.catalogs[owner]
	return own != nil && slices.ContainsFunc(own.recipes, func(desc *signals.Descriptor) bool {
		return desc.ID == signal && desc.Applies.Covers(subject.Subject)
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
