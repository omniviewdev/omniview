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

// A provider's field map reaches the public problem with each sentence cleaned as text for a person, through every wrapper and a
// second normalization.
func TestForResourceCarriesAFieldMapCleaned(t *testing.T) {
	cause := refusedInput("INVALID_INPUT", map[string]string{
		"/name":           "Use\x00 lower\n case.\u202e",
		"/a~1b/0":         "<b>Too long</b>",
		"/token":          "password=hunter2hunter2",
		"/long":           strings.Repeat("a ", 300),
		"/only-controls":  "\x1b[31m\x00",
		"/spec/copies/~0": "At most 5.",
	})

	out := ForResource(fmt.Errorf("operation: %w", cause), "request-1")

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

	bare := *out
	bare.Err = nil
	require.Equal(t, out.Fields, ForResource(&bare, "request-2").Fields, "a second wrap keeps it")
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
			require.Nil(t, ForResource(refusedInput("INVALID_INPUT", fields), "id").Fields)
		})
	}
}

// The classes whose words are the host's own show no provider text, a map included; and nothing but a provider's error has one.
func TestForResourceInventsNoFieldMap(t *testing.T) {
	fields := map[string]string{"/name": "No."}
	for _, code := range []string{"FORBIDDEN", "UNAUTHORIZED", "INTERNAL", "PROVIDER_ERROR", "CANCELLED"} {
		require.Nil(t, ForResource(refusedInput(code, fields), "id").Fields, code)
	}
	require.Nil(t, ForResource(errors.New(`{"fields":{"/name":"No."}}`), "id").Fields)
	require.Nil(t, ForResource(New(TypeValidation, 400, "Invalid request", "no"), "id").Fields)
	require.Nil(t, ForResource(resource.NewError("INVALID_INPUT", "no"), "id").Fields)
}
