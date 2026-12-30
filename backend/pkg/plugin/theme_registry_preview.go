package plugin

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/omniview/internal/themepack"
	sdkstate "github.com/omniviewdev/plugin-sdk/pkg/state"
	"github.com/omniviewdev/plugin-sdk/pkg/theme"
)

// Leave room for tar framing in addition to the bounded data members.
const maxRegistryThemeArchive = derived.MaxDataPackArchiveBytes + 8<<20

// RegistryThemeSelection identifies the exact artifact displayed in the registry.
type RegistryThemeSelection struct {
	Version          string `json:"version"`
	Channel          string `json:"channel"`
	RegistrySource   string `json:"registrySource"`
	ArtifactChecksum string `json:"artifactChecksum"`
}

// PreviewRegistryTheme returns admitted theme data to the local window without installing the package.
func (s *ThemeService) PreviewRegistryTheme(ctx context.Context, pluginID string, selection RegistryThemeSelection) ([]json.RawMessage, error) {
	if s.AuthorizeUserThemes == nil || !s.AuthorizeUserThemes(ctx) {
		return nil, apperror.Forbidden("Theme preview is unavailable", "Open the registry in a local Omniview window to try a theme.")
	}
	return s.Mgr.PreviewRegistryTheme(keycustody.ByAPerson().Context(ctx), pluginID, selection)
}

func (pm *pluginManager) PreviewRegistryTheme(ctx context.Context, pluginID string, selection RegistryThemeSelection) ([]json.RawMessage, error) {
	if sdkstate.ValidateComponent(pluginID) != nil || sdkstate.ValidateComponent(selection.Version) != nil ||
		!validChannelVersion(selection.Channel, selection.Version) || selection.RegistrySource == "" ||
		!registry.IsArtifactChecksum(selection.ArtifactChecksum) {
		return nil, apperror.New(apperror.TypeValidation, http.StatusUnprocessableEntity,
			"Invalid registry selection", "Choose a published theme release before previewing it.")
	}
	client, _, err := pm.registryClientForSource(ctx, selection.RegistrySource)
	if err != nil {
		return nil, themePreviewDownloadError(err)
	}
	if err = pm.askForToken(ctx, client); err != nil {
		return nil, themePreviewDownloadError(err)
	}
	archive, digest, err := client.DownloadPluginFromSourceBounded(ctx, pluginID, selection.Version, selection.RegistrySource, maxRegistryThemeArchive)
	if archive != "" {
		defer os.Remove(archive)
	}
	if err != nil {
		return nil, themePreviewDownloadError(err)
	}
	if digest != selection.ArtifactChecksum {
		return nil, apperror.New(apperror.TypePluginSelectionChanged, http.StatusConflict,
			"Registry package changed", "Refresh and review the newly published theme before previewing it.")
	}
	families, err := registryThemeFamilies(ctx, archive, digest, pluginID, selection.Version)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if errors.Is(err, errArchiveDigestMismatch) {
		return nil, registryDownloadError(err)
	}
	var refused *apperror.AppError
	if errors.As(err, &refused) && refused.Type == apperror.TypePluginNeedsNewerOmniview {
		return nil, refused
	}
	if err != nil {
		return nil, apperror.WrapWithDetail(err, apperror.TypeValidation, http.StatusUnprocessableEntity,
			"Theme package cannot be previewed", "This release is not a valid data-only theme package.")
	}
	// A trust change during the download or parse revokes the reviewed source.
	unlock, err := pm.lockRegistrySource(ctx, selection.RegistrySource)
	if err != nil {
		return nil, registryDownloadError(err)
	}
	defer unlock()
	return families, nil
}

func themePreviewDownloadError(err error) error {
	if errors.Is(err, registry.ErrArtifactTooLarge) {
		return apperror.WrapWithDetail(err, apperror.TypeValidation, http.StatusUnprocessableEntity,
			"Theme package is too large", "This release exceeds the theme preview size limit.")
	}
	if errors.Is(err, context.Canceled) {
		return apperror.Cancelled()
	}
	var problem *apperror.AppError
	if mapped := registryDownloadError(err); errors.As(mapped, &problem) {
		return mapped
	}
	// Transport errors can include private artifact URLs.
	return apperror.WrapWithDetail(err, apperror.TypeInternal, http.StatusBadGateway,
		"Couldn’t download the theme", "Check that the registry is reachable and try again.")
}

func registryThemeFamilies(ctx context.Context, archive, digest, pluginID, version string) ([]json.RawMessage, error) {
	// Observe the same archive envelope used by installation, but never
	// extract directories, register an owner, or enter an install transaction.
	var entries themeArchiveEntries
	entries.visuals = true
	members := make(map[string][]byte)
	err := readVerifiedPluginArchive(archive, digest, maxRegistryThemeArchive, func(compressed io.Reader) error {
		return readRegistryThemeMembers(ctx, compressed, &entries, members)
	})
	if err != nil {
		return nil, err
	}
	manifest, found := members[pluginMetaFile]
	if !found {
		return nil, errors.New("missing required plugin.yaml")
	}
	meta, err := decodePluginManifest(manifest)
	if err != nil {
		return nil, err
	}
	if meta.ID != pluginID || meta.Version != version || !meta.IsThemeBundle() {
		return nil, errors.New("expected the selected data-only theme release")
	}
	if err = meta.Validate(); err != nil {
		return nil, err
	}
	readMember := func(name string, limit int) ([]byte, error) {
		data, ok := members[name]
		if !ok || len(data) > limit {
			return nil, fmt.Errorf("missing or oversized declared member %q", name)
		}
		return data, nil
	}
	pack, err := themepack.Validate(*meta, func(name string) ([]byte, error) {
		return readMember(name, theme.MaxFileSize)
	})
	if err != nil {
		return nil, err
	}
	if err = entries.validate(*meta, pack.Families, readMember); err != nil {
		return nil, err
	}
	families := make([]json.RawMessage, 0, len(pack.Documents))
	for _, family := range pack.Documents {
		families = append(families, family.JSON)
	}
	return families, nil
}

func readRegistryThemeMembers(ctx context.Context, compressed io.Reader, entries *themeArchiveEntries, members map[string][]byte) error {
	gzipReader, err := gzip.NewReader(compressed)
	if err != nil {
		return err
	}
	defer gzipReader.Close()
	uncompressed := &io.LimitedReader{R: gzipReader, N: maxRegistryThemeArchive + 1}
	tarReader := tar.NewReader(uncompressed)
	for {
		if err = ctx.Err(); err != nil {
			return err
		}
		header, nextErr := tarReader.Next()
		if errors.Is(nextErr, io.EOF) {
			return checkRegistryThemePadding(uncompressed)
		}
		if nextErr != nil {
			return nextErr
		}
		entries.observe(header)
		if entries.err != nil {
			return entries.err
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		data := make([]byte, header.Size)
		if _, err = io.ReadFull(tarReader, data); err != nil {
			return err
		}
		members[strings.TrimPrefix(header.Name, "./")] = data
	}
}

// Verify the gzip trailer and allow tar record padding, not a second payload.
func checkRegistryThemePadding(uncompressed *io.LimitedReader) error {
	var padding [4096]byte
	for {
		n, err := uncompressed.Read(padding[:])
		for _, b := range padding[:n] {
			if b != 0 {
				return errors.New("theme archive contains data after the tar payload")
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) && uncompressed.N != 0 {
				return nil
			}
			if uncompressed.N == 0 {
				return errors.New("theme archive exceeds its decompression limit")
			}
			return err
		}
	}
}
