package auditgate

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type fakeServiceA struct{}
type fakeServiceB struct{}
type fakeServiceC struct{}

func TestCompareServiceTypes(t *testing.T) {
	declared := []any{(*fakeServiceA)(nil), (*fakeServiceB)(nil), (*fakeServiceC)(nil)}
	optional := []any{(*fakeServiceC)(nil)}

	require.NoError(t, CompareServiceTypes(declared, []any{&fakeServiceA{}, &fakeServiceB{}, &fakeServiceC{}}, optional))
	require.NoError(t, CompareServiceTypes(declared, []any{&fakeServiceB{}, &fakeServiceA{}}, optional),
		"an optional type may be absent")

	err := CompareServiceTypes(declared, []any{&fakeServiceA{}}, optional)
	require.ErrorContains(t, err, "auditgate.fakeServiceB is declared in boundServiceTypes but not registered")
	require.NotContains(t, err.Error(), "fakeServiceC", "an optional type is not reported missing")

	err = CompareServiceTypes(declared[:2], []any{&fakeServiceA{}, &fakeServiceB{}, &fakeServiceC{}}, nil)
	require.ErrorContains(t, err, "*auditgate.fakeServiceC is registered but not declared")

	err = CompareServiceTypes(declared, []any{&fakeServiceA{}, &fakeServiceA{}, &fakeServiceB{}}, optional)
	require.ErrorContains(t, err, "*auditgate.fakeServiceA is registered twice")

	err = CompareServiceTypes(append(declared, (*fakeServiceA)(nil)),
		[]any{&fakeServiceA{}, &fakeServiceB{}}, optional)
	require.ErrorContains(t, err, "*auditgate.fakeServiceA is declared twice")
}

func TestHandleFailure(t *testing.T) {
	failure := errors.New("stale allowlist")
	var warned, died []error
	warn := func(err error) { warned = append(warned, err) }
	fatal := func(err error) { died = append(died, err) }

	HandleFailure(nil, true, warn, fatal)
	require.Empty(t, warned)
	require.Empty(t, died)

	HandleFailure(failure, false, warn, fatal)
	require.Equal(t, []error{failure}, warned, "a non-development host warns and continues")
	require.Empty(t, died)

	HandleFailure(failure, true, warn, fatal)
	require.Equal(t, []error{failure}, died, "a development host stops")
	require.Len(t, warned, 1)
}
