package graphhistory_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The host and the window read the envelope with parsers that disagree about a member named twice, or in two spellings. An envelope
// that does either, in an object the host reads, is refused: what the host checked against the allow list must be what the window draws.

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
