package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"time"

	theme "github.com/omniviewdev/omniview/internal/themecontract"

	_ "embed"
)

//go:embed compiler.js.txt
var compiler string

const (
	compilerTimeout = 15 * time.Second
	severityError   = "error"
)

// LintFinding locates a schema, compilation, or accessibility diagnostic.
type LintFinding struct {
	File     string `json:"file"`
	Variant  string `json:"variant,omitempty"`
	Role     string `json:"role,omitempty"`
	Severity string `json:"severity"`
	Rule     string `json:"rule"`
	Message  string `json:"message"`
}

// LintReport is the structured result of validating a plugin folder or family.
type LintReport struct {
	Findings []LintFinding `json:"findings"`
}

// Failed reports whether any finding prevents admission.
func (report LintReport) Failed() bool {
	return slices.ContainsFunc(report.Findings, func(f LintFinding) bool { return f.Severity == severityError })
}

// SourceFamily pairs an original theme document with its diagnostic location.
type SourceFamily struct {
	File   string          `json:"file"`
	Family json.RawMessage `json:"family"`
}

// RoleOrigin identifies why a role has its resolved color.
type RoleOrigin struct {
	Kind         string `json:"kind"`
	From         string `json:"from"`
	VariantID    string `json:"variantId"`
	DeclaredRole string `json:"declaredRole"`
	PaletteKey   string `json:"paletteKey"`
	BuiltinID    string `json:"builtinId"`
	ThemeID      string `json:"themeId"`
	Source       string `json:"source"`
	Backdrop     string `json:"backdrop"`
}

// CompiledVariant retains the kit's original definition and its author identity.
type CompiledVariant struct {
	File         string                `json:"-"`
	Family       string                `json:"-"`
	ID           string                `json:"-"`
	Name         string                `json:"name"`
	Scheme       string                `json:"scheme"`
	Contrast     string                `json:"contrast"`
	Base         string                `json:"base"`
	Colors       map[string]string     `json:"colors"`
	PluginColors map[string]string     `json:"pluginColors"`
	SyntaxStyle  map[string]string     `json:"syntaxStyle"`
	Presets      authorPresets         `json:"presets"`
	Material     string                `json:"material"`
	Origins      map[string]RoleOrigin `json:"-"`
	Definition   json.RawMessage       `json:"-"`
}

type compilation struct {
	LintReport
	Variants []CompiledVariant
}

type compilerRequest struct {
	Owner           string         `json:"owner,omitempty"`
	Families        []SourceFamily `json:"families,omitempty"`
	Builtins        []string       `json:"builtins,omitempty"`
	IncludeVariants bool           `json:"includeVariants,omitempty"`
}

// LintPath applies the SDK's bounded admission checks and the kit's strict policy.
func LintPath(ctx context.Context, path string) (LintReport, error) {
	result, err := compileSource(ctx, readSource(path, false), false)
	return result.LintReport, err
}

func compilePath(ctx context.Context, path string) (compilation, error) {
	return compileSource(ctx, readSource(path, false), true)
}

func compileSource(ctx context.Context, input source, includeVariants bool) (compilation, error) {
	findings := input.findings
	if findings == nil {
		findings = []LintFinding{}
	}
	families := make([]SourceFamily, 0, len(input.families))
	seen := make(map[string]bool, len(input.families))
	for _, candidate := range input.families {
		family, err := theme.ParseFamily(input.owner, candidate.Family)
		if err == nil && seen[family.ID] {
			err = fmt.Errorf("duplicate theme family ID %q", family.ID)
		}
		if err != nil {
			findings = append(findings, schemaFinding(candidate.File, err))
			continue
		}
		seen[family.ID] = true
		families = append(families, candidate)
	}
	if len(families) == 0 {
		return compilation{LintReport: LintReport{Findings: findings}, Variants: nil}, nil
	}
	result, err := runCompiler(ctx, compilerRequest{
		Owner: input.owner, Families: families, Builtins: nil, IncludeVariants: includeVariants,
	})
	if err != nil {
		return compilation{}, err
	}
	result.Findings = append(findings, result.Findings...)
	return result, nil
}

func compileBuiltin(ctx context.Context, id string) (CompiledVariant, error) {
	result, err := runCompiler(ctx, compilerRequest{Owner: "", Families: nil, Builtins: []string{id}, IncludeVariants: false})
	if err != nil {
		return CompiledVariant{}, err
	}
	if len(result.Variants) == 0 {
		return CompiledVariant{}, fail(statusInvalid, "theme_builtin_unknown", fmt.Sprintf("unknown built-in theme %q", id))
	}
	return result.Variants[0], nil
}

func runCompiler(ctx context.Context, request compilerRequest) (compilation, error) {
	payload, err := json.Marshal(request)
	if err != nil {
		return compilation{}, err
	}
	// Quote the request as data, not a JS object literal. Stdin avoids OS
	// argument length limits and needs no script on the filesystem.
	encoded, err := json.Marshal(string(payload))
	if err != nil {
		return compilation{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, compilerTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "--input-type=module", "-")
	// The fixed script has no module imports. Do not run caller-supplied preloads.
	cmd.Env = slices.DeleteFunc(cmd.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return strings.EqualFold(name, "NODE_OPTIONS") || strings.EqualFold(name, "NODE_PATH")
	})
	cmd.Stdin = io.MultiReader(
		strings.NewReader(compiler),
		strings.NewReader("\nprocess.stdout.write(JSON.stringify(OmniviewThemeLint.compileThemeRequest(JSON.parse("),
		bytes.NewReader(encoded),
		strings.NewReader("))));\n"),
	)
	output, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return compilation{}, fmt.Errorf("run theme compiler: %w", ctx.Err())
		}
		if errors.Is(err, exec.ErrNotFound) {
			return compilation{}, errors.New("theme compilation requires Node.js on PATH")
		}
		return compilation{}, fmt.Errorf("run theme compiler: %w", err)
	}
	return decodeCompilation(output)
}

func decodeCompilation(output []byte) (compilation, error) {
	var response struct {
		LintReport
		Variants []struct {
			File       string          `json:"file"`
			Family     string          `json:"family"`
			ID         string          `json:"id"`
			Definition json.RawMessage `json:"definition"`
		} `json:"variants"`
	}
	if err := json.Unmarshal(output, &response); err != nil {
		return compilation{}, fmt.Errorf("decode theme compiler response: %w", err)
	}
	result := compilation{LintReport: response.LintReport, Variants: make([]CompiledVariant, 0, len(response.Variants))}
	for _, entry := range response.Variants {
		var definition struct {
			CompiledVariant
			Report struct {
				Roles map[string]RoleOrigin `json:"roles"`
			} `json:"report"`
		}
		if err := json.Unmarshal(entry.Definition, &definition); err != nil {
			return compilation{}, fmt.Errorf("decode compiled theme definition: %w", err)
		}
		definition.File, definition.Family, definition.ID = entry.File, entry.Family, entry.ID
		definition.Definition, definition.Origins = entry.Definition, definition.Report.Roles
		result.Variants = append(result.Variants, definition.CompiledVariant)
	}
	return result, nil
}
