package instance

import (
	"testing"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

func TestLivePublishesADetachedDescriptor(t *testing.T) {
	initial := devcontract.InstanceDescriptor{InstanceID: "stable", Readiness: "starting"}
	live := NewLive(initial)
	endpoint := "http://127.0.0.1:23456"
	current := initial
	current.Readiness = "ready"
	current.Endpoints.Control = &endpoint
	live.Update(current)
	current.Readiness = "foreign"
	got := live.Info()
	if got.Readiness != "ready" || got.Endpoints.Control == nil || *got.Endpoints.Control != endpoint {
		t.Fatalf("descriptor did not publish ready endpoint: %+v", got)
	}
	*got.Endpoints.Control = "foreign"
	if *live.Info().Endpoints.Control != endpoint {
		t.Fatal("caller mutated retained descriptor")
	}
}
