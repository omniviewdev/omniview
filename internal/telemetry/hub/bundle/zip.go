package bundle

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/crash"
)

const zipFileMode = 0o644

// ManifestFile is one file listed in the manifest.
type ManifestFile struct {
	Name    string `json:"name"`
	Bytes   int64  `json:"bytes"`
	Records int    `json:"records,omitempty"`
	// Scrubbed counts the replacement markers in the file.
	Scrubbed int `json:"scrubbed"`
}

// ManifestItem is one item in the manifest.
type ManifestItem struct {
	ID      ItemID `json:"id"`
	Title   string `json:"title"`
	Default bool   `json:"default"`
	// Included is true when the item wrote at least one file.
	Included bool           `json:"included"`
	Bytes    int64          `json:"bytes"`
	Records  int            `json:"records,omitempty"`
	Scrubbed int            `json:"scrubbed"`
	Since    *time.Time     `json:"since,omitempty"`
	Dropped  map[string]int `json:"dropped,omitempty"`
	Note     string         `json:"note,omitempty"`
	Files    []ManifestFile `json:"files"`
}

// ManifestCapture is the slowness capture in the manifest.
type ManifestCapture struct {
	ID      string    `json:"id"`
	Mode    string    `json:"mode"`
	TakenAt time.Time `json:"taken_at"`
	// WindowSeconds is the length of the recorded window; 0 for a capture with none.
	WindowSeconds int `json:"window_seconds"`
}

// Manifest is manifest.json. It holds no install id: a bundle built here is not an upload.
type Manifest struct {
	Format         string         `json:"format"`
	SchemaVersions map[string]int `json:"schema_versions"`
	ReportID       string         `json:"report_id"`
	SessionID      string         `json:"session_id"`
	Category       Category       `json:"category"`
	CreatedAt      time.Time      `json:"created_at"`
	// TraceIDs are the traces in the bundle with a slow or failed span, slowest first.
	TraceIDs []string `json:"trace_ids"`
	// Capture says how the slowness capture was taken; nil without one.
	Capture *ManifestCapture `json:"capture,omitempty"`
	Items   []ManifestItem   `json:"items"`
	// Files lists the files that are not part of an item.
	Files      []ManifestFile `json:"files"`
	TotalBytes int64          `json:"total_bytes"`
	Scrubbed   int            `json:"scrubbed"`
	// NamesMayBeLeft says that names of connections may stand in the bundle: what they are could not all be had.
	NamesMayBeLeft bool `json:"names_may_be_left,omitempty"`
}

func manifestFile(f File) ManifestFile {
	return ManifestFile{Name: f.Name, Bytes: int64(len(f.Data)), Records: f.Records, Scrubbed: countMarkers(f.Data)}
}

// Manifest describes what the bundle holds now, after any removal.
//
//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func (b *Bundle) Manifest() Manifest {
	m := Manifest{
		Format: Format,
		SchemaVersions: map[string]int{
			"bundle": SchemaVersion, "manifest": SchemaVersion, "report": SchemaVersion, "system": SchemaVersion,
			"crash_report": crash.ReportSchemaVersion, "identity_state": identity.SchemaVersion,
		},
		ReportID: b.ReportID, SessionID: b.SessionID, Category: b.Category, CreatedAt: b.CreatedAt,
		Items: []ManifestItem{}, TraceIDs: append([]string{}, b.TraceIDs...), NamesMayBeLeft: b.NamesMayBeLeft,
	}
	if cp := b.Capture; cp != nil {
		m.Capture = &ManifestCapture{ID: cp.ID, Mode: cp.Mode, TakenAt: cp.TakenAt, WindowSeconds: int(cp.Window.Seconds())}
	}
	rf := manifestFile(b.reportFile)
	m.Files = []ManifestFile{rf}
	m.TotalBytes, m.Scrubbed = rf.Bytes, rf.Scrubbed
	for _, f := range b.extra {
		mf := manifestFile(f)
		if strings.HasPrefix(f.Name, "images/") {
			mf.Scrubbed = 0
		}
		m.Files = append(m.Files, mf)
		m.TotalBytes += mf.Bytes
		m.Scrubbed += mf.Scrubbed
	}
	for _, it := range b.Items {
		mi := ManifestItem{
			ID: it.ID, Title: it.Title, Default: it.Default, Included: len(it.Files) > 0,
			Bytes: it.Size(), Records: it.Records(), Scrubbed: it.Scrubbed, Dropped: it.Dropped, Note: it.Note,
			Files: []ManifestFile{},
		}
		if !it.Since.IsZero() {
			since := it.Since
			mi.Since = &since
		}
		for _, f := range it.Files {
			mi.Files = append(mi.Files, manifestFile(f))
		}
		m.Items = append(m.Items, mi)
		m.TotalBytes += mi.Bytes
		m.Scrubbed += mi.Scrubbed
	}
	return m
}

// readme is README.txt: what the person holds and why it is safe to read.
func (b *Bundle) readme() []byte {
	var s strings.Builder
	fmt.Fprintf(&s, "Omniview diagnostics bundle (%s)\n\n", Format)
	fmt.Fprintf(&s, "Report id:  %s\nCreated:    %s\nCategory:   %s\n\n", b.ReportID, b.CreatedAt.Format(time.RFC3339), b.Category)
	s.WriteString("This zip holds diagnostics that Omniview recorded on this computer. Nothing was sent\n")
	s.WriteString("anywhere to make it. Open any file in a text editor to see exactly what it holds.\n\n")
	s.WriteString("Redaction applies to diagnostics and narrative, not screenshots or optional contact details.\n")
	s.WriteString("Your user name, home folder and computer name became <user>, <home> and <host>. Text you\n")
	s.WriteString("asked to hide became <redacted>. E-mail addresses, IP addresses, tokens and long random\n")
	s.WriteString("strings were replaced too. manifest.json counts the replacements in each file.\n")
	s.WriteString("The install id is not in this bundle.\n\n")
	s.WriteString("Files:\n")
	s.WriteString("  manifest.json   what is in the bundle: items, sizes, replacement counts, schema versions\n")
	s.WriteString("  report.json     the report form\n")
	if len(b.extra) > 0 {
		s.WriteString("  support.json    expected result, frequency, impact, contact and consent choices, and the image list\n")
		s.WriteString("  images/         screenshots the person reviewed\n")
	}
	desc := map[string]string{
		"system.json": "app, OS, machine class, WebView engine and telemetry level", "plugins.json": "installed plugins and versions",
		"settings.json": "settings that choose from a fixed list", "events.jsonl": "events and errors from the local store (OTLP/JSON)",
		"traces.jsonl": "traces from the local store (OTLP/JSON)", "metrics.jsonl": "metrics and span aggregates (OTLP/JSON)",
		"perf.jsonl": "frame, interaction, heartbeat, binding, memory and CPU series of the last 15 minutes (OTLP/JSON)",
	}
	for _, it := range b.Items {
		for _, f := range it.Files {
			d := desc[f.Name]
			switch {
			case strings.HasPrefix(f.Name, "logs/"):
				d = "log records at Info level and above (JSON lines)"
			case strings.HasPrefix(f.Name, "crashes/"):
				d = "a crash report"
			case strings.HasPrefix(f.Name, "profiles/"):
				d = "a Go profile (gzip pprof; `go tool pprof` opens it)"
			case strings.HasPrefix(f.Name, "flight/"):
				d = "a flight-recorder trace of about the last 10 seconds (`go tool trace` opens it)"
			case strings.HasPrefix(f.Name, "sent/"):
				d = "a record of what Omniview uploaded"
			}
			fmt.Fprintf(&s, "  %-15s %s\n", f.Name, d)
		}
	}
	return []byte(s.String())
}

// WriteZip writes the bundle as a zip. Entries have a fixed time, the bundle's creation time,
// and a fixed order: the manifest first, then the report, the items, and README.txt.
//
//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func (b *Bundle) WriteZip(w io.Writer) error {
	manifest, err := marshal(b.Manifest(), true)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(w)
	add := func(name string, data []byte) error {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: b.CreatedAt}
		h.SetMode(zipFileMode)
		fw, createErr := zw.CreateHeader(h)
		if createErr != nil {
			return createErr
		}
		_, writeErr := io.Copy(fw, bytes.NewReader(data))
		return writeErr
	}
	if err = add("manifest.json", manifest); err != nil {
		return err
	}
	if err = add(b.reportFile.Name, b.reportFile.Data); err != nil {
		return err
	}
	for _, f := range b.extra {
		if err = add(f.Name, f.Data); err != nil {
			return err
		}
	}
	for _, it := range b.Items {
		files := append([]File(nil), it.Files...)
		sort.SliceStable(files, func(i, j int) bool { return files[i].Name < files[j].Name })
		for _, f := range files {
			if err = add(f.Name, f.Data); err != nil {
				return err
			}
		}
	}
	if err = add("README.txt", b.readme()); err != nil {
		return err
	}
	return zw.Close()
}
