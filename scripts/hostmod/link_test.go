package main

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/scripts/internal/hostmodtest"
)

// proxyDirectory is the directory of the private file proxy that hostmodtest.Root put in the environment of the test.
func proxyDirectory(t *testing.T) string {
	t.Helper()
	proxy, err := url.Parse(os.Getenv("GOPROXY"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.FromSlash(proxy.Path)
	if runtime.GOOS == "windows" {
		path = strings.TrimPrefix(path, string(filepath.Separator))
	}
	return path
}

func publish(t *testing.T, module, version string, files map[string]string) {
	t.Helper()
	hostmodtest.ModuleFiles(t, proxyDirectory(t), module, version, files)
}

// linkFixture is a host with a main package, in the private proxy's world, and the module a provider depends on.
func linkFixture(t *testing.T) (string, string) {
	t.Helper()
	root, output := fixture(t)
	put(t, filepath.Join(root, "main.go"), "package main\n\nimport _ \""+wailsModule+"/pkg/application\"\n\nfunc main() {}\n")
	publish(t, "example.com/dep", "v1.0.0", map[string]string{"go.mod": "module example.com/dep\n\ngo 1.20\n", "lib/lib.go": "package lib\n"})
	return root, output
}

// providerCheckout writes a checkout of a provider that imports a module of the proxy and a sibling module through a
// local replacement, as a provider developed beside its library does. It returns the checkout and its sibling.
func providerCheckout(t *testing.T, requirements, replacements string) (string, string) {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sibling := filepath.Join(parent, "sibling")
	put(t, filepath.Join(sibling, "go.mod"), "module example.com/sibling\n\ngo 1.20\n")
	put(t, filepath.Join(sibling, "sibling.go"), "package sibling\n")
	dir := filepath.Join(parent, "provider")
	put(t, filepath.Join(dir, "go.mod"), "module example.com/provider\n\ngo 1.20\n\nrequire (\n\texample.com/dep v1.0.0\n\texample.com/sibling v0.0.0\n"+requirements+")\n\nreplace example.com/sibling => ../sibling\n"+replacements)
	put(t, filepath.Join(dir, "provider.go"), "package provider\n\nimport (\n\t_ \"example.com/dep/lib\"\n\t_ \"example.com/sibling\"\n)\n")
	return dir, sibling
}

func names(t *testing.T, directory string) []string {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	listed := make([]string, 0, len(entries))
	for _, entry := range entries {
		listed = append(listed, entry.Name())
	}
	sort.Strings(listed)
	return listed
}

func parsedModfile(t *testing.T, root, modfile string) moduleJSON {
	t.Helper()
	parsed, err := parseModule(root, modfile)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func closureOf(t *testing.T, root string, flags ...string) string {
	t.Helper()
	raw, err := runGo(root, append([]string{"list", "-mod=readonly"}, append(flags, "-deps", "-f", "{{.ImportPath}}", ".")...)...)
	if err != nil {
		t.Fatal(err)
	}
	return "\n" + string(raw)
}

func TestPrepareLinksTheCheckoutOfAProviderFromOutsideTheTree(t *testing.T) {
	root, output := linkFixture(t)
	dir, sibling := providerCheckout(t, "", "")
	treeBefore := names(t, root)

	modfile, err := prepareLinked(root, "", "", output, &historyProvider{module: "", dir: dir, version: ""})
	if err != nil {
		t.Fatal(err)
	}

	if modfile != filepath.Join(output, "history-provider.mod") {
		t.Fatalf("the graph with a provider has its own module file: %s", modfile)
	}
	if got := names(t, output); strings.Join(got, " ") != ".hostmod-output.json history-provider.go.txt history-provider.mod history-provider.overlay.json history-provider.sum" {
		t.Fatalf("output: %v", got)
	}
	if after := names(t, root); strings.Join(after, " ") != strings.Join(treeBefore, " ") {
		t.Fatalf("the tree changed: %v then %v", treeBefore, after)
	}

	effective := parsedModfile(t, root, modfile)
	required := map[string]string{}
	for _, requirement := range effective.Require {
		required[requirement.Path] = requirement.Version
	}
	if required["example.com/provider"] != "v0.0.0" || required["example.com/dep"] != "v1.0.0" {
		t.Fatalf("requirements: %v", required)
	}
	replaced := map[string]moduleVersion{}
	for _, replacement := range effective.Replace {
		replaced[replacement.Old.Path] = replacement.New
	}
	if replaced["example.com/provider"].Path != dir || replaced["example.com/sibling"].Path != sibling {
		t.Fatalf("the checkout and the sibling it declares are replaced by their directories: %v", replaced)
	}

	var overlay struct {
		Replace map[string]string `json:"Replace"`
	}
	raw, err := os.ReadFile(filepath.Join(output, "history-provider.overlay.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &overlay); err != nil {
		t.Fatal(err)
	}
	if overlay.Replace[filepath.Join(root, "history_provider_link.go")] != filepath.Join(output, "history-provider.go.txt") || len(overlay.Replace) != 1 {
		t.Fatalf("overlay: %v", overlay)
	}
	if source, _ := os.ReadFile(filepath.Join(output, "history-provider.go.txt")); string(source) != linkSource("example.com/provider") {
		t.Fatalf("the file the overlay adds: %q", source)
	}

	// The overlay is what links it, and a build without the overlay is a build without the provider.
	flags := []string{"-modfile=" + modfile}
	if without := closureOf(t, root, flags...); strings.Contains(without, "\nexample.com/provider\n") {
		t.Fatalf("the provider is linked without the overlay:\n%s", without)
	}
	with := closureOf(t, root, append(flags, "-overlay="+filepath.Join(output, "history-provider.overlay.json"))...)
	for _, want := range []string{"example.com/provider", "example.com/dep/lib", "example.com/sibling"} {
		if !strings.Contains(with, "\n"+want+"\n") {
			t.Fatalf("%s is not linked:\n%s", want, with)
		}
	}
}

func TestAGraphWithAProviderAndTheGraphWithoutOneShareTheirOutputDirectory(t *testing.T) {
	root, output := linkFixture(t)
	dir, _ := providerCheckout(t, "", "")
	link := &historyProvider{module: "example.com/provider", dir: dir, version: ""}

	plain, err := prepare(root, "", "", output)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(plain)
	linked, err := prepareLinked(root, "", "", output, link)
	if err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(plain); string(after) != string(before) {
		t.Fatal("linking a provider changed the plain module file")
	}
	again, err := prepare(root, "", "", output)
	if err != nil || again != plain {
		t.Fatalf("the plain graph after the linked one: %q %v", again, err)
	}
	if _, err = os.Stat(strings.TrimSuffix(plain, ".mod") + ".overlay.json"); !os.IsNotExist(err) {
		t.Fatalf("the plain graph has no overlay beside it: %v", err)
	}
	if _, err = os.Stat(strings.TrimSuffix(linked, ".mod") + ".overlay.json"); err != nil {
		t.Fatalf("the linked graph has its overlay beside it: %v", err)
	}
	if parsed := parsedModfile(t, root, plain); len(parsed.Replace) != 0 || strings.Contains(string(before), "example.com/provider") {
		t.Fatalf("the plain graph holds the provider: %s", before)
	}

	put(t, filepath.Join(output, "stray"), "not ours")
	if _, err = prepareLinked(root, "", "", output, link); err == nil {
		t.Fatal("a file that hostmod did not write was adopted")
	}
}

// A task hands the effective module file of an earlier step to the next one as its input (GO_MODFILE), so the graph that links a provider must
// be an input that prepares again, linked or not, without a conflict with what it already holds.
func TestAGraphThatLinksAProviderIsAnInputThatPreparesAgain(t *testing.T) {
	root, output := linkFixture(t)
	dir, sibling := providerCheckout(t, "", "")
	link := &historyProvider{module: "", dir: dir, version: ""}
	linked, err := prepareLinked(root, "", "", output, link)
	if err != nil {
		t.Fatal(err)
	}

	again, err := prepareLinked(root, linked, "", output, &historyProvider{module: "", dir: dir, version: ""})
	if err != nil {
		t.Fatalf("a linked graph as the input of a linked one: %v", err)
	}
	if again != linked {
		t.Fatalf("the same graph is prepared: %s then %s", linked, again)
	}

	plain, err := prepare(root, linked, "", output)
	if err != nil {
		t.Fatalf("a linked graph as the input of a plain one, which is what the bindings of a build do with GO_MODFILE: %v", err)
	}
	replaced := map[string]string{}
	for _, replacement := range parsedModfile(t, root, plain).Replace {
		replaced[replacement.Old.Path] = replacement.New.Path
	}
	if replaced["example.com/provider"] != dir || replaced["example.com/sibling"] != sibling {
		t.Fatalf("the plain graph keeps what its input replaced: %v", replaced)
	}
}

func TestPrepareRefusesToLinkWhatItCannotAndPublishesNothing(t *testing.T) {
	for name, build := range map[string]struct {
		hostRequirements string
		hostReplacements string
		providerRequires string
		providerReplaces string
		module           string
		message          string
		sharedByBoth     bool
	}{
		"a checkout that is not the module the build names": {module: "example.com/other", message: "is the module"},
		"a provider that replaces the framework":            {providerReplaces: "replace " + wailsModule + " => ../sibling\n", message: "which the host fixes"},
		"a provider that replaces the plugin SDK":           {providerReplaces: "replace " + sdkModule + " => ../sibling\n", message: "which the host fixes"},
		"a provider that replaces what the host replaces":   {hostReplacements: "replace example.com/sibling => ./elsewhere\n", message: "which the host replaces too"},
		"a provider that replaces what the host requires": {
			hostRequirements: "require example.com/hostdep v1.0.0\n",
			providerReplaces: "replace example.com/hostdep => ../hostdepfork\n",
			message:          "which the host requires",
		},
		"a provider that needs a newer module than the host": {
			hostRequirements: "require example.com/shared v1.0.0\n",
			providerRequires: "\texample.com/shared v1.1.0\n",
			message:          "the host must require what the provider needs",
			sharedByBoth:     true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, output := linkFixture(t)
			publish(t, "example.com/shared", "v1.0.0", map[string]string{"go.mod": "module example.com/shared\n\ngo 1.20\n", "shared.go": "package shared\n"})
			publish(t, "example.com/shared", "v1.1.0", map[string]string{"go.mod": "module example.com/shared\n\ngo 1.20\n", "shared.go": "package shared\n"})
			input := filepath.Join(root, "go.mod")
			original, _ := os.ReadFile(input)
			put(t, input, string(original)+build.hostRequirements+build.hostReplacements)
			original, _ = os.ReadFile(input)
			dir, _ := providerCheckout(t, build.providerRequires, build.providerReplaces)
			put(t, filepath.Join(filepath.Dir(dir), "hostdepfork", "go.mod"), "module example.com/hostdep\n\ngo 1.20\n")
			if build.sharedByBoth {
				put(t, filepath.Join(root, "shared.go"), "package main\n\nimport _ \"example.com/shared\"\n")
				put(t, filepath.Join(dir, "shared.go"), "package provider\n\nimport _ \"example.com/shared\"\n")
			}

			_, err := prepareLinked(root, "", "", output, &historyProvider{module: build.module, dir: dir, version: ""})

			if err == nil || !strings.Contains(err.Error(), build.message) {
				t.Fatalf("expected a refusal that says %q, got %v", build.message, err)
			}
			if listed := names(t, output); len(listed) != 0 {
				t.Fatalf("a refusal published %v", listed)
			}
			if raw, _ := os.ReadFile(input); string(raw) != string(original) {
				t.Fatal("a refusal changed the input")
			}
		})
	}

	t.Run("a directory that is no module", func(t *testing.T) {
		root, output := linkFixture(t)
		empty, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if _, err = prepareLinked(root, "", "", output, &historyProvider{module: "", dir: empty, version: ""}); err == nil {
			t.Fatal("a directory without a go.mod was linked")
		}
		if listed := names(t, output); len(listed) != 0 {
			t.Fatalf("a refusal published %v", listed)
		}
	})
}

func TestPrepareLinksAModuleThatTheGoToolchainDownloads(t *testing.T) {
	root, output := linkFixture(t)
	publish(t, "example.com/fetched", "v1.2.0", map[string]string{
		"go.mod":     "module example.com/fetched\n\ngo 1.20\n\nrequire example.com/dep v1.0.0\n",
		"fetched.go": "package fetched\n\nimport _ \"example.com/dep/lib\"\n",
	})

	modfile, err := prepareLinked(root, "", "", output, &historyProvider{module: "example.com/fetched", dir: "", version: "v1.2.0"})
	if err != nil {
		t.Fatal(err)
	}

	effective := parsedModfile(t, root, modfile)
	required := map[string]string{}
	for _, requirement := range effective.Require {
		required[requirement.Path] = requirement.Version
	}
	if required["example.com/fetched"] != "v1.2.0" || required["example.com/dep"] != "v1.0.0" || len(effective.Replace) != 0 {
		t.Fatalf("a download is required at its version and replaced by nothing: %v %v", required, effective.Replace)
	}
	with := closureOf(t, root, "-modfile="+modfile, "-overlay="+filepath.Join(output, "history-provider.overlay.json"))
	if !strings.Contains(with, "\nexample.com/fetched\n") {
		t.Fatalf("not linked:\n%s", with)
	}
}

func TestTheEnvironmentNamesAProviderToDownloadOrACheckoutAndNothingElse(t *testing.T) {
	absolute := t.TempDir()
	for name, test := range map[string]struct {
		module, dir, version string
		found                bool
		failure              string
	}{
		"nothing named":                      {found: false},
		"a checkout":                         {dir: absolute, found: true},
		"a checkout and its module":          {module: "example.com/provider", dir: absolute, found: true},
		"a download":                         {module: "example.com/provider", version: "v1.2.3", found: true},
		"a commit":                           {module: "example.com/provider", version: "0123456789abcdef0123456789abcdef01234567", found: true},
		"a branch":                           {module: "example.com/provider", version: "release/next", found: true},
		"surrounding space is not part":      {module: " example.com/provider ", version: " v1.2.3 ", found: true},
		"a checkout and a version":           {dir: absolute, version: "v1.2.3", failure: "two sources"},
		"a module without a version":         {module: "example.com/provider", failure: "set both"},
		"a version without a module":         {version: "v1.2.3", failure: "set both"},
		"a relative checkout":                {dir: "provider", failure: "absolute"},
		"a module path without a dot":        {module: "provider", version: "v1", failure: "not a module path"},
		"the host itself":                    {module: hostModule, version: "v1", failure: "not a module path"},
		"a package of the host":              {module: hostModule + "/internal/x", version: "v1", failure: "not a module path"},
		"a path that leaves its directory":   {module: "example.com/../x", version: "v1", failure: "not a module path"},
		"a path with a quote":                {module: "example.com/a\"b", version: "v1", failure: "not a module path"},
		"a path with a new line":             {module: "example.com/a\nimport _ \"b\"", version: "v1", failure: "not a module path"},
		"a version that is a flag":           {module: "example.com/provider", version: "-x", failure: "not a version"},
		"a version with a second query":      {module: "example.com/provider", version: "v1@v2", failure: "not a version"},
		"a version that climbs":              {module: "example.com/provider", version: "a/../b", failure: "not a version"},
		"a version that is too long":         {module: "example.com/provider", version: strings.Repeat("a", providerMaxBytes+1), failure: "not a version"},
		"a version with a space inside":      {module: "example.com/provider", version: "v1 v2", failure: "not a version"},
		"a module path that is too long":     {module: "example.com/" + strings.Repeat("a", providerMaxBytes), version: "v1", failure: "not a module path"},
		"a path with an empty element":       {module: "example.com//x", version: "v1", failure: "not a module path"},
		"a path with an element that is dot": {module: "example.com/.", version: "v1", failure: "not a module path"},
	} {
		t.Run(name, func(t *testing.T) {
			environment := map[string]string{providerModuleEnv: test.module, providerDirEnv: test.dir, providerVersionEnv: test.version}
			provider, found, err := providerFromEnvironment(func(key string) string { return environment[key] })
			if test.failure != "" {
				if err == nil || !strings.Contains(err.Error(), test.failure) {
					t.Fatalf("expected %q, got %v", test.failure, err)
				}
				return
			}
			if err != nil || found != test.found {
				t.Fatalf("found %v, error %v", found, err)
			}
			if found && (provider.module != strings.TrimSpace(test.module) || provider.version != strings.TrimSpace(test.version)) {
				t.Fatalf("provider %+v", provider)
			}
		})
	}
}

func TestVerifyBinaryReadsWhatTheBinaryLinksAndAsksItWhetherItHasAHistory(t *testing.T) {
	_, _ = linkFixture(t)
	app, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(app, "go.mod"), "module example.com/app\n\ngo 1.20\n\nrequire example.com/dep v1.0.0\n")
	// The binary answers the self-check as the host does, with what the test says its build has.
	put(t, filepath.Join(app, "main.go"), "package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n\n\t_ \"example.com/dep/lib\"\n)\n\nfunc main() {\n\tif os.Getenv(\""+selfCheckEnv+"\") == \"1\" {\n\t\tfmt.Println(\"history-in-build=\" + os.Getenv(\"TEST_HISTORY_IN_BUILD\"))\n\t}\n}\n")
	if _, err = runGo(app, "mod", "tidy"); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(app, "app")
	if _, err = runGo(app, "build", "-o", binary, "."); err != nil {
		t.Fatal(err)
	}
	environment := func(module, version string) func(string) string {
		return func(key string) string {
			return map[string]string{providerModuleEnv: module, providerVersionEnv: version}[key]
		}
	}

	t.Setenv("TEST_HISTORY_IN_BUILD", "true")
	if err = verifyBinary(binary, environment("example.com/dep", "v1.0.0")); err != nil {
		t.Fatalf("a binary that links the provider and has a history: %v", err)
	}
	if err = verifyBinary(binary, environment("example.com/other", "v1.0.0")); err == nil || !strings.Contains(err.Error(), "does not link the history provider example.com/other") {
		t.Fatalf("a binary that does not link the provider: %v", err)
	}
	if err = verifyBinary(binary, environment("", "")); err != nil {
		t.Fatalf("nothing is named, so nothing is checked: %v", err)
	}
	if err = verifyBinary(filepath.Join(app, "absent"), environment("example.com/dep", "v1.0.0")); err == nil {
		t.Fatal("a binary that is not there was accepted")
	}

	t.Setenv("TEST_HISTORY_IN_BUILD", "false")
	if err = verifyBinary(binary, environment("example.com/dep", "v1.0.0")); err == nil || !strings.Contains(err.Error(), "did not register itself") {
		t.Fatalf("a binary that links the provider and has no history in it: %v", err)
	}
	t.Setenv("TEST_HISTORY_IN_BUILD", "")
	if err = verifyBinary(binary, environment("example.com/dep", "v1.0.0")); err == nil || !strings.Contains(err.Error(), "did not answer") {
		t.Fatalf("a binary that does not answer its self-check: %v", err)
	}
}

func TestTheSelfCheckVerdictReadsTheAnswerOfTheHost(t *testing.T) {
	for name, test := range map[string]struct{ output, failure string }{
		"a history":                   {output: "history-in-build=true\n"},
		"a history among other lines": {output: "a warning\nhistory-in-build=true\n"},
		"no history":                  {output: "history-in-build=false\n", failure: "did not register itself"},
		"no answer":                   {output: "", failure: "did not answer"},
		"another answer":              {output: "history-in-build=maybe\n", failure: "did not answer"},
	} {
		t.Run(name, func(t *testing.T) {
			err := selfCheckVerdict(test.output)
			if test.failure == "" && err != nil {
				t.Fatal(err)
			}
			if test.failure != "" && (err == nil || !strings.Contains(err.Error(), test.failure)) {
				t.Fatalf("expected %q, got %v", test.failure, err)
			}
		})
	}
}

func TestTheSelfCheckIsNotMadeOfABinaryThisMachineDoesNotRun(t *testing.T) {
	other := "windows"
	if runtime.GOOS == other {
		other = "linux"
	}
	info := "\tbuild\tGOOS=" + other + "\n\tbuild\tGOARCH=" + runtime.GOARCH + "\n"
	if got := buildSetting(info, "GOOS"); got != other {
		t.Fatalf("the platform of the binary: %q", got)
	}
	if err := selfCheck(filepath.Join(t.TempDir(), "absent"), info); err != nil {
		t.Fatalf("a binary of another platform is not run, so it cannot fail to run: %v", err)
	}
}

func TestOnlyADependencyLineNamesALinkedModule(t *testing.T) {
	output := "app: go1.27.4\n\tpath\texample.com/app\n\tmod\texample.com/app\t(devel)\t\n\tdep\texample.com/dep\tv1.0.0\th1:x=\n\tdep\texample.com/dep/other\tv1.0.0\th1:y=\n\t=>\texample.com/replaced\tv1.0.0\n"
	for module, want := range map[string]bool{
		"example.com/dep":       true,
		"example.com/dep/other": true,
		"example.com/app":       false,
		"example.com/replaced":  false,
		"example.com/de":        false,
		"":                      false,
	} {
		if got := listsModule(output, module); got != want {
			t.Errorf("%q: %v, want %v", module, got, want)
		}
	}
}

// The tests name a history provider themselves: one that the shell of the person who runs them names would change what they link.
func TestMain(m *testing.M) {
	for _, key := range []string{providerModuleEnv, providerDirEnv, providerVersionEnv} {
		if err := os.Unsetenv(key); err != nil {
			panic(err)
		}
	}
	os.Exit(m.Run())
}

func TestTheProviderIsNamedByTheEnvironmentThenByTheUntrackedFileAndNothingElseIsRead(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, ".local", "history-provider.env")
	put(t, file, "# the provider\n"+providerDirEnv+"=/work/provider\n"+providerModuleEnv+"=\"example.com/provider\"\nGOFLAGS=-overlay=/tmp/x\n  "+providerVersionEnv+" = 'v1.2.3'\nnot a line\nPATH=/tmp/bin\n")

	values, err := readProviderFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(values) != 3 || values[providerDirEnv] != "/work/provider" || values[providerModuleEnv] != "example.com/provider" || values[providerVersionEnv] != "v1.2.3" {
		t.Fatalf("the three keys and no other: %v", values)
	}

	t.Setenv(providerDirEnv, "/other")
	t.Setenv(providerVersionEnv, "")
	getenv, err := providerEnvironment(root)
	if err != nil {
		t.Fatal(err)
	}
	if getenv(providerDirEnv) != "/other" || getenv(providerModuleEnv) != "example.com/provider" || getenv(providerVersionEnv) != "" {
		t.Fatalf("the environment wins, the file names what it does not, and an empty variable is a choice: %q %q %q", getenv(providerDirEnv), getenv(providerModuleEnv), getenv(providerVersionEnv))
	}

	none, err := providerEnvironment(t.TempDir())
	if err != nil || none(providerModuleEnv) != "" {
		t.Fatalf("a root with no file names nothing: %q %v", none(providerModuleEnv), err)
	}
}

func TestPrepareRefusesToLinkWhereTheTreeHoldsTheFileOfTheLinkAndPublishesNothing(t *testing.T) {
	root, output := linkFixture(t)
	dir, _ := providerCheckout(t, "", "")
	put(t, filepath.Join(root, linkedFile), "package main\n")

	_, err := prepareLinked(root, "", "", output, &historyProvider{module: "", dir: dir, version: ""})

	if err == nil || !strings.Contains(err.Error(), linkedFile) {
		t.Fatalf("a tree that holds the file of the link: %v", err)
	}
	if listed := names(t, output); len(listed) != 0 {
		t.Fatalf("a refusal published %v", listed)
	}
	if _, err = prepare(root, "", "", output); err != nil {
		t.Fatalf("a build that links nothing does not mind the file: %v", err)
	}
}

func TestAProviderMayReplaceWhatTheHostRequiresOnlyByTheDirectoryTheHostReplacesItBy(t *testing.T) {
	root, output := linkFixture(t)
	dir, _ := providerCheckout(t, "", "replace example.com/hostdep => ../hostdepfork\n")
	fork := filepath.Join(filepath.Dir(dir), "hostdepfork")
	put(t, filepath.Join(fork, "go.mod"), "module example.com/hostdep\n\ngo 1.20\n")
	put(t, filepath.Join(fork, "hostdep.go"), "package hostdep\n")
	put(t, filepath.Join(root, "hostdep.go"), "package main\n\nimport _ \"example.com/hostdep\"\n")
	input := filepath.Join(root, "go.mod")
	original, _ := os.ReadFile(input)
	put(t, input, string(original)+"require example.com/hostdep v1.0.0\nreplace example.com/hostdep => "+fork+"\n")

	modfile, err := prepareLinked(root, "", "", output, &historyProvider{module: "", dir: dir, version: ""})
	if err != nil {
		t.Fatalf("a replacement that the host makes itself: %v", err)
	}

	replaced := map[string]string{}
	for _, replacement := range parsedModfile(t, root, modfile).Replace {
		replaced[replacement.Old.Path] = replacement.New.Path
	}
	if replaced["example.com/hostdep"] != fork {
		t.Fatalf("the host's own replacement stays: %v", replaced)
	}
}
