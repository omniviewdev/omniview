package theme

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// Capability is the manifest capability for declarative theme families.
const Capability = "themes"

// MaxFamilies is the maximum number of family files one plugin may declare.
const MaxFamilies = 16

// ValidateArchiveText checks the already bounded README or license in a data-only archive.
func ValidateArchiveText(data []byte) error {
	if bytes.HasPrefix(bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\uFEFF"))), []byte("#!")) {
		return errors.New("script files are not allowed")
	}
	for len(data) > 0 {
		r, size := utf8.DecodeRune(data)
		if (r == utf8.RuneError && size == 1) || (unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t') {
			return errors.New("expected plain UTF-8 text")
		}
		data = data[size:]
	}
	return nil
}

var pathStem = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// ThemesSpec lists theme family files relative to the bundle root.
type ThemesSpec struct {
	Families []string `json:"families,omitempty" yaml:"families,omitempty"`
}

func (s *ThemesSpec) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode || len(node.Content) > 2 || len(node.Content) == 2 && node.Content[0].Value != "families" {
		return errors.New("themes must contain only a families list")
	}
	if len(node.Content) == 0 {
		s.Families = nil
		return nil
	}
	return node.Content[1].Decode(&s.Families)
}

// PluginRole declares a color within its manifest owner's namespace. A role
// either refines a status ink without changing its glyph or derives from a
// built-in color role. A theme override wins over Default, then the base role.
type PluginRole struct {
	ID          string            `json:"id"                    yaml:"id"`
	Description string            `json:"description,omitempty" yaml:"description,omitempty"`
	Refines     string            `json:"refines,omitempty"     yaml:"refines,omitempty"`
	Derive      string            `json:"derive,omitempty"      yaml:"derive,omitempty"`
	Default     map[string]string `json:"default,omitempty"     yaml:"default,omitempty"`
}

func (r *PluginRole) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return errors.New("role must be a mapping")
	}
	var refines, derives bool
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i].Value, node.Content[i+1]
		switch key {
		case "id", "description", "refines", "derive":
			if value.ShortTag() != "!!str" {
				return fmt.Errorf("role %s must be a string", key)
			}
			refines = refines || key == "refines"
			derives = derives || key == "derive"
		case "default":
			if value.Kind != yaml.MappingNode {
				return errors.New("role default must be a mapping of schemes to hexadecimal colors")
			}
		default:
			return fmt.Errorf("unknown role field %q", key)
		}
	}
	if refines && derives {
		return errors.New("role must declare exactly one of refines or derive")
	}
	type plain PluginRole
	return node.Decode((*plain)(r))
}

// Declarations is the theme-specific projection of a plugin manifest. Other
// manifest members are decoded by the caller's plugin metadata API.
type Declarations struct {
	Themes *ThemesSpec  `json:"themes,omitempty" yaml:"themes,omitempty"`
	Roles  []PluginRole `json:"roles,omitempty"  yaml:"roles,omitempty"`
}

func (d *Declarations) UnmarshalYAML(node *yaml.Node) error {
	var fields struct {
		Themes yaml.Node `yaml:"themes"`
		Roles  yaml.Node `yaml:"roles"`
	}
	if err := node.Decode(&fields); err != nil {
		return err
	}
	var next Declarations
	if fields.Themes.Kind != 0 {
		var spec ThemesSpec
		if err := spec.UnmarshalYAML(&fields.Themes); err != nil {
			return err
		}
		next.Themes = &spec
	}
	if fields.Roles.Kind != 0 {
		if fields.Roles.Kind != yaml.SequenceNode {
			return errors.New("roles must be a list")
		}
		if err := fields.Roles.Decode(&next.Roles); err != nil {
			return fmt.Errorf("roles: %w", err)
		}
	}
	*d = next
	return nil
}

// Validate checks the capability pairing, family paths, and namespaced roles.
// It reads no files. Callers must bound and confine reads of declared families.
func (d Declarations) Validate(owner string, capabilities []string) error {
	if err := d.Themes.validate(slices.Contains(capabilities, Capability)); err != nil {
		return err
	}
	return validatePluginRoles(owner, d.Roles)
}

func (s *ThemesSpec) validate(hasCapability bool) error {
	if !hasCapability {
		if s != nil {
			return errors.New("themes declaration requires the themes capability")
		}
		return nil
	}
	if s == nil || len(s.Families) == 0 {
		return errors.New("themes capability requires non-empty themes.families")
	}
	families := s.Families
	if len(families) > MaxFamilies {
		return fmt.Errorf("themes.families must contain 1 to %d files", MaxFamilies)
	}
	for i, path := range families {
		if !ValidFamilyPath(path) {
			return fmt.Errorf("invalid theme family path %q", path)
		}
		if slices.Contains(families[:i], path) {
			return fmt.Errorf("duplicate theme family path %q", path)
		}
	}
	return nil
}

func validatePluginRoles(owner string, roles []PluginRole) error {
	if len(roles) == 0 {
		return nil
	}
	if !slug.MatchString(owner) {
		return errors.New("roles require a lowercase plugin ID starting with a letter, at most 64 characters")
	}
	seen := make(map[string]struct{}, len(roles))
	for _, role := range roles {
		if !slug.MatchString(role.ID) {
			return fmt.Errorf("invalid plugin role ID %q", role.ID)
		}
		if _, duplicate := seen[role.ID]; duplicate {
			return fmt.Errorf("duplicate plugin role ID %q", role.ID)
		}
		seen[role.ID] = struct{}{}
		if err := role.validate(); err != nil {
			return err
		}
	}
	return nil
}

func (r PluginRole) validate() error {
	if (r.Refines == "") == (r.Derive == "") {
		return fmt.Errorf("role %q must declare exactly one of refines or derive", r.ID)
	}
	if r.Refines != "" && (!strings.HasPrefix(r.Refines, "status-") || strings.HasSuffix(r.Refines, "-tint") || !IsColorRole(r.Refines)) {
		return fmt.Errorf("role %q refines must name a built-in status ink, got %q", r.ID, r.Refines)
	}
	if r.Derive != "" && !IsColorRole(r.Derive) {
		return fmt.Errorf("role %q derive must name a built-in color role, got %q", r.ID, r.Derive)
	}
	for scheme, color := range r.Default {
		if scheme != lightScheme && scheme != darkScheme {
			return fmt.Errorf("role %q default has unknown scheme %q", r.ID, scheme)
		}
		if !hex.MatchString(color) {
			return fmt.Errorf("role %q default.%s requires a 6- or 8-digit hex literal", r.ID, scheme)
		}
	}
	return nil
}

// ValidFamilyPath admits flat canonical theme paths in the bundle.
func ValidFamilyPath(path string) bool {
	stem, havePrefix := strings.CutPrefix(path, "themes/")
	stem, haveSuffix := strings.CutSuffix(stem, ".theme.json")
	return havePrefix && haveSuffix && pathStem.MatchString(stem)
}

// IsColorRole reports whether name is a canonical role in the current contract.
func IsColorRole(name string) bool {
	_, allowed := vocabulary.roles[vocabulary.current][name]
	_, alias := vocabulary.aliases[name]
	return allowed && !alias
}
