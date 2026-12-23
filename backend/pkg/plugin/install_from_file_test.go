package plugin

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

// pickedPackage is a package file of the plugin flux at a version; the extra entries make its bytes differ.
func pickedPackage(t *testing.T, version string, extra ...tarEntry) string {
	t.Helper()
	return writeTestTarball(t, append([]tarEntry{
		{name: "plugin.yaml", mode: 0644, body: "id: flux\nname: Flux\nversion: " + version + "\ncapabilities:\n  - ui\n"},
		{name: "assets/entry.js", mode: 0644, body: "export default {}"},
	}, extra...))
}

// person answers every question, and keeps what was asked.
type person struct {
	allow bool
	// meanwhile runs while the question is on screen.
	meanwhile func()
	asked     []access.Confirmation
}

func (p *person) ask(_ context.Context, question access.Confirmation) (bool, string) {
	p.asked = append(p.asked, question)
	if p.meanwhile != nil {
		p.meanwhile()
	}
	if p.allow {
		return true, "approved"
	}
	return false, "denied"
}

// requireProblem requires that err is the host's refusal of this type, and answers its title.
func requireProblem(t *testing.T, err error, kind string) string {
	t.Helper()
	var problem *apperror.AppError
	require.ErrorAs(t, err, &problem)
	require.Equal(t, kind, problem.Type)
	return problem.Title
}

func TestInstallFromFileAsksInTheHostWindowThenInstalls(t *testing.T) {
	pm := newTestManager(t)
	path := pickedPackage(t, "1.0.0")
	someone := &person{allow: true}

	meta, err := pm.installPickedFile(t.Context(), path, someone.ask)
	require.NoError(t, err)
	assert.Equal(t, "flux", meta.ID)
	assert.Equal(t, "1.0.0", meta.Version)

	require.Len(t, someone.asked, 1)
	question := someone.asked[0]
	assert.Equal(t, "plugin-install", question.Stage)
	assert.Equal(t, "Install Flux 1.0.0?", question.Title)
	assert.Equal(t, "Install", question.Label)
	assert.Equal(t, "write", question.Effect)
	assert.Equal(t, "plugin.install-file", question.Target.Action)
	assert.Equal(t, "flux", question.Target.Object)
	assert.Equal(t, "This file is not signed. A plugin runs code on this computer with your permissions: install only a package you trust.", question.Message)
	require.NotNil(t, question.Subject)
	assert.Equal(t, "Flux", question.Subject.Name)
	assert.Contains(t, question.ArgumentsJSON, `"sha256":"`)
}

func TestInstallFromFileRefusedByThePersonInstallsNothing(t *testing.T) {
	pm := newTestManager(t)
	_, err := pm.installPickedFile(t.Context(), pickedPackage(t, "1.0.0"), (&person{allow: false}).ask)
	requireProblem(t, err, apperror.TypeCancelled)
	_, err = pm.GetPlugin("flux")
	require.Error(t, err)
}

func TestInstallFromFileDoesNotInstallAFileChangedAfterTheQuestion(t *testing.T) {
	pm := newTestManager(t)
	path := pickedPackage(t, "1.0.0")
	// The same manifest, other code: only the bytes tell them apart.
	other, err := os.ReadFile(pickedPackage(t, "1.0.0", tarEntry{name: "assets/other.js", mode: 0644, body: "other code"}))
	require.NoError(t, err)
	someone := &person{allow: true, meanwhile: func() { require.NoError(t, os.WriteFile(path, other, 0600)) }}

	_, err = pm.installPickedFile(t.Context(), path, someone.ask)
	requireProblem(t, err, apperror.TypePluginSelectionChanged)
	_, err = pm.GetPlugin("flux")
	require.Error(t, err)
}

func TestInstallFromFileDoesNotReplaceAnInstallationThatChangedAfterTheQuestion(t *testing.T) {
	pm := newTestManager(t)
	someone := &person{allow: true, meanwhile: func() {
		_, err := pm.InstallPluginFromPath(pickedPackage(t, "3.0.0"))
		require.NoError(t, err)
	}}

	_, err := pm.installPickedFile(t.Context(), pickedPackage(t, "2.0.0"), someone.ask)
	requireProblem(t, err, apperror.TypePluginSelectionChanged)
	info, err := pm.GetPlugin("flux")
	require.NoError(t, err)
	assert.Equal(t, "3.0.0", info.Metadata.Version)
}

func TestInstallFromFileSaysWhatItReplaces(t *testing.T) {
	const trust = " This file is not signed. A plugin runs code on this computer with your permissions: install only a package you trust."
	const running = " The plugin is running: Omniview stops it, replaces it and starts it again."
	for _, test := range []struct {
		name, version  string
		disabled       bool
		title, message string
	}{
		{name: "newer", version: "2.1.0", title: "Update Flux to 2.1.0?", message: "This replaces version 2.0.0." + running + trust},
		{name: "older", version: "1.0.0", title: "Downgrade Flux to 1.0.0?",
			message: "Version 2.0.0 is installed and this file is older. The plugin's data may not work with the older version." + running + trust},
		{name: "same", version: "2.0.0", title: "Reinstall Flux 2.0.0?", message: "Version 2.0.0 is already installed. The files of this package take its place." + running + trust},
		{name: "turned off", version: "2.1.0", disabled: true, title: "Update Flux to 2.1.0?", message: "This replaces version 2.0.0. The plugin is turned off and stays off." + trust},
	} {
		t.Run(test.name, func(t *testing.T) {
			pm := newTestManager(t)
			_, err := pm.InstallPluginFromPath(pickedPackage(t, "2.0.0"))
			require.NoError(t, err)
			if test.disabled {
				_, err = pm.SetPluginEnabled("flux", false)
				require.NoError(t, err)
			}
			someone := &person{allow: true}

			_, err = pm.installPickedFile(t.Context(), pickedPackage(t, test.version), someone.ask)
			require.NoError(t, err)

			require.Len(t, someone.asked, 1)
			assert.Equal(t, test.title, someone.asked[0].Title)
			assert.Equal(t, test.message, someone.asked[0].Message)
			info, err := pm.GetPlugin("flux")
			require.NoError(t, err)
			assert.Equal(t, test.version, info.Metadata.Version)
			assert.Equal(t, !test.disabled, info.Enabled)
		})
	}
}

func TestInstallFromFileRefusesABadFileWithoutAsking(t *testing.T) {
	pm := newTestManager(t)
	path := t.TempDir() + "/notes.tar.gz"
	require.NoError(t, os.WriteFile(path, []byte("not a package"), 0600))
	someone := &person{allow: true}

	_, err := pm.installPickedFile(t.Context(), path, someone.ask)
	assert.Equal(t, "Not a plugin package", requireProblem(t, err, apperror.TypeValidation))
	assert.Empty(t, someone.asked)
}

func TestInstallFromFileWithNoWayToAskInstallsNothing(t *testing.T) {
	pm := newTestManager(t)
	_, err := pm.installPickedFile(t.Context(), pickedPackage(t, "1.0.0"), nil)
	assert.Equal(t, "Omniview could not ask you", requireProblem(t, err, apperror.TypePluginInstallFailed))
	_, err = pm.GetPlugin("flux")
	require.Error(t, err)
}
