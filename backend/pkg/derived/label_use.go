package derived

import (
	"context"
	"errors"
	"slices"
	"strings"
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
// nothing of the key.
type LabelCount struct {
	Seen int `json:"seen"`
	With int `json:"with"`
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

// labelUse counts, over the objects that are held with their labels, what each ask finds.
func (e *Engine) labelUse(asks []LabelAsk) []LabelCount {
	out := make([]LabelCount, len(asks))
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, n := range e.entities {
		if len(n.holders) == 0 || !n.hasLabels {
			continue
		}
		for i := range asks {
			if len(asks[i].Types) != 0 && !slices.ContainsFunc(asks[i].Types, func(t LabelType) bool { return t.holds(n.provider, n.typ) }) {
				continue
			}
			out[i].Seen++
			if _, has := n.labels[asks[i].Label]; has {
				out[i].With++
			}
		}
	}
	return out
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
