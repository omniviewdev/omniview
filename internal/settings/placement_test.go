package categories

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/settings"
)

// pageTop lists the settings that sit at the top of their page with no group on purpose: documents that a dedicated
// page edits, and values the window keeps for itself. Every other core setting names a group.
func pageTop() map[string]bool {
	return map[string]bool{
		"graphHistory.record": true, "graphHistory.excluded": true, "graphHistory.noticed": true,
		"layout.document": true, "keymap.bindings": true,
	}
}

// navPage is a page of the settings navigation: its parent, order and title.
type navPage struct {
	parent string
	order  int32
	label  string
}

// pages is the settings navigation of the host.
func pages() map[string]navPage {
	return map[string]navPage{
		"appearance":      {"", 10, "Appearance"},
		"layout":          {"appearance", 10, "Layout"},
		"resourceVisuals": {"appearance", 20, "Resource Visuals"},
		"keymap":          {"", 20, "Keymap"},
		"general":         {"", 30, "General"},
		"notifications":   {"general", 10, "Notifications"},
		"network":         {"general", 20, "Network & Proxy"},
		"checks":          {"general", 30, "Checks"},
		"editor":          {"", 40, "Editor"},
		"terminal":        {"", 50, "Terminal"},
		"graphHistory":    {"", 60, "Resource History"},
		"graph":           {"", 65, "Graph"},
		"extensions":      {"", 70, "Extensions"},
		"agentAccess":     {"", 75, "Agent access"},
		"telemetry":       {"", 80, "Privacy & Diagnostics"},
		"developer":       {"", 90, "Advanced"},
	}
}

var capitalWord = regexp.MustCompile(`\s[A-Z][a-z]`)

func properNouns() []string { return []string{" Omniview", " Option", " Meta"} }

func TestCorePagesCarryTheNavigationOfThePlan(t *testing.T) {
	for _, dev := range []bool{false, true} {
		cats := Definitions(dev)
		for i := range cats {
			c := &cats[i]
			require.NoError(t, settings.ValidateCategory(c), "dev=%v page=%s", dev, c.ID)
			want, ok := pages()[c.ID]
			require.True(t, ok, "page %q has a place in the navigation table", c.ID)
			assert.Equal(t, want.parent, c.Parent, c.ID)
			assert.Equal(t, want.order, c.Order, c.ID)
			assert.Equal(t, want.label, c.Label, c.ID)
		}
	}
}

func TestEveryCoreSettingNamesAGroupOrIsDeliberatelyOnThePageTop(t *testing.T) {
	for _, c := range Definitions(true) {
		for id, setting := range c.Settings {
			if pageTop()[c.ID+"."+id] {
				assert.Empty(t, setting.Group, "%s.%s sits at the page top", c.ID, id)
				continue
			}
			assert.NotEmpty(t, setting.Group, "%s.%s names a group", c.ID, id)
		}
	}
}

func TestCoreCopyIsSentenceCaseAndFreeOfBoilerplate(t *testing.T) {
	for _, c := range Definitions(true) {
		for id, setting := range c.Settings {
			where := c.ID + "." + id
			assert.NotContains(t, setting.Description, "Defaults to", where)
			assert.NotContains(t, setting.Description, "Defaults ", where)
			assert.NotContains(t, setting.Description, "Advanced:", where)
			label := setting.Label
			for _, noun := range properNouns() {
				label = strings.ReplaceAll(label, noun, "")
			}
			assert.False(t, capitalWord.MatchString(label), "%s label %q is sentence case", where, setting.Label)
		}
		for _, group := range c.Groups {
			words := strings.Fields(group.Label)
			assert.LessOrEqual(t, len(words), 4, "%s group %q has at most four words", c.ID, group.ID)
		}
	}
}

func TestCoreGroupsHoldTheSettingsOfThePlan(t *testing.T) {
	cases := []struct{ page, id, group string }{
		{"appearance", "theme", "theme"},
		{"appearance", "density", "layout-text"},
		{"appearance", "motion", "accessibility"},
		{"editor", "minimapEnabled", "minimap"},
		{"editor", "lineNumbers", "gutter"},
		{"terminal", "defaultShell", "shell"},
		{"terminal", "scrollback", "behavior"},
		{"graphHistory", "retentionDays", "storage"},
		{"graphHistory", "neighbourhoodDepth", "recording"},
		{"telemetry", "level", "sharing"},
		{"developer", "pprof_port", "profiling"},
		{"developer", "gopath", "toolchain"},
		{"extensions", "enabled", "extensions"},
		{"resourceVisuals", "remoteArtwork", "artwork"},
		{"general", "language", "language-region"},
	}
	byPage := map[string]settings.Category{}
	for _, c := range Definitions(true) {
		byPage[c.ID] = c
	}
	for _, tc := range cases {
		page, ok := byPage[tc.page]
		if !ok {
			continue // a page only the next shell draws
		}
		got, ok := page.Settings[tc.id]
		if !ok {
			continue // a setting only the next shell declares
		}
		assert.Equal(t, tc.group, got.Group, "%s.%s", tc.page, tc.id)
		assert.True(t, slices.ContainsFunc(page.Groups, func(g settings.Group) bool { return g.ID == tc.group }), "%s declares group %q", tc.page, tc.group)
	}
}

func TestSettingsOfAGroupKeepTheDeclaredOrder(t *testing.T) {
	editor := Editor
	var minimap []string
	for _, s := range editor.OrderedSettings() {
		if s.Group == "minimap" {
			minimap = append(minimap, s.ID)
		}
	}
	assert.Equal(t, []string{"minimapEnabled", "minimapSide", "minimapSize", "minimapScale", "minimapShowSlider"}, minimap)
	for _, id := range minimap[1:] {
		require.NotNil(t, editor.Settings[id].EnabledWhen, id)
		assert.Equal(t, "minimapEnabled", editor.Settings[id].EnabledWhen.Setting, id)
	}
}
