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

// derivation names what a claim was chosen for: a signal, and what of a subject decides which recipes apply to it.
type derivation struct {
	signal, provider, kind string
	connection             bool
}

// selection is what a read chose for a signal of the subjects of one derivation.
type selection struct {
	chosen  candidate
	found   bool
	failure Class
}

func derivationOf(subject signals.QuerySubject, signal string) derivation {
	asked := derivation{signal: signal, provider: "", kind: "", connection: subject.Subject.Reference == nil}
	if ref := subject.Subject.Reference; ref != nil {
		asked.provider, asked.kind = ref.Address.Provider, ref.Address.Type
	}
	return asked
}

// evaluation is a recipe and one evaluator that could compute it.
type evaluation struct {
	key       access.Key
	provider  *description
	desc      *signals.Descriptor
	evaluator *signals.Evaluator
}

// evaluations are the recipes that apply to the subject, each with an evaluator of the route that could compute it, in the
// fixed order of the claims that are made of them, whatever order the catalogs list them in: a choice between claims that
// it cannot tell apart takes the first. A provider's catalog bounds its evaluators, so that there are no more of them.
func (r *reader) evaluations(route routes, published []*signals.Descriptor, subject signals.QuerySubject) []evaluation {
	var possible []evaluation
	for _, desc := range published {
		if !desc.Applies.Covers(subject.Subject) {
			continue
		}
		for _, key := range route.sources {
			d := r.catalogs[key]
			for i := range d.catalog.Evaluators {
				evaluator := &d.catalog.Evaluators[i]
				if evaluator.Name == desc.Recipe.Evaluator && route.serves(key, evaluator.Source.DatasourceUID) {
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
	return possible
}

// recipeClaims are the claims that the recipes of the owner's catalog make of the providers of its route for a signal of a
// subject. They are the one rule of who may be asked for a recipe: only a provider that the read reached, on its own
// connection, for recipes of a name that its own catalog says it evaluates. Only what a read asks about is derived, and
// the claims are not kept: a read keeps what it chose of them.
func (r *reader) recipeClaims(owner access.Key, subject signals.QuerySubject, signal string) []candidate {
	own := r.catalogs[owner]
	if own == nil || len(own.recipes[signal]) == 0 {
		return nil
	}
	possible := r.evaluations(r.routes[owner], own.recipes[signal], subject)
	claims := make([]candidate, len(possible))
	for i, e := range possible {
		derived := new(*e.desc)
		derived.Source = e.evaluator.Source
		derived.RangeReuse = e.desc.RangeReuse && e.evaluator.RangeReuse
		derived.RangeToCurrent = e.desc.RangeToCurrent && e.evaluator.RangeToCurrent
		derived.Recipe = filled(e.desc.Recipe, r.routes[owner].values(e.key, derived.Source.DatasourceUID))
		claims[i] = candidate{
			provider: e.provider, desc: derived, failed: cmp.Or(own.failure, e.provider.failure), foreign: e.key.Plugin != owner.Plugin,
			inputs: inputsOf(e.desc.Recipe), why: "",
		}
	}
	return claims
}

// alternatives are what a catalog lists beside the selected claim of a signal, and whether claims were cut from the list.
// Recipes that compete for one datasource with one shape are one claim, the first. A list of more than [MaxAlternatives]
// keeps one claim of each provider beside the selected one's, and then the others in their order.
func alternatives(options []candidate, selected int) ([]Claim, bool) {
	type shape struct {
		provider   access.Key
		datasource string
		kind       signals.Kind
	}
	listed := make(map[shape]bool, len(options))
	identify := func(option candidate) (shape, bool) {
		return shape{option.provider.key, option.desc.Source.DatasourceUID, option.desc.Kind}, option.desc.Recipe != nil
	}
	if key, evaluated := identify(options[selected]); evaluated {
		listed[key] = true
	}
	others := make([]int, 0, len(options))
	for i, option := range options {
		key, evaluated := identify(option)
		if i == selected || (evaluated && listed[key]) {
			continue
		}
		if evaluated {
			listed[key] = true
		}
		others = append(others, i)
	}
	keep := make([]bool, len(others))
	kept := 0
	providers := map[access.Key]bool{options[selected].provider.key: true}
	for at, i := range others {
		if key := options[i].provider.key; !providers[key] && kept < MaxAlternatives {
			providers[key], keep[at] = true, true
			kept++
		}
	}
	for at := range others {
		if !keep[at] && kept < MaxAlternatives {
			keep[at] = true
			kept++
		}
	}
	out := make([]Claim, 0, kept)
	for at, i := range others {
		if keep[at] {
			out = append(out, options[i].claim())
		}
	}
	return out, kept < len(others)
}

// narrowed says whether every binding of the provider names a datasource.
func (r routes) narrowed(key access.Key) bool {
	bound := false
	for _, binding := range r.bound {
		if binding.Provider != key {
			continue
		}
		if binding.Datasource == "" {
			return false
		}
		bound = true
	}
	return bound
}

// serves says whether a provider of the route may answer from the datasource. A binding that names one narrows its
// provider to it, and a binding that names none is of all of them. No binding narrows the subject's own plugin.
func (r routes) serves(key access.Key, datasource string) bool {
	narrowed := false
	for _, binding := range r.bound {
		if binding.Provider != key {
			continue
		}
		if binding.Datasource == "" || binding.Datasource == datasource {
			return true
		}
		narrowed = true
	}
	return !narrowed
}

// values are what the person gave for a datasource of a provider: with the binding that names it, and otherwise with the
// one of all of them. They are in the order of their names.
func (r routes) values(key access.Key, datasource string) []BindingValue {
	var every []BindingValue
	for _, binding := range r.bound {
		switch {
		case binding.Provider != key:
		case binding.Datasource == datasource:
			return binding.Values
		case binding.Datasource == "":
			every = binding.Values
		}
	}
	return every
}

// filled is the recipe with its inputs, the params with no value, given the values of their names. Nothing else of a
// recipe is read.
func filled(recipe *signals.Recipe, values []BindingValue) *signals.Recipe {
	if len(values) == 0 {
		return recipe
	}
	out := cloneRecipe(*recipe)
	for i, param := range out.Params {
		if param.Value != "" {
			continue
		}
		at, found := slices.BinarySearchFunc(values, param.Name, func(value BindingValue, name string) int {
			return cmp.Compare(value.Name, name)
		})
		if found {
			out.Params[i].Value = values[at].Value
		}
	}
	return &out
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
