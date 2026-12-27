package plugin

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// LocalPluginPreview is the host's inspection of a new development folder.
// Its token is a one-use reference to the selection, not a filesystem path.
type LocalPluginPreview struct {
	Token       string `json:"token"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	Path        string `json:"path"`
}

type localPluginSelection struct {
	token   string
	path    string
	meta    *config.PluginMeta
	folder  os.FileInfo
	digest  string
	expires time.Time
	// rosetta says that the package's program is built for Intel Macs and this one is not.
	rosetta bool
}

// PickNewLocalPlugin picks a development folder to link. A package file is installed by InstallFromPathPrompt.
func (pm *pluginManager) PickNewLocalPlugin() (*LocalPluginPreview, error) {
	path, err := application.Get().Dialog.OpenFile().
		CanChooseDirectories(true).CanChooseFiles(false).PromptForSingleSelection()
	if err != nil {
		return nil, err
	}
	if path == "" {
		return nil, apperror.Cancelled()
	}
	return pm.previewLocalPlugin(path)
}

func (pm *pluginManager) previewLocalPlugin(path string) (*LocalPluginPreview, error) {
	selection, err := pm.inspectLocalPlugin(path, true)
	if errors.Is(err, errInvalidPluginManifest) {
		pm.logger.Warnw(pm.ctx, "plugin manifest refused", "error.type", telemetryutil.ErrorClass(err))
		pm.logger.Debugw(pm.ctx, "plugin manifest refused", "error", err)
		return nil, folderManifestError(err)
	}
	// A refusal the host has worded, such as for the release the plugin needs, says what it is.
	var refused *apperror.AppError
	if errors.As(err, &refused) {
		return nil, refused
	}
	if err != nil {
		return nil, apperror.Wrap(err, apperror.TypeValidation, http.StatusUnprocessableEntity, "Could not read the selected plugin")
	}
	if checkErr := pm.requireNewLocalPlugin(selection.meta.ID); checkErr != nil {
		return nil, checkErr
	}
	pm.rememberLocalSelection(selection)
	return &LocalPluginPreview{
		Token: selection.token, ID: selection.meta.ID, Name: selection.meta.Name,
		Version: selection.meta.Version, Description: selection.meta.Description, Path: selection.path,
	}, nil
}

func (pm *pluginManager) rememberLocalSelection(selection *localPluginSelection) {
	const (
		limit     = 32
		reviewAge = 15 * time.Minute
	)
	now := time.Now()
	selection.expires = now.Add(reviewAge)
	pm.localSelectionsMu.Lock()
	defer pm.localSelectionsMu.Unlock()
	if pm.localSelections == nil {
		pm.localSelections = make(map[string]*localPluginSelection)
	}
	var oldest *localPluginSelection
	for token, pending := range pm.localSelections {
		if !pending.expires.After(now) {
			delete(pm.localSelections, token)
		} else if oldest == nil || pending.expires.Before(oldest.expires) {
			oldest = pending
		}
	}
	if len(pm.localSelections) == limit {
		delete(pm.localSelections, oldest.token)
	}
	pm.localSelections[selection.token] = selection
}

func (pm *pluginManager) inspectLocalPlugin(path string, dev bool) (*localPluginSelection, error) {
	canonical, err := devcontract.CanonicalPath(path)
	if err != nil {
		return nil, err
	}
	stat, err := os.Stat(canonical)
	if err != nil {
		return nil, err
	}
	selection := &localPluginSelection{token: uuid.NewString(), path: canonical, meta: nil, folder: nil, digest: "", expires: time.Time{}}
	var unfit *plugintypes.Incompatibility
	switch {
	case dev && stat.IsDir():
		selection.folder = stat
		selection.meta, _, err = pm.readDevInstallManifest(canonical)
	case !dev && stat.Mode().IsRegular():
		var archive localArchive
		archive, err = readLocalArchive(canonical)
		selection.meta, selection.digest, selection.rosetta = archive.meta, archive.digest, archive.rosetta
		unfit = archive.unfit
	default:
		return nil, errors.New("select a development directory or a regular package archive")
	}
	if err != nil {
		return nil, err
	}
	id := selection.meta.ID
	if !filepath.IsLocal(id) || id == "." || strings.ContainsAny(id, `/\:`) {
		return nil, errors.New("plugin metadata does not name a valid plugin ID")
	}
	// Before anything is asked about a package that could not be installed.
	if unfit != nil {
		return nil, pm.fitRefusal(selection.meta, *unfit)
	}
	return selection, nil
}

// localArchive is what inspection read of a package file.
type localArchive struct {
	meta    *config.PluginMeta
	digest  string
	rosetta bool
	// unfit is why the package's contract.json says that it does not fit this build, if it does.
	unfit *plugintypes.Incompatibility
}

func inspectLocalArchive(path string) (*config.PluginMeta, string, error) {
	archive, err := readLocalArchive(path)
	return archive.meta, archive.digest, err
}

func readLocalArchive(path string) (localArchive, error) {
	var none localArchive
	file, err := os.Open(path)
	if err != nil {
		return none, err
	}
	defer file.Close()
	bounded := &io.LimitedReader{R: file, N: MaxPluginSize + 1}
	digest := sha256.New()
	stream := io.TeeReader(bounded, digest)
	// The programs under both names a package has them: a package for Windows holds no program under this system's name.
	programs := map[string][]byte{}
	metadata, err := inspectTarball(stream, plugintypes.BinaryName(), runtime.GOOS != goosWindows, programs)
	// A package for another system misses this system's program, or has it not executable: the system is what is wrong.
	rosetta := false
	if err == nil || errors.Is(err, errMissingBinary) {
		head, ok := programs["bin/"+plugintypes.BinaryName()]
		for _, other := range []string{"bin/plugin", "bin/plugin.exe"} {
			if !ok {
				head, ok = programs[other]
			}
		}
		if ok && (metadata == nil || metadata.HasBackendCapabilities()) {
			var platformErr error
			if rosetta, platformErr = checkBinaryPlatform(head, runtime.GOOS, runtime.GOARCH); platformErr != nil {
				return none, platformErr
			}
		}
	}
	if err != nil {
		return none, err
	}
	if _, copyErr := io.Copy(io.Discard, stream); copyErr != nil {
		return none, copyErr
	}
	if bounded.N == 0 {
		return none, errors.New("plugin archive is too large")
	}
	archive := localArchive{meta: metadata, digest: hex.EncodeToString(digest.Sum(nil)), rosetta: rosetta, unfit: nil}
	// A member that another disk would write over contract.json or plugin.yaml leaves it to the file that is unpacked.
	if _, aliased := programs[aliasedMember]; !aliased {
		archive.unfit = unfitPackage(metadata, programs[archiveFactsFile], programs[pluginMetaFile])
	}
	return archive, nil
}

func (selection *localPluginSelection) matches(path string, metadata *config.PluginMeta) bool {
	if path != selection.path || !reflect.DeepEqual(metadata, selection.meta) {
		return false
	}
	stat, err := os.Stat(path)
	return err == nil && os.SameFile(stat, selection.folder)
}

func localSelectionChanged() error {
	return apperror.New(apperror.TypePluginSelectionChanged, http.StatusConflict,
		"Local plugin selection changed", "Choose the current file or development folder and review it again.")
}

func (pm *pluginManager) requireNewLocalPlugin(id string) error {
	pm.recordsMu.RLock()
	current := pm.records[id]
	pm.recordsMu.RUnlock()
	return pm.checkNewLocalPlugin(id, current)
}

func (pm *pluginManager) checkNewLocalPlugin(id string, current *plugintypes.PluginRecord) error {
	if err := pm.guardProductOwned(id); err != nil {
		return err
	}
	_, err := os.Lstat(pm.pluginsRoot.ResolvePath(id))
	if current != nil || err == nil {
		return apperror.New(apperror.TypePluginSelectionChanged, http.StatusConflict,
			"Plugin is already installed", "Adding a local plugin does not replace an existing installation.")
	}
	if !errors.Is(err, os.ErrNotExist) {
		return apperror.Internal(err, "Could not check the plugin's install location")
	}
	return nil
}

func (pm *pluginManager) InstallNewLocalPlugin(token string) error {
	pm.localSelectionsMu.Lock()
	selection := pm.localSelections[token]
	delete(pm.localSelections, token)
	pm.localSelectionsMu.Unlock()
	if selection == nil || !selection.expires.After(time.Now()) {
		return localSelectionChanged()
	}
	id := selection.meta.ID
	gate := pm.installOpsLock(id)
	gate.Lock()
	defer gate.Unlock()
	_, err := pm.installDevPluginFromPath(selection.path, selection)
	return err
}
