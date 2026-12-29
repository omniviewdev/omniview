package telemetry

import "testing"

// A machine policy can name the company's own collector without fixing the level: then there is something to choose.
func TestSharingCountsTheEndpointOfTheMachinePolicy(t *testing.T) {
	policy := (*Policy)(nil).Get()
	policy.Endpoint = "https://collector.example.test"
	if got := sharingOf(false, &policy, ""); !got.Telemetry || got.Reports {
		t.Fatalf("with a policy endpoint: %+v", got)
	}
	if got := sharingOf(false, nil, ""); got.Telemetry || got.Reports {
		t.Fatalf("with no policy: %+v", got)
	}
}
