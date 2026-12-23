package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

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
	unsignedTrust = "This file is not signed. A plugin runs code on this computer with your permissions: install only a package you trust."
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
}

func (pm *pluginManager) installedIdentity(id string) installedIdentity {
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	return identityOf(pm.records[id])
}

func identityOf(record *plugintypes.PluginRecord) installedIdentity {
	if record == nil {
		return installedIdentity{present: false, version: "", revision: "", devPath: "", running: false, enabled: false}
	}
	return installedIdentity{
		present: true, version: record.Metadata.Version, revision: record.Revision, devPath: record.DevPath,
		running: record.Phase == lifecycle.PhaseRunning, enabled: record.Enabled,
	}
}

// samePackage reports whether both name the same installation. Starting, stopping, or turning the plugin off keeps it the same one.
func (i installedIdentity) samePackage(other installedIdentity) bool {
	return i.present == other.present && i.version == other.version && i.revision == other.revision && i.devPath == other.devPath
}

func (pm *pluginManager) installPickedFile(ctx context.Context, path string, ask InstallApproval) (*config.PluginMeta, error) {
	if !isGzippedTarball(path) {
		return nil, apperror.New(apperror.TypeValidation, http.StatusUnprocessableEntity, "Not a plugin package",
			filepath.Base(path)+" is not a .tar.gz plugin package.")
	}
	selection, err := pm.inspectLocalPlugin(path, false)
	if errors.Is(err, errInvalidPluginManifest) {
		return nil, incompatibleManifestError(err)
	}
	if err != nil {
		return nil, apperror.Wrap(err, apperror.TypeValidation, http.StatusUnprocessableEntity, "Could not read the plugin package")
	}
	id := selection.meta.ID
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
	return pm.installInspectedArchive(selection, func(current *plugintypes.PluginRecord, _ *config.PluginMeta) error {
		if installed.samePackage(identityOf(current)) {
			return nil
		}
		return apperror.New(apperror.TypePluginSelectionChanged, http.StatusConflict,
			"Installed plugin changed", "The installed plugin changed while you were asked. Nothing was installed.")
	})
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

// installQuestion is what the consent window says of a package: what it replaces, what happens to a plugin that runs, and that nobody signed it.
func installQuestion(selection *localPluginSelection, installed installedIdentity) (access.Confirmation, error) {
	meta := selection.meta
	name := strings.TrimSpace(meta.Name)
	if name == "" {
		name = meta.ID
	}
	verb := "Install"
	var message []string
	if installed.present {
		verb, message = replacement(installed, meta.Version)
		switch {
		case !installed.enabled:
			message = append(message, "The plugin is turned off and stays off.")
		case installed.running:
			message = append(message, "The plugin is running: Omniview stops it, replaces it and starts it again.")
		}
	}
	message = append(message, unsignedTrust)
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
		Title:   fmt.Sprintf("%s %s%s%s?", verb, name, link, meta.Version),
		Message: strings.Join(message, " "), Label: verb, Effect: "write", ProviderDeclared: false,
		DescriptorDigest: "", Generation: "", Incarnation: "", GrantID: "",
		Subject: &access.Subject{Name: name, Kind: "Plugin package", Meta: filepath.Base(selection.path)},
		Origin:  nil, PageOf: "", Context: nil, DependentCounts: nil, LinkedEvidence: nil,
	}, nil
}

// replacement is the verb and the first words of a question about a package of a plugin that is installed.
func replacement(installed installedIdentity, version string) (string, []string) {
	have, offered := "v"+strings.TrimPrefix(installed.version, "v"), "v"+strings.TrimPrefix(version, "v")
	verb, words := "Replace", fmt.Sprintf("This replaces version %s.", installed.version)
	switch {
	case installed.version == version:
		verb, words = "Reinstall", fmt.Sprintf("Version %s is already installed. The files of this package take its place.", version)
	case !semver.IsValid(have) || !semver.IsValid(offered):
	case semver.Compare(offered, have) < 0:
		verb, words = "Downgrade", fmt.Sprintf(
			"Version %s is installed and this file is older. The plugin's data may not work with the older version.", installed.version)
	default:
		verb = "Update"
	}
	if installed.devPath != "" {
		return verb, []string{words, "It also removes the plugin's link to its development folder."}
	}
	return verb, []string{words}
}
