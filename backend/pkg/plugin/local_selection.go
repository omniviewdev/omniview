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
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// LocalPluginPreview is the host's inspection of a new package or live project.
// Its token is a one-use reference to the selection, not a filesystem path.
type LocalPluginPreview struct {
	Token       string `json:"token"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	Path        string `json:"path"`
	Dev         bool   `json:"dev"`
}

type localPluginSelection struct {
	token   string
	path    string
	meta    *config.PluginMeta
	folder  os.FileInfo
	digest  string
	expires time.Time
}

func (pm *pluginManager) PickNewLocalPlugin(dev bool) (*LocalPluginPreview, error) {
	path, err := application.Get().Dialog.OpenFile().
		CanChooseDirectories(dev).CanChooseFiles(!dev).PromptForSingleSelection()
	if err != nil {
		return nil, err
	}
	if path == "" {
		return nil, apperror.Cancelled()
	}
	return pm.previewLocalPlugin(path, dev)
}

func (pm *pluginManager) previewLocalPlugin(path string, dev bool) (*LocalPluginPreview, error) {
	selection, err := pm.inspectLocalPlugin(path, dev)
	if errors.Is(err, errInvalidPluginManifest) {
		return nil, incompatibleManifestError(err)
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
		Version: selection.meta.Version, Description: selection.meta.Description, Path: selection.path, Dev: dev,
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
	switch {
	case dev && stat.IsDir():
		selection.folder = stat
		selection.meta, _, err = pm.readDevInstallManifest(canonical)
	case !dev && stat.Mode().IsRegular():
		selection.meta, selection.digest, err = inspectLocalArchive(canonical)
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
	return selection, nil
}

func inspectLocalArchive(path string) (*config.PluginMeta, string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer file.Close()
	bounded := &io.LimitedReader{R: file, N: MaxPluginSize + 1}
	digest := sha256.New()
	stream := io.TeeReader(bounded, digest)
	metadata, err := inspectTarball(stream, plugintypes.BinaryName(), runtime.GOOS != goosWindows)
	if err != nil {
		return nil, "", err
	}
	if _, copyErr := io.Copy(io.Discard, stream); copyErr != nil {
		return nil, "", copyErr
	}
	if bounded.N == 0 {
		return nil, "", errors.New("plugin archive is too large")
	}
	return metadata, hex.EncodeToString(digest.Sum(nil)), nil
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
	if selection.folder != nil {
		_, err := pm.installDevPluginFromPath(selection.path, selection)
		return err
	}
	return pm.installNewLocalArchive(selection)
}

func (pm *pluginManager) installNewLocalArchive(selection *localPluginSelection) (err error) {
	id := selection.meta.ID
	ctx, span := pm.beginInstall("path", id, selection.meta.Version)
	defer func() { span.finish(err) }()
	var verification archiveVerification
	verification.digest = selection.digest
	_, err = pm.installPluginArchive(ctx, selection.path, id, "", "", verification, func(current *plugintypes.PluginRecord, metadata *config.PluginMeta) error {
		if !reflect.DeepEqual(selection.meta, metadata) {
			return localSelectionChanged()
		}
		return pm.checkNewLocalPlugin(id, current)
	})
	return err
}
