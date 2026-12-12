package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/omniviewdev/omniview/internal/themeauthor/cli/internal/preview"
	"github.com/spf13/cobra"
)

func addPreviewCommand(root *cobra.Command) {
	var out, browser string
	var showLicenses bool
	cmd := &cobra.Command{
		Use:   "preview [path]",
		Short: "Render a ThemeGallery PNG for each variant with local Chromium",
		Long: "Lint the theme plugin or family, then render <family>_<variant>.png for each variant. " +
			"The path defaults to the current directory. Requires Node.js and an installed Chromium browser; nothing is downloaded. " +
			"Only matching PNG filenames are replaced. Use an empty output directory for an exact snapshot.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if showLicenses {
				if _, err := fmt.Fprint(cmd.OutOrStdout(), preview.Licenses()); err != nil {
					return exit(5)
				}
				return nil
			}
			if out == "" {
				return usage("--out requires a directory")
			}
			result, err := compilePath(cmd.Context(), pathArg(args))
			if err != nil {
				return fail(5, "theme_preview_failed", err.Error())
			}
			if result.Failed() {
				return invalidSource(cmd, result.Findings)
			}
			if err := renderPreviews(cmd, result.Variants, out, browser); err != nil {
				return fail(5, "theme_preview_failed", err.Error())
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&out, "out", "o", "previews", "Directory for rendered PNGs")
	cmd.Flags().StringVar(&browser, "browser", "", "Chromium executable (auto-detected by default)")
	cmd.Flags().BoolVar(&showLicenses, "licenses", false, "Print bundled gallery license notices instead of rendering")
	root.AddCommand(cmd)
}

func renderPreviews(cmd *cobra.Command, variants []CompiledVariant, out, browser string) error {
	renderer, err := preview.Open(cmd.Context(), browser)
	if err != nil {
		return err
	}
	defer renderer.Close()
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(out, ".ov-theme-preview-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	// Stage inside the destination so only complete captures are published and renames stay on one filesystem.
	names := make([]string, 0, len(variants))
	for _, variant := range variants {
		name := variant.Family + "_" + variant.ID + ".png"
		image, err := renderer.Capture(variant.Definition)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if err := os.WriteFile(filepath.Join(stage, name), image, 0o644); err != nil {
			return err
		}
		names = append(names, name)
	}
	for _, name := range names {
		destination := filepath.Join(out, name)
		if err := os.Rename(filepath.Join(stage, name), destination); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), destination); err != nil {
			return err
		}
	}
	return nil
}
