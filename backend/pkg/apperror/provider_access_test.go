package apperror

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type denial struct {
	error
	value ProviderAccessDenial
}

func (d denial) ProviderAccessDenial() ProviderAccessDenial { return d.value }
func (d denial) Unwrap() error                              { return d.error }

// A denial rides on the error through every wrapper, and is cleaned again where the AppError is made: the class's words
// stay the host's own, and the plugin's sentence is only ever in the structured field.
func TestForResourceCarriesAProviderDenialCleaned(t *testing.T) {
	cause := resource.NewError("FORBIDDEN", "the plugin's text, which FORBIDDEN never shows")
	for _, tc := range []struct {
		name string
		in   ProviderAccessDenial
		want ProviderAccessDenial
	}{
		{"a sentence", ProviderAccessDenial{Reason: "Your role\x00 cannot\n restart widgets.", Denied: 1, Targets: 1}, ProviderAccessDenial{Reason: "Your role cannot restart widgets.", Denied: 1, Targets: 1}},
		{"a secret", ProviderAccessDenial{Reason: "password=hunter2hunter2", Denied: 2, Targets: 5}, ProviderAccessDenial{Denied: 2, Targets: 5}},
		{"a long sentence", ProviderAccessDenial{Reason: strings.Repeat("a ", 300), Denied: 1, Targets: 1}, ProviderAccessDenial{Reason: strings.TrimSpace(strings.Repeat("a ", 99)) + " …", Denied: 1, Targets: 1}},
		{"counts out of range", ProviderAccessDenial{Denied: -3, Targets: 1 << 30}, ProviderAccessDenial{Denied: 0, Targets: 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wrapped := fmt.Errorf("operation: %w", denial{error: cause, value: tc.in})
			out := ForResource(wrapped, "request-1")
			require.Equal(t, "FORBIDDEN", out.Code)
			require.Equal(t, "The operation is not permitted.", out.Detail)
			require.NotNil(t, out.ProviderAccess)
			require.Equal(t, tc.want.Denied, out.ProviderAccess.Denied)
			require.Equal(t, tc.want.Targets, out.ProviderAccess.Targets)
			require.LessOrEqual(t, len([]rune(out.ProviderAccess.Reason)), 200)
			if tc.name != "a long sentence" {
				require.Equal(t, tc.want.Reason, out.ProviderAccess.Reason)
			}
			again := ForResource(out, "request-2")
			require.Equal(t, out.ProviderAccess, again.ProviderAccess, "a second wrap keeps it")
		})
	}
}

func TestForResourceWithoutADenialHasNone(t *testing.T) {
	require.Nil(t, ForResource(resource.NewError("FORBIDDEN", "no"), "id").ProviderAccess)
}
