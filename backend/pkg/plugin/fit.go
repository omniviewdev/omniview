package plugin

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/internal/contractindex"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/contract"
)

// A packaged plugin lists what it uses (contract.json), and this build lists what it offers. A package that uses what
// is not here is refused before anything of it runs or replaces the installed version. One that cannot be judged is
// taken as before.

// maxLacks bounds what a refusal names; the rest is counted.
const maxLacks = 5

// unfitPackage is why a package with these two files does not fit this build, or nil, and whether it was judged and fits.
func unfitPackage(metadata *config.PluginMeta, facts, manifest []byte) (*plugintypes.Unfit, bool) {
	report := contractindex.Judge(contract.Plugin{ID: metadata.ID, Version: metadata.Version}, facts, manifest)
	if !report.Fit.Refuses() {
		return nil, report.Fit == contract.FitFits
	}
	lacks := lacksOf(report, facts)
	return &plugintypes.Unfit{
		Fit: string(report.Fit), Lacks: lacks[:min(len(lacks), maxLacks)], More: max(len(lacks)-maxLacks, 0),
	}, false
}

// lacksOf are the errors of a report about the surfaces of the app and of the SDK, with the revisions where the plugin
// needs a later one.
func lacksOf(report contract.VerifyReport, document []byte) []plugintypes.Lack {
	facts, err := contract.ParseFacts(document)
	if err != nil {
		return nil
	}
	index, err := contractindex.Index()
	if err != nil {
		return nil
	}
	var lacks []plugintypes.Lack
	for _, finding := range report.Findings {
		owner, _, _ := strings.Cut(finding.Surface, "/")
		if finding.Severity != contract.SeverityError || (owner != "host" && owner != contract.IndexOwnerSDK) {
			continue
		}
		lack := plugintypes.Lack{Surface: finding.Surface, Item: finding.Item, Needs: 0, Has: 0}
		if finding.Rule == "K003" {
			at := slices.IndexFunc(facts.Uses, func(use contract.Use) bool { return use.Surface == finding.Surface })
			row := slices.IndexFunc(index.Surfaces, func(row contract.Snapshot) bool { return row.ID == finding.Surface })
			if at >= 0 && row >= 0 {
				lack.Needs, lack.Has = facts.Uses[at].Required, index.Surfaces[row].Revision
			}
		}
		lacks = append(lacks, lack)
	}
	return lacks
}

// fitRefusal is the refusal of a package that does not fit, in the words of the app, with what became of the install.
func (pm *pluginManager) fitRefusal(metadata *config.PluginMeta, unfit plugintypes.Unfit) *apperror.AppError {
	words := contract.Fit(unfit.Fit).Words()
	kind := apperror.TypePluginIncompatible
	if contract.Fit(unfit.Fit) == contract.FitTooNew {
		kind = apperror.TypePluginNeedsNewerOmniview
	}
	kept := "Nothing was installed."
	if pm.installedIdentity(metadata.ID).present {
		kept = "The installed version was kept."
	}
	title := shownName(metadata.Name, metadata.ID) + " " + shownVersion(metadata.Version) + " " + words
	refused := unfitRefusal(&unfit, "")
	return apperror.WrapWithDetail(refused, kind,
		http.StatusUnprocessableEntity, title, kept)
}

// admitFit refuses the package unpacked in folder, relative to the plugins' root, if it does not fit this build.
func (pm *pluginManager) admitFit(ctx context.Context, folder string, metadata *config.PluginMeta) error {
	if unfit, _ := pm.judgeFolder(ctx, folder, metadata); unfit != nil {
		return pm.fitRefusal(metadata, *unfit)
	}
	return nil
}

// judgeFolder is why the package in folder does not fit this build, or nil, and whether it was judged and fits. A file
// of it that cannot be read is not judged.
func (pm *pluginManager) judgeFolder(ctx context.Context, folder string, metadata *config.PluginMeta) (*plugintypes.Unfit, bool) {
	facts, err := pm.readPackaged(folder, archiveFactsFile, contract.MaxIndexBytes)
	var manifest []byte
	if err == nil && facts != nil {
		manifest, err = pm.readPackaged(folder, pluginMetaFile, maxPluginMetadataSize)
	}
	switch {
	case err != nil:
		pm.installLogger().Warnw(ctx, "plugin contract.json cannot be opened, so the plugin was not checked",
			"pluginID", metadata.ID, "errorClass", telemetryutil.ErrorClass(err))
		return nil, false
	case facts == nil:
		return nil, false
	}
	unfit, fits := unfitPackage(metadata, facts, manifest)
	if unfit == nil {
		if _, unread := contract.ParseFacts(facts); unread != nil {
			pm.installLogger().Warnw(ctx, "plugin contract.json cannot be used, so the plugin was not checked",
				"pluginID", metadata.ID)
		}
	}
	return unfit, fits
}

// unfitRefusal is the refusal of a start of a plugin that does not fit, or of one that waits for such a plugin.
func unfitRefusal(unfit *plugintypes.Unfit, waitsFor string) *plugintypes.IncompatibleError {
	// Wire: a window that does not know the mark says the plain sentence, and no protocol numbers.
	return &plugintypes.IncompatibleError{Incompatibility: plugintypes.Incompatibility{
		PluginProtocol: plugintypes.CurrentProtocolVersion, Accepted: plugintypes.AcceptedProtocols(),
		Wire: true, WaitsFor: waitsFor, MinOmniview: nil, Contract: true, Fit: unfit.Fit,
	}, Unfit: unfit}
}

// readPackaged reads a file of an unpacked package, and one byte more than limit at most. A file that is not there, or
// is not a regular one, is nil.
func (pm *pluginManager) readPackaged(folder, name string, limit int) ([]byte, error) {
	path := filepath.Join(folder, name)
	stat, err := pm.pluginsRoot.Stat(path)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !stat.Mode().IsRegular()) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	file, err := pm.pluginsRoot.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, int64(limit)+1))
}
