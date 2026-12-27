package actions

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/backend/pkg/access"
)

func TestPlanLinesAreSaidAsAPersonReadsThem(t *testing.T) {
	t.Parallel()

	rows := []access.Change{
		{Path: "/metadata/annotations/karpenter.sh~1do-not-disrupt", Op: "remove", Before: `"true"`},
		{Path: "/metadata/labels/team", Op: "replace", Before: `"removed"`, After: `"a b"`},
		{Path: "/metadata/annotations/x: true -> removed", Op: "add", After: `"1"`},
		{Path: "/spec/replicas", Op: "replace", Before: "3", After: "0"},
		{Path: "/spec/template/spec/containers/0/image", Op: "replace", Before: `"a"`, After: `"b"`},
		{Path: "/data/app.properties", Op: "replace", After: `"c"`},
		{Path: "/spec/a/limits/cpu", Op: "add", After: `"1"`},
		{Path: "/spec/b/limits/cpu", Op: "add", After: `"2"`},
	}
	namePlanned(rows)

	assert.Equal(t, "annotation karpenter.sh/do-not-disrupt: true -> removed\n"+
		`label team: "removed" -> "a b"`+"\n"+
		`annotation "x: true -\u003e removed": nothing -> 1`+"\n"+
		"spec.replicas: 3 -> 0\n"+
		`spec.template.spec.containers.0.image: "a" -> "b"`+"\n"+
		`data["app.properties"]: not shown -> "c"`+"\n"+
		`spec.a.limits.cpu: nothing -> "1"`+"\n"+
		`spec.b.limits.cpu: nothing -> "2"`+"\n", plannedLines(rows))
}

// Each pair ends alike and is not the same field: a line alone says which.
func TestALineOfAPlanSaysWhichFieldItIs(t *testing.T) {
	t.Parallel()

	name := func(path string) string {
		rows := []access.Change{{Path: path, Op: "replace"}}
		namePlanned(rows)
		return rows[0].Name
	}
	for _, pair := range [][2]string{
		{"/spec/values/ingress/enabled", "/spec/values/grafana/ingress/enabled"},
		{"/spec/hostPID", "/spec/template/spec/hostPID"},
		{"/metadata/annotations/x", "/spec/template/metadata/annotations/x"},
	} {
		assert.NotEqual(t, name(pair[0]), name(pair[1]))
	}
	assert.Equal(t, "spec.template.spec.hostPID", name("/spec/template/spec/hostPID"))
}
