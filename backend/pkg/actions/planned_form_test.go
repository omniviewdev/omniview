package actions

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func numberValue(n string) resourcev2.Value { return resourcev2.Value{Kind: "int64", Int: n} }

func listValue(entries ...resourcev2.Value) resourcev2.Value {
	return resourcev2.Value{Kind: "list", List: entries}
}

// limited gives each Node limits, one budget and a token that the host's rule covers.
func limited(r *plannedRig, id, cpu string, budgets ...resourcev2.Value) {
	r.store.change(id, func(o *heldObject) {
		o.body = mapValue(map[string]resourcev2.Value{"spec": mapValue(map[string]resourcev2.Value{
			"cpu": numberValue(cpu), "memory": textValue("64Gi"), "paused": {Kind: "bool", Bool: true},
			"budgets": listValue(budgets...), "token": textValue("hunter2"), "limits": mapValue(map[string]resourcev2.Value{}),
		})})
	})
}

func budget(nodes string) resourcev2.Value {
	return mapValue(map[string]resourcev2.Value{"nodes": textValue(nodes)})
}

// form asks what stands for a form whose parameters name the paths.
func (r *plannedRig) form(ctx context.Context, t *testing.T, ids ...string) (map[string]resourcev2.Value, error) {
	t.Helper()
	request := r.request("drain", borrowedRoute1)
	descriptor := r.descriptor(t, "drain").Clone()
	properties := map[string]sdkaction.SchemaProperty{"note": {Type: sdkaction.SchemaString}}
	for name, field := range map[string]struct {
		typ  sdkaction.SchemaType
		path string
	}{
		"cpu": {sdkaction.SchemaString, "/spec/cpu"}, "cpus": {sdkaction.SchemaInteger, "/spec/cpu"},
		"memory": {sdkaction.SchemaString, "/spec/memory"}, "count": {sdkaction.SchemaInteger, "/spec/memory"},
		"paused": {sdkaction.SchemaBoolean, "/spec/paused"}, "nodes": {sdkaction.SchemaString, "/spec/budgets/0/nodes"},
		"gpu": {sdkaction.SchemaString, "/spec/limits/gpu"}, "token": {sdkaction.SchemaString, "/spec/token"},
		"whole": {sdkaction.SchemaString, "/spec/limits"},
	} {
		properties[name] = sdkaction.SchemaProperty{Type: field.typ, Path: field.path}
	}
	descriptor.ParamsSchema = &sdkaction.Schema{Properties: properties}
	request.ExpectedDescriptor = &descriptor
	for _, id := range ids {
		request.Chosen = append(request.Chosen, r.store.reference(id))
	}
	value, err := r.hub.PlannedForm(ctx, borrowConsumer, request, r.store.prepare)
	if err != nil {
		return nil, err
	}
	return value.Map["fields"].Map, nil
}

func current(value resourcev2.Value) resourcev2.Value {
	return mapValue(map[string]resourcev2.Value{"current": value})
}

func stands(why string) resourcev2.Value {
	return mapValue(map[string]resourcev2.Value{"stands": textValue(why)})
}

func TestAPlannedFormOpensWithWhatStandsInTheChosenObjects(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectMany, "a", "b")
	r.store.secret = [][]string{{"spec", "token"}}
	limited(r, "a", "96", budget("10%"))
	fields, err := r.form(r.windows.caller(1), t, "a")
	require.NoError(t, err)
	require.Equal(t, map[string]resourcev2.Value{
		"cpu": current(textValue("96")), "cpus": current(numberValue("96")), "memory": current(textValue("64Gi")),
		"count": stands("unknown"), "paused": current(resourcev2.Value{Kind: "bool", Bool: true}),
		"nodes": current(textValue("10%")), "gpu": stands("unset"), "token": stands("unknown"), "whole": stands("unknown"),
	}, fields)
	require.Zero(t, r.planner.calls(), "a plugin was asked about a form")

	// Several say only what all of them say, and of two budgets none is the one.
	limited(r, "b", "8", budget("10%"), budget("0"))
	fields, err = r.form(r.windows.caller(1), t, "a", "b")
	require.NoError(t, err)
	require.Equal(t, stands("differs"), fields["cpu"])
	require.Equal(t, current(textValue("64Gi")), fields["memory"])
	require.Equal(t, stands("unknown"), fields["nodes"])
	require.Equal(t, stands("unset"), fields["gpu"])
}

func TestAPlannedFormNeverGuessesWhatItCannotRead(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectMany, "a", "b")
	limited(r, "a", "96")
	limited(r, "b", "96")
	// One of them is gone: nothing is said to be the same in all.
	r.store.mu.Lock()
	r.store.objects["b"].incarnation = "uid-later"
	r.store.mu.Unlock()
	for _, ids := range [][]string{{"a", "b"}, {"b", "a"}, {"b"}} {
		fields, err := r.form(r.windows.caller(1), t, ids...)
		require.NoError(t, err)
		require.Equal(t, stands("unknown"), fields["cpu"], ids)
		require.Equal(t, stands("unknown"), fields["gpu"], ids)
	}
	// A type that is not lent, and one whose values may only be written, show nothing.
	r.refused.Store(true)
	fields, err := r.form(r.windows.caller(1), t, "a")
	require.NoError(t, err)
	require.Equal(t, stands("unknown"), fields["cpu"])
	r.refused.Store(false)
	r.store.writeOnly = true
	fields, err = r.form(r.windows.caller(1), t, "a")
	require.NoError(t, err)
	require.Equal(t, stands("unknown"), fields["cpu"])

	// A plugin reads no object by this.
	_, err = r.form(context.Background(), t, "a")
	require.Error(t, err)
}

func TestTheWindowReadsAPlannedFormByItsLane(t *testing.T) {
	r := newStopRig(t, "a")
	descriptor := r.descriptor(t, "drain").Clone()
	descriptor.ParamsSchema = &sdkaction.Schema{Properties: map[string]sdkaction.SchemaProperty{
		"name": {Type: sdkaction.SchemaString, Path: "/metadata/name"},
	}}
	encoded, err := json.Marshal(map[string]any{
		"route": resourcev2.AccessRoute{Connection: borrowedRoute1}, "action": "drain", "input": new(r.request("drain", borrowedRoute1).Input),
		"chosen": []resourcev2.ResourceReference{r.store.reference("a")}, "expectedDescriptor": &descriptor,
	})
	require.NoError(t, err)
	result, err := r.service.Run(r.windows.caller(1), borrowConsumer, lanePlanForm, string(encoded))
	require.NoError(t, err)
	require.Equal(t, current(textValue("a")), result.Value.Map["fields"].Map["name"])
	require.Zero(t, r.planner.calls())
}

func TestAPlannedFormDoesNotWaitForAReadThatDoesNotAnswer(t *testing.T) {
	r := newPlannedRig(t, sdkaction.SelectMany, "a", "b", "c")
	for _, id := range []string{"a", "b", "c"} {
		limited(r, id, "96")
	}
	r.store.stall = "b"
	began := time.Now()
	fields, err := r.form(r.windows.caller(1), t, "a", "b", "c")
	require.NoError(t, err)
	require.Less(t, time.Since(began), 2*formDeadline)
	require.Equal(t, stands("unknown"), fields["cpu"])
}
