package graphhistory_test

import (
	"errors"
	"strings"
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

func TestACodeOfADiagnosticIsATokenOrNone(t *testing.T) {
	for code, valid := range map[string]bool{
		"":                             true,
		"UNKNOWN_PROPERTY":             true,
		"A":                            true,
		"_":                            true,
		strings.Repeat("A", 32):        true,
		strings.Repeat("A", 33):        false,
		"unknown_property":             false,
		"UNKNOWN PROPERTY":             false,
		"UNKNOWN-PROPERTY":             false,
		"CODE9":                        false,
		"É":                            false,
		"ENV\x00":                      false,
		strings.Repeat("Z_", 16) + "Z": false,
		strings.Repeat("Z_", graphhistory.MaxDiagnosticCode/2): true,
	} {
		assert.Equal(t, valid, graphhistory.ValidDiagnosticCode(code), "%q", code)
	}
}

func TestThePlaceOfADiagnosticLiesInTheStatementWhenItsBeginningAndItsEndDo(t *testing.T) {
	const text = "MATCH (w:widgets)\nRETURN w.é"
	place := func(line, column, endLine, endColumn int) bool {
		return graphhistory.Diagnostic{Message: "m", Code: "CODE", Line: line, Column: column, EndLine: endLine, EndColumn: endColumn}.PlaceIn(text)
	}
	for name, test := range map[string]struct {
		line, column, endLine, endColumn int
		in                               bool
	}{
		"no place":                                      {0, 0, 0, 0, true},
		"a line":                                        {2, 0, 0, 0, true},
		"a beginning alone":                             {1, 7, 0, 0, true},
		"a word":                                        {1, 8, 1, 9, true},
		"a word at the end of the text":                 {2, 10, 2, 11, true},
		"just past the end of the last line":            {2, 11, 2, 11, true},
		"past the end of the last line":                 {2, 12, 2, 12, false},
		"a place that is empty":                         {1, 3, 1, 3, true},
		"across lines":                                  {1, 15, 2, 3, true},
		"to the beginning of a line":                    {1, 1, 2, 0, true},
		"the end before the beginning":                  {1, 8, 1, 7, false},
		"the end on an earlier line":                    {2, 3, 1, 9, false},
		"a column with no line":                         {0, 3, 0, 0, false},
		"an end column with no end line":                {1, 1, 0, 4, false},
		"an end with no beginning":                      {0, 0, 1, 4, false},
		"a line the text does not have":                 {3, 1, 0, 0, false},
		"an end line the text does not have":            {1, 1, 3, 1, false},
		"a negative line":                               {-1, 0, 0, 0, false},
		"a negative end column":                         {1, 1, 1, -1, false},
		"a column counted in bytes, not in code points": {2, 10, 2, 12, false},
		"a known beginning with an end column of none":  {1, 5, 1, 0, false},
	} {
		assert.Equal(t, test.in, place(test.line, test.column, test.endLine, test.endColumn), name)
	}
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
