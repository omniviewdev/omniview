package actions

import (
	"context"
	"errors"
	"sync"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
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

// Stops asks the person at a window before a run is stopped, behind the rails of a change of that window: a yes is good for the question of that run in that
// window, once and while it lives, and a burst of changes, or an enabled plugin with UI code and no backend, is asked in a window of the host's.
type Stops struct {
	hub   *Hub
	asked askedQuestions
}

// Stops is made once, for the one activity service of the host.
func (h *Hub) Stops() *Stops {
	return &Stops{hub: h, asked: askedQuestions{mu: sync.Mutex{}, held: nil, now: nil}}
}

// JudgeStop answers the question to put to the person, or what became of the one that the window answers. ctx carries the principal of that window.
func (s *Stops) JudgeStop(ctx context.Context, record *hostactivity.Record, question string) (hostactivity.StopVerdict, error) {
	none := hostactivity.StopVerdict{Yes: false, Question: nil}
	target := invocation.Target{
		Provider: record.Source.PluginID, Connection: record.Source.ConnectionID, ResourceType: "", Object: "", Action: laneStop, Scope: nil,
	}
	ctx, err := s.hub.host.Admit(ctx, stopOperation, target)
	if err != nil {
		return none, err
	}
	defer func() { s.hub.host.Finish(ctx, &err) }()
	window, ok := callingWindow(ctx)
	if !ok {
		err = resourcev2.NewError(actionForbiddenCode, "Only a window of the host stops a run.")
		return none, err
	}
	held, answered := s.asked.take(window, question, target.Provider, laneStop, record.ID)
	if !answered {
		apart := s.hub.unbacked() || s.hub.bursting(ctx)
		id := s.asked.add(window, target.Provider, laneStop, record.ID, &questionSlot{question: nil, digest: "", shown: nil, stamp: "", apart: apart})
		return hostactivity.StopVerdict{Yes: false, Question: &hostactivity.StopQuestion{ID: id, Apart: apart}}, nil
	}
	// A stop counts as a change of its window, on whatever lane the others were.
	if burst := s.hub.burst(ctx); !held.apart && !burst && !s.hub.unbacked() {
		return hostactivity.StopVerdict{Yes: true, Question: nil}, nil
	}
	pending, err := s.hub.beginConsent(ctx, context.Background())
	if err != nil {
		return none, err
	}
	defer pending.end()
	if err = s.hub.askApprover(pending.ctx, s.confirmation(target, record)); err != nil {
		var refusal *resourcev2.ResourceOperationError
		if errors.As(err, &refusal) && refusal.Code == actionDeclinedCode {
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
	c.Subject = &access.Subject{Name: name, Kind: "", Meta: "", Scope: nil, ScopeUnknown: false}
	if resource := record.Source.Resource; resource != nil {
		address := resource.Reference.Address
		c.Subject.Name, c.Subject.Kind = address.ID, address.Type
		for _, part := range address.Scope {
			c.Subject.Scope = append(c.Subject.Scope, access.SubjectScope{Dimension: part.Dimension, Value: part.Value})
		}
	}
	if target.Connection != "" {
		c.Subject.Meta, c.ShowConnectionID = s.hub.connectionLabel(target.Provider, target.Connection)
	}
	return c
}
