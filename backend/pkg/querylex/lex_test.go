package querylex_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/backend/pkg/querylex"
)

func keys(label string) bool { return label == "kind" || label == "plugin" }

type read struct {
	atom querylex.Atom
	rest string
	ok   bool
}

func word(value, rest string) read { return read{querylex.Atom{Value: value}, rest, true} }

func TestNext(t *testing.T) {
	for name, one := range map[string]struct {
		in       string
		negation bool
		want     read
	}{
		"nothing":                      {"", false, read{}},
		"white space only":             {" \t\u00a0", false, read{}},
		"a word":                       {"pods", false, word("pods", "")},
		"a word of two":                {"  pods running", false, word("pods", " running")},
		"cut at any white space":       {"pods\u2003running", false, word("pods", "\u2003running")},
		"a key":                        {"kind:pods rest", false, read{querylex.Atom{Key: "kind", Value: "pods"}, " rest", true}},
		"the first colon splits":       {"kind:k8s:/pods", false, read{querylex.Atom{Key: "kind", Value: "k8s:/pods"}, "", true}},
		"an unknown key is a word":     {"k8s:/pods", false, word("k8s:/pods", "")},
		"an unknown key keeps a quote": {`a:"b c"`, false, word(`a:"b`, ` c"`)},
		"an empty value":               {"kind: pods", false, read{querylex.Atom{Key: "kind"}, " pods", true}},
		"quoted":                       {`"two words" x`, false, read{querylex.Atom{Value: "two words", Quoted: true}, " x", true}},
		"quoted empty":                 {`""`, false, read{querylex.Atom{Quoted: true}, "", true}},
		"quoted value of a key":        {`kind:"a b"`, false, read{querylex.Atom{Key: "kind", Value: "a b", Quoted: true}, "", true}},
		"a quoted key is a word":       {`"kind:pods"`, false, read{querylex.Atom{Value: "kind:pods", Quoted: true}, "", true}},
		"escapes":                      {`"a \"b\" \\ \c"`, false, read{querylex.Atom{Value: `a "b" \ \c`, Quoted: true}, "", true}},
		"a quote inside a word":        {`a"b`, false, word(`a"b`, "")},
		"an unclosed quote":            {`"a b`, false, read{}},
		"an escaped last quote":        {`"a\"`, false, read{}},
		"a quote followed by text":     {`"a"b`, false, read{}},
		"a key with an unclosed quote": {`kind:"a`, false, read{}},
		"a dash without negation":      {"-pods", false, word("-pods", "")},
		"a negated word":               {"-pods x", true, read{querylex.Atom{Value: "pods", Negated: true}, " x", true}},
		"a negated key":                {"-kind:pods", true, read{querylex.Atom{Key: "kind", Value: "pods", Negated: true}, "", true}},
		"a negated phrase":             {`-"a b"`, true, read{querylex.Atom{Value: "a b", Quoted: true, Negated: true}, "", true}},
		"one dash of two":              {"--force", true, read{querylex.Atom{Value: "-force", Negated: true}, "", true}},
		"a lone dash is a word":        {"- pods", true, word("-", " pods")},
		"a dash inside a word":         {"kube-proxy", true, word("kube-proxy", "")},
	} {
		t.Run(name, func(t *testing.T) {
			atom, rest, ok := querylex.Next(one.in, keys, one.negation)
			assert.Equal(t, one.want, read{atom, rest, ok})
		})
	}
}

func FuzzNext(f *testing.F) {
	for _, seed := range []string{"", "pods", `kind:"a b" -x`, `"\"`, "-", "\xff:\u00a0"} {
		f.Add(seed, true)
		f.Add(seed, false)
	}
	f.Fuzz(func(t *testing.T, text string, negation bool) {
		for rest := text; strings.TrimSpace(rest) != ""; {
			_, next, ok := querylex.Next(rest, keys, negation)
			if !ok {
				return
			}
			if len(next) >= len(rest) || !strings.HasSuffix(rest, next) {
				t.Fatalf("Next(%q) left %q", rest, next)
			}
			rest = next
		}
	})
}
