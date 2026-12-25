package plugin

import (
	"archive/tar"
	"compress/flate"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"
	"unicode"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/mod/semver"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/lifecycle"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// InstallApproval puts the question whether a package may be installed to the person at the host, in the host's own consent window, and answers whether they
// allowed it, with the reason when they did not (actions.Broker.Ask).
type InstallApproval func(ctx context.Context, question access.Confirmation) (approved bool, reason string)

const (
	installStage  = "plugin-install"
	installAction = "plugin.install-file"
	// unsignedTrust comes first: the consent page cuts a long message.
	unsignedTrust = "Not signed: it runs code with your permissions."
	trustAdvice   = "Install only what you trust."
	// quotedName is how much of a name that a package gives is quoted in the question, and quotedVersion of a version.
	quotedName    = 24
	quotedVersion = 32
)

// InstallFromPathPrompt installs a plugin from a file the person picks in the host's native dialog, after they allow it in the host's consent window. No caller
// names the file, and the bytes that are installed are the bytes that were read for the question.
func (pm *pluginManager) InstallFromPathPrompt(ctx context.Context, ask InstallApproval) (*config.PluginMeta, error) {
	path, err := application.Get().Dialog.OpenFile().PromptForSingleSelection()
	if err != nil {
		return nil, err
	}
	if path == "" {
		return nil, apperror.Cancelled()
	}

	return pm.installPickedFile(ctx, path, ask)
}

// installedIdentity is what of an installed plugin the person was told about: the install stands only while it is unchanged.
type installedIdentity struct {
	present           bool
	version, revision string
	devPath           string
	running, enabled  bool
	// name and fromRegistry are of the installed copy, for the question.
	name         string
	fromRegistry bool
}

func (pm *pluginManager) installedIdentity(id string) installedIdentity {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	return identityOf(pm.records[id])
}

func identityOf(record *plugintypes.PluginRecord) installedIdentity {
	if record == nil {
		return installedIdentity{present: false, version: "", revision: "", devPath: "", running: false, enabled: false, name: "", fromRegistry: false}
	}
	return installedIdentity{
		present: true, version: record.Metadata.Version, revision: record.Revision, devPath: record.DevPath,
		running: record.Phase == lifecycle.PhaseRunning, enabled: record.Enabled,
		name: record.Metadata.Name, fromRegistry: record.ArchiveProvenance.Kind == plugintypes.ArchiveRegistry,
	}
}

// samePackage reports whether both name the same installation. Starting, stopping, or turning the plugin off keeps it the same one.
func (i installedIdentity) samePackage(other installedIdentity) bool {
	return i.present == other.present && i.version == other.version && i.revision == other.revision && i.devPath == other.devPath
}

func (pm *pluginManager) installPickedFile(ctx context.Context, path string, ask InstallApproval) (*config.PluginMeta, error) {
	if !isGzippedTarball(path) {
		if isGzip(path) {
			return nil, apperror.New(apperror.TypeValidation, http.StatusUnprocessableEntity, "Could not read the plugin package", "The file is damaged.")
		}
		return nil, apperror.New(apperror.TypeValidation, http.StatusUnprocessableEntity, "Not a plugin package",
			filepath.Base(path)+" is not a .tar.gz plugin package.")
	}
	selection, err := pm.inspectLocalPlugin(path, false)
	if err != nil {
		return nil, unreadablePackage(err)
	}
	id := selection.meta.ID
	if _, builtin := pm.builtin(id); builtin {
		return nil, apperror.New(apperror.TypeValidation, http.StatusUnprocessableEntity, "Built into Omniview",
			fmt.Sprintf("The plugin “%s” is part of Omniview and is not installed from a file.", id))
	}
	if err = pm.guardProductOwned(id); err != nil {
		return nil, err
	}

	installed := pm.installedIdentity(id)
	question, err := installQuestion(selection, installed)
	if err != nil {
		return nil, err
	}
	if err = askToInstall(ctx, ask, question); err != nil {
		return nil, err
	}

	gate := pm.installOpsLock(id)
	gate.Lock()
	defer gate.Unlock()
	return pm.installInspectedArchive(selection, func(current *plugintypes.PluginRecord, extracted *config.PluginMeta) error {
		// The manifest as extracted, too: on a disk that ignores case another casing of plugin.yaml overwrites the one shown.
		if !reflect.DeepEqual(extracted, selection.meta) {
			return localSelectionChanged()
		}
		if installed.samePackage(identityOf(current)) {
			return nil
		}
		return apperror.New(apperror.TypePluginSelectionChanged, http.StatusConflict,
			"Installed plugin changed", "The installed plugin changed while you were asked. Nothing was installed.")
	})
}

// isGzip says that a file begins as a compressed one does.
func isGzip(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	var magic [2]byte
	_, err = io.ReadFull(file, magic[:])
	return err == nil && magic == [2]byte{0x1f, 0x8b}
}

// unreadablePackage says, of a file that inspection could not read, what the person can do about it.
func unreadablePackage(err error) error {
	var problem *apperror.AppError
	var corrupt flate.CorruptInputError
	var detail string
	switch {
	case errors.As(err, &problem):
		return err
	case errors.Is(err, errInvalidPluginManifest):
		return incompatibleManifestError(err)
	case errors.Is(err, errMissingManifest):
		detail = "This is not a plugin package."
	case errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, gzip.ErrHeader) || errors.Is(err, gzip.ErrChecksum) ||
		errors.Is(err, tar.ErrHeader) || errors.As(err, &corrupt):
		detail = "The file is damaged."
	default:
		return apperror.Wrap(err, apperror.TypeValidation, http.StatusUnprocessableEntity, "Could not read the plugin package")
	}
	return apperror.New(apperror.TypeValidation, http.StatusUnprocessableEntity, "Could not read the plugin package", detail)
}

// installInspectedArchive installs the bytes that inspection read: the digest refuses a file that was changed since. It requires the plugin's installation lock.
//
//nolint:nonamedreturns // Deferred telemetry records the returned error.
func (pm *pluginManager) installInspectedArchive(selection *localPluginSelection, check archiveInstallCheck) (meta *config.PluginMeta, err error) {
	id := selection.meta.ID
	ctx, span := pm.beginInstall("path", id, selection.meta.Version)
	defer func() { span.finish(err) }()
	var verification archiveVerification
	verification.digest = selection.digest
	return pm.installPluginArchive(ctx, selection.path, id, "", "", verification, check)
}

func askToInstall(ctx context.Context, ask InstallApproval, question access.Confirmation) error {
	approved, reason := false, ""
	if ask != nil {
		approved, reason = ask(ctx, question)
	}
	switch {
	case approved:
		return nil
	case reason == "denied" || reason == "cancelled" || reason == "timeout":
		return apperror.Cancelled()
	case reason == "busy":
		return apperror.New(apperror.TypePluginInstallFailed, http.StatusConflict,
			"Another approval is waiting", "Answer it, then choose the file again. Nothing was installed.")
	default:
		return apperror.New(apperror.TypePluginInstallFailed, http.StatusServiceUnavailable,
			"Omniview could not ask you", "The confirmation window did not open. Nothing was installed.")
	}
}

// shownName is a name that a package gave, fit to stand in a sentence: short, on one line, else the id. Its format
// characters, which can turn the words around it, are left out.
func shownName(name, id string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		if unicode.IsControl(r) || r == '“' || r == '”' {
			return ' '
		}
		return r
	}, name))
	if name == "" {
		return id
	}
	if runes := []rune(name); len(runes) > quotedName {
		return string(runes[:quotedName-1]) + "…"
	}
	return name
}

// shownVersion is a version that a package gave, fit to stand in a sentence: short, and only as far as it is written as a version is, so that no words of a package read as the host's.
func shownVersion(version string) string {
	end := strings.IndexFunc(version, func(r rune) bool {
		return r > unicode.MaxASCII || (!unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(".+-_", r))
	})
	whole := end < 0
	if whole {
		end = len(version)
	}
	switch {
	case end >= quotedVersion:
		return version[:quotedVersion-1] + "…"
	case !whole:
		return version[:end] + "…"
	}
	return version
}

// installQuestion is what the consent window says of a package: that nobody signed it, which installed plugin it replaces and
// what that one hands over, and what happens to it. What it costs is a line each in the open; what explains it follows an empty
// line, which the page puts behind a help glyph (see [access.Confirmation]).
func installQuestion(selection *localPluginSelection, installed installedIdentity) (access.Confirmation, error) {
	meta := selection.meta
	name := shownName(meta.Name, meta.ID)
	verb, open, why := "Install", []string{unsignedTrust}, []string{trustAdvice}
	if installed.present {
		// The plugin that is replaced is named as it is installed, whatever the file calls itself.
		offered := name
		name = shownName(installed.name, meta.ID)
		var lines, said []string
		verb, lines, said = replacementSentences(installed, meta, name, offered)
		open, why = append(open, lines...), append(why, said...)
	} else {
		why = append(why, fmt.Sprintf("Plugin id: %s.", meta.ID))
	}
	if selection.rosetta {
		why = append(why, "It is built for Intel Macs and runs through Rosetta.")
	}
	// "Update Flux to 2.0.0?", and "Install Flux 2.0.0?".
	link := " "
	switch verb {
	case "Update", "Downgrade":
		link = " to "
	case "Replace":
		link = " with "
	}

	details, err := json.Marshal(struct {
		ID        string `json:"id"`
		Version   string `json:"version"`
		Installed string `json:"installedVersion,omitempty"`
		File      string `json:"file"`
		SHA256    string `json:"sha256"`
	}{meta.ID, meta.Version, installed.version, selection.path, selection.digest})
	if err != nil {
		return access.Confirmation{}, apperror.Internal(err, "Could not describe the plugin package")
	}
	return access.Confirmation{
		ID: "", MCPName: "", PluginID: meta.ID, PluginName: "", ConnectionID: "", ConnectionName: "",
		ArgumentsJSON: string(details), RequestedAt: time.Time{}, Kind: "", CredentialID: "", SessionID: "", InvocationID: "",
		Target:         invocation.Target{Provider: "", Connection: "", ResourceType: "", Object: meta.ID, Action: installAction, Scope: nil},
		PolicyRevision: 0, CatalogRevision: 0, Stage: installStage,
		Title:   fmt.Sprintf("%s %s%s%s?", verb, name, link, shownVersion(meta.Version)),
		Message: strings.Join(open, "\n") + "\n\n" + strings.Join(why, " "), Label: verb, Effect: "write", ProviderDeclared: false,
		DescriptorDigest: "", Generation: "", Incarnation: "", GrantID: "",
		Subject: &access.Subject{Name: name, Kind: "Plugin package", Meta: filepath.Base(selection.path)},
		Origin:  nil, PageOf: "", Context: nil, DependentCounts: nil, LinkedEvidence: nil,
	}, nil
}

// replacementSentences are the verb of a question about a package of an installed plugin, called name, the lines that say in the
// open what the replacement costs, and the sentences that explain it. offered is what the package calls itself.
func replacementSentences(installed installedIdentity, meta *config.PluginMeta, name, offered string) (string, []string, []string) {
	verb, age, risk := replacement(installed.version, meta.Version)
	open := []string{fmt.Sprintf("Replaces “%s”. Gets its data and sign-ins.", name)}
	why := []string{fmt.Sprintf("This replaces “%s” (%s) %s.", name, meta.ID, shownVersion(installed.version))}
	if offered != name {
		open = append(open, fmt.Sprintf("This file calls itself “%s”.", offered))
	}
	if risk != "" {
		open = append(open, risk)
	}
	if installed.fromRegistry {
		why = append(why, "The installed copy came from a registry; this file did not.")
	}
	if age != "" {
		why = append(why, age)
	}
	if installed.devPath != "" {
		why = append(why, "It also removes the link to its development folder.")
	}
	switch {
	case !installed.enabled:
		why = append(why, "The plugin is turned off and stays off.")
	case installed.running:
		why = append(why, "Omniview restarts it.")
	}
	return verb, open, why
}

// replacement is the verb of a question about a package of a plugin that is installed at version have, what is to be said of
// the two versions, and what of them may cost the person something.
func replacement(have, version string) (string, string, string) {
	installed, offered := "v"+strings.TrimPrefix(have, "v"), "v"+strings.TrimPrefix(version, "v")
	switch {
	case have == version:
		return "Reinstall", "It is the same version.", ""
	case !semver.IsValid(installed) || !semver.IsValid(offered):
		return "Replace", "", ""
	case semver.Compare(offered, installed) < 0:
		return "Downgrade", "", "This file is older: the data may not work with it."
	default:
		return "Update", "", ""
	}
}
