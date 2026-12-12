package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/internal/themecontract"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

type authorFamily struct {
	Schema   string            `json:"schema"`
	Contract int               `json:"contract"`
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Palette  map[string]string `json:"palette,omitempty"`
	Variants []authorVariant   `json:"variants"`
}

type authorVariant struct {
	ID           string                       `json:"id"`
	Name         string                       `json:"name"`
	Scheme       string                       `json:"scheme"`
	Contrast     string                       `json:"contrast,omitempty"`
	Extends      string                       `json:"extends,omitempty"`
	Colors       map[string]string            `json:"colors,omitempty"`
	PluginColors map[string]map[string]string `json:"pluginColors,omitempty"`
	SyntaxStyle  map[string]string            `json:"syntaxStyle,omitempty"`
	Presets      *authorPresets               `json:"presets,omitempty"`
	Material     string                       `json:"material,omitempty"`
}

type authorPresets struct {
	Shape string `json:"shape"`
}

type variantSlot struct {
	id, name, scheme, contrast string
}

var variantSlots = [...]variantSlot{
	{id: "dark", name: "Dark", scheme: "dark", contrast: "normal"},
	{id: "light", name: "Light", scheme: "light", contrast: "normal"},
	{id: "hc-dark", name: "High Contrast Dark", scheme: "dark", contrast: "high"},
	{id: "hc-light", name: "High Contrast Light", scheme: "light", contrast: "high"},
}

func newCommand() *cobra.Command {
	var from string
	var variants []string
	cmd := &cobra.Command{
		Use:   "new <id>",
		Short: "Create a theme-only plugin folder",
		Long: "Scaffold four variants unless --variants specifies a subset. With no --variants, " +
			"--from void or light selects that built-in's normal variant. A family file seeds matching " +
			"scheme and contrast slots in declaration order; other slots start from their built-ins.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			if !theme.ValidID(id) {
				return usage("theme ID must start with a lowercase letter and contain at most 64 lowercase letters, digits or hyphens")
			}
			if !portableFileName(id) {
				return usage("theme ID cannot be a reserved file name")
			}
			wanted := variants
			if !cmd.Flags().Changed("variants") {
				switch from {
				case "void":
					wanted = []string{"dark"}
				case "light":
					wanted = []string{"light"}
				}
			}
			slots, err := selectSlots(wanted)
			if err != nil {
				return err
			}
			var seeds []CompiledVariant
			if from != "" && from != "void" && from != "light" {
				result, err := compilePath(cmd.Context(), from)
				if err != nil {
					return fail(5, "theme_new_failed", err.Error())
				}
				if result.Failed() {
					return invalidSource(cmd, result.Findings)
				}
				seeds = result.Variants
			}
			family, err := scaffoldFamily(id, slots, seeds)
			if err != nil {
				return err
			}
			data, err := json.MarshalIndent(family, "", "  ")
			if err != nil {
				return fail(5, "theme_new_failed", err.Error())
			}
			data = append(data, '\n')
			familyPath := "themes/" + id + ".theme.json"
			result, err := compileSource(cmd.Context(), source{owner: id, families: []SourceFamily{{
				File: filepath.Join(id, filepath.FromSlash(familyPath)), Family: data,
			}}}, false)
			if err != nil {
				return fail(5, "theme_new_failed", err.Error())
			}
			if result.Failed() {
				return invalidSource(cmd, result.Findings)
			}
			if err := writeScaffold(family, familyPath, data); err != nil {
				return fail(5, "theme_new_failed", err.Error())
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Created %q.\n", id); err != nil {
				return exit(5)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "Use void, light, or a theme family file as a starting point")
	cmd.Flags().StringSliceVar(&variants, "variants", []string{"dark", "light", "hc-dark", "hc-light"}, "Comma-separated variant IDs")
	return cmd
}

func selectSlots(ids []string) ([]variantSlot, error) {
	if len(ids) == 0 {
		return nil, usage("select at least one variant")
	}
	slots := make([]variantSlot, 0, len(ids))
	var used uint8
	for _, id := range ids {
		id = strings.TrimSpace(id)
		found := false
		for i, slot := range variantSlots {
			if slot.id != id {
				continue
			}
			bit := uint8(1 << i)
			if used&bit != 0 {
				return nil, usage(fmt.Sprintf("duplicate variant %q", id))
			}
			used |= bit
			slots = append(slots, slot)
			found = true
			break
		}
		if !found {
			return nil, usage(fmt.Sprintf("unknown variant %q; choose dark, light, hc-dark or hc-light", id))
		}
	}
	return slots, nil
}

func scaffoldFamily(id string, slots []variantSlot, seeds []CompiledVariant) (authorFamily, error) {
	schema, contract := theme.CurrentFormat()
	words := strings.FieldsFunc(id, func(r rune) bool { return r == '-' })
	for i, word := range words {
		words[i] = strings.ToUpper(word[:1]) + word[1:]
	}
	family := authorFamily{
		Schema: schema, Contract: contract, ID: id, Name: strings.Join(words, " "),
		Variants: make([]authorVariant, 0, len(slots)),
	}
	// A single source family has one bounded palette. For bundles with
	// independently named palettes, retain the resolved values instead.
	var palette *map[string]string
	if len(seeds) != 0 && !slices.ContainsFunc(seeds[1:], func(seed CompiledVariant) bool {
		return seed.File != seeds[0].File
	}) {
		palette = &family.Palette
	}
	seeded := false
	for _, slot := range slots {
		variant := authorVariant{ID: slot.id, Name: slot.name, Scheme: slot.scheme, Contrast: slot.contrast}
		for _, seed := range seeds {
			if seed.Scheme == slot.scheme && seed.Contrast == slot.contrast {
				applySeed(&variant, seed, palette)
				seeded = true
				break
			}
		}
		if variant.Extends == "" {
			variant.Extends = "builtin:" + scaffoldBase(slot.scheme, slot.contrast)
			ink := "#93BCD6"
			if slot.scheme == "light" {
				ink = "#365875"
			}
			if len(seeds) == 0 {
				ink = seedColor(&family.Palette, slot.scheme+"-graph", ink)
			}
			variant.Colors = map[string]string{"graph-edge": ink, "graph-ring": ink}
		}
		family.Variants = append(family.Variants, variant)
	}
	if len(seeds) != 0 && !seeded {
		return authorFamily{}, fail(1, "theme_source_no_variant", "the source has no variant matching the requested scheme and contrast")
	}
	return family, nil
}

func applySeed(target *authorVariant, seed CompiledVariant, palette *map[string]string) {
	target.Extends = "builtin:" + seed.Base
	target.Colors = make(map[string]string)
	for role, origin := range seed.Origins {
		if origin.Kind != "authored" && origin.From != "variant" {
			continue
		}
		if color, ok := seed.Colors[role]; ok {
			target.Colors[role] = seedColor(palette, origin.PaletteKey, color)
		}
	}
	for role, color := range seed.PluginColors {
		owner, key, _ := strings.Cut(role, ".")
		if target.PluginColors == nil {
			target.PluginColors = make(map[string]map[string]string)
		}
		if target.PluginColors[owner] == nil {
			target.PluginColors[owner] = make(map[string]string)
		}
		target.PluginColors[owner][key] = seedColor(palette, seed.Origins[role].PaletteKey, color)
	}
	target.SyntaxStyle = seed.SyntaxStyle
	if seed.Presets.Shape != "default" {
		target.Presets = &seed.Presets
	}
	if seed.Material != "any" {
		target.Material = seed.Material
	}
}

func seedColor(palette *map[string]string, key, color string) string {
	if palette == nil || key == "" {
		return color
	}
	if *palette == nil {
		*palette = make(map[string]string)
	}
	(*palette)[key] = color
	return "{palette." + key + "}"
}

func scaffoldBase(scheme, contrast string) string {
	if contrast == "high" {
		return "high-contrast-" + scheme
	}
	if scheme == "light" {
		return "light"
	}
	return "void"
}

func writeScaffold(family authorFamily, familyPath string, data []byte) error {
	manifest, err := yaml.Marshal(pluginManifest{
		ID: family.ID, Version: "0.1.0", Name: family.Name, Description: "A theme pack for Omniview.", Category: "themes",
		Capabilities: []string{theme.Capability}, Themes: &theme.ThemesSpec{Families: []string{familyPath}},
	})
	if err != nil {
		return err
	}
	readme := fmt.Sprintf("# %s\n\nEdit `%s`, then run `ov-theme lint` and `ov-theme pack` from this directory.\n\nBefore distributing this theme, replace `LICENSE` and set `license` in `plugin.yaml`.\n", family.Name, familyPath)
	parent, err := os.OpenRoot(".")
	if err != nil {
		return err
	}
	defer parent.Close()
	if err := parent.Mkdir(family.ID, 0o755); err != nil {
		return err
	}
	root, err := openSubdirectory(parent, family.ID)
	if err != nil {
		return err
	}
	defer root.Close()
	// Publish the manifest last. Even an interrupted scaffold cannot be installed.
	if err := writeScaffoldFiles(root, []archiveMember{
		{name: familyPath, data: data}, {name: "README.md", data: []byte(readme)},
		{name: "LICENSE", data: []byte("Choose a license and replace this file before distributing the theme.\n")},
		{name: manifestName, data: manifest},
	}); err != nil {
		info, _ := root.Stat(".")
		removeOwned(parent, family.ID, info)
		return err
	}
	return nil
}

func writeScaffoldFiles(root *os.Root, files []archiveMember) error {
	if err := root.Mkdir("themes", 0o755); err != nil {
		return err
	}
	themes, err := openSubdirectory(root, "themes")
	if err != nil {
		return err
	}
	defer themes.Close()
	type createdFile struct {
		root *os.Root
		name string
		info os.FileInfo
	}
	created := make([]createdFile, 0, len(files))
	for _, input := range files {
		target, name := root, input.name
		if file, inside := strings.CutPrefix(name, "themes/"); inside {
			target, name = themes, file
		}
		file, err := target.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			var info os.FileInfo
			info, err = file.Stat()
			if err == nil {
				created = append(created, createdFile{root: target, name: name, info: info})
				_, err = file.Write(input.data)
			}
			err = errors.Join(err, file.Close())
		}
		if err != nil {
			for _, output := range created {
				removeOwned(output.root, output.name, output.info)
			}
			info, _ := themes.Stat(".")
			removeOwned(root, "themes", info)
			return err
		}
	}
	return nil
}

func removeOwned(root *os.Root, name string, owned os.FileInfo) {
	if owned != nil {
		if current, err := root.Lstat(name); err == nil && os.SameFile(current, owned) {
			_ = root.Remove(name)
		}
	}
}
