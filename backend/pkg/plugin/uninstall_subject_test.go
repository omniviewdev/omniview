package plugin

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

type uninstallObserverFunc func(pluginID string) error

func (f uninstallObserverFunc) OnPluginUninstalled(_ context.Context, pluginID string) error {
	return f(pluginID)
}

type subjectError struct{ error }

func (subjectError) UninstallSubject() string { return "the other things it kept" }

// What could not be erased is named for what it is: not every observer keeps credentials.
func TestAnUninstallNamesWhatCouldNotBeErased(t *testing.T) {
	for name, c := range map[string]struct {
		credentials, other error
		says               []string
		saysNot            string
	}{
		"another's alone": {nil, subjectError{errors.New("disk")}, []string{"could not erase the other things it kept"}, "credential"},
		"both": {
			errors.New("store"), subjectError{errors.New("disk")},
			[]string{"the credential state it stored for it", "the other things it kept"}, "",
		},
	} {
		t.Run(name, func(t *testing.T) {
			pm := newTestManager(t)
			controller := newUninstallObserverStub()
			controller.err = c.credentials
			pm.connlessControllers[capability.Exec] = controller
			pm.AddUninstallObserver(uninstallObserverFunc(func(string) error { return c.other }))
			installLoadedUIPlugin(t, pm)

			info, err := pm.UninstallPlugin("flux")

			require.ErrorIs(t, err, c.other)
			for _, says := range c.says {
				assert.Contains(t, info.LastError, says)
			}
			if c.saysNot != "" {
				assert.NotContains(t, info.LastError, c.saysNot)
			}
		})
	}
}
