package graphquery

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Statement runs one bounded, read-only statement over what the caller may read, and returns its result as the envelope of the history, which the hub holds to the bounds
// of the request and to the rules of the seam, and checks against the allow list for every resource and population it names, and then names in the caller's terms:
// every reference to a resource or a population says its connection, and no environment handle is passed on, in a reference or in a cell of a row. It is for the host's own
// Graph page: a plugin's views use the typed reads.
//
// A statement the history refuses, and can say why, is answered with the diagnostic of the refusal, so that an editor can show what is wrong beside the text,
// whether the statement was to run or to be explained. Any other failure is told by its class and nothing else.
func (h *Hub) Statement(ctx context.Context, principal invocation.Principal, request StatementRequest, opts ...Option) (StatementResult, error) {
	if err := ValidateTarget(request.Target, TargetOptional); err != nil {
		return StatementResult{}, err
	}
	if err := validateStatement(request); err != nil {
		return StatementResult{}, err
	}
	c, err := h.open(ctx, OperationStatement, principal, request.Target, opts)
	if err != nil {
		return StatementResult{}, err
	}
	c.maxRows = request.MaxRows
	out, err := h.reader.Statement(ctx, graphhistory.StatementQuery{
		Text: request.Text, Params: request.Params, At: graphhistory.Instant(request.At), Links: false, Explain: request.Explain, MaxRows: request.MaxRows, Allow: c.reach.Allow(),
	})
	if diagnostic, refused := diagnosticOf(request.Text, err); refused {
		return StatementResult{EnvelopeVersion: 0, Envelope: nil, Diagnostic: &diagnostic, Settled: "", Skipped: c.skipped()}, nil
	}
	if err != nil {
		return StatementResult{}, c.words(ctx, err)
	}
	if err = c.boundStatement(out); err != nil {
		h.report.Broke(ctx, c.operation, err)
		return StatementResult{}, err
	}
	if err = out.ValidateWithin(c.reach.Allow()); err != nil {
		// The text of the error says which rule of the seam was broken in fixed words, and holds nothing of the answer.
		h.report.Broke(ctx, c.operation, err)
		return StatementResult{}, resourcev2.NewError("INTERNAL", "Graph history returned an answer that cannot be shown.")
	}
	envelope, err := c.envelopeOf(out.Envelope)
	if err != nil {
		// An envelope that cannot be named for the caller, or that holds more rows than were asked for, is the history's fault. A reference that cannot be located is not.
		if resourcev2.ErrorCode(err) == "INTERNAL" {
			h.report.Broke(ctx, c.operation, err)
		}
		return StatementResult{}, err
	}
	return StatementResult{EnvelopeVersion: StatementEnvelopeVersion, Envelope: envelope, Diagnostic: nil, Settled: settledOf(out.Settled), Skipped: c.skipped()}, nil
}

// answerOverBounds is the answer to a history that returned more than the request allows, whatever it was asked: the history is not trusted to have kept to a bound.
func answerOverBounds() error {
	return resourcev2.NewError("INTERNAL", "Graph history returned more than the request allows.")
}

// rowBound is how many rows the request of a statement allows: the rows it asked for, and the default when it asked for none.
func (c *call) rowBound() int {
	if c.maxRows > 0 {
		return c.maxRows
	}
	return DefaultStatementRows
}

// boundStatement refuses an answer that is larger than the request allowed, before any of it is read: the bytes of its envelope, which the host bounds, and the rows that its plan
// says it may hold, which the request bounds. The rows that the envelope holds are counted as it is written for the window, which is the one place they are read.
func (c *call) boundStatement(out graphhistory.StatementResult) error {
	if len(out.Envelope) > MaxStatementEnvelopeBytes || out.Cost.Rows > c.rowBound() {
		return answerOverBounds()
	}
	return nil
}

// diagnosticOf returns the diagnostic an error carries when it may be shown, and false when it carries none or none that may. What the history says of a
// statement reaches a window only through here: its message must be text the host admits to a person, and its position must lie in the statement that was
// sent. It is not a proof that the message holds no data: that is the rule of [graphhistory.Diagnostic].
func diagnosticOf(text string, err error) (Diagnostic, bool) {
	diagnostic, carried := graphhistory.DiagnosticOf(err)
	if !carried {
		return Diagnostic{Message: "", Line: 0, Column: 0}, false
	}
	message, admitted := apperror.PublicText(diagnostic.Message, graphhistory.MaxDiagnosticRunes)
	if !admitted || !positionIn(text, diagnostic.Line, diagnostic.Column) {
		return Diagnostic{Message: "", Line: 0, Column: 0}, false
	}
	return Diagnostic{Message: message, Line: diagnostic.Line, Column: diagnostic.Column}, true
}

// positionIn reports whether a line and a column, counted from one and zero for unknown, name a place in the text: a line it has, and a column from its first
// character to just past its last. A column needs a line.
func positionIn(text string, line, column int) bool {
	if line < 0 || column < 0 || (line == 0 && column != 0) {
		return false
	}
	if line == 0 {
		return true
	}
	rest := text
	for range line - 1 {
		_, after, found := strings.Cut(rest, "\n")
		if !found {
			return false
		}
		rest = after
	}
	current, _, _ := strings.Cut(rest, "\n")
	return column == 0 || column <= utf8.RuneCountInString(current)+1
}
