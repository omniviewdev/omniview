package graphextract

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestSelectorMatchesTheWayKubernetesDoes(t *testing.T) {
	tests := []struct {
		name     string
		selector string
		labels   map[string]string
		want     bool
	}{
		{"empty matches everything", `{}`, nil, true},
		{"matchLabels hit", `{"matchLabels":{"app":"web"}}`, map[string]string{"app": "web", "tier": "fe"}, true},
		{"matchLabels miss", `{"matchLabels":{"app":"web"}}`, map[string]string{"app": "db"}, false},
		{"In hit", `{"matchExpressions":[{"key":"env","operator":"In","values":["prod","stage"]}]}`, map[string]string{"env": "stage"}, true},
		{"In absent key", `{"matchExpressions":[{"key":"env","operator":"In","values":["prod"]}]}`, nil, false},
		{"NotIn other value", `{"matchExpressions":[{"key":"env","operator":"NotIn","values":["prod"]}]}`, map[string]string{"env": "dev"}, true},
		{"NotIn absent key", `{"matchExpressions":[{"key":"env","operator":"NotIn","values":["prod"]}]}`, nil, true},
		{"NotIn listed value", `{"matchExpressions":[{"key":"env","operator":"NotIn","values":["prod"]}]}`, map[string]string{"env": "prod"}, false},
		{"Exists", `{"matchExpressions":[{"key":"canary","operator":"Exists"}]}`, map[string]string{"canary": ""}, true},
		{"DoesNotExist", `{"matchExpressions":[{"key":"canary","operator":"DoesNotExist"}]}`, map[string]string{"canary": "1"}, false},
		{
			"labels and expressions must all hold",
			`{"matchLabels":{"app":"web"},"matchExpressions":[{"key":"env","operator":"In","values":["prod"]}]}`,
			map[string]string{"app": "web", "env": "dev"},
			false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			selector, ok := parseLabelSelectorObject(gjson.Parse(tt.selector))
			require.True(t, ok, "selector %s rejected", tt.selector)
			assert.Equal(t, tt.want, selector.Matches(LabelMap(tt.labels)), "labels %v", tt.labels)
		})
	}
}

func TestSelectorObjectRejectsWhatKubernetesRejects(t *testing.T) {
	for _, raw := range []string{
		`"app=web"`,
		`{"matchExpressions":[{"key":"env","operator":"Equals","values":["prod"]}]}`,
		`{"matchExpressions":[{"key":"env","operator":"In","values":[]}]}`,
		`{"matchExpressions":[{"key":"","operator":"Exists"}]}`,
	} {
		_, ok := parseLabelSelectorObject(gjson.Parse(raw))
		assert.False(t, ok, "selector %s accepted, want rejected", raw)
	}
}

func TestSelectorKeepsNoPartOfTheBodyItWasReadFrom(t *testing.T) {
	body := []byte(`{"selector":{"app":"web"}}`)
	selector := parseLabelMap(gjson.GetBytes(body, "selector"))
	for i := range body {
		body[i] = 'x'
	}
	assert.True(t, selector.Matches(LabelMap{"app": "web"}), "the selector is its own text")
	assert.Equal(t, map[string]string{"app": "web"}, selector.Pairs())
}

func TestSelectorsAreEqualWhenTheySayTheSame(t *testing.T) {
	first, _ := parseLabelSelectorObject(gjson.Parse(`{"matchLabels":{"app":"web"},"matchExpressions":[{"key":"env","operator":"In","values":["a","b"]}]}`))
	same, _ := parseLabelSelectorObject(gjson.Parse(`{"matchExpressions":[{"key":"env","operator":"In","values":["a","b"]}],"matchLabels":{"app":"web"}}`))
	other, _ := parseLabelSelectorObject(gjson.Parse(`{"matchLabels":{"app":"web"},"matchExpressions":[{"key":"env","operator":"In","values":["a"]}]}`))

	assert.True(t, first.Equal(same))
	assert.False(t, first.Equal(other))
	assert.False(t, first.Equal(MatchLabels(map[string]string{"app": "web"})))
	assert.True(t, MatchLabels(nil).Equal(Selector{}), "a selector with no pair and a selector with none are one")
}

func TestSelectorBytesCountsWhatItHolds(t *testing.T) {
	small := MatchLabels(map[string]string{"app": "web"})
	larger, _ := parseLabelSelectorObject(gjson.Parse(`{"matchLabels":{"app":"web"},"matchExpressions":[{"key":"env","operator":"In","values":["prod","stage"]}]}`))

	assert.Equal(t, selectorPairBytes+len("app")+len("web"), small.Bytes())
	assert.Equal(t, small.Bytes()+selectorExpressionBytes+len("env")+len("In")+2*selectorValueBytes+len("prod")+len("stage"), larger.Bytes())
	assert.Zero(t, Selector{}.Bytes())
}
