package devcompose

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

const (
	runtimeName  = "@test/runtime"
	pointsName   = "@test/points"
	runtimeFile  = "plugin-a/ui/vendor/runtime-1.0.0.tgz"
	pointsFile   = "plugin-a/ui/vendor/points-1.0.0.tgz"
	pluginLock   = "plugin-a/ui/pnpm-lock.yaml"
	pluginYAML   = "plugin-a/ui/pnpm-workspace.yaml"
	pluginJSON   = "plugin-a/ui/package.json"
	runtimeSpec  = "file:vendor/runtime-1.0.0.tgz"
	pointsSpec   = "file:vendor/points-1.0.0.tgz"
	pointsPolicy = "packages: ['widgets/*']\nstrictPeerDependencies: true\noverrides:\n  '@test/points@1.0.0': " + pointsSpec + "\n"
	peerSettings = "autoInstallPeers: false\npeerDependencyRules:\n  ignoreMissing:\n    - '@test/ui'\n    - react-router\n"
	escape       = "\x1b[2J\x1b]0;pwned\x07"
	evilManifest = `{"name":"@test/runtime","version":"1.0.0","dependencies":{"leak":"link:/tmp/secret"}}`
)

// fileSpecifier finds a file: specifier in generated YAML or JSON (not the end of a key such as excludeLinksFromLockfile).
var fileSpecifier = regexp.MustCompile(`(?:^|[\s'"(@:])file:`)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// tarEntry is a regular file for the writer of archive/tar, which writes plain ustar as npm pack does.
type tarEntry struct{ name, body string }

// archive packs entries as given, whatever their paths say: the writer does not judge them.
func archive(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	var buffer bytes.Buffer
	zipped := gzip.NewWriter(&buffer)
	writer := tar.NewWriter(zipped)
	for _, e := range entries {
		must(t, writer.WriteHeader(&tar.Header{Name: e.name, Mode: 0o644, Typeflag: tar.TypeReg, Size: int64(len(e.body))}))
		_, err := writer.Write([]byte(e.body))
		must(t, err)
	}
	must(t, writer.Close())
	must(t, zipped.Close())
	return buffer.Bytes()
}

// rawEntry is an entry written by hand, block by block, for what the writer of archive/tar will not write: any type, any magic, a prefix of any version,
// a number the way tar-stream spells it (digits, a space and a NUL), a size or a checksum as given.
type rawEntry struct {
	name, body string
	kind       string // the type flag: "0" when empty
	format     string // the magic and the version: plain ustar when empty
	prefix     string
	size, sum  string // the fields as written, instead of the body's length and the header's checksum
	spaced     bool
}

func (e rawEntry) blocks() []byte {
	b := make([]byte, blockSize)
	copy(b, e.name)
	for _, at := range []int{100, 108, 116, 329, 337} { // mode, user, group and device numbers: pnpm reads each as a number, and refuses a header without
		copy(b[at:], "0000000\x00")
	}
	copy(b[136:], "00000000000\x00") // the modification time
	number := func(n, width int) string {
		if e.spaced {
			return fmt.Sprintf("%0*o \x00", width-2, n)
		}
		return fmt.Sprintf("%0*o\x00", width-1, n)
	}
	copy(b[sizeAt:], cmp.Or(e.size, number(len(e.body), sizeEnd-sizeAt)))
	b[typeAt] = cmp.Or(e.kind, "0")[0]
	copy(b[magicAt:], cmp.Or(e.format, plainUstar))
	copy(b[prefixAt:], e.prefix)
	copy(b[sumAt:sumEnd], "        ")
	sum := 0
	for _, c := range b {
		sum += int(c)
	}
	copy(b[sumAt:], cmp.Or(e.sum, number(sum, sumEnd-sumAt)))
	return slices.Concat(b, []byte(e.body), make([]byte, padding(int64(len(e.body)))))
}

// pax is a PAX extended header with the records ("key=value"), each with the length that precedes it.
func pax(records ...string) rawEntry {
	var body strings.Builder
	for _, record := range records {
		n := len(record) + 2 // the space and the newline
		n += len(strconv.Itoa(n))
		fmt.Fprintf(&body, "%d %s\n", n, record)
	}
	return rawEntry{name: "PaxHeader/x", body: body.String(), kind: "x"}
}

// ended is the entries and the two zero blocks that end an archive.
func ended(entries ...rawEntry) []byte {
	var raw []byte
	for _, e := range entries {
		raw = append(raw, e.blocks()...)
	}
	return append(raw, make([]byte, 2*blockSize)...)
}

// gz is the chunks as one gzip member.
func gz(t *testing.T, chunks ...[]byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	zipped, err := gzip.NewWriterLevel(&buffer, gzip.BestSpeed)
	must(t, err)
	for _, chunk := range chunks {
		_, err = zipped.Write(chunk)
		must(t, err)
	}
	must(t, zipped.Close())
	return buffer.Bytes()
}

// bigArchive is a manifest, a filler of fill zero bytes (a whole number of blocks) and the tail entries, whose expanded size a test sets.
func bigArchive(t *testing.T, fill int, tail ...rawEntry) []byte {
	t.Helper()
	manifest := rawEntry{name: "package/package.json", body: manifestOf(runtimeName)}
	filler := rawEntry{name: "package/filler.bin", size: fmt.Sprintf("%011o\x00", fill)}
	return gz(t, manifest.blocks(), filler.blocks(), make([]byte, fill), ended(tail...))
}

func manifestOf(name string) string {
	return `{"name":"` + name + `","version":"1.0.0"}`
}

// npmTarball is what `pnpm pack` writes: package/<files>, the manifest after another file.
func npmTarball(t *testing.T, name string) []byte {
	t.Helper()
	return archive(t, tarEntry{name: "package/index.js", body: "module.exports = 1\n"}, tarEntry{name: "package/package.json", body: manifestOf(name)})
}

// withManifest is a tarball of a package whose package.json says what the test says.
func withManifest(t *testing.T, manifest string) []byte {
	t.Helper()
	return archive(t, tarEntry{name: "package/index.js", body: "module.exports = 1\n"}, tarEntry{name: "package/package.json", body: manifest})
}

// rebuilt is another build of the same package: the same name, other bytes.
func rebuilt(t *testing.T, name string) []byte {
	t.Helper()
	return archive(t, tarEntry{name: "package/index.js", body: "module.exports = 2\n"}, tarEntry{name: "package/package.json", body: manifestOf(name)})
}

func integrityOf(raw []byte) string {
	sum := sha512.Sum512(raw)
	return "sha512-" + base64.StdEncoding.EncodeToString(sum[:])
}

// vendoring is the plugin of the fixture: it vendors the runtime (a host package of the workspace) as a dependency of its package.json, and a
// contract package (not a host package) under a registry version that an override of its pnpm-workspace.yaml turns into the tarball.
func vendoring(t *testing.T) (devcontract.ResolvedWorkspace, []Root, map[string]string) {
	t.Helper()
	w, roots := fixture(t)
	runtime, points := npmTarball(t, runtimeName), npmTarball(t, pointsName)
	put(t, w.Root, runtimeFile, string(runtime))
	put(t, w.Root, pointsFile, string(points))
	put(t, w.Root, "omniview/packages/runtime/package.json", `{"name":"@test/runtime","version":"1.0.0","private":true}`)
	put(t, w.Root, pluginJSON, `{"name":"plugin-ui","private":true,"dependencies":{"@test/runtime":"`+runtimeSpec+`","@test/points":"1.0.0"}}`)
	put(t, w.Root, pluginYAML, pointsPolicy)
	put(t, w.Root, pluginLock, `lockfileVersion: '9.0'
importers:
  .:
    dependencies:
      '@test/points':
        specifier: `+pointsSpec+`
        version: `+pointsSpec+`(@test/runtime@`+runtimeSpec+`)
      '@test/runtime':
        specifier: `+runtimeSpec+`
        version: `+runtimeSpec+`
packages:
  '@test/points@`+pointsSpec+`':
    resolution: {integrity: `+integrityOf(points)+`, tarball: `+pointsSpec+`}
    version: 1.0.0
    peerDependencies:
      '@test/runtime': 1.0.0
  '@test/runtime@`+runtimeSpec+`':
    resolution: {integrity: `+integrityOf(runtime)+`, tarball: `+runtimeSpec+`}
    version: 1.0.0
snapshots:
  '@test/points@`+pointsSpec+`(@test/runtime@`+runtimeSpec+`)':
    dependencies:
      '@test/runtime': `+runtimeSpec+`
  '@test/runtime@`+runtimeSpec+`': {}
`)
	return w, roots, map[string]string{runtimeName: filepath.Join(w.Root, "omniview/packages/runtime")}
}

// pointsOnly is the same plugin when it vendors the contract package alone: no host package, so the settings of a root that vendors one do not apply.
func pointsOnly(t *testing.T) (devcontract.ResolvedWorkspace, []Root, map[string]string) {
	t.Helper()
	w, roots, targets := vendoring(t)
	put(t, w.Root, pluginJSON, `{"name":"plugin-ui","private":true,"dependencies":{"@test/points":"1.0.0"}}`)
	put(t, w.Root, pluginLock, `lockfileVersion: '9.0'
importers:
  .:
    dependencies:
      '@test/points':
        specifier: `+pointsSpec+`
        version: `+pointsSpec+`
packages:
  '@test/points@`+pointsSpec+`':
    resolution: {integrity: `+integrityOf(npmTarball(t, pointsName))+`, tarball: `+pointsSpec+`}
    version: 1.0.0
snapshots:
  '@test/points@`+pointsSpec+`': {}
`)
	return w, roots, targets
}

func replaceIn(t *testing.T, w devcontract.ResolvedWorkspace, rel, old, replacement string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(w.Root, rel))
	must(t, err)
	if !strings.Contains(string(raw), old) {
		t.Fatalf("%s does not contain %q", rel, old)
	}
	put(t, w.Root, rel, strings.ReplaceAll(string(raw), old, replacement))
}

// respec writes the runtime's specifier as the plugin's package.json and lock spell it.
func respec(t *testing.T, w devcontract.ResolvedWorkspace, spec string) {
	t.Helper()
	for _, rel := range []string{pluginJSON, pluginLock} {
		replaceIn(t, w, rel, runtimeSpec, spec)
	}
}

// swapTarball puts other bytes in a vendored file and makes the plugin's lock vouch for them, as an author who controls both would.
func swapTarball(t *testing.T, w devcontract.ResolvedWorkspace, file, name string, raw []byte) {
	t.Helper()
	old := integrityOf(npmTarball(t, name))
	put(t, w.Root, file, string(raw))
	replaceIn(t, w, pluginLock, old, integrityOf(raw))
}

// pluginImporter is the plugin's importer in the generated lock.
func pluginImporter(t *testing.T, p Plan) map[string]any {
	t.Helper()
	docs, err := decodeDocuments(generated(t, p, "pnpm-lock.yaml"))
	must(t, err)
	return mapping(mapping(docs[len(docs)-1]["importers"])["plugin-a/ui"])
}

// policyAfter is the pnpm-workspace.yaml that the composition generates.
func policyAfter(t *testing.T, w devcontract.ResolvedWorkspace, roots []Root, targets map[string]string) map[string]any {
	t.Helper()
	p, err := New(w, roots, targets)
	must(t, err)
	var policy map[string]any
	must(t, yaml.Unmarshal(generated(t, p, "pnpm-workspace.yaml"), &policy))
	return policy
}

func generatedOverrides(t *testing.T, p Plan) map[string]any {
	t.Helper()
	var policy map[string]any
	must(t, yaml.Unmarshal(generated(t, p, "pnpm-workspace.yaml"), &policy))
	return mapping(policy["overrides"])
}

func vendoredNamed(p Plan, name string) VendoredTarball {
	for _, v := range p.Vendored {
		if v.Name == name {
			return v
		}
	}
	var none VendoredTarball
	return none
}

type refusalCase struct {
	name, want string
	change     func(*testing.T, devcontract.ResolvedWorkspace)
}

// refusesAll composes the plugin of the fixture with each change, and wants a refusal that says what the case names. A refusal quotes whatever the plugin
// wrote in it: a terminal reads an escape sequence in a plain string.
func refusesAll(t *testing.T, cases []refusalCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, roots, targets := vendoring(t)
			tc.change(t, w)
			_, err := New(w, roots, targets)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("not refused for %q: %v", tc.want, err)
			}
			if strings.ContainsAny(err.Error(), "\x1b\x07") {
				t.Fatalf("a refusal carries the plugin's control characters: %q", err)
			}
		})
	}
}

func TestVendoredTarballOfAHostPackageIsReplacedByTheWorkspacePackage(t *testing.T) {
	w, roots, targets := vendoring(t)
	p, err := New(w, roots, targets)
	must(t, err)
	runtime := vendoredNamed(p, runtimeName)
	if runtime.Importer != "plugin-a/ui" || runtime.Tarball != runtimeFile || runtime.Specifier != runtimeSpec || !runtime.Host || runtime.Override != "" {
		t.Fatalf("the host package's tarball was not accepted as the vendored copy of the host package: %+v", p.Vendored)
	}
	entry := mapping(mapping(pluginImporter(t, p)["dependencies"])[runtimeName])
	if entry["version"] != "link:../../omniview/packages/runtime" || entry["specifier"] != "workspace:*" {
		t.Fatalf("the importer does not link the workspace's package: %+v", entry)
	}
	if overrides := generatedOverrides(t, p); overrides[runtimeName] != "workspace:*" {
		t.Fatalf("the workspace's package is not mapped for the feature: %+v", overrides)
	}
	for _, name := range []string{"pnpm-lock.yaml", "pnpm-workspace.yaml", "package.json"} {
		// The one file: path of the feature is the override that names the tarball installed as it is.
		if fileSpecifier.MatchString(strings.ReplaceAll(string(generated(t, p, name)), "file:"+pointsFile, "")) {
			t.Fatalf("a file: path other than the one override reached the generated %s", name)
		}
	}
	docs, err := decodeDocuments(generated(t, p, "pnpm-lock.yaml"))
	must(t, err)
	for _, section := range []string{"packages", "snapshots"} {
		for key := range mapping(docs[len(docs)-1][section]) {
			if strings.Contains(key, "@test/") {
				t.Fatalf("lock record %s of a vendored tarball was taken over", key)
			}
		}
	}
	again, err := New(w, roots, targets)
	if err != nil || string(generated(t, again, "pnpm-lock.yaml")) != string(generated(t, p, "pnpm-lock.yaml")) {
		t.Fatalf("the composition is not deterministic: %v", err)
	}
}

func TestVendoredTarballOfAnotherPackageIsInstalledAsItIs(t *testing.T) {
	w, roots, targets := vendoring(t)
	p, err := New(w, roots, targets)
	must(t, err)
	points := vendoredNamed(p, pointsName)
	if points.Host || points.Override != "@test/points@1.0.0" || points.Tarball != pointsFile {
		t.Fatalf("the tarball of a package that is not built from source was not accepted as it is: %+v", p.Vendored)
	}
	if points.Integrity != integrityOf(npmTarball(t, pointsName)) || vendoredNamed(p, runtimeName).Integrity != integrityOf(npmTarball(t, runtimeName)) {
		t.Fatalf("the plan does not keep the sha512 that was checked: %+v", p.Vendored)
	}
	if _, kept := mapping(pluginImporter(t, p)["dependencies"])[pointsName]; kept {
		t.Fatal("a lock record of a tarball that is installed as it is was taken over: pnpm resolves it again, from a path the lock cannot hold")
	}
	// pnpm reads a file: override from the feature root, not from the importer.
	if got := generatedOverrides(t, p)["@test/points@1.0.0"]; got != "file:"+pointsFile {
		t.Fatalf("the override does not name the tarball from the feature root: %v", got)
	}
}

func TestVendoredTarballNamedByPackageJSONNeedsNoOverride(t *testing.T) {
	w, roots, targets := vendoring(t)
	replaceIn(t, w, pluginJSON, `"@test/points":"1.0.0"`, `"@test/points":"file:./vendor/points-1.0.0.tgz"`)
	put(t, w.Root, pluginYAML, "packages: ['widgets/*']\nstrictPeerDependencies: true\n")
	p, err := New(w, roots, targets)
	must(t, err)
	if v := vendoredNamed(p, pointsName); v.Override != "" || v.Host {
		t.Fatalf("an override was named for a tarball that package.json names: %+v", v)
	}
	if _, set := generatedOverrides(t, p)["@test/points@1.0.0"]; set {
		t.Fatal("an override that nobody wrote was generated")
	}
}

func TestVendoredTarballIsAnInputOfTheComposition(t *testing.T) {
	for name, packageOf := range map[string]string{runtimeFile: runtimeName, pointsFile: pointsName} {
		t.Run(name, func(t *testing.T) {
			w, roots, targets := vendoring(t)
			p, err := New(w, roots, targets)
			must(t, err)
			if p.SourceHashes[name] != hash(npmTarball(t, packageOf)) {
				t.Fatalf("the tarball is not fingerprinted with the other inputs: %v", p.SourceHashes[name])
			}
			must(t, CheckInputs(p))
			put(t, w.Root, name, string(npmTarball(t, "@test/swapped")))
			if err = CheckInputs(p); err == nil {
				t.Fatal("a tarball changed after planning went unnoticed by the freshness gate")
			}
		})
	}
}

// CheckInputs reads a tarball again whenever the installer starts and ends: the same guards as the first read, so that a file swapped for
// something that is not a plain file is refused, not read (a FIFO would stop the install for ever).
func TestCheckInputsReadsATarballWithTheGuardsOfTheFirstRead(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		swap       func(*testing.T, string)
	}{
		{"a symlink to the same bytes", "symlink or lies behind one", func(t *testing.T, file string) {
			must(t, os.Rename(file, file+".real"))
			symlink(t, file+".real", file)
		}},
		{"a directory", "not a regular file", func(t *testing.T, file string) {
			must(t, os.Remove(file))
			must(t, os.Mkdir(file, 0o700))
		}},
		{"a file of more than the largest size", "is larger than a vendored tarball may be", func(t *testing.T, file string) { must(t, os.Truncate(file, maxVendoredBytes+1)) }},
		{"a file that is gone", "is missing", func(t *testing.T, file string) { must(t, os.Remove(file)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, roots, targets := vendoring(t)
			p, err := New(w, roots, targets)
			must(t, err)
			tc.swap(t, filepath.Join(w.Root, pointsFile))
			if err = CheckInputs(p); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("a swapped tarball was not refused for %q: %v", tc.want, err)
			}
		})
	}
}

func TestVendoredTarballFileRefusals(t *testing.T) {
	outside := t.TempDir()
	// inTree puts the runtime's tarball at a path of the importer and names it there.
	inTree := func(rel string) func(*testing.T, devcontract.ResolvedWorkspace) {
		return func(t *testing.T, w devcontract.ResolvedWorkspace) {
			put(t, w.Root, "plugin-a/ui/"+rel, string(npmTarball(t, runtimeName)))
			respec(t, w, "file:"+rel)
		}
	}
	spelled := func(spec string) func(*testing.T, devcontract.ResolvedWorkspace) {
		return func(t *testing.T, w devcontract.ResolvedWorkspace) { respec(t, w, spec) }
	}
	refusesAll(t, []refusalCase{
		{"a symlink to a tarball inside the importer", "symlink or lies behind one", func(t *testing.T, w devcontract.ResolvedWorkspace) {
			target := filepath.Join(w.Root, "plugin-a/ui/vendor/real.tgz")
			must(t, os.Rename(filepath.Join(w.Root, runtimeFile), target))
			symlink(t, target, filepath.Join(w.Root, runtimeFile))
		}},
		{"a symlink to a tarball outside the tree", "symlink or lies behind one", func(t *testing.T, w devcontract.ResolvedWorkspace) {
			must(t, os.WriteFile(filepath.Join(outside, "runtime.tgz"), npmTarball(t, runtimeName), 0o600))
			must(t, os.Remove(filepath.Join(w.Root, runtimeFile)))
			symlink(t, filepath.Join(outside, "runtime.tgz"), filepath.Join(w.Root, runtimeFile))
		}},
		{"a vendor directory that is a symlink out of the tree", "symlink or lies behind one", func(t *testing.T, w devcontract.ResolvedWorkspace) {
			must(t, os.Rename(filepath.Join(w.Root, "plugin-a/ui/vendor"), filepath.Join(outside, "vendor")))
			symlink(t, filepath.Join(outside, "vendor"), filepath.Join(w.Root, "plugin-a/ui/vendor"))
		}},
		{"a path with ..", "plain relative path", spelled("file:vendor/../vendor/runtime-1.0.0.tgz")},
		{"a tarball beside the importer, outside it", "plain relative path", func(t *testing.T, w devcontract.ResolvedWorkspace) {
			put(t, w.Root, "plugin-a/shared/runtime-1.0.0.tgz", string(npmTarball(t, runtimeName)))
			respec(t, w, "file:../shared/runtime-1.0.0.tgz")
		}},
		{"an absolute path", "plain relative path", func(t *testing.T, w devcontract.ResolvedWorkspace) {
			respec(t, w, "file:"+filepath.ToSlash(filepath.Join(w.Root, runtimeFile)))
		}},
		{"the home directory", "plain relative path", spelled("file:~/runtime-1.0.0.tgz")},
		{"an archive that is not a .tgz", "plain relative path", spelled("file:vendor/runtime-1.0.0.tar.gz")},
		{"a tarball in node_modules", "repository metadata", inTree("node_modules/runtime-1.0.0.tgz")},
		// A file system that does not tell the cases apart reaches these by another spelling.
		{"a tarball in a directory that spells node_modules in another case", "repository metadata", inTree("Node_Modules/runtime-1.0.0.tgz")},
		{"a tarball in a directory that spells .git in another case", "repository metadata", inTree(".GIT/runtime-1.0.0.tgz")},
		{"a tarball in a directory that spells .local in another case", "repository metadata", inTree(".Local/runtime-1.0.0.tgz")},
		{"a directory named like a tarball", "regular file", func(t *testing.T, w devcontract.ResolvedWorkspace) {
			must(t, os.Remove(filepath.Join(w.Root, runtimeFile)))
			must(t, os.Mkdir(filepath.Join(w.Root, runtimeFile), 0o700))
		}},
		{"a missing file", "is missing", func(t *testing.T, w devcontract.ResolvedWorkspace) {
			must(t, os.Remove(filepath.Join(w.Root, runtimeFile)))
		}},
		{"a file of exactly the largest size is read, and is no archive", "not a gzip archive", func(t *testing.T, w devcontract.ResolvedWorkspace) {
			file, err := os.Create(filepath.Join(w.Root, runtimeFile))
			must(t, err)
			must(t, file.Truncate(maxVendoredBytes))
			must(t, file.Close())
		}},
		{"a file one byte over the largest size is not read", "is larger than a vendored tarball may be", func(t *testing.T, w devcontract.ResolvedWorkspace) {
			must(t, os.Truncate(filepath.Join(w.Root, runtimeFile), maxVendoredBytes+1))
		}},
	})
}

func TestVendoredTarballContentRefusals(t *testing.T) {
	swap := func(raw []byte) func(*testing.T, devcontract.ResolvedWorkspace) {
		return func(t *testing.T, w devcontract.ResolvedWorkspace) { swapTarball(t, w, runtimeFile, runtimeName, raw) }
	}
	elsewhere := func(old, replacement string) func(*testing.T, devcontract.ResolvedWorkspace) {
		return func(t *testing.T, w devcontract.ResolvedWorkspace) { replaceIn(t, w, pluginLock, old, replacement) }
	}
	// The lock vouches for the swapped bytes in the first rows: only what is in them is wrong.
	refusesAll(t, []refusalCase{
		{"a tarball of another package", `not an npm tarball of "` + runtimeName + `"`, swap(npmTarball(t, "@test/other"))},
		{"bytes that are not a tarball", "not a gzip archive", swap([]byte("not a tarball"))},
		{"an archive with no package.json", "no package.json", swap(archive(t, tarEntry{name: "package/index.js", body: "x"}))},
		{"a dependency that is no registry one, named with its tarball", `vendored tarball "` + runtimeSpec + `" of "` + runtimeName + `" in "plugin-a/ui/package.json" ` +
			`asks pnpm for its dependencies "leak" as "link:/tmp/secret"`, swap(withManifest(t, evilManifest))},
		{"an integrity that is not the file's", "integrity its lock records", elsewhere(integrityOf(npmTarball(t, runtimeName)), integrityOf([]byte("other bytes")))},
		{"a file that is not the tarball of the lock", "integrity its lock records", func(t *testing.T, w devcontract.ResolvedWorkspace) {
			// Same name, other bytes: the tarball was rebuilt after it was locked.
			put(t, w.Root, runtimeFile, string(rebuilt(t, runtimeName)))
		}},
		{"a lock without the package record", "integrity its lock records", elsewhere("'@test/runtime@"+runtimeSpec+"':\n    resolution", "'@test/runtime@file:vendor/elsewhere.tgz':\n    resolution")},
		{"a lock record that names another tarball", "tarball its lock record names", elsewhere("tarball: "+runtimeSpec+"}", "tarball: file:vendor/elsewhere.tgz}")},
		{"a lock specifier that is not its version", "specifier its lock records", elsewhere("specifier: "+runtimeSpec, "specifier: file:vendor/elsewhere.tgz")},
	})
}

func TestVendoredTarballDeclarationRefusals(t *testing.T) {
	other := func(t *testing.T, w devcontract.ResolvedWorkspace) {
		put(t, w.Root, "plugin-a/ui/vendor/other-1.0.0.tgz", string(npmTarball(t, pointsName)))
	}
	refusesAll(t, []refusalCase{
		{"a package.json that names another version", `is not what package.json ("^1.0.0")`, func(t *testing.T, w devcontract.ResolvedWorkspace) {
			replaceIn(t, w, pluginJSON, runtimeSpec, "^1.0.0")
		}},
		{"an override that does not select the declared version", `is not what package.json ("1.0.0")`, func(t *testing.T, w devcontract.ResolvedWorkspace) {
			replaceIn(t, w, pluginYAML, "'@test/points@1.0.0'", "'@test/points@2.0.0'")
		}},
		{"an override that is not the lock's tarball", `is not what package.json ("1.0.0")`, func(t *testing.T, w devcontract.ResolvedWorkspace) {
			other(t, w)
			replaceIn(t, w, pluginYAML, pointsSpec, "file:vendor/other-1.0.0.tgz")
		}},
		{"an override that names a file nobody vouches for", "nonrepresentable setting overrides", func(t *testing.T, w devcontract.ResolvedWorkspace) {
			replaceIn(t, w, pluginYAML, "overrides:\n", "overrides:\n  '@test/stray': file:vendor/runtime-1.0.0.tgz\n")
		}},
		{"an override that package.json repeats", "nonrepresentable setting overrides", func(t *testing.T, w devcontract.ResolvedWorkspace) {
			// The pnpm-workspace.yaml override vouches for the tarball; the same selector in package.json's pnpm key is not the one that was checked.
			replaceIn(t, w, pluginJSON, `"private":true,`, `"private":true,"pnpm":{"overrides":{"@test/points@1.0.0":"`+pointsSpec+`"}},`)
		}},
		{"a package.json that names another tarball than the override", "tarball dependency", func(t *testing.T, w devcontract.ResolvedWorkspace) {
			// pnpm would install what the bare-name override says; the file that package.json names is not the one that was checked.
			other(t, w)
			replaceIn(t, w, pluginJSON, `"@test/points":"1.0.0"`, `"@test/points":"file:vendor/other-1.0.0.tgz"`)
			replaceIn(t, w, pluginYAML, "'@test/points@1.0.0'", "'@test/points'")
		}},
		{"a tarball of a host package that no lock vouches for", "tarball dependency", func(t *testing.T, w devcontract.ResolvedWorkspace) {
			must(t, os.Remove(filepath.Join(w.Root, pluginLock)))
		}},
		{"a lock entry that package.json does not declare", "lock resolution", func(t *testing.T, w devcontract.ResolvedWorkspace) {
			replaceIn(t, w, pluginJSON, `,"@test/points":"1.0.0"`, "")
			put(t, w.Root, pluginYAML, "packages: ['widgets/*']\nstrictPeerDependencies: true\n")
		}},
	})
}

// The archives that npm pack and pnpm pack write, in the shapes of the four that the Kubernetes plugin vendors (the kit, the runtime, the Vite plugin and
// its contract package): the scan reads them. No test reads the plugin's own files, so that none depends on another checkout.
func TestPlainArchivesOfTheShapesPackersWriteAreAccepted(t *testing.T) {
	manifest := rawEntry{name: "package/package.json", body: manifestOf(runtimeName)}
	const longName = "package/dist/" + "deep/deep/deep/deep/deep/deep/deep/deep/deep/deep/deep/deep/deep/deep/deep/deep/deep/deep/" + "index.js" // 111 bytes: prefix and name
	sizes := []tarEntry{{name: "package/LICENSE"}, {name: "package/a", body: strings.Repeat("a", 511)}, {name: "package/b", body: strings.Repeat("b", blockSize)}, {name: "package/c", body: strings.Repeat("c", blockSize+1)}}
	const asBig = maxManifestBytes - len(`{"name":"@test/runtime","pad":""}`)
	for _, tc := range []struct {
		name string
		raw  []byte
	}{
		{"the kit: many files, no directory entries, sizes around a block, the manifest among them", archive(t, append(sizes, tarEntry{name: "package/package.json", body: manifestOf(runtimeName)}, tarEntry{name: "package/z.d.ts", body: "x"})...)},
		{"the runtime: a path that a header splits into a prefix and a name", archive(t, tarEntry{name: longName, body: "x"}, tarEntry{name: "package/package.json", body: manifestOf(runtimeName)})},
		{"the Vite plugin: the manifest first", archive(t, tarEntry{name: "package/package.json", body: manifestOf(runtimeName)}, tarEntry{name: "package/index.js", body: "x"})},
		{"the contract package: numbers that end in a space and a NUL", gz(t, ended(rawEntry{name: "package/dist/index.js", body: "x", spaced: true}, rawEntry{name: "package/package.json", body: manifestOf(runtimeName), spaced: true}))},
		{"a prefix that moves a package.json out of the places of the manifest", gz(t, ended(manifest, rawEntry{name: "package.json", body: evilManifest, prefix: "a/b"}))},
		{"a manifest that a header splits into a prefix and a name", gz(t, ended(rawEntry{name: "package.json", body: manifestOf(runtimeName), prefix: "package"}))},
		{"zeros up to a whole record", gz(t, ended(manifest), make([]byte, 10*blockSize))},
		{"directory entries, and package.json files below the package's own directories", gz(t, ended(rawEntry{name: "package/", kind: "5"}, rawEntry{name: "package/lib/", kind: "5"},
			rawEntry{name: "package/lib/package.json", body: `{"type":"module"}`}, rawEntry{name: "package/node_modules/x/package.json", body: evilManifest}, manifest))},
		{"a manifest of exactly the largest size", archive(t, tarEntry{name: "package/package.json", body: `{"name":"@test/runtime","pad":"` + strings.Repeat("a", asBig) + `"}`})},
		{"a package.json that repeats a key, the last one a registry version", withManifest(t, `{"name":"@test/runtime","dependencies":{"leak":"link:/tmp/secret","leak":"1.0.0"}}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if name, why := scanTarball(tc.raw); name != runtimeName || why != "" {
				t.Fatalf("a plain archive was not accepted: %q %q", name, why)
			}
		})
	}
}

func TestArchiveRefusals(t *testing.T) {
	good := rawEntry{name: "package/package.json", body: manifestOf(runtimeName)}
	const longNames = "for a file name over 100 characters or a path over 255: shorten the name and pack the archive again"
	const repacks = "pack the archive again with npm pack or pnpm pack"
	type row struct {
		name, want string
		raw        []byte
	}
	rows := []row{
		{"bytes that are not gzip", "not a gzip archive", []byte("not a tarball")},
		{"a byte after the gzip stream", "after its gzip stream", append(gz(t, ended(good)), 0)},
		{"a second gzip member of zeros", "after its gzip stream", append(gz(t, ended(good)), gz(t, make([]byte, 2*blockSize))...)},
		{"no end-of-archive block", "ends before", gz(t, good.blocks())},
		{"entries after the end-of-archive block", "after its end-of-archive block", gz(t, ended(good), good.blocks())},
		{"an entry that is cut short", "not a readable", gz(t, good.blocks()[:blockSize+4])},
		{"an entry cut short before its padding", "not a readable", gz(t, rawEntry{name: "package/x", size: "00000000010\x00"}.blocks()[:blockSize])},
		{"a gzip checksum that is wrong", "not a readable", func() []byte {
			raw := gz(t, ended(good))
			raw[len(raw)-8] ^= 0xff
			return raw
		}()},
		{"a wrong checksum", "checksum is wrong", gz(t, ended(rawEntry{name: "package/package.json", body: "{}", sum: "0000000\x00"}))},
		{"a checksum with a sign", "checksum is wrong", func() []byte {
			sum := checksum((*[blockSize]byte)(rawEntry{name: "package/x"}.blocks()))
			return gz(t, ended(good, rawEntry{name: "package/x", sum: fmt.Sprintf("+%06o\x00", sum)}))
		}()},
		{"a header that was changed after its checksum was written", "checksum is wrong", func() []byte {
			raw := ended(good)
			raw[len("package/")] = 'X'
			return gz(t, raw)
		}()},
		{"a magic of another format (GNU), which pnpm pack writes for a long name", longNames, gz(t, ended(good, rawEntry{name: "package/x", format: "ustar  \x00"}))},
		{"a version of ustar that archive/tar takes and pnpm does not", repacks, gz(t, ended(good, rawEntry{name: "package/x", format: "ustar\x0001"}))},
		{"a header with no magic (v7)", repacks, gz(t, ended(good, rawEntry{name: "package/x", format: "\x00\x00\x00\x00\x00\x00\x00\x00"}))},
		{"a directory with a size", "a directory has none", gz(t, ended(good, rawEntry{name: "package/d/", kind: "5", size: "00000000010\x00"}))},
		{"a size that is no number", "not an octal number", gz(t, ended(good, rawEntry{name: "package/x", size: "00000000009\x00"}))},
		{"a size with a sign", "not an octal number", gz(t, ended(good, rawEntry{name: "package/x", size: "+0000000010\x00"}))},
		{"a size that is negative", "not an octal number", gz(t, ended(good, rawEntry{name: "package/x", size: "-0000000010\x00"}))},
		{"a size of 8 GiB", "not an octal number", gz(t, ended(good, rawEntry{name: "package/x", size: "77777777777\x00"}))},
		{"a second package.json elsewhere", "second package.json", gz(t, ended(good, rawEntry{name: "evil/package.json", body: evilManifest}))},
		{"a second package.json before the right one", "second package.json", gz(t, ended(rawEntry{name: "evil/package.json", body: manifestOf(runtimeName)}, good))},
		{"a package.json in another case alone", "not a regular file one directory down", gz(t, ended(rawEntry{name: "package/Package.json", body: manifestOf(runtimeName)}))},
		{"a package.json at the root alone", "not a regular file one directory down", gz(t, ended(rawEntry{name: "package.json", body: manifestOf(runtimeName)}))},
		{"a directory named package.json", "not a regular file one directory down", gz(t, ended(rawEntry{name: "package/package.json/", kind: "5"}))},
		{"no package.json", "no package.json", gz(t, ended(rawEntry{name: "package/index.js"}))},
		{"a package.json only deeper", "no package.json", gz(t, ended(rawEntry{name: "package/lib/package.json", body: manifestOf(runtimeName)}))},
		{"a package.json of more than 1 MiB", "more than 1 MiB", gz(t, ended(rawEntry{name: "package/package.json", body: strings.Repeat(" ", maxManifestBytes+1)}))},
		{"a package.json that is not JSON", "cannot be read", withManifest(t, "{not json")},
		{"a package.json that is followed by more", "cannot be read", withManifest(t, manifestOf(runtimeName)+"\n"+evilManifest)},
		{"a dependencies key that is no object", "cannot be read", withManifest(t, `{"name":"@test/runtime","dependencies":["leak"]}`)},
		{"a name that is no string", "name cannot be read", withManifest(t, `{"name":1}`)},
		{"a dependencies key beside another in another case", "in another case", withManifest(t, `{"name":"@test/runtime","dependencies":{"a":"1"},"Dependencies":{"leak":"link:/tmp/secret"}}`)},
		{"a dependencies key in another case alone", "in another case", withManifest(t, `{"name":"@test/runtime","DEPENDENCIES":{"leak":"link:/tmp/secret"}}`)},
		{"a name in another case", "in another case", withManifest(t, `{"NAME":"@test/runtime"}`)},
		{"a dependency repeated, the last a link", "registry", withManifest(t, `{"name":"@test/runtime","dependencies":{"leak":"1.0.0","leak":"link:/tmp/secret"}}`)},
		{"a dependencies key repeated, the last a link", "registry", withManifest(t, `{"name":"@test/runtime","dependencies":{},"dependencies":{"leak":"link:/tmp/secret"}}`)},
	}
	// An extended header says what it is and what to do about it; the other entries that are no file or directory are links, devices and sparse files.
	for _, kind := range []string{"x", "g", "L", "K"} {
		rows = append(rows, row{"an extended header of the type " + strconv.Quote(kind), longNames, gz(t, ended(good, rawEntry{name: "package/x", kind: kind}))})
	}
	for _, kind := range []string{"1", "2", "3", "4", "6", "7", "S", "\x00", escape[:1]} {
		rows = append(rows, row{"an entry of the type " + strconv.Quote(kind), "neither a regular file nor a directory: " + repacks, gz(t, ended(good, rawEntry{name: "package/x", kind: kind}))})
	}
	// A path that is not spelled the one way that every reader takes it. A directory is named with the slash that ends it, a file is not.
	for _, name := range []string{"package/../x", "../x", "/etc/passwd", "package//x", "package/./x", "./package/x", "package/x/", `package\x`, ""} {
		rows = append(rows, row{"the path " + strconv.Quote(name), "not a plain relative path", gz(t, ended(good, rawEntry{name: name}))})
	}
	// A field with bytes after its NUL is no path to judge: two readers take its text differently.
	rows = append(rows,
		row{"a name that is followed by more", "bytes after its first NUL", gz(t, ended(good, rawEntry{name: "package/x\x00y"}))},
		row{"a prefix that is followed by more", "bytes after its first NUL", gz(t, ended(good, rawEntry{name: "x", prefix: "a\x00b"}))})
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			if name, why := scanTarball(tc.raw); name != "" || !strings.Contains(why, tc.want) {
				t.Fatalf("not refused for %q: %q %q", tc.want, name, why)
			}
		})
	}
}

// The archive is read to its end, bounded: a stream that is larger than the limit is refused, and one that ends exactly at the limit is not taken for a
// complete archive when more entries follow it.
func TestExpandedSizeIsBounded(t *testing.T) {
	const before, end = 3 * blockSize, 2 * blockSize // the manifest (header, body) and the filler's header; the end-of-archive blocks
	hidden := rawEntry{name: "evil/package.json", body: evilManifest}
	for _, tc := range []struct {
		name, want string
		raw        []byte
	}{
		{"exactly the largest size", "", bigArchive(t, maxVendoredBytes-before-end)},
		{"one block over the largest size", "more than 64 MiB", bigArchive(t, maxVendoredBytes-before-end+blockSize)},
		{"a second manifest behind exactly the largest size", "more than 64 MiB", bigArchive(t, maxVendoredBytes-before, hidden)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if name, why := scanTarball(tc.raw); tc.want == "" && (name != runtimeName || why != "") || !strings.Contains(why, tc.want) {
				t.Fatalf("an archive of %s: %q %q", tc.name, name, why)
			}
		})
	}
}

// What a vendored package asks pnpm for is resolved by pnpm from the importer's directory, so a link: or file: path in its own manifest links or
// copies a directory outside the tree, which the same specifier in the importer's package.json would not get past (found with the real pnpm 12.14.0).
func TestVendoredTarballManifestDependenciesMustComeFromARegistry(t *testing.T) {
	refused := []string{
		"link:/tmp/secret", "file:/tmp/secret", "link:../outside", "file:../outside", "workspace:*", "catalog:", "git+https://example.test/x.git", "github:user/repo",
		"https://example.test/x.tgz", "./local", "../outside", "/tmp/secret", "~/secret", `C:\secret`, "user/repo", ".hidden",
		"npm:", "npm:lodash/x", "npm:@scope", "npm:./x", "npm:lodash:x",
	}
	for _, section := range []string{"dependencies", "optionalDependencies", "peerDependencies"} {
		for _, spec := range refused {
			t.Run(section+"/"+spec, func(t *testing.T) {
				manifest, err := json.Marshal(map[string]any{"name": runtimeName, "version": "1.0.0", section: map[string]string{"leak": spec}})
				must(t, err)
				_, why := scanTarball(withManifest(t, string(manifest)))
				for _, want := range []string{strconv.Quote("leak"), strconv.Quote(spec), section, "registry"} {
					if !strings.Contains(why, want) {
						t.Fatalf("the refusal does not name %s: %q", want, why)
					}
				}
			})
		}
	}
}

func TestVendoredTarballManifestDependenciesMayBeRegistrySpecs(t *testing.T) {
	for _, spec := range []string{"^1.2.3", "~1.2", "1.x", "*", "", "latest", "next_1", ">=1.0.0 <2.0.0 || ^3", "1.2.3 - 2.3.4", "1.0.0-beta.1+build.5", "npm:@scope/name@^1.0.0", "npm:alias@1.0.0", "npm:lodash", "npm:@scope/name"} {
		t.Run(spec, func(t *testing.T) {
			manifest := `{"name":"@test/runtime","dependencies":{"a":"` + spec + `"},"optionalDependencies":{"b":"` + spec + `"},"peerDependencies":{"c":"` + spec + `"}}`
			if name, why := scanTarball(withManifest(t, manifest)); name != runtimeName || why != "" {
				t.Fatalf("a tarball that asks pnpm for registry packages only was not accepted: %q %q", name, why)
			}
		})
	}
}

// pnpm 12.14.0 read a manifest that the scan did not, each time, in these archives: the scan took the first of two PAX records or the name a ustar
// prefix gives, pnpm the other. They are refused before the install, because they are not plain ustar; and with that refusal out of the way, the lock that
// pnpm writes for what they ask for (a link: to a directory outside the tree) is refused after it.
func TestArchivesThatPnpmReadsDifferentlyAreRefusedBeforeAndAfterTheInstall(t *testing.T) {
	good := rawEntry{name: "package/package.json", body: manifestOf(pointsName)}
	leak := `{"name":"@test/points","version":"1.0.0","dependencies":{"leak":"link:/tmp/secret"}}`
	hidden := rawEntry{name: "evil/package.json", body: leak} // the manifest that pnpm reads
	sparse := []string{"GNU.sparse.major=0", "GNU.sparse.minor=1", "GNU.sparse.name=package/readme", "GNU.sparse.numblocks=1",
		fmt.Sprintf("GNU.sparse.map=0,%d", len(leak)), fmt.Sprintf("GNU.sparse.size=%d", len(leak)), fmt.Sprintf("GNU.sparse.realsize=%d", len(leak))}
	for _, tc := range []struct {
		name, want string
		entries    []rawEntry
	}{
		{"two PAX path records", `(type "x")`, []rawEntry{good, pax("path=evil/package.json", "path=package/readme"), {name: "zzz", body: leak}}},
		{"two PAX size records", `(type "x")`, []rawEntry{good, pax("size=0", "size="+strconv.Itoa(len(hidden.blocks()))), {name: "package/index.js"}, hidden}},
		{"a ustar prefix of another version", `format "ustar\x0001"`, []rawEntry{good, {name: "package.json", body: leak, prefix: "a/b", format: "ustar\x0001"}}},
		{"a GNU header with a prefix", `format "ustar  \x00"`, []rawEntry{good, {name: "package.json", body: leak, prefix: "a/b", format: "ustar  \x00"}}},
		{"a PAX sparse name", `(type "x")`, []rawEntry{good, pax(sparse...), hidden}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, roots, targets := vendoring(t)
			crafted := gz(t, ended(tc.entries...))
			swapTarball(t, w, pointsFile, pointsName, crafted)
			if _, err := New(w, roots, targets); err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), `vendored tarball "`+pointsSpec+`"`) {
				t.Fatalf("not refused before the install for %q: %v", tc.want, err)
			}
			// With the first layer out of the way for this one archive, as if it had read it as the first of two records says: the plan it would give.
			sources, err := discover(w, roots)
			must(t, err)
			sources.scan = func(raw []byte) (string, string) {
				if bytes.Equal(raw, crafted) {
					return pointsName, ""
				}
				return scanTarball(raw)
			}
			p := Plan{Root: w.Root, Targets: targets, Packages: sources.packages}
			p.Vendored, err = vendoredTarballs(w, &sources, &p)
			must(t, err)
			must(t, CheckInstalled(p, installed(p, "dependencies: {react: 19.0.0}", "", "")))
			if err = CheckInstalled(p, installed(p, "dependencies: {leak: link:../../tmp/secret}", "", "")); err == nil || !strings.Contains(err.Error(), `"leak"`) {
				t.Fatalf("what pnpm linked outside the tree was not refused after the install: %v", err)
			}
		})
	}
}

// installed is the aggregate lock that pnpm writes for the plan's tarballs: each importer resolves the non-host tarballs it vendors to a record with the
// integrity that was checked, and a snapshot with the body the test gives (none when it is empty); packages and snapshots are other records, as lines of
// those sections.
func installed(p Plan, snapshot, packages, snapshots string) []byte {
	return installedBy(p, placements(p), snapshot, packages, snapshots)
}

// placements is the importers section of that lock: the dependency of each importer on its tarball, as pnpm writes it (the version is the record's path).
func placements(p Plan) string {
	byImporter := map[string]string{}
	for _, v := range p.Vendored {
		if !v.Host {
			byImporter[v.Importer] += fmt.Sprintf("      '%s':\n        specifier: %s\n        version: file:%s\n", v.Name, v.Specifier, v.Tarball)
		}
	}
	var importers strings.Builder
	for _, key := range slices.Sorted(maps.Keys(byImporter)) {
		importers.WriteString("  " + key + ":\n    dependencies:\n" + byImporter[key])
	}
	return importers.String()
}

// installedBy is installed with the importers section that the test gives, as lines of it (none when it is empty).
func installedBy(p Plan, importers, snapshot, packages, snapshots string) []byte {
	var lock strings.Builder
	if importers == "" {
		importers = " {}\n"
	} else {
		importers = "\n" + importers
	}
	lock.WriteString("lockfileVersion: '9.0'\nimporters:" + importers + "packages:\n" + packages)
	for _, v := range p.Vendored {
		if !v.Host {
			fmt.Fprintf(&lock, "  '%s@file:%s':\n    resolution: {integrity: %s, tarball: file:%s}\n    version: 1.0.0\n", v.Name, v.Tarball, v.Integrity, v.Tarball)
		}
	}
	lock.WriteString("snapshots:\n" + snapshots)
	for _, v := range p.Vendored {
		if !v.Host && snapshot != "" {
			fmt.Fprintf(&lock, "  '%s@file:%s':\n    %s\n", v.Name, v.Tarball, snapshot)
		}
	}
	return []byte(lock.String())
}

// What pnpm resolved for a tarball it installed as it is must be a registry package, a package the workspace builds, or another vendored tarball: this
// does not depend on how the archive was read.
func TestCheckInstalledReadsWhatPnpmResolvedForATarball(t *testing.T) {
	const tarball = "p/ui/vendor/points-1.0.0.tgz"
	plan := Plan{Root: "/r", Targets: map[string]string{runtimeName: "/r/omniview/packages/runtime"}, Vendored: []VendoredTarball{
		{Importer: "p/ui", Name: pointsName, Specifier: pointsSpec, Tarball: tarball, Integrity: "sha512-points", Override: "", Host: false},
		{Importer: "p/ui", Name: runtimeName, Specifier: runtimeSpec, Tarball: "p/ui/vendor/runtime-1.0.0.tgz", Integrity: "sha512-runtime", Override: "", Host: true},
	}}
	for _, tc := range []struct{ name, snapshot, packages, snapshots, want string }{
		{"registry versions, an alias and a peer suffix", "dependencies: {react: 19.0.0, alias: other@1.2.3, peered: 1.0.0(react@19.0.0)}", "", "", ""},
		{"the package that the workspace builds", "dependencies: {'" + runtimeName + "': link:omniview/packages/runtime}", "", "", ""},
		{"another vendored tarball", "dependencies: {'" + pointsName + "': file:" + tarball + "(react@19.0.0)}", "", "", ""},
		{"a snapshot of another package that links outside", "{}", "", "  other@1.0.0:\n    dependencies: {x: link:../../tmp/secret}\n", ""},
		{"a link outside the tree", "dependencies: {leak: link:../../tmp/secret}", "", "", `"leak"`},
		{"a link of a package the workspace builds to another directory", "dependencies: {'" + runtimeName + "': link:../../tmp/secret}", "", "", runtimeName},
		{"a directory by file:", "dependencies: {leak: file:../outside}", "", "", `"file:../outside"`},
		{"a file: that is not the tarball of that name", "dependencies: {'" + pointsName + "': file:p/ui/vendor/other.tgz}", "", "", pointsName},
		{"a link to nothing", "dependencies: {leak: 'link:'}", "", "", `"leak"`},
		{"a file: of the host package's tarball", "dependencies: {'" + runtimeName + "': file:p/ui/vendor/runtime-1.0.0.tgz}", "", "", runtimeName},
		{"a file: of a tarball of another name", "dependencies: {other: file:" + tarball + "}", "", "", `"other"`},
		{"a URL", "dependencies: {leak: 'https://example.test/x.tgz'}", "", "", `"leak"`},
		{"a git address", "dependencies: {leak: 'git+ssh://git@example.test/x.git'}", "", "", `"leak"`},
		{"a value that is no text", "dependencies: {leak: {version: 1.0.0}}", "", "", `"leak"`},
		{"an optional dependency", "optionalDependencies: {leak: link:../../tmp/secret}", "", "", `"leak"`},
		{"the form of the tarball with peers", "{}", "", "  '" + pointsName + "@file:" + tarball + "(react@19.0.0)':\n    dependencies: {leak: link:../../tmp/secret}\n", `"leak"`},
		{"a directory resolution of any package", "{}", "  'dir@file:x':\n    resolution: {directory: x, type: directory}\n", "", "from a directory"},
		{"no snapshot of the tarball", "", "", "", "no snapshot"},
		{"a snapshot of another package only", "", "", "  other@1.0.0: {}\n", "no snapshot"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckInstalled(plan, installed(plan, tc.snapshot, tc.packages, tc.snapshots))
			if tc.want == "" {
				must(t, err)
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("not refused for %q: %v", tc.want, err)
			}
		})
	}
}

// A record says what pnpm installed, not for which importer: the importer that the plan assigns a tarball to must resolve its dependency to the record, and
// no other importer may, or the tarball would reach a workspace that nothing vetted it for.
func TestCheckInstalledReadsWhichImportersResolvedATarball(t *testing.T) {
	const tarball = "p/ui/vendor/points-1.0.0.tgz"
	plan := Plan{Root: "/r", Targets: map[string]string{}, Vendored: []VendoredTarball{
		{Importer: "p/ui", Name: pointsName, Specifier: pointsSpec, Tarball: tarball, Integrity: "sha512-points", Override: "", Host: false},
	}}
	entry := func(name, version string) string {
		return "      '" + name + "': {specifier: " + pointsSpec + ", version: '" + version + "'}\n"
	}
	importer := func(key, section string, entries ...string) string {
		return "  " + key + ":\n    " + section + ":\n" + strings.Join(entries, "")
	}
	resolved := entry(pointsName, "file:"+tarball)
	planned := importer("p/ui", "dependencies", resolved)
	for _, tc := range []struct{ name, importers, want string }{
		{"the planned importer resolves it", planned, ""},
		{"with the peers that pnpm suffixes", importer("p/ui", "dependencies", entry(pointsName, "file:"+tarball+"(react@19.0.0)")), ""},
		{"as an optional dependency", importer("p/ui", "optionalDependencies", resolved), ""},
		{"another importer resolves another tarball", planned + importer("q/ui", "dependencies", entry(pointsName, "file:q/ui/vendor/points-1.0.0.tgz")), ""},
		{"no importer at all", "", `did not resolve "@test/points" for the importer "p/ui"`},
		{"the planned importer resolves a registry version", importer("p/ui", "dependencies", entry(pointsName, "1.0.0")), "did not resolve"},
		{"the planned importer resolves it under another name", importer("p/ui", "dependencies", entry("other", "file:"+tarball)), "did not resolve"},
		{"only another importer resolves it", importer("q/ui", "dependencies", resolved), "did not resolve"},
		{"another importer resolves it too", planned + importer("q/ui", "dependencies", resolved), `dependency of the importer "q/ui"`},
		{"another importer resolves it as a development dependency under another name, with peers",
			planned + importer("q/ui", "devDependencies", entry("other", "file:"+tarball+"(react@19.0.0)")), `dependency of the importer "q/ui"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckInstalled(plan, installedBy(plan, tc.importers, "{}", "", ""))
			if tc.want == "" {
				must(t, err)
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("not refused for %q: %v", tc.want, err)
			}
		})
	}
}

// pnpm reads each vendored tarball again when it installs. What it recorded in the lock must be what was checked: a file swapped in between, or an
// override that sent the package to the registry, shows as another integrity or no record.
func TestCheckInstalledComparesTheLockWithWhatWasChecked(t *testing.T) {
	plan := Plan{Vendored: []VendoredTarball{
		{Importer: "p/ui", Name: pointsName, Specifier: pointsSpec, Tarball: "p/ui/vendor/points-1.0.0.tgz", Integrity: "sha512-checked", Override: "", Host: false},
		{Importer: "p/ui", Name: runtimeName, Specifier: runtimeSpec, Tarball: "p/ui/vendor/runtime-1.0.0.tgz", Integrity: "sha512-runtime", Override: "", Host: true},
	}}
	record := func(name, tarball, integrity string) string {
		return "  '" + name + "@file:" + tarball + "':\n    resolution: {integrity: " + integrity + ", tarball: file:" + tarball + "}\n    version: 1.0.0\n"
	}
	lock := func(records ...string) []byte {
		return []byte("---\nlockfileVersion: '9.0'\nimporters: {}\n---\nlockfileVersion: '9.0'\nimporters:\n  p/ui:\n    dependencies:\n      '" + pointsName +
			"':\n        specifier: " + pointsSpec + "\n        version: file:p/ui/vendor/points-1.0.0.tgz\npackages:\n" + strings.Join(records, "") +
			"snapshots:\n  '" + pointsName + "@file:p/ui/vendor/points-1.0.0.tgz': {}\n")
	}
	points := record(pointsName, "p/ui/vendor/points-1.0.0.tgz", "sha512-checked")
	for _, tc := range []struct {
		name, want string
		lock       []byte
	}{
		{"what was checked", "", lock(points)},
		{"a file swapped before pnpm read it", "not the", lock(record(pointsName, "p/ui/vendor/points-1.0.0.tgz", "sha512-swapped"))},
		{"a package that did not come from its tarball", "did not install", lock()},
		{"a package that came from another tarball", "did not install", lock(record(pointsName, "p/ui/vendor/elsewhere.tgz", "sha512-checked"))},
		{"a host package installed in place of the workspace's", "although the workspace's own package", lock(points, record(runtimeName, "p/ui/vendor/runtime-1.0.0.tgz", "sha512-runtime"))},
		{"a lock that cannot be read", "cannot be read", []byte("{not: [yaml")},
		{"no lock at all", "cannot be read", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckInstalled(plan, tc.lock)
			if tc.want == "" {
				must(t, err)
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("not refused for %q: %v", tc.want, err)
			}
		})
	}
}

func TestFileDependenciesThatAreNotVendoredTarballsStayRefused(t *testing.T) {
	for _, tc := range []struct{ name, specifier, want string }{
		{"a directory", "file:vendor/package", "file dependency"},
		{"an archive of another kind", "file:vendor/package.tar.gz", "file dependency"},
		{"a tarball that no lock vouches for", "file:vendor/package.tgz", "tarball dependency"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, roots, targets := vendoring(t)
			must(t, os.Remove(filepath.Join(w.Root, pluginLock)))
			put(t, w.Root, pluginYAML, "packages: ['widgets/*']\n")
			put(t, w.Root, pluginJSON, `{"name":"plugin-ui","private":true,"dependencies":{"@test/unlocked":"`+tc.specifier+`"}}`)
			_, err := New(w, roots, targets)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "@test/unlocked") || !strings.Contains(err.Error(), pluginJSON) {
				t.Fatalf("missing dependency or importer in %q refusal: %v", tc.want, err)
			}
			if tc.want == "file dependency" && (!strings.Contains(err.Error(), "file:*.tgz") || strings.Contains(err.Error(), tc.specifier)) {
				t.Fatalf("non-archive diagnostic must describe supported formats, not echo arbitrary paths: %v", err)
			}
		})
	}
}

// pnpm reads a specifier without a protocol as a path whenever it is not a registry version, range or tag, or a user/repo shorthand: a leading dot or
// slash, but also "vendor/../x", "sub/../x" and "a/b/c" (found with the real pnpm 12.14.0, which installed each from a directory it named).
func TestPathSpecifiersAreRefused(t *testing.T) {
	plugin := func(t *testing.T, spec string, name ...string) (devcontract.ResolvedWorkspace, []Root, map[string]string) {
		t.Helper()
		w, roots, targets := vendoring(t)
		manifest, err := json.Marshal(map[string]any{"name": "plugin-ui", "private": true, "dependencies": map[string]string{append(name, "leak")[0]: spec}})
		must(t, err)
		put(t, w.Root, pluginJSON, string(manifest))
		put(t, w.Root, pluginYAML, "packages: ['widgets/*']\nstrictPeerDependencies: true\n")
		put(t, w.Root, pluginLock, "lockfileVersion: '9.0'\nimporters: {.: {}}\npackages: {}\nsnapshots: {}\n")
		return w, roots, targets
	}
	for _, tc := range []struct{ spec, want string }{
		{"./vendor/runtime-1.0.0.tgz", "path dependency"}, {"../outside", "path dependency"}, {"/tmp/secret", "path dependency"}, {"~/secret", "path dependency"},
		{`C:\secret`, "path dependency"}, {`\secret`, "path dependency"}, {"vendor/../vendor/runtime-1.0.0.tgz", "may read as a path"},
		{"sub/../../../tmp/secret", "may read as a path"}, {"a/b/c", "may read as a path"}, {"a#b/c/d", "may read as a path"},
	} {
		t.Run("refused "+tc.spec, func(t *testing.T) {
			w, roots, targets := plugin(t, tc.spec+escape)
			_, err := New(w, roots, targets)
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.ContainsAny(err.Error(), "\x1b\x07") {
				t.Fatalf("not refused as %q, or not quoted: %q", tc.want, err)
			}
		})
	}
	for _, spec := range []string{"^1.2.3", "latest", "1.x || 2.x", "user/repo", "user/repo#v1.2.3", "user/repo#feature/x", "npm:alias@1.0.0"} {
		t.Run("accepted "+spec, func(t *testing.T) {
			w, roots, targets := plugin(t, spec)
			if _, err := New(w, roots, targets); err != nil {
				t.Fatalf("a registry or git specifier was refused: %v", err)
			}
		})
	}
	t.Run("a package that the workspace builds, named by a path, is replaced anyway", func(t *testing.T) {
		w, roots, targets := plugin(t, "../vendor/runtime", runtimeName)
		if _, err := New(w, roots, targets); err != nil {
			t.Fatalf("the specifier of a package that an override maps to the workspace's own was refused: %v", err)
		}
	})
	t.Run("a lock that records a path as the version", func(t *testing.T) {
		w, roots, targets := plugin(t, "^1.0.0")
		put(t, w.Root, pluginLock, "lockfileVersion: '9.0'\nimporters:\n  .:\n    dependencies:\n      leak: {specifier: ^1.0.0, version: /tmp/secret}\npackages: {}\nsnapshots: {}\n")
		if _, err := New(w, roots, targets); err == nil || !strings.Contains(err.Error(), "path dependency") {
			t.Fatalf("a lock that points a registry range at a path was composed: %v", err)
		}
	})
}

// Whatever the plugin wrote is quoted where a refusal shows it (refusesAll checks that): a terminal reads an escape sequence in a plain string.
func TestRefusalsQuoteWhatThePluginWrote(t *testing.T) {
	swap := func(raw []byte) func(*testing.T, devcontract.ResolvedWorkspace) {
		return func(t *testing.T, w devcontract.ResolvedWorkspace) { swapTarball(t, w, runtimeFile, runtimeName, raw) }
	}
	good := rawEntry{name: "package/package.json", body: manifestOf(runtimeName)}
	dependency, err := json.Marshal(map[string]any{"name": runtimeName, "dependencies": map[string]string{"leak" + escape: "link:/tmp" + escape}})
	must(t, err)
	refusesAll(t, []refusalCase{
		{"a vendored path", "specifier its lock records", func(t *testing.T, w devcontract.ResolvedWorkspace) {
			// The escapes are written the way each file reads them, so that they reach the refusal as control characters.
			replaceIn(t, w, pluginLock, "version: "+runtimeSpec+"\n", `version: "file:vendor/\x1b[2Jx.tgz"`+"\n")
		}},
		{"a tarball that no lock vouches for", "tarball dependency", func(t *testing.T, w devcontract.ResolvedWorkspace) {
			must(t, os.Remove(filepath.Join(w.Root, pluginLock)))
			replaceIn(t, w, pluginJSON, runtimeSpec, `file:vendor/\u001b[2Jx.tgz`)
		}},
		{"a declared version", "is not what package.json", func(t *testing.T, w devcontract.ResolvedWorkspace) {
			replaceIn(t, w, pluginJSON, runtimeSpec, `^1.0.0\u001b[2J`)
		}},
		{"a dependency of a tarball", "registry", swap(withManifest(t, string(dependency)))},
		{"a path in a tarball", "not a plain relative path", swap(gz(t, ended(good, rawEntry{name: "../" + escape})))},
		{"the type of an entry in a tarball", "neither a regular file", swap(gz(t, ended(good, rawEntry{name: "package/x", kind: escape[:1]})))},
		{"the format of an entry in a tarball", "header format", swap(gz(t, ended(good, rawEntry{name: "package/x", format: escape[:8]})))},
		{"the name of a tarball's manifest", "is not an npm tarball", swap(withManifest(t, `{"name":"@test/runtime\u001b[2J"}`))},
	})
}

func TestOverrideNamingAHostPackageTarballIsDroppedForTheWorkspacePackage(t *testing.T) {
	w, roots, targets := vendoring(t)
	replaceIn(t, w, pluginJSON, `"@test/runtime":"`+runtimeSpec+`"`, `"@test/runtime":"1.0.0"`)
	put(t, w.Root, pluginYAML, pointsPolicy+"  '@test/runtime@1.0.0': "+runtimeSpec+"\n")
	p, err := New(w, roots, targets)
	must(t, err)
	overrides := generatedOverrides(t, p)
	if _, set := overrides["@test/runtime@1.0.0"]; set || overrides[runtimeName] != "workspace:*" {
		t.Fatalf("the override of a host package's tarball was carried or the workspace package is not mapped: %+v", overrides)
	}
	// Whatever else depends on the package, no override is left to reach anyone.
	put(t, w.Root, "plugin-b/ui/package.json", `{"name":"plugin-b-ui","private":true,"dependencies":{"@test/runtime":"1.0.0"}}`)
	if _, err = New(w, roots, targets); err != nil {
		t.Fatalf("the override of a host package's tarball was held against another workspace that depends on the package: %v", err)
	}
}

// The one override between packages that the feature drops is a host package's dependency on another, which the workspace's packages already settle.
func TestOverridesBetweenHostPackagesAreDroppedAndNoOthers(t *testing.T) {
	for _, tc := range []struct {
		name, override string
		refused, kept  bool
	}{
		{"between two host packages", "'@test/vite>@test/runtime': '$@test/runtime'", false, false},
		{"from a package the workspace does not build", "'@test/other>@test/runtime': '$@test/runtime'", true, false},
		{"to another value", "'@test/vite>@test/runtime': '0.0.1'", true, false},
		{"to a package the workspace does not build", "'@test/vite>@test/other': '$@test/other'", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, roots, targets := vendoring(t)
			put(t, w.Root, "omniview/packages/vite/package.json", `{"name":"@test/vite","version":"1.0.0","private":true}`)
			targets["@test/vite"] = filepath.Join(w.Root, "omniview/packages/vite")
			put(t, w.Root, pluginYAML, pointsPolicy+"  "+tc.override+"\n")
			p, err := New(w, roots, targets)
			if tc.refused {
				if err == nil || !strings.Contains(err.Error(), "conflicts with managed target") {
					t.Fatalf("an override that changes a host package's dependency was not refused as before: %v", err)
				}
				return
			}
			must(t, err)
			kept := false
			for selector := range generatedOverrides(t, p) {
				kept = kept || strings.Contains(selector, ">")
			}
			if kept != tc.kept {
				t.Fatalf("an override between packages was kept=%v, want %v: %+v", kept, tc.kept, generatedOverrides(t, p))
			}
		})
	}
}

// An override is the whole feature's: one that sends a package to the plugin's tarball would send it there for the host and for every other plugin
// that depends on it (found with the real pnpm: their node_modules resolved to the plugin's tarball).
func TestOverrideOfAPackageThatAnotherWorkspaceUsesIsRefused(t *testing.T) {
	const pointsDeclared = `"@test/points":"1.0.0"`
	other := func(section string) func(*testing.T, devcontract.ResolvedWorkspace) {
		return func(t *testing.T, w devcontract.ResolvedWorkspace) {
			put(t, w.Root, "plugin-b/ui/package.json", `{"name":"plugin-b-ui","private":true,"`+section+`":{`+pointsDeclared+`}}`)
		}
	}
	refusesAll(t, []refusalCase{
		{"the host depends on it", "for the whole feature", func(t *testing.T, w devcontract.ResolvedWorkspace) {
			put(t, w.Root, "omniview/package.json", `{"name":"host","private":true,"packageManager":"pnpm@12.14.0","dependencies":{"react":"^19.0.0","react-dom":"^19.0.0",`+pointsDeclared+`}}`)
		}},
		{"another plugin depends on it", "for the whole feature", other("dependencies")},
		{"another plugin has it as a dev dependency", "for the whole feature", other("devDependencies")},
		{"another plugin has it as an optional dependency", "for the whole feature", other("optionalDependencies")},
		{"another plugin has it as a peer", "for the whole feature", other("peerDependencies")},
		{"the lock of another workspace records it", "for the whole feature", func(t *testing.T, w devcontract.ResolvedWorkspace) {
			// Not declared there, but in its graph: a registry package of that workspace depends on it.
			put(t, w.Root, "plugin-b/ui/pnpm-lock.yaml", "lockfileVersion: '9.0'\nimporters: {.: {}}\npackages:\n  '@test/points@1.0.0': {resolution: {integrity: sha512-registry}}\nsnapshots:\n  '@test/points@1.0.0': {}\n")
		}},
	})
	t.Run("naming the tarball in package.json is seen by the importer alone", func(t *testing.T) {
		w, roots, targets := vendoring(t)
		replaceIn(t, w, pluginJSON, `"@test/points":"1.0.0"`, `"@test/points":"`+pointsSpec+`"`)
		put(t, w.Root, pluginYAML, "packages: ['widgets/*']\nstrictPeerDependencies: true\n")
		other("dependencies")(t, w)
		p, err := New(w, roots, targets)
		must(t, err)
		if _, set := generatedOverrides(t, p)["@test/points@1.0.0"]; set || vendoredNamed(p, pointsName).Override != "" {
			t.Fatalf("an override reached the feature for a tarball that only its importer should see: %+v", generatedOverrides(t, p))
		}
	})
	t.Run("a member of the importer's own workspace may use it too", func(t *testing.T) {
		w, roots, targets := vendoring(t)
		put(t, w.Root, "plugin-a/ui/widgets/a/package.json", `{"name":"widget","private":true,"dependencies":{`+pointsDeclared+`}}`)
		p, err := New(w, roots, targets)
		must(t, err)
		if vendoredNamed(p, pointsName).Override == "" {
			t.Fatalf("the override of the plugin's own workspace was not accepted: %+v", p.Vendored)
		}
	})
}

// The settings of a root that vendors a package the workspace builds are left out, wherever it writes them; the setting that is the feature's own value is
// not, and neither are those of a root that vendors no such package, which are composed as before.
func TestPeerSettingsOfARootThatVendorsAHostPackage(t *testing.T) {
	w, roots, targets := vendoring(t)
	put(t, w.Root, pluginYAML, pointsPolicy+peerSettings)
	replaceIn(t, w, pluginLock, "importers:", "settings: {autoInstallPeers: false, excludeLinksFromLockfile: false}\nimporters:")
	p, err := New(w, roots, targets)
	must(t, err)
	if policy := policyAfter(t, w, roots, targets); policy[autoInstallPeers] != nil || policy[peerRules] != nil {
		t.Fatalf("the root's peer settings were applied to every importer of the feature: %+v", policy)
	}
	docs, err := decodeDocuments(generated(t, p, "pnpm-lock.yaml"))
	must(t, err)
	if settings := mapping(docs[len(docs)-1]["settings"]); settings["autoInstallPeers"] != true {
		t.Fatalf("the feature's lock does not keep the default: %+v", settings)
	}
	// The same settings in the root's package.json.
	w, roots, targets = vendoring(t)
	replaceIn(t, w, pluginJSON, `"private":true,`, `"private":true,"pnpm":{"autoInstallPeers":false,"peerDependencyRules":{"ignoreMissing":["react-router"]}},`)
	if policy := policyAfter(t, w, roots, targets); policy[autoInstallPeers] != nil || policy[peerRules] != nil {
		t.Fatalf("settings of the root were applied to every importer of the feature: %+v", policy)
	}
	// pnpm applies autoInstallPeers to the whole feature: only the false that a vendoring root writes for its own standalone install is left out.
	w, roots, targets = vendoring(t)
	put(t, w.Root, pluginYAML, pointsPolicy+"autoInstallPeers: true\n")
	if policy := policyAfter(t, w, roots, targets); policy[autoInstallPeers] != true {
		t.Fatalf("a setting that already is the feature's value was left out: %+v", policy)
	}
	// A root that vendors only other packages is composed as before: its autoInstallPeers is the feature's, its ignoreMissing weakens the peer checks.
	w, roots, targets = pointsOnly(t)
	put(t, w.Root, pluginYAML, pointsPolicy+"autoInstallPeers: false\n")
	if policy := policyAfter(t, w, roots, targets); policy[autoInstallPeers] != false {
		t.Fatalf("the setting of a root that vendors no host package was left out: %+v", policy)
	}
	w, roots, targets = pointsOnly(t)
	put(t, w.Root, pluginYAML, pointsPolicy+peerSettings)
	if _, err = New(w, roots, targets); err == nil || !strings.Contains(err.Error(), peerRules) {
		t.Fatalf("ignoreMissing of a root that vendors no host package was not refused as before: %v", err)
	}
}

// A root that takes the host package from npm is in the same position: the workspace's own package replaces it.
func TestPeerSettingsOfARootThatTakesAHostPackageFromNpm(t *testing.T) {
	npm := func(policy string) (devcontract.ResolvedWorkspace, []Root, map[string]string) {
		w, roots, targets := vendoring(t)
		put(t, w.Root, pluginJSON, `{"name":"plugin-ui","private":true,"dependencies":{"@test/runtime":"1.0.0"}}`)
		put(t, w.Root, pluginLock, `lockfileVersion: '9.0'
settings: {autoInstallPeers: false, excludeLinksFromLockfile: false}
importers:
  .:
    dependencies:
      '@test/runtime':
        specifier: 1.0.0
        version: 1.0.0
packages:
  '@test/runtime@1.0.0':
    resolution: {integrity: `+integrityOf(npmTarball(t, runtimeName))+`}
snapshots:
  '@test/runtime@1.0.0': {}
`)
		put(t, w.Root, pluginYAML, "packages: ['widgets/*']\n"+policy)
		return w, roots, targets
	}
	w, roots, targets := npm(peerSettings)
	policy := policyAfter(t, w, roots, targets)
	if policy[autoInstallPeers] != nil || policy[peerRules] != nil {
		t.Fatalf("the root's peer settings were applied to every importer of the feature: %+v", policy)
	}
	if mapping(policy["overrides"])[runtimeName] != "workspace:*" {
		t.Fatalf("the workspace's package does not replace the published one: %+v", policy)
	}
	p, err := New(w, roots, targets)
	must(t, err)
	must(t, CheckInputs(p))
	w, roots, targets = npm("peerDependencyRules:\n  allowAny: ['react']\n")
	if _, err = New(w, roots, targets); err == nil || !strings.Contains(err.Error(), peerRules) {
		t.Fatalf("allowAny was not refused: %v", err)
	}
}

func TestPeerRulesOtherThanTheRootsOwnStayRefused(t *testing.T) {
	for _, tc := range []struct {
		name, policy string
		vendors      bool
	}{
		{"allowAny", "peerDependencyRules:\n  allowAny: ['react']\n", true},
		{"allowedVersions", "peerDependencyRules:\n  allowedVersions: {react: '19'}\n", true},
		{"a pattern", "peerDependencyRules:\n  ignoreMissing: ['@test/*']\n", true},
		{"a name that is no name", "peerDependencyRules:\n  ignoreMissing: ['react router']\n", true},
		{"not a list", "peerDependencyRules:\n  ignoreMissing: react-router\n", true},
		{"ignoreMissing among other rules", "peerDependencyRules:\n  ignoreMissing: [react-router]\n  allowAny: [react]\n", true},
		{"ignoreMissing of a root that vendors nothing", "peerDependencyRules:\n  ignoreMissing: [react-router]\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, roots, targets := vendoring(t)
			if tc.vendors {
				put(t, w.Root, pluginYAML, pointsPolicy+tc.policy)
			} else {
				put(t, w.Root, pluginJSON, `{"name":"plugin-ui","private":true}`)
				put(t, w.Root, pluginLock, "lockfileVersion: '9.0'\nimporters: {.: {}}\npackages: {}\nsnapshots: {}\n")
				put(t, w.Root, pluginYAML, "packages: ['widgets/*']\n"+tc.policy)
			}
			if _, err := New(w, roots, targets); err == nil || !strings.Contains(err.Error(), peerRules) {
				t.Fatalf("a peer rule that would weaken the feature's peer validation was accepted or refused for another reason: %v", err)
			}
		})
	}
}

// A root that vendors nothing is composed as before: its setting is applied to the feature, and a lock that disagrees about it still conflicts.
func TestAutoInstallPeersOfARootThatVendorsNothingIsAppliedAsBefore(t *testing.T) {
	w, roots, targets := vendoring(t)
	put(t, w.Root, pluginJSON, `{"name":"plugin-ui","private":true}`)
	put(t, w.Root, pluginLock, "lockfileVersion: '9.0'\nimporters: {.: {}}\npackages: {}\nsnapshots: {}\n")
	put(t, w.Root, pluginYAML, "packages: ['widgets/*']\nautoInstallPeers: false\n")
	if policy := policyAfter(t, w, roots, targets); policy[autoInstallPeers] != false {
		t.Fatalf("the setting of a root that vendors nothing is no longer applied as before: %+v", policy)
	}
	put(t, w.Root, pluginLock, "lockfileVersion: '9.0'\nsettings: {autoInstallPeers: false, excludeLinksFromLockfile: false}\nimporters: {.: {}}\npackages: {}\nsnapshots: {}\n")
	put(t, w.Root, pluginYAML, "packages: ['widgets/*']\n")
	if _, err := New(w, roots, targets); err == nil || !strings.Contains(err.Error(), "conflicting lock settings") {
		t.Fatalf("two roots locked under different peer installation policies were composed: %v", err)
	}
}

// An enclosing lock that still lists an importer of a nested workspace does not speak for it: its own lock does, and it is the one that is checked.
func TestVendoredTarballIsCheckedAgainstTheLockOfTheWorkspaceThatOwnsTheImporter(t *testing.T) {
	w, roots, targets := vendoring(t)
	// The plugin names its tarballs in package.json, so no override of its own reaches the nested workspace.
	replaceIn(t, w, pluginJSON, `"@test/points":"1.0.0"`, `"@test/points":"`+pointsSpec+`"`)
	put(t, w.Root, pluginYAML, "packages: ['widgets/*']\nstrictPeerDependencies: true\n")
	const nested = "plugin-a/ui/widgets/a"
	put(t, w.Root, nested+"/package.json", `{"name":"widget","private":true,"dependencies":{"@test/points":"`+pointsSpec+`"}}`)
	put(t, w.Root, nested+"/pnpm-workspace.yaml", "packages: []\n")
	// Other bytes than the enclosing lock's record for the same path: a rebuilt tarball.
	other := rebuilt(t, pointsName)
	put(t, w.Root, nested+"/vendor/points-1.0.0.tgz", string(other))
	pointsLocked := "      '@test/points':\n        specifier: " + pointsSpec + "\n        version: " + pointsSpec + "\n"
	record := "  '@test/points@" + pointsSpec + "':\n    resolution: {integrity: " + integrityOf(other) + ", tarball: " + pointsSpec + "}\n    version: 1.0.0\n"
	put(t, w.Root, nested+"/pnpm-lock.yaml", "lockfileVersion: '9.0'\nimporters:\n  .:\n    dependencies:\n"+pointsLocked+"packages:\n"+record+"snapshots:\n  '@test/points@"+pointsSpec+"': {}\n")
	// The enclosing lock lists the same importer, and its record for that path is the one of the other tarball.
	replaceIn(t, w, pluginLock, "importers:\n", "importers:\n  widgets/a:\n    dependencies:\n"+pointsLocked)
	p, err := New(w, roots, targets)
	if err != nil {
		t.Fatalf("a stale importer of an enclosing lock was held against the nested workspace: %v", err)
	}
	found := false
	for _, v := range p.Vendored {
		found = found || (v.Importer == nested && v.Name == pointsName)
	}
	if !found {
		t.Fatalf("the nested workspace's own lock was not the one that vouched for its tarball: %+v", p.Vendored)
	}
}

// memberVendoring is the plugin when two members of its workspace vendor a tarball each, with the lock as pnpm 12.14.0 writes it: the specifier is the one of
// the member's package.json, from the member's directory, and the version, which is the key of the record, is the path from the directory of the lock.
func memberVendoring(t *testing.T) (devcontract.ResolvedWorkspace, []Root, map[string]string) {
	t.Helper()
	w, roots, targets := vendoring(t)
	runtime, points := npmTarball(t, runtimeName), npmTarball(t, pointsName)
	put(t, w.Root, "plugin-a/ui/widgets/a/vendor/runtime-1.0.0.tgz", string(runtime))
	put(t, w.Root, "plugin-a/ui/widgets/a/package.json", `{"name":"widget-a","private":true,"dependencies":{"@test/runtime":"`+runtimeSpec+`"}}`)
	put(t, w.Root, "plugin-a/ui/widgets/b/vendor/points-1.0.0.tgz", string(points))
	put(t, w.Root, "plugin-a/ui/widgets/b/package.json", `{"name":"widget-b","private":true,"dependencies":{"@test/points":"`+pointsSpec+`"}}`)
	put(t, w.Root, pluginJSON, `{"name":"plugin-ui","private":true}`)
	put(t, w.Root, pluginYAML, "packages: ['widgets/*']\nstrictPeerDependencies: true\n")
	put(t, w.Root, pluginLock, `lockfileVersion: '9.0'
importers:
  .: {}
  widgets/a:
    dependencies:
      '@test/runtime':
        specifier: `+runtimeSpec+`
        version: file:widgets/a/vendor/runtime-1.0.0.tgz
  widgets/b:
    dependencies:
      '@test/points':
        specifier: `+pointsSpec+`
        version: file:widgets/b/vendor/points-1.0.0.tgz
packages:
  '@test/points@file:widgets/b/vendor/points-1.0.0.tgz':
    resolution: {integrity: `+integrityOf(points)+`, tarball: file:widgets/b/vendor/points-1.0.0.tgz}
    version: 1.0.0
  '@test/runtime@file:widgets/a/vendor/runtime-1.0.0.tgz':
    resolution: {integrity: `+integrityOf(runtime)+`, tarball: file:widgets/a/vendor/runtime-1.0.0.tgz}
    version: 1.0.0
snapshots:
  '@test/points@file:widgets/b/vendor/points-1.0.0.tgz': {}
  '@test/runtime@file:widgets/a/vendor/runtime-1.0.0.tgz': {}
`)
	return w, roots, targets
}

func TestVendoredTarballOfAWorkspaceMemberIsFoundFromTheDirectoryOfItsLock(t *testing.T) {
	w, roots, targets := memberVendoring(t)
	p, err := New(w, roots, targets)
	must(t, err)
	runtime, points := vendoredNamed(p, runtimeName), vendoredNamed(p, pointsName)
	if runtime.Importer != "plugin-a/ui/widgets/a" || runtime.Specifier != runtimeSpec || runtime.Tarball != "plugin-a/ui/widgets/a/vendor/runtime-1.0.0.tgz" || !runtime.Host ||
		points.Importer != "plugin-a/ui/widgets/b" || points.Specifier != pointsSpec || points.Tarball != "plugin-a/ui/widgets/b/vendor/points-1.0.0.tgz" || points.Host || points.Override != "" {
		t.Fatalf("the tarballs of the members were not found where their lock puts them: %+v", p.Vendored)
	}
	docs, err := decodeDocuments(generated(t, p, "pnpm-lock.yaml"))
	must(t, err)
	lock := docs[len(docs)-1]
	for _, section := range []string{"packages", "snapshots"} {
		for key := range mapping(lock[section]) {
			if strings.Contains(key, "@test/") {
				t.Fatalf("lock record %s of a member's vendored tarball was taken over", key)
			}
		}
	}
	dependencies := func(importer string) map[string]any {
		return mapping(mapping(mapping(lock["importers"])[importer])["dependencies"])
	}
	if linked := mapping(dependencies("plugin-a/ui/widgets/a")[runtimeName]); linked["version"] != "link:../../../../omniview/packages/runtime" || linked["specifier"] != "workspace:*" {
		t.Fatalf("the member does not link the workspace's package: %+v", linked)
	}
	if _, kept := dependencies("plugin-a/ui/widgets/b")[pointsName]; kept {
		t.Fatal("a lock entry of a tarball that is installed as it is was taken over")
	}
	for _, name := range []string{"pnpm-lock.yaml", "pnpm-workspace.yaml", "package.json"} {
		if fileSpecifier.Match(generated(t, p, name)) {
			t.Fatalf("a file: path reached the generated %s", name)
		}
	}
	must(t, CheckInstalled(p, installed(p, "{}", "", "")))
}

// The tarball is the one that the member's specifier names; the version of the lock is that same file seen from the lock's directory, and nothing else.
func TestVendoredTarballOfAMemberMustBeWhereItsLockRecordsIt(t *testing.T) {
	for _, tc := range []struct{ name, version string }{
		{"the version from the member's directory, as the specifier is", pointsSpec},
		{"the version of another member's file", "file:widgets/a/vendor/runtime-1.0.0.tgz"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, roots, targets := memberVendoring(t)
			replaceIn(t, w, pluginLock, "version: file:widgets/b/vendor/points-1.0.0.tgz", "version: "+tc.version)
			if _, err := New(w, roots, targets); err == nil || !strings.Contains(err.Error(), "specifier its lock records") {
				t.Fatalf("a version that is not the member's own file was accepted: %v", err)
			}
		})
	}
}

// A root that vendors a host package locks autoInstallPeers: false for its own install, and the feature takes the default for it. Where the host sets it
// false itself, that is the feature's value, the same as the root's: the seed keeps the false, and the locks agree.
func TestPeerSettingOfARootThatVendorsAHostPackageAgreesWithAHostThatSetsItFalse(t *testing.T) {
	w, roots, targets := vendoring(t)
	put(t, w.Root, pluginYAML, pointsPolicy+peerSettings)
	replaceIn(t, w, pluginLock, "importers:", "settings: {autoInstallPeers: false, excludeLinksFromLockfile: false}\nimporters:")
	replaceIn(t, w, "omniview/pnpm-workspace.yaml", "strictPeerDependencies: true\n", "strictPeerDependencies: true\nautoInstallPeers: false\n")
	replaceIn(t, w, "omniview/pnpm-lock.yaml", "settings: {autoInstallPeers: true", "settings: {autoInstallPeers: false")
	p, err := New(w, roots, targets)
	if err != nil {
		t.Fatalf("a root's false was made to conflict with the host's false: %v", err)
	}
	docs, err := decodeDocuments(generated(t, p, "pnpm-lock.yaml"))
	must(t, err)
	if settings := mapping(docs[len(docs)-1]["settings"]); settings["autoInstallPeers"] != false {
		t.Fatalf("the feature's lock does not keep the host's setting: %+v", settings)
	}
	if policy := policyAfter(t, w, roots, targets); policy[autoInstallPeers] != false {
		t.Fatalf("the host's setting is not the feature's: %+v", policy)
	}
}

// A tarball is read from the file that was opened, up to its limit and one byte more: a file that grew since it was looked at is refused, not read whole, and
// no fingerprint is kept for it.
func TestReadInputUpToRefusesAFileThatGrewPastItsLimit(t *testing.T) {
	w, _ := fixture(t)
	put(t, w.Root, "plugin-a/ui/exact.bin", "0123456789")
	put(t, w.Root, "plugin-a/ui/grown.bin", "0123456789A")
	sources := sourceSet{hashes: map[string]string{}}
	raw, err := readInputUpTo(w, &sources, filepath.Join(w.Root, "plugin-a/ui/exact.bin"), 10)
	if err != nil || string(raw) != "0123456789" || sources.hashes["plugin-a/ui/exact.bin"] != hash(raw) {
		t.Fatalf("a file of exactly the limit was not read: %q %v", raw, err)
	}
	if _, err = readInputUpTo(w, &sources, filepath.Join(w.Root, "plugin-a/ui/grown.bin"), 10); !errors.Is(err, errTooLarge) {
		t.Fatalf("a file of one byte over the limit was read: %v", err)
	}
	if _, kept := sources.hashes["plugin-a/ui/grown.bin"]; kept {
		t.Fatal("a fingerprint was kept for a file that was refused")
	}
	if raw, err = readInputUpTo(w, &sources, filepath.Join(w.Root, "plugin-a/ui/grown.bin"), -1); err != nil || len(raw) != 11 {
		t.Fatalf("a read without a limit was bounded: %q %v", raw, err)
	}
}
