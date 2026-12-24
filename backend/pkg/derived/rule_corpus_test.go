package derived

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// testdata/rule_corpus.golden.json records what the host's validator answered for a person's rules and a pack's rules
// before the rule language came from the SDK. A rule accepted then stays accepted, and a refusal keeps its words.
const ruleCorpusPath = "testdata/rule_corpus.golden.json"

type ruleAnswer struct {
	Name string `json:"name"`
	Rule string `json:"rule"`
	// The person's answer: the rules kept and the issues of a document that holds the rule twice beside a sound one.
	Kept   []visuals.Rule `json:"kept"`
	Issues []Issue        `json:"issues,omitempty"`
	// The pack's answer: the parsed rule, or why the pack is refused.
	Pack        []visuals.Rule `json:"pack,omitempty"`
	PackRefusal string         `json:"packRefusal,omitempty"`
}

func answerRule(name, rule string) ruleAnswer {
	answer := ruleAnswer{Name: name, Rule: rule}
	user := strings.Replace(rule, `"id":"`, `"id":"user/`, 1)
	rules, issues := ParseUserRules([]byte(userDocument(user, userRule("user/sound", ""), user)))
	answer.Kept, answer.Issues = rules.List(), issues
	doc := packJSON(`,"assets":[{"id":"logo","file":"logo.svg","mode":"mask"}],"rules":[` + rule + `]`)
	pack, err := visuals.ParsePack("fixture", packBundle(doc, map[string][]byte{"visuals/logo.svg": []byte(svg)}), packPath)
	if err != nil {
		answer.PackRefusal = err.Error()
	}
	answer.Pack = pack.Rules
	return answer
}

func ruleCorpus() []ruleAnswer {
	q := strconv.Quote
	list := func(n int, item string) string {
		return "[" + strings.TrimSuffix(strings.Repeat(item+",", n), ",") + "]"
	}
	rule := func(id, members string) string {
		return `{"id":` + q(id) + `,"target":{"provider":"fixture","type":"pods"},"style":{"tone":"red"}` + members + `}`
	}
	when := func(condition string) string { return rule("a", `,"when":[`+condition+`]`) }
	style := func(members string) string { return rule("a", `,"style":{`+members+`}`) }
	target := func(members string) string { return rule("a", `,"target":{`+members+`}`) }
	const present = `{"field":"name","op":"present"}`
	var out []ruleAnswer
	add := func(name, text string) { out = append(out, ruleAnswer{Name: name, Rule: text}) }

	add("sound", rule("a", ""))
	add("every member", rule("a", `,"label":"Ünï 界","enabled":false,"propagate":true,"order":-3,"when":[{"field":"status","op":"in","values":["a","b"]}]`))
	add("no id", rule("", ""))
	add("id with a space", rule("a b", ""))
	add("longest id", rule(strings.Repeat("a", 123), ""))
	add("id over the longest", rule(strings.Repeat("a", 129), ""))
	add("longest label", rule("a", `,"label":`+q(strings.Repeat("界", 128))))
	add("label over the longest", rule("a", `,"label":`+q(strings.Repeat("界", 129))))
	add("label with a control", rule("a", `,"label":"a\u0007"`))
	add("label with a direction override", rule("a", `,"label":"a\u202eb"`))
	add("most conditions and values", rule("a", `,"when":`+list(8, `{"field":"a","op":"in","values":`+list(32, "1")+`}`)))
	add("too many conditions", rule("a", `,"when":`+list(9, present)))
	add("far too many conditions", rule("a", `,"when":`+list(100, present)))
	add("too many values", when(`{"field":"a","op":"in","values":`+list(33, "1")+`}`))
	add("longest value", when(`{"field":"a","op":"eq","value":`+q(strings.Repeat("é", 128))+`}`))
	add("value over the longest", when(`{"field":"a","op":"eq","value":`+q(strings.Repeat("é", 129))+`}`))
	add("very long value", when(`{"field":"a","op":"eq","value":`+q(strings.Repeat("a", 2000))+`}`))
	add("longest key", when(`{"field":"a","key":`+q(strings.Repeat("k", 256))+`,"op":"present"}`))
	add("key over the longest", when(`{"field":"a","key":`+q(strings.Repeat("k", 257))+`,"op":"present"}`))
	add("mixed values", when(`{"field":"a","op":"in","values":[1,"a"]}`))
	add("number overflow", when(`{"field":"a","op":"eq","value":1e999}`))
	add("null value", when(`{"field":"a","op":"eq","value":null}`))
	add("nested value", when(`{"field":"a","op":"eq","value":{"a":[1]}}`))
	add("unknown operation", when(`{"field":"a","op":"like"}`))
	add("bad field", when(`{"field":"1a","op":"present"}`))
	add("a list replaced", rule("a", `,"when":`+list(40, present)+`,"when":[]`))
	add("a bad entry replaced", rule("a", `,"when":`+list(40, `"x"`)+`,"when":[]`))
	add("a member twice", rule("a", `,"order":"x","order":1`))
	add("another case", rule("a", `,"Order":4`))
	add("unknown field", rule("a", `,"script":1`))
	add("unknown field of 256 bytes", rule("a", `,`+q(strings.Repeat("u", 256))+`:1`))
	add("wrong type", rule("a", `,"order":"1"`))
	add("two targets", target(`"provider":"a","type":"b","folder":{"plugin":"k"}`))
	add("folder", target(`"folder":{"plugin":"k"}`))
	add("connection", target(`"connection":{"plugin":"k"}`))
	add("glob in the middle", target(`"provider":"a","type":"a*/b"`))
	add("longest type", target(`"provider":"a","type":`+q(strings.Repeat("t", 256))))
	add("type over the longest", target(`"provider":"a","type":`+q(strings.Repeat("t", 257))))
	add("unicode provider", target(`"provider":"界","type":"*"`))
	add("part", rule("a", `,"part":"container"`))
	add("bad part", rule("a", `,"part":"A"`))
	add("empty style", style(``))
	add("declared asset", style(`"asset":"logo"`))
	add("uploaded image", style(`"asset":`+q(strings.Repeat("0a", 32))))
	add("asset path", style(`"asset":"../../etc/passwd"`))
	add("asset of 256 bytes", style(`"asset":`+q(strings.Repeat("a", 256))))
	add("bad tone", style(`"tone":"gold"`))
	add("bad icon", style(`"icon":"Box"`))
	add("longest identity", style(`"identity":`+q(strings.Repeat("i", 256))))
	add("identity over the longest", style(`"identity":`+q(strings.Repeat("i", 257))))
	add("very long identity", style(`"identity":`+q(strings.Repeat("i", 2000))))
	add("not a rule", `[1]`)
	add("deeply nested", rule("a", `,"x":`+strings.Repeat("[", 500)+strings.Repeat("]", 500)))
	return out
}

func TestRulesAreAnsweredAsBefore(t *testing.T) {
	data, err := os.ReadFile(ruleCorpusPath)
	require.NoError(t, err)
	var want []ruleAnswer
	require.NoError(t, json.Unmarshal(data, &want))
	corpus := ruleCorpus()
	require.Len(t, want, len(corpus))
	for i, c := range corpus {
		require.Equal(t, c.Rule, want[i].Rule, c.Name)
		got, gotErr := json.Marshal(answerRule(c.Name, c.Rule))
		require.NoError(t, gotErr)
		expected, wantErr := json.Marshal(want[i])
		require.NoError(t, wantErr)
		require.JSONEq(t, string(expected), string(got), c.Name)
	}
}

// The two refusals that repeat a rule's text repeat no more than 256 bytes of it.
func TestARuleIssueRepeatsABoundedPartOfTheRule(t *testing.T) {
	long := strings.Repeat("a", 5000)
	_, issues := ParseUserRules([]byte(userDocument(userRule("user/a", `,"`+long+`":1`))))
	require.Equal(t, []Issue{{Rule: 0, ID: "user/a",
		Message: `The rule is not well formed: unknown field "` + long[:256] + `…".`}}, issues)

	doc := packJSON(`,"rules":[{"id":"r","target":{"provider":"fixture","type":"pods"},"style":{"asset":"` + long + `"}}]`)
	_, err := visuals.ParsePack("fixture", packBundle(doc, nil), packPath)
	require.EqualError(t, err,
		`pack visuals/pack.json: rule 1 (r): the asset "`+long[:256]+`…" is not declared by the pack`)
}
