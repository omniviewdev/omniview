package telemetry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// Crash auto-send values of the machine policy (plan 01 §2.1). The host only exposes the value; the crash upload reads it.
const (
	CrashAutoSendNever  = "never"
	CrashAutoSendAsk    = "ask"
	CrashAutoSendAlways = "always"
)

// policyVersion is the highest policy file version this build reads.
const policyVersion = 1

// Policy is the machine policy file (plan 01 §2.1), with every field resolved: a field the file leaves out has the value
// that means "the policy says nothing". The zero Policy is not that; use [Policy.Get] on the host's inputs, which reads nil
// as no policy.
type Policy struct {
	// Level is the highest level the user may choose; empty means no cap.
	Level privacy.Level
	// LockLevel fixes the level at Level, whatever the user chose. It has no effect without a Level.
	LockLevel bool
	// ConsentPrompt is false when the policy turns off the first-run consent sheet. The sheet is not built yet; nothing reads it.
	ConsentPrompt bool
	// Endpoint is the enterprise OTLP HTTP endpoint. When set, uploads go there and nowhere else.
	Endpoint string
	// EndpointHeaders are sent with every request to Endpoint.
	EndpointHeaders map[string]string
	// CrashAutoSend is never, ask or always, or empty when the policy leaves it to the person. It wins over telemetry.crash_auto_send
	// (see [Config.CrashSend]).
	CrashAutoSend string
	// AllowReportUpload is false when the policy forbids the private bundle upload of Report a problem.
	AllowReportUpload bool
	// ReportIssueURL is the issue tracker Report a problem opens instead of the project's. Empty means the default.
	ReportIssueURL string
	// Profiling is false when the policy forbids profiling.
	Profiling bool
	// UnknownKeys are the keys of the file this build does not know, sorted.
	UnknownKeys []string
}

// Get returns the policy, or the one that restricts nothing when p is nil. It lets the backends call it without a nil check.
func (p *Policy) Get() Policy {
	if p == nil {
		return noPolicy()
	}
	return *p
}

func noPolicy() Policy {
	return Policy{
		Level: "", LockLevel: false, ConsentPrompt: true, Endpoint: "", EndpointHeaders: nil, CrashAutoSend: "",
		AllowReportUpload: true, ReportIssueURL: "", Profiling: true, UnknownKeys: nil,
	}
}

// Managed reports whether the policy caps or fixes the level.
func (p Policy) Managed() bool { return p.Level != "" }

// policyFile is the JSON of the policy file. A pointer tells a missing field from a false one.
type policyFile struct {
	Version           int               `json:"version"`
	TelemetryLevel    privacy.Level     `json:"telemetryLevel"`
	LockLevel         bool              `json:"lockLevel"`
	ConsentPrompt     *bool             `json:"consentPrompt"`
	Endpoint          string            `json:"endpoint"`
	EndpointHeaders   map[string]string `json:"endpointHeaders"`
	CrashAutoSend     string            `json:"crashAutoSend"`
	AllowReportUpload *bool             `json:"allowReportUpload"`
	ReportIssueURL    string            `json:"reportIssueUrl"`
	Profiling         *bool             `json:"profiling"`
}

var policyKeys = []string{ //nolint:gochecknoglobals // a fixed list, read only
	"version", "telemetryLevel", "lockLevel", "consentPrompt", "endpoint", "endpointHeaders",
	"crashAutoSend", "allowReportUpload", "reportIssueUrl", "profiling",
}

// MachinePolicyPath returns the policy file of the platform the host runs on (plan 01 §2.1).
func MachinePolicyPath() string { return machinePolicyPath(runtime.GOOS, os.Getenv) }

func machinePolicyPath(goos string, getenv func(string) string) string {
	switch goos {
	case "windows":
		dir := getenv("ProgramData")
		if dir == "" {
			dir = `C:\ProgramData`
		}
		return strings.TrimRight(dir, `\`) + `\Omniview\policy.json`
	case "darwin":
		return "/Library/Application Support/Omniview/policy.json"
	default:
		return "/etc/omniview/policy.json"
	}
}

// LoadPolicy reads the policy file at path. A missing file returns (nil, nil). A file that cannot be read, or is not valid,
// returns an error and no policy: the host then runs as if there were none, and says so on the Privacy page. Keys this build
// does not know are ignored and listed in [Policy.UnknownKeys].
func LoadPolicy(path string) (*Policy, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil //nolint:nilnil // no policy file is the normal case
		}
		return nil, fmt.Errorf("telemetry: policy %s: %w", path, err)
	}
	policy, err := ParsePolicy(raw)
	if err != nil {
		return nil, fmt.Errorf("telemetry: policy %s: %w", path, err)
	}
	return policy, nil
}

// ParsePolicy reads the JSON of a policy file.
func ParsePolicy(raw []byte) (*Policy, error) {
	var f policyFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("not valid JSON: %w", err)
	}
	var all map[string]json.RawMessage
	if err := json.NewDecoder(bytes.NewReader(raw)).Decode(&all); err != nil {
		return nil, fmt.Errorf("not a JSON object: %w", err)
	}
	p, err := f.resolve()
	if err != nil {
		return nil, err
	}
	for key := range all {
		if !slices.Contains(policyKeys, key) {
			p.UnknownKeys = append(p.UnknownKeys, key)
		}
	}
	slices.Sort(p.UnknownKeys)
	return p, nil
}

// resolve checks the file's fields and fills in the ones it leaves out.
func (f policyFile) resolve() (*Policy, error) {
	p := noPolicy()
	if f.Version < 0 || f.Version > policyVersion {
		return nil, fmt.Errorf("unsupported version %d", f.Version)
	}
	if f.TelemetryLevel != "" && !f.TelemetryLevel.Valid() {
		return nil, fmt.Errorf("unknown telemetryLevel %q", f.TelemetryLevel)
	}
	p.Level, p.LockLevel = f.TelemetryLevel, f.LockLevel && f.TelemetryLevel != ""
	if f.ConsentPrompt != nil {
		p.ConsentPrompt = *f.ConsentPrompt
	}
	if f.AllowReportUpload != nil {
		p.AllowReportUpload = *f.AllowReportUpload
	}
	if f.Profiling != nil {
		p.Profiling = *f.Profiling
	}
	if f.CrashAutoSend != "" {
		if !slices.Contains([]string{CrashAutoSendNever, CrashAutoSendAsk, CrashAutoSendAlways}, f.CrashAutoSend) {
			return nil, fmt.Errorf("unknown crashAutoSend %q", f.CrashAutoSend)
		}
		p.CrashAutoSend = f.CrashAutoSend
	}
	if err := f.resolveSinks(&p); err != nil {
		return nil, err
	}
	return &p, nil
}

// resolveSinks checks the fields that name an address.
func (f policyFile) resolveSinks(p *Policy) error {
	if f.Endpoint != "" {
		address := f.Endpoint
		if !strings.Contains(address, "://") {
			address = "http://" + address
		}
		if !isWebAddress(address) {
			return errors.New("endpoint is not an http or https address")
		}
		p.Endpoint = f.Endpoint
	}
	if len(f.EndpointHeaders) > 0 {
		if p.Endpoint == "" {
			return errors.New("endpointHeaders needs an endpoint")
		}
		for name, value := range f.EndpointHeaders {
			if _, _, err := ParseEndpointHeader(name + ": " + value); err != nil {
				return fmt.Errorf("endpointHeaders: %w", err)
			}
		}
		p.EndpointHeaders = f.EndpointHeaders
	}
	if f.ReportIssueURL != "" {
		if !isWebAddress(f.ReportIssueURL) {
			return errors.New("reportIssueUrl is not an http or https address")
		}
		p.ReportIssueURL = f.ReportIssueURL
	}
	return nil
}

// isWebAddress reports whether address is an http or https address with a host and no user information.
func isWebAddress(address string) bool {
	u, err := url.Parse(address)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}
