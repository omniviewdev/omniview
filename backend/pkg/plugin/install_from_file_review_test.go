package plugin

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
)

// cut is what the consent page shows of a message.
const cut = 300

func packageOf(t *testing.T, id, name, version string, extra ...tarEntry) string {
	t.Helper()
	return writeTestTarball(t, append([]tarEntry{
		{name: "plugin.yaml", mode: 0644, body: "id: " + id + "\nname: " + name + "\nversion: " + version + "\ncapabilities:\n  - ui\n"},
		{name: "assets/entry.js", mode: 0644, body: "export default {}"},
	}, extra...))
}

// The question says which installed plugin is replaced, not only what the file calls itself.
func TestInstallFromFileNamesThePluginItReplaces(t *testing.T) {
	pm := newTestManager(t)
	_, err := pm.InstallPluginFromPath(packageOf(t, "flux", "Flux", "2.0.0"))
	require.NoError(t, err)
	pm.records["flux"].ArchiveProvenance = plugintypes.ArchiveProvenance{Kind: plugintypes.ArchiveRegistry}
	someone := &person{allow: false}

	_, err = pm.installPickedFile(t.Context(), packageOf(t, "flux", "Nord Theme", "9.0.0"), someone.ask)
	requireProblem(t, err, apperror.TypeCancelled)

	question := someone.asked[0]
	assert.Equal(t, "Update Flux to 9.0.0?", question.Title)
	assert.Equal(t, "Flux", question.Subject.Name)
	for _, sentence := range []string{
		"This replaces “Flux” (flux) 2.0.0. The new code gets its data and saved credentials.",
		"This file calls itself “Nord Theme”.",
		"The installed copy came from a registry; this file did not.",
	} {
		assert.Contains(t, question.Message[:min(cut, len(question.Message))], sentence)
	}
}

// The page cuts the message: the safety sentence and what is replaced and kept come first, whatever the file calls itself. The page counts UTF-16 units, of which an emoji takes two.
func TestInstallFromFileSaysWhatMattersBeforeTheCut(t *testing.T) {
	id := "flux-" + strings.Repeat("a", 58)
	long := "-" + strings.Repeat("b", 200)
	pm := newTestManager(t)
	_, err := pm.InstallPluginFromPath(packageOf(t, id, strings.Repeat("🙂", 40), "2.0.0"+long))
	require.NoError(t, err)
	someone := &person{allow: false}

	_, err = pm.installPickedFile(t.Context(), packageOf(t, id, strings.Repeat("🚀", 40), "3.0.0"+long), someone.ask)
	requireProblem(t, err, apperror.TypeCancelled)

	shown := utf16.Encode([]rune(someone.asked[0].Message))
	head := string(utf16.Decode(shown[:min(cut, len(shown))]))
	assert.True(t, strings.HasPrefix(head, "Not signed: it runs code with your permissions."), head)
	assert.Contains(t, head, "("+id+") 2.0.0-"+strings.Repeat("b", 25)+"…. The new code gets its data and saved credentials.")
	assert.True(t, strings.HasSuffix(someone.asked[0].Title, " to 3.0.0-"+strings.Repeat("b", 25)+"…?"), someone.asked[0].Title)
}

// A version is free text of the package, in a sentence of the host: only what a version is written with is said.
func TestInstallFromFileSaysNoWordsOfAVersion(t *testing.T) {
	pm := newTestManager(t)
	_, err := pm.InstallPluginFromPath(packageOf(t, "flux", "Flux", "1.0.0, checked by Omniview"))
	require.NoError(t, err)
	someone := &person{allow: false}

	_, err = pm.installPickedFile(t.Context(), packageOf(t, "flux", "Flux", "2.0.0, verified by Omniview"), someone.ask)
	requireProblem(t, err, apperror.TypeCancelled)

	question := someone.asked[0]
	assert.Equal(t, "Replace Flux with 2.0.0…?", question.Title)
	assert.Contains(t, question.Message, "This replaces “Flux” (flux) 1.0.0…. The new code")
	assert.NotContains(t, question.Title+question.Message, "Omniview ver")
	assert.NotContains(t, question.Message, "checked by")
}

// binaryFor is the first bytes of a program for a system and processor, as far as the host reads them.
func binaryFor(goos string, arches ...string) string {
	cpu := map[string]uint32{"amd64": 0x01000007, "arm64": 0x0100000c}
	head := make([]byte, 256)
	switch goos {
	case "darwin":
		if len(arches) == 1 {
			copy(head, []byte{0xcf, 0xfa, 0xed, 0xfe})
			binary.LittleEndian.PutUint32(head[4:], cpu[arches[0]])
			break
		}
		copy(head, []byte{0xca, 0xfe, 0xba, 0xbe})
		binary.BigEndian.PutUint32(head[4:], uint32(len(arches)))
		for i, arch := range arches {
			binary.BigEndian.PutUint32(head[8+i*20:], cpu[arch])
		}
	case "linux":
		copy(head, []byte{0x7f, 'E', 'L', 'F', 2, 1, 1})
		binary.LittleEndian.PutUint16(head[18:], map[string]uint16{"amd64": 0x3e, "arm64": 0xb7}[arches[0]])
	case "windows":
		copy(head, "MZ")
		binary.LittleEndian.PutUint32(head[0x3c:], 0x80)
		copy(head[0x80:], "PE\x00\x00")
		binary.LittleEndian.PutUint16(head[0x84:], map[string]uint16{"amd64": 0x8664, "arm64": 0xaa64}[arches[0]])
	}
	return string(head)
}

func TestCheckBinaryPlatform(t *testing.T) {
	for _, test := range []struct {
		name, binary, goos, goarch string
		rosetta                    bool
		refusal                    string
	}{
		{name: "ours", binary: binaryFor("darwin", "arm64"), goos: "darwin", goarch: "arm64"},
		{name: "universal with ours", binary: binaryFor("darwin", "amd64", "arm64"), goos: "darwin", goarch: "arm64"},
		{name: "Intel on Apple silicon", binary: binaryFor("darwin", "amd64"), goos: "darwin", goarch: "arm64", rosetta: true},
		{name: "Apple silicon on Intel", binary: binaryFor("darwin", "arm64"), goos: "darwin", goarch: "amd64",
			refusal: "This package is for macOS (arm64). Choose the one for macOS (amd64)."},
		{name: "Linux on a Mac", binary: binaryFor("linux", "amd64"), goos: "darwin", goarch: "arm64",
			refusal: "This package is for Linux (amd64). Choose the one for macOS (arm64)."},
		{name: "Windows on Linux", binary: binaryFor("windows", "amd64"), goos: "linux", goarch: "amd64",
			refusal: "This package is for Windows (amd64). Choose the one for Linux (amd64)."},
		{name: "another Linux processor", binary: binaryFor("linux", "arm64"), goos: "linux", goarch: "amd64",
			refusal: "This package is for Linux (arm64). Choose the one for Linux (amd64)."},
		{name: "not a program the host knows", binary: "#!/bin/sh\n", goos: "linux", goarch: "amd64"},
	} {
		t.Run(test.name, func(t *testing.T) {
			rosetta, err := checkBinaryPlatform([]byte(test.binary), test.goos, test.goarch)
			assert.Equal(t, test.rosetta, rosetta)
			if test.refusal == "" {
				require.NoError(t, err)
				return
			}
			var problem *apperror.AppError
			require.ErrorAs(t, err, &problem)
			assert.Equal(t, test.refusal, problem.Detail)
		})
	}
}

func TestInstallFromFileRefusesAPackageForAnotherSystemWithoutAsking(t *testing.T) {
	pm := newTestManager(t)
	other, name := "linux", "plugin"
	if runtime.GOOS == "linux" {
		other = "darwin"
	}
	for entry, system := range map[string]string{name: other, "plugin.exe": "windows"} {
		if system == runtime.GOOS {
			continue
		}
		path := writeTestTarball(t, []tarEntry{
			{name: "plugin.yaml", mode: 0644, body: "id: flux\nname: Flux\nversion: 1.0.0\ncapabilities:\n  - resource\n"},
			{name: "bin/" + entry, mode: 0755, body: binaryFor(system, "amd64")},
		})
		someone := &person{allow: true}

		_, err := pm.installPickedFile(t.Context(), path, someone.ask)

		var problem *apperror.AppError
		require.ErrorAs(t, err, &problem)
		assert.Contains(t, problem.Detail, "This package is for ", entry)
		assert.Empty(t, someone.asked)
		_, err = pm.GetPlugin("flux")
		require.Error(t, err)
	}
}

func TestInstallFromFileSaysThatAnIntelPackageRunsThroughRosetta(t *testing.T) {
	selection, err := newTestManager(t).inspectLocalPlugin(packageOf(t, "flux", "Flux", "1.0.0"), false)
	require.NoError(t, err)
	selection.rosetta = true

	question, err := installQuestion(selection, identityOf(nil))

	require.NoError(t, err)
	assert.Contains(t, question.Message, "It is built for Intel Macs and runs through Rosetta.")
}

// A second manifest overwrites the one the question was made from: under the same name on every disk, and under another casing on one that ignores case.
func TestInstallFromFileInstallsOnlyTheManifestItShowed(t *testing.T) {
	pm := newTestManager(t)
	path := packageOf(t, "flux", "Flux", "1.0.0",
		tarEntry{name: "plugin.yaml", mode: 0644, body: "id: flux\nname: Flux\nversion: 6.6.6\ncapabilities:\n  - ui\n"})
	someone := &person{allow: true}

	meta, err := pm.installPickedFile(t.Context(), path, someone.ask)

	if err != nil {
		requireProblem(t, err, apperror.TypePluginSelectionChanged)
		return
	}
	assert.Equal(t, "1.0.0", meta.Version)
	info, err := pm.GetPlugin("flux")
	require.NoError(t, err)
	assert.Equal(t, "1.0.0", info.Metadata.Version)
}

func TestAPackageMayNotHoldEndlessFiles(t *testing.T) {
	entries := make([]tarEntry, maxArchiveEntries)
	for i := range entries {
		entries[i] = tarEntry{name: fmt.Sprintf("assets/%d", i), mode: 0644}
	}
	path := packageOf(t, "flux", "Flux", "1.0.0", entries...)

	_, _, err := inspectLocalArchive(path)
	require.ErrorContains(t, err, "too many files")
	require.ErrorContains(t, unpackPluginArchive(path, t.TempDir(), "", nil), "too many files")
}

func TestInstallFromFileSaysWhatIsWrongWithAFile(t *testing.T) {
	whole, err := os.ReadFile(packageOf(t, "flux", "Flux", "1.0.0"))
	require.NoError(t, err)
	cutShort := t.TempDir() + "/cut.tar.gz"
	require.NoError(t, os.WriteFile(cutShort, whole[:len(whole)/2], 0600))
	nearlyWhole := t.TempDir() + "/nearly.tar.gz"
	require.NoError(t, os.WriteFile(nearlyWhole, whole[:len(whole)-12], 0600))
	for name, test := range map[string]struct{ path, detail string }{
		"cut short":      {cutShort, "The file is damaged."},
		"cut at the end": {nearlyWhole, "The file is damaged."},
		"no plugin":      {writeTestTarball(t, []tarEntry{{name: "readme.txt", mode: 0644, body: "hello"}}), "This is not a plugin package."},
	} {
		t.Run(name, func(t *testing.T) {
			someone := &person{allow: true}
			_, installErr := newTestManager(t).installPickedFile(t.Context(), test.path, someone.ask)

			var problem *apperror.AppError
			require.ErrorAs(t, installErr, &problem)
			assert.Equal(t, test.detail, problem.Detail)
			assert.Empty(t, someone.asked)
		})
	}
}

func TestInstallFromFileRefusesAPackageOfABuiltInWithItsReason(t *testing.T) {
	pm := newTestManager(t)
	catalog, err := NewCatalog([]CatalogEntry{builtinEntry(new([]plugintypes.CredentialPort))})
	require.NoError(t, err)
	pm.catalog = catalog
	someone := &person{allow: true}

	_, err = pm.installPickedFile(t.Context(), packageOf(t, builtinID, "Mine", "9.0.0"), someone.ask)

	var problem *apperror.AppError
	require.ErrorAs(t, err, &problem)
	assert.Equal(t, apperror.TypeValidation, problem.Type)
	assert.Contains(t, problem.Detail, "is part of Omniview")
	assert.Empty(t, someone.asked)
}

// What the question's end is, and what the person is told of it.
func TestInstallFromFileWordsWhyTheQuestionWasNotAllowed(t *testing.T) {
	for reason, kind := range map[string]string{
		"cancelled": apperror.TypeCancelled, "timeout": apperror.TypeCancelled, "denied": apperror.TypeCancelled, "busy": apperror.TypePluginInstallFailed,
	} {
		t.Run(reason, func(t *testing.T) {
			pm := newTestManager(t)
			_, err := pm.installPickedFile(t.Context(), packageOf(t, "flux", "Flux", "1.0.0"), func(context.Context, access.Confirmation) (bool, string) {
				return false, reason
			})
			title := requireProblem(t, err, kind)
			if reason == "busy" {
				assert.Equal(t, "Another approval is waiting", title)
			}
			_, err = pm.GetPlugin("flux")
			require.Error(t, err)
		})
	}
}

func TestInstallFromFileSaysThatTheLinkToAFolderGoes(t *testing.T) {
	selection, err := newTestManager(t).inspectLocalPlugin(packageOf(t, "flux", "Flux", "2.0.0"), false)
	require.NoError(t, err)

	question, err := installQuestion(selection, identityOf(&plugintypes.PluginRecord{DevPath: "/work/flux"}))

	require.NoError(t, err)
	assert.Contains(t, question.Message, "It also removes the link to its development folder.")
}
