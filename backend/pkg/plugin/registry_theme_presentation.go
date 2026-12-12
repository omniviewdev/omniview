package plugin

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
)

// GetMarketplaceThemePresentation reads the gallery for the selected registry release.
func (s *MarketplaceRegistryService) GetMarketplaceThemePresentation(ctx context.Context, source, pluginID, version, checksum string) (*registry.ThemePresentation, error) {
	client, err := s.client(ctx, source)
	if err != nil {
		return nil, marketplaceThemeSourceError(err)
	}
	presentation, err := client.GetThemePresentation(ctx, pluginID, version, source, checksum)
	unlock, sourceErr := s.set.pm.lockMarketplaceSource(ctx, source)
	if sourceErr != nil {
		return nil, marketplaceThemeSourceError(sourceErr)
	}
	defer unlock()
	return presentation, marketplaceThemeReadError(err)
}

// GetMarketplaceThemeImage returns a verified PNG data URI for the selected registry release.
func (s *MarketplaceRegistryService) GetMarketplaceThemeImage(ctx context.Context, source, pluginID, version, checksum, family, variant, imageChecksum string) (string, error) {
	client, err := s.client(ctx, source)
	if err != nil {
		return "", marketplaceThemeSourceError(err)
	}
	data, err := client.GetThemeImage(ctx, pluginID, version, source, checksum, family, variant, imageChecksum)
	unlock, sourceErr := s.set.pm.lockMarketplaceSource(ctx, source)
	if sourceErr != nil {
		return "", marketplaceThemeSourceError(sourceErr)
	}
	defer unlock()
	if err != nil {
		return "", marketplaceThemeReadError(err)
	}
	const prefix = "data:image/png;base64,"
	var uri strings.Builder
	uri.Grow(len(prefix) + base64.StdEncoding.EncodedLen(len(data)))
	uri.WriteString(prefix)
	encoder := base64.NewEncoder(base64.StdEncoding, &uri)
	// strings.Builder writes cannot fail.
	_, _ = encoder.Write(data)
	_ = encoder.Close()
	return uri.String(), nil
}

func marketplaceThemeSourceError(err error) error {
	if errors.Is(err, registry.ErrMarketplaceChanged) {
		return marketplaceDownloadError(err)
	}
	return err
}

func marketplaceThemeReadError(err error) error {
	switch {
	case errors.Is(err, registry.ErrMarketplaceChanged):
		return marketplaceDownloadError(err)
	case errors.Is(err, registry.ErrMarketplaceThemeUnsupported):
		return apperror.WrapWithDetail(registry.ErrMarketplaceThemeUnsupported, apperror.TypeValidation, http.StatusUnprocessableEntity,
			"Theme unavailable on this platform", "Choose a release that supports this platform.")
	case errors.Is(err, registry.ErrMarketplaceThemeImageInvalid):
		return registry.ErrMarketplaceThemeImageInvalid
	default:
		return marketplaceRegistryReadError(err)
	}
}
