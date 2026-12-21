package devcompose

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

func TestInputDriftNamesSortedSourceAndPackageChanges(t *testing.T) {
	w, roots := fixture(t)
	put(t, w.Root, "plugin-a/ui/widgets/old/package.json", `{"name":"old"}`)
	plan, err := New(w, roots, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(w.Root, "plugin-a/ui/widgets/old/package.json")); err != nil {
		t.Fatal(err)
	}
	put(t, w.Root, "plugin-b/ui/widgets/z/package.json", `{"name":"z"}`)
	put(t, w.Root, "plugin-b/ui/widgets/a/package.json", `{"name":"a"}`)
	put(t, w.Root, "plugin-a/ui/package.json", `{"name":"renamed","private":true}`)
	err = CheckInputs(plan)
	var drift *InputDriftError
	if !errors.As(err, &drift) || !slices.Equal(drift.PackagesAdded, []string{"plugin-b/ui/widgets/a", "plugin-b/ui/widgets/z"}) ||
		!slices.Equal(drift.PackagesRemoved, []string{"plugin-a/ui/widgets/old"}) || !slices.Equal(drift.PackagesChanged, []string{"plugin-a/ui"}) ||
		!slices.Equal(drift.Changed, []string{"plugin-a/ui/package.json"}) || !slices.IsSorted(drift.Added) || !slices.IsSorted(drift.Removed) || strings.Contains(err.Error(), w.Root) {
		t.Fatalf("unexpected input diagnosis: %v", err)
	}
	var failure *devcontract.Error
	if !errors.As(err, &failure) || failure.Code != "source_drift" || failure.Exit != 4 || !strings.Contains(failure.Message, "workspace ownership "+w.Manifest.WorkspaceID) || strings.Contains(failure.Message, "refresh") {
		t.Fatalf("not an actionable source conflict: %v", err)
	}
}

func TestUIRootLosingCapabilityReportsRemovedPackage(t *testing.T) {
	w, roots := fixture(t)
	put(t, w.Root, "plugin-a/plugin.yaml", "id: plugin-a\ncapabilities: [ui, resource]\n")
	plan, err := New(w, roots, nil)
	must(t, err)
	put(t, w.Root, "plugin-a/plugin.yaml", "id: plugin-a\ncapabilities: [resource]\n")
	err = CheckInputs(plan)
	var drift *InputDriftError
	if !errors.As(err, &drift) || !slices.Equal(drift.Changed, []string{"plugin-a/plugin.yaml"}) || !slices.Equal(drift.PackagesRemoved, []string{"plugin-a/ui"}) {
		t.Fatalf("missing UI participation change: %v", err)
	}
	if _, err = New(w, roots, nil); err == nil {
		t.Fatal("accepted an explicit UI root for a backend-only plugin")
	}
}

func TestCanonicalLockRechecksVendoredIntegrityBeforePublication(t *testing.T) {
	w, roots, targets := vendoring(t)
	plan, err := New(w, roots, targets)
	must(t, err)
	path := filepath.Join(w.Root, pluginLock)
	var lock []byte
	for _, rel := range []string{pluginJSON, pluginYAML, pluginLock} {
		data, readErr := os.ReadFile(filepath.Join(w.Root, rel))
		must(t, readErr)
		must(t, CheckCanonicalInput(plan, filepath.Dir(path), filepath.Join(w.Root, rel), data))
		if rel == pluginLock {
			lock = data
		}
	}
	_, err = ValidateCanonicalLock(w, plan, path, lock)
	must(t, err)
	for _, name := range []string{runtimeName, pointsName} {
		digest := vendoredNamed(plan, name).Integrity
		proposed := strings.Replace(string(lock), digest, "sha512-invalid", 1)
		if _, checkErr := ValidateCanonicalLock(w, plan, path, []byte(proposed)); checkErr == nil {
			t.Fatalf("approved invalid vendored integrity for %s", name)
		}
	}
}

func TestCanonicalMetadataCannotUseManagedSubstitutionToEscape(t *testing.T) {
	w, roots := fixture(t)
	plan, err := New(w, roots, nil)
	if err != nil {
		t.Fatal(err)
	}
	root := roots[0].Path
	plan.Targets["runtime"] = roots[1].Path
	for name, raw := range map[string]string{
		"package.json":        `{"dependencies":{"runtime":"link:../plugin-a/ui"}}`,
		"pnpm-workspace.yaml": "patchedDependencies: {runtime: /outside.patch}\n",
		"pnpm-lock.yaml":      "importers: {'.': {dependencies: {runtime: {version: 'link:../escape'}}}}\n",
	} {
		if checkErr := CheckCanonicalInput(plan, root, filepath.Join(root, name), []byte(raw)); checkErr == nil {
			t.Errorf("accepted non-isolated %s", name)
		}
	}
}
