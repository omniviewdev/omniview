package plugin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	pkgsettings "github.com/omniviewdev/plugin-sdk/settings"
	regclient "github.com/omniviewdev/registry"
)

const (
	galleryVersion = "1.0.0"
	galleryPath    = "/v1/plugins/" + themeOwner + "/versions/" + galleryVersion + "/theme"
	galleryImage   = galleryPath + "/arctic/dark.png"
	galleryArchive = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	gallerySecret  = "test-gallery-secret"
)

func galleryTestService(t *testing.T, endpoint string) *MarketplaceRegistryService {
	t.Helper()
	pm := newTestManager(t)
	pm.registryClient = registry.NewClient(endpoint)
	pm.marketplaceRegistries = newMarketplaceRegistrySet(pm, &registryTestVault{items: make(map[string]string)})
	return &MarketplaceRegistryService{set: pm.marketplaceRegistries, authorize: func(context.Context) bool { return true }}
}

func galleryTestMetadata(checksum, imageChecksum string) string {
	return fmt.Sprintf(`{"success":true,"data":{"artifact_checksum":%q,"families":[{"id":"arctic","variants":[{"id":"dark","preview_sha256":%q,"preview_url":"https://example.invalid/theme.png?signature=%s"}]}]}}`, checksum, imageChecksum, gallerySecret)
}

func galleryTestPNG(t *testing.T, width, height int, shade uint8) []byte {
	t.Helper()
	picture := image.NewGray(image.Rect(0, 0, width, height))
	picture.SetGray(0, 0, color.Gray{Y: shade})
	var data bytes.Buffer
	require.NoError(t, png.Encode(&data, picture))
	return data.Bytes()
}

func galleryTestDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestMarketplaceThemeGalleryMetadataPinsRelease(t *testing.T) {
	imageChecksum := strings.Repeat("b", 64)
	for _, tc := range []struct {
		name, body string
		status     int
		wantError  error
	}{
		{"published gallery", galleryTestMetadata(galleryArchive, imageChecksum), http.StatusOK, nil},
		{"published release without gallery", `{"success":true,"data":null}`, http.StatusOK, nil},
		{"legacy registry without endpoint", "", http.StatusNotFound, nil},
		{"withdrawn release", gallerySecret, http.StatusConflict, registry.ErrMarketplaceChanged},
		{"unsupported architecture", gallerySecret, http.StatusUnprocessableEntity, registry.ErrMarketplaceThemeUnsupported},
		{"absent platform checksum", galleryTestMetadata("", imageChecksum), http.StatusOK, registry.ErrMarketplaceThemeUnsupported},
		{"changed archive", galleryTestMetadata(strings.Repeat("c", 64), imageChecksum), http.StatusOK, registry.ErrMarketplaceChanged},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				assert.Equal(t, galleryPath, r.URL.Path)
				assert.Equal(t, regclient.CurrentPlatform(), r.URL.Query().Get("arch"))
				assert.Equal(t, galleryArchive, r.URL.Query().Get("archive"))
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprint(w, tc.body)
			}))
			t.Cleanup(server.Close)
			service := galleryTestService(t, server.URL)
			source := service.set.pm.primaryMarketplace().Source
			_, err := service.GetMarketplaceThemePresentation(t.Context(), source, themeOwner, galleryVersion, "")
			require.ErrorIs(t, err, registry.ErrMarketplaceChanged)
			require.Zero(t, requests.Load(), "an unpinned gallery must not make an HTTP request")

			metadata, err := service.GetMarketplaceThemePresentation(t.Context(), source, themeOwner, galleryVersion, galleryArchive)
			if tc.wantError != nil {
				require.ErrorIs(t, err, tc.wantError)
				require.NotContains(t, err.Error(), gallerySecret)
				require.Nil(t, metadata)
				return
			}
			require.NoError(t, err)
			if tc.name != "published gallery" {
				require.Nil(t, metadata)
				return
			}
			require.Equal(t, imageChecksum, metadata.Families[0].Variants[0].PreviewSHA256)
			encoded, err := json.Marshal(metadata)
			require.NoError(t, err)
			require.NotContains(t, string(encoded), gallerySecret)
		})
	}
}

func TestMarketplaceThemeGalleryImageVerifiesPNG(t *testing.T) {
	valid := galleryTestPNG(t, 1280, 1, 0)
	digest := galleryTestDigest(valid)
	oversized := make([]byte, (512<<10)+1)
	copy(oversized, valid)
	for _, tc := range []struct {
		name, contentType string
		data              []byte
		chunked           bool
		wantError         error
	}{
		{"verified PNG", "image/png", valid, false, nil},
		{"changed PNG", "image/png", galleryTestPNG(t, 1280, 1, 255), false, registry.ErrMarketplaceChanged},
		{"malformed PNG", "image/png", []byte("not a PNG"), false, registry.ErrMarketplaceThemeImageInvalid},
		{"wrong content type", "image/svg+xml", valid, false, registry.ErrMarketplaceThemeImageInvalid},
		{"wrong width", "image/png", galleryTestPNG(t, 1279, 1, 0), false, registry.ErrMarketplaceThemeImageInvalid},
		{"excess height", "image/png", galleryTestPNG(t, 1280, 2401, 0), false, registry.ErrMarketplaceThemeImageInvalid},
		{"oversized chunked response", "image/png", oversized, true, registry.ErrMarketplaceThemeImageInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantDigest := galleryTestDigest(tc.data)
			if errors.Is(tc.wantError, registry.ErrMarketplaceChanged) {
				wantDigest = digest
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, galleryImage, r.URL.Path)
				assert.Equal(t, regclient.CurrentPlatform(), r.URL.Query().Get("arch"))
				assert.Equal(t, galleryArchive, r.URL.Query().Get("archive"))
				assert.Equal(t, wantDigest, r.URL.Query().Get("image"))
				w.Header().Set("Content-Type", tc.contentType)
				if tc.chunked {
					assert.NoError(t, http.NewResponseController(w).Flush())
				}
				_, _ = w.Write(tc.data)
			}))
			t.Cleanup(server.Close)
			service := galleryTestService(t, server.URL)
			source := service.set.pm.primaryMarketplace().Source
			uri, err := service.GetMarketplaceThemeImage(t.Context(), source, themeOwner, galleryVersion, galleryArchive, "arctic", "dark", wantDigest)
			if tc.wantError != nil {
				require.ErrorIs(t, err, tc.wantError)
				require.Empty(t, uri)
				return
			}
			require.NoError(t, err)
			require.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(valid), uri)
		})
	}
}

func TestMarketplaceThemeGalleryRejectsImageURLsAndRedirects(t *testing.T) {
	var originRequests, redirectRequests atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		redirectRequests.Add(1)
	}))
	t.Cleanup(remote.Close)
	pngBytes := galleryTestPNG(t, 1280, 1, 0)
	checksum := galleryTestDigest(pngBytes)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originRequests.Add(1)
		switch r.URL.Path {
		case galleryPath:
			http.SetCookie(w, &http.Cookie{Name: "session", Value: gallerySecret})
			_, _ = fmt.Fprint(w, galleryTestMetadata(galleryArchive, checksum))
		case galleryImage:
			assert.Empty(t, r.Header.Get("Cookie"))
			http.Redirect(w, r, remote.URL+"?signature="+gallerySecret, http.StatusTemporaryRedirect)
		default:
			t.Errorf("unexpected gallery path %q", r.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	service := galleryTestService(t, server.URL)
	source := service.set.pm.primaryMarketplace().Source
	_, err := service.GetMarketplaceThemeImage(t.Context(), source, themeOwner, galleryVersion, galleryArchive, remote.URL, "dark", checksum)
	require.ErrorIs(t, err, registry.ErrMarketplaceThemeImageInvalid)
	require.Zero(t, originRequests.Load())
	_, err = service.GetMarketplaceThemePresentation(t.Context(), source, themeOwner, galleryVersion, galleryArchive)
	require.NoError(t, err)
	uri, err := service.GetMarketplaceThemeImage(t.Context(), source, themeOwner, galleryVersion, galleryArchive, "arctic", "dark", checksum)
	require.Error(t, err)
	require.NotContains(t, err.Error(), gallerySecret)
	require.Empty(t, uri)
	require.Zero(t, redirectRequests.Load())
}

func TestMarketplaceThemeGalleryFencesSourceChanges(t *testing.T) {
	data := galleryTestPNG(t, 1280, 1, 0)
	digest := galleryTestDigest(data)
	for _, kind := range []string{"primary", "private"} {
		for _, readImage := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/image=%t", kind, readImage), func(t *testing.T) {
				ready := make(chan struct{})
				var revoke func() error
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					<-ready
					if kind == "private" {
						assert.Equal(t, "Bearer original-token", r.Header.Get("Authorization"))
					}
					assert.NoError(t, revoke())
					if readImage {
						w.Header().Set("Content-Type", "image/png")
						_, _ = w.Write(data)
						return
					}
					_, _ = fmt.Fprint(w, galleryTestMetadata(galleryArchive, digest))
				}))
				t.Cleanup(server.Close)
				service := galleryTestService(t, server.URL)
				ctx := t.Context()
				var source string
				source, revoke = galleryFenceSource(t, service, server.URL, kind == "private")
				close(ready)
				var err error
				if readImage {
					var uri string
					uri, err = service.GetMarketplaceThemeImage(ctx, source, themeOwner, galleryVersion, galleryArchive, "arctic", "dark", digest)
					require.Empty(t, uri)
				} else {
					var metadata *registry.ThemePresentation
					metadata, err = service.GetMarketplaceThemePresentation(ctx, source, themeOwner, galleryVersion, galleryArchive)
					require.Nil(t, metadata)
				}
				var problem *apperror.AppError
				require.ErrorAs(t, err, &problem)
				require.Equal(t, apperror.TypePluginSelectionChanged, problem.Type)
			})
		}
	}
}

func galleryFenceSource(t *testing.T, service *MarketplaceRegistryService, endpoint string, private bool) (string, func() error) {
	t.Helper()
	pm, ctx := service.set.pm, t.Context()
	if private {
		pm.registryClient.SetBaseURL(endpoint + "/primary")
		origin, err := service.set.save("", "Gallery registry", endpoint, "")
		require.NoError(t, err)
		require.NoError(t, service.SetRegistryToken(ctx, origin.Source, "original-token"))
		list, err := service.ListRegistries(ctx)
		require.NoError(t, err)
		source := list.Registries[1].Source
		return source, func() error { return service.SetRegistryToken(ctx, source, "rotated-token") }
	}
	settings := pkgsettings.NewProvider(pkgsettings.ProviderOpts{PluginSettings: []pkgsettings.Category{{
		ID: "developer", Settings: map[string]pkgsettings.Setting{
			"marketplace_url": {ID: "marketplace_url", Type: pkgsettings.Text, Default: endpoint},
		},
	}}})
	pm.settingsProvider = settings
	return pm.primaryMarketplace().Source, func() error {
		return settings.SetSetting("developer.marketplace_url", endpoint+"/changed")
	}
}
