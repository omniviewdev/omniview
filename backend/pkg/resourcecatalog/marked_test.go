package resourcecatalog

import (
	"context"
	"strconv"
	"strings"
	"testing"
)

func TestMarkedReadsEveryRuleThatReachesAValue(t *testing.T) {
	// The shape of a virtual service: list items whose branches are alternatives, one of which holds bytes.
	schema := dialectSchema(t, d2020, `{"type":"object","properties":{"http":{"type":"array","items":{"type":"object","oneOf":[{"type":"object","properties":{"body":{"type":"string","format":"byte"}}},{"type":"object","properties":{"uri":{"type":"string"}}}],"properties":{"name":{"type":"string"}}}},"template":{"type":"object","x-kubernetes-embedded-resource":true,"properties":{"kind":{"type":"string"}}},"labels":{"type":"object","additionalProperties":{"type":"string"},"patternProperties":{"^x-":{"type":"string","format":"password"}}}}}`, "")
	for path, marked := range map[string]bool{
		"http/0/name": false, "http/0/uri": false, "http/0/body": true,
		"template": false, "template/kind": true, "template/data": true,
		"labels/app": false, "labels/x-key": true,
	} {
		if got := schema.Marked(context.Background(), strings.Split(path, "/")); got != marked {
			t.Errorf("%s: marked %v, want %v", path, got, marked)
		}
	}
}

func TestAWalkPastItsBudgetIsMarked(t *testing.T) {
	// Each definition is eight of the next, so that the schemas of one value are more than a walk may visit.
	var definitions []string
	for level := range 600 {
		branches := make([]string, 8)
		for i := range branches {
			branches[i] = `{"type":"object","title":"` + strconv.Itoa(level) + "-" + strconv.Itoa(i) + `"}`
		}
		branches[0] = `{"$ref":"#/definitions/d` + strconv.Itoa(level+1) + `"}`
		definitions = append(definitions, `"d`+strconv.Itoa(level)+`":{"allOf":[`+strings.Join(branches, ",")+`]}`)
	}
	definitions = append(definitions, `"d600":{"type":"object","properties":{"name":{"type":"string"}}}`)
	schema := dialectSchema(t, d2020, `{"$ref":"#/definitions/d0","definitions":{`+strings.Join(definitions, ",")+`}}`, "")
	if !schema.Marked(context.Background(), []string{"name"}) {
		t.Fatal("a walk that was cut short says the value is unmarked")
	}
}
