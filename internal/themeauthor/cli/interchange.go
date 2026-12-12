package cli

import (
	"encoding/json"
	strictjson "encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/internal/themecontract"
	"github.com/spf13/cobra"
)

const (
	maxInterchangeBytes = 1 << 20
	interchangeOwner    = "ov-theme"
)

var (
	importIDBreak = regexp.MustCompile(`[^a-z0-9]+`)
	pointerEscape = strings.NewReplacer("~", "~0", "/", "~1")
)

type interchangeIssue struct {
	path, kind, message string
}

type importIdentity struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Variant  string `json:"variant"`
	Scheme   string `json:"scheme"`
	Contrast string `json:"contrast,omitempty"`
}

func addInterchangeCommands(root *cobra.Command) {
	var importFormat, importOut, importBase, importID string
	importCmd := &cobra.Command{
		Use:   "import <file>",
		Short: "Convert local DTCG or VS Code colors into a theme family",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if importFormat != "dtcg" && importFormat != "vscode" {
				return usage("import format must be dtcg or vscode")
			}
			if cmd.Flags().Changed("id") && !theme.ValidID(importID) {
				return usage("--id must be a lowercase theme ID starting with a letter")
			}
			input := args[0]
			source, err := readInterchangeInput(input)
			if err != nil {
				var fileErr *os.PathError
				if errors.As(err, &fileErr) {
					return fail(5, "theme_import", err.Error())
				}
				return fail(1, "theme_import", err.Error())
			}
			var output []byte
			var issues []interchangeIssue
			if importFormat == "dtcg" {
				output, issues, err = importDTCG(cmd.Context(), input, source, importBase, importID)
			} else {
				output, issues, err = importVSCode(cmd.Context(), input, source, importBase, importID)
			}
			slices.SortStableFunc(issues, func(a, b interchangeIssue) int { return strings.Compare(a.path, b.path) })
			for _, issue := range issues {
				if _, reportErr := fmt.Fprintf(cmd.ErrOrStderr(), "%q: %q: %s: %s\n", input, issue.path, issue.kind, issue.message); reportErr != nil {
					return exit(5)
				}
			}
			if err != nil {
				var failure *commandError
				if errors.As(err, &failure) {
					return err
				}
				return fail(1, "theme_import", fmt.Sprintf("%q: %v", input, err))
			}
			return writeInterchangeOutput(cmd, importOut, output)
		},
	}
	importCmd.Flags().StringVar(&importFormat, "format", "dtcg", "input format: dtcg or vscode")
	importCmd.Flags().StringVarP(&importOut, "out", "o", "-", "write family to a new file (or - for stdout)")
	importCmd.Flags().StringVar(&importBase, "base", "", "built-in theme to inherit from")
	importCmd.Flags().StringVar(&importID, "id", "", "override the imported family ID")

	var exportFormat, exportOut, exportVariant string
	exportCmd := &cobra.Command{
		Use:   "export <builtin-id|family-path>",
		Short: "Export one compiled palette as DTCG color tokens",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if exportFormat != "dtcg" {
				return usage("export format must be dtcg")
			}
			variant, err := resolveExportVariant(cmd, args[0], exportVariant)
			if err != nil {
				return err
			}
			data, err := exportDTCG(variant)
			if err != nil {
				return fail(1, "theme_export", err.Error())
			}
			return writeInterchangeOutput(cmd, exportOut, data)
		},
	}
	exportCmd.Flags().StringVar(&exportFormat, "format", "dtcg", "output format: dtcg")
	exportCmd.Flags().StringVarP(&exportOut, "out", "o", "-", "write tokens to a new file (or - for stdout)")
	exportCmd.Flags().StringVar(&exportVariant, "variant", "", "variant ID or family/variant when exporting a family")
	root.AddCommand(importCmd, exportCmd)
}

func resolveExportVariant(cmd *cobra.Command, source, selected string) (CompiledVariant, error) {
	if theme.ValidID(source) {
		if _, err := os.Stat(source); errors.Is(err, os.ErrNotExist) {
			if selected != "" {
				return CompiledVariant{}, usage("--variant is only for family paths")
			}
			variant, err := compileBuiltin(cmd.Context(), source)
			if err != nil {
				return CompiledVariant{}, interchangeCompilerError(err)
			}
			return variant, nil
		}
	}
	result, err := compilePath(cmd.Context(), source)
	if err != nil {
		return CompiledVariant{}, interchangeCompilerError(err)
	}
	if result.Failed() {
		return CompiledVariant{}, invalidSource(cmd, result.Findings)
	}
	if selected == "" {
		if len(result.Variants) != 1 {
			return CompiledVariant{}, usage("select one variant with --variant")
		}
		return result.Variants[0], nil
	}
	match := -1
	for i, variant := range result.Variants {
		if selected != variant.ID && selected != variant.Family+"/"+variant.ID {
			continue
		}
		if match != -1 {
			return CompiledVariant{}, usage("variant ID is ambiguous; select --variant <family>/<variant>")
		}
		match = i
	}
	if match == -1 {
		return CompiledVariant{}, fail(1, "theme_export", fmt.Sprintf("no variant %q in %q", selected, source))
	}
	return result.Variants[match], nil
}

func readInterchangeInput(path string) ([]byte, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return readBundleMember(root, filepath.Base(path), maxInterchangeBytes)
}

func writeInterchangeOutput(cmd *cobra.Command, path string, data []byte) error {
	if path == "-" {
		if _, err := cmd.OutOrStdout().Write(data); err != nil {
			return exit(5)
		}
		return nil
	}
	folder, name := filepath.Split(path)
	if name == "" {
		return fail(5, "theme_output", "output path must name a file")
	}
	if folder == "" {
		folder = "."
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return fail(5, "theme_output", err.Error())
	}
	defer root.Close()
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fail(5, "theme_output", err.Error())
	}
	info, err := file.Stat()
	if err == nil {
		_, err = file.Write(data)
	}
	if err := errors.Join(err, file.Close()); err != nil {
		removeOwned(root, name, info)
		return fail(5, "theme_output", err.Error())
	}
	return nil
}

func parseInterchangeObject(data []byte) (map[string]any, error) {
	var doc map[string]any
	if err := strictjson.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if doc == nil {
		return nil, errors.New("expected a JSON object")
	}
	return doc, nil
}

func interchangeString(doc map[string]any, key string) (string, error) {
	value, set := doc[key]
	if !set {
		return "", nil
	}
	text, ok := value.(string)
	if !ok || strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("%q must be a nonblank string", key)
	}
	return text, nil
}

func newImportFamily(source string, identity importIdentity, id, base string, colors map[string]string) authorFamily {
	if identity.Name == "" {
		file := filepath.Base(source)
		identity.Name = strings.TrimSuffix(file, filepath.Ext(file))
		identity.Name = strings.TrimSuffix(identity.Name, "-color-theme")
	}
	if id == "" {
		id = identity.ID
	}
	if id == "" {
		id = strings.Trim(importIDBreak.ReplaceAllString(strings.ToLower(identity.Name), "-"), "-")
		if id == "" || id[0] < 'a' || id[0] > 'z' {
			id = "theme-" + id
		}
		id = strings.TrimRight(id[:min(len(id), 64)], "-")
	}
	if identity.Variant == "" {
		identity.Variant = identity.Scheme
		if identity.Contrast == "high" {
			identity.Variant = "hc-" + identity.Scheme
		}
	}
	variant := authorVariant{ID: identity.Variant, Name: identity.Name, Scheme: identity.Scheme, Contrast: identity.Contrast, Colors: colors}
	if base != "" {
		variant.Extends = "builtin:" + base
	}
	schema, contract := theme.CurrentFormat()
	return authorFamily{Schema: schema, Contract: contract, ID: id, Name: identity.Name, Variants: []authorVariant{variant}}
}

func encodeInterchange(data any) ([]byte, error) {
	encoded, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(encoded, '\n'), nil
}

func interchangeCompilerError(err error) error {
	var failure *commandError
	if errors.As(err, &failure) {
		return err
	}
	return fail(5, "theme_compiler", err.Error())
}

func interchangeLintErrors(result compilation) string {
	var messages []string
	for _, finding := range result.Findings {
		if finding.Severity == "error" {
			messages = append(messages, finding.Rule+": "+finding.Message)
		}
	}
	return strings.Join(messages, "; ")
}
