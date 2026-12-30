package organization

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// The cases of ui/src/landing/organization/rules.test.ts of the Kubernetes plugin at 8c1f3cb0e4d47df25c107ae0d394e5ab7622e97c, in its order. "?" is not known.
func TestARuleOfThePluginAnswersAsThePluginDoes(t *testing.T) {
	fold := newPageFold()
	say := func(of keptFacts, tests ...Test) string {
		made := make([]keptTest, len(tests))
		for i, test := range tests {
			made[i] = fold.test(test)
		}
		holds, known := matches(made, &of)
		if !known {
			return "?"
		}
		return map[bool]string{true: "yes", false: "no"}[holds]
	}
	test := func(key, op, value string) Test {
		not := len(op) > 4 && op[:4] == "not-"
		if not {
			op = op[4:]
		}
		return Test{Key: key, Op: map[string]string{"equals": "is", "contains": "contains"}[op], Values: []string{value}, Not: not}
	}
	laid := &laid{Rows: Rows{Tags: map[string][]string{"eks": {"Prod", "eu"}}, Marks: map[string]Marks{}}}
	row := Shown{Connection: "eks", Platform: "EKS", Connected: true}
	eks := fold.facts(&row, "Alpha", laid)
	for _, c := range [][3]string{
		{"equals", "eks", "yes"}, {"equals", "gke", "no"}, {"equals", "ek", "no"}, {"not-equals", "gke", "yes"}, {"not-equals", "EKS", "no"}, {"contains", "ks", "yes"}, {"contains", "x", "no"}, {"not-contains", "x", "yes"}, {"not-contains", "EK", "no"},
	} {
		assert.Equal(t, c[2], say(eks, test(keyPlatform, c[0], c[1])), c)
	}
	cafe := fold.facts(&row, "Cafe\u0301", laid)
	assert.Equal(t, "yes", say(cafe, test("name", "equals", "CAFÉ")))
	assert.Equal(t, "yes", say(cafe, test("name", "contains", "afé")))
	assert.Equal(t, "no", say(cafe, test("name", "contains", "cafe")), "a letter and its accent are one, however they are spelled")

	unread := *laid
	unread.report = Report{{Name: KindCards, Refused: "newer"}}
	nobody := fold.facts(&row, "Alpha", &unread)
	for _, op := range []string{"equals", "not-equals", "contains", "not-contains"} {
		assert.Equal(t, "?", say(eks, test(keyRegion, op, "x")), op)
		assert.Equal(t, "?", say(nobody, test(keyTag, op, "x")), op)
	}

	bare := fold.facts(&Shown{Connection: "bare"}, "Bare", laid)
	for _, c := range [][4]string{
		{"contains", "ro", "yes", "no"}, {"equals", "EU", "yes", "no"}, {"equals", "ro", "no", "no"}, {"not-contains", "ro", "no", "yes"}, {"not-equals", "eu", "no", "yes"}, {"not-contains", "x", "yes", "yes"},
	} {
		assert.Equal(t, c[2], say(eks, test(keyTag, c[0], c[1])), c)
		assert.Equal(t, c[3], say(bare, test(keyTag, c[0], c[1])), c)
	}
	assert.Equal(t, "yes", say(eks, test(keyStatus, "equals", "connected")))
	assert.Equal(t, "yes", say(bare, test(keyStatus, "not-equals", "connected")))

	for word, want := range map[string][2]string{"production": {"yes", "no"}, "staging": {"no", "yes"}, "": {"?", "?"}, "preproduction": {"?", "?"}} {
		laid.Marks["eks"] = Marks{Environment: Field[WordID]{Set: word != "", Value: WordID(word)}}
		of := fold.facts(&row, "Alpha", laid)
		assert.Equal(t, want, [2]string{say(of, test(fieldEnvironment, "equals", "production")), say(of, test(fieldEnvironment, "not-equals", "production"))}, word)
	}

	yes, no, unknown := test(keyPlatform, "equals", "EKS"), test(keyPlatform, "equals", "GKE"), test(keyRegion, "not-equals", "us-east-1")
	for _, c := range []struct {
		want  string
		tests []Test
	}{
		{"yes", []Test{yes, yes}}, {"no", []Test{yes, no}}, {"no", []Test{no, yes}}, {"?", []Test{yes, unknown}}, {"no", []Test{unknown, no}}, {"no", []Test{no, unknown}}, {"?", []Test{unknown}}, {"no", nil},
	} {
		assert.Equal(t, c.want, say(eks, c.tests...), c.tests)
	}
	for _, odd := range []Test{{}, {Key: "label.team", Op: "is", Values: []string{"x"}}, {Key: keyPlatform, Op: "matches", Values: []string{"x"}}, {Key: keyPlatform, Op: "is"}, {Key: keyPlatform, Op: "is", Values: []string{"a", "b"}}} {
		assert.Equal(t, []string{"?", "?", "no"}, []string{say(eks, odd), say(eks, yes, odd), say(eks, no, odd)}, odd)
	}
}

// The cases of connectionName in ui/src/connection.test.ts of the plugin, at the same commit. A name that is blank is another one here: a window never hands a blank one to the page.
func TestAConnectionHasTheNameThatThePageOfThePluginSays(t *testing.T) {
	const east, west = "EKS · us-east-1 · 111122223333", "EKS · us-west-2 · 111122223333"
	at := func(source string) Shown { return Shown{Name: "prod", Source: source} }
	say := func(text, source string) Shown { return Shown{Name: "prod", Description: text, Source: source} }
	for _, c := range []struct {
		shown []Shown
		want  []string
	}{
		{[]Shown{{Name: "kind-a"}, {Name: "kind-b"}}, []string{"kind-a", "kind-b"}},
		{[]Shown{at("~/.kube/config"), at("~/work/other")}, []string{"prod · config", "prod · other"}},
		{[]Shown{at("~/.kube/config"), at("~/work/config")}, []string{"prod · .kube/config", "prod · work/config"}},
		{[]Shown{at("~/.kube/config"), at("~/work/config"), at("/etc/kube/prod.yaml")}, []string{"prod · .kube/config", "prod · work/config", "prod · kube/prod.yaml"}},
		{[]Shown{at("~/.kube/config"), at("~/work/config"), at("~/lab/config")}, []string{"prod · .kube/config", "prod · work/config", "prod · lab/config"}},
		{[]Shown{at(`C:\Users\a\.kube\config`), at(`C:\Users\b\.kube\config`)}, []string{"prod · a/.kube/config", "prod · b/.kube/config"}},
		{[]Shown{at("/home//a/"), at("/home/b")}, []string{"prod · a", "prod · b"}},
		{[]Shown{at("~/.kube/config"), at(""), at(""), at("~/work/other")}, []string{"prod · config", "prod", "prod", "prod · other"}},
		{[]Shown{at(""), at("")}, []string{"prod", "prod"}},
		{[]Shown{at("/same/config"), at("/same/config")}, []string{"prod · config", "prod · config"}},
		{[]Shown{say(east, "~/.kube/config"), say(west, "~/.kube/config")}, []string{"prod · " + east, "prod · " + west}},
		{[]Shown{say(east, ""), say(west, "")}, []string{"prod · " + east, "prod · " + west}},
		{[]Shown{say(east, "~/.kube/config"), say(east, "~/work/other")}, []string{"prod · config", "prod · other"}},
		{[]Shown{say("", "~/.kube/config"), say("  ", "~/work/other"), say("", "~/lab/third")}, []string{"prod · config", "prod · other", "prod · third"}},
		{[]Shown{say(east, "~/.kube/config"), say("", "~/work/other")}, []string{"prod · " + east, "prod · other"}},
		{[]Shown{{Name: ""}, {Name: " "}}, []string{pageUnnamed, pageUnnamed}},
	} {
		assert.Equal(t, c.want, pageNames(c.shown))
		back, want := make([]Shown, len(c.shown)), make([]string, len(c.want))
		for i := range c.shown {
			back[len(back)-1-i], want[len(want)-1-i] = c.shown[i], c.want[i]
		}
		assert.Equal(t, want, pageNames(back), "in any order")
	}
}

func BenchmarkHomeOfManyRules(b *testing.B) {
	shown := make([]Shown, 2000)
	connections := make([]called, len(shown))
	of := Rows{Tags: map[string][]string{}, Marks: map[string]Marks{}}
	for i := range shown {
		id := fmt.Sprint("c", i)
		shown[i] = Shown{Connection: id, Name: fmt.Sprint("prod-", i%1500), Description: fmt.Sprint("EKS · ", i%7), Platform: "EKS", Region: fmt.Sprint("region-", i%20), Source: fmt.Sprint("/home/a/", i, "/config"), Connected: i%2 == 0}
		connections[i] = called{id: id, name: shown[i].Name}
		of.Tags[id] = []string{"team", fmt.Sprint("t", i%50)}
	}
	for i := range 200 {
		of.Folders = append(of.Folders, KeptFolder{Group: Group{Alias: strconv.Itoa(i), Name: Field[string]{Set: true, Value: "f"}, Rule: Field[[]Test]{Set: true, Value: []Test{
			{Key: keyTag, Op: opContains, Values: []string{fmt.Sprint("t", i%50)}}, {Key: keyRegion, Op: opContains, Values: []string{"region"}}, {Key: "name", Op: opContains, Values: []string{"prod"}},
		}}}})
	}
	k := &known{apps: map[string]app{"acme": {listed: true, connections: connections}}, laid: map[string]laid{"acme": {Rows: of, ruled: true}}}
	for b.Loop() {
		homeOf(emptyDocument(), k, nil, func(string) []Shown { return shown }, time.Now())
	}
}
