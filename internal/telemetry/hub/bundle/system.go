package bundle

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
	"github.com/omniviewdev/omniview/internal/themepack"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/machineclass"
	"github.com/omniviewdev/plugin-sdk/settings"
)

// reportDoc is report.json: the form, redacted.
type reportDoc struct {
	SchemaVersion int       `json:"schema_version"`
	ReportID      string    `json:"report_id"`
	Category      Category  `json:"category"`
	Title         string    `json:"title,omitempty"`
	Description   string    `json:"description,omitempty"`
	Steps         string    `json:"steps,omitempty"`
	Plugin        string    `json:"plugin,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}

// reportForm redacts the form and encodes report.json.
func (c *collector) reportForm(cat Category, id string) (Report, File) {
	return encodeReport(c.redact, cat, id, c.now, c.opts.Report)
}

// encodeReport redacts the form and encodes report.json.
//
//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func encodeReport(redact *redactor, cat Category, id string, created time.Time, r Report) (Report, File) {
	r = Report{
		Title:       redact.String(r.Title),
		Description: redact.String(r.Description),
		Steps:       redact.String(r.Steps),
		Plugin:      redact.String(r.Plugin),
	}
	data, err := redact.JSON(reportDoc{
		SchemaVersion: SchemaVersion, ReportID: id, Category: cat, Title: r.Title,
		Description: r.Description, Steps: r.Steps, Plugin: r.Plugin, CreatedAt: created,
	})
	if err != nil { // A struct of strings and a time always encodes.
		data = []byte("{}\n")
	}
	return r, File{Name: "report.json", Data: data}
}

// systemDoc is system.json.
type systemDoc struct {
	SchemaVersion int `json:"schema_version"`
	App           struct {
		Version string `json:"version,omitempty"`
		Commit  string `json:"commit,omitempty"`
		Channel string `json:"channel,omitempty"`
	} `json:"app"`
	OS struct {
		Name    string `json:"name"`
		Arch    string `json:"arch"`
		Version string `json:"version,omitempty"`
	} `json:"os"`
	Machine struct {
		CPUClass string `json:"cpu_class"`
		MemClass string `json:"mem_class,omitempty"`
		PerfTier string `json:"perf_tier"`
	} `json:"machine"`
	WebViewEngine    string `json:"webview_engine"`
	GoVersion        string `json:"go_version"`
	TelemetryLevel   string `json:"telemetry_level,omitempty"`
	TelemetrySource  string `json:"telemetry_level_source,omitempty"`
	TelemetryUnknown string `json:"telemetry_level_note,omitempty"`
}

//nolint:exhaustruct // OTLP and SDK structs are built field by field; unset fields keep their zero value
func (c *collector) system() (*Item, error) {
	info := machineclass.Detect()
	var doc systemDoc
	doc.SchemaVersion = SchemaVersion
	doc.App.Version, doc.App.Commit, doc.App.Channel = c.opts.App.Version, c.opts.App.Commit, c.opts.App.Channel
	doc.OS.Name, doc.OS.Arch, doc.OS.Version = info.OS, info.Arch, info.OSVersion
	doc.Machine.CPUClass = machineclass.CPUClass(info.LogicalCPUs)
	if info.TotalMemBytes > 0 {
		doc.Machine.MemClass = machineclass.MemClass(info.TotalMemBytes)
	}
	doc.Machine.PerfTier = info.PerfTier()
	doc.WebViewEngine = c.opts.App.WebView
	if doc.WebViewEngine == "" {
		doc.WebViewEngine = machineclass.WebviewEngine(runtime.GOOS)
	}
	doc.GoVersion = runtime.Version()
	level, source := c.opts.App.Level, c.opts.App.LevelSource
	if level == "" {
		// Peek reads the hub identity state without creating or moving anything.
		consent, err := identity.Peek(c.telemetryDir())
		if err != nil {
			doc.TelemetryUnknown = "the telemetry state file could not be read"
		} else {
			level, source = consent.Level, string(consent.Source)
		}
	}
	doc.TelemetryLevel, doc.TelemetrySource = string(level), source
	data, err := c.redact.JSON(doc)
	if err != nil {
		return nil, err
	}
	return &Item{Title: "App, OS, machine class, WebView engine, level", Files: []File{{Name: "system.json", Data: data}}}, nil
}

// pluginDoc is one plugin in plugins.json.
type pluginDoc struct {
	ID         string `json:"id"`
	Name       string `json:"name,omitempty"`
	Version    string `json:"version,omitempty"`
	Phase      string `json:"phase,omitempty"`
	Enabled    *bool  `json:"enabled,omitempty"`
	DevMode    *bool  `json:"dev_mode,omitempty"`
	ErrorCount *int   `json:"error_count,omitempty"`
	Installed  bool   `json:"installed"`
	// Manifest is "refused" for a plugin.yaml that the host does not load, of which nothing is read into the report.
	Manifest string `json:"manifest,omitempty"`
}

// pluginStateRecord is the part of an entry of plugin_state.json this item reads.
type pluginStateRecord struct {
	ID         string `json:"id"`
	Phase      string `json:"phase"`
	Enabled    *bool  `json:"enabled"`
	DevMode    *bool  `json:"devMode"`
	ErrorCount *int   `json:"errorCount"`
	Metadata   struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"metadata"`
}

// readPluginState reads the plugin manager's state file. A missing file is no records and no error.
func readPluginState(path string) ([]pluginStateRecord, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var recs []pluginStateRecord
	if json.Unmarshal(raw, &recs) != nil {
		return nil, errors.New("plugin_state.json is not valid")
	}
	return recs, nil
}

// plugins lists the installed plugins from the install directory and the manager's state file.
// It starts nothing.
//
//nolint:exhaustruct,gocognit // one pass over the records, kept together
func (c *collector) plugins() (*Item, error) {
	byID := map[string]*pluginDoc{}
	get := func(id string) *pluginDoc {
		if byID[id] == nil {
			byID[id] = &pluginDoc{ID: id}
		}
		return byID[id]
	}
	var errs []error
	entries, err := os.ReadDir(filepath.Join(c.root, "plugins"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		errs = append(errs, err)
	}
	for _, e := range entries {
		// A name that starts with a dot is the host's own, of an install under way or set aside: it is no plugin.
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		// As the host reads it. A folder whose manifest the host refuses is still said to be there.
		dir := filepath.Join(c.root, "plugins", e.Name())
		m, loadErr := themepack.LoadInstalledMetadata(dir)
		switch {
		case errors.Is(loadErr, fs.ErrNotExist):
		case loadErr != nil:
			p := get(e.Name())
			p.Manifest, p.Installed = "refused", true
		default:
			p := get(e.Name())
			p.Name, p.Version, p.Installed = m.Name, m.Version, true
		}
	}
	recs, stateErr := readPluginState(filepath.Join(c.root, "plugin_state.json"))
	if stateErr != nil {
		errs = append(errs, stateErr)
	}
	for _, r := range recs {
		if r.ID == "" {
			continue
		}
		p := get(r.ID)
		p.Phase, p.Enabled, p.DevMode, p.ErrorCount = r.Phase, r.Enabled, r.DevMode, r.ErrorCount
		if p.Name == "" {
			p.Name = r.Metadata.Name
		}
		if p.Version == "" {
			p.Version = r.Metadata.Version
		}
		p.Installed = true
	}
	list := make([]pluginDoc, 0, len(byID))
	for _, p := range byID {
		list = append(list, *p)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	data, err := c.redact.JSON(struct {
		SchemaVersion int         `json:"schema_version"`
		Plugins       []pluginDoc `json:"plugins"`
	}{SchemaVersion, list})
	if err != nil {
		return nil, err
	}
	return &Item{Title: "Installed plugins and versions", Files: []File{{Name: "plugins.json", Data: data, Records: len(list)}}}, errors.Join(errs...)
}

// settingDoc is one declared enum setting in settings.json.
type settingDoc struct {
	Category string `json:"category"`
	ID       string `json:"id"`
	Value    any    `json:"value"`
	Default  bool   `json:"is_default"`
}

// settings summarizes the settings that declare a closed list of options. A value is listed
// only when it is one of the declared options (or, for a multi-select, a list of them), so free
// text a person typed into a setting never reaches the bundle; sensitive settings are skipped.
//
//nolint:exhaustruct,gocognit // one pass over the records, kept together
func (c *collector) settings() (*Item, error) {
	src := c.opts.Settings
	if src == nil {
		return &Item{Title: "Settings summary", Note: "no settings source was given"}, nil
	}
	var (
		out  []settingDoc
		errs []error
	)
	cats := slices.Clone(src.Categories)
	sort.Slice(cats, func(i, j int) bool { return cats[i].ID < cats[j].ID })
	for _, cat := range cats {
		var values map[string]any
		if src.Values != nil {
			var err error
			if values, err = src.Values(cat.ID); err != nil {
				errs = append(errs, fmt.Errorf("category %s: %w", cat.ID, err))
			}
		}
		ids := make([]string, 0, len(cat.Settings))
		for id := range cat.Settings {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			def := cat.Settings[id]
			if def.Sensitive || len(def.Options) == 0 || (def.Type != settings.Select && def.Type != settings.Text && def.Type != settings.MultiSelect) {
				continue
			}
			value, stored := values[id]
			if !stored {
				value = def.Default
			}
			if !declared(def, value) {
				continue
			}
			out = append(out, settingDoc{Category: cat.ID, ID: id, Value: value, Default: !stored})
		}
	}
	data, err := c.redact.JSON(struct {
		SchemaVersion int          `json:"schema_version"`
		Settings      []settingDoc `json:"settings"`
	}{SchemaVersion, out})
	if err != nil {
		return nil, err
	}
	return &Item{Title: "Settings summary (declared enum settings only)", Files: []File{{Name: "settings.json", Data: data, Records: len(out)}}}, errors.Join(errs...)
}

// declared reports whether v is one of def's options, or a list of them.
func declared(def settings.Setting, v any) bool {
	one := func(x any) bool {
		s, ok := x.(string)
		if !ok {
			return false
		}
		return slices.ContainsFunc(def.Options, func(o settings.SettingOption) bool { return fmt.Sprint(o.Value) == s })
	}
	if list, ok := v.([]any); ok {
		return len(list) > 0 && !slices.ContainsFunc(list, func(x any) bool { return !one(x) })
	}
	if list, ok := v.([]string); ok {
		return len(list) > 0 && !slices.ContainsFunc(list, func(x string) bool { return !one(x) })
	}
	return one(v)
}
