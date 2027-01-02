package repolayout

import (
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	hostImport     = "github.com/omniviewdev/omniview/"
	pkgImport      = hostImport + "backend/pkg/"
	sdkImport      = "github.com/omniviewdev/plugin-sdk/pkg/"
	wailsImport    = "github.com/wailsapp/wails/v3/pkg/application"
	mcprelayImport = hostImport + "internal/mcprelay"
	textcutImport  = hostImport + "internal/textcut"
)

// importBoundary is a rule about what the Go files of one directory may import. It reads direct imports, not the transitive graph.
type importBoundary struct {
	// dir is below the root of the repository.
	dir string
	// subtree holds the rule over the directories below dir too, except one that has a rule of its own.
	subtree bool
	// files, where given, are the only files of dir that the rule reads.
	files []string
	// allowed, where given, is all that may be imported beyond the standard library. An entry that ends in "/" allows what starts with it.
	allowed []string
	// testsMayAlso holds the test files to the rule as well, and gives what they may import besides allowed.
	testsMayAlso []string
	// forbidden refuses every import that contains one of these.
	forbidden []string
	// mustRefuse are imports that the rule names: the negative control plants each and expects it to be refused.
	mustRefuse []string
	why        string
}

// Each rule holds its reason. The security boundaries (credentials, custody, consent, access, the relay) keep tests of their own.
//
// Signals: both invocation and telemetryutil use apperror, which uses internal/devdiag for diagnostics, the host's invocation package
// includes Wails for window principals, and access needs graphhistory for its observation rules. None of those paths permits a direct
// import by the hub.
func importBoundaries() []importBoundary {
	return []importBoundary{
		{
			dir: "backend/pkg/agentcontext",
			allowed: []string{
				sdkImport + "resource/v2",
				// Only for ident.HostPlugin, the source that the envelope of the resource names.
				sdkImport + "ident",
				// The one scale of how severe a finding is.
				sdkImport + "severity",
				pkgImport + "agentout",
				// The principal of a call and the identity of a window.
				pkgImport + "invocation",
			},
			mustRefuse: []string{wailsImport, mcprelayImport, pkgImport + "plugin", pkgImport + "plugin/resource"},
			why:        "The record and the store reach no Wails package, no internal package and no plugin: what they need of the host, the host gives through a port.",
		},
		{
			dir:        "backend/pkg/agentcontext/desktop",
			allowed:    []string{wailsImport, sdkImport + "resource/v2", pkgImport + "agentcontext", pkgImport + "apperror", pkgImport + "invocation"},
			mustRefuse: []string{pkgImport + "plugin", mcprelayImport},
			why:        "The window service reaches the store and the window realm. It reaches no view, no plugin and nothing of the relay, so that it cannot answer a window anything of another.",
		},
		{
			dir: "backend/pkg/checks",
			allowed: []string{
				sdkImport + "resource/v2", sdkImport + "check", sdkImport + "check/eval", sdkImport + "config", sdkImport + "severity",
				sdkImport + "action", sdkImport + "celprofile", pkgImport + "resourcecatalog", "cel.dev/cel-go/",
			},
			mustRefuse: []string{pkgImport + "invocation", pkgImport + "graphquery", hostImport + "internal/telemetry", wailsImport},
			why: "The engine is free of a window, a plugin manager and the host's services, so that another process can run it with other adapters. " +
				"It imports cel-go, the plugin SDK packages that hold the data it runs, the schema catalog and the CEL profile, and not the query " +
				"package, the derived engine, the graph hub, the invocation package or anything under internal/.",
		},
		{
			dir:        "backend/pkg/graphquery",
			forbidden:  []string{"github.com/wailsapp/", pkgImport + "plugin/", mcprelayImport},
			mustRefuse: []string{wailsImport, pkgImport + "plugin/resource", mcprelayImport},
			why:        "The hub is the one reader of the seam: a headless check runner imports it, and so it imports no window, no plugin and no relay.",
		},
		{
			dir:        "backend/pkg/graphtools",
			forbidden:  []string{"wails", "internal/mcprelay", "graphhistory", pkgImport + "access/accesstest"},
			mustRefuse: []string{wailsImport, mcprelayImport, pkgImport + "graphhistory", pkgImport + "access/accesstest"},
			why:        "The family reads the graph through the hub and nothing else: it knows no window, no relay and no rule of reach.",
		},
		{
			dir:        "backend/pkg/links",
			forbidden:  []string{"github.com/wailsapp/", pkgImport + "plugin/", mcprelayImport, pkgImport + "graphquery"},
			mustRefuse: []string{wailsImport, pkgImport + "plugin/resource", mcprelayImport, pkgImport + "graphquery"},
			why:        "The index is read by the hub and fed by the ingest, and knows neither: no window, no plugin and no relay.",
		},
		{
			dir: "backend/pkg/problems",
			allowed: []string{
				sdkImport + "severity", sdkImport + "resource/v2", sdkImport + "ident",
				"golang.org/x/text/collate", "golang.org/x/text/language", pkgImport + "textfold",
			},
			mustRefuse: []string{wailsImport, pkgImport + "plugin"},
			why: "The registry has no window and knows no source: another process can run it. It imports the severity scale and resource values " +
				"of the SDK, and the collation of golang.org/x/text.",
		},
		{
			dir: "backend/pkg/resourceauthoring",
			allowed: []string{
				sdkImport + "celprofile", sdkImport + "resource/v2", pkgImport + "plugin/resource/query", pkgImport + "resourcecatalog",
				"cel.dev/cel-go/cel", "cel.dev/cel-go/common/ast",
			},
			testsMayAlso: []string{pkgImport + "resourcecatalog/celtypes", "github.com/stretchr/testify/assert", "github.com/stretchr/testify/require"},
			mustRefuse: []string{
				pkgImport + "plugin/resource", wailsImport, pkgImport + "apperror", pkgImport + "invocation", pkgImport + "plugin/resource/indexer",
				"cel.dev/cel-go/interpreter", "cel.dev/cel-go/checker",
			},
			why: "The authoring service is the only authoring authority and holds no second catalog or evaluator. It may read the catalog, parse " +
				"with the predicate profile's parser, read the query package's declarations and use CEL's parser and AST. It must not reach into " +
				"the resource controller, the Wails runtime, the CEL type checker or evaluator, or any provider transport: those belong to the " +
				"host controller and to P13, and importing them here would invite a second implementation.",
		},
		{
			dir:        "backend/pkg/resourcecatalog",
			allowed:    []string{sdkImport + "resource/v2", "golang.org/x/sync/singleflight"},
			mustRefuse: []string{"k8s.io/apimachinery/pkg/runtime", pkgImport + "plugin/resource", "cel.dev/cel-go/cel"},
			why: "Spec §1: the catalog is provider-neutral and self-contained. Any Kubernetes, host-controller or second-catalog dependency fails " +
				"here before it can become a duplicate source of schema truth.",
		},
		{
			dir:        "backend/pkg/resourcecatalog/celtypes",
			allowed:    []string{sdkImport + "resource/v2", pkgImport + "resourcecatalog", "cel.dev/cel-go/"},
			mustRefuse: []string{"k8s.io/apimachinery/pkg/runtime", pkgImport + "plugin/resource"},
			why:        "Spec §1: celtypes adds the catalog itself and cel-go to what the catalog imports, and nothing of Kubernetes or the host controller.",
		},
		{
			dir:     "backend/pkg/signals",
			subtree: true,
			// The gRPC code and status packages carry the hub's error classes.
			allowed: []string{
				sdkImport + "signals",
				sdkImport + "resource/v2",
				// Only for credential.Origin: the hub compares a destination with a slot's pins by the SDK's own canonical spelling before it asks a person.
				sdkImport + "credential",
				// Only for recipe.ReservedInput: the hub refuses a person's value that a filled recipe would read as one of its own words.
				sdkImport + "signals/promql/recipe",
				// Only for CheckPins: the SDK runs it in the plugin's process, so the hub runs it again before it lets a sign-in be sent.
				sdkImport + "signals/plugin",
				pkgImport + "access",
				pkgImport + "invocation",
				pkgImport + "telemetryutil", textcutImport,
				"go.opentelemetry.io/otel",
				"go.opentelemetry.io/otel/attribute",
				"go.opentelemetry.io/otel/trace",
				"google.golang.org/grpc/codes",
				"google.golang.org/grpc/status",
			},
			mustRefuse: []string{
				wailsImport, pkgImport + "plugin", pkgImport + "plugin/exec", hostImport + "internal/telemetry", pkgImport + "graphquery",
				pkgImport + "graphhistory", pkgImport + "plugin/telemetryutil",
			},
			why: "The hub and every package below it without a rule of its own imports only what is listed.",
		},
		{
			dir: "backend/pkg/signals/contextsource",
			allowed: []string{
				sdkImport + "signals", sdkImport + "resource/v2", sdkImport + "severity",
				pkgImport + "access", pkgImport + "agentcontext", pkgImport + "invocation", pkgImport + "signals",
			},
			mustRefuse: []string{wailsImport, pkgImport + "plugin"},
			why: "The reader of signals for page context imports the hub and its frames, the port that it implements, and the identity of a caller, " +
				"of a connection and of the resource whose reads it keeps.",
		},
		{
			dir: "backend/pkg/signals/desktop",
			allowed: []string{
				sdkImport + "signals", sdkImport + "resource/v2",
				pkgImport + "access", pkgImport + "apperror", pkgImport + "invocation", pkgImport + "signals", pkgImport + "transportjson",
			},
			mustRefuse: []string{wailsImport, pkgImport + "plugin/resource", pkgImport + "plugin/signalsprovider", hostImport + "internal/telemetry"},
			why: "The window service imports the hub and its frames, the identity of a window, the strict decoder of a request and the host's error. " +
				"It reaches the resource controller and the plugins only through the ports the host gives it, so it imports no Wails package and no plugin.",
		},
		{
			dir:        "backend/pkg/signals/desktop",
			files:      []string{"queue.go", "queue_logs.go", "queue_events.go", "payload.go"},
			allowed:    []string{sdkImport + "signals"},
			mustRefuse: []string{pkgImport + "signals", wailsImport},
			why:        "The queue knows frames and nothing of the window's transport: its files import the standard library and the SDK.",
		},
		{
			dir: "backend/pkg/signals/hubtest",
			allowed: []string{
				sdkImport + "signals", sdkImport + "resource/v2",
				pkgImport + "access", pkgImport + "access/accesstest", pkgImport + "graphhistory",
			},
			mustRefuse: []string{wailsImport, pkgImport + "plugin"},
			why:        "The test double imports what the hub does, the fake host of access and the graph history's environment type that it names.",
		},
		{
			dir: "backend/pkg/toolcatalog",
			allowed: []string{
				sdkImport, pkgImport + "agentout", pkgImport + "textfold", pkgImport + "querylex", textcutImport,
			},
			mustRefuse: []string{pkgImport + "actions", pkgImport + "plugin/resource", hostImport + "internal/telemetry"},
			why: "The catalog is a leaf that the actions package and the host's families import: the plugin SDK packages, the text rules of " +
				"agentout and textfold and the query lexer, and never the actions package, the resource services or anything under internal/.",
		},
	}
}

func (b importBoundary) refuses(path string, test bool) bool {
	if slices.ContainsFunc(b.forbidden, func(forbidden string) bool { return strings.Contains(path, forbidden) }) {
		return true
	}
	first, _, _ := strings.Cut(path, "/")
	if b.allowed == nil || !strings.Contains(first, ".") {
		return false // A list of what is forbidden, or the standard library.
	}
	allows := func(entry string) bool {
		return path == entry || strings.HasSuffix(entry, "/") && strings.HasPrefix(path, entry)
	}
	if slices.ContainsFunc(b.allowed, allows) {
		return false
	}
	return !test || !slices.ContainsFunc(b.testsMayAlso, allows)
}

// goImports gives the imports of one file. It parses the file itself, so build tags and operating systems make no difference.
func goImports(path string) ([]string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	imports := make([]string, 0, len(file.Imports))
	for _, spec := range file.Imports {
		imported, unquoteErr := strconv.Unquote(spec.Path.Value)
		if unquoteErr != nil {
			return nil, unquoteErr
		}
		imports = append(imports, imported)
	}
	return imports, nil
}

// reads says whether the rule reads the file at relative, a path below the root in a directory that the walk of the rule reached.
// The files of a directory with a rule of its own are that rule's; what lies below it is not.
func (b importBoundary) reads(relative string, ruled map[string]bool) bool {
	dir, name := relative[:strings.LastIndex(relative, "/")], relative[strings.LastIndex(relative, "/")+1:]
	switch {
	case filepath.Ext(name) != ".go", strings.HasSuffix(name, "_test.go") && b.testsMayAlso == nil:
		return false
	case b.files != nil && !slices.Contains(b.files, name):
		return false
	}
	return dir == b.dir || !ruled[dir]
}

// filesRead gives the files below root that the rule reads, each as a path below root.
func (b importBoundary) filesRead(root string, ruled map[string]bool) ([]string, error) {
	var files []string
	base := filepath.Join(root, filepath.FromSlash(b.dir))
	err := filepath.WalkDir(base, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != base && !b.subtree {
				return fs.SkipDir
			}
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if relative = filepath.ToSlash(relative); b.reads(relative, ruled) {
			files = append(files, relative)
		}
		return nil
	})
	return files, err
}

// boundaryBreaks gives the imports below root that the rule refuses, as "file imports path", and the number of files it read.
// ruled holds the directories that have a rule of their own, whose files a subtree rule leaves to it.
func boundaryBreaks(root string, rule importBoundary, ruled map[string]bool) ([]string, int, error) {
	files, err := rule.filesRead(root, ruled)
	if err != nil {
		return nil, 0, err
	}
	var breaks []string
	for _, file := range files {
		imports, parseErr := goImports(filepath.Join(root, filepath.FromSlash(file)))
		if parseErr != nil {
			return nil, 0, parseErr
		}
		for _, imported := range imports {
			if rule.refuses(imported, strings.HasSuffix(file, "_test.go")) {
				breaks = append(breaks, file+" imports "+imported)
			}
		}
	}
	return breaks, len(files), nil
}

// ruledDirs are the directories that a rule over all of their files names.
func ruledDirs() map[string]bool {
	ruled := map[string]bool{}
	for _, rule := range importBoundaries() {
		if rule.files == nil {
			ruled[rule.dir] = true
		}
	}
	return ruled
}

func TestImportBoundaries(t *testing.T) {
	ruled := ruledDirs()
	for _, rule := range importBoundaries() {
		breaks, read, err := boundaryBreaks(filepath.Join("..", ".."), rule, ruled)
		if err != nil {
			t.Fatal(err)
		}
		// Nothing read is a rule that no longer looks at its package.
		if read == 0 || read < len(rule.files) {
			t.Errorf("%s: the rule read %d files. Was the package or a file moved? Point its row in internal/repolayout at it.", rule.dir, read)
		}
		for _, broken := range breaks {
			t.Errorf("%s, which is outside the boundary of %s. %s", broken, rule.dir, rule.why)
		}
	}
}

// plantedNames are the files of the rule's directory, by path below it, in which the negative control plants an import.
func (b importBoundary) plantedNames(ruled map[string]bool) []string {
	names := []string{"a.go"}
	if b.files != nil {
		names = slices.Clone(b.files)
	}
	if b.subtree {
		// Also what the rule reads that the go tool does not, and new packages below those with a rule of their own.
		names = append(names, "new/below/a.go", "testdata/a.go", "_old/a.go", ".hidden/a.go")
		for dir := range ruled {
			if below, ok := strings.CutPrefix(dir, b.dir+"/"); ok {
				names = append(names, below+"/new/a.go")
			}
		}
	}
	if b.testsMayAlso != nil {
		names = append(names, "a_test.go")
	}
	return names
}

// requireRefused plants the import in the named files of the rule's directory and expects the rule to refuse it in each.
func requireRefused(t *testing.T, rule importBoundary, ruled map[string]bool, names []string, imported string) {
	t.Helper()
	root := t.TempDir()
	want := make([]string, 0, len(names))
	for _, name := range names {
		relative := rule.dir + "/" + name
		writeSource(t, root, relative, "package a\nimport (\n\t_ \"fmt\"\n\t_ "+strconv.Quote(imported)+"\n)\n")
		want = append(want, relative+" imports "+imported)
	}
	breaks, _, err := boundaryBreaks(root, rule, ruled)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(want)
	slices.Sort(breaks)
	if !slices.Equal(breaks, want) {
		t.Errorf("%s: got %v, want %v", rule.dir, breaks, want)
	}
}

// requireEveryForbiddenNamed holds each entry of forbidden to an import that the negative control plants.
func requireEveryForbiddenNamed(t *testing.T, rule importBoundary) {
	t.Helper()
	for _, forbidden := range rule.forbidden {
		if !slices.ContainsFunc(rule.mustRefuse, func(imported string) bool { return strings.Contains(imported, forbidden) }) {
			t.Errorf("%s: no import that the rule must refuse holds its forbidden %q", rule.dir, forbidden)
		}
	}
}

// The negative control: each rule refuses what it names, in a file that it reads and, for a subtree, in a package that is new.
func TestImportBoundariesRefuseWhatTheyName(t *testing.T) {
	ruled := ruledDirs()
	for _, rule := range importBoundaries() {
		if len(rule.mustRefuse) == 0 {
			t.Errorf("%s: the rule names no import that it must refuse", rule.dir)
		}
		requireEveryForbiddenNamed(t, rule)
		names := rule.plantedNames(ruled)
		for _, imported := range rule.mustRefuse {
			requireRefused(t, rule, ruled, names, imported)
		}
	}
}

func writeSource(t *testing.T, root, name, source string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
}

// importersInHost gives the files of the host below root, outside the directory own and not tests, that import path.
func importersInHost(root, path, own string) (map[string]bool, error) {
	importers := map[string]bool{}
	err := filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		if entry.IsDir() {
			top, _, _ := strings.Cut(relative, "/")
			if relative != "." && top != "backend" && top != "internal" && top != "cmd" || relative == own {
				return fs.SkipDir
			}
			return nil
		}
		if filepath.Ext(file) != ".go" || strings.HasSuffix(file, "_test.go") {
			return nil
		}
		imports, err := goImports(file)
		if slices.Contains(imports, path) {
			importers[relative] = true
		}
		return err
	})
	return importers, err
}

// The index answers a lookup with the resources of every connection that is open, and a caller's reach is applied by the one reader, the
// hub, to what it reads: so the index is not bound to a window, a page, a plugin or a relay, and no service that a window calls holds it.
// The files of the host that import it are the ones that fill it, and nothing else.
func TestOnlyTheFilesThatFillTheIndexImportIt(t *testing.T) {
	root := filepath.Join("..", "..")
	allowed := map[string]string{
		"backend/host/host.go": "makes the index, gives it to the ingest and closes it",
		"backend/pkg/plugin/resource/graph_ingest_linkindex.go": "the ingest fills it, and asks the connections it follows to list again",
		"backend/pkg/plugin/resource/graph_query_linksource.go": "gives the hub the one reader of it, which is the only way a read gets at it",
		"backend/pkg/graphquery/links.go":                       "the hub reads it, through the Reader, and applies the reach of the call to what it reads",
		"backend/pkg/graphquery/links_join.go":                  "the hub joins the live ends from it, after the reach of the call",
		"backend/pkg/graphquery/links_cover.go":                 "the hub says how far the index is to be trusted, for the connections the caller reads",
		"backend/pkg/graphquery/links_unanswered.go":            "the hub says that nothing answers a reference, only to a caller that reads every resource of what it reads",
		"backend/pkg/graphquery/contribution.go":                "the hub joins a contribution from it, and holds every end to the reach of the call",
		"backend/pkg/graphquery/contribution_declared.go":       "the hub names by it the ends that declarations give a contribution, so that one that a key gives too is one; it reads nothing of the index",
	}
	importers, err := importersInHost(root, pkgImport+"links", "backend/pkg/links")
	if err != nil {
		t.Fatal(err)
	}
	for _, importer := range slices.Sorted(maps.Keys(importers)) {
		if _, ok := allowed[importer]; !ok {
			t.Errorf("%s imports the live key index, which only the files that fill it do: what a window may read is decided by the hub", importer)
		}
	}
	for file, why := range allowed {
		if !importers[file] {
			t.Errorf("%s %s, and does not import it any more: the list of this test is out of date", file, why)
		}
	}
}
