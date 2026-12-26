package actions

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestTheQuestionNamesTheParametersThatTheActionDeclares(t *testing.T) {
	text := func(value string) resourcev2.Value { return resourcev2.Value{Kind: "string", String: value} }
	ask := func(template string, given map[string]resourcev2.Value) (access.Confirmation, error) {
		f := newRegistryFixture(t, 1, 1)
		requireActionConsent(f, false, sdkaction.EffectWrite)
		descriptor := f.list[0]
		descriptor.ParamsSchema = &sdkaction.Schema{
			Required: []string{"thing", "place", "count"},
			Properties: map[string]sdkaction.SchemaProperty{
				"thing": {Type: "string"}, "place": {Type: "string"}, "count": {Type: "integer"}, "extra": {Type: "string"},
			},
		}
		descriptor.Confirmation.Title = template
		request := pipelineGuardRequest(f)
		request.ExpectedDescriptor, request.Input = &descriptor, resourcev2.Value{Kind: "map", Map: given}
		require.NoError(t, sdkaction.ValidateCatalog([]sdkaction.Descriptor{descriptor}))
		action := preparedAction{Request: request, Type: f.catalog.Resource.Types[0]}
		action.source = f.source(t.Context())
		return actionConfirmation(&action, TargetOfRequest("alpha", request).Invocation(request.Action), 1)
	}
	given := map[string]resourcev2.Value{"thing": text("shop 1.3.0"), "place": text("default/shop"), "count": {Kind: "int64", Int: "2"}, "extra": text("x")}
	const template = "Make {params.thing} as {params.place}?"
	parts := func(thing string) []access.TitlePart {
		return []access.TitlePart{
			{Text: "Make "}, {Text: thing, Value: true, Name: "thing"}, {Text: " as "}, {Text: "default/shop", Value: true, Name: "place"}, {Text: "?"},
		}
	}

	question, err := ask(template, given)
	require.NoError(t, err)
	require.Equal(t, "Make shop 1.3.0 as default/shop?", question.Title)
	require.Equal(t, parts("shop 1.3.0"), question.TitleParts)

	// Whatever a value holds, it is one part and is not read again.
	for _, value := range []string{"shopʺ as ʺdev", "a” as “b\u202e{params.place}{name}", "  a  b ", strings.Repeat("é", 500)} {
		given["thing"] = text(value)
		question, err = ask(template, given)
		require.NoError(t, err)
		require.Equal(t, parts(value), question.TitleParts, "the whole value goes to the window")
		require.LessOrEqual(t, utf8.RuneCountInString(question.Title), titleValueRunes+len("Make  as default/shop?"))
		require.True(t, strings.HasSuffix(question.Title, " as default/shop?"), "a long value never takes the place of the next")
	}
	given["thing"] = text("oci://" + strings.Repeat("r", 100) + "/shop 1.3.0")
	question, err = ask(template, given)
	require.NoError(t, err)
	require.Contains(t, question.Title, "/shop 1.3.0 as default/shop?", "a cut value keeps its end")

	given["thing"] = text("oci://person:hunter2hunter2@registry.example/shop")
	question, err = ask(template, given)
	require.NoError(t, err)
	require.NotContains(t, question.Title+question.TitleParts[1].Text, "hunter2")

	for name, tc := range map[string]struct {
		template string
		thing    *resourcev2.Value
	}{
		"missing": {template, nil}, "empty": {template, new(text(" "))}, "with no ink": {template, new(text("\u2800"))}, "of another kind": {template, &resourcev2.Value{Kind: "bool"}},
		"too long":     {template, new(text(strings.Repeat("a", maxTitleValueRunes+1)))},
		"not declared": {"Make {params.other}?", new(text("x"))}, "not required": {"Make {params.extra}?", new(text("x"))}, "not text": {"Make {params.count}?", new(text("x"))},
		"not closed": {"Make {params.thing?", new(text("x"))},
	} {
		t.Run(name, func(t *testing.T) {
			delete(given, "thing")
			if tc.thing != nil {
				given["thing"] = *tc.thing
			}
			_, refused := ask(tc.template, given)
			require.Error(t, refused)
		})
	}
}

// An action whose question cannot be asked as it is declared is not offered, and its author reads why. The others of its type are.
func TestAnActionWithABadTitleIsDroppedAlone(t *testing.T) {
	for title, admitted := range map[string]bool{
		"Sign in as {params.user}?": true, "Sign in with {params.password}?": false, "Sign in with {params.apiToken}?": false, "Sign in to {params.gone}?": false,
		"Sign in at {params.count}?": false, "Sign in for {params.extra}?": false, "Sign in as {params.user?": false,
	} {
		f := newRegistryFixture(t, 1, 3)
		requireActionConsent(f, false, sdkaction.EffectWrite)
		f.list[0], f.list[1] = f.list[1], f.list[0]
		bad := &f.list[1]
		bad.Confirmation.Title = title
		property := sdkaction.SchemaProperty{Type: "string"}
		bad.ParamsSchema = &sdkaction.Schema{
			Required:   []string{"user", "password", "apiToken", "count"},
			Properties: map[string]sdkaction.SchemaProperty{"user": property, "password": property, "apiToken": property, "extra": property, "count": {Type: "integer"}},
		}
		var logged []string
		registry := NewRegistry()
		registry.log = func(_ context.Context, _ logging.Level, message string, fields ...logging.Field) {
			logged = append(logged, fmt.Sprint(message, fields))
		}
		listed, err := registry.List(t.Context(), f.source(t.Context()), "alpha", resourcev2.AccessRoute{Connection: "conn-1"}, "type-0000")
		require.NoError(t, err, title)
		ids := make([]string, len(listed))
		for i := range listed {
			ids[i] = listed[i].ID
		}
		if admitted {
			require.Equal(t, []string{"action-0001", "action-0000", "action-0002"}, ids, title)
			require.Empty(t, logged)
			continue
		}
		require.Equal(t, []string{"action-0001", "action-0002"}, ids, title)
		require.Len(t, logged, 1)
		require.Contains(t, logged[0], "action-0000")
		require.Contains(t, logged[0], "confirmation title")
		require.Len(t, f.list, 3, "the list of the provider is not touched")
		require.Equal(t, "action-0000", f.list[1].ID)
	}
}

func TestATitleWithoutItsParametersIsNeverRaw(t *testing.T) {
	require.Equal(t, "Install", PlainQuestionTitle("Install {params.chart} as {params.release}?", "Add"))
	require.Equal(t, "Install", PlainQuestionTitle("Install “{params.chart}”?", "Add"))
	require.Equal(t, "Add", PlainQuestionTitle("{params.chart} is added.", "Add"))
	require.Equal(t, "Remove {name}?", PlainQuestionTitle("Remove {name}?", "Add"))

	f := newBulkTestFixture(t, 2, false, nil)
	descriptor := f.catalog.list[0].Clone()
	descriptor.Confirmation = &sdkaction.Confirmation{Title: "Move {name} to {params.place}?", Message: "", Label: "Move"}
	requests := f.input.Requests
	for i := range requests {
		requests[i].ExpectedDescriptor = &descriptor
	}
	question, err := bulkConfirmation(TargetOfRequest("alpha", requests[0]).Invocation("move"), Stamp{Generation: t.Context()}, "", "Widget", requests, nil)
	require.NoError(t, err)
	require.Equal(t, "Move", question.Title)
}
