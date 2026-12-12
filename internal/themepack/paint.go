package themepack

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"sync"

	_ "embed"
)

//go:embed paint_vocabulary.json
var paintVocabularyJSON []byte

//nolint:gochecknoglobals // Reuse one lazily decoded, immutable paint vocabulary across cache checks.
var paintVocabulary = sync.OnceValue(loadPaintVocabulary)

type paintInputs struct {
	Contract        int                          `json:"contract"`
	Bases           map[string]map[string]string `json:"bases"`
	ColorDefaults   map[string]string            `json:"colorDefaults"`
	Derivations     [][3]string                  `json:"derivations"`
	TintPercentages map[string]int               `json:"tintPercentages"`

	digest [sha256.Size]byte
}

func loadPaintVocabulary() paintInputs {
	var paint paintInputs
	if err := json.Unmarshal(paintVocabularyJSON, &paint); err != nil {
		panic(fmt.Errorf("invalid generated paint vocabulary: %w", err))
	}
	paint.digest = sha256.Sum256(paintVocabularyJSON)
	return paint
}

// PaintContract identifies the canonical output vocabulary and built-in paints.
func PaintContract() (int, [sha256.Size]byte) {
	paint := paintVocabulary()
	return paint.Contract, paint.digest
}

// CacheColors resolves a structurally validated candidate for exact cache
// verification. Contrast admission still belongs to the kit. Plugin colors
// retain their namespaced keys and never include a CSS property prefix.
func CacheColors(variant Variant) map[string]string {
	baseID := variant.Base
	if variant.NoBuiltinBase {
		baseID = ""
	}
	paint := paintVocabulary()
	base := paint.Bases[baseID]
	colors := make(map[string]string, max(len(base), len(paint.ColorDefaults))+len(variant.Colors))
	if base == nil {
		maps.Copy(colors, paint.ColorDefaults)
	} else {
		maps.Copy(colors, base)
	}
	maps.Copy(colors, variant.Colors)
	island := colors["bg-island"]
	islandChanged := island != base["bg-island"]
	percent := paint.TintPercentages[baseID]
	if percent == 0 {
		percent = paint.TintPercentages["default"]
	}
	for _, rule := range paint.Derivations {
		target, source, operation := rule[0], rule[1], rule[2]
		if _, authored := variant.Colors[target]; authored {
			continue
		}
		value := colors[source]
		if base != nil && value == base[source] && (operation != "tint" || !islandChanged) {
			continue
		}
		if operation == "tint" {
			colors[target] = mixCacheTint(value, island, percent)
		} else {
			colors[target] = value
		}
	}
	return colors
}

// Match the kit's premultiplied sRGB mix with integer rounding of each byte.
// Both inputs are validated 6- or 8-digit hex literals.
func mixCacheTint(hue, surface string, percent int) string {
	const (
		percentScale  = 100
		halfUnitScale = 2
		opaque        = 255 * percentScale
		hexUpper      = "0123456789ABCDEF"
		channelPairs  = 3
	)
	h, s := rgbCacheBytes(hue), rgbCacheBytes(surface)
	hWeight, sWeight := percent*int(h[3]), (percentScale-percent)*int(s[3])
	total := hWeight + sWeight
	if total == 0 {
		return "#00000000"
	}
	color := [9]byte{'#'}
	for i := range channelPairs {
		weighted := hWeight*int(h[i]) + sWeight*int(s[i])
		value := (halfUnitScale*weighted + total) / (halfUnitScale * total)
		color[1+2*i], color[2+2*i] = hexUpper[value>>4], hexUpper[value&15]
	}
	if total == opaque {
		return string(color[:7])
	}
	alpha := (total + percentScale/halfUnitScale) / percentScale
	color[7], color[8] = hexUpper[alpha>>4], hexUpper[alpha&15]
	return string(color[:])
}

func rgbCacheBytes(color string) [4]byte {
	channels := [4]byte{0, 0, 0, 255}
	_, _ = hex.Decode(channels[:], []byte(color[1:]))
	return channels
}
