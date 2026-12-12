// Package preview captures the bundled kit gallery in local Chromium.
package preview

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"strings"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	_ "embed"
)

//go:embed assets/gallery.html.gz
var gallery []byte

//go:embed assets/gallery-licenses.txt
var licenses string

const (
	viewportWidth      = 1280
	viewportHeight     = 2400
	maxPNGBytes        = 512 << 10
	browserStartupTime = 12 * time.Second
	browserSessionTime = 90 * time.Second
	gallerySetupTime   = 10 * time.Second
	galleryCaptureTime = 8 * time.Second
)

// Licenses returns the redistribution notices for the embedded gallery.
func Licenses() string { return licenses }

// Renderer owns one disposable, pipe-connected browser for every variant in a request.
type Renderer struct {
	ctx    context.Context
	render runtime.RemoteObjectID
	close  func()
}

// Open loads the trusted, self-contained gallery in a new timed browser session.
func Open(parent context.Context, executable string) (*Renderer, error) {
	address, err := galleryURL()
	if err != nil {
		return nil, err
	}
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.StartTimeout(browserStartupTime),
		chromedp.Flag("disable-component-update", true),
		chromedp.Flag("disable-gpu", true),
		chromedp.Flag("disable-quic", true),
		chromedp.Flag("font-render-hinting", "none"),
		chromedp.Flag("hide-scrollbars", true),
		chromedp.Flag("host-resolver-rules", "MAP * ~NOTFOUND"),
		chromedp.Flag("lang", "en-US"),
		chromedp.Flag("no-proxy-server", true),
		chromedp.Flag("run-all-compositor-stages-before-draw", true),
	)
	if executable != "" {
		opts = append(opts, chromedp.ExecPath(executable))
	}
	deadline, cancelDeadline := context.WithTimeout(parent, browserSessionTime)
	allocator, cancelAllocator := chromedp.NewExecAllocator(deadline, opts...)
	ctx, cancelTab := chromedp.NewContext(allocator)
	release := func() {
		cancelTab()
		cancelAllocator()
		cancelDeadline()
	}
	if startErr := chromedp.Do(ctx); startErr != nil {
		release()
		return nil, fmt.Errorf("start Chromium (install Chromium or use --browser PATH): %w", startErr)
	}
	setup, cancelSetup := context.WithTimeout(ctx, gallerySetupTime)
	defer cancelSetup()
	if loadErr := loadGallery(setup, address); loadErr != nil {
		release()
		return nil, fmt.Errorf("load embedded ThemeGallery: %w", loadErr)
	}
	function, err := chromedp.Run(setup, chromedp.Evaluate[*runtime.RemoteObject]("globalThis.renderOmniviewThemeGallery"))
	if err != nil {
		release()
		return nil, fmt.Errorf("find embedded ThemeGallery: %w", err)
	}
	if function.ObjectID == "" {
		release()
		return nil, errors.New("embedded ThemeGallery did not initialize")
	}
	return &Renderer{ctx: ctx, render: function.ObjectID, close: release}, nil
}

func loadGallery(ctx context.Context, address string) error {
	// Current Chromium uses URLPattern; the Chromium shipped by Alpine 3.21
	// requires the older wildcard list. Each ignores the other's unknown field.
	type blockedURLs struct {
		network.SetBlockedURLsParams
		URLs []string `json:"urls"`
	}
	block := cdp.Command[blockedURLs, cdp.Empty]{Method: network.CommandSetBlockedURLs}
	if _, err := chromedp.Call(ctx, block, blockedURLs{
		SetBlockedURLsParams: network.SetBlockedURLsParams{URLPatterns: []*network.BlockPattern{{URLPattern: "*://*:*/*", Block: true}}},
		URLs:                 []string{"*://*"},
	}); err != nil {
		return err
	}
	// Fit the whole gallery in the initial surface so capture never resizes the compositor.
	var metrics emulation.SetDeviceMetricsOverrideParams
	metrics.Width, metrics.Height, metrics.DeviceScaleFactor = viewportWidth, viewportHeight, 1
	if _, err := chromedp.Call(ctx, emulation.SetDeviceMetricsOverride, metrics); err != nil {
		return err
	}
	if _, err := chromedp.Call(ctx, emulation.SetTimezoneOverride, emulation.SetTimezoneOverrideParams{TimezoneID: "UTC"}); err != nil {
		return err
	}
	if _, err := chromedp.Call(ctx, emulation.SetLocaleOverride, emulation.SetLocaleOverrideParams{Locale: "en_US"}); err != nil {
		return err
	}
	if _, err := chromedp.Call(ctx, emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{
		Media: "", Features: []*emulation.MediaFeature{{Name: "prefers-reduced-motion", Value: "reduce"}},
	}); err != nil {
		return err
	}
	return chromedp.Do(ctx, chromedp.Navigate(address))
}

func galleryURL() (string, error) {
	compressed, err := gzip.NewReader(bytes.NewReader(gallery))
	if err != nil {
		return "", err
	}
	defer compressed.Close()
	var url strings.Builder
	url.WriteString("data:text/html;base64,")
	encoded := base64.NewEncoder(base64.StdEncoding, &url)
	if _, copyErr := io.Copy(encoded, compressed); copyErr != nil { //nolint:gosec // G110: Only the trusted build-time gallery embed is decompressed.
		return "", copyErr
	}
	if closeErr := encoded.Close(); closeErr != nil {
		return "", closeErr
	}
	return url.String(), nil
}

// Close releases the browser process and its temporary profile.
func (r *Renderer) Close() { r.close() }

type dimensions struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Capture accepts only the strict compiler's completed definition, never an input script or URL.
func (r *Renderer) Capture(definition json.RawMessage) ([]byte, error) {
	ctx, cancel := context.WithTimeout(r.ctx, galleryCaptureTime)
	defer cancel()
	size, err := chromedp.Run(ctx, chromedp.CallFunctionOn[dimensions](
		"function (definition) { return this(definition); }",
		func(params *runtime.CallFunctionOnParams) {
			await := true
			params.AwaitPromise = &await
			params.ObjectID = r.render
		}, definition,
	))
	if err != nil {
		return nil, err
	}
	if size.Width != viewportWidth || size.Height < 1 || size.Height > viewportHeight {
		return nil, fmt.Errorf("unexpected gallery dimensions: %d × %d", size.Width, size.Height)
	}
	var capture page.CaptureScreenshotParams
	capture.Format = page.CaptureScreenshotFormatPng
	capture.Clip = &page.Viewport{X: 0, Y: 0, Width: float64(size.Width), Height: float64(size.Height), Scale: 1}
	image, err := chromedp.Call(ctx, page.CaptureScreenshot, capture)
	if err != nil {
		return nil, err
	}
	if len(image.Data) > maxPNGBytes {
		return nil, fmt.Errorf("gallery PNG exceeds %d bytes", maxPNGBytes)
	}
	config, err := png.DecodeConfig(bytes.NewReader(image.Data))
	if err != nil {
		return nil, err
	}
	if config.Width != size.Width || config.Height != size.Height {
		return nil, fmt.Errorf("unexpected PNG dimensions: %d × %d", config.Width, config.Height)
	}
	return image.Data, nil
}
