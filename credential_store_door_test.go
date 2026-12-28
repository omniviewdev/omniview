package main

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A plugin's credential records are reached through plugin.CredentialRecords and nowhere else. Its OwnerView settles an
// erasure that an uninstall of the plugin left owed before it hands out a view, and refuses while it cannot, so that a
// plugin installed again under an ID never reads or owns what the one before it left. A package that opens the store itself
// with credentialstore.Open, or the key with keycustody, is not held to that door: it reads whatever the store holds for
// whoever it is asked about. The compiler does not stop it, so these tests fix the set of packages that may.

const (
	modulePath      = "github.com/omniviewdev/omniview/"
	storeImportPath = modulePath + "internal/credentialstore"
	keyImportPath   = modulePath + "internal/keycustody"
)

// importAllowance says who may import a package of this module: the directories, relative to the module's root, whose files
// that are not tests may, and the directories whose test files may, each with the reason.
type importAllowance struct {
	pkg string
	// why says, in the failure of a file that may not import the package, what the rule protects and what to do instead.
	why        string
	production map[string]string
	tests      map[string]string
}

// importedBy lists the files that import the package or one below it.
func (a importAllowance) importedBy(imports map[string][]string) []string {
	target := modulePath + a.pkg
	var files []string
	for file, imported := range imports {
		if slices.ContainsFunc(imported, func(name string) bool { return name == target || strings.HasPrefix(name, target+"/") }) {
			files = append(files, file)
		}
	}
	return files
}

// notAllowed says that the file may not import the package, and what to do about it.
func (a importAllowance) notAllowed(file, noun string, allowed map[string]string) string {
	directory := path.Dir(file)
	return fmt.Sprintf(
		"%s imports %s, and no %s of %s may (only %s). %s If %s has to import it, add its directory to the allowances of this "+
			"test, with the reason, and say so in the review.",
		file, a.pkg, noun, directory, describeAllowed(allowed), a.why, directory)
}

// unused says of each allowance that no file uses that it is to go. used has the kind and the directory of those that are.
func (a importAllowance) unused(used map[string]bool) []string {
	var problems []string
	for kind, allowed := range map[string]map[string]string{"production": a.production, "tests": a.tests} {
		for directory := range allowed {
			if !used[kind+" "+directory] {
				problems = append(problems, fmt.Sprintf(
					"%s is allowed to import %s in its %s files, and does not: take it off the allowances of this test",
					directory, a.pkg, kind))
			}
		}
	}
	return problems
}

// auditImports compares who imports the packages of the allowances with who may. imports lists, for each Go file of the
// module by its path from the root with slashes, the packages it imports. It returns what is wrong, in order: an importer
// that is not allowed, which is told to go through the door, and an allowance that nothing uses, which is told to go, so
// that the allowances are the set of importers and no more.
func auditImports(imports map[string][]string, allowances []importAllowance) []string {
	var problems []string
	for _, allowance := range allowances {
		used := map[string]bool{}
		for _, file := range allowance.importedBy(imports) {
			kind, noun, allowed := "production", "file", allowance.production
			if strings.HasSuffix(file, "_test.go") {
				kind, noun, allowed = "tests", "test file", allowance.tests
			}
			used[kind+" "+path.Dir(file)] = true
			if _, ok := allowed[path.Dir(file)]; !ok {
				problems = append(problems, allowance.notAllowed(file, noun, allowed))
			}
		}
		problems = append(problems, allowance.unused(used)...)
	}
	slices.Sort(problems)
	return problems
}

// describeAllowed names the directories that may import, with the reason of each.
func describeAllowed(allowed map[string]string) string {
	described := make([]string, 0, len(allowed))
	for _, directory := range slices.Sorted(maps.Keys(allowed)) {
		described = append(described, fmt.Sprintf("%s (%s)", directory, allowed[directory]))
	}
	return strings.Join(described, ", ")
}

// credentialImportAllowances are the importers of the store and of the custody that there are today.
func credentialImportAllowances() []importAllowance {
	const throughTheDoor = "A plugin's credential records are read and written through plugin.CredentialRecords.OwnerView, which settles an " +
		"erasure that an uninstall of the plugin left owed before it hands out a view, and refuses while it cannot: a package that opens " +
		"the store or its key itself reads what an uninstalled plugin's records left to whoever installs the same plugin ID again. Go " +
		"through the door: wireCredentialStore returns the records."
	const hostOnly = "The package holds how the host asks a person, ends and replaces itself: only the host's composition uses it. Declare the interface " +
		"you need where you need it, and let main give it to you."
	return []importAllowance{
		{
			pkg: "internal/credentialstore",
			why: throughTheDoor,
			production: map[string]string{
				".":                  "the wiring: opens the store, hands it to the records and returns them",
				"backend/pkg/plugin": "the records: the one door to a plugin's records",
			},
			tests: map[string]string{
				".":                   "the tests of the wiring",
				"backend/pkg/plugin":  "the tests of the records",
				"internal/instance":   "the test that a channel switch does not carry a store to another profile plants one",
				"internal/keycustody": "the tests of the keychain custody: the store over a custody that answers as a keychain does",
			},
		},
		{
			pkg: "internal/keycustody",
			why: throughTheDoor,
			production: map[string]string{
				".":                        "the wiring: chooses the custody of the instance",
				"backend/pkg/plugin":       "the records: told the kind of the custody",
				"internal/credentialstore": "the store: asks its custody for its key",
				"internal/keyhash":         "the keyed hash of the keys of sensitive kinds in the graph: asks the custody for a key of a scope of its own, and never reads a credential",
			},
			tests: map[string]string{
				".":                        "the tests of the wiring",
				"backend/pkg/plugin":       "the tests of the records",
				"internal/credentialstore": "the store's own tests",
				"internal/instance":        "the test that a channel switch does not carry a key to another profile plants one",
				"internal/keycustody":      "its external tests, which open the store over the keychain custody and so cannot be in the package",
				"internal/keyhash":         "the tests of the keyed hash: a custody that answers as the keystores do",
			},
		},
		{
			pkg:        "backend/pkg/quit",
			why:        hostOnly,
			production: map[string]string{".": "the composition of the host"},
			tests:      map[string]string{},
		},
		{
			pkg:        "backend/pkg/signalshost",
			why:        hostOnly,
			production: map[string]string{".": "the composition of the host"},
			tests:      map[string]string{},
		},
		{
			pkg:        "backend/pkg/update",
			why:        hostOnly,
			production: map[string]string{".": "the composition of the host"},
			tests:      map[string]string{},
		},
	}
}

// importsOf lists what a Go file imports, and reads nothing of it but that.
func importsOf(file string) ([]string, error) {
	parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	imported := make([]string, 0, len(parsed.Imports))
	for _, spec := range parsed.Imports {
		name, unquoteErr := strconv.Unquote(spec.Path.Value)
		if unquoteErr != nil {
			return nil, unquoteErr
		}
		imported = append(imported, name)
	}
	return imported, nil
}

// The module is walked as the other audits of the host walk it (hostDirectory), and every Go file in it is read for its
// imports, tests included and whatever its build constraints say: a file for another system imports as much as any.
func TestOnlyTheRecordsAndTheWiringImportTheCredentialStoreAndItsCustody(t *testing.T) {
	imports := map[string][]string{}
	err := filepath.WalkDir(".", func(file string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		// Go can import a testdata, dist or vendor package by its full path, so those are read here too.
		if entry.IsDir() && !slices.Contains([]string{"testdata", "dist", "vendor"}, entry.Name()) {
			return hostDirectory(file, entry)
		}
		if !strings.HasSuffix(file, ".go") {
			return nil
		}
		imported, err := importsOf(file)
		imports[filepath.ToSlash(file)] = imported
		return err
	})
	require.NoError(t, err)
	require.Greater(t, len(imports), 500, "the walk must cover the module")

	for _, problem := range auditImports(imports, credentialImportAllowances()) {
		t.Error(problem)
	}
}

// The audit itself: it finds an importer that is new, whichever kind of file it is in and whichever package of the store or
// the custody it imports, and an allowance that nothing uses.
func TestTheAuditOfWhoImportsTheCredentialStoreFindsWhatIsNewAndWhatIsGone(t *testing.T) {
	allowances := credentialImportAllowances()
	today := map[string][]string{
		"main.go":                                          {modulePath + "backend/pkg/quit", modulePath + "backend/pkg/signalshost", modulePath + "backend/pkg/update"},
		"credential_store.go":                              {storeImportPath, keyImportPath, "fmt"},
		"credential_store_test.go":                         {storeImportPath, keyImportPath},
		"backend/pkg/plugin/credential_owed.go":            {storeImportPath, keyImportPath},
		"backend/pkg/plugin/credential_owed_test.go":       {storeImportPath, keyImportPath},
		"internal/instance/switchseed_credentials_test.go": {storeImportPath, keyImportPath},
		"internal/credentialstore/store.go":                {keyImportPath},
		"internal/credentialstore/store_test.go":           {keyImportPath},
		"internal/keycustody/keychain_store_test.go":       {storeImportPath, keyImportPath},
		"internal/keyhash/keyhash.go":                      {keyImportPath},
		"internal/keyhash/keyhash_test.go":                 {keyImportPath},
		"internal/settings/store/store.go":                 {"go.etcd.io/bbolt"},
	}
	require.Empty(t, auditImports(today, allowances), "precondition: what is allowed is what there is")

	for name, c := range map[string]struct{ file, imported, want string }{
		"a package that opens the store": {
			"backend/pkg/plugin/credentialhost/source.go", storeImportPath,
			"backend/pkg/plugin/credentialhost/source.go imports internal/credentialstore, and no file of backend/pkg/plugin/credentialhost may",
		},
		"a package that opens the key": {
			"internal/settings/store/credentials.go", keyImportPath,
			"internal/settings/store/credentials.go imports internal/keycustody, and no file of internal/settings/store may",
		},
		"a package below the store": {
			"backend/pkg/resource/x.go", storeImportPath + "/testdata",
			"backend/pkg/resource/x.go imports internal/credentialstore, and no file of backend/pkg/resource may",
		},
		"a test of a package that may not": {
			"backend/pkg/plugin/credentialhost/source_test.go", storeImportPath,
			"backend/pkg/plugin/credentialhost/source_test.go imports internal/credentialstore, and no test file of backend/pkg/plugin/credentialhost may",
		},
		"a second package of the wiring": {
			"cmd/omniview-dev/credentials.go", storeImportPath,
			"cmd/omniview-dev/credentials.go imports internal/credentialstore, and no file of cmd/omniview-dev may",
		},
	} {
		t.Run(name, func(t *testing.T) {
			changed := maps.Clone(today)
			changed[c.file] = []string{c.imported}

			problems := auditImports(changed, allowances)

			require.Len(t, problems, 1)
			assert.Contains(t, problems[0], c.want)
			assert.Contains(t, problems[0], "Go through the door: wireCredentialStore returns the records.")
			assert.Contains(t, problems[0], "backend/pkg/plugin (the ", "and it says who may")
		})
	}

	t.Run("a package that uses what is the host's alone", func(t *testing.T) {
		changed := maps.Clone(today)
		changed["backend/pkg/plugin/x.go"] = []string{modulePath + "backend/pkg/signalshost"}

		problems := auditImports(changed, allowances)

		require.Len(t, problems, 1)
		assert.Contains(t, problems[0], "backend/pkg/plugin/x.go imports backend/pkg/signalshost, and no file of backend/pkg/plugin may")
		assert.Contains(t, problems[0], "only the host's composition uses it")
	})

	t.Run("an allowance that nothing uses", func(t *testing.T) {
		gone := maps.Clone(today)
		delete(gone, "internal/instance/switchseed_credentials_test.go")

		problems := auditImports(gone, allowances)

		assert.Equal(t, []string{
			"internal/instance is allowed to import internal/credentialstore in its tests files, and does not: take it off the allowances of this test",
			"internal/instance is allowed to import internal/keycustody in its tests files, and does not: take it off the allowances of this test",
		}, problems)
	})
}
