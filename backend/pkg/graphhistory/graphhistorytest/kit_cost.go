package graphhistorytest

import (
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// costOf explains a statement, and returns the cost of its plan.
func (k *kit) costOf(allow []graphhistory.Population, text string, maxRows int) graphhistory.StatementCost {
	k.t.Helper()
	result, err := k.b.Statement(k.ctx, graphhistory.StatementQuery{Text: text, Params: k.params(), At: "", Links: false, Explain: true, MaxRows: maxRows, Allow: allow})
	k.must("Statement (explain)", err)
	return result.Cost
}

// runCost runs a statement, and returns the cost that the answer says and the rows it holds.
func (k *kit) runCost(allow []graphhistory.Population, text string, maxRows int) (graphhistory.StatementCost, int) {
	k.t.Helper()
	result, err := k.statement(allow, text, maxRows)
	k.must("Statement", err)
	return result.Cost, len(k.read(result).Rows)
}

func sentenceStatementCost(t T, harness Harness) {
	k := start(t, harness)
	allow := k.statementWorld()
	const (
		plain  = "MATCH (w:widgets {env: $env}) RETURN w.name ORDER BY w.name"
		hop    = "MATCH (g:gadgets {env: $env})-[r]->(w) RETURN g.name, r, w.name"
		named  = "MATCH (w:widgets {env: $env, name: 'w-1'}) RETURN w"
		limits = "MATCH (w:widgets {env: $env}) RETURN w.name LIMIT 1"
	)
	cost := k.costOf(allow, plain, 0)
	if cost.Rounds < 1 || cost.Operations < 1 || cost.Anchors < 1 || cost.Rows < 1 {
		t.Errorf("the plan of a statement says it costs %+v, which is less than a read of the history costs", cost)
	}

	// A plan costs the same whether it is explained or run, and a run returns no more rows than its cost says.
	ran, rows := k.runCost(allow, plain, 0)
	if ran != cost || rows > ran.Rows || rows == 0 {
		t.Errorf("a run says it costs %+v and returned %d rows, and its plan says %+v", ran, rows, cost)
	}

	// A relationship is one more round and one more read; a start that is named is one resource; a limit lowers the rows, and so does the request.
	hopped := k.costOf(allow, hop, 0)
	if hopped.Rounds <= cost.Rounds || hopped.Operations <= cost.Operations {
		t.Errorf("a pattern with a relationship costs %+v, which is not more than a pattern with none, %+v", hopped, cost)
	}
	if one := k.costOf(allow, named, 0); one.Anchors != 1 || one.Anchors >= cost.Anchors {
		t.Errorf("a statement that names the resource it starts from has %d anchors, and one that does not has %d", one.Anchors, cost.Anchors)
	}
	if limited := k.costOf(allow, limits, 0); limited.Rows != 1 {
		t.Errorf("a statement that limits itself to one row may return %d", limited.Rows)
	}
	if bounded := k.costOf(allow, plain, pageOfTwo); bounded.Rows != pageOfTwo {
		t.Errorf("a request that bounds the rows to 2 allows %d", bounded.Rows)
	}
	if both := k.costOf(allow, "MATCH (w:widgets {env: $env}) RETURN w.name LIMIT 5", pageOfTwo); both.Rows != pageOfTwo {
		t.Errorf("a statement that limits itself to 5 rows, in a request that bounds them to 2, allows %d", both.Rows)
	}

	// The cost is of the plan, which the text and the bounds make: more history does not change it.
	widgets := k.pop(typeWidgets)
	for i := range widgetsRecorded * labelledResources {
		k.give(widgets, []graphhistory.Upsert{upsert("", "extra-"+strconv.Itoa(i), "1")})
	}
	k.settle()
	if grown := k.costOf(allow, plain, 0); grown != cost {
		t.Errorf("the plan of a statement costs %+v when the history holds more, and cost %+v when it held less", grown, cost)
	}
	if ranAgain, _ := k.runCost(allow, plain, 0); ranAgain != cost {
		t.Errorf("a run costs %+v when the history holds more, and cost %+v when it held less", ranAgain, cost)
	}
}
