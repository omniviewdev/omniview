package graphhistory_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The host and the window read the envelope with parsers that disagree about a member named twice, or in two spellings. An envelope
// that does either, in an object the host reads, is refused: what the host checked against the allow list must be what the window draws.
//
// The names of the members of an envelope are exact: the host decodes the envelope with encoding/json, which matches a name to a field of the host without regard to case and
// by Unicode folding, and the window reads a name exactly.

func TestAStatementAnswerThatNamesAMemberTwiceOrInTwoSpellingsIsRefused(t *testing.T) {
	allow := []graphhistory.Population{{Environment: "environment-1", Type: "pods", Scope: "namespace=shop"}}
	const (
		allowed   = `{"env":"environment-1","kind":"pods","scope":"namespace=shop","name":"web-1"}`
		forbidden = `{"env":"environment-1","kind":"secrets","scope":"namespace=shop","name":"key"}`
	)
	envelope := func(members string) json.RawMessage {
		return json.RawMessage(`{"version":1,"columns":[],"rows":[],` + members + `}`)
	}
	damaged := map[string]string{
		"a graph in two spellings, the forbidden node in one and an empty graph in the other": `"graph":{"nodes":[{"ref":` + forbidden + `}],"edges":[]},"GRAPH":{"nodes":[],"edges":[]},"meta":{}`,
		"a graph named twice":                                     `"graph":{"nodes":[{"ref":` + forbidden + `}],"edges":[]},"graph":{"nodes":[{"ref":` + allowed + `}],"edges":[]},"meta":{}`,
		"a list of nodes in two spellings":                        `"graph":{"nodes":[{"ref":` + allowed + `}],"Nodes":[{"ref":` + forbidden + `}],"edges":[]},"meta":{}`,
		"a reference in two spellings":                            `"graph":{"nodes":[{"ref":` + allowed + `,"REF":` + forbidden + `}],"edges":[]},"meta":{}`,
		"a member of a reference in two spellings":                `"graph":{"nodes":[{"ref":{"env":"environment-1","kind":"pods","scope":"namespace=shop","name":"web-1","NAME":"key"}}],"edges":[]},"meta":{}`,
		"the end of a relationship in two spellings":              `"graph":{"nodes":[],"edges":[{"src_ref":` + allowed + `,"SRC_REF":` + forbidden + `,"dst_ref":` + allowed + `}]},"meta":{}`,
		"the populations that were not observed in two spellings": `"graph":{"nodes":[],"edges":[]},"meta":{"unobserved":[],"UNOBSERVED":[` + forbidden + `]}`,
		"a meta named twice":                                      `"graph":{"nodes":[],"edges":[]},"meta":{},"meta":{"unobserved":[` + forbidden + `]}`,
	}
	for name, members := range damaged {
		t.Run(name, func(t *testing.T) {
			result := graphhistory.StatementResult{EnvelopeVersion: graphhistory.StatementEnvelopeVersion, Envelope: envelope(members)}

			require.ErrorIs(t, result.ValidateWithin(allow), graphhistory.ErrStatementAnswer)
			require.ErrorIs(t, result.Validate(), graphhistory.ErrStatementAnswer, "the rule of the seam holds without a list too")
		})
	}

	// The same envelope that names each member once is read as it always was, and a label's key may differ from another's by case:
	// the labels are data, which the window reads as a map and the host never matches by name.
	clean := graphhistory.StatementResult{EnvelopeVersion: graphhistory.StatementEnvelopeVersion,
		Envelope: envelope(`"graph":{"nodes":[{"ref":` + allowed + `,"labels":{"App":"a","app":"b"}}],"edges":[]},"meta":{"unobserved":[]}`)}
	require.NoError(t, clean.ValidateWithin(allow))
}

// answerWith is the answer to a statement that holds the envelope.
func answerWith(envelope string) graphhistory.StatementResult {
	return graphhistory.StatementResult{EnvelopeVersion: graphhistory.StatementEnvelopeVersion, Envelope: json.RawMessage(envelope)}
}

// A member whose name is one that the host reads in another case is refused, wherever it stands and however it is written: the capital of a letter, the long s that folds to an s,
// the sign of the kelvin that folds to a k, an escape for either. Each answer is an answer when the member is named as the seam writes it.
func TestAnEnvelopeThatSpellsAMemberTheHostReadsInAnotherCaseIsRefused(t *testing.T) {
	allow := []graphhistory.Population{{Environment: "environment-1", Type: "pods", Scope: "namespace=shop"}}
	const (
		ref     = `{"env":"environment-1","kind":"pods","scope":"namespace=shop","name":"web-1"}`
		instant = `"2026-11-17T02:14:00.000000Z"`
		via     = `{"kind":"k","value":"v","rule":"r","strength":"strong"`
	)
	// whole is an answer of the members it is given, which hold the name that a test spells in the place of MEMBER, and none of the members that it leaves out.
	whole := func(members ...string) func(string) string {
		return func(member string) string {
			return strings.ReplaceAll(`{"version":1,`+strings.Join(members, ",")+`}`, "MEMBER", member)
		}
	}
	const (
		columns = `"columns":[]`
		rows    = `"rows":[]`
		graph   = `"graph":{"nodes":[],"edges":[]}`
		meta    = `"meta":{}`
	)
	graphNamed := whole(columns, rows, `"MEMBER":{"nodes":[{"ref":`+ref+`}],"edges":[]}`, meta)
	edgesNamed := whole(columns, rows, `"graph":{"nodes":[],"MEMBER":[{"src_ref":`+ref+`,"dst_ref":`+ref+`}]}`, meta)
	instantNamed := whole(columns, rows, `"graph":{"nodes":[{"ref":`+ref+`,"valid_from":`+instant+`,"MEMBER":`+instant+`}],"edges":[]}`, meta)
	viaNamed := whole(columns, rows, `"graph":{"nodes":[],"edges":[{"sense":"forward","via":`+via+`,"MEMBER":"x"},"src_ref":`+ref+`,"dst_ref":`+ref+`}]}`, meta)
	for _, test := range []struct {
		name     string
		document func(member string) string
		// member is a spelling that the host reads as a name that it reads, and fine is one that it does not.
		member, fine string
	}{
		{`a graph spelt "Graph"`, graphNamed, "Graph", "graph"},
		{`a graph spelt "GRAPH"`, graphNamed, "GRAPH", "graph"},
		{`a graph spelt with the escape of a capital`, graphNamed, `\u0047raph`, `\u0067raph`},
		{`the edges of a graph spelt with a long s`, edgesNamed, "edge\u017f", "edges"},
		{`the edges of a graph spelt with the escape of a long s`, edgesNamed, `edge\u017f`, "edges"},
		{`an instant spelt "VALID_TO"`, instantNamed, "VALID_TO", "valid_to"},
		{`a second "KIND" in a via`, viaNamed, "KIND", "scope"},
		{`a second "kind" in a via spelt with the sign of the kelvin`, viaNamed, "\u212aind", "scope"},
		{`a second "kind" in a via spelt with the escape of the sign of the kelvin`, viaNamed, `\u212aind`, "scope"},
		{`the second key of a via`, whole(columns, rows, `"graph":{"nodes":[],"edges":[{"sense":"forward","via":{"kind":"k","value":"v","rule":"r","strength":"strong","with":{"kind":"k2","value":"v2","MEMBER":"x"}},"src_ref":`+ref+`,"dst_ref":`+ref+`}]}`, meta), "KIND", "extra"},
		{`the name of a column`, whole(`"columns":[{"name":"n","type":"node","MEMBER":"x"}]`, rows, graph, meta), "NAME", "alias"},
		{`the populations that are not observed`, whole(columns, rows, graph, `"meta":{"MEMBER":[]}`), "Unobserved", "unobserved"},
		{`a member of a reference`, whole(columns, rows, `"graph":{"nodes":[{"ref":{"env":"environment-1","kind":"pods","scope":"namespace=shop","name":"web-1","MEMBER":"x"}}],"edges":[]}`, meta), "ENV", "extra"},
		{`the version`, whole(columns, rows, graph, meta, `"MEMBER":1`), "Version", "level"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fine := answerWith(test.document(test.fine))
			require.NoError(t, fine.ValidateWithin(allow), "the answer that names the member as the seam writes it")
			require.NoError(t, fine.Validate())

			damaged := answerWith(test.document(test.member))

			require.ErrorIs(t, damaged.ValidateWithin(allow), graphhistory.ErrStatementAnswer)
			require.ErrorIs(t, damaged.Validate(), graphhistory.ErrStatementAnswer, "the rule of the seam holds without a list too")
		})
	}
}

// spellings are other ways to spell a name that the host reads as it: in capitals, with a capital for its first or its last letter, with the escape of a capital, and, for a name
// with an s or a k, with the letters outside ASCII that fold to them, as they are and as an escape writes them.
func spellings(name string) []string {
	spelt := []string{
		strings.ToUpper(name), strings.ToUpper(name[:1]) + name[1:], name[:len(name)-1] + strings.ToUpper(name[len(name)-1:]),
		fmt.Sprintf(`\u%04x`, unicode.ToUpper(rune(name[0]))) + name[1:],
	}
	for _, letter := range [...]struct{ ascii, folded, escaped string }{{"s", "\u017f", `\u017f`}, {"k", "\u212a", `\u212a`}} {
		if strings.Contains(name, letter.ascii) {
			spelt = append(spelt, strings.ReplaceAll(name, letter.ascii, letter.folded), strings.ReplaceAll(name, letter.ascii, letter.escaped),
				strings.Replace(name, letter.ascii, letter.folded, 1))
		}
	}
	return spelt
}

// respell names the member of a document that stands nth, counting from zero among those with the name, as spelling says, and reports whether the document has one.
func respell(document, name string, nth int, spelling string) (string, bool) {
	needle := `"` + name + `":`
	at := -len(needle)
	for range nth + 1 {
		next := strings.Index(document[at+len(needle):], needle)
		if next < 0 {
			return "", false
		}
		at += len(needle) + next
	}
	return document[:at] + `"` + spelling + `":` + document[at+len(needle):], true
}

// everyMember is an answer that holds every member that the host reads, in every place that it reads it.
func everyMember() string {
	const (
		ref = `{"env":"environment-1","kind":"pods","scope":"namespace=shop","name":"web-1"}`
		at  = `"2026-11-17T02:14:00.000000Z"`
	)
	instants := `"valid_from":` + at + `,"valid_to":` + at + `,"valid_from_gap":` + at + `,"valid_to_gap":` + at
	return `{"version":1,"columns":[{"name":"n","type":"node"}],"rows":[],"graph":{` +
		`"nodes":[{"ref":` + ref + `,"labels":{"app":"web"},"withheld_labels":["secret"],` + instants + `}],` +
		`"edges":[{"label":"owns","inverse":false,"sense":"forward","via":{"kind":"k","value":"v","rule":"r","strength":"strong","with":{"kind":"k2","value":"v2"}},` +
		`"src_ref":` + ref + `,"dst_ref":` + ref + `,` + instants + `}]},` +
		`"meta":{"unobserved":[{"env":"environment-1","kind":"pods","scope":"namespace=shop","name":""}],"notices":[]}}`
}

// Every name that the host reads is held exact where it is read, whichever object it stands in: the answer that holds them all is refused when any one of them is spelt in another
// case, in each of the places it stands, and is read when one is written with an escape that spells it as the seam does.
func TestEveryMemberTheHostReadsIsHeldToItsSpellingWhereverItStands(t *testing.T) {
	allow := []graphhistory.Population{{Environment: "environment-1", Type: "pods", Scope: "namespace=shop"}}
	require.NoError(t, answerWith(everyMember()).ValidateWithin(allow), "the answer that names every member as the seam writes it")
	names := make(map[string]bool)
	for _, object := range [...]graphhistory.EnvelopeObject{
		graphhistory.EnvelopeRoot, graphhistory.EnvelopeColumn, graphhistory.EnvelopeGraph, graphhistory.EnvelopeMeta,
		graphhistory.EnvelopeNode, graphhistory.EnvelopeEdge, graphhistory.EnvelopeRef, graphhistory.EnvelopeVia, graphhistory.EnvelopeKey,
	} {
		for _, name := range graphhistory.ReadNames(object) {
			names[name] = true
		}
	}
	require.Greater(t, len(names), 25, "the names of every object are held here")
	for name := range names {
		places := 0
		for nth := 0; ; nth++ {
			escaped, found := respell(everyMember(), name, nth, fmt.Sprintf(`\u%04x`, name[0])+name[1:])
			if !found {
				break
			}
			places++
			require.NoError(t, answerWith(escaped).ValidateWithin(allow), "%q written with the escape of its first letter, in place %d, is the name", name, nth)
			for _, spelling := range spellings(name) {
				damaged, _ := respell(everyMember(), name, nth, spelling)

				require.ErrorIs(t, answerWith(damaged).ValidateWithin(allow), graphhistory.ErrStatementAnswer, "%q spelt %q, in place %d", name, spelling, nth)
				require.ErrorIs(t, answerWith(damaged).Validate(), graphhistory.ErrStatementAnswer, "%q spelt %q, in place %d, without a list", name, spelling, nth)
			}
		}
		require.NotZero(t, places, "the answer that holds every member holds %q", name)
	}
}
