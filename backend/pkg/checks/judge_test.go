package checks_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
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

		offer, err := r.engine.JudgeCheck(context.Background(), subjectWith("failed"), demo+"/widget.failed", nil, nil)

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
		if _, err := r.engine.JudgeCheck(context.Background(), subjectWith("failed"), demo+"/widget.gone", nil, nil); !errors.Is(err, checks.ErrNotJudged) {
			t.Fatalf("JudgeCheck of a check that is not loaded = %v", err)
		}
		if _, err := r.engine.JudgeCheck(context.Background(), subjectWith("failed"), demo+"/widget.failed", &resourcev2.Part{Kind: "container", Name: "a"}, nil); !errors.Is(err, checks.ErrNotJudged) {
			t.Fatalf("JudgeCheck of a part of a check without parts = %v", err)
		}
		wantLive(t, r, "conn-a")
	})
}

// A caller whose reason to judge has passed records nothing: a finding withdrawn meanwhile is not opened again.
func TestJudgeCheckRecordsNothingForACallerThatNoLongerStands(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		r.observe(t, connA())

		_, err := r.engine.JudgeCheck(context.Background(), subjectWith("failed"), demo+"/widget.failed", nil, func() bool { return false })

		if !errors.Is(err, checks.ErrNotJudged) {
			t.Fatalf("JudgeCheck = %v", err)
		}
		r.settle()
		wantLive(t, r, "conn-a")
	})
}

type datedBindings struct {
	*memports.Bindings
	from time.Time
}

func (d datedBindings) LastRound(string, string) time.Time { return d.from }

// What a signal check judged says how old the signal data is: a reading from before a write says nothing of the write.
func TestJudgeCheckSaysHowOldTheSignalDataIs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		from := rigEpoch().Add(-time.Hour)
		port := memports.NewBindings(check.KindMetric, check.KindEvents)
		port.Set("conn-a", "w1", "load", reading(5))
		port.Set("conn-a", "w1", "seen", eval.BindingValue{Events: []check.EventValue{{Reason: "BackOff"}}})
		// A list of events is as old as a reading is: a clear one from before a write says nothing of the write.
		listed := widgetCheck()
		listed.ID = demo + "/widget.listed"
		listed.Bind = map[string]check.Binding{"seen": {Events: &check.Events{Window: "5m"}}}
		listed.When, listed.Message = "size(seen) > 0", "the widget had events"
		r := newBoundRig(t, datedBindings{Bindings: port, from: from})
		r.load(t, busyCheck(), widgetCheck(), listed)
		r.observe(t, connA())

		seen, err := r.engine.JudgeCheck(context.Background(), subjectWith("failed"), listed.ID, nil, nil)
		if err != nil || !seen.Signals || !seen.DataFrom.Equal(from) {
			t.Fatalf("JudgeCheck of a check of events = %v %v %v, want the age of the list", seen.Signals, seen.DataFrom, err)
		}
		busy, err := r.engine.JudgeCheck(context.Background(), subjectWith("failed"), demo+"/widget.busy", nil, nil)
		if err != nil || !busy.Signals || !busy.DataFrom.Equal(from) {
			t.Fatalf("JudgeCheck = %v %v %v, want the age of the data", busy.Signals, busy.DataFrom, err)
		}
		plain, err := r.engine.JudgeCheck(context.Background(), subjectWith("failed"), demo+"/widget.failed", nil, nil)
		if err != nil || plain.Signals || !plain.DataFrom.IsZero() {
			t.Fatalf("JudgeCheck of a check with no signal = %v %v %v", plain.Signals, plain.DataFrom, err)
		}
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
