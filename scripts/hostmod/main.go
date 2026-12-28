// Command hostmod prepares private effective host module files without changing
// source modules or replacing the stock Wails dependency. With -link-history-provider
// it also prepares the link of the optional history provider that the environment
// of the build names (see the history provider below).
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const sdkModule = "github.com/omniviewdev/plugin-sdk"
const wailsModule = "github.com/wailsapp/wails/v3"
const hostModule = "github.com/omniviewdev/omniview"

type moduleVersion struct{ Path, Version string }
type moduleReplacement struct{ Old, New moduleVersion }
type moduleJSON struct {
	Module    moduleVersion
	Go        string
	Toolchain string
	Require   []moduleVersion
	Replace   []moduleReplacement
}
type outputOwner struct {
	Schema int    `json:"schema"`
	Root   string `json:"root"`
}

func main() {
	root := flag.String("root", ".", "host checkout root")
	input := flag.String("host-modfile", "", "effective input host modfile (default root/go.mod)")
	sdk := flag.String("sdk-source", "", "explicit absolute companion plugin-sdk source directory")
	output := flag.String("output-directory", "", "existing canonical private directory for effective module files")
	format := flag.String("format", "modfile", "stdout format: modfile, goflags, or json")
	link := flag.Bool("link-history-provider", false, "link the history provider that "+providerDirEnv+", or "+providerModuleEnv+" with "+providerVersionEnv+", names; with none named nothing changes")
	verify := flag.String("verify-binary", "", "check that this built binary links the history provider the environment names (nothing to check when none is named), then exit")
	flag.Parse()
	if flag.NArg() != 0 {
		fatal(errors.New("unexpected positional arguments"))
	}
	if *format != "modfile" && *format != "goflags" && *format != "json" {
		fatal(errors.New("unknown output format"))
	}
	// Only a run that links or checks a provider reads the variables that name it, and the untracked file that may hold them.
	getenv := os.Getenv
	if *link || *verify != "" {
		named, err := providerEnvironment(*root)
		if err != nil {
			fatal(err)
		}
		getenv = named
	}
	if *verify != "" {
		if err := verifyBinary(*verify, getenv); err != nil {
			fatal(err)
		}
		return
	}
	var provider *historyProvider
	if *link {
		named, found, err := providerFromEnvironment(getenv)
		if err != nil {
			fatal(err)
		}
		if found {
			provider = &named
			fmt.Fprintln(os.Stderr, "hostmod: history provider: "+provider.describe())
		}
	}
	modfile, err := prepareLinked(*root, *input, *sdk, *output, provider)
	if err != nil {
		fatal(err)
	}
	switch *format {
	case "modfile":
		fmt.Println(modfile)
	case "json":
		if err := json.NewEncoder(os.Stdout).Encode(struct {
			Modfile string `json:"modfile"`
		}{modfile}); err != nil {
			fatal(err)
		}
	case "goflags":
		argument := "-modfile=" + modfile
		if !strings.Contains(argument, "'") {
			fmt.Println("'" + argument + "'")
		} else if !strings.Contains(argument, "\"") {
			fmt.Println("\"" + argument + "\"")
		} else {
			fatal(errors.New("GOFLAGS cannot quote a path containing both quote types; use explicit -modfile"))
		}
	}
}
func fatal(err error)                          { fmt.Fprintln(os.Stderr, "hostmod:", err); os.Exit(1) }
func decodeJSON(data []byte, result any) error { return json.Unmarshal(data, result) }

// All Go invocations ignore ambient workspace/module overrides.
func runGo(directory string, args ...string) ([]byte, error) {
	command := exec.Command("go", args...)
	command.Dir = directory
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if key != "GOWORK" && key != "GOFLAGS" && key != "GO_MODFILE" && key != "GO111MODULE" {
			command.Env = append(command.Env, entry)
		}
	}
	command.Env = append(command.Env, "GOWORK=off", "GOFLAGS=", "GO111MODULE=on")
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		return nil, fmt.Errorf("go %s: %w\n%s%s", strings.Join(args, " "), err, &stdout, &stderr)
	}
	if stderr.Len() != 0 {
		fmt.Fprint(os.Stderr, &stderr)
	}
	return stdout.Bytes(), nil
}
func parseModule(root, path string) (moduleJSON, error) {
	var parsed moduleJSON
	raw, err := runGo(root, "mod", "edit", "-json", "-modfile="+path)
	if err != nil {
		return parsed, err
	}
	err = decodeJSON(raw, &parsed)
	return parsed, err
}
func resolveSDKSource(input string) (string, error) {
	if input == "" {
		return "", nil
	}
	if !filepath.IsAbs(input) {
		return "", errors.New("SDK source must be an absolute directory")
	}
	canonical, err := filepath.EvalSymlinks(input)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(filepath.Join(canonical, "go.mod"))
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("SDK source go.mod is not regular")
	}
	parsed, err := parseModule(canonical, filepath.Join(canonical, "go.mod"))
	if err != nil {
		return "", err
	}
	if parsed.Module.Path != sdkModule {
		return "", fmt.Errorf("SDK source module is %q, want %s", parsed.Module.Path, sdkModule)
	}
	return canonical, nil
}

// A local selection must remain authoritative under every MVS-selected SDK
// version. Never discard a contradictory dormant version-specific override.
func selectSDK(root, input string, parsed moduleJSON) (string, error) {
	selected, err := resolveSDKSource(input)
	if err != nil {
		return "", err
	}
	if selected == "" {
		version := ""
		for _, requirement := range parsed.Require {
			if requirement.Path == sdkModule {
				version = requirement.Version
			}
		}
		var general, specific *moduleReplacement
		for i := range parsed.Replace {
			replacement := &parsed.Replace[i]
			if replacement.Old.Path != sdkModule {
				continue
			}
			if replacement.Old.Version == "" {
				general = replacement
			} else if replacement.Old.Version == version {
				specific = replacement
			}
		}
		effective := specific
		if effective == nil {
			effective = general
		}
		if effective != nil && effective.New.Version == "" {
			path := effective.New.Path
			if !filepath.IsAbs(path) {
				path = filepath.Join(root, path)
			}
			selected, err = resolveSDKSource(path)
			if err != nil {
				return "", err
			}
		}
	}
	if selected == "" {
		return "", nil
	}
	for _, replacement := range parsed.Replace {
		if replacement.Old.Path != sdkModule {
			continue
		}
		if replacement.New.Version != "" {
			return "", errors.New("remote SDK replacement conflicts with selected local SDK source")
		}
		path := replacement.New.Path
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		path, err = resolveSDKSource(path)
		if err != nil {
			return "", err
		}
		if selected != path {
			return "", errors.New("SDK replacement conflicts with selected local SDK source")
		}
	}
	return selected, nil
}

type wailsAuthority struct{ Version, Sum, GoModSum string }

func approvedWails(root string) (wailsAuthority, error) {
	var approved wailsAuthority
	parsed, err := parseModule(root, filepath.Join(root, "go.mod"))
	if err != nil {
		return approved, err
	}
	if parsed.Module.Path != "github.com/omniviewdev/omniview" {
		return approved, errors.New("trusted root must declare the Omniview host module")
	}
	for _, replacement := range parsed.Replace {
		if replacement.Old.Path == wailsModule {
			return approved, errors.New("root Wails replacements are forbidden")
		}
	}
	for _, requirement := range parsed.Require {
		if requirement.Path == wailsModule {
			approved.Version = requirement.Version
		}
	}
	if approved.Version == "" {
		return approved, errors.New("root go.mod has no approved Wails version")
	}
	raw, err := os.ReadFile(filepath.Join(root, "go.sum"))
	if err != nil {
		return approved, err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[0] != wailsModule {
			continue
		}
		var destination *string
		switch fields[1] {
		case approved.Version:
			destination = &approved.Sum
		case approved.Version + "/go.mod":
			destination = &approved.GoModSum
		default:
			continue
		}
		if *destination != "" && *destination != fields[2] {
			return approved, errors.New("root Wails checksums disagree")
		}
		*destination = fields[2]
	}
	if approved.Sum == "" || approved.GoModSum == "" {
		return approved, errors.New("root go.sum has no complete approved Wails checksums")
	}
	return approved, nil
}

func seedWailsSums(sum []byte, approved wailsAuthority) ([]byte, error) {
	for _, expected := range []struct{ version, sum string }{{approved.Version, approved.Sum}, {approved.Version + "/go.mod", approved.GoModSum}} {
		found := false
		for _, line := range strings.Split(string(sum), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 3 && fields[0] == wailsModule && fields[1] == expected.version {
				if fields[2] != expected.sum {
					return nil, errors.New("effective input Wails checksum conflicts with root authority")
				}
				found = true
			}
		}
		if !found {
			if len(sum) != 0 && sum[len(sum)-1] != '\n' {
				sum = append(sum, '\n')
			}
			sum = append(sum, []byte(wailsModule+" "+expected.version+" "+expected.sum+"\n")...)
		}
	}
	return sum, nil
}

func verifyEffectiveGraph(root, modfile, sdk string, approved wailsAuthority) error {
	// Named -m lookups can return only the lazy root requirements. Load the
	// complete graph before trusting versions selected through dependency edges.
	raw, err := runGo(root, "list", "-mod=mod", "-modfile="+modfile, "-m", "-json", "all")
	if err != nil {
		return err
	}
	type selectedModule struct {
		Path, Version string
		Replace       *struct{ Dir, Version string }
	}
	var framework, selectedSDK selectedModule
	foundFramework, foundSDK := false, false
	decoder := json.NewDecoder(bytes.NewReader(raw))
	for {
		var module selectedModule
		if err := decoder.Decode(&module); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return err
		}
		switch module.Path {
		case wailsModule:
			framework, foundFramework = module, true
		case sdkModule:
			selectedSDK, foundSDK = module, true
		}
	}
	if !foundFramework || framework.Version != approved.Version || framework.Replace != nil {
		return errors.New("effective Wails graph does not select the approved unreplaced root version")
	}
	if sdk != "" {
		if !foundSDK || selectedSDK.Replace == nil || selectedSDK.Replace.Version != "" {
			return errors.New("effective SDK graph lost selected local source")
		}
		actual, err := filepath.EvalSymlinks(selectedSDK.Replace.Dir)
		if err != nil {
			return err
		}
		if actual != sdk {
			return errors.New("effective SDK graph changed selected local source")
		}
	}
	var download struct{ Path, Version, Sum, GoModSum, Error string }
	raw, err = runGo(root, "mod", "download", "-modfile="+modfile, "-json", wailsModule+"@"+approved.Version)
	if err != nil {
		return err
	}
	if err := decodeJSON(raw, &download); err != nil {
		return err
	}
	if download.Error != "" || download.Path != wailsModule || download.Version != approved.Version || download.Sum != approved.Sum || download.GoModSum != approved.GoModSum {
		return errors.New("effective Wails checksums do not match root authority")
	}
	return nil
}
func prepare(root, input, sdk, output string) (string, error) {
	return prepareLinked(root, input, sdk, output, nil)
}

// hostInput is what a preparation reads, and checks, before it writes anything.
type hostInput struct {
	// root is the root of the host with its symbolic links resolved, and logicalRoot the root as it was given.
	root, logicalRoot string
	// data is the input module file, sum its checksums with the ones of the approved Wails seeded, and parsed the module file as the Go toolchain reads it.
	data, sum []byte
	parsed    moduleJSON
	sdk       string
	approved  wailsAuthority
}

// readHostInput resolves, reads and checks the input module file of a preparation.
func readHostInput(root, input, sdk string) (*hostInput, error) {
	logicalRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	root, err = filepath.EvalSymlinks(logicalRoot)
	if err != nil {
		return nil, err
	}
	if input == "" {
		input = filepath.Join(root, "go.mod")
	} else if !filepath.IsAbs(input) {
		input = filepath.Join(root, input)
	}
	if !strings.HasSuffix(input, ".mod") {
		return nil, errors.New("input host modfile must end in .mod")
	}
	parsed, err := parseModule(root, input)
	if err != nil {
		return nil, err
	}
	if parsed.Module.Path != hostModule {
		return nil, errors.New("input must declare the Omniview host module")
	}
	if replacesWails(parsed) {
		return nil, errors.New("replacing Wails is forbidden; use the stock root module pin")
	}
	sdk, err = selectSDK(root, sdk, parsed)
	if err != nil {
		return nil, err
	}
	approved, err := approvedWails(root)
	if err != nil {
		return nil, err
	}
	if requiredVersion(parsed, wailsModule) != approved.Version {
		return nil, errors.New("input must require the approved Wails version from root go.mod")
	}
	data, err := os.ReadFile(input)
	if err != nil {
		return nil, err
	}
	sum, err := os.ReadFile(strings.TrimSuffix(input, ".mod") + ".sum")
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	sum, err = seedWailsSums(sum, approved)
	if err != nil {
		return nil, err
	}
	return &hostInput{root: root, logicalRoot: logicalRoot, data: data, sum: sum, parsed: parsed, sdk: sdk, approved: approved}, nil
}

func replacesWails(parsed moduleJSON) bool {
	for _, replacement := range parsed.Replace {
		if replacement.Old.Path == wailsModule {
			return true
		}
	}
	return false
}

// requiredVersion is the version of the module that the module file requires, and "" when it does not require it.
func requiredVersion(parsed moduleJSON, module string) string {
	version := ""
	for _, requirement := range parsed.Require {
		if requirement.Path == module {
			version = requirement.Version
		}
	}
	return version
}

// editArgs are the arguments of the go mod edit that turns the staged copy of the input into the effective module file: the replacements of the
// input made absolute, the SDK of the workspace, and the edits of the provider.
func (in *hostInput) editArgs(modfile string, providerEdits []string) []string {
	args := []string{"mod", "edit", "-fmt", "-modfile=" + modfile}
	for _, replacement := range in.parsed.Replace {
		old := replacement.Old.Path
		if replacement.Old.Version != "" {
			old += "@" + replacement.Old.Version
		}
		if in.sdk != "" && replacement.Old.Path == sdkModule {
			args = append(args, "-dropreplace="+old)
			continue
		}
		if replacement.New.Version != "" || filepath.IsAbs(replacement.New.Path) {
			continue
		}
		args = append(args, "-replace="+old+"="+filepath.Join(in.root, filepath.FromSlash(replacement.New.Path)))
	}
	if in.sdk != "" {
		args = append(args, "-replace="+sdkModule+"="+in.sdk)
	}
	return append(args, providerEdits...)
}

// stageModule writes the effective module file and its checksums into the stage and returns the path of the module file.
func (in *hostInput) stageModule(stage string, providerEdits []string) (string, error) {
	modfile := filepath.Join(stage, "host.mod")
	if err := os.WriteFile(modfile, in.data, 0600); err != nil {
		return "", err
	}
	if _, err := runGo(in.root, in.editArgs(modfile, providerEdits)...); err != nil {
		return "", err
	}
	if err := os.WriteFile(strings.TrimSuffix(modfile, ".mod")+".sum", in.sum, 0600); err != nil {
		return "", err
	}
	return modfile, nil
}

// publish writes the staged module file and its checksums, the files of the provider when there is one, and the marker of the output
// directory, and returns the path of the published module file. The files of a graph that links a provider are published under their own
// names (history-provider.mod and .sum), beside the plain ones, with the overlay that adds the import to the root package of the host
// (history-provider.overlay.json, which sits beside the module file under its stem).
func (in *hostInput) publish(modfile, stage, output string, link *historyProvider) (string, error) {
	sum, err := os.ReadFile(strings.TrimSuffix(modfile, ".mod") + ".sum")
	if err != nil {
		return "", err
	}
	generated, err := os.ReadFile(modfile)
	if err != nil {
		return "", err
	}
	stem := "host"
	if link != nil {
		stem = linkStem
		if err = link.publish(in.root, in.logicalRoot, stage, output); err != nil {
			return "", err
		}
	}
	published := filepath.Join(output, stem+".mod")
	if err = writeIfChanged(published, generated); err != nil {
		return "", err
	}
	if err = writeIfChanged(filepath.Join(output, stem+".sum"), sum); err != nil {
		return "", err
	}
	marker, err := json.Marshal(outputOwner{Schema: 1, Root: in.root})
	if err != nil {
		return "", err
	}
	if err = writeIfChanged(filepath.Join(output, ".hostmod-output.json"), marker); err != nil {
		return "", err
	}
	return published, nil
}

// prepareLinked is prepare with the history provider linked when there is one.
func prepareLinked(root, input, sdk, output string, link *historyProvider) (string, error) {
	in, err := readHostInput(root, input, sdk)
	if err != nil {
		return "", err
	}
	var providerEdits []string
	if link != nil {
		if providerEdits, err = link.edits(in.root, in.parsed); err != nil {
			return "", err
		}
	}
	output, err = outputDirectory(in.root, output)
	if err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(output, ".hostmod-stage-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	modfile, err := in.stageModule(stage, providerEdits)
	if err != nil {
		return "", err
	}
	if link != nil {
		if err = link.complete(in.root, in.logicalRoot, modfile, stage, in.parsed); err != nil {
			return "", err
		}
	}
	if err = verifyEffectiveGraph(in.root, modfile, in.sdk, in.approved); err != nil {
		return "", err
	}
	if link != nil {
		if err = link.checkLinked(in.root, modfile, stage); err != nil {
			return "", err
		}
	}
	return in.publish(modfile, stage, output, link)
}

// Explicit output is an existing caller-owned capability. Refuse unknown files,
// aliases and public modes rather than adopting or repairing them.
func outputDirectory(root, input string) (string, error) {
	if input == "" {
		parent := filepath.Join(root, ".local")
		if info, err := os.Lstat(parent); err == nil && (!info.IsDir() || info.Mode()&os.ModeSymlink != 0) {
			return "", errors.New("host module output parent is redirected")
		} else if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		if err := os.MkdirAll(parent, 0700); err != nil {
			return "", err
		}
		input = filepath.Join(parent, "hostmod")
		if err := os.Mkdir(input, 0700); err != nil && !os.IsExist(err) {
			return "", err
		}
	}
	if !filepath.IsAbs(input) || filepath.Clean(input) != input {
		return "", errors.New("output directory must be absolute and canonical")
	}
	canonical, err := filepath.EvalSymlinks(input)
	if err != nil {
		return "", err
	}
	if canonical != input {
		return "", errors.New("output directory aliases are not accepted")
	}
	info, err := os.Lstat(input)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&(os.ModeSymlink|os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return "", errors.New("output directory must be a private real directory")
	}
	entries, err := os.ReadDir(input)
	if err != nil {
		return "", err
	}
	if len(entries) == 0 {
		return input, nil
	}
	owned := map[string]bool{}
	for _, entry := range entries {
		if !ownedOutputName(entry.Name()) {
			return "", fmt.Errorf("unknown output entry %q", entry.Name())
		}
		if err := privateRegularFile(filepath.Join(input, entry.Name())); err != nil {
			return "", err
		}
		owned[entry.Name()] = true
	}
	if !owned[".hostmod-output.json"] {
		return "", errors.New("output directory is nonempty and not a complete owned host module tree")
	}
	raw, err := os.ReadFile(filepath.Join(input, ".hostmod-output.json"))
	if err != nil {
		return "", err
	}
	var owner outputOwner
	if err := decodeJSON(raw, &owner); err != nil {
		return "", err
	}
	if owner != (outputOwner{Schema: 1, Root: root}) {
		return "", errors.New("host module output ownership differs")
	}
	return input, nil
}
func privateRegularFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return fmt.Errorf("output is not a private regular file: %s", path)
	}
	return nil
}
func writeIfChanged(path string, data []byte) error {
	if err := privateRegularFile(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	if existing, err := os.ReadFile(path); err == nil && bytes.Equal(existing, data) {
		return nil
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".hostmod-write-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}

// ownedOutputName reports whether a name is one of the files hostmod keeps in its output directory: the ownership marker,
// the plain module and checksum files, and the four files of a graph that links a history provider.
func ownedOutputName(name string) bool {
	switch name {
	case ".hostmod-output.json", "host.mod", "host.sum":
		return true
	}
	for _, extension := range []string{".mod", ".sum", ".overlay.json", ".go.txt"} {
		if name == linkStem+extension {
			return true
		}
	}
	return false
}

// The history provider is the optional implementation of the graph history that a build links into the host. The tree
// of the host knows no provider: the build names one in its environment, by the checkout on this machine or by a module
// version that the Go toolchain downloads with the credentials of whoever builds, and the link is made from outside the
// tree. It has three parts: the effective module file gets the requirement (and, for a checkout, the replacements the
// checkout declares for its own sibling modules, which Go ignores outside the main module), `go mod tidy` completes
// the requirements and checksums for every platform, and an overlay adds one file to the root package, which imports
// the provider for its init. Nothing is written into the tree.
const (
	providerModuleEnv  = "OMNIVIEW_HISTORY_PROVIDER"
	providerDirEnv     = "OMNIVIEW_HISTORY_PROVIDER_DIR"
	providerVersionEnv = "OMNIVIEW_HISTORY_PROVIDER_VERSION"
	// linkStem names the files of a graph with a provider: <stem>.mod and <stem>.sum are the module and its checksums,
	// <stem>.overlay.json the overlay, <stem>.go.txt the file that the overlay maps into the root package.
	linkStem = "history-provider"
	// linkedFile is the name of that file in the root package: it exists only in the overlay.
	linkedFile = "history_provider_link.go"
	// stagedLink and stagedOverlay are the staged forms of the file and of the overlay that maps it. The file is kept under a name that is no
	// Go file (<stem>.go.txt): the overlay reads it from wherever it is, and an output directory inside a module must never hold a package.
	stagedLink    = "link.go.txt"
	stagedOverlay = "link.overlay.json"
	// providerMaxBytes bounds the module path and the version of the provider.
	providerMaxBytes = 256
)

var (
	moduleElement = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._~-]*$`)
	versionQuery  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+~/-]*$`)
)

type historyProvider struct {
	// module is the path of the provider's module, and the import path of its root package, which registers it.
	module string
	// dir is the canonical directory of a checkout of the module; empty when version names the source.
	dir string
	// version is the version, commit or branch that the Go toolchain downloads; empty when dir names the source.
	version string
}

// providerFromEnvironment reads the provider a build names, and reports whether it names one. A checkout needs only its
// directory, because the module path is in its go.mod; a download needs the path and the version.
func providerFromEnvironment(getenv func(string) string) (historyProvider, bool, error) {
	provider := historyProvider{
		module:  strings.TrimSpace(getenv(providerModuleEnv)),
		dir:     strings.TrimSpace(getenv(providerDirEnv)),
		version: strings.TrimSpace(getenv(providerVersionEnv)),
	}
	if provider.module == "" && provider.dir == "" && provider.version == "" {
		return provider, false, nil
	}
	switch {
	case provider.dir != "" && provider.version != "":
		return provider, false, errors.New(providerDirEnv + " and " + providerVersionEnv + " name two sources of the history provider: set one of them")
	case provider.dir == "" && (provider.module == "" || provider.version == ""):
		return provider, false, errors.New(providerModuleEnv + " and " + providerVersionEnv + " name a history provider to download: set both, or set " + providerDirEnv + " alone for a checkout")
	case provider.dir != "" && !filepath.IsAbs(provider.dir):
		return provider, false, errors.New(providerDirEnv + " must be an absolute directory")
	case provider.module != "" && !validModulePath(provider.module):
		return provider, false, errors.New(providerModuleEnv + " is not a module path")
	case provider.version != "" && (len(provider.version) > providerMaxBytes || !versionQuery.MatchString(provider.version) || strings.Contains(provider.version, "..")):
		return provider, false, errors.New(providerVersionEnv + " is not a version, a commit or a branch")
	}
	return provider, true, nil
}

// validModulePath reports whether the text is a module path that cannot reach outside the module system or the Go source
// generated for it: slash-separated elements of the characters Go allows, the first with a dot, as for any module that is
// not in the standard library. The host's own module is not a provider.
func validModulePath(path string) bool {
	if path == "" || len(path) > providerMaxBytes || path == hostModule || strings.HasPrefix(path, hostModule+"/") {
		return false
	}
	elements := strings.Split(path, "/")
	if !strings.Contains(elements[0], ".") {
		return false
	}
	for _, element := range elements {
		if !moduleElement.MatchString(element) || strings.HasSuffix(element, ".") || strings.Contains(element, "..") {
			return false
		}
	}
	return true
}

// describe says, in one line, where the provider comes from.
func (p historyProvider) describe() string {
	if p.dir != "" {
		return "linking the checkout " + p.dir
	}
	return "linking " + p.module + " at " + p.version + ", downloaded with the Go toolchain's own credentials and settings"
}

// locate reads the go.mod of a checkout and sets the module path from it: the path the build names, if it names one,
// must be the checkout's own. It returns what the module declares.
func (p *historyProvider) locate() (moduleJSON, error) {
	var declared moduleJSON
	if p.dir == "" {
		return declared, nil
	}
	canonical, err := filepath.EvalSymlinks(p.dir)
	if err != nil {
		return declared, err
	}
	info, err := os.Stat(filepath.Join(canonical, "go.mod"))
	if err != nil {
		return declared, err
	}
	if !info.Mode().IsRegular() {
		return declared, errors.New("history provider go.mod is not regular")
	}
	declared, err = parseModule(canonical, filepath.Join(canonical, "go.mod"))
	if err != nil {
		return declared, err
	}
	if p.module != "" && p.module != declared.Module.Path {
		return declared, fmt.Errorf("the checkout %s is the module %q, and %s names %q", canonical, declared.Module.Path, providerModuleEnv, p.module)
	}
	if !validModulePath(declared.Module.Path) {
		return declared, fmt.Errorf("the checkout %s declares a module path that cannot be a history provider: %q", canonical, declared.Module.Path)
	}
	p.module, p.dir = declared.Module.Path, canonical
	return declared, nil
}

// edits returns the arguments of the go mod edit that add a checkout to the effective module: a requirement, the
// replacement by the directory, and the replacements by local directories that the checkout's own go.mod declares for
// the modules it is developed beside (the Go command ignores the replacements of every module but the main one). The
// checkout may not replace what the host fixes (the framework, the plugin SDK, a module the host replaces itself), nor a
// module the host requires unless the host replaces it by the same directory: a provider adds modules to the build, and
// never changes the code of one that the host is built and tested with in public. A download adds nothing here: the Go
// command adds its requirement.
func (p *historyProvider) edits(root string, host moduleJSON) ([]string, error) {
	if err := refuseLinkFile(root); err != nil {
		return nil, err
	}
	declared, err := p.locate()
	if err != nil {
		return nil, err
	}
	if p.dir == "" {
		return nil, nil
	}
	claims := claimsOf(root, host)
	args := []string{"-require=" + p.module + "@v0.0.0", "-replace=" + p.module + "=" + p.dir}
	for _, replacement := range declared.Replace {
		if replacement.New.Version != "" {
			continue
		}
		var target string
		if target, err = p.replacementTarget(replacement, claims); err != nil {
			return nil, err
		}
		old := replacement.Old.Path
		if replacement.Old.Version != "" {
			old += "@" + replacement.Old.Version
		}
		args = append(args, "-replace="+old+"="+target)
	}
	return args, nil
}

// refuseLinkFile refuses a tree that holds the file the link adds to the root package: the overlay would put its own in the place of
// it, and a linked build would drop a file that every other build of the tree compiles.
func refuseLinkFile(root string) error {
	_, err := os.Lstat(filepath.Join(root, linkedFile))
	if err == nil {
		return fmt.Errorf("the tree holds %s, the file that the link of a history provider adds to the root package: a linked build would drop it", linkedFile)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// hostClaims is what the host's module file already holds: the directory of each module it replaces, and the modules it requires.
type hostClaims struct {
	replaced map[string]string
	required map[string]bool
}

func claimsOf(root string, host moduleJSON) hostClaims {
	claims := hostClaims{replaced: make(map[string]string, len(host.Replace)), required: make(map[string]bool, len(host.Require))}
	for _, replacement := range host.Replace {
		target := replacement.New.Path
		if replacement.New.Version == "" {
			if !filepath.IsAbs(target) {
				target = filepath.Join(root, filepath.FromSlash(target))
			}
			if resolved, err := filepath.EvalSymlinks(target); err == nil {
				target = resolved
			}
		}
		claims.replaced[replacement.Old.Path] = target
	}
	for _, requirement := range host.Require {
		claims.required[requirement.Path] = true
	}
	return claims
}

// replacementTarget is the directory that a replacement of the checkout's go.mod names, resolved from the checkout, when the replacement is allowed.
func (p *historyProvider) replacementTarget(replacement moduleReplacement, claims hostClaims) (string, error) {
	path := replacement.Old.Path
	switch path {
	case wailsModule, sdkModule, hostModule:
		return "", fmt.Errorf("the history provider replaces %s, which the host fixes", path)
	}
	target := replacement.New.Path
	if !filepath.IsAbs(target) {
		target = filepath.Join(p.dir, filepath.FromSlash(target))
	}
	target, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	hosted, replaced := claims.replaced[path]
	switch {
	case replaced && hosted != target:
		return "", fmt.Errorf("the history provider replaces %s, which the host replaces too", path)
	case claims.required[path] && !replaced:
		return "", fmt.Errorf("the history provider replaces %s, which the host requires: a provider may add modules to the build and may not change the code of one that the host is built with", path)
	}
	return target, nil
}

// linkSource is the one file the link adds to the root package: a blank import, so that the provider registers itself
// from its own init.
func linkSource(module string) string {
	return "// Code generated by scripts/hostmod; DO NOT EDIT.\n\npackage main\n\nimport _ " + strconv.Quote(module) + "\n"
}

// overlayJSON maps each name to the file that backs it, in the form the -overlay flag reads.
func overlayJSON(names []string, backing string) ([]byte, error) {
	replace := make(map[string]string, len(names))
	for _, name := range names {
		replace[name] = backing
	}
	return json.Marshal(struct {
		Replace map[string]string `json:"Replace"`
	}{Replace: replace})
}

// linkedNames lists where the root package of the host may be found by the Go command that reads the overlay: the path
// the caller gave, as the shell holds it, and the one with its symbolic links resolved, because the overlay matches
// the path of the file as the command sees it.
func linkedNames(root, logicalRoot string) []string {
	names := []string{filepath.Join(logicalRoot, linkedFile)}
	if resolved := filepath.Join(root, linkedFile); resolved != names[0] {
		names = append(names, resolved)
	}
	return names
}

// complete finishes the staged module for the provider: the Go toolchain resolves the requirement of a download, then
// tidies the module with the overlay in view, which adds to the requirements and checksums everything the provider
// imports on every platform. A provider may add modules to the host, and may not change what the host requires: the host
// is tested in public with exactly that set, so a version that the provider needs and the host does not require is for the
// host to take, in its own go.mod.
func (p *historyProvider) complete(root, logicalRoot, modfile, stage string, host moduleJSON) error {
	if err := os.WriteFile(filepath.Join(stage, stagedLink), []byte(linkSource(p.module)), 0600); err != nil {
		return err
	}
	overlay, err := overlayJSON(linkedNames(root, logicalRoot), filepath.Join(stage, stagedLink))
	if err != nil {
		return err
	}
	overlayPath := filepath.Join(stage, stagedOverlay)
	if err = os.WriteFile(overlayPath, overlay, 0600); err != nil {
		return err
	}
	if p.dir == "" {
		if _, err = runGo(root, "get", "-modfile="+modfile, p.module+"@"+p.version); err != nil {
			return err
		}
	}
	if _, err = runGo(root, "mod", "tidy", "-modfile="+modfile, "-overlay="+overlayPath); err != nil {
		return err
	}
	after, err := parseModule(root, modfile)
	if err != nil {
		return err
	}
	return keepsHostRequirements(host, after)
}

// keepsHostRequirements refuses a module that changes the version of a module the host requires, or the language and
// toolchain the host declares.
func keepsHostRequirements(host, after moduleJSON) error {
	if host.Go != after.Go || host.Toolchain != after.Toolchain {
		return fmt.Errorf("the history provider would change the Go version of the host from %q to %q: the host must declare what the provider needs", host.Go, after.Go)
	}
	selected := make(map[string]string, len(after.Require))
	for _, requirement := range after.Require {
		selected[requirement.Path] = requirement.Version
	}
	for _, requirement := range host.Require {
		if version, kept := selected[requirement.Path]; kept && version != requirement.Version {
			return fmt.Errorf("the history provider needs %s %s and the host requires %s: the host must require what the provider needs", requirement.Path, version, requirement.Version)
		}
	}
	return nil
}

// checkLinked proves, before anything is published, that the overlay does what it is for: with it, and with the staged module,
// the root package of the host imports the provider.
func (p *historyProvider) checkLinked(root, modfile, stage string) error {
	raw, err := runGo(root, "list", "-mod=readonly", "-modfile="+modfile, "-overlay="+filepath.Join(stage, stagedOverlay), "-deps", "-f", "{{.ImportPath}}", ".")
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == p.module {
			return nil
		}
	}
	return fmt.Errorf("the root package of the host does not import the history provider %s", p.module)
}

// publish writes the file and the overlay of the link into the output directory, before the module files that name them.
func (p *historyProvider) publish(root, logicalRoot, stage, output string) error {
	source, err := os.ReadFile(filepath.Join(stage, stagedLink))
	if err != nil {
		return err
	}
	published := filepath.Join(output, linkStem+".go.txt")
	if err = writeIfChanged(published, source); err != nil {
		return err
	}
	overlay, err := overlayJSON(linkedNames(root, logicalRoot), published)
	if err != nil {
		return err
	}
	return writeIfChanged(filepath.Join(output, linkStem+".overlay.json"), overlay)
}

// verifyBinary fails unless the binary lists the history provider the environment names among its dependencies and, when this
// machine can run it, has a history in it: it checks nothing when the environment names none.
func verifyBinary(binary string, getenv func(string) string) error {
	provider, found, err := providerFromEnvironment(getenv)
	if err != nil || !found {
		return err
	}
	if _, err = provider.locate(); err != nil {
		return err
	}
	absolute, err := filepath.Abs(binary)
	if err != nil {
		return err
	}
	raw, err := runGo(filepath.Dir(absolute), "version", "-m", absolute)
	if err != nil {
		return err
	}
	if !listsModule(string(raw), provider.module) {
		return fmt.Errorf("%s does not link the history provider %s", binary, provider.module)
	}
	fmt.Fprintln(os.Stderr, "hostmod: "+binary+" links the history provider "+provider.module)
	return selfCheck(absolute, string(raw))
}

// listsModule reports whether the output of go version -m names the module as a dependency.
func listsModule(versionOutput, module string) bool {
	for _, line := range strings.Split(versionOutput, "\n") {
		if fields := strings.Fields(line); len(fields) >= 2 && fields[0] == "dep" && fields[1] == module {
			return true
		}
	}
	return false
}

const (
	// providerFile is the untracked file, under the root of the host, that may hold the variables that name the history provider.
	providerFile = ".local/history-provider.env"
	// selfCheckEnv, set to 1, makes the host say whether its build has a history, and end before it starts anything (backend/pkg/graphhistory/history_selfcheck.go of the host).
	selfCheckEnv = "OMNIVIEW_HISTORY_SELF_CHECK"
	// selfCheckTimeout bounds the run of the self-check, which ends before the host starts anything.
	selfCheckTimeout = 30 * time.Second
)

// providerEnvironment is where a run reads the variables that name the history provider: the environment, and for a variable the
// environment does not set, the untracked file under the root of the host. An empty variable is set: it keeps the file's out of the
// build. Nothing else in the file is read.
func providerEnvironment(root string) (func(string) string, error) {
	fromFile, err := readProviderFile(filepath.Join(root, filepath.FromSlash(providerFile)))
	if err != nil {
		return nil, err
	}
	return func(key string) string {
		if value, set := os.LookupEnv(key); set {
			return value
		}
		return fromFile[key]
	}, nil
}

// readProviderFile reads the KEY=value lines of the file for the three variables that name the provider, and for no other key. A line
// that is empty, a comment or another key is skipped, and a value may be quoted. A file that is not there holds nothing.
func readProviderFile(path string) (map[string]string, error) {
	values := make(map[string]string)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return values, nil
	}
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		key, value, found := strings.Cut(strings.TrimSpace(line), "=")
		key = strings.TrimSpace(key)
		if !found || (key != providerModuleEnv && key != providerDirEnv && key != providerVersionEnv) {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		values[key] = value
	}
	return values, nil
}

// selfCheck runs the binary with the host's self-check on, when this machine can run it, and fails unless it says that its build has a
// history: a provider that is linked and does not register itself (its registering file may be left out of the build by a build
// constraint, the platform or cgo) is a build without a history, and the list of the binary's dependencies cannot tell. A binary for
// another platform is not run.
func selfCheck(binary, buildInfo string) error {
	if goos, goarch := buildSetting(buildInfo, "GOOS"), buildSetting(buildInfo, "GOARCH"); goos != runtime.GOOS || goarch != runtime.GOARCH {
		fmt.Fprintf(os.Stderr, "hostmod: %s is for %s/%s and is not run here: its self-check is not made\n", binary, goos, goarch)
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), selfCheckTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, binary)
	command.Env = append(os.Environ(), selfCheckEnv+"=1")
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("%s did not run its self-check: %w\n%s", binary, err, &stderr)
	}
	if err := selfCheckVerdict(stdout.String()); err != nil {
		return fmt.Errorf("%s: %w", binary, err)
	}
	fmt.Fprintln(os.Stderr, "hostmod: "+binary+" has the history in its build")
	return nil
}

// selfCheckVerdict reads the answer of the host's self-check.
func selfCheckVerdict(output string) error {
	for _, line := range strings.Split(output, "\n") {
		switch strings.TrimSpace(line) {
		case "history-in-build=true":
			return nil
		case "history-in-build=false":
			return errors.New("it links the history provider and has no history: the provider did not register itself (is its registering file left out of this build by a build constraint, the platform or cgo?)")
		}
	}
	return errors.New("it did not answer its self-check")
}

// buildSetting is the value of a build setting in the output of go version -m, and empty when there is none.
func buildSetting(versionOutput, key string) string {
	for _, line := range strings.Split(versionOutput, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[0] != "build" {
			continue
		}
		if name, value, found := strings.Cut(fields[1], "="); found && name == key {
			return value
		}
	}
	return ""
}
