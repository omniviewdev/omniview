package graphhistory_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

func TestARefusedStatementIsAnInvalidRequestThatCarriesItsDiagnostic(t *testing.T) {
	diagnostic := graphhistory.Diagnostic{Message: "RETRUN is not a keyword.", Line: 2, Column: 1}

	refused := graphhistory.RefuseStatement(diagnostic)

	require.ErrorIs(t, refused, graphhistory.ErrInvalid, "a caller that knows nothing of diagnostics still reads an invalid request")
	require.NotErrorIs(t, refused, graphhistory.ErrNotFound)
	assert.Equal(t, graphhistory.ErrInvalid.Error(), refused.Error(), "the text of the error is the fixed words, and never the message")
	got, carried := graphhistory.DiagnosticOf(refused)
	assert.True(t, carried)
	assert.Equal(t, diagnostic, got)

	wrapped := errors.Join(errors.New("context"), refused)
	got, carried = graphhistory.DiagnosticOf(wrapped)
	assert.True(t, carried, "the diagnostic is read through wrapping")
	assert.Equal(t, diagnostic, got)
}

func TestAnInvalidRequestCarriesNoDiagnosticUnlessItWasRefusedWithOne(t *testing.T) {
	for name, err := range map[string]error{
		"the class":   graphhistory.ErrInvalid,
		"wrapped":     errors.Join(errors.New("context"), graphhistory.ErrInvalid),
		"another one": graphhistory.ErrNotFound,
		"none":        nil,
	} {
		_, carried := graphhistory.DiagnosticOf(err)
		assert.False(t, carried, name)
	}
}
