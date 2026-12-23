package checks_test

import (
	"context"
	"errors"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func subjectWith(value string) checks.Subject {
	return checks.Subject{
		Connection: "conn-a", Provider: demo, Type: widgetType, Key: "w1", Durable: true, Version: 1,
		Reference: resourcev2.ResourceReference{}, BodyRevision: "", Sensitive: false,
		Facts: factMap{"status": resourcev2.StringFact(value)}, Body: nil,
	}
}

func TestJudgeCheckRecordsTheNamedCheckAlone(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		other := widgetCheck()
		other.ID = demo + "/widget.other"
		r.load(t, widgetCheck(), other)
		r.observe(t, connA())

		offer, err := r.engine.JudgeCheck(context.Background(), subjectWith("failed"), demo+"/widget.failed", nil)

		if err != nil || offer.Evaluation.Result.Outcome != check.OutcomeFire {
			t.Fatalf("JudgeCheck = %+v, %v, want a firing", offer, err)
		}
		r.settle()
		wantLive(t, r, "conn-a", "demo/widget.failed|w1")
	})
}

func TestJudgeCheckDoesNotJudgeWhatDoesNotRun(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		r.observe(t, connA())
		if running, quarantined := r.engine.CheckState("conn-a", demo+"/widget.failed"); !running || quarantined {
			t.Fatalf("CheckState = %v, %v, want a check that runs", running, quarantined)
		}
		if running, _ := r.engine.CheckState("conn-a", demo+"/widget.gone"); running {
			t.Fatal("a check that is not loaded runs")
		}
		if _, err := r.engine.JudgeCheck(context.Background(), subjectWith("failed"), demo+"/widget.gone", nil); !errors.Is(err, checks.ErrNotJudged) {
			t.Fatalf("JudgeCheck of a check that is not loaded = %v", err)
		}
		if _, err := r.engine.JudgeCheck(context.Background(), subjectWith("failed"), demo+"/widget.failed", &resourcev2.Part{Kind: "container", Name: "a"}); !errors.Is(err, checks.ErrNotJudged) {
			t.Fatalf("JudgeCheck of a part of a check without parts = %v", err)
		}
		wantLive(t, r, "conn-a")
	})
}

func TestEngineFindingFindsAResolvedOne(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		r.observe(t, connA())
		for _, value := range []string{"failed", "ok"} {
			if _, err := r.engine.Evaluate(context.Background(), subjectWith(value)); err != nil {
				t.Fatal(err)
			}
		}
		resolved := r.engine.Findings(checks.Query{State: checks.StateResolved})
		if resolved.Len() != 1 {
			t.Fatalf("resolved = %d", resolved.Len())
		}

		found, ok := r.engine.Finding("conn-a", resolved.At(0).ID)

		if !ok || found.State != checks.StateResolved {
			t.Fatalf("Finding = %+v, %v", found, ok)
		}
		if _, ok = r.engine.Finding("conn-a", "nothing"); ok {
			t.Fatal("a finding that is not held was found")
		}
	})
}
