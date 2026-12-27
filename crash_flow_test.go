package main

import (
	"errors"
	"testing"

	"github.com/omniviewdev/omniview/internal/telemetry"
	"github.com/omniviewdev/omniview/internal/telemetry/crashsend"
)

// A machine policy that names the company's own collector, says never, or cannot be read keeps crash reports from the Omniview gateway.
func TestCrashGatewayObeysTheMachinePolicy(t *testing.T) {
	const address = "https://ingest.example.test"
	t.Setenv(crashsend.GatewayEnv, address)
	policy := func(edit func(*telemetry.Policy)) *telemetry.Policy {
		p := (*telemetry.Policy)(nil).Get()
		edit(&p)
		return &p
	}
	for name, c := range map[string]struct {
		policy *telemetry.Policy
		err    error
		want   string
	}{
		"no policy":         {want: address},
		"always":            {policy: policy(func(p *telemetry.Policy) { p.CrashAutoSend = telemetry.CrashAutoSendAlways }), want: address},
		"own collector":     {policy: policy(func(p *telemetry.Policy) { p.Endpoint = "https://collector.example.test" })},
		"never":             {policy: policy(func(p *telemetry.Policy) { p.CrashAutoSend = telemetry.CrashAutoSendNever })},
		"unreadable policy": {err: errors.New("not valid JSON")},
	} {
		if got := crashGateway(c.policy, c.err); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
