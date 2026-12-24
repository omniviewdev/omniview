package graphhistory_test

import (
	"strings"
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

// A request to clear an environment names it and the instant before which to clear it, and the host holds it to these rules before an
// implementation sees it.

func TestAClearRequestNamesAnEnvironmentAndAnInstantAndABound(t *testing.T) {
	for name, request := range map[string]graphhistory.ClearRequest{
		"the default bound": {Environment: "env-1", Before: "1700000000000000", MaxRows: 0},
		"the largest bound": {Environment: "env-1", Before: "1700000000000000", MaxRows: graphhistory.MaxClearRows},
		"a bound over the largest is not invalid: the implementation lowers it": {Environment: "env-1", Before: "1700000000000000", MaxRows: graphhistory.MaxClearRows + 1},
		"no instant, which asks for everything written so far":                  {Environment: "env-1", Before: "", MaxRows: 0},
	} {
		require.NoError(t, request.Validate(), name)
	}
}

func TestAClearRequestThatNoImplementationCouldServeIsInvalid(t *testing.T) {
	valid := graphhistory.ClearRequest{Environment: "env-1", Before: "1700000000000000", MaxRows: 1000}
	require.NoError(t, valid.Validate(), "the request every case below departs from in one way")

	for name, mutate := range map[string]func(*graphhistory.ClearRequest){
		"no environment":                 func(r *graphhistory.ClearRequest) { r.Environment = "" },
		"an environment with a NUL byte": func(r *graphhistory.ClearRequest) { r.Environment = "a\x00b" },
		"an environment that is too long": func(r *graphhistory.ClearRequest) {
			r.Environment = graphhistory.Environment(strings.Repeat("a", graphhistory.MaxNameBytes+1))
		},
		"an instant that is not a number": func(r *graphhistory.ClearRequest) { r.Before = "soon" },
		"an instant with a leading zero":  func(r *graphhistory.ClearRequest) { r.Before = "01700000000000000" },
		"an instant with a sign":          func(r *graphhistory.ClearRequest) { r.Before = "-1" },
		"an instant of zero":              func(r *graphhistory.ClearRequest) { r.Before = "0" },
		"an instant that does not fit":    func(r *graphhistory.ClearRequest) { r.Before = "99999999999999999999" },
		"a bound below zero":              func(r *graphhistory.ClearRequest) { r.MaxRows = -1 },
	} {
		request := valid
		mutate(&request)

		require.ErrorIs(t, request.Validate(), graphhistory.ErrInvalid, name)
	}
}

func TestAClearRequestThatAbandonsAPassTakesNoStepButStillNamesTheEnvironmentAndTheInstant(t *testing.T) {
	for name, request := range map[string]graphhistory.ClearRequest{
		"whichever pass is unfinished":          {Environment: "env-1", Before: "", Abandon: true},
		"the pass of an instant":                {Environment: "env-1", Before: "1700000000000000", Abandon: true},
		"a bound that no step takes is ignored": {Environment: "env-1", Before: "1700000000000000", Abandon: true, MaxRows: -5},
	} {
		require.NoError(t, request.Validate(), name)
	}
	for name, request := range map[string]graphhistory.ClearRequest{
		"no environment":             {Environment: "", Abandon: true},
		"an instant that is invalid": {Environment: "env-1", Before: "soon", Abandon: true},
		"an instant of zero":         {Environment: "env-1", Before: "0", Abandon: true},
	} {
		require.ErrorIs(t, request.Validate(), graphhistory.ErrInvalid, name)
	}
}
