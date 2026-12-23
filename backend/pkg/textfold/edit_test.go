package textfold_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/backend/pkg/textfold"
)

func TestOneEdit(t *testing.T) {
	for name, one := range map[string]struct {
		a, b string
		want bool
	}{
		"equal":                 {"widget", "widget", false},
		"both empty":            {"", "", false},
		"one rune to none":      {"a", "", true},
		"insert":                {"widget", "widgets", true},
		"insert inside":         {"widget", "widgxet", true},
		"delete":                {"widget", "wdget", true},
		"change":                {"widget", "wodget", true},
		"change of a wide rune": {"caf\u00e9", "cafe", true},
		"swap":                  {"widget", "wigdet", true},
		"two changes":           {"widget", "wodgot", false},
		"two deletes":           {"widget", "wdgt", false},
		"swap and a change":     {"widget", "wigdot", false},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, one.want, textfold.OneEdit(one.a, one.b))
			assert.Equal(t, one.want, textfold.OneEdit(one.b, one.a))
		})
	}
}
