package devcompose

import (
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

const (
	overridesKey    = "overrides"
	catalogKey      = "catalog"
	workspaceScheme = "workspace"
	linkScheme      = "link"
	fileScheme      = "file"
	lockFilename    = "pnpm-lock.yaml"
)

// CheckCanonicalInput closes the gap between managed substitution and native
// resolution. In staging even a framework dependency must not reach outside
// the selected source tree. Call only for fingerprinted inputs of a fresh plan.
func CheckCanonicalInput(plan Plan, root, path string, data []byte) error {
	source := relative(plan.Root, path)
	dir := filepath.Dir(path)
	input := canonicalInput{root: root, dir: dir, source: source, plan: &plan}
	switch filepath.Base(path) {
	case manifestFile:
		manifest, err := readManifest(data, source)
		if err != nil {
			return err
		}
		return input.checkManifest(manifest)
	case workspaceFile:
		docs, err := decodeDocuments(data)
		if err != nil || len(docs) != 1 {
			return refusal("invalid canonical workspace at %q", source)
		}
		return input.checkPolicy(docs[0])
	case lockFilename:
		docs, err := decodeDocuments(data)
		if err != nil {
			return err
		}
		return checkCanonicalImporters(docs)
	}
	return nil
}

type canonicalInput struct {
	root, dir, source string
	plan              *Plan
}

func (in canonicalInput) local(target string) bool {
	return target != "" && !filepath.IsAbs(target) && !strings.HasPrefix(target, "~") && !strings.ContainsAny(target, "\\:%$") && within(in.root, filepath.Join(in.dir, target))
}

func (in canonicalInput) checkManifest(manifest map[string]any) error {
	if _, exists := manifest["devEngines"]; exists {
		return refusal("devEngines in %q cannot select tools in isolated staging", in.source)
	}
	for _, section := range []string{sectionDependencies, sectionDevelopment, sectionOptional, sectionPeers} {
		for name, value := range mapping(manifest[section]) {
			if in.isolated(name, value) {
				continue
			}
			return refusal("dependency %q in %q is not an isolated registry, workspace or verified archive input", name, in.source)
		}
	}
	return in.checkPolicy(mapping(manifest["pnpm"]))
}

func (in canonicalInput) isolated(name string, value any) bool {
	spec, ok := value.(string)
	protocol, target, _ := strings.Cut(spec, ":")
	switch {
	case ok && registrySpec.MatchString(spec):
		return true
	case protocol == catalogKey && !strings.ContainsAny(target, ":\\/$"):
		return true
	case protocol == workspaceScheme && !strings.ContainsAny(target, "/\\:") && !strings.HasPrefix(target, "."):
		return true
	case (protocol == workspaceScheme || protocol == linkScheme) && in.local(target):
		return true
	case protocol == fileScheme && in.local(target):
		if v := in.plan.vendoredBy(in.dir, name); v != nil && sameTarball(v.Specifier, spec) {
			return true
		}
	}
	return false
}

func registryOnly(entries map[string]any) bool {
	for _, value := range entries {
		spec, ok := value.(string)
		if !ok || !registrySpec.MatchString(spec) {
			return false
		}
	}
	return true
}

func (in canonicalInput) checkPolicy(policy map[string]any) error {
	source := in.source
	for _, value := range mapping(policy["patchedDependencies"]) {
		patch, _ := value.(string)
		if !in.local(patch) {
			return refusal("patch in %q cannot be isolated under the selected canonical root", source)
		}
	}
	for _, catalog := range mapping(policy["catalogs"]) {
		if !registryOnly(mapping(catalog)) {
			return refusal("non-registry named catalog in %q cannot be isolated", source)
		}
	}
	for _, extension := range mapping(policy["packageExtensions"]) {
		for _, section := range []string{sectionDependencies, sectionOptional, sectionPeers} {
			if !registryOnly(mapping(mapping(extension)[section])) {
				return refusal("non-registry package extension in %q cannot be isolated", source)
			}
		}
	}
	if err := in.checkResolutions(policy); err != nil {
		return err
	}
	return checkPackagePatterns(policy, source)
}

func checkPackagePatterns(policy map[string]any, source string) error {
	if raw, exists := policy["packages"]; exists {
		patterns, valid := raw.([]any)
		if !valid {
			return refusal("invalid workspace package list in %q", source)
		}
		for _, item := range patterns {
			pattern, ok := item.(string)
			if !ok || strings.ContainsAny(pattern, ":$~") {
				return refusal("invalid workspace package pattern in %q", source)
			}
			if _, err := workspaceMatch(strings.TrimPrefix(pattern, "!"), ""); err != nil {
				return err
			}
		}
	}
	return nil
}

func (in canonicalInput) checkResolutions(policy map[string]any) error {
	plan, dir, source := in.plan, in.dir, in.source
	for _, key := range []string{catalogKey, overridesKey} {
		for name, value := range mapping(policy[key]) {
			spec, ok := value.(string)
			if ok && (registrySpec.MatchString(spec) || strings.HasPrefix(spec, "$") || strings.HasPrefix(spec, "catalog:") || strings.HasPrefix(spec, "workspace:") && !strings.ContainsAny(spec, "/\\")) {
				continue
			}
			if key == overridesKey && slices.ContainsFunc(plan.Vendored, func(v VendoredTarball) bool {
				return v.Importer == relative(plan.Root, dir) && v.Override == name && sameTarball(v.Specifier, spec) && in.local(strings.TrimPrefix(spec, fileProtocol))
			}) {
				continue
			}
			return refusal("unsupported canonical %s resolution in %q", key, source)
		}
	}
	return nil
}

func checkCanonicalImporters(docs []map[string]any) error {
	if len(docs) == 0 {
		return refusal("empty canonical lock")
	}
	for _, doc := range docs {
		for key, importer := range mapping(doc["importers"]) {
			if !filepath.IsLocal(key) || strings.ContainsAny(key, "\\:%$") {
				return refusal("canonical lock importer escapes its workspace")
			}
			if err := checkImporterRecords(key, mapping(importer)); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkImporterRecords(key string, importer map[string]any) error {
	for _, section := range []string{sectionDependencies, sectionDevelopment, sectionOptional} {
		for _, record := range mapping(importer[section]) {
			for _, field := range []string{"version", "specifier"} {
				text, _ := mapping(record)[field].(string)
				if err := checkImporterTarget(key, text); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func checkImporterTarget(key, text string) error {
	protocol, target, _ := strings.Cut(text, ":")
	switch protocol {
	case fileScheme:
		target, _, _ = strings.Cut(target, "(")
		if !filepath.IsLocal(target) || strings.ContainsAny(target, "\\:%$~") {
			return refusal("canonical lock archive escapes its workspace")
		}
	case linkScheme, workspaceScheme:
		if protocol == workspaceScheme && registrySpec.MatchString(target) {
			return nil
		}
		if filepath.IsAbs(target) || strings.ContainsAny(target, "\\:%$~") || !filepath.IsLocal(filepath.Join(key, target)) {
			return refusal("canonical lock link escapes its workspace")
		}
	}
	return nil
}

// ValidateCanonicalLock substitutes only the proposed document in memory.
// Discovery still fingerprints the actual source lock, so validation cannot
// approve an overwrite of a concurrent edit.
func ValidateCanonicalLock(w devcontract.ResolvedWorkspace, before Plan, path string, proposed []byte) ([]string, error) {
	sources, err := discover(w, before.Roots)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(sources.locks, path) {
		return nil, refusal("not an existing canonical source lock")
	}
	docs, err := decodeDocuments(proposed)
	if err != nil {
		return nil, err
	}
	if err = checkCanonicalImporters(docs); err != nil {
		return nil, err
	}
	var changes []string
	if hash(proposed) != before.SourceHashes[relative(w.Root, path)] {
		old, readErr := sources.lockDocuments(w, path)
		if readErr != nil {
			return nil, readErr
		}
		if err = checkCanonicalImporters(old); err != nil {
			return nil, err
		}
		changes = changedLockPackages(mapping(old[len(old)-1][lockPackages]), mapping(docs[len(docs)-1][lockPackages]))
	}
	sources.documents[path] = docs
	after, err := compose(w, before.Roots, before.Targets, sources)
	if err != nil {
		return nil, err
	}
	if !maps.Equal(before.SourceHashes, after.SourceHashes) || !slices.Equal(before.Packages, after.Packages) {
		return nil, refusal("source inputs changed during canonical lock planning; preview again")
	}
	return changes, nil
}

func changedLockPackages(before, after map[string]any) []string {
	var changes []string
	add := func(kind, key string) {
		if !reportableLockKey.MatchString(key) {
			key = "sha256:" + hash([]byte(key))
		}
		changes = append(changes, kind+" "+key)
	}
	for key, record := range before {
		if next, ok := after[key]; !ok {
			add("removed", key)
		} else if !reflect.DeepEqual(record, next) {
			add("changed", key)
		}
	}
	for key := range after {
		if _, ok := before[key]; !ok {
			add("added", key)
		}
	}
	slices.Sort(changes)
	return changes
}
