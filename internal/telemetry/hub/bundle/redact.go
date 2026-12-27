package bundle

import (
	"bytes"
	"encoding/json"
	"os"
	"os/user"
	"regexp"
	"slices"
	"strings"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// placeholderHome replaces the home directory when it is not the usual /home/<name> shape.
const placeholderHome = "<home>"

// markers are the replacement texts the scrubber writes; the manifest counts them.
//
//nolint:gochecknoglobals // A fixed list that nothing writes.
var markers = [][]byte{
	[]byte(privacy.PlaceholderUser), []byte(privacy.PlaceholderHost), []byte(privacy.PlaceholderEmail),
	[]byte(privacy.PlaceholderIP), []byte(privacy.PlaceholderToken), []byte(privacy.PlaceholderJWT),
	[]byte(privacy.PlaceholderAWSKey), []byte(privacy.PlaceholderEKSCluster), []byte(privacy.PlaceholderGKECluster),
	[]byte(privacy.PlaceholderAKSCluster), []byte(privacy.PlaceholderARN), []byte(privacy.PlaceholderHex),
	[]byte(privacy.PlaceholderBlob), []byte(privacy.PlaceholderRedacted), []byte(privacy.PlaceholderUUID),
	[]byte(placeholderHome),
}

// countMarkers counts the replacement markers in b.
func countMarkers(b []byte) int {
	if bytes.IndexByte(b, '<') < 0 {
		return 0
	}
	n := 0
	for _, m := range markers {
		n += bytes.Count(b, m)
	}
	return n
}

// LocalIdentity holds the literals that identify this machine and its user. The scrubber
// replaces them wherever they appear.
type LocalIdentity struct {
	UserName string
	HomeDir  string
	HostName string
}

// DetectIdentity reads the current user name, home directory and host name.
func DetectIdentity() LocalIdentity {
	var id LocalIdentity
	if u, err := user.Current(); err == nil {
		id.UserName = u.Username
	}
	id.HomeDir, _ = os.UserHomeDir()
	id.HostName, _ = os.Hostname()
	return id
}

// Longest text one scrub call keeps. Crash text is longer than any other text item.
const (
	textMaxLen  = privacy.DefaultMaxLen
	crashMaxLen = 2 << 20
)

// redactor scrubs text with the SDK scrubber, the local identity and the extra literals.
type redactor struct {
	text  *privacy.Scrubber
	crash *privacy.Scrubber
	// local are the lower-case texts that identify the machine, its user and what the person
	// asked to hide; leaks looks for them in files that cannot be rewritten.
	local []string
}

func newRedactor(id LocalIdentity, extra, known []string) *redactor {
	names := knownRE(known)
	mk := func(maxLen int) *privacy.Scrubber {
		opts := identityOptions(id, extra, maxLen)
		if names != nil {
			opts = append(opts, privacy.WithRule("connection-name", names, "${1}"+privacy.PlaceholderRedacted+"${2}"))
		}
		return privacy.NewScrubber(opts...)
	}
	return &redactor{text: mk(textMaxLen), crash: mk(crashMaxLen), local: localTexts(id, slices.Concat(extra, known))}
}

// knownRE matches any of the names as a whole word, the longest first, in any letter case; nil with no name.
func knownRE(known []string) *regexp.Regexp {
	if len(known) == 0 {
		return nil
	}
	quoted := make([]string, len(known))
	for i, name := range known {
		quoted[i] = regexp.QuoteMeta(name)
	}
	slices.SortStableFunc(quoted, func(a, b string) int { return len(b) - len(a) })
	return regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_])(?:` + strings.Join(quoted, "|") + `)($|[^A-Za-z0-9_])`)
}

// minLocalLen is the shortest text leaks looks for: a user name of two letters would match
// binary data by chance.
const minLocalLen = 4

func localTexts(id LocalIdentity, extra []string) []string {
	var out []string
	add := func(s string) {
		if s = strings.ToLower(strings.TrimSpace(s)); len(s) >= minLocalLen && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	add(stripDomain(id.UserName))
	add(id.HomeDir)
	add(id.HostName)
	if short, _, ok := strings.Cut(id.HostName, "."); ok {
		add(short)
	}
	for _, lit := range extra {
		add(lit)
	}
	return out
}

// leaks reports whether data holds the user name, home folder, host name or a text the person
// asked to hide, in any letter case.
func (r *redactor) leaks(data []byte) bool {
	if len(r.local) == 0 {
		return false
	}
	lower := bytes.ToLower(data)
	for _, lit := range r.local {
		if bytes.Contains(lower, []byte(lit)) {
			return true
		}
	}
	return false
}

// fileName scrubs s and makes it fit in a zip entry name.
func (r *redactor) fileName(s string) string { return safeName(r.String(s)) }

// accountRE is a bare account number of a cloud: twelve digits that are no part of a longer word or number. A time in
// milliseconds has thirteen, and the digits after a decimal point are a fraction.
var accountRE = regexp.MustCompile(`(^|[^0-9A-Za-z_.])\d{12}($|[^0-9A-Za-z_.]|\.$|\.[^0-9])`)

func identityOptions(id LocalIdentity, extra []string, maxLen int) []privacy.Option {
	// The number is part of an ARN, which the scrubber replaces, and stands alone as often.
	opts := []privacy.Option{privacy.WithMaxLen(maxLen), privacy.WithRule("account-id", accountRE, "${1}"+privacy.PlaceholderARN+"${2}")}
	if name := stripDomain(id.UserName); name != "" {
		opts = append(opts, privacy.WithLiteral(name, privacy.PlaceholderUser))
	}
	if id.HomeDir != "" {
		opts = append(opts, privacy.WithLiteral(id.HomeDir, placeholderHome),
			privacy.WithLiteral(baseName(id.HomeDir), privacy.PlaceholderUser))
	}
	if id.HostName != "" {
		opts = append(opts, privacy.WithLiteral(id.HostName, privacy.PlaceholderHost))
		if short, _, ok := strings.Cut(id.HostName, "."); ok && short != "" {
			opts = append(opts, privacy.WithLiteral(short, privacy.PlaceholderHost))
		}
	}
	seen := map[string]bool{}
	for _, lit := range extra {
		lit = strings.TrimSpace(lit)
		if lit == "" || seen[strings.ToLower(lit)] {
			continue
		}
		seen[strings.ToLower(lit)] = true
		// A substring rule, not a whole-word literal: the person hides text, not words.
		opts = append(opts, privacy.WithRule("hide-more-text", regexp.MustCompile("(?i)"+regexp.QuoteMeta(lit)), privacy.PlaceholderRedacted))
	}
	return opts
}

func stripDomain(name string) string {
	if i := strings.LastIndexAny(name, `\/`); i >= 0 {
		return name[i+1:]
	}
	return name
}

func baseName(p string) string { return stripDomain(strings.TrimRight(p, `\/`)) }

// String scrubs one text.
func (r *redactor) String(s string) string { return r.text.Scrub(s) }

// longer returns a redactor that scrubs every string with the long-text scrubber, for documents
// that carry crash text.
func (r *redactor) longer() *redactor {
	return &redactor{text: r.crash, crash: r.crash, local: r.local}
}

// idKeys are JSON keys that hold trace, span and session ids. A bundle keeps them, so that its
// records can be joined with the matching traces, and they are long hex that the scrubber would
// otherwise replace.
//
//nolint:gochecknoglobals // A fixed set that nothing writes.
var idKeys = map[string]bool{"trace_id": true, "span_id": true, "parent_span_id": true, "session_id": true, "report_id": true}

var idValueRE = regexp.MustCompile(`^[0-9a-f]{16,32}$`)

// Value scrubs every string in a decoded JSON value, in place, and returns it.
func (r *redactor) Value(v any) any { return r.value("", v) }

func (r *redactor) value(key string, v any) any {
	switch x := v.(type) {
	case string:
		if idKeys[key] && idValueRE.MatchString(x) {
			return x
		}
		return r.text.Scrub(x)
	case map[string]any:
		for k, e := range x {
			x[k] = r.value(k, e)
		}
		return x
	case []any:
		for i, e := range x {
			x[i] = r.value(key, e)
		}
		return x
	default:
		return v
	}
}

// marshal encodes v as JSON without HTML escaping, so that markers stay readable.
func marshal(v any, indent bool) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if indent {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// JSON encodes v, decodes it again into plain JSON values, scrubs every string and returns the
// indented result. It is how the fixed documents (system.json and the like) are redacted.
func (r *redactor) JSON(v any) ([]byte, error) {
	raw, err := marshal(v, false)
	if err != nil {
		return nil, err
	}
	var generic any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err = dec.Decode(&generic); err != nil {
		return nil, err
	}
	return marshal(r.Value(generic), true)
}

// Line scrubs one JSON-lines record given as raw JSON text. A line that is not a JSON object
// is scrubbed as plain text and returned as a JSON string record under "msg".
func (r *redactor) Line(line []byte) ([]byte, bool) {
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil || m == nil {
		return nil, false
	}
	out, err := marshal(r.Value(m), false)
	if err != nil {
		return nil, false
	}
	return bytes.TrimRight(out, "\n"), true
}
