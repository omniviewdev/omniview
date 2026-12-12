package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/omniviewdev/omniview/internal/themeauthor/cli/internal/preview"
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
					return exit(statusFailure)
				}
				return nil
			}
			if out == "" {
				return usage("--out requires a directory")
			}
			result, err := compilePath(cmd.Context(), pathArg(args))
			if err != nil {
				return fail(statusFailure, "theme_preview_failed", err.Error())
			}
			if result.Failed() {
				return invalidSource(cmd, result.Findings)
			}
			if renderErr := renderPreviews(cmd, result.Variants, out, browser); renderErr != nil {
				return fail(statusFailure, "theme_preview_failed", renderErr.Error())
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
	if mkdirErr := os.MkdirAll(out, publicDirMode); mkdirErr != nil {
		return mkdirErr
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
		image, captureErr := renderer.Capture(variant.Definition)
		if captureErr != nil {
			return fmt.Errorf("%s: %w", name, captureErr)
		}
		if writeErr := os.WriteFile(filepath.Join(stage, name), image, publicFileMode); writeErr != nil {
			return writeErr
		}
		names = append(names, name)
	}
	for _, name := range names {
		destination := filepath.Join(out, name)
		if renameErr := os.Rename(filepath.Join(stage, name), destination); renameErr != nil {
			return renameErr
		}
		if _, writeErr := fmt.Fprintln(cmd.OutOrStdout(), destination); writeErr != nil {
			return writeErr
		}
	}
	return nil
}
