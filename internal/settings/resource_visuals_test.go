package categories

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/visualassets"
)

const (
	validVisualRule   = `{"id":"user/blue","target":{"provider":"kubernetes","type":"k8s:apps/deployments"},"style":{"tone":"blue"}}`
	invalidVisualRule = `{"id":"no-prefix","target":{"provider":"kubernetes","type":"k8s:apps/deployments"},"style":{"tone":"blue"}}`
)

func visualDocumentOf(revision int, rules ...string) string {
	return fmt.Sprintf(`{"version":2,"revision":%d,"rules":[%s]}`, revision, strings.Join(rules, ","))
}

func openAssets(t *testing.T) *visualassets.Disk {
	t.Helper()
	assets, err := visualassets.Open(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(assets.Close)
	return assets
}

func visualPNG(t *testing.T) []byte {
	t.Helper()
	picture := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	picture.SetNRGBA(0, 0, color.NRGBA{R: 200, A: 255})
	var out bytes.Buffer
	require.NoError(t, png.Encode(&out, picture))
	return out.Bytes()
}

func TestVisualDocumentToleratesInvalidRulesButNotABrokenEnvelope(t *testing.T) {
	require.True(t, validateVisualDocument(visualDefaultDocument).Valid)
	require.True(t, validateVisualDocument(visualDocumentOf(3, validVisualRule, invalidVisualRule)).Valid,
		"an invalid rule is skipped and reported by the engine, never fails the document")
	for name, value := range map[string]any{
		"not text":  42,
		"not JSON":  "{",
		"version 1": `{"version":1,"revision":0,"rules":[],"packs":[],"disabledPacks":[],"assets":{}}`,
		"oversize":  visualDocumentOf(1, `{"id":"user/x","label":"`+strings.Repeat("x", visualDocumentLimit)+`"}`),
		"revision":  `{"version":2,"revision":9007199254740992,"rules":[]}`,
	} {
		require.False(t, validateVisualDocument(value).Valid, name)
	}
}

func TestVisualGuardRefusesStaleNewlyInvalidAndMissingAssets(t *testing.T) {
	assets := openAssets(t)
	guard := GuardResourceVisuals(assets)
	stored := visualDocumentOf(4, validVisualRule, invalidVisualRule)

	require.NoError(t, guard(stored, visualDocumentOf(5, validVisualRule, invalidVisualRule)),
		"a rule already invalid in the stored document does not block an edit")
	require.NoError(t, guard(stored, visualDocumentOf(5)), "reset always passes")
	require.Equal(t, codes.Aborted, status.Code(guard(stored, visualDocumentOf(4))))
	require.Equal(t, codes.Aborted, status.Code(guard(stored, visualDocumentOf(6))))

	changed := strings.Replace(invalidVisualRule, `"blue"`, `"red"`, 1)
	require.Equal(t, codes.InvalidArgument, status.Code(guard(stored, visualDocumentOf(5, validVisualRule, changed))),
		"a commit may not write a new invalid rule")
	require.Equal(t, codes.InvalidArgument, status.Code(guard(stored, `{"version":2,"revision":5,"rules":[],"extra":1}`)))
	require.Equal(t, codes.InvalidArgument, status.Code(guard(stored, 7)))

	missing := strings.Repeat("ab", 32)
	withAsset := func(id string) string {
		return `{"id":"user/art","target":{"provider":"kubernetes","type":"k8s:/pods"},"style":{"asset":"` + id + `"}}`
	}
	require.Equal(t, codes.InvalidArgument, status.Code(guard(stored, visualDocumentOf(5, withAsset(missing)))))
	asset, err := assets.Put(t.Context(), "art.png", visualPNG(t), visualassets.Side)
	require.NoError(t, err)
	require.NoError(t, guard(stored, visualDocumentOf(5, withAsset(asset.ID))))
}

func TestVisualMigrationMovesV1AssetsIntoTheStore(t *testing.T) {
	assets := openAssets(t)
	raster := visualPNG(t)
	v1, err := json.Marshal(map[string]any{
		"version": 1, "revision": 7,
		"rules": []any{
			map[string]any{
				"id": "user/grafana", "label": "Grafana", "target": map[string]any{"provider": "kubernetes", "type": "k8s:apps/deployments"},
				"all":      []any{map[string]any{"field": "images", "op": "in", "values": []any{"docker.io/grafana/grafana"}}},
				"visual":   map[string]any{"glyph": "chart", "tone": "orange", "assetId": "user/" + strings.Repeat("0", 64)},
				"identity": "grafana", "propagate": true, "order": 3,
			},
			map[string]any{"id": "user/lost", "target": map[string]any{"provider": "kubernetes", "type": "k8s:/pods"}, "all": []any{},
				"visual": map[string]any{"assetId": "user/" + strings.Repeat("1", 64)}},
		},
		"packs": []any{map[string]any{"version": 1, "id": "team/pack", "rules": []any{
			map[string]any{"id": "db", "target": map[string]any{"provider": "kubernetes", "type": "k8s:apps/statefulsets"}, "all": []any{}, "visual": map[string]any{"tone": "teal"}},
		}}},
		"disabledPacks": []any{"team/pack", "kubernetes/kinds"},
		"assets":        map[string]any{"user/" + strings.Repeat("0", 64): visualV1AssetPrefix + base64.StdEncoding.EncodeToString(raster)},
	})
	require.NoError(t, err)

	values, changed := MigrateResourceVisuals(assets)(map[string]any{"configuration": string(v1), "remoteArtwork": true})
	require.True(t, changed)
	require.Equal(t, true, values["remoteArtwork"])
	migrated, ok := values["configuration"].(string)
	require.True(t, ok, "the migrated document is text")
	require.True(t, validateVisualDocument(migrated).Valid)
	require.NotContains(t, migrated, "data:image")

	type packs struct {
		Disabled []string `json:"disabled"`
	}
	var document struct {
		Version  int              `json:"version"`
		Revision int              `json:"revision"`
		Rules    []map[string]any `json:"rules"`
		Packs    packs            `json:"packs"`
	}
	require.NoError(t, json.Unmarshal([]byte(migrated), &document))
	require.Equal(t, 2, document.Version)
	require.Equal(t, 7, document.Revision)
	require.Equal(t, []string{"kubernetes/kinds"}, document.Packs.Disabled)
	require.Len(t, document.Rules, 3)

	grafana := document.Rules[0]
	style, ok := grafana["style"].(map[string]any)
	require.True(t, ok, "the migrated rule has a style")
	asset, ok := style["asset"].(string)
	require.True(t, ok, "the migrated style names its image")
	stored, ok := assets.Lookup(asset)
	require.True(t, ok, "the inline PNG moved into the store")
	require.Equal(t, map[string]any{"icon": "chart", "tone": "orange", "asset": stored.ID, "identity": "grafana"}, style)
	require.Equal(t, "Grafana", grafana["label"])
	require.Equal(t, true, grafana["propagate"])
	require.InDelta(t, 3, grafana["order"], 0)
	require.Equal(t, []any{map[string]any{"field": "images", "op": "in", "values": []any{"docker.io/grafana/grafana"}}}, grafana["when"])
	require.NotContains(t, grafana, "all")

	require.Equal(t, map[string]any{}, document.Rules[1]["style"], "a reference to an image that was not stored is dropped")

	imported := document.Rules[2]
	require.Regexp(t, `^user/[0-9a-f]{16}$`, imported["id"])
	require.Equal(t, "team/pack / db", imported["label"])
	require.Equal(t, false, imported["enabled"], "a disabled imported pack stays off")
	require.Equal(t, map[string]any{"tone": "teal"}, imported["style"])

	again, changed := MigrateResourceVisuals(assets)(values)
	require.False(t, changed, "a sound version 2 document is left alone")
	require.Equal(t, migrated, again["configuration"])
}

func TestVisualMigrationSalvagesADamagedV2Envelope(t *testing.T) {
	migrate := MigrateResourceVisuals(openAssets(t))
	values, changed := migrate(map[string]any{"configuration": `{"version":2,"revision":"9","rules":[` + validVisualRule + `],"packs":{"disabled":["kubernetes/kinds"]},"extra":1}`})
	require.True(t, changed)
	configuration, ok := values["configuration"].(string)
	require.True(t, ok, "the salvaged document is text")
	require.JSONEq(t, `{"version":2,"revision":0,"rules":[`+validVisualRule+`],"packs":{"disabled":["kubernetes/kinds"]}}`, configuration)
	require.True(t, validateVisualDocument(values["configuration"]).Valid)

	for _, unreadable := range []string{"not json", `["version",2]`, `{"version":3,"rules":[]}`} {
		values, changed = migrate(map[string]any{"configuration": unreadable})
		require.False(t, changed, unreadable)
		require.Equal(t, unreadable, values["configuration"])
	}
}

// What a release before the overrides does with them is to leave them: they are a setting it does not know, and nothing of them is in the rules document, which it would mend.
func TestVisualOverridesAreASettingOfTheirOwn(t *testing.T) {
	assets := openAssets(t)
	guard := GuardVisualOverrides(assets)
	document := func(types string) string {
		return `{"version":1,"types":[` + types + `],"packs":[{"rule":"kubernetes/kinds/a","off":true}]}`
	}
	const good, bad = `{"target":{"provider":"kubernetes","type":"k8s:/pods"},"style":{"tone":"red"}}`, `{"target":{"provider":"kubernetes","type":"k8s:/nodes"},"style":{}}`
	require.True(t, validateVisualOverrides(visualDefaultOverrides).Valid)
	require.NoError(t, guard(visualDefaultOverrides, document(good)))
	require.Equal(t, codes.InvalidArgument, status.Code(guard(document(good), document(good+","+bad))))
	require.NoError(t, guard(document(bad), document(bad+","+good)), "an entry that was invalid already never blocks a change")
	missing := `{"target":{"provider":"kubernetes","type":"k8s:/pods"},"style":{"asset":"` + strings.Repeat("a", 64) + `"}}`
	require.Equal(t, codes.InvalidArgument, status.Code(guard(document(good), document(missing))))
	require.Equal(t, codes.InvalidArgument, status.Code(guard(document(good), `{"version":1,"later":1}`)))
	require.Equal(t, codes.InvalidArgument, status.Code(guard(document(good), 7)))
	// A damaged one is kept, so that it can be said, and another can be written over it.
	require.True(t, validateVisualOverrides("{").Valid)
	require.Equal(t, codes.InvalidArgument, status.Code(guard(document(good), "{")))
	require.NoError(t, guard("{", document(good)))

	values := map[string]any{"configuration": visualDocumentOf(4, validVisualRule), "overrides": document(good)}
	_, changed := MigrateResourceVisuals(assets)(values)
	require.False(t, changed)
	require.False(t, validateVisualDocument(`{"version":2,"revision":1,"rules":[],"types":[]}`).Valid, "the rules document holds what every release reads")
}
