package exec

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdkexec "github.com/omniviewdev/plugin-sdk/pkg/v1/exec"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
)

type remoteShellsSetting struct {
	pkgsettings.Provider
	value string
	err   error
}

func (s *remoteShellsSetting) GetString(id string) (string, error) {
	if id != settingRemoteShells {
		panic("the resource shell asked for the setting " + id)
	}
	return s.value, s.err
}

const busyboxReport = "\x1b]6973;omniview-shell;shell=ash;path=/bin/ash;target=/bin/busybox;missing=bash,zsh\a"

func TestTakeShellReportReadsOnlyAWholeValidReportAtTheStart(t *testing.T) {
	identity, rest := takeShellReport([]byte(busyboxReport + "/ # "))
	require.NotNil(t, identity)
	assert.Equal(t, ResourceShellIdentity{Name: "ash", Path: "/bin/ash", Target: "/bin/busybox", Missing: []string{"bash", "zsh"}}, *identity)
	assert.Equal(t, "/ # ", string(rest), "the report is removed and the output after it is kept")

	identity, rest = takeShellReport([]byte("\x1b]6973;omniview-shell;shell=bash;path=/usr/bin/bash;target=/usr/bin/bash;missing=\a"))
	require.NotNil(t, identity)
	assert.Equal(t, ResourceShellIdentity{Name: "bash", Path: "/usr/bin/bash"}, *identity, "a target that is the path itself, and no missing shell, say nothing")
	assert.Empty(t, rest)

	for name, output := range map[string]string{
		"output before the report":    "$ " + busyboxReport,
		"no terminator":               "\x1b]6973;omniview-shell;shell=ash;path=/bin/ash",
		"a terminator past the limit": "\x1b]6973;omniview-shell;shell=ash;path=/bin/" + string(make([]byte, shellReportLimit)) + "\a",
		"an escape in a value":        "\x1b]6973;omniview-shell;shell=ash\x1b[31m;path=/bin/ash\a",
		"a space in a value":          "\x1b]6973;omniview-shell;shell=a sh;path=/bin/ash\a",
		"no path":                     "\x1b]6973;omniview-shell;shell=ash\a",
		"an empty missing name":       "\x1b]6973;omniview-shell;shell=ash;path=/bin/ash;missing=bash,,zsh\a",
		"another OSC":                 "\x1b]0;title\a",
	} {
		t.Run(name, func(t *testing.T) {
			got, kept := takeShellReport([]byte(output))
			assert.Nil(t, got)
			assert.Equal(t, output, string(kept), "output that is not a report stays output")
		})
	}
}

func TestAResourceShellGivesTheProviderTheRemoteShellsAndTheWindowTheShellItReported(t *testing.T) {
	t.Run("in the replay of the first attach", func(t *testing.T) {
		s := newShellTest(t)
		s.p.replay = []byte(busyboxReport + "/ # ")
		a := s.launch()
		assert.Equal(t, map[string]string{remoteShellsLabel: "bash zsh ash sh"}, s.p.opts.Labels, "no setting is the default list")
		assert.Equal(t, "/ # ", string(a.Replay))
		require.NotNil(t, a.Shell)
		assert.Equal(t, "ash", a.Shell.Name)

		s.frame(endedFixturePlugin, aStdoutFrame(s.p.session.ID, busyboxReport))
		frame, err := s.w.ReadResourceShell(s.ctx, s.id, a.Attachment)
		require.NoError(t, err)
		assert.Equal(t, busyboxReport, string(frame.Data), "a report after the start of the output is output")
		assert.Nil(t, frame.Shell, "the window was given the shell once")
	})

	t.Run("in the first frame, alone", func(t *testing.T) {
		s := newShellTest(t)
		s.p.replay = []byte{}
		a := s.launch()
		assert.Nil(t, a.Shell)
		s.frame(endedFixturePlugin, aStdoutFrame(s.p.session.ID, busyboxReport))
		frame, err := s.w.ReadResourceShell(s.ctx, s.id, a.Attachment)
		require.NoError(t, err)
		assert.Equal(t, shellRunning, frame.State)
		assert.Empty(t, frame.Data, "the report is not output")
		require.NotNil(t, frame.Shell, "a read returns the report although no output came with it")
		assert.Equal(t, []string{"bash", "zsh"}, frame.Shell.Missing)

		s.frame(endedFixturePlugin, aStdoutFrame(s.p.session.ID, "/ # "))
		frame, err = s.w.ReadResourceShell(s.ctx, s.id, a.Attachment)
		require.NoError(t, err)
		assert.Equal(t, "/ # ", string(frame.Data))
		assert.Nil(t, frame.Shell)
	})

	t.Run("split across two frames", func(t *testing.T) {
		s := newShellTest(t)
		s.p.replay = []byte{}
		a := s.launch()
		s.frame(endedFixturePlugin, aStdoutFrame(s.p.session.ID, busyboxReport[:20]))
		early, cancel := context.WithTimeout(s.ctx, 50*time.Millisecond)
		defer cancel()
		_, err := s.w.ReadResourceShell(early, s.id, a.Attachment)
		require.ErrorIs(t, err, context.DeadlineExceeded, "the start of a report is held until the rest comes")

		s.frame(endedFixturePlugin, aStdoutFrame(s.p.session.ID, busyboxReport[20:]+"/ # "))
		frame, err := s.w.ReadResourceShell(s.ctx, s.id, a.Attachment)
		require.NoError(t, err)
		assert.Equal(t, "/ # ", string(frame.Data))
		require.NotNil(t, frame.Shell)
		assert.Equal(t, "ash", frame.Shell.Name)
	})

	t.Run("in a frame that came while the attach replayed other output", func(t *testing.T) {
		s := newShellTest(t)
		s.p.replay = []byte("$ ")
		s.p.attachHook = func(answer *sdkexec.Session) { s.frame(endedFixturePlugin, aStdoutFrame(answer.ID, busyboxReport)) }
		a := s.launch()
		assert.Equal(t, "$ ", string(a.Replay))
		assert.Nil(t, a.Shell)
		frame, err := s.w.ReadResourceShell(s.ctx, s.id, a.Attachment)
		require.NoError(t, err)
		assert.Equal(t, busyboxReport, string(frame.Data), "output after the replay is not the start of the output")
		assert.Nil(t, frame.Shell)
	})

	t.Run("from the setting", func(t *testing.T) {
		s := newShellTest(t)
		s.ctrl.settingsProvider = &remoteShellsSetting{value: "fish, /opt/bin/bash"}
		s.launch()
		assert.Equal(t, map[string]string{remoteShellsLabel: "fish /opt/bin/bash"}, s.p.opts.Labels)
	})

	for name, setting := range map[string]*remoteShellsSetting{"a setting that is not a list": {value: "bash; rm -rf /"}, "a setting the host cannot read": {err: assert.AnError}} {
		t.Run(name, func(t *testing.T) {
			s := newShellTest(t)
			s.ctrl.settingsProvider = setting
			result, err := s.w.CreateResourceShell(s.ctx, endedFixturePlugin, s.encoded(map[string]string{"target": "a"}))
			require.Error(t, err)
			assert.Nil(t, result)
			assert.Zero(t, s.p.creates, "no shell starts with shells the person did not choose")
		})
	}
}
