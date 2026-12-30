package textfold_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/backend/pkg/textfold"
)

func TestVisitTerms(t *testing.T) {
	for name, one := range map[string]struct {
		in   string
		want []string
	}{
		"empty":               {"", nil},
		"punctuation only":    {" -./: ", nil},
		"separators":          {"kube-proxy.apps/v2", []string{"kube", "proxy", "apps", "v2"}},
		"camel case":          {"camelCaseName", []string{"camel", "case", "name"}},
		"acronym before word": {"HTTPServer", []string{"http", "server"}},
		"digits":              {"v1beta1 pod2Node", []string{"v1beta1", "pod2", "node"}},
		"combining mark":      {"cafe\u0301Bar", []string{"caf\u00e9", "bar"}},
		"mark with no letter": {"q\u0301 \u0301a", []string{"q\u0301", "a"}},
	} {
		t.Run(name, func(t *testing.T) {
			var terms []string
			textfold.VisitTerms(one.in, func(term string) { terms = append(terms, term) })
			assert.Equal(t, one.want, terms)
		})
	}
}
