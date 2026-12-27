package categories

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/omniviewdev/plugin-sdk/settings"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The UI's tests draw hand-written copies of the host's categories (ui-next/shell/settings/model/testing.ts). This test
// ties every copy to the declaration: the category's label, description, order and groups, and each setting's type,
// label, description, default, group, order, display and unit, so that a rename or a regrouping here cannot leave the
// page's tests proving the old page.

var (
	fixtureCategory = regexp.MustCompile(`(?m)^export const (\w+) = category\('(\w+)', '((?:[^'\\]|\\.)*)', '((?:[^'\\]|\\.)*)', '(\w+)', \[$`)
	fixtureMeta     = regexp.MustCompile(`(?m)^\], (\{.*\})\);$`)
	fixtureGroup    = regexp.MustCompile(`\{ id: '([\w-]+)', label: '((?:[^'\\]|\\.)*)'(?:, parent: '([\w-]+)')?(?:, collapsed: true)?, order: (\d+)(?:, collapsed: true)? \}`)
	fixtureLine     = regexp.MustCompile(`(?m)^\s*setting\('(\w+)', '(\w+)', '((?:[^'\\]|\\.)*)', '((?:[^'\\]|\\.)*)', ('(?:[^'\\]|\\.)*'|true|false|\d+(?:\.\d+)?|\[\])(.*)\),$`)
	fixtureOrder    = regexp.MustCompile(`order: (\d+)`)
)

func quoted(key, line string) string {
	match := regexp.MustCompile(key + `: '((?:[^'\\]|\\.)*)'`).FindStringSubmatch(line)
	if match == nil {
		return ""
	}
	return unescape(match[1])
}

func TestTheUIsCopiesOfTheCategoriesSayWhatTheHostDeclares(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "ui-next", "shell", "settings", "model", "testing.ts"))
	require.NoError(t, err)
	text := string(raw)

	copies := map[string]bool{}
	for _, head := range fixtureCategory.FindAllStringSubmatchIndex(text, -1) {
		name, id := text[head[2]:head[3]], text[head[4]:head[5]]
		label, description, icon := unescape(text[head[6]:head[7]]), unescape(text[head[8]:head[9]]), text[head[10]:head[11]]
		rest := text[head[1]:]
		end := fixtureMeta.FindStringSubmatchIndex(rest)
		if end == nil {
			end = []int{strings.Index(rest, "\n]);") + 1, 0}
		}
		body, meta := rest[:end[0]], ""
		if len(end) > 2 && end[2] >= 0 {
			meta = rest[end[2]:end[3]]
		}
		copies[id] = true

		var declared = findCategory(t, id)
		if declared == nil {
			t.Errorf("%s: the UI's copy of %q is of a category the host does not declare", name, id)
			continue
		}
		assert.Equal(t, [3]string{declared.Label, declared.Description, declared.Icon}, [3]string{label, description, icon}, "%s: the category says what the host declares", id)
		if declared.Order != 0 {
			assert.Equal(t, fmt.Sprintf("order: %d", declared.Order), fixtureOrder.FindString(meta), "%s: the category's order", id)
		}
		groups := fixtureGroup.FindAllStringSubmatch(meta, -1)
		require.Len(t, groups, len(declared.Groups), "%s: the category's groups", id)
		for i, group := range declared.Groups {
			order, _ := strconv.Atoi(groups[i][4])
			assert.Equal(t, [4]string{group.ID, group.Label, group.Parent, fmt.Sprint(group.Order)}, [4]string{groups[i][1], unescape(groups[i][2]), groups[i][3], fmt.Sprint(order)}, "%s: group %d", id, i)
		}

		seen := map[string]bool{}
		for _, match := range fixtureLine.FindAllStringSubmatch(body, -1) {
			setting, ok := declared.Settings[match[1]]
			if !assert.True(t, ok, "%s: the UI's copy declares %q, which the host does not", id, match[1]) {
				continue
			}
			seen[match[1]] = true
			assert.Equal(t, [3]string{string(setting.Type), setting.Label, setting.Description}, [3]string{match[2], unescape(match[3]), unescape(match[4])}, "%s.%s says what the host declares", id, match[1])
			if match[1] != "defaultShell" && !setting.Sensitive && setting.Type != "password" {
				def := match[5]
				if strings.HasPrefix(def, "'") {
					def = unescape(def[1 : len(def)-1])
				}
				assert.Equal(t, fmt.Sprint(setting.Default), def, "%s.%s has the host's default", id, match[1])
			}
			extra := match[6]
			assert.Equal(t, setting.Group, quoted("group", extra), "%s.%s sits in the host's group", id, match[1])
			assert.Equal(t, string(setting.Display), quoted("display", extra), "%s.%s is drawn as the host says", id, match[1])
			assert.Equal(t, setting.Unit, quoted("unit", extra), "%s.%s has the host's unit", id, match[1])
			assert.Equal(t, setting.Order, orderOf(extra), "%s.%s has the host's order", id, match[1])
			assert.Equal(t, bound(setting.Min), numberOf("min", extra), "%s.%s has the host's lower bound", id, match[1])
			assert.Equal(t, bound(setting.Max), numberOf("max", extra), "%s.%s has the host's upper bound", id, match[1])
			assert.Equal(t, setting.RequiresRestart, strings.Contains(extra, "requiresRestart: true"), "%s.%s restart", id, match[1])
		}
		for sid := range declared.Settings {
			assert.True(t, seen[sid], "%s: the UI's copy lacks the setting %q the host declares", id, sid)
		}
	}
	for _, id := range []string{"general", "appearance", "terminal", "editor", "developer", "telemetry", "keymap"} {
		assert.True(t, copies[id], "the fixture has a copy of %q", id)
	}
}

func bound(value *float64) string {
	if value == nil {
		return ""
	}
	return strconv.FormatFloat(*value, 'f', -1, 64)
}

func numberOf(key, extra string) string {
	match := regexp.MustCompile(`[ {,]` + key + `: (-?\d+(?:\.\d+)?)`).FindStringSubmatch(extra)
	if match == nil {
		return ""
	}
	return match[1]
}

func orderOf(extra string) int32 {
	match := fixtureOrder.FindStringSubmatch(extra)
	if match == nil {
		return 0
	}
	n, _ := strconv.Atoi(match[1])
	return int32(n)
}

func findCategory(t *testing.T, id string) *settings.Category {
	t.Helper()
	for _, category := range Definitions(false) {
		if category.ID != id {
			continue
		}
		// The copy is of what every system declares: macOS adds a group and a toggle of its own.
		if id == Notifications.ID {
			category.Groups = notificationGroups("")
			category.Settings = arrange(notificationSettings(""), notificationsRows()...)
		}
		return &category
	}
	return nil
}
