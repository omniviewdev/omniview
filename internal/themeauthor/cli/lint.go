package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/spf13/cobra"
)

func lintCommand() *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "lint [path]",
		Short: "Check a theme family file or plugin folder",
		Long:  "Check bounds, schema, inheritance and accessibility. The path defaults to the current directory.\n\nJSON follows https://omniview.dev/schema/theme/lint/v1.json.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			result, err := LintPath(cmd.Context(), pathArg(args))
			if err != nil {
				return fail(statusFailure, "theme_lint_failed", err.Error())
			}
			out := cmd.OutOrStdout()
			if jsonOutput {
				err = json.NewEncoder(out).Encode(result)
			} else {
				err = writeFindings(out, result.Findings)
				if err == nil && !result.Failed() {
					_, err = fmt.Fprintln(out, "Theme lint passed.")
				}
			}
			if err != nil {
				return exit(statusFailure)
			}
			if result.Failed() {
				return exit(statusInvalid)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Emit a JSON report")
	return cmd
}

func writeFindings(w io.Writer, findings []LintFinding) error {
	for _, finding := range findings {
		location := fmt.Sprintf("%q", finding.File)
		if finding.Variant != "" {
			location += " / " + finding.Variant
		}
		if finding.Role != "" {
			location += " / " + finding.Role
		}
		if _, err := fmt.Fprintf(w, "%s: %s [%s] %s\n", location, finding.Severity, finding.Rule, singleLine(finding.Message)); err != nil {
			return err
		}
	}
	return nil
}

func invalidSource(cmd *cobra.Command, findings []LintFinding) error {
	if err := writeFindings(cmd.ErrOrStderr(), findings); err != nil {
		return exit(statusFailure)
	}
	return exit(statusInvalid)
}

func reportCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "report [path]",
		Short: "List the origin of each resolved role per variant",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			result, err := compilePath(cmd.Context(), pathArg(args))
			if err != nil {
				return fail(statusFailure, "theme_report_failed", err.Error())
			}
			if result.Failed() {
				return invalidSource(cmd, result.Findings)
			}
			for _, variant := range result.Variants {
				if writeErr := writeOrigins(cmd.OutOrStdout(), variant); writeErr != nil {
					return exit(statusFailure)
				}
			}
			return nil
		},
	}
}

func writeOrigins(w io.Writer, variant CompiledVariant) error {
	if _, err := fmt.Fprintf(w, "%q / %s / %s (%s, %s)\n", variant.File, variant.Family, variant.ID, variant.Scheme, variant.Contrast); err != nil {
		return err
	}
	for _, role := range slices.Sorted(maps.Keys(variant.Origins)) {
		color := variant.Colors[role]
		if color == "" {
			color = variant.PluginColors[role]
		}
		if _, err := fmt.Fprintf(w, "  %s %s: %s\n", role, color, describeOrigin(variant.Origins[role])); err != nil {
			return err
		}
	}
	return nil
}

func describeOrigin(origin RoleOrigin) string {
	var description string
	switch origin.Kind {
	case "authored":
		description = "set"
	case "inherited":
		switch origin.From {
		case "builtin":
			return "inherited from builtin:" + origin.BuiltinID
		case "theme":
			return "inherited from theme:" + origin.ThemeID
		default:
			description = "inherited from variant:" + origin.VariantID
		}
	case "derived":
		description = "derived from " + origin.Source
		if origin.Backdrop != "" {
			description += " over " + origin.Backdrop
		}
		return description
	}
	if origin.PaletteKey != "" {
		description += " (palette." + origin.PaletteKey + ")"
	}
	return description
}
