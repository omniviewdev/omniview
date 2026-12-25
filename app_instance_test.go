package main

import (
	"testing"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/telemetry"
)

func TestInstanceServicePublishesDetachedLiveDescriptor(t *testing.T) {
	initial := devcontract.InstanceDescriptor{InstanceID: "stable", Readiness: "starting"}
	service := NewAppService(initial)
	endpoint := "http://127.0.0.1:23456"
	current := initial
	current.Readiness = "ready"
	current.Endpoints.Control = &endpoint
	service.updateInstanceInfo(current)
	current.Readiness = "foreign"
	got := service.GetInstanceInfo()
	if got.Readiness != "ready" || got.Endpoints.Control == nil || *got.Endpoints.Control != endpoint {
		t.Fatalf("descriptor did not publish ready endpoint: %+v", got)
	}
	*got.Endpoints.Control = "foreign"
	if *service.GetInstanceInfo().Endpoints.Control != endpoint {
		t.Fatal("caller mutated retained descriptor")
	}
}

// A machine policy can name the company's own collector without fixing the level: then there is something to choose.
func TestSharingCountsTheEndpointOfTheMachinePolicy(t *testing.T) {
	policy := (*telemetry.Policy)(nil).Get()
	policy.Endpoint = "https://collector.example.test"
	if got := sharingOf(false, &policy, ""); !got.Telemetry || got.Reports {
		t.Fatalf("with a policy endpoint: %+v", got)
	}
	if got := sharingOf(false, nil, ""); got.Telemetry || got.Reports {
		t.Fatalf("with no policy: %+v", got)
	}
}
