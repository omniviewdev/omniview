package derived

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Which objects that the app holds now have a label, for the author of a plugin whose condition names it: a misspelled key
// passes every check and the extension never shows. It counts what a window already lists: it reads no object and asks no
// plugin. No value leaves.

const (
	maxLabelAsks      = 64
	maxLabelAskTypes  = 64
	maxLabelAskLength = 4096
)

// LabelType is a type that a condition names, or a group of types ("k8s:karpenter.sh/*").
type LabelType struct {
	Provider string `json:"provider"`
	Type     string `json:"type"`
}

// LabelAsk is one label key, of the objects of the types: of every object where there is none.
type LabelAsk struct {
	Label string      `json:"label"`
	Types []LabelType `json:"types"`
}

// LabelCount is how many objects were looked at for one ask, and how many of them have the label. None looked at says
// nothing of the key. Withheld says that of some object the label may not be told, not even whether it has it: the
// condition that names it does not hold there.
type LabelCount struct {
	Seen     int  `json:"seen"`
	With     int  `json:"with"`
	Withheld bool `json:"withheld"`
}

// declare takes what a catalog says of what may be told of the labels of a type. Where catalogs differ the stricter
// stands: a type once sensitive stays so, and what one withholds is withheld.
func (info *typeInfo) declare(policy *resourcev2.HistoryPolicy) {
	info.declared = true
	switch {
	case policy == nil:
	case info.history == nil:
		info.history = policy
	default:
		merged := *info.history
		merged.Sensitive = merged.Sensitive || policy.Sensitive
		merged.WithholdLabelValues = slices.Compact(slices.Sorted(slices.Values(slices.Concat(merged.WithholdLabelValues, policy.WithholdLabelValues))))
		info.history = &merged
	}
}

func (t LabelType) holds(provider, typ string) bool {
	if t.Provider != provider {
		return false
	}
	if group, all := strings.CutSuffix(t.Type, "*"); all {
		return strings.HasPrefix(typ, group)
	}
	return t.Type == typ
}

// labelUse counts, over the objects that are held with their labels, what each ask finds. The lock is taken for one type
// at a time: every list's commits wait for it.
func (e *Engine) labelUse(asks []LabelAsk) []LabelCount {
	out := make([]LabelCount, len(asks))
	for _, key := range e.heldTypes() {
		var of []int
		for i := range asks {
			if len(asks[i].Types) == 0 || slices.ContainsFunc(asks[i].Types, func(t LabelType) bool { return t.holds(key.provider, key.typ) }) {
				of = append(of, i)
			}
		}
		if len(of) != 0 {
			e.countType(key, asks, of, out)
		}
	}
	return out
}

func (e *Engine) heldTypes() []typeKey {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return slices.Collect(maps.Keys(e.byType))
}

// countType adds to out what the objects of one type say of the asks that are of it. A type that no catalog told of says
// nothing: what may be told of it is not known.
func (e *Engine) countType(key typeKey, asks []LabelAsk, of []int, out []LabelCount) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	info := e.known[typeKey{provider: key.provider, typ: key.typ, part: ""}]
	if info == nil || !info.declared {
		return
	}
	for n := range e.byType[key] {
		if len(n.holders) == 0 || !n.hasLabels {
			continue
		}
		for _, i := range of {
			value, has := n.labels[asks[i].Label]
			if info.history.LabelDisposition(asks[i].Label, value) != resourcev2.LabelRecord {
				out[i].Withheld = true
				continue
			}
			out[i].Seen++
			if has {
				out[i].With++
			}
		}
	}
}

// LabelUse answers one count for each ask and in their order: at most 64.
func (s *ResourceVisuals) LabelUse(ctx context.Context, asks []LabelAsk) ([]LabelCount, error) {
	if _, err := s.window(ctx); err != nil {
		return nil, err
	}
	if len(asks) > maxLabelAsks || slices.ContainsFunc(asks, func(ask LabelAsk) bool {
		return len(ask.Label) > maxLabelAskLength || len(ask.Types) > maxLabelAskTypes
	}) {
		return nil, errors.New("too many labels or types were asked at once")
	}
	return s.engine.labelUse(asks), nil
}
