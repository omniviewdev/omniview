package resource

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/omniview/internal/knownnames"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
)

// What a plugin, a store or another part of the host says of a failure can hold a credential or a name: the log gets its class only.
func TestTheLogOfAFailureLeavesOutItsWords(t *testing.T) {
	const secret = "hunter2"
	broken := errors.New("refused: " + secret)
	for name, tried := range map[string]struct {
		line string
		fail func(t *testing.T, m *mortal)
	}{
		"a start as the plugin comes back": {"a connection did not come back with its plugin", func(_ *testing.T, m *mortal) {
			m.answers(func(context.Context, string) error { return broken })
			m.dies()
			synctest.Wait()
		}},
		"what was given for a moved connection is not taken back": {"what was given for a moved connection could not be revoked", func(t *testing.T, m *mortal) {
			ctrl := m.ctrl
			ctrl.OnConnectionAccepted(func(string, string) error { return broken })
			r := newReaching(t, ctrl, "one")
			r.says(t, "one", "one")
			r.untilKept()
			r.says(t, "two", "two")
			require.Error(t, ctrl.AcceptConnectionTarget(aPersons(t), "plugin", "route", r.move(t)))
		}},
		"the names to redact are not saved": {"connection names for redaction not kept", func(_ *testing.T, m *mortal) {
			m.ctrl.pluginStoreFn = func(string) (*appstate.ScopedRoot, error) { return nil, broken }
			m.ctrl.keepKnown(t.Context(), comebackPlugin, func(file knownnames.File) (knownnames.File, bool) { return file, true })
		}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, told := newTestControllerWithEmitter(t)
				sink := &logtest.RecordingSink{}
				logTo(ctrl, logging.New(logging.Config{Backend: logging.NewSinkBackend(sink), Level: logging.NewLevelController(logging.LevelDebug)}))
				m := newMortalOn(t, ctrl, told, "on")
				m.connect("on")
				tried.fail(t, m)

				isLogged := false
				for i, line := range loggedLines(sink) {
					require.NotContains(t, line, secret)
					isLogged = isLogged || sink.Records()[i].Message == tried.line
				}
				require.True(t, isLogged)
			})
		})
	}
}
