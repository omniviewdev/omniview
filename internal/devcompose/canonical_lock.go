package devcompose

import (
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

// CheckCanonicalInput closes the gap between managed substitution and native
// resolution. In staging even a framework dependency must not reach outside
// the selected source tree. Call only for fingerprinted inputs of a fresh plan.
func CheckCanonicalInput(plan Plan, root, path string, data []byte) error {
	source := relative(plan.Root, path)
	dir := filepath.Dir(path)
	local := func(base, target string) bool {
		return target != "" && !filepath.IsAbs(target) && !strings.HasPrefix(target, "~") && !strings.ContainsAny(target, "\\:%$") && within(root, filepath.Join(base, target))
	}
	checkPolicy := func(policy map[string]any) error {
		for _, value := range mapping(policy["patchedDependencies"]) {
			patch, _ := value.(string)
			if !local(dir, patch) {
				return refusal("patch in %q cannot be isolated under the selected canonical root", source)
			}
		}
		for _, catalog := range mapping(policy["catalogs"]) {
			for _, value := range mapping(catalog) {
				spec, ok := value.(string)
				if !ok || !registrySpec.MatchString(spec) {
					return refusal("non-registry named catalog in %q cannot be isolated", source)
				}
			}
		}
		for _, extension := range mapping(policy["packageExtensions"]) {
			for _, section := range []string{sectionDependencies, sectionOptional, sectionPeers} {
				for _, value := range mapping(mapping(extension)[section]) {
					spec, ok := value.(string)
					if !ok || !registrySpec.MatchString(spec) {
						return refusal("non-registry package extension in %q cannot be isolated", source)
					}
				}
			}
		}
		for _, key := range []string{"catalog", "overrides"} {
			for name, value := range mapping(policy[key]) {
				spec, ok := value.(string)
				if ok && (registrySpec.MatchString(spec) || strings.HasPrefix(spec, "$") || strings.HasPrefix(spec, "catalog:") || strings.HasPrefix(spec, "workspace:") && !strings.ContainsAny(spec, "/\\")) {
					continue
				}
				if key == "overrides" && slices.ContainsFunc(plan.Vendored, func(v VendoredTarball) bool {
					return v.Importer == relative(plan.Root, dir) && v.Override == name && sameTarball(v.Specifier, spec) && local(dir, strings.TrimPrefix(spec, fileProtocol))
				}) {
					continue
				}
				return refusal("unsupported canonical %s resolution in %q", key, source)
			}
		}
		if raw, exists := policy["packages"]; exists {
			patterns, ok := raw.([]any)
			if !ok {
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
	switch filepath.Base(path) {
	case manifestFile:
		manifest, err := readManifest(data, source)
		if err != nil {
			return err
		}
		if _, exists := manifest["devEngines"]; exists {
			return refusal("devEngines in %q cannot select tools in isolated staging", source)
		}
		for _, section := range []string{sectionDependencies, sectionDevelopment, sectionOptional, sectionPeers} {
			for name, value := range mapping(manifest[section]) {
				spec, ok := value.(string)
				protocol, target, _ := strings.Cut(spec, ":")
				switch {
				case ok && registrySpec.MatchString(spec):
					continue
				case protocol == "catalog" && !strings.ContainsAny(target, ":\\/$"):
					continue
				case protocol == "workspace" && !strings.ContainsAny(target, "/\\:") && !strings.HasPrefix(target, "."):
					continue
				case (protocol == "workspace" || protocol == "link") && local(dir, target):
					continue
				case protocol == "file" && local(dir, target):
					if v := plan.vendoredBy(dir, name); v != nil && sameTarball(v.Specifier, spec) {
						continue
					}
				}
				return refusal("dependency %q in %q is not an isolated registry, workspace or verified archive input", name, source)
			}
		}
		return checkPolicy(mapping(manifest["pnpm"]))
	case workspaceFile:
		docs, err := decodeDocuments(data)
		if err != nil || len(docs) != 1 {
			return refusal("invalid canonical workspace at %q", source)
		}
		return checkPolicy(docs[0])
	case "pnpm-lock.yaml":
		docs, err := decodeDocuments(data)
		if err != nil {
			return err
		}
		return checkCanonicalImporters(docs)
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
			for _, section := range []string{sectionDependencies, sectionDevelopment, sectionOptional} {
				for _, record := range mapping(mapping(importer)[section]) {
					for _, field := range []string{"version", "specifier"} {
						text, _ := mapping(record)[field].(string)
						protocol, target, _ := strings.Cut(text, ":")
						switch protocol {
						case "file":
							target, _, _ = strings.Cut(target, "(")
							if !filepath.IsLocal(target) || strings.ContainsAny(target, "\\:%$~") {
								return refusal("canonical lock archive escapes its workspace")
							}
						case "link", "workspace":
							if protocol == "workspace" && registrySpec.MatchString(target) {
								continue
							}
							if filepath.IsAbs(target) || strings.ContainsAny(target, "\\:%$~") || !filepath.IsLocal(filepath.Join(key, target)) {
								return refusal("canonical lock link escapes its workspace")
							}
						}
					}
				}
			}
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
		old, err := sources.lockDocuments(w, path)
		if err != nil {
			return nil, err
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
