package desktop

import (
	"context"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks/healthsource"
)

// The most rows one call of [Service.Marks] names: a list asks of the rows it draws.
const maxMarkRows = 100

// Health says what the checks say of objects of one type. [healthsource.Source] implements it.
type Health interface {
	Rows(plugin, connection, typ string, rows []healthsource.Row) (string, []healthsource.RowFindings)
}

type marksRequest struct {
	connectionRequest

	Type string             `json:"type"`
	Rows []healthsource.Row `json:"rows"`
}

func (r *marksRequest) check() error {
	if len(r.Type) > maxNameBytes || len(r.Rows) > maxMarkRows {
		return errTooLarge()
	}
	for _, row := range r.Rows {
		if len(row.Key) > maxSubjectBytes || len(row.Incarnation) > maxSubjectBytes {
			return errTooLarge()
		}
	}
	if r.Type == "" {
		return errInvalid()
	}
	return r.connectionRequest.check()
}

// Mark is what the checks say of one row of a list: the worst open finding and the names of the checks that found, or
// why no finding does not mean that nothing is wrong.
type Mark struct {
	Worst  string   `json:"worst"`
	Open   int      `json:"open"`
	Titles []string `json:"titles"`
	// Why is the word for why the row is not checked: empty where it is.
	Why string `json:"why"`
	// Unjudged counts the checks of the type that could not judge it, and Unconfirmed the findings that may be old.
	Unjudged    int `json:"unjudged"`
	Unconfirmed int `json:"unconfirmed"`
	// Snoozed and Suppressed count the findings that a person put away. SnoozedUntil is empty where the snooze ends when
	// the finding says something else.
	Snoozed      int                  `json:"snoozed"`
	SnoozedUntil string               `json:"snoozedUntil"`
	Suppressed   int                  `json:"suppressed"`
	Causes       []healthsource.Cause `json:"causes"`
}

// MarksAnswer is the marks of the rows asked, in their order. Why is that of the type: a type that no check looks at
// has no marks to offer.
type MarksAnswer struct {
	Why  string `json:"why"`
	Rows []Mark `json:"rows"`
}

// Marks answers what the checks say of rows of a list. No sentence of a finding is in it.
func (s *Service) Marks(ctx context.Context, request string) (*MarksAnswer, error) {
	var in marksRequest
	if _, err := s.admit(ctx, request, &in); err != nil {
		return nil, err
	}
	if s.config.Health == nil {
		return nil, refusal(codeUnavailable, "What the checks found is not read here.")
	}
	why, rows := s.config.Health.Rows(in.Plugin, in.Connection, in.Type, in.Rows)
	answer := &MarksAnswer{Why: why, Rows: make([]Mark, len(rows))}
	for i, one := range rows {
		titles := make([]string, len(one.Listed))
		for j, listed := range one.Listed {
			titles[j] = listed.Title
		}
		until := ""
		if !one.SnoozedUntil.IsZero() {
			until = one.SnoozedUntil.UTC().Format(time.RFC3339)
		}
		answer.Rows[i] = Mark{
			Worst: string(one.Worst), Open: one.Open, Titles: titles, Why: one.Uncovered,
			Unjudged: one.CouldNotJudge, Unconfirmed: one.Stale, Snoozed: one.Snoozed, Suppressed: one.Suppressed,
			SnoozedUntil: until, Causes: one.Causes,
		}
	}
	return answer, nil
}
