package registry

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/mod/semver"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	coresettings "github.com/omniviewdev/omniview/internal/settings"
	"github.com/omniviewdev/omniview/internal/version"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
	regclient "github.com/omniviewdev/registry"
)

// AvailablePlugin represents a plugin from the registry, enriched with
// local install status for the desktop app frontend.
type AvailablePlugin struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	IconURL         string   `json:"icon_url"`
	Category        string   `json:"category"`
	Tags            []string `json:"tags"`
	License         string   `json:"license"`
	Official        bool     `json:"official"`
	Featured        bool     `json:"featured"`
	DownloadCount   int64    `json:"download_count"`
	AverageRating   float64  `json:"average_rating"`
	ReviewCount     int64    `json:"review_count"`
	Repository      string   `json:"repository"`
	URL             string   `json:"url"`
	PublisherName   string   `json:"publisher_name"`
	AuthorName      string   `json:"author_name,omitempty"`
	Installed       bool     `json:"installed"`
	InstalledVer    string   `json:"installed_version"`
	LatestVer       string   `json:"latest_version"`
	LatestReleaseAt string   `json:"latest_release_at,omitempty"`
	UpdateAvail     bool     `json:"update_available"`

	// GroupNames, OfferedUntil and Unavailable are set only for a plugin shared with the person.
	GroupNames   []string `json:"group_names,omitempty"`
	OfferedUntil string   `json:"offered_until,omitempty"`
	Unavailable  string   `json:"unavailable,omitempty"`

	// Capabilities are declarations of the latest compatible release. Nil means unrecorded.
	Capabilities *[]string     `json:"capabilities"`
	ThemeSummary *ThemeSummary `json:"theme_summary,omitempty"`
}

// VersionInfo represents a plugin version for the frontend.
type VersionInfo struct {
	Version             string    `json:"version"`
	Channel             string    `json:"channel"`
	Description         string    `json:"description"`
	Changelog           string    `json:"changelog"`
	MinIDEVersion       string    `json:"min_ide_version"`
	MaxIDEVersion       string    `json:"max_ide_version"`
	Capabilities        *[]string `json:"capabilities"` // Preserve unknown (null) through generated JS bindings.
	CreatedAt           string    `json:"created_at"`
	PublishedAt         string    `json:"published_at,omitempty"`
	Compatible          bool      `json:"compatible"`
	CompatibilityReason string    `json:"compatibility_reason"`
	DiscoverySupported  bool      `json:"discovery_supported"`
	ArtifactSize        int64     `json:"artifact_size"`
	ArtifactChecksum    string    `json:"artifact_checksum"`
	// NoVersionYet is set where the release is of the plugin format before this host's, so that no earlier one fits either: it is what a page says of the
	// plugin, and CompatibilityReason why.
	NoVersionYet      string `json:"no_version_yet,omitempty"`
	PlatformAvailable *bool  `json:"platform_available,omitempty"`
	RegistrySource    string `json:"registry_source"`
	// TestNotes says what the testers of a shared build should try.
	TestNotes string `json:"test_notes,omitempty"`
}

// Review represents a plugin review for the frontend.
type Review struct {
	ID        string `json:"id"`
	UserID    uint   `json:"user_id"`
	Rating    int    `json:"rating"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
}

// DownloadStats holds plugin download statistics.
type DownloadStats struct {
	Total      int64       `json:"total"`
	LastMonth  int64       `json:"last_month"`
	LastWeek   int64       `json:"last_week"`
	DailyStats []DailyStat `json:"daily_stats"`
}

// DailyStat is a single day's download count.
type DailyStat struct {
	Date  string `json:"date"`
	Count int64  `json:"count"`
}

// Client wraps the registry client with convenience methods for the desktop app.
type Client struct {
	mu                 sync.RWMutex
	inner              *regclient.Client
	httpClient         *http.Client
	readToken          func(context.Context) (string, error)
	replaceToken       func(ctx context.Context, refused string) (string, error) // Optional.
	baseURL            string                                                    // tracks the current API URL so we can detect changes
	source             string                                                    // opaque identity of the current client, not the configured URL
	keySetting         string
	invalidKey         bool
	logger             logging.Logger
	hostReleaseChannel string
}

// NewClient creates a new registry client.
func NewClient(baseURL string) *Client {
	c := &Client{mu: sync.RWMutex{}, inner: nil, baseURL: baseURL, source: uuid.NewString(), keySetting: "", invalidKey: false, logger: nil, hostReleaseChannel: ""}
	c.inner, c.httpClient = newRegistryClient(baseURL, nil, c)
	return c
}

// NewPrivateClient configures a registry's own verification key and reads its
// token only when sending a direct API request. Redirects never receive it.
func NewPrivateClient(baseURL, key string, readToken func(context.Context) (string, error)) *Client {
	c := new(Client)
	c.readToken = readToken
	c.configureLocked(baseURL, key)
	return c
}

// NewSessionClient is a private client of a registry whose tokens are short-lived. replaceToken is asked once for another
// token when one is refused; it returns the same one when that would not help. The packages are signed with Omniview's keys.
func NewSessionClient(
	baseURL string, readToken func(context.Context) (string, error), replaceToken func(ctx context.Context, refused string) (string, error),
) *Client {
	c := new(Client)
	c.readToken, c.replaceToken = readToken, replaceToken
	c.configureLocked(baseURL, "")
	return c
}

// Username returns the name of the person that the client's token belongs to.
func (c *Client) Username(ctx context.Context) (string, error) {
	const maxBytes = 16 << 10
	client, base, _ := c.httpSnapshot()
	me, err := readRegistry[struct {
		Username string `json:"username"`
	}](ctx, client, base+"/v1/me", maxBytes)
	return me.Data.Username, err
}

// ReadTokenAhead reads the token of a private registry under ctx alone, before a request is made. A keyring may ask a person
// for it, and the time that a request is given must not be running while they answer. A client with no token reads nothing.
func (c *Client) ReadTokenAhead(ctx context.Context) error {
	if c.readToken == nil {
		return nil
	}
	_, err := c.readToken(ctx)
	return err
}

// WithHostReleaseChannel records the host release channel for plugin selection.
func (c *Client) WithHostReleaseChannel(channel string) *Client {
	c.mu.Lock()
	c.hostReleaseChannel = channel
	c.mu.Unlock()
	return c
}

// HostReleaseChannel returns the host release channel.
func (c *Client) HostReleaseChannel() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.hostReleaseChannel
}

// SetBaseURL replaces the underlying client with one pointing at a new API URL.
// No-op if the URL hasn't changed.
func (c *Client) SetBaseURL(baseURL string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.configureLocked(baseURL, c.keySetting)
}

// Configure atomically updates the registry URL and its verification policy.
// An empty key restores the SDK defaults. Invalid custom keys fail closed.
func (c *Client) Configure(baseURL, keySetting string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.configureLocked(baseURL, keySetting)
}

func (c *Client) configureLocked(baseURL, keySetting string) {
	if baseURL == c.baseURL && keySetting == c.keySetting {
		return
	}
	var key ed25519.PublicKey
	invalidKey := false
	if keySetting != "" {
		decoded, err := hex.DecodeString(keySetting)
		invalidKey = err != nil || len(decoded) != ed25519.PublicKeySize
		if invalidKey {
			key = ed25519.PublicKey{0} // Nonempty and invalid; never enable default trust.
		} else {
			key = decoded
		}
	}
	c.baseURL, c.keySetting, c.invalidKey = baseURL, keySetting, invalidKey
	c.inner, c.httpClient = newRegistryClient(baseURL, key, c)
	c.invalidKey = invalidKey || (keySetting != "" && len(c.inner.TrustedPublicKeys()) == 0)
	c.source = uuid.NewString()
}

// BaseURL returns the current registry API URL.
func (c *Client) BaseURL() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.baseURL
}

func (c *Client) snapshot() *regclient.Client {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.inner
}

// registrySnapshot identifies the same origin as the returned immutable client.
// The origin itself may contain credentials and does not cross the binding.
func (c *Client) registrySnapshot() (*regclient.Client, string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.inner, c.source, c.invalidKey
}

// SourceSnapshot returns the opaque verification stamp and API URL from one snapshot.
func (c *Client) SourceSnapshot() (string, string) {
	_, baseURL, source := c.httpSnapshot()
	return source, baseURL
}

func (c *Client) httpSnapshot() (*http.Client, string, string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.httpClient, c.inner.BaseURL(), c.source
}

func newRegistryClient(baseURL string, verificationKey ed25519.PublicKey, owner *Client) (*regclient.Client, *http.Client) {
	if baseURL == "" {
		baseURL = coresettings.DefaultRegistryURL
	}
	// The registry client appends absolute API paths to this string.
	baseURL = strings.TrimRight(baseURL, "/")
	base, _ := url.Parse(baseURL) // Malformed legacy overrides fail when building the request.
	httpClient := &http.Client{
		Timeout:   30 * time.Second, // Preserve the registry client's default.
		Transport: &compatibilityTransport{base: base, next: http.DefaultTransport, owner: owner},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			const maxRedirects = 10 // Match net/http's default redirect policy.
			if len(via) >= maxRedirects {
				return errors.New("stopped after 10 redirects")
			}
			if req.Method != http.MethodGet && req.Method != http.MethodHead && !mayResendBody(via[0].URL, req.URL) {
				return errBodyRedirect
			}
			// A previous CDN URL can carry a signature in its query.
			req.Header.Del("Referer")
			req.Header.Del("Authorization")
			return nil
		},
	}
	inner := regclient.NewClient(regclient.WithBaseURL(baseURL), regclient.WithVerificationKey(verificationKey), regclient.WithHTTPClient(httpClient))
	return inner, httpClient
}

var errBodyRedirect = errors.New("redirect would send the request body to another host")

// A 307 or 308 keeps the method and sends the body again, which only the host it
// was written for may receive. Moving that host from HTTP to HTTPS is allowed.
func mayResendBody(from, to *url.URL) bool {
	if from.Scheme == to.Scheme && from.Host == to.Host {
		return true
	}
	return from.Scheme == "http" && to.Scheme == "https" && from.Hostname() == to.Hostname()
}

// compatibilityTransport only decorates direct registry API requests. Redirects
// and artifact/CDN paths must retain their original (potentially signed) URLs.
type compatibilityTransport struct {
	base  *url.URL
	next  http.RoundTripper
	owner *Client // optional; supplies the logger
}

type artifactRequestKey struct{}

type versionDiscoveryKey struct{}

type versionDiscovery struct {
	supported bool
}

// Each DownloadPlugin call resolves one artifact URL before fetching it.
type artifactRequest struct {
	url      string
	digest   hash.Hash
	maxBytes int64
}

type artifactBody struct {
	io.Reader
	io.Closer
}

// RoundTrip traces every registry request. Only the URL path is recorded (never the
// query, headers or body); artifact/CDN URLs may carry signed material so their
// path is replaced by a fixed token.
func (t *compatibilityTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	artifact, _ := req.Context().Value(artifactRequestKey{}).(*artifactRequest)
	isArtifact := artifact != nil && (artifact.url == req.URL.String() || req.Response != nil)
	path := req.URL.Path
	if isArtifact {
		path = "{artifact}"
	}
	ctx, span := startSpan(req.Context(), "registry.http",
		attribute.String("http.request.method", req.Method),
		attribute.Bool("artifact", isArtifact))
	started := time.Now()
	resp, err := t.roundTrip(req.WithContext(ctx))
	if err == nil && artifact != nil && artifact.digest != nil &&
		req.Header.Get("Range") != "" && resp.StatusCode == http.StatusPartialContent {
		if artifact.maxBytes > 0 {
			// The SDK checks each range and its exact body length. Reject an
			// oversized object before the SDK copies the first range to disk.
			_, total, _ := strings.Cut(resp.Header.Get("Content-Range"), "/")
			if size, _ := strconv.ParseInt(total, 10, 64); size > artifact.maxBytes {
				resp.Body.Close()
				resp, err = nil, ErrArtifactTooLarge
			}
		}
		if err == nil {
			// Hash the same ranged bytes the SDK authenticates, not a later file read.
			resp.Body = artifactBody{io.TeeReader(resp.Body, artifact.digest), resp.Body}
		}
	}
	elapsed := time.Since(started).Milliseconds()
	switch {
	case err != nil:
		t.owner.warn(ctx, "registry request failed", "method", req.Method, "path", path,
			"durationMs", elapsed, "errorClass", telemetryutil.ErrorClass(err))
		endSpan(span, err)
		return resp, err
	case resp.StatusCode >= http.StatusBadRequest:
		t.owner.warn(ctx, "registry request returned non-success status", "method", req.Method, "path", path,
			"status", resp.StatusCode, "durationMs", elapsed)
		span.SetAttributes(attribute.Int("http.response.status_code", resp.StatusCode),
			attribute.String("outcome", "failure"))
		span.SetStatus(otelcodes.Error, "http_status")
		span.End()
	default:
		t.owner.debug(ctx, "registry request", "method", req.Method, "path", path,
			"status", resp.StatusCode, "durationMs", elapsed)
		span.SetAttributes(attribute.Int("http.response.status_code", resp.StatusCode))
		endSpan(span, nil)
	}
	return resp, nil
}

func (t *compatibilityTransport) roundTrip(req *http.Request) (*http.Response, error) {
	artifact, _ := req.Context().Value(artifactRequestKey{}).(*artifactRequest)
	if (artifact != nil && artifact.url == req.URL.String()) ||
		t.base == nil || req.Response != nil ||
		req.URL.Scheme != t.base.Scheme || req.URL.Host != t.base.Host ||
		!strings.HasPrefix(req.URL.EscapedPath(), strings.TrimSuffix(t.base.EscapedPath(), "/")+"/v1/") {
		return t.next.RoundTrip(req)
	}
	clone := req.Clone(req.Context())
	token := ""
	if t.owner != nil && t.owner.readToken != nil &&
		strings.HasPrefix(path.Clean(req.URL.Path), strings.TrimSuffix(t.base.Path, "/")+"/v1/") {
		var err error
		if token, err = t.owner.readToken(req.Context()); err != nil {
			return nil, err
		}
		// Clone the request so net/http cannot forward this Authorization
		// header on a redirect, even to a matching hostname on another port.
		clone.Header.Set("Authorization", "Bearer "+token)
	}
	query := clone.URL.Query()
	if t.owner != nil && t.owner.HostReleaseChannel() == "nightly" {
		query.Set("ignore_ide_compatibility", "true")
	} else {
		query.Set("ide_version", version.CompatibilityVersion())
	}
	discovery, _ := req.Context().Value(versionDiscoveryKey{}).(*versionDiscovery)
	if discovery != nil && req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/versions") {
		query.Set("include_incompatible", "true")
	}
	clone.URL.RawQuery = query.Encode()
	resp, err := t.next.RoundTrip(clone)
	if err == nil && token != "" && resp.StatusCode == http.StatusUnauthorized {
		resp, err = t.retryRefused(clone, resp, token)
	}
	if err == nil && t.owner != nil && t.owner.readToken != nil {
		// Don't let an authenticated endpoint's error body disclose credentials
		// through runtime errors. Only the HTTP status is needed for failures.
		if resp.StatusCode >= http.StatusBadRequest {
			resp.Body.Close()
			resp.Body = http.NoBody
		}
	}
	if err == nil && discovery != nil {
		discovery.supported = resp.Header.Get("X-Omniview-Incompatible-Versions") == "true"
	}
	if err == nil && artifact != nil &&
		(resp.StatusCode == http.StatusFound || resp.StatusCode == http.StatusTemporaryRedirect) {
		artifact.url = resp.Header.Get("Location")
	}
	return resp, err
}

// retryRefused sends a request again with another token, where the client can get one.
func (t *compatibilityTransport) retryRefused(req *http.Request, refused *http.Response, token string) (*http.Response, error) {
	if t.owner.replaceToken == nil || (req.Body != nil && req.Body != http.NoBody && req.GetBody == nil) {
		return refused, nil
	}
	next, err := t.owner.replaceToken(req.Context(), token)
	if err == nil && next == token {
		return refused, nil
	}
	refused.Body.Close()
	if err != nil {
		return nil, err
	}
	again := req.Clone(req.Context())
	if req.GetBody != nil {
		if again.Body, err = req.GetBody(); err != nil {
			return nil, err
		}
	}
	again.Header.Set("Authorization", "Bearer "+next)
	return t.next.RoundTrip(again)
}

const (
	// pluginsPageSize is the page size used when listing or searching plugins and versions.
	pluginsPageSize = 50
	// reviewsPageSize is the page size used when listing plugin reviews.
	reviewsPageSize = 20
	// downloadStatsDays is the number of days of daily download counts fetched.
	downloadStatsDays = 30
)

// toAvailablePlugin converts a registry Plugin to the frontend-facing AvailablePlugin.
func toAvailablePlugin(p regclient.Plugin, nightly bool) AvailablePlugin {
	publishedAt := ""
	if p.LatestReleaseAt != nil {
		publishedAt = p.LatestReleaseAt.UTC().Format(time.RFC3339Nano)
	}
	offeredUntil := ""
	if p.OfferedUntil != nil {
		offeredUntil = p.OfferedUntil.UTC().Format(time.RFC3339)
	}
	var declarations *[]string
	if v := p.Version; v != nil && v.Version == p.LatestVersion && v.Capabilities != nil &&
		(nightly || compatibilityReason(v.MinIDEVersion, v.MaxIDEVersion) == "") {
		capabilities := v.Capabilities
		declarations = &capabilities
	}
	return AvailablePlugin{
		ID:              p.ID,
		Name:            p.Name,
		Description:     p.Description,
		IconURL:         p.IconURL,
		Category:        p.Category,
		Tags:            p.Tags,
		License:         p.License,
		Official:        p.Official,
		Featured:        p.Featured,
		DownloadCount:   p.DownloadCount,
		AverageRating:   p.AverageRating,
		ReviewCount:     p.ReviewCount,
		Repository:      p.Repository,
		URL:             p.URL,
		PublisherName:   p.PublisherName,
		AuthorName:      p.Author.Name,
		LatestVer:       p.LatestVersion,
		LatestReleaseAt: publishedAt,
		Installed:       false,
		InstalledVer:    "",
		UpdateAvail:     false,
		GroupNames:      p.GroupNames,
		OfferedUntil:    offeredUntil,
		Unavailable:     string(p.Unavailable),
		Capabilities:    declarations,
	}
}

// ListPlugins fetches all available plugins from the registry, paginating
// through results automatically.
//
//nolint:nonamedreturns // Deferred telemetry records the result count and error.
func (c *Client) ListPlugins(ctx context.Context) (plugins []AvailablePlugin, err error) {
	ctx, span := startSpan(ctx, "registry.ListPlugins")
	defer func() {
		span.SetAttributes(attribute.Int("count", len(plugins)))
		endSpan(span, err)
	}()
	plugins, _, err = c.fetchAllPlugins(ctx, catalogQuery())
	return plugins, err
}

// ListSharedPlugins is ListPlugins for the registry of plugins shared with a person. signInRequired means that a member of
// a publisher would see more after signing in again.
//
//nolint:nonamedreturns // Deferred telemetry records the result count and error.
func (c *Client) ListSharedPlugins(ctx context.Context) (plugins []AvailablePlugin, signInRequired bool, err error) {
	ctx, span := startSpan(ctx, "registry.ListSharedPlugins")
	defer func() {
		span.SetAttributes(attribute.Int("count", len(plugins)))
		endSpan(span, err)
	}()
	return c.fetchAllPlugins(ctx, catalogQuery())
}

func catalogQuery() url.Values {
	return url.Values{"per_page": {strconv.Itoa(pluginsPageSize)}, "summary": {"true"}}
}

// fetchAllPlugins walks through all pages and decodes the registry's theme summary extension.
func (c *Client) fetchAllPlugins(ctx context.Context, query url.Values) ([]AvailablePlugin, bool, error) {
	const maxCatalogPageBytes = 16 << 20
	client, base, _ := c.httpSnapshot()
	nightly := c.HostReleaseChannel() == "nightly"
	var all []AvailablePlugin
	for page := 1; ; page++ {
		query.Set("page", strconv.Itoa(page))
		result, err := readRegistry[[]catalogListing](ctx, client, base+"/v1/plugins?"+query.Encode(), maxCatalogPageBytes)
		if err != nil {
			c.warn(ctx, "registry list page failed", "page", page, "errorClass", telemetryutil.ErrorClass(err))
			return nil, false, fmt.Errorf("listing plugins (page %d): %w", page, err)
		}
		if c.replaceToken != nil && result.Data == nil {
			// An empty list says that nothing is shared any more, so it has to be one.
			return nil, false, errors.New("the registry answered no list")
		}
		trace.SpanFromContext(ctx).AddEvent("page",
			trace.WithAttributes(attribute.Int("page", page), attribute.Int("items", len(result.Data))))
		c.debug(ctx, "registry list page", "page", page, "items", len(result.Data))

		for _, item := range result.Data {
			plugin := toAvailablePlugin(item.Plugin, nightly)
			if plugin.Capabilities != nil {
				plugin.ThemeSummary = item.ThemeSummary
			}
			all = append(all, plugin)
		}

		if result.Pagination == nil || page >= int(result.Pagination.TotalPages) {
			return all, result.SignInRequired, nil
		}
	}
}

// SearchPlugins searches plugins with filters, paginating through all results.
//
//nolint:nonamedreturns // Deferred telemetry records the result count and error.
func (c *Client) SearchPlugins(
	ctx context.Context, query, category, sort string,
) (plugins []AvailablePlugin, err error) {
	// The query text is user input and is never exported; only its presence is.
	ctx, span := startSpan(ctx, "registry.SearchPlugins",
		attribute.Bool("has_query", query != ""), attribute.Bool("has_category", category != ""),
		attribute.Bool("has_sort", sort != ""))
	defer func() {
		span.SetAttributes(attribute.Int("count", len(plugins)))
		endSpan(span, err)
	}()
	options := catalogQuery()
	if query != "" {
		options.Set("q", query)
	}
	if category != "" {
		options.Set("category", category)
	}
	if sort != "" {
		options.Set("order_field", sort)
		options.Set("order_direction", "desc")
	}
	plugins, _, err = c.fetchAllPlugins(ctx, options)
	return plugins, err
}

// GetPluginReadme fetches the readme for a plugin.
//
//nolint:nonamedreturns // Deferred telemetry records the result size and error.
func (c *Client) GetPluginReadme(ctx context.Context, pluginID string) (readme string, err error) {
	ctx, span := startSpan(ctx, "registry.GetPluginReadme", attribute.String("plugin_id", pluginID))
	defer func() {
		span.SetAttributes(attribute.Int("bytes", len(readme)))
		endSpan(span, err)
	}()
	p, err := c.snapshot().GetPlugin(ctx, pluginID)
	if err != nil {
		return "", fmt.Errorf("getting plugin readme: %w", err)
	}
	return p.Readme, nil
}

// LatestChannelRelease asks the registry for the highest compatible release
// without paging through history. An active stream with no eligible build can
// return stable instead; callers following a stream must check Channel.
func (c *Client) LatestChannelRelease(ctx context.Context, pluginID, channel string) (VersionInfo, error) {
	const maxReleaseBytes = 1 << 20
	client, base, source := c.httpSnapshot()
	endpoint := base + "/v1/plugins/" + url.PathEscape(pluginID) + "/latest-version?channel=" + url.QueryEscape(channel)
	result, err := readRegistry[regclient.PluginVersion](ctx, client, endpoint, maxReleaseBytes)
	if err != nil {
		return VersionInfo{}, err
	}
	if result.Data.PluginID != "" && result.Data.PluginID != pluginID {
		return VersionInfo{}, ErrRegistryChanged
	}
	return projectVersion(result.Data, source, regclient.CurrentPlatform(), false, c.HostReleaseChannel() == "nightly"), nil
}

// GetPluginVersions fetches version history for a plugin.
//
//nolint:nonamedreturns // Deferred telemetry records the result count and error.
func (c *Client) GetPluginVersions(ctx context.Context, pluginID, channel string) (versions []VersionInfo, err error) {
	ctx, span := startSpan(ctx, "registry.GetPluginVersions", attribute.String("plugin_id", pluginID))
	defer func() {
		span.SetAttributes(attribute.Int("count", len(versions)))
		endSpan(span, err)
	}()
	discovery := &versionDiscovery{}
	ctx = context.WithValue(ctx, versionDiscoveryKey{}, discovery)
	inner, source, _ := c.registrySnapshot()
	opts := &regclient.ListOptions{Page: 1, PerPage: pluginsPageSize}
	if channel != "stable" {
		opts.Channel = channel
	}
	versions = make([]VersionInfo, 0)
	platform := regclient.CurrentPlatform()
	nightly := c.HostReleaseChannel() == "nightly"
	for {
		result, err := inner.ListVersions(ctx, pluginID, opts)
		if err != nil {
			c.warn(ctx, "registry versions page failed", "pluginID", pluginID, "page", opts.Page,
				"errorClass", telemetryutil.ErrorClass(err))
			return nil, fmt.Errorf("listing plugin versions (page %d): %w", opts.Page, err)
		}
		trace.SpanFromContext(ctx).AddEvent("page",
			trace.WithAttributes(attribute.Int("page", opts.Page), attribute.Int("items", len(result.Items))))
		for _, v := range result.Items {
			versions = append(versions, projectVersion(v, source, platform, discovery.supported, nightly))
		}
		if result.Pagination == nil || opts.Page >= int(result.Pagination.TotalPages) {
			break
		}
		opts.Page++
	}
	sort.SliceStable(versions, func(i, j int) bool {
		return semver.Compare("v"+versions[i].Version, "v"+versions[j].Version) > 0
	})
	return versions, nil
}

// GetPluginVersionsPage reads one page. Page zero is a small recommendation
// window; it returns no release notes and never walks the remaining history.
func (c *Client) GetPluginVersionsPage(ctx context.Context, pluginID, channel string, page int) ([]VersionInfo, bool, error) {
	discovery := &versionDiscovery{supported: false}
	ctx = context.WithValue(ctx, versionDiscoveryKey{}, discovery)
	inner, source, _ := c.registrySnapshot()
	header := page == 0
	pageSize := 20
	if header {
		page, pageSize = 1, 8
	}
	if channel == "stable" {
		channel = ""
	}
	options := new(regclient.ListOptions)
	options.Page, options.PerPage, options.Channel, options.Summary = page, pageSize, channel, header
	result, err := inner.ListVersions(ctx, pluginID, options)
	if err != nil {
		return nil, false, err
	}
	platform := regclient.CurrentPlatform()
	nightly := c.HostReleaseChannel() == "nightly"
	versions := make([]VersionInfo, 0, len(result.Items))
	for _, item := range result.Items {
		if header {
			item.Changelog = ""
		}
		versions = append(versions, projectVersion(item, source, platform, discovery.supported, nightly))
	}
	more := len(versions) >= pageSize // Legacy registries may omit pagination.
	if result.Pagination != nil {
		more = len(versions) != 0 && page < int(result.Pagination.TotalPages)
	}
	return versions, more, nil
}

func projectVersion(v regclient.PluginVersion, source, platform string, discovered, nightly bool) VersionInfo {
	reason, headline := "", ""
	compatible := true
	if !nightly {
		reason = compatibilityReason(v.MinIDEVersion, v.MaxIDEVersion)
		if builtForOlder(v) {
			headline, reason = NoVersionYet, cmp.Or(reason, olderReason(v.MinIDEVersion))
		}
		compatible = reason == ""
		// What is not known refuses nothing.
		if compatible && v.MinIDEVersion == "" && v.MaxIDEVersion == "" {
			reason = "No minimum Omniview declared."
		}
	}
	var platformAvailable *bool
	artifact, available := v.Artifacts[platform]
	if v.Artifacts != nil {
		platformAvailable = &available
	}
	var declarations *[]string
	if v.Capabilities != nil {
		capabilities := v.Capabilities
		declarations = &capabilities
	}
	checksum := ""
	if IsArtifactChecksum(artifact.Checksum) {
		checksum = artifact.Checksum
	}
	published := ""
	if v.PublishedAt != nil {
		published = v.PublishedAt.UTC().Format(time.RFC3339)
	}
	return VersionInfo{
		Version: v.Version, Channel: v.Channel, Description: v.Description, Changelog: v.Changelog,
		MinIDEVersion: v.MinIDEVersion, MaxIDEVersion: v.MaxIDEVersion, Capabilities: declarations,
		CreatedAt: v.CreatedAt.Format("2006-01-02T15:04:05Z"), PublishedAt: published, Compatible: compatible,
		CompatibilityReason: reason, DiscoverySupported: discovered, ArtifactSize: artifact.Size,
		PlatformAvailable: platformAvailable, ArtifactChecksum: checksum, RegistrySource: source, NoVersionYet: headline,
		TestNotes: v.TestNotes,
	}
}

// resourceWireHost is the first Omniview that speaks today's resource wire and reads today's manifest.
const resourceWireHost = "v0.37.0"

// NoVersionYet is what a person is told of a release built for the plugin format before this host's.
const NoVersionYet = "No version for Omniview 0.37 yet"

// RunsProcess reports a capability that is more than pages and declarations. A name the SDK no longer has, such as
// Flux's "tools", was served by a process.
func RunsProcess(name string) bool {
	return name != string(capability.UI) && !capability.Capability(name).IsData()
}

// OlderFormat reports a stable release published with no minimum, or with one before resourceWireHost: one that runs a process was built for the older
// plugin format. Other channels publish builds of work in progress with older minimums.
func OlderFormat(channel, minimum string) bool {
	return (channel == "" || channel == "stable") && (minimum == "" || semver.Compare("v"+minimum, resourceWireHost) < 0)
}

// builtForOlder reports a release with a process of the older format. Unrecorded capabilities are those of an old release.
func builtForOlder(v regclient.PluginVersion) bool {
	return OlderFormat(v.Channel, v.MinIDEVersion) && (v.Capabilities == nil || slices.ContainsFunc(v.Capabilities, RunsProcess))
}

// olderReason says why such a release does not run here, with the minimum that its publisher declared.
func olderReason(minimum string) string {
	if minimum == "" {
		return "Built for an older Omniview (no minimum declared)"
	}
	return "Built for an older Omniview (minimum " + minimum + ")"
}

// IsArtifactChecksum accepts the canonical SHA-256 string used by signed registry downloads.
func IsArtifactChecksum(checksum string) bool {
	if len(checksum) != sha256.Size*2 {
		return false
	}
	for i := range len(checksum) {
		ch := checksum[i]
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return false
		}
	}
	return true
}

// CheckUpdates asks in one request which installed plugins have a release this
// host can install. It returns the source that answered, like the other reads.
//
//nolint:nonamedreturns // Deferred telemetry records the returned error.
func (c *Client) CheckUpdates(
	ctx context.Context, plugins []regclient.InstalledPlugin,
) (updates []regclient.PluginUpdate, source string, err error) {
	ctx, span := startSpan(ctx, "registry.CheckUpdates", attribute.Int("count", len(plugins)))
	defer func() { endSpan(span, err) }()
	inner, source, _ := c.registrySnapshot()
	updates, err = inner.CheckUpdates(ctx, regclient.CurrentPlatform(), plugins)
	if errors.Is(err, errBodyRedirect) {
		// The per-plugin reads can follow this redirect, so ask that way.
		err = fmt.Errorf("%w: %w", regclient.ErrUpdateCheckUnsupported, errBodyRedirect)
	}
	return updates, source, err
}

// Compatible reports whether this host can run a release with these IDE bounds.
func (c *Client) Compatible(minimum, maximum string) bool {
	return c.HostReleaseChannel() == "nightly" || compatibilityReason(minimum, maximum) == ""
}

// ListChannels returns the active release channels for a plugin.
func (c *Client) ListChannels(ctx context.Context, pluginID string) ([]regclient.PluginChannel, error) {
	return c.snapshot().ListChannels(ctx, pluginID)
}

func compatibilityReason(minimum, maximum string) string {
	host := "v" + version.CompatibilityVersion()
	min, max := "v"+minimum, "v"+maximum
	if (minimum != "" && !validCompatibilityBound(minimum)) || (maximum != "" && !validCompatibilityBound(maximum)) ||
		(minimum != "" && maximum != "" && semver.Compare(min, max) > 0) {
		return "Plugin declares invalid IDE compatibility bounds."
	}
	if minimum != "" && semver.Compare(host, min) < 0 {
		return "Update Omniview to " + minimum + " or newer."
	}
	if maximum != "" && semver.Compare(host, max) > 0 {
		return "Plugin supports Omniview " + maximum + " or older."
	}
	return ""
}

func validCompatibilityBound(bound string) bool {
	core := strings.SplitN(strings.SplitN(bound, "-", 2)[0], "+", 2)[0]
	return strings.Count(core, ".") == 2 && semver.IsValid("v"+bound)
}

// GetPluginReviews fetches reviews for a plugin.
//
//nolint:nonamedreturns // Deferred telemetry records the result count and error.
func (c *Client) GetPluginReviews(ctx context.Context, pluginID string, page int) (reviews []Review, err error) {
	ctx, span := startSpan(ctx, "registry.GetPluginReviews",
		attribute.String("plugin_id", pluginID), attribute.Int("page", page))
	defer func() {
		span.SetAttributes(attribute.Int("count", len(reviews)))
		endSpan(span, err)
	}()
	result, err := c.snapshot().ListReviews(ctx, pluginID, &regclient.ListOptions{
		Page:           page,
		PerPage:        reviewsPageSize,
		OrderField:     "",
		OrderDirection: "",
		Search:         "",
		Category:       "",
		Featured:       false,
	})
	if err != nil {
		return nil, fmt.Errorf("listing plugin reviews: %w", err)
	}

	reviews = make([]Review, len(result.Items))
	for i, r := range result.Items {
		reviews[i] = Review{
			ID:        r.ID,
			UserID:    r.UserID,
			Rating:    r.Rating,
			Title:     r.Title,
			Body:      r.Body,
			CreatedAt: r.CreatedAt.Format("2006-01-02T15:04:05Z"),
		}
	}
	return reviews, nil
}

// GetPluginDownloadStats fetches download statistics.
//
//nolint:nonamedreturns // Deferred telemetry records the returned error.
func (c *Client) GetPluginDownloadStats(ctx context.Context, pluginID string) (stats *DownloadStats, err error) {
	ctx, span := startSpan(ctx, "registry.GetPluginDownloadStats",
		attribute.String("plugin_id", pluginID), attribute.Int("days", downloadStatsDays))
	defer func() { endSpan(span, err) }()
	daily, err := c.snapshot().GetDailyDownloads(ctx, pluginID, downloadStatsDays)
	if err != nil {
		return nil, fmt.Errorf("getting download stats: %w", err)
	}

	stats = &DownloadStats{
		Total:      0,
		LastMonth:  0,
		LastWeek:   0,
		DailyStats: make([]DailyStat, len(daily)),
	}
	for i, d := range daily {
		stats.DailyStats[i] = DailyStat{
			Date:  d.Date,
			Count: d.Count,
		}
		stats.Total += d.Count
	}
	return stats, nil
}

// ErrRegistryChanged reports that a selection came from a different registry.
var ErrRegistryChanged = errors.New("registry changed")

// ErrInvalidRegistryKey means the configured public key cannot verify a package.
var ErrInvalidRegistryKey = errors.New("invalid registry verification key")

// ErrArtifactTooLarge reports an artifact exceeding the caller's download budget.
var ErrArtifactTooLarge = errors.New("registry artifact exceeds the download limit")

// DownloadPlugin returns the temporary archive and the digest authenticated by the registry download.
func (c *Client) DownloadPlugin(ctx context.Context, pluginID, version string) (string, string, error) {
	return c.DownloadPluginFromSource(ctx, pluginID, version, "")
}

// DownloadPluginFromSource optionally requires the registry that listed the selected release.
// Both the comparison and signed download use one immutable client.
func (c *Client) DownloadPluginFromSource(ctx context.Context, pluginID, version, expectedSource string) (string, string, error) {
	return c.downloadPluginFromSource(ctx, pluginID, version, expectedSource, 0)
}

// DownloadPluginFromSourceBounded verifies the release and caps its archive size before reading the ranges.
func (c *Client) DownloadPluginFromSourceBounded(ctx context.Context, pluginID, version, expectedSource string, maxBytes int64) (string, string, error) {
	return c.downloadPluginFromSource(ctx, pluginID, version, expectedSource, maxBytes)
}

//nolint:nonamedreturns // Deferred telemetry records the returned error.
func (c *Client) downloadPluginFromSource(ctx context.Context, pluginID, version, expectedSource string, maxBytes int64) (path, digest string, err error) {
	ctx, span := startSpan(ctx, "registry.DownloadPlugin",
		attribute.String("plugin_id", pluginID), attribute.String("version", version))
	defer func() { endSpan(span, err) }()
	inner, source, invalidKey := c.registrySnapshot()
	if expectedSource != "" && expectedSource != source {
		return "", "", ErrRegistryChanged
	}
	if invalidKey {
		return "", "", ErrInvalidRegistryKey
	}
	artifact := &artifactRequest{url: "", digest: sha256.New(), maxBytes: maxBytes}
	ctx = context.WithValue(ctx, artifactRequestKey{}, artifact)
	path, err = inner.DownloadPlugin(ctx, pluginID, version)
	if err != nil {
		return path, "", err
	}
	if info, statErr := os.Stat(path); statErr == nil {
		span.SetAttributes(attribute.Int64("bytes", info.Size()))
		c.debug(ctx, "registry artifact downloaded", "pluginID", pluginID, "version", version, "bytes", info.Size())
	}
	return path, hex.EncodeToString(artifact.digest.Sum(nil)), nil
}
