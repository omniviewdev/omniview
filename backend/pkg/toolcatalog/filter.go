package toolcatalog

import (
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/querylex"
	"github.com/omniviewdev/omniview/backend/pkg/textfold"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// filterKey is what a filter of a query is about.
type filterKey int

const (
	keyNone filterKey = iota
	keyPlugin
	keyConnection
	keyKind
	keyEffect
	keyLane
	keyCategory
	keyCount
)

func keyOf(label string) filterKey {
	switch strings.ToLower(label) {
	case "plugin":
		return keyPlugin
	case "connection", "conn":
		return keyConnection
	case "kind":
		return keyKind
	case "effect":
		return keyEffect
	case "lane":
		return keyLane
	case "category":
		return keyCategory
	default:
		return keyNone
	}
}

// filter is one value of a key: of the text of the query or of an argument of the tool, to be held or to be left out.
type filter struct {
	key               filterKey
	value             string
	negated, argument bool
}

// parsedQuery is what a query asks.
type parsedQuery struct {
	words    []string
	excluded []string
	filters  []filter
}

func (p *parsedQuery) empty() bool {
	return len(p.words) == 0 && len(p.excluded) == 0 && len(p.filters) == 0
}

// add admits one value of a key.
func (p *parsedQuery) add(key filterKey, value string, negated, argument bool) error {
	switch key {
	case keyKind, keyCategory:
		value = textfold.Fold(value)
	case keyEffect:
		value = textfold.Fold(value)
		switch sdkaction.Effect(value) {
		case sdkaction.EffectRead, sdkaction.EffectWrite, sdkaction.EffectDestructive, sdkaction.EffectOpenUI:
		default:
			return ErrQueryValue
		}
	case keyLane:
		value = textfold.Fold(value)
		switch Lane(value) {
		case LaneOp, LaneAction, LaneConnectionAction, LanePluginAction, LaneHost:
		default:
			return ErrQueryValue
		}
	case keyNone, keyPlugin, keyConnection, keyCount:
	}
	if value == "" {
		return ErrQueryValue
	}
	p.filters = append(p.filters, filter{key: key, value: value, negated: negated, argument: argument})
	return nil
}

// parseQuery reads the text and the arguments of a query, each bounded before any of it is read.
func parseQuery(q *Query) (parsedQuery, error) {
	var out parsedQuery
	if err := bounded(q.Text, q.Plugin, q.Connection, q.Kind); err != nil {
		return out, err
	}
	if err := out.readText(q.Text); err != nil {
		return out, err
	}
	return out, out.readArguments(q)
}

func (p *parsedQuery) readText(text string) error {
	var key filterKey
	known := func(label string) bool {
		key = keyOf(label)
		return key != keyNone
	}
	for rest := text; strings.TrimSpace(rest) != ""; {
		atom, next, ok := querylex.Next(rest, known, true)
		if !ok {
			return ErrQuerySyntax
		}
		rest = next
		switch {
		case atom.Key != "":
			if err := p.add(key, atom.Value, atom.Negated, false); err != nil {
				return err
			}
		case atom.Negated:
			word := cutRunesOf(textfold.Fold(strings.Join(strings.Fields(atom.Value), " ")), maxQueryWordRunes)
			if word == "" {
				return ErrQueryValue
			}
			p.excluded = append(p.excluded, word)
		default:
			p.words = addWords(p.words, atom.Value, atom.Quoted)
		}
	}
	return nil
}

func (p *parsedQuery) readArguments(q *Query) error {
	for _, argument := range [...]struct {
		key   filterKey
		value string
	}{{keyPlugin, q.Plugin}, {keyConnection, q.Connection}, {keyKind, q.Kind}, {keyLane, string(q.Lane)}} {
		if argument.value == "" {
			continue
		}
		if err := p.add(argument.key, argument.value, false, true); err != nil {
			return err
		}
	}
	const maxEffects = 8
	if len(q.Effects) > maxEffects {
		return ErrQueryValue
	}
	for _, effect := range q.Effects {
		if err := p.add(keyEffect, string(effect), false, true); err != nil {
			return err
		}
	}
	return nil
}

func (p *parsedQuery) filtersConnections() bool {
	return slices.ContainsFunc(p.filters, func(f filter) bool { return f.key == keyConnection })
}

// matches says whether an entry, on the connections it is seen on, has the value of the filter. It is the one rule of the
// keys.
func (f *filter) matches(entry *Entry, connections []string) bool {
	switch f.key {
	case keyPlugin:
		return strings.EqualFold(entry.Plugin, f.value)
	case keyConnection:
		return slices.Contains(connections, f.value)
	case keyKind:
		return entry.Resource != nil && (strings.EqualFold(entry.Resource.Type, f.value) ||
			slices.ContainsFunc(entry.words.aliases, func(alias field) bool { return alias.text == f.value }))
	case keyEffect:
		return string(entry.Effect) == f.value
	case keyLane:
		return string(entry.Lane) == f.value
	case keyCategory:
		return entry.Resource != nil &&
			slices.ContainsFunc(entry.Resource.Categories, func(category string) bool { return strings.EqualFold(category, f.value) })
	case keyNone, keyCount:
	}
	return false
}

// named says that the title, the name, a name of the type or a keyword of the entry holds word.
func (w *entryWords) named(word string) bool {
	return strings.Contains(w.title.text, word) || strings.Contains(w.name.text, word) || strings.Contains(w.keywords.text, word) ||
		slices.ContainsFunc(w.aliases, func(alias field) bool { return strings.Contains(alias.text, word) })
}

// passes says that the entry holds what the query filters by: of each key of the text and each argument one of its values,
// and nothing that is left out.
func (p *parsedQuery) passes(entry *Entry, connections []string) bool {
	var wanted, met uint32
	for i := range p.filters {
		f := &p.filters[i]
		if f.negated {
			if f.matches(entry, connections) {
				return false
			}
			continue
		}
		bit := uint32(1) << f.key
		if f.argument {
			bit <<= keyCount
		}
		wanted |= bit
		if met&bit == 0 && f.matches(entry, connections) {
			met |= bit
		}
	}
	return met == wanted && !slices.ContainsFunc(p.excluded, entry.words.named)
}
