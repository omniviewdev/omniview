//go:build devcontrol

package host

import (
	"errors"
	"testing"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

func TestInstalledPluginRefusesManagedReadinessAndStart(t *testing.T) {
	manager := &managerFixture{}
	manager.info.ID = "fixture"
	l := &lifecycle{manager: manager}
	_, statusErr := l.Status("fixture")
	_, startErr := l.Start(t.Context(), "fixture")
	for _, err := range []error{statusErr, startErr} {
		var refusal *devcontract.PluginSelectionError
		if !errors.As(err, &refusal) || refusal.Reason != devcontract.PluginInstalledMode || refusal.ID != "fixture" {
			t.Fatalf("installed plugin confused with managed source: %v", err)
		}
	}
}
