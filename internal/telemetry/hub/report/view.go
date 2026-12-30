package report

import (
	"encoding/json"
	"fmt"
	"runtime"
	"sort"
	"time"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/crash"
)

// view describes the draft for the window. The caller holds s.mu.
func (s *Service) view(d *draft) Draft {
	v := Draft{
		Environment: fmt.Sprintf("Omniview %s · %s · %s/%s", s.cfg.App.Version, s.cfg.App.Channel, runtime.GOOS, runtime.GOARCH),
		ReportID:    d.b.ReportID, Category: string(d.category), Plugin: d.plugin,
		Items: []ItemView{}, HideMore: append([]string{}, d.hide...),
		Plugins: pluginChoices(d.b), Crashes: crashChoices(d.b),
		TotalBytes: int64(len(d.b.ReportFile().Data)), Replaced: 0, CrashID: "", Unavailable: s.unavailable(),
	}
	v.CrashID = chosenCrash(d, v.Crashes)
	for _, it := range d.b.Items {
		on := d.enabled[it.ID]
		iv := ItemView{
			ID: string(it.ID), Title: it.Title, Size: it.Size(), Records: it.Records(), Replaced: it.Scrubbed,
			On: on, Empty: len(it.Files) == 0, Note: it.Note, Files: []FileView{},
		}
		for _, f := range it.Files {
			iv.Files = append(iv.Files, FileView{Name: f.Name, Size: int64(len(f.Data))})
		}
		if on {
			v.TotalBytes += iv.Size
			v.Replaced += it.Scrubbed
		}
		v.Items = append(v.Items, iv)
	}
	return v
}

func pluginChoices(b *bundle.Bundle) []PluginChoice {
	out := []PluginChoice{}
	it := b.Item(bundle.ItemPlugins)
	if it == nil {
		return out
	}
	for _, f := range it.Files {
		var doc struct {
			Plugins []PluginChoice `json:"plugins"`
		}
		if json.Unmarshal(f.Data, &doc) == nil {
			out = append(out, doc.Plugins...)
		}
	}
	return out
}

// crashReports reads the crash reports of the crashes item, newest first.
func crashReports(b *bundle.Bundle) []crash.Report {
	it := b.Item(bundle.ItemCrashes)
	if it == nil {
		return nil
	}
	var out []crash.Report
	for _, f := range it.Files {
		var r crash.Report
		if json.Unmarshal(f.Data, &r) == nil {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].EndTime.After(out[j].EndTime) })
	return out
}

func crashChoices(b *bundle.Bundle) []CrashChoice {
	out := []CrashChoice{}
	for _, r := range crashReports(b) {
		out = append(out, CrashChoice{
			ID: r.SessionID, Service: r.Service, Kind: r.Kind, Fingerprint: r.Fingerprint,
			When: r.EndTime.UTC().Format(time.RFC3339),
		})
	}
	return out
}

// chosenCrash selects the fingerprint for a crash follow-up.
func chosenCrash(d *draft, crashes []CrashChoice) string {
	for _, c := range crashes {
		if c.ID == d.crashID {
			return c.ID
		}
	}
	if d.category == bundle.CategoryCrash && len(crashes) > 0 {
		return crashes[0].ID
	}
	return ""
}
