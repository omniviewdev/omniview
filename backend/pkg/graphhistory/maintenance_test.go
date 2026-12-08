package graphhistory_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// A request to remove details names a population and the instant before which to remove them, and the host holds it to
// these rules before an implementation sees it: an implementation that holds the same rules refuses what the host never
// sends.

func TestARedactRequestNamesAPopulationAndAnInstantAndABound(t *testing.T) {
	population := graphhistory.Population{Environment: "env-1", Type: "core::v1::Secret", Scope: ""}

	for name, request := range map[string]graphhistory.RedactRequest{
		"every scope of a type, the default bound": {Population: population, Before: "1700000000000000", MaxVersions: 0},
		"one scope":         {Population: graphhistory.Population{Environment: "env-1", Type: "core::v1::Secret", Scope: "namespace=a"}, Before: "1700000000000000", MaxVersions: 1},
		"the largest bound": {Population: population, Before: "1700000000000000", MaxVersions: graphhistory.MaxRedactVersions},
		"a bound over the largest is not invalid: the implementation lowers it": {Population: population, Before: "1700000000000000", MaxVersions: graphhistory.MaxRedactVersions + 1},
		"no instant, which asks for everything written so far":                  {Population: population, Before: "", MaxVersions: 0},
	} {
		require.NoError(t, request.Validate(), name)
	}
}

func TestARedactRequestThatNoImplementationCouldServeIsInvalid(t *testing.T) {
	population := graphhistory.Population{Environment: "env-1", Type: "core::v1::Secret", Scope: ""}
	valid := graphhistory.RedactRequest{Population: population, Before: "1700000000000000", MaxVersions: 1000}
	require.NoError(t, valid.Validate(), "the request every case below departs from in one way")

	for name, mutate := range map[string]func(*graphhistory.RedactRequest){
		"no environment":                   func(r *graphhistory.RedactRequest) { r.Population.Environment = "" },
		"no type":                          func(r *graphhistory.RedactRequest) { r.Population.Type = "" },
		"a type with a NUL byte":           func(r *graphhistory.RedactRequest) { r.Population.Type = "a\x00b" },
		"a negative bound with no instant": func(r *graphhistory.RedactRequest) { r.Before, r.MaxVersions = "", -1 },
		"an instant that is not a number":  func(r *graphhistory.RedactRequest) { r.Before = "soon" },
		"an instant with a leading zero":   func(r *graphhistory.RedactRequest) { r.Before = "01700000000000000" },
		"an instant with a sign":           func(r *graphhistory.RedactRequest) { r.Before = "-1" },
		"an instant of zero":               func(r *graphhistory.RedactRequest) { r.Before = "0" },
		"an instant that does not fit":     func(r *graphhistory.RedactRequest) { r.Before = "99999999999999999999" },
		"a bound below zero":               func(r *graphhistory.RedactRequest) { r.MaxVersions = -1 },
	} {
		request := valid
		mutate(&request)

		require.ErrorIs(t, request.Validate(), graphhistory.ErrInvalid, name)
	}
}
