package actions

import (
	"context"
	"errors"
	"sync"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	stopOperation  = "activity.StopRun"
	laneStop       = "stop"
	stopTitleRunes = 80
	exactStage     = "exact"
)

// Stops has the person asked before a run is stopped: by the window's dialog, or in a window of the host's, which script in the window cannot answer. The host
// asks itself about a run that another window started, in a burst of changes, and while an enabled plugin has UI code and no backend. A yes to the dialog is
// good for that run in that window, once and while its question lives.
type Stops struct {
	hub   *Hub
	asked askedQuestions
}

// Stops is made once, for the one activity service of the host.
func (h *Hub) Stops() *Stops {
	return &Stops{hub: h, asked: askedQuestions{mu: sync.Mutex{}, held: nil, now: nil}}
}

func (s *Stops) admit(ctx context.Context, record *hostactivity.Record) (context.Context, invocation.Principal, error) {
	ctx, err := s.hub.host.Admit(ctx, stopOperation, stopTarget(record))
	if err != nil {
		return ctx, invocation.Principal{}, err
	}
	window, ok := callingWindow(ctx)
	if !ok {
		err = resourcev2.NewError(actionForbiddenCode, "Only a window stops a run.")
		s.hub.host.Finish(ctx, &err)
	}
	return ctx, window, err
}

func stopTarget(record *hostactivity.Record) invocation.Target {
	return invocation.Target{
		Provider: record.Source.PluginID, Connection: record.Source.ConnectionID, ResourceType: "", Object: "", Action: laneStop, Scope: nil,
	}
}

func (s *Stops) question(ctx context.Context, window invocation.Principal, record *hostactivity.Record, by hostactivity.StopCaller) hostactivity.StopQuestion {
	if by.Watching {
		return hostactivity.StopQuestion{ID: "", Apart: false, None: true}
	}
	// A served page has no window of the host's to be asked in: it stops only what it started, on the yes of its dialog.
	apart := by.OfHost && (by.Elsewhere || s.hub.unbacked() || s.hub.bursting(ctx))
	id := s.asked.add(window, record.Source.PluginID, laneStop, record.ID, &questionSlot{question: nil, digest: "", shown: nil, stamp: "", apart: apart})
	return hostactivity.StopQuestion{ID: id, Apart: apart, None: false}
}

// AskStop answers the question to put to the person. ctx carries the principal of the window.
func (s *Stops) AskStop(ctx context.Context, record *hostactivity.Record, by hostactivity.StopCaller) (hostactivity.StopQuestion, error) {
	ctx, window, err := s.admit(ctx, record)
	if err != nil {
		return hostactivity.StopQuestion{ID: "", Apart: false, None: false}, err
	}
	defer s.hub.host.Finish(ctx, &err)
	return s.question(ctx, window, record, by), nil
}

// AnswerStop says what became of a question that the window answers, and asks it where the host does.
func (s *Stops) AnswerStop(ctx context.Context, record *hostactivity.Record, by hostactivity.StopCaller, question string) (hostactivity.StopVerdict, error) {
	none := hostactivity.StopVerdict{Yes: false, Question: nil}
	ctx, window, err := s.admit(ctx, record)
	if err != nil {
		return none, err
	}
	defer func() { s.hub.host.Finish(ctx, &err) }()
	if by.Watching {
		return hostactivity.StopVerdict{Yes: true, Question: nil}, nil // It changes nothing, so it is no change of its window either.
	}
	held, answered := s.asked.take(window, question, record.Source.PluginID, laneStop, record.ID)
	if !answered {
		again := s.question(ctx, window, record, by)
		return hostactivity.StopVerdict{Yes: false, Question: &again}, nil
	}
	// A stop counts as a change of its window, on whatever lane the others were.
	burst := s.hub.burst(ctx)
	if !by.OfHost || !held.apart && !by.Elsewhere && !burst && !s.hub.unbacked() {
		return hostactivity.StopVerdict{Yes: true, Question: nil}, nil
	}
	pending, err := s.hub.beginConsent(ctx, context.Background())
	if err != nil {
		return none, err
	}
	defer pending.end()
	if err = s.hub.askApprover(pending.ctx, s.confirmation(stopTarget(record), record)); err != nil {
		var refusal *resourcev2.ResourceOperationError
		if pending.ctx.Err() == nil && errors.As(err, &refusal) && refusal.Code == actionDeclinedCode {
			err = nil // The person said no.
		}
		return none, err
	}
	if err = invocation.Recheck(pending.ctx); err != nil {
		return none, err
	}
	err = pending.commit()
	return hostactivity.StopVerdict{Yes: err == nil, Question: nil}, err
}

func (s *Stops) confirmation(target invocation.Target, record *hostactivity.Record) access.Confirmation {
	name := consentText(record.Presentation.Title, stopTitleRunes)
	var c access.Confirmation
	c.SessionID, c.InvocationID = uuid.NewString(), uuid.NewString()
	c.PluginID, c.ConnectionID, c.Target = target.Provider, target.Connection, target
	c.Kind, c.Stage, c.Effect = string(invocation.KindWindow), exactStage, string(sdkaction.EffectWrite)
	c.Title, c.Message, c.Label = "Stop “"+name+"”?", "What is done stays.", "Stop"
	c.TitleParts = []access.TitlePart{{Text: "Stop ", Value: false, Name: ""}, {Text: name, Value: true, Name: ""}, {Text: "?", Value: false, Name: ""}}
	if task := record.Task; task != nil && task.CancelEffect == string(sdkaction.CancellationDetach) {
		c.Message = "What has begun goes on."
	}
	c.Subject = &access.Subject{Name: name, Kind: "", Meta: "", Scope: nil, ScopeUnknown: false}
	if resource := record.Source.Resource; resource != nil {
		address := resource.Reference.Address
		c.Subject.Name, c.Subject.Kind = address.ID, address.Type
		for _, part := range address.Scope {
			c.Subject.Scope = append(c.Subject.Scope, access.SubjectScope{Dimension: part.Dimension, Value: agentout.Redact(part.Value)})
		}
	}
	if lender := record.Lender; lender != nil {
		c.Connection = access.ConnectionRef{Plugin: lender.PluginID, Connection: lender.ConnectionID}
		c.Subject.Meta = s.hub.namedConnection(lender.PluginID, lender.ConnectionID) // The window draws the id of a target's connection alone.
	} else if target.Connection != "" {
		c.Subject.Meta, c.ShowConnectionID = s.hub.connectionLabel(target.Provider, target.Connection)
	}
	return c
}
