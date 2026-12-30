package resource

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ProofRig is checks over a fixture plugin whose types stand for the service and the job of the SDK's sample pack: a
// service is read as "pods" and has a body, a job as "nodes".
type ProofRig struct {
	rig      *checkRig
	sessions map[string]scriptedSourceOpen
}

// ProofPlugin and ProofConnection are what a window names the connection of a ProofRig by.
const (
	ProofPlugin     = "p1"
	ProofConnection = checkRigConnection
)

// NewProofRig declares the two types, loads the pack and connects.
func NewProofRig(t *testing.T, pack check.Pack) *ProofRig {
	t.Helper()
	rig := newCheckRig(t)
	text := func(name string) resourcev2.FactField {
		return resourcev2.FactField{Name: name, Kind: resourcev2.FactKindString, Description: ""}
	}
	rig.provider.declare("pods", []resourcev2.FactField{text("statusRole"), {Name: "replicas", Kind: resourcev2.FactKindNumber, Description: ""}}, nil)
	rig.provider.declare("nodes", []resourcev2.FactField{text("state"), text("startedAt")}, nil)
	rig.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
		return inlineSchemaBinding(`{"type":"object","properties":{"containers":{"type":"array","items":{"type":"object",
			"properties":{"name":{"type":"string"},"memoryLimit":{"type":"integer"}}}}}}`), nil
	}
	loadChecks(t, rig, pack.Checks...)
	rig.start(t, ProofPlugin, ProofConnection)
	return &ProofRig{rig: rig, sessions: make(map[string]scriptedSourceOpen)}
}

// Host is the checks host of the rig.
func (p *ProofRig) Host() *CheckHost { return p.rig.host }

// Judge waits until what was told has been judged.
func (p *ProofRig) Judge() { p.rig.judge() }

// ProofObject is one object of the plugin.
type ProofObject struct {
	ID    string
	Facts map[string]resourcev2.FactValue
	Body  map[string]resourcev2.Value
}

func observed(open scriptedSourceOpen, objects []ProofObject) []resourcev2.SourceObservation {
	observations := make([]resourcev2.SourceObservation, len(objects))
	for i, object := range objects {
		observations[i] = ingestObservationFacts(open, object.ID, "uid-"+object.ID, object.Body, nil, object.Facts)
	}
	return observations
}

// List answers the session that is open for a type with the whole of it.
func (p *ProofRig) List(t *testing.T, typ string, objects ...ProofObject) {
	t.Helper()
	open := p.rig.open(t, typ)
	p.sessions[typ] = open
	ingestSnapshot(open, resourcev2.EnumerationExhausted, observed(open, objects)...)
	p.rig.judge()
}

// Change tells that objects of a type changed.
func (p *ProofRig) Change(typ string, objects ...ProofObject) {
	open := p.sessions[typ]
	ingestChanged(open, observed(open, objects)...)
	p.rig.judge()
}

// Drop ends the session of a type, as a source that fails does.
func (p *ProofRig) Drop(typ string) {
	p.sessions[typ].stream.Close()
	p.rig.judge()
}

// Suppress hides the findings of a check until a time.
func (p *ProofRig) Suppress(t *testing.T, checkID string, until time.Time) {
	t.Helper()
	require.NoError(t, p.rig.host.store.PutSuppression(ProofPlugin, ProofConnection, settings.Suppression{
		Suppression: checks.Suppression{
			ID: "quiet", Scope: checks.SuppressByCheck, Finding: "", Subject: "", Check: checkID, Dimension: "", Value: "",
			Reason: checks.SuppressAcceptedRisk, Expires: until,
		},
		Author: "a person", Note: "", Created: time.Now(),
	}))
	p.rig.judge()
}

// Stop stops the connection.
func (p *ProofRig) Stop(t *testing.T) {
	t.Helper()
	_, err := p.rig.ctrl.StopConnection(testInvocationContext(), ProofPlugin, ProofConnection)
	require.NoError(t, err)
	p.rig.judge()
}
