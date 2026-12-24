package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	"github.com/omniviewdev/plugin-sdk/pkg/theme"
)

const (
	verifyManifest = "id: sample\ncapabilities: [visuals]\nvisuals:\n  packs: [visuals/one.json]\n"
	verifyTwoPacks = "id: sample\ncapabilities: [resource, visuals]\nvisuals:\n  packs: [visuals/one.json, visuals/two.json]\n"
	verifyPlain    = `{"schema":"omniview.visuals/v1","id":"sample/one"}`
	verifyGraph    = `{"schema":"omniview.visuals/v1","id":"sample/two","graph":{
		"relations":[{"type":"sample.routes","role":"flow","first":"source"}],
		"types":[{"target":{"provider":"sample","type":"unit::v1::Item"},"tier":19,"fold":{"atLeast":1}}]}}`
)

func writeVerifyFixture(t *testing.T, dir, name, data string) {
	t.Helper()
	file := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPluginVerifyReportsDeclaredVisualPacksOnly(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: development tooling")
	}
	dir := t.TempDir()
	t.Setenv(devcontract.WorkspaceEnvironment, filepath.Join(dir, "no-workspace"))
	writeVerifyFixture(t, dir, "plugin.yaml", verifyTwoPacks)
	writeVerifyFixture(t, dir, "visuals/one.json", verifyPlain)
	writeVerifyFixture(t, dir, "visuals/two.json", verifyGraph)
	writeVerifyFixture(t, dir, "visuals/undeclared.json", "not a pack")
	for _, jsonOutput := range []bool{true, false} {
		args := []string{"plugin", "verify", "--path", dir}
		if jsonOutput {
			args = append(args, "--json")
		}
		var out, diagnostics bytes.Buffer
		if code := run(args, &out, &diagnostics); code != 0 {
			t.Fatalf("exit %d: %s; %s", code, &out, &diagnostics)
		}
		var report struct {
			Scope        string   `json:"scope"`
			Packs        int      `json:"packs"`
			Types        int      `json:"types"`
			Relations    int      `json:"relations"`
			WarningCount int      `json:"warningCount"`
			Warnings     []string `json:"warnings"`
		}
		if err := json.Unmarshal(out.Bytes(), &report); err != nil {
			t.Fatal(err)
		}
		if report.Scope != "declared visual packs" || report.Packs != 2 || report.Types != 1 || report.Relations != 1 ||
			report.WarningCount != 2 || len(report.Warnings) != 2 {
			t.Fatalf("wrong verification scope or counts: %s", &out)
		}
		warnings := strings.Join(report.Warnings, "\n")
		if strings.Count(warnings, "visuals.packs[1]") != 2 || !strings.Contains(warnings, "tier") || !strings.Contains(warnings, "fold") {
			t.Fatalf("missing clamp locations: %s", warnings)
		}
		if jsonOutput && diagnostics.Len() != 0 || !jsonOutput && !strings.Contains(diagnostics.String(), "tier") {
			t.Fatalf("wrong warning stream for --json=%t: %s", jsonOutput, &diagnostics)
		}
	}
}

func TestPluginVerifyRejectsIncompleteOrInvalidChecks(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: development tooling")
	}
	const private = "PRIVATE_INPUT"
	for _, tc := range []struct {
		name, manifest, one, two, code string
	}{
		{"manifest missing", "", "", "", "unreadable_manifest"},
		{"manifest too large", strings.Repeat("x", theme.MaxFileSize+1), "", "", "unreadable_manifest"},
		{"manifest malformed", "id: [" + private, "", "", "invalid_manifest"},
		{"invalid metadata", verifyManifest + "requires:\n  connections: []\n", verifyPlain, "", "invalid_manifest"},
		{"no packs", "id: sample\ncapabilities: [resource]\n", "", "", "no_visual_packs"},
		{"no capability", strings.Replace(verifyManifest, "[visuals]", "[resource]", 1), verifyPlain, "", "invalid_visual_pack"},
		{"missing pack", verifyManifest, "", "", "unreadable_visual_file"},
		{"missing sidecar", verifyManifest, `{"schema":"omniview.visuals/v1","id":"sample/one","assets":[{"id":"img","file":"missing.svg","mode":"image"}]}`, "", "unreadable_visual_file"},
		{"unsafe path", strings.Replace(verifyManifest, "one.json", "../PRIVATE_INPUT.json", 1), verifyPlain, "", "invalid_visual_pack"},
		{"invalid ID", verifyManifest, strings.Replace(verifyPlain, "sample/one", private, 1), "", "invalid_visual_pack"},
		{"duplicate ID", verifyTwoPacks, verifyPlain, verifyPlain, "invalid_visual_pack"},
		{"core role", verifyTwoPacks, verifyPlain, strings.Replace(verifyGraph, "sample.routes", "owns", 1), "invalid_graph_hint"},
		{"repeated relation", verifyTwoPacks, strings.Replace(verifyGraph, "sample/two", "sample/one", 1), verifyGraph, "invalid_graph_hint"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, data := range map[string]string{"plugin.yaml": tc.manifest, "visuals/one.json": tc.one, "visuals/two.json": tc.two} {
				if data != "" {
					writeVerifyFixture(t, dir, name, data)
				}
			}
			var out, diagnostics bytes.Buffer
			code := run([]string{"plugin", "verify", "--path", dir, "--json"}, &out, &diagnostics)
			var failure struct {
				Error devcontract.Error `json:"error"`
			}
			if code == 0 || json.Unmarshal(out.Bytes(), &failure) != nil || failure.Error.Code != tc.code ||
				diagnostics.Len() != 0 || strings.Contains(out.String(), private) {
				t.Fatalf("exit %d: %s; diagnostics: %s", code, &out, &diagnostics)
			}
			if tc.code == "invalid_graph_hint" && !strings.Contains(failure.Error.Message, "visuals.packs[1]") {
				t.Fatalf("missing graph error location: %s", &out)
			}
		})
	}
}

// A selector value too long to keep still weighs whole on the style budget, which is what refuses the pack.
func TestPluginVerifyNamesTheStyleBudgetForAnOverLongSelectorValue(t *testing.T) {
	dir := t.TempDir()
	writeVerifyFixture(t, dir, "plugin.yaml", verifyManifest)
	writeVerifyFixture(t, dir, "visuals/one.json", `{"schema":"omniview.visuals/v1","id":"sample/one","graph":{"types":[`+
		`{"target":{"provider":"sample","type":"item"},"when":[{"field":"name","op":"eq","value":"`+strings.Repeat("a", 33_000)+`"}],"tier":1}]}}`)

	var out, diagnostics bytes.Buffer
	code := run([]string{"plugin", "verify", "--path", dir, "--json"}, &out, &diagnostics)
	var failure struct {
		Error devcontract.Error `json:"error"`
	}
	if code == 0 || json.Unmarshal(out.Bytes(), &failure) != nil {
		t.Fatalf("exit %d: %s", code, &out)
	}
	want := `visuals.packs[0]: graph.types: at most 296 declarations and 32768 bytes of hints in the style of the type "item"`
	if failure.Error.Message != want {
		t.Fatalf("message %q, want %q", failure.Error.Message, want)
	}
}

// verify holds the plugin id to the rule that an install holds it to, and says the loader's sentence: the rule the id breaks, never the id.
func TestPluginVerifyRefusesAPluginIDThatBreaksTheRule(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: development tooling")
	}
	for _, id := range []string{"acme_widgets", "-acme", "acme-", "acme..widgets", "Acme", "omniview", strings.Repeat("a", 64)} {
		t.Run(id, func(t *testing.T) {
			dir := t.TempDir()
			writeVerifyFixture(t, dir, "plugin.yaml", strings.Replace(verifyManifest, "id: sample", "id: "+id, 1))
			writeVerifyFixture(t, dir, "visuals/one.json", verifyPlain)
			var out, diagnostics bytes.Buffer
			code := run([]string{"plugin", "verify", "--path", dir, "--json"}, &out, &diagnostics)
			var failure struct {
				Error devcontract.Error `json:"error"`
			}
			if code == 0 || json.Unmarshal(out.Bytes(), &failure) != nil || failure.Error.Code != "invalid_plugin_id" {
				t.Fatalf("exit %d: %s", code, &out)
			}
			if want := "plugin.yaml: id: " + ident.CheckPluginID(id).Error(); failure.Error.Message != want || strings.Contains(out.String(), "\""+id+"\"") {
				t.Fatalf("want the rule's sentence %q, got %s", want, &out)
			}
		})
	}
}

func TestPluginVerifyRefusesLinkedPackDirectory(t *testing.T) {
	if testing.Short() {
		t.Skip("slow: development tooling")
	}
	dir := t.TempDir()
	writeVerifyFixture(t, dir, "plugin.yaml", verifyManifest)
	writeVerifyFixture(t, dir, "other/one.json", verifyPlain)
	if err := os.Symlink("other", filepath.Join(dir, "visuals")); err != nil {
		t.Skipf("directory links unavailable: %v", err)
	}
	var out, diagnostics bytes.Buffer
	code := run([]string{"plugin", "verify", "--path", dir}, &out, &diagnostics)
	if code == 0 || !json.Valid(out.Bytes()) || !strings.Contains(diagnostics.String(), "unreadable_visual_file:") {
		t.Fatalf("expected refusal on both streams, exit %d: %s; %s", code, &out, &diagnostics)
	}
}
