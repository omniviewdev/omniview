package graphhistorytest

import (
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

func sentenceStatementCrossesLinksWhenAsked(t T, harness Harness) {
	k := start(t, harness)
	far := k.otherEnvironment()
	referrers, holders := k.pop(typeReferrers), graphhistory.Population{Environment: far, Type: typeHolders, Scope: ""}
	allow := []graphhistory.Population{referrers, holders}
	h0 := ref(holders, nameH0)
	// r-0 declares that it uses h-0, and holds the value that h-0 holds, which a rule reads as the same: the statement finds the one relationship that r-0
	// declared and, when it is asked to, the one that the key made.
	declared := keyed("", nameR0, "1", referring(kindID, valueV1))
	declared.Edges, declared.EdgeOrigins = []graphhistory.Edge{edgeTo(h0, relUses, graphhistory.SenseForward)}, []string{kitOrigin}
	k.list(referrers, declared)
	k.list(holders, keyed("", nameH0, "1", held(kindID, valueV1)))
	k.settle()
	const text = "MATCH (r:referrers)-[x:uses]->(h:holders) RETURN r.name, x, h.name"
	read := func(rule graphhistory.KeyLinkRule, links bool) document {
		t.Helper()
		k.rules(rule)
		result, err := k.b.Statement(k.ctx, graphhistory.StatementQuery{Text: text, Params: nil, At: "", Links: links, Weak: true, Explain: false, MaxRows: 0, Allow: allow})
		k.must("Statement", err)
		if validation := result.ValidateWithin(allow); validation != nil {
			t.Errorf("a statement that crosses links broke the rules of the seam: %v", validation)
		}
		return k.read(result)
	}
	forward := ruleFor(kindID, graphhistory.SenseForward, graphhistory.KeyStrong)

	// A statement that is not asked to cross links finds the relationship that was declared, and none that keys made.
	if doc := read(forward, false); len(doc.Rows) != 1 || len(doc.Graph.Edges) != 1 || doc.Graph.Edges[0].Via != nil {
		t.Errorf("a statement that was not asked to cross links found %d rows and %d relationships, and not the one that r-0 declared: %+v", len(doc.Rows), len(doc.Graph.Edges), doc.Graph.Edges)
	}

	// Asked to, it finds both, the one that a key made held by the resource that refers, with what joined its ends. The one that was declared says none.
	wantOneMadeAndOneDeclared(t, read(forward, true), forward)

	// The relationship that a key made reads in the sense of its rule: the envelope says the sense, and its inverse is true for the inverse sense alone.
	for _, want := range []struct {
		sense   graphhistory.Sense
		inverse bool
	}{
		{graphhistory.SenseForward, false}, {graphhistory.SenseInverse, true}, {graphhistory.SenseSymmetric, false},
	} {
		wantSenseOfTheLinkMade(t, read(ruleFor(kindID, want.sense, graphhistory.KeyWeak), true), want.sense, want.inverse)
	}
}

// wantOneMadeAndOneDeclared says that the answer holds the two relationships that join r-0 to h-0: the one that a key made by the rule, with what joined its ends, and the
// one that r-0 declared, which says none.
func wantOneMadeAndOneDeclared(t T, doc document, rule graphhistory.KeyLinkRule) {
	t.Helper()
	if len(doc.Rows) != 2 || len(doc.Graph.Edges) != 2 {
		t.Errorf("a statement that was asked to cross links found %d rows and %d relationships, and not the two that join r-0 to h-0: %+v", len(doc.Rows), len(doc.Graph.Edges), doc.Graph.Edges)
		return
	}
	var made, declared int
	for _, edge := range doc.Graph.Edges {
		if edge.SrcRef["name"] != nameR0 || edge.DstRef["name"] != nameH0 || edge.Type != relUses {
			t.Errorf("a relationship of a statement that crosses links does not run from r-0 to h-0 as uses: %+v", edge)
		}
		switch {
		case edge.Via == nil:
			declared++
		case *edge.Via == documentVia{Kind: kindID, Value: valueV1, Rule: rule.Name, Strength: string(rule.Strength), With: nil}:
			made++
		default:
			t.Errorf("a relationship that a key made says it was joined by %+v, and not by the key and the rule that made it", *edge.Via)
		}
	}
	if made != 1 || declared != 1 {
		t.Errorf("a statement that crosses links found %d relationships that a key made and %d that were declared, and not one of each", made, declared)
	}
}

// wantSenseOfTheLinkMade says that the relationship that a key made says the sense of its rule, and a strength that is the weak one.
func wantSenseOfTheLinkMade(t T, doc document, sense graphhistory.Sense, inverse bool) {
	t.Helper()
	for _, edge := range doc.Graph.Edges {
		if edge.Via == nil {
			continue
		}
		if edge.Sense != string(sense) || edge.Inverse != inverse || edge.Via.Strength != string(graphhistory.KeyWeak) {
			t.Errorf("a relationship that a %s weak rule made says the sense %q, inverse %t, and the strength %q", sense, edge.Sense, edge.Inverse, edge.Via.Strength)
		}
	}
}
