package checks_test

import (
	"slices"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
)

func TestWithdrawTypeForgetsWhatWasFoundAndJudgesWhatIsFedNext(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		r.load(t, widgetCheck())
		r.inputs.Replace(connA(), widgetType, object("w1", "failed"))
		r.observe(t, connA())

		// A caller that no longer stands takes nothing back.
		r.engine.WithdrawType("conn-a", widgetType, func() bool { return false })
		wantLive(t, r, "conn-a", "demo/widget.failed|w1")

		r.engine.WithdrawType("conn-a", widgetType, nil)

		wantLive(t, r, "conn-a")
		for range r.engine.Findings(checks.Query{State: checks.StateResolved}).All() {
			t.Fatal("a finding that was forgotten is still held as resolved")
		}
		if !slices.Contains(r.kinds("conn-a"), checks.TransitionWithdrawn) {
			t.Fatal("the sink did not hear that it was withdrawn")
		}
		// The list holds the object as it was: it is judged all the same.
		r.inputs.Replace(connA(), widgetType, object("w1", "failed"))
		wantLive(t, r, "conn-a", "demo/widget.failed|w1")
	})
}

// A sensitive object is judged by a check that names its type and by no wildcard, whichever check had it read.
func TestAWildcardJudgesNoSensitiveObject(t *testing.T) {
	inBubble(t, checks.Options{}, func(t *testing.T, r *rig) {
		wildcard := widgetCheck()
		wildcard.ID, wildcard.Target.Type = demo+"/any.failed", "*"
		r.load(t, widgetCheck(), wildcard)
		secret := object("w1", "failed")
		secret.Sensitive = true
		r.inputs.Replace(connA(), widgetType, secret)

		r.observe(t, connA())

		wantLive(t, r, "conn-a", "demo/widget.failed|w1")
	})
}
