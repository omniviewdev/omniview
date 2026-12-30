package registry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"regexp"

	sdkstate "github.com/omniviewdev/plugin-sdk/pkg/state"
	regclient "github.com/omniviewdev/registry"
)

const (
	maxThemePresentationBytes = 2 << 20
	maxThemeImageBytes        = 512 << 10
	themeImageWidth           = 1280
	maxThemeImageHeight       = 2400
)

var themeSlug = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

// ErrRegistryThemeUnsupported reports that the release has no artifact for this platform.
var ErrRegistryThemeUnsupported = errors.New("registry theme does not support this platform")

// ErrRegistryThemeImageInvalid reports that the registry did not return an admissible PNG.
var ErrRegistryThemeImageInvalid = errors.New("The theme preview image could not be verified.") //nolint:revive,staticcheck // Safe verification message displayed verbatim in the gallery.

// ThemeSummary contains the facets of the compatible theme release in the catalog.
type ThemeSummary struct {
	Contracts    []int    `json:"contracts"`
	Schemes      []string `json:"schemes"`
	HighContrast bool     `json:"high_contrast"`
}

// ThemePresentation is display-only metadata for a published data-only theme.
type ThemePresentation struct {
	Name        string        `json:"name,omitempty"`
	Description string        `json:"description,omitempty"`
	License     string        `json:"license,omitempty"`
	Authors     []string      `json:"authors,omitempty"`
	Families    []ThemeFamily `json:"families"`
}

type ThemeFamily struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Author      string         `json:"author,omitempty"`
	Contract    int            `json:"contract"`
	Variants    []ThemeVariant `json:"variants"`
}

type ThemeVariant struct {
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Scheme        string            `json:"scheme"`
	Contrast      string            `json:"contrast"`
	Swatches      map[string]string `json:"swatches"`
	Warnings      int               `json:"warnings"`
	PreviewSHA256 string            `json:"preview_sha256"`
}

type catalogListing struct {
	regclient.Plugin
	ThemeSummary  *ThemeSummary  `json:"theme_summary"`
	ChannelBuilds []ChannelBuild `json:"channel_builds"`
}

type registryResponse[T any] struct {
	Success    bool                  `json:"success"`
	Data       T                     `json:"data"`
	Message    string                `json:"message"`
	Pagination *regclient.Pagination `json:"pagination"`
	// SignInRequired is only of the registry of plugins shared with a person.
	SignInRequired bool `json:"sign_in_required"`
}

// The published registry client does not model the theme extension. Read its
// typed envelope over the same source-scoped transport without decoding twice.
func readRegistry[T any](ctx context.Context, client *http.Client, endpoint string, limit int64) (registryResponse[T], error) {
	var result registryResponse[T]
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return result, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return result, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return result, &regclient.APIError{StatusCode: resp.StatusCode, Message: http.StatusText(resp.StatusCode)}
	}
	reader := &io.LimitedReader{R: resp.Body, N: limit + 1}
	if err = json.NewDecoder(reader).Decode(&result); err != nil {
		return result, fmt.Errorf("decode registry response: %w", err)
	}
	if reader.N == 0 {
		return result, errors.New("registry response exceeds its size limit")
	}
	if !result.Success {
		return result, &regclient.APIError{StatusCode: resp.StatusCode, Message: result.Message}
	}
	return result, nil
}

func (c *Client) themeReleaseHTTP(pluginID, version, source, checksum string) (*http.Client, string, error) {
	if sdkstate.ValidateComponent(pluginID) != nil || sdkstate.ValidateComponent(version) != nil ||
		!IsArtifactChecksum(checksum) {
		return nil, "", ErrRegistryChanged
	}
	client, base, stamp := c.httpSnapshot()
	if stamp != source {
		return nil, "", ErrRegistryChanged
	}
	// Neither gallery metadata nor images need signed CDN redirects or cookies.
	direct := &http.Client{
		Transport: client.Transport,
		Timeout:   client.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return direct, base + "/v1/plugins/" + url.PathEscape(pluginID) + "/versions/" + url.PathEscape(version) + "/theme", nil
}

func themeHTTPError(err error) error {
	var response *regclient.APIError
	if errors.As(err, &response) {
		switch response.StatusCode {
		case http.StatusConflict:
			return ErrRegistryChanged
		case http.StatusUnprocessableEntity:
			return ErrRegistryThemeUnsupported
		}
	}
	return err
}

// GetThemePresentation reads only the selected release from its selected source.
func (c *Client) GetThemePresentation(ctx context.Context, pluginID, version, source, checksum string) (*ThemePresentation, error) {
	client, endpoint, err := c.themeReleaseHTTP(pluginID, version, source, checksum)
	if err != nil {
		return nil, err
	}
	endpoint += "?arch=" + regclient.CurrentPlatform() + "&archive=" + checksum
	type themeRelease struct {
		ThemePresentation
		ArtifactChecksum string `json:"artifact_checksum"`
	}
	result, err := readRegistry[*themeRelease](ctx, client, endpoint, maxThemePresentationBytes)
	if regclient.IsNotFound(err) {
		return nil, nil //nolint:nilnil // Older registries have no gallery endpoint; the binding returns null without error.
	}
	if err != nil || result.Data == nil {
		return nil, themeHTTPError(err)
	}
	switch result.Data.ArtifactChecksum {
	case "":
		return nil, ErrRegistryThemeUnsupported
	case checksum:
		return &result.Data.ThemePresentation, nil
	default:
		return nil, ErrRegistryChanged
	}
}

// GetThemeImage verifies the bounded PNG for the selected release and variant.
func (c *Client) GetThemeImage(ctx context.Context, pluginID, version, source, checksum, family, variant, imageChecksum string) ([]byte, error) {
	if !themeSlug.MatchString(family) || !themeSlug.MatchString(variant) || !IsArtifactChecksum(imageChecksum) {
		return nil, ErrRegistryThemeImageInvalid
	}
	client, endpoint, err := c.themeReleaseHTTP(pluginID, version, source, checksum)
	if err != nil {
		return nil, err
	}
	// The slug and checksum alphabets need no URL escaping.
	endpoint += "/" + family + "/" + variant + ".png?arch=" + regclient.CurrentPlatform() + "&archive=" + checksum + "&image=" + imageChecksum
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "image/png")
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, themeHTTPError(&regclient.APIError{StatusCode: resp.StatusCode, Message: http.StatusText(resp.StatusCode)})
	}
	if resp.Header.Get("Content-Type") != "image/png" || resp.ContentLength > maxThemeImageBytes {
		return nil, ErrRegistryThemeImageInvalid
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxThemeImageBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > maxThemeImageBytes {
		return nil, ErrRegistryThemeImageInvalid
	}
	digest := sha256.Sum256(data)
	if hex.EncodeToString(digest[:]) != imageChecksum {
		return nil, ErrRegistryChanged
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width != themeImageWidth || config.Height < 1 || config.Height > maxThemeImageHeight {
		return nil, ErrRegistryThemeImageInvalid
	}
	return data, nil
}
