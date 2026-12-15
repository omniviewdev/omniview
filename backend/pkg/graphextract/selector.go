package graphextract

import (
	"maps"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
)

// Label selector operators (metav1.LabelSelectorOperator).
const (
	opIn           = "In"
	opNotIn        = "NotIn"
	opExists       = "Exists"
	opDoesNotExist = "DoesNotExist"
)

// Memory a selector is charged, by the part that holds it: a fixed header, each pair of matchLabels, each expression and
// each value of an expression, besides the text of each.
const (
	selectorPairBytes       = 128
	selectorExpressionBytes = 128
	selectorValueBytes      = 32
)

// Labels is the labels of one candidate, read by key.
type Labels interface {
	// Get returns the value of a label, and false when the candidate has none of that key.
	Get(key string) (string, bool)
}

// LabelMap reads the labels of a plain map.
type LabelMap map[string]string

// Get returns the value of a label of the map.
func (m LabelMap) Get(key string) (string, bool) {
	value, ok := m[key]
	return value, ok
}

// Selector matches labels the way Kubernetes does: every matchLabels pair and every expression must hold. An empty
// selector matches everything.
type Selector struct {
	matchLabels map[string]string
	expressions []requirement
}

type requirement struct {
	key      string
	operator string
	values   []string
}

// MatchLabels returns the selector of a plain label map, which selects what holds every one of its pairs. The selector keeps
// the map: the caller does not change it afterwards.
func MatchLabels(labels map[string]string) Selector {
	return Selector{matchLabels: labels, expressions: nil}
}

// Empty reports whether the selector has no pair and no expression, and so matches every candidate.
func (s Selector) Empty() bool {
	return len(s.matchLabels) == 0 && len(s.expressions) == 0
}

// Matches reports whether the labels hold every pair and satisfy every expression.
func (s Selector) Matches(labels Labels) bool {
	for key, want := range s.matchLabels {
		if got, ok := labels.Get(key); !ok || got != want {
			return false
		}
	}
	for i := range s.expressions {
		if !s.expressions[i].matches(labels) {
			return false
		}
	}
	return true
}

func (r *requirement) matches(labels Labels) bool {
	value, ok := labels.Get(r.key)
	switch r.operator {
	case opIn:
		return ok && slices.Contains(r.values, value)
	case opNotIn:
		return !ok || !slices.Contains(r.values, value)
	case opExists:
		return ok
	case opDoesNotExist:
		return !ok
	default:
		return false
	}
}

// Pairs returns the pairs the selector requires, which a candidate must all hold. The map is the selector's own: the
// caller never changes it.
func (s Selector) Pairs() map[string]string {
	return s.matchLabels
}

// Equal reports whether two selectors say the same.
func (s Selector) Equal(other Selector) bool {
	return maps.Equal(s.matchLabels, other.matchLabels) && slices.EqualFunc(s.expressions, other.expressions, func(a, b requirement) bool {
		return a.key == b.key && a.operator == b.operator && slices.Equal(a.values, b.values)
	})
}

// Bytes estimates the memory the selector holds, for a cache that charges what it keeps.
func (s Selector) Bytes() int {
	size := 0
	for name, value := range s.matchLabels {
		size += selectorPairBytes + len(name) + len(value)
	}
	for i := range s.expressions {
		expression := &s.expressions[i]
		size += selectorExpressionBytes + len(expression.key) + len(expression.operator)
		for _, value := range expression.values {
			size += selectorValueBytes + len(value)
		}
	}
	return size
}

// parseLabelMap reads a plain label map. Its text is copied: the selector never keeps the body it was read from.
func parseLabelMap(result gjson.Result) Selector {
	selector := Selector{matchLabels: map[string]string{}, expressions: nil}
	if !result.IsObject() {
		return selector
	}
	result.ForEach(func(key, value gjson.Result) bool {
		selector.matchLabels[strings.Clone(key.String())] = strings.Clone(value.String())
		return true
	})
	return selector
}

// parseLabelSelectorObject reads a Kubernetes LabelSelector object. It reports false for anything Kubernetes would reject
// (an unknown operator, or In and NotIn without values), so that an invalid selector selects nothing rather than
// everything.
func parseLabelSelectorObject(result gjson.Result) (Selector, bool) {
	selector := Selector{matchLabels: map[string]string{}, expressions: nil}
	if !result.IsObject() {
		return selector, false
	}
	result.Get("matchLabels").ForEach(func(key, value gjson.Result) bool {
		selector.matchLabels[strings.Clone(key.String())] = strings.Clone(value.String())
		return true
	})
	valid := true
	result.Get("matchExpressions").ForEach(func(_, expression gjson.Result) bool {
		req := requirement{key: strings.Clone(expression.Get("key").String()), operator: strings.Clone(expression.Get("operator").String()), values: nil}
		expression.Get("values").ForEach(func(_, value gjson.Result) bool {
			req.values = append(req.values, strings.Clone(value.String()))
			return true
		})
		switch req.operator {
		case opIn, opNotIn:
			valid = req.key != "" && len(req.values) > 0
		case opExists, opDoesNotExist:
			valid = req.key != ""
		default:
			valid = false
		}
		if valid {
			selector.expressions = append(selector.expressions, req)
		}
		return valid
	})
	return selector, valid
}
