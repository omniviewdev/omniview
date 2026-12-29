package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/internal/releasechannel"
	"github.com/omniviewdev/omniview/internal/version"
	wails "github.com/wailsapp/wails/v3/pkg/updater"
	"golang.org/x/mod/semver"
)

// feedBaseURL is the signed feed origin. Release builds keep the default; local lifecycle tests set it with -ldflags -X.
var feedBaseURL = "https://updates.omniview.dev" //nolint:gochecknoglobals // -ldflags -X can set only package variables.

const maxEnvelope = 1 << 20

// product is what a signed payload says it is for.
const product = "omniview"

const defaultDownloadTimeout = 2 * time.Hour

// ErrNoRelease reports a channel without a feed. Its wrapped form is a complete
// sentence because Wails flattens provider errors to text.
var ErrNoRelease = errors.New("No release has been published") //nolint:staticcheck // shown to a person.

type statusError struct {
	code   int
	status string
}

func (e statusError) Error() string { return "update server returned " + e.status }

type IndexEntry struct {
	Channel        string `json:"channel"`
	Branch         string `json:"branch"`
	Status         string `json:"status"`
	DesktopVersion string `json:"desktopVersion"`
}

type ChannelIndex struct {
	Schema      string       `json:"schema"`
	GeneratedAt time.Time    `json:"generatedAt"`
	Channels    []IndexEntry `json:"channels"`
}

type signature struct {
	KeyID     string `json:"keyId"`
	Algorithm string `json:"algorithm"`
	Signature string `json:"signature"`
}
type envelope struct {
	Schema     string      `json:"schema"`
	Payload    string      `json:"payload"`
	Signatures []signature `json:"signatures"`
}
type artifact struct {
	Platform string `json:"platform"`
	Arch     string `json:"arch"`
	Kind     string `json:"kind"`
	Filename string `json:"filename"`
	URL      string `json:"url"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
}
type manifest struct {
	Schema     string    `json:"schema"`
	Product    string    `json:"product"`
	Channel    string    `json:"channel"`
	Version    string    `json:"version"`
	IssuedAt   time.Time `json:"issuedAt"`
	Notes      string    `json:"notes"`
	ReleaseURL string    `json:"releaseUrl"`
	GitSHA     string    `json:"gitSha"`
	// Changes stays raw so that a malformed list cannot fail the manifest.
	Changes   json.RawMessage `json:"changes,omitempty"`
	Artifacts []artifact      `json:"artifacts"`
}

// Provider verifies the signed feed before handing its digest to Wails.
type Provider struct {
	channel, root, base string
	keys                []ed25519.PublicKey
	client              *http.Client
	logger              *log.Logger
	downloadTimeout     time.Duration
	mu                  sync.Mutex
	target              string
	file                string
	started             func()
}

// ServeFile makes Download copy the already downloaded file at path instead of requesting it, running started first.
// An empty path restores the feed.
func (p *Provider) ServeFile(path string, started func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.file, p.started = path, started
}

// NewProvider returns nil when this build is not configured for updates.
// stateRoot must be persistent and private to this installation.
func NewProvider(channel, stateRoot string, logger *log.Logger) (*Provider, error) {
	keys, err := trustedKeys()
	if err != nil {
		return nil, err
	}
	return NewProviderWithConfig(channel, stateRoot, logger, feedBaseURL, keys, http.DefaultClient)
}

// NewProviderWithConfig constructs a provider using the supplied feed and trust configuration.
// stateRoot must be persistent and private to this installation.
func NewProviderWithConfig(channel, stateRoot string, logger *log.Logger, base string, keys []ed25519.PublicKey, client *http.Client) (*Provider, error) {
	if channel == "local" || len(keys) == 0 {
		return nil, nil
	}
	if !releasechannel.Valid(channel) {
		return nil, fmt.Errorf("invalid update channel %q", channel)
	}
	if stateRoot == "" {
		return nil, fmt.Errorf("update state root is empty")
	}
	if !strings.HasPrefix(base, "https://") || strings.HasSuffix(base, "/") || client == nil {
		return nil, fmt.Errorf("invalid update provider configuration")
	}
	for _, key := range keys {
		if len(key) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("invalid update public key")
		}
	}
	if logger == nil {
		logger = log.Default()
	}
	httpClient := *client
	httpClient.Transport = version.Transport(base, client.Transport)
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Provider{channel: channel, root: stateRoot, base: base, keys: keys, client: &httpClient, logger: logger}, nil
}

func (p *Provider) Name() string { return "omniview" }

// SetTarget selects a channel for the next check and download.
func (p *Provider) SetTarget(channel string) error {
	if channel != "" && !releasechannel.Valid(channel) {
		return fmt.Errorf("invalid update channel %q", channel)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if channel == p.channel {
		channel = ""
	}
	p.target = channel
	return nil
}

func (p *Provider) activeTarget() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.target != "" {
		return p.target
	}
	return p.channel
}

// FetchIndex retrieves the unsigned channel index. Individual feeds remain signed.
func (p *Provider) FetchIndex(ctx context.Context) (ChannelIndex, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := p.get(ctx, p.base+"/channels/index.json")
	if err != nil {
		return ChannelIndex{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxEnvelope+1))
	if err != nil {
		return ChannelIndex{}, err
	}
	if len(data) > maxEnvelope {
		return ChannelIndex{}, fmt.Errorf("channel index too large")
	}
	var index ChannelIndex
	if err := json.Unmarshal(data, &index); err != nil || index.Schema != "omniview-channel-index/v1" {
		return ChannelIndex{}, fmt.Errorf("invalid channel index")
	}
	return index, nil
}

func (p *Provider) get(ctx context.Context, url string) (*http.Response, error) {
	if !strings.HasPrefix(url, p.base+"/") || !strings.HasPrefix(p.base, "https://") {
		return nil, fmt.Errorf("invalid update URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, statusError{resp.StatusCode, resp.Status}
	}
	return resp, nil
}

// Check returns the release the active channel offers, or nil when there is none
// to install. On this build's own channel that means newer than
// req.CurrentVersion; on a switched channel any version is offered. Its only side
// effect is advancing the rollback checkpoint, so it can probe without touching
// the Wails updater's state.
func (p *Provider) Check(ctx context.Context, req wails.CheckRequest) (*wails.Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	target := p.activeTarget()
	resp, err := p.get(ctx, p.base+"/channels/"+target+".json")
	if err != nil {
		var status statusError
		if errors.As(err, &status) && status.code == http.StatusNotFound {
			return nil, fmt.Errorf("%w on the %s channel yet.", ErrNoRelease, target) //nolint:revive,staticcheck // Shown to a person.
		}
		return nil, err
	}
	defer resp.Body.Close()
	payload, err := p.open(resp.Body)
	if err != nil {
		return nil, err
	}
	var m manifest
	if err = json.Unmarshal(payload, &m); err != nil {
		return nil, fmt.Errorf("invalid update manifest: %w", err)
	}
	if m.Schema != "omniview-update-manifest/v1" || m.Product != product || m.Channel != target || !releasechannel.ValidVersion(target, m.Version) {
		return nil, fmt.Errorf("invalid update manifest identity or version")
	}
	if err = checkpoint(ctx, p.root, target, m.Version, false); err != nil {
		return nil, err
	}
	if target == p.channel {
		current := strings.TrimPrefix(req.CurrentVersion, "v")
		if !semver.IsValid("v" + current) {
			return nil, fmt.Errorf("invalid current version %q", req.CurrentVersion)
		}
		if semver.Compare("v"+m.Version, "v"+current) <= 0 {
			return nil, nil
		}
	}
	arch := req.Arch
	switch req.Platform {
	case goosDarwin:
		arch = "universal"
	case "linux", "windows":
		if arch != "amd64" {
			p.logger.Printf("unsupported architecture: %s/%s", req.Platform, arch)
			return nil, nil
		}
	default:
		p.logger.Printf("unsupported architecture: %s/%s", req.Platform, arch)
		return nil, nil
	}
	filename := "Omniview_" + m.Version + "_" + req.Platform + "_" + arch
	if req.Platform == goosDarwin {
		filename += ".zip"
	}
	if req.Platform == "windows" {
		filename += ".exe"
	}
	var selected *artifact
	for i := range m.Artifacts {
		a := &m.Artifacts[i]
		if a.Platform == req.Platform && a.Arch == arch && a.Kind == "update" {
			if selected != nil {
				return nil, fmt.Errorf("duplicate update artifact")
			}
			selected = a
		}
	}
	if selected == nil {
		return nil, fmt.Errorf("missing update artifact")
	}
	if selected.Filename != filename || selected.URL != p.base+"/releases/"+target+"/"+m.Version+"/"+filename || selected.Size <= 0 || selected.Size > 1<<30 {
		return nil, fmt.Errorf("invalid update artifact")
	}
	digest, err := hex.DecodeString(selected.SHA256)
	if err != nil || len(digest) != sha256.Size || selected.SHA256 != strings.ToLower(selected.SHA256) {
		return nil, fmt.Errorf("invalid update digest")
	}
	if err = checkpoint(ctx, p.root, target, m.Version, true); err != nil {
		return nil, err
	}
	return &wails.Release{Version: m.Version, Channel: m.Channel, Provider: "", Name: "Omniview " + m.Version, Notes: m.Notes, PublishedAt: m.IssuedAt, Artifact: wails.Artifact{Filename: filename, Filetype: "", Size: selected.Size, Platform: req.Platform, Arch: arch}, Verification: &wails.Verification{DigestAlgo: "sha256", Digest: digest, SignatureAlgo: "", Signature: nil}, Metadata: map[string]any{ReleaseDetailsKey: p.details(&m, target, req.Platform, arch)}}, nil
}

// open reads a signed envelope and returns its payload, once a trusted key vouches for it. What the payload is for is the caller's to check.
func (p *Provider) open(body io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, maxEnvelope+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxEnvelope {
		return nil, errors.New("update envelope too large")
	}
	var env envelope
	if err = json.Unmarshal(data, &env); err != nil || env.Schema != "omniview-update-envelope/v1" {
		return nil, errors.New("invalid update envelope")
	}
	payload, err := base64.StdEncoding.Strict().DecodeString(env.Payload)
	if err != nil {
		return nil, fmt.Errorf("invalid update payload: %w", err)
	}
	verified := false
	for _, key := range p.keys {
		hash := sha256.Sum256(key)
		id := hex.EncodeToString(hash[:8])
		for _, sig := range env.Signatures {
			if sig.KeyID != id || sig.Algorithm != "ed25519" {
				continue
			}
			decoded, invalid := base64.StdEncoding.Strict().DecodeString(sig.Signature)
			if invalid == nil && ed25519.Verify(key, payload, decoded) {
				verified = true
				break
			}
		}
	}
	if !verified {
		return nil, errors.New("no trusted update signature")
	}
	return payload, nil
}

func (p *Provider) details(m *manifest, target, platform, arch string) ReleaseDetails {
	details := ReleaseDetails{GitSHA: "", ReleaseURL: m.ReleaseURL, InstallerURL: "", Changes: parseChanges(m.Changes)}
	if validSHA(m.GitSHA) {
		details.GitSHA = m.GitSHA
	}
	var filename string
	switch platform {
	case goosDarwin:
		filename = "Omniview_" + m.Version + "_darwin_universal.dmg"
	case "windows":
		filename = "Omniview_" + m.Version + "_windows_amd64_setup.exe"
	default:
		return details
	}
	url := p.base + "/releases/" + target + "/" + m.Version + "/" + filename
	for _, a := range m.Artifacts {
		if a.Platform == platform && a.Arch == arch && a.Kind == "installer" && a.Filename == filename && a.URL == url {
			details.InstallerURL = url
		}
	}
	return details
}

func (p *Provider) Download(ctx context.Context, r *wails.Release, dst io.Writer, onProgress func(int64, int64)) error {
	target := p.activeTarget()
	if r == nil || r.Channel != target || !releasechannel.ValidVersion(target, r.Version) || r.Artifact.Size <= 0 || r.Artifact.Size > 1<<30 {
		return fmt.Errorf("invalid update release")
	}
	a := r.Artifact
	name := "Omniview_" + r.Version + "_" + a.Platform + "_" + a.Arch
	switch {
	case a.Platform == goosDarwin && a.Arch == "universal":
		name += ".zip"
	case a.Platform == "windows" && a.Arch == "amd64":
		name += ".exe"
	case a.Platform == "linux" && a.Arch == "amd64":
	default:
		return fmt.Errorf("invalid update platform")
	}
	if a.Filename != name {
		return fmt.Errorf("invalid update filename")
	}
	p.mu.Lock()
	file, started := p.file, p.started
	p.mu.Unlock()
	if file != "" {
		started()
		source, err := os.Open(file)
		if err != nil {
			return err
		}
		defer source.Close()
		_, err = io.Copy(dst, source)
		return err
	}
	timeout := p.downloadTimeout
	if timeout <= 0 {
		timeout = defaultDownloadTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	const chunkSize int64 = 16 << 20
	url := p.base + "/releases/" + target + "/" + r.Version + "/" + name
	buf := make([]byte, 32*1024)
	var total int64
	for total < a.Size {
		start := total
		end := start + chunkSize - 1
		if end >= a.Size {
			end = a.Size - 1
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
		req.Header.Set("Accept-Encoding", "identity")
		resp, err := p.client.Do(req)
		if err != nil {
			return err
		}
		expected := fmt.Sprintf("bytes %d-%d/%d", start, end, a.Size)
		if resp.StatusCode != http.StatusPartialContent {
			resp.Body.Close()
			return fmt.Errorf("The update could not be downloaded: the server answered %s.", resp.Status) //nolint:revive,staticcheck // Shown to a person.
		}
		if resp.Header.Get("Content-Range") != expected {
			resp.Body.Close()
			return fmt.Errorf("invalid update range response")
		}
		for {
			n, readErr := resp.Body.Read(buf)
			if total+int64(n) > end+1 {
				resp.Body.Close()
				return fmt.Errorf("update artifact exceeds requested range")
			}
			if n > 0 {
				written, err := dst.Write(buf[:n])
				total += int64(written)
				if err != nil {
					resp.Body.Close()
					return err
				}
				if written != n {
					resp.Body.Close()
					return io.ErrShortWrite
				}
				if onProgress != nil {
					onProgress(total, a.Size)
				}
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				resp.Body.Close()
				return readErr
			}
		}
		resp.Body.Close()
		if total != end+1 {
			if err := ctx.Err(); err != nil {
				return err
			}
			return fmt.Errorf("update artifact size mismatch")
		}
	}
	return nil
}
