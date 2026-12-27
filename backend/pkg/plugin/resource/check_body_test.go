package resource

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// The tests of the bodies and the clock that checks read.

const checkBodySchema = `{"type":"object","properties":{
	"spec":{"type":"object","properties":{
		"mode":{"type":"string"},
		"replicas":{"type":"integer"},
		"token":{"type":"string","writeOnly":true},
		"pin":{"type":"integer","format":"password","x-sensitive":true},
	"groups":{"type":"array","items":{"type":"object","properties":{"ports":{"type":"object","additionalProperties":{"type":"object","properties":{
		"code":{"type":"string","writeOnly":true}}}}}}}}}}}`

func schemaOf(provider *ingestProvider, document string) {
	provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
		return inlineSchemaBinding(document), nil
	}
}

func bodyCheck(name, when string, evidence map[string]string) check.Check {
	return check.Check{
		ID: "p1/" + name, Version: "1.0.0", Title: "Body", Category: check.CategoryReliability,
		Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: "p1", Type: "pods"},
		Needs: []check.Need{check.NeedBody}, When: when, Evidence: evidence, Message: "Body",
	}
}

func loadChecks(t testing.TB, r *checkRig, list ...check.Check) {
	t.Helper()
	require.Empty(t, r.host.Engine().LoadPacks("p1", []check.Pack{{Schema: check.PackSchema, Checks: list}}))
}

func checkBody(mode string) map[string]resourcev2.Value {
	return map[string]resourcev2.Value{"spec": {Kind: "map", Map: map[string]resourcev2.Value{
		"mode":     {Kind: "string", String: mode},
		"replicas": {Kind: "int64", Int: "3"},
		"token":    {Kind: "string", String: "canary-token"},
		"pin":      {Kind: "int64", Int: "4242"},
	}}}
}

// listBody answers the session of pods with one member that has the body.
func (r *checkRig) listBody(t *testing.T, body map[string]resourcev2.Value) scriptedSourceOpen {
	t.Helper()
	open := r.open(t, "pods")
	ingestSnapshot(open, resourcev2.EnumerationExhausted, ingestObservation(open, "one", "uid-1", body, nil))
	r.judge()
	return open
}

func (r *checkRig) found(name string) *checks.Finding {
	for f := range r.findings().All() {
		if f.Check == "p1/"+name {
			return f
		}
	}
	return nil
}

func TestABodyChangeWithTheSameFactsIsJudged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, checkBodySchema)
		loadChecks(t, rig, bodyCheck("broken", `self.body.spec.mode == "broken"`, nil))
		rig.start(t, "p1", checkRigConnection)
		open := rig.listBody(t, checkBody("fine"))
		require.Nil(t, rig.found("broken"))
		require.Empty(t, rig.coverage())

		ingestChanged(open, ingestObservation(open, "one", "uid-1", checkBody("broken"), nil))
		rig.judge()

		require.NotNil(t, rig.found("broken"))
	})
}

func TestASensitiveValueIsWithheldFromACheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, checkBodySchema)
		loadChecks(t, rig,
			bodyCheck("has", `has(self.body.spec.token) && self.body.spec.mode == "fine"`, map[string]string{"leaf": "self.body.spec.token"}),
			bodyCheck("number", `self.body.spec.pin > 0`, nil))
		rig.start(t, "p1", checkRigConnection)

		rig.listBody(t, checkBody("fine"))

		has := rig.found("has")
		require.NotNil(t, has, "the leaf is there")
		assert.Contains(t, fmt.Sprint(has.Evidence), "[withheld]")
		assert.Nil(t, rig.found("number"), "a number that is withheld is unknown")
		text, err := json.Marshal([]any{rig.findings().At(0), rig.host.Coverage("p1", checkRigConnection)})
		require.NoError(t, err)
		assert.NotContains(t, string(text), "canary-token")
		assert.NotContains(t, string(text), "4242")
	})
}

func TestARecordThatIsNotWholeIsUnknown(t *testing.T) {
	for _, kind := range []string{"partial", "unknown"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newCheckRig(t)
				schemaOf(rig.provider, checkBodySchema)
				loadChecks(t, rig, bodyCheck("broken", `self.body.spec.mode == "broken"`, nil))
				rig.start(t, "p1", checkRigConnection)
				open := rig.open(t, "pods")
				observation := ingestObservation(open, "one", "uid-1", checkBody("broken"), nil)
				observation.Record.Coverage = resourcev2.Coverage{Kind: kind, Paths: []string{"/spec"}, Reason: "cut"}

				ingestSnapshot(open, resourcev2.EnumerationExhausted, observation)
				rig.judge()

				require.Zero(t, rig.findings().Len())
			})
		})
	}
}

func TestASchemaThatCannotAdmitABodyIsNamed(t *testing.T) {
	for name, document := range map[string]string{
		"no schema": "",
		"reduced":   `{"type":"object","properties":{"spec":{"type":"object","not":{"required":["mode"]}}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newCheckRig(t)
				if document != "" {
					schemaOf(rig.provider, document)
				}
				loadChecks(t, rig, bodyCheck("broken", `self.body.spec.mode == "broken"`, nil))
				rig.start(t, "p1", checkRigConnection)

				rig.listBody(t, checkBody("broken"))

				require.Zero(t, rig.findings().Len())
				require.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageNoBody}}, rig.coverage())
			})
		})
	}
}

func TestASchemaThatDoesNotAnswerHoldsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		held := make(chan struct{})
		defer close(held)
		rig.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
			<-held
			return inlineSchemaBinding(checkBodySchema), nil
		}
		loadChecks(t, rig, bodyCheck("broken", `self.body.spec.mode == "broken"`, nil), check.Check{
			ID: "p1/phase", Version: "1.0.0", Title: "Running resource", Category: check.CategoryReliability,
			Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: "p1", Type: "pods"},
			When: `self.facts.phase == "Running"`, Message: "Resource is running",
		})
		rig.start(t, "p1", checkRigConnection)

		rig.listBody(t, checkBody("broken"))

		require.NotNil(t, rig.found("phase"), "facts wait for no schema")
		require.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageWaiting}}, rig.coverage())
		require.NoError(t, rig.host.Close())
	})
}

// What a row holds of its member is let go when the row is replaced, removed or dropped.
func TestARetainedBodyIsLetGo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, checkBodySchema)
		loadChecks(t, rig, bodyCheck("broken", `self.body.spec.mode == "broken"`, nil))
		rig.start(t, "p1", checkRigConnection)
		open := rig.listBody(t, checkBody("fine"))
		f, _ := rig.host.follower(checkRigKey(), "pods")
		held := func() sourceMember {
			f.mu.Lock()
			defer f.mu.Unlock()
			for _, row := range f.rows {
				return row.held
			}
			return sourceMember{}
		}
		refs := func(m sourceMember) int {
			m.ref.mu.Lock()
			defer m.ref.mu.Unlock()
			return m.ref.refs
		}
		first := held()
		require.NotNil(t, first.ref)

		ingestChanged(open, ingestObservation(open, "one", "uid-1", checkBody("broken"), nil))
		rig.judge()
		second := held()
		require.Zero(t, refs(first), "replaced")

		_, err := rig.ctrl.StopConnection(testInvocationContext(), "p1", checkRigConnection)
		require.NoError(t, err)
		rig.judge()
		time.Sleep(time.Minute)
		rig.judge()

		require.Zero(t, refs(second), "stopped")
	})
}

// The Pod schema that a cluster serves admits a body.
func TestABodyOfARealPodSchemaIsRead(t *testing.T) {
	compressed, err := os.Open("../../resourcecatalog/testdata/kubernetes/api__v1.json.gz")
	require.NoError(t, err)
	defer compressed.Close()
	reader, err := gzip.NewReader(compressed)
	require.NoError(t, err)
	document, err := io.ReadAll(reader)
	require.NoError(t, err)
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		rig.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
			revision := "schema:r1"
			return resourcev2.SchemaBinding{
				State: "available", Revision: &revision, Dialect: resourcev2.DialectOpenAPI30,
				Root: "#/components/schemas/io.k8s.api.core.v1.Pod", Document: document,
			}, nil
		}
		loadChecks(t, rig, bodyCheck("always", `self.body.spec.restartPolicy == "Always"`, nil))
		rig.start(t, "p1", checkRigConnection)
		named := func(s string) resourcev2.Value { return resourcev2.Value{Kind: "string", String: s} }
		mapped := func(members map[string]resourcev2.Value) resourcev2.Value {
			return resourcev2.Value{Kind: "map", Map: members}
		}

		rig.listBody(t, map[string]resourcev2.Value{
			"metadata": mapped(map[string]resourcev2.Value{"name": named("one")}),
			"spec": mapped(map[string]resourcev2.Value{
				"restartPolicy": named("Always"),
				"containers":    {Kind: "list", List: []resourcev2.Value{mapped(map[string]resourcev2.Value{"name": named("main")})}},
			}),
		})

		require.Empty(t, rig.coverage())
		require.NotNil(t, rig.found("always"))
	})
}

func TestTheBodyOfASensitiveTypeIsForbidden(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		secretPods(rig.provider)
		rig.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
			t.Error("the schema of a sensitive type is not asked for")
			return inlineSchemaBinding(checkBodySchema), nil
		}
		loadChecks(t, rig, bodyCheck("broken", `self.body.spec.mode == "broken"`, nil))
		rig.start(t, "p1", checkRigConnection)

		rig.listBody(t, checkBody("broken"))

		require.Zero(t, rig.findings().Len())
		require.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageNoBody}}, rig.coverage())
	})
}

// A field that becomes sensitive takes back what was found while it was not.
func TestAFieldThatBecomesSensitiveWithdrawsItsEvidence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, checkBodySchema)
		loadChecks(t, rig, bodyCheck("mode", `has(self.body.spec.mode)`, map[string]string{"leaf": "self.body.spec.mode"}))
		rig.start(t, "p1", checkRigConnection)
		rig.listBody(t, checkBody("canary-mode"))
		require.NotNil(t, rig.found("mode"))

		rig.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
			binding := inlineSchemaBinding(strings.Replace(checkBodySchema, `"mode":{"type":"string"}`, `"mode":{"type":"string","writeOnly":true}`, 1))
			revision := "schema:r2"
			binding.Revision = &revision
			return binding, nil
		}
		rig.changed("r2")
		rig.answerBodies(t, checkBody("canary-mode"))

		for _, state := range []checks.State{checks.StateOpen, checks.StateResolved} {
			for f := range rig.host.engine.Findings(checks.Query{State: state}).All() {
				assert.NotContains(t, fmt.Sprint(f.Evidence, f.Message), "canary-mode")
			}
		}
	})
}

// Also where the new schema admits no body, so that nothing replaces what was found.
func TestAPlaceThatBecomesSensitiveUnderASchemaWithoutBodiesWithdraws(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, checkBodySchema)
		loadChecks(t, rig, bodyCheck("mode", `has(self.body.spec.mode)`, map[string]string{"leaf": "self.body.spec.mode"}))
		rig.start(t, "p1", checkRigConnection)
		rig.listBody(t, checkBody("canary-mode"))
		require.NotNil(t, rig.found("mode"))

		rig.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
			binding := inlineSchemaBinding(strings.Replace(checkBodySchema, `"mode":{"type":"string"}`,
				`"mode":{"type":"string","writeOnly":true,"not":{"const":"x"}}`, 1))
			revision := "schema:r2"
			binding.Revision = &revision
			return binding, nil
		}
		rig.changed("r2")
		rig.answerBodies(t, checkBody("canary-mode"))

		for _, state := range []checks.State{checks.StateOpen, checks.StateResolved} {
			for f := range rig.host.engine.Findings(checks.Query{State: state}).All() {
				assert.NotContains(t, fmt.Sprint(f.Evidence, f.Message), "canary-mode")
			}
		}
	})
}

// A check that starts to read bodies of a type that is already followed has them read.
func TestABodyCheckAddedToAFollowedTypeReadsBodies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, checkBodySchema)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.listBody(t, checkBody("broken"))

		loadChecks(t, rig, bodyCheck("broken", `self.body.spec.mode == "broken"`, nil))
		rig.judge()
		rig.answerBodies(t, checkBody("broken"))

		require.NotNil(t, rig.found("broken"))
	})
}

// answerBodies lists what is open again, with the body.
func (r *checkRig) answerBodies(t *testing.T, body map[string]resourcev2.Value) {
	t.Helper()
	time.Sleep(time.Minute)
	r.judge()
	for len(r.provider.opens) != 0 {
		open := <-r.provider.opens
		ingestSnapshot(open, resourcev2.EnumerationExhausted, ingestObservation(open, "one", "uid-1", body, nil))
		r.judge()
	}
}

func TestARelistWithBodiesResolvesNothingEarly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		schemaOf(rig.provider, checkBodySchema)
		loadChecks(t, rig, bodyCheck("broken", `self.body.spec.mode == "broken"`, nil))
		rig.start(t, "p1", checkRigConnection)
		open := rig.listBody(t, checkBody("broken"))
		require.NotNil(t, rig.found("broken"))

		sourceSend(open.stream, resourcev2.SourceFrame{Begin: &resourcev2.SourceBegin{Mode: open.request.Mode}})
		rig.judge()

		require.NotNil(t, rig.found("broken"))
	})
}

func TestAClockCheckFiresWithNoChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		deadline := time.Now().Add(10 * time.Second).UTC().Format(time.RFC3339)
		loadChecks(t, rig, check.Check{
			ID: "p1/late", Version: "1.0.0", Title: "Late", Category: check.CategoryReliability,
			Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: "p1", Type: "pods"},
			Clock: "1s", When: fmt.Sprintf(`now > timestamp(%q)`, deadline), Message: "Late",
		})
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		require.Zero(t, rig.findings().Len())

		time.Sleep(45 * time.Second)
		rig.judge()
		require.Zero(t, rig.findings().Len(), "a clock check is judged at most once a minute")
		time.Sleep(2 * time.Minute)
		rig.judge()

		require.NotNil(t, rig.found("late"))
	})
}
