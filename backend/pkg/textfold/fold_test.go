package textfold_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/backend/pkg/textfold"
)

func TestFold(t *testing.T) {
	for name, one := range map[string]struct{ in, want string }{
		"empty":             {"", ""},
		"ascii":             {"  Widget-ONE  ", "widget-one"},
		"composed":          {"Cafe\u0301", "caf\u00e9"},
		"case folding":      {"Stra\u00dfe", "strasse"},
		"final sigma":       {"\u039f\u0394\u039f\u03a3", "\u03bf\u03b4\u03bf\u03c3"},
		"compatible letter": {"\u212aind", "kind"},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, one.want, textfold.Fold(one.in))
		})
	}
}

func TestCompose(t *testing.T) {
	assert.Equal(t, "Caf\u00e9", textfold.Compose("Cafe\u0301"))
	assert.Equal(t, "Widget", textfold.Compose("Widget"))
}

func TestIsASCII(t *testing.T) {
	assert.True(t, textfold.IsASCII(""))
	assert.True(t, textfold.IsASCII("Widget 1\x7f"))
	assert.False(t, textfold.IsASCII("caf\u00e9"))
}
