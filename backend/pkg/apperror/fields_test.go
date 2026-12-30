package apperror

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func refusedInput(code string, fields map[string]string) error {
	return &resource.ResourceOperationError{Code: code, Message: "The input was not accepted.", Fields: fields}
}

// fieldsOf is what a boundary that asks for the map answers.
func fieldsOf(t *testing.T, err error) map[string]string {
	t.Helper()
	var problem *AppError
	require.ErrorAs(t, WithFields(err), &problem)
	return problem.Fields
}

// ForResource normalizes a failure for whoever it goes to, so it carries no map: a boundary that answers the person who gave the
// input asks for it.
func TestForResourceCarriesNoFieldMapUnasked(t *testing.T) {
	out := ForResource(refusedInput("INVALID_INPUT", map[string]string{"/name": "No."}), "request-1")

	require.Nil(t, out.Fields)
	require.NotContains(t, out.Error(), "fields")
	require.Nil(t, ForResource(WithFields(out), "request-2").Fields, "a problem that is normalized again has to be asked for again")
}

// A provider's field map reaches a problem that asks for it with each sentence cleaned as text for a person, through every wrapper
// and a second normalization.
func TestWithFieldsCarriesAFieldMapCleaned(t *testing.T) {
	cause := refusedInput("INVALID_INPUT", map[string]string{
		"/name":           "Use\x00 lower\n case.\u202e",
		"/a~1b/0":         "<b>Too long</b>",
		"/token":          "password=hunter2hunter2",
		"/long":           strings.Repeat("a ", 300),
		"/only-controls":  "\x1b[31m\x00",
		"/spec/copies/~0": "At most 5.",
	})

	public := ForResource(fmt.Errorf("operation: %w", cause), "request-1")
	var out *AppError
	require.ErrorAs(t, WithFields(public), &out)

	require.Nil(t, public.Fields, "the problem that was asked about is not changed")
	require.Equal(t, "INVALID_REQUEST", out.Code)
	require.Equal(t, "Use lower case.", out.Fields["/name"])
	require.Equal(t, "<b>Too long</b>", out.Fields["/a~1b/0"], "markup is text")
	require.Equal(t, "This value was not accepted.", out.Fields["/token"])
	require.Equal(t, "This value was not accepted.", out.Fields["/only-controls"])
	require.Equal(t, "At most 5.", out.Fields["/spec/copies/~0"])
	require.LessOrEqual(t, len([]rune(out.Fields["/long"])), 200)
	require.Len(t, out.Fields, 6)
	require.NotContains(t, out.Error(), "hunter2")
	require.Contains(t, out.Error(), `"fields":{`, "the map crosses the binding with the problem")
	require.Equal(t, out.Fields, fieldsOf(t, ForResource(public, "request-2")), "the provider's error is still in the chain")
}

// A map that breaks a bound of the SDK's, or whose keys are not plain JSON Pointers, is not carried at all.
func TestForResourceDropsABadFieldMapWhole(t *testing.T) {
	many := make(map[string]string, 33)
	for i := range 33 {
		many["/f"+strconv.Itoa(i)] = "No."
	}
	for name, fields := range map[string]map[string]string{
		"too many entries":     many,
		"a key over the bound": {"/" + strings.Repeat("k", 256): "No.", "/ok": "No."},
		"no leading slash":     {"name": "No.", "/ok": "No."},
		"an empty key":         {"": "No.", "/ok": "No."},
		"a bad escape":         {"/a~2": "No.", "/ok": "No."},
		"a trailing tilde":     {"/a~": "No.", "/ok": "No."},
		"a control character":  {"/a\nb": "No.", "/ok": "No."},
		"a bidi override":      {"/a\u202eb": "No.", "/ok": "No."},
		"invalid UTF-8":        {"/a\xff": "No.", "/ok": "No."},
	} {
		t.Run(name, func(t *testing.T) {
			require.Nil(t, fieldsOf(t, ForResource(refusedInput("INVALID_INPUT", fields), "id")))
		})
	}
}

// The classes whose words are the host's own show no provider text, a map included; a problem that is not of the provider's own
// classification has none; and nothing but a provider's error has one.
func TestWithFieldsInventsNoFieldMap(t *testing.T) {
	fields := map[string]string{"/name": "No."}
	for _, code := range []string{"FORBIDDEN", "UNAUTHORIZED", "INTERNAL", "PROVIDER_ERROR", "CANCELLED"} {
		require.Nil(t, fieldsOf(t, ForResource(refusedInput(code, fields), "id")), code)
	}
	reclassified := ForResource(refusedInput("INVALID_INPUT", fields), "id")
	reclassified.Code = "UNAVAILABLE"
	require.Nil(t, fieldsOf(t, reclassified))
	require.Nil(t, fieldsOf(t, ForResource(errors.New(`{"fields":{"/name":"No."}}`), "id")))
	require.Nil(t, fieldsOf(t, ForResource(New(TypeValidation, 400, "Invalid request", "no"), "id")))
	require.Nil(t, fieldsOf(t, ForResource(resource.NewError("INVALID_INPUT", "no"), "id")))
	plain := errors.New("not a problem")
	require.Same(t, plain, WithFields(plain))
}
