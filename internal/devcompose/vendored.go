package devcompose

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

const (
	// maxVendoredBytes bounds a vendored tarball and what it expands to. The largest package vendored today is about half a megabyte.
	maxVendoredBytes = 64 << 20
	maxManifestBytes = 1 << 20

	manifestFile        = "package.json"
	workspaceFile       = "pnpm-workspace.yaml"
	fileProtocol        = "file:"
	linkProtocol        = "link:"
	autoInstallPeers    = "autoInstallPeers"
	peerRules           = "peerDependencyRules"
	lockPackages        = "packages"
	lockSnapshots       = "snapshots"
	lockSettings        = "settings"
	sectionDependencies = "dependencies"
	sectionDevelopment  = "devDependencies"
	sectionOptional     = "optionalDependencies"
	sectionPeers        = "peerDependencies"
)

// What pnpm installs for an importer: the dependencies it declares.
func dependencySections() []string {
	return []string{sectionDependencies, sectionDevelopment, sectionOptional}
}

// A vendored path is plain: no segment can mean anything to pnpm but a name ("~" is the home directory in a file: specifier).
var vendoredSegment = regexp.MustCompile(`^[A-Za-z0-9._@+-]+$`)

// What pnpm fetches from a registry: a version, a range or a tag, or an npm: alias of one (a version is optional in an alias: "npm:lodash" is the latest, found
// with the real pnpm 12.14.0). It has no ':' (but the alias's), '/', '\' or leading '.', so pnpm cannot read it as a path, a URL or a git address.
var registrySpec = regexp.MustCompile(`^(?:npm:(?:@[A-Za-z0-9._~-]+/)?[A-Za-z0-9~][A-Za-z0-9._~-]*(?:@|$))?(?:[A-Za-z0-9^~<>=*|+ -][A-Za-z0-9._^~<>=*|+ -]*)?$`)

// A GitHub shorthand ("user/repo", "user/repo#branch"): pnpm clones it, and reads a specifier with a separator that is not one as a path.
var gitShorthand = regexp.MustCompile(`^[^:@%/\s.\\-][^:@%/\s\\]*/[^:@\s/%\\]+(?:#.*)?$`)

// A specifier pnpm reads as a path whatever follows: "./x", "../x", "/x", "~/x", "\x", "C:\x".
var pathSpecifier = regexp.MustCompile(`^(?:[.]|~/|/|[\\]|[A-Za-z]:)`)

var packageName = regexp.MustCompile(`^(?:@[A-Za-z0-9._~-]+/)?[A-Za-z0-9~][A-Za-z0-9._~-]*$`)

// VendoredTarball is a dependency that a selected importer carries as a tarball inside its own tree (`file:vendor/x.tgz`, written in its
// package.json or in an override of its pnpm-workspace.yaml) and that its own lock vouches for. The composition accepted it: the file is a
// regular file below the importer, it is named for the dependency, its sha512 is the integrity the lock records, and everything it asks pnpm to
// fetch comes from a registry.
type VendoredTarball struct {
	// Importer is the importer's directory, relative to the feature root.
	Importer string `json:"importer"`
	Name     string `json:"name"`
	// Specifier is how the importer's lock records it: file: and a path relative to the importer.
	Specifier string `json:"specifier"`
	// Tarball is the file, relative to the feature root.
	Tarball string `json:"tarball"`
	// Integrity is the sha512 that was checked, spelled as a lock spells it: what the installer records for the file must be this.
	Integrity string `json:"integrity"`
	// Override is the selector of the importer's pnpm-workspace.yaml override that names the tarball; empty when package.json does.
	Override string `json:"override,omitempty"`
	// Host marks a package the workspace builds from selected source: its own package replaces the tarball. Any other tarball is installed as it is.
	Host bool `json:"host,omitempty"`
}

func (p Plan) vendoredBy(dir, name string) *VendoredTarball {
	importer := relative(p.Root, dir)
	for i := range p.Vendored {
		if p.Vendored[i].Importer == importer && p.Vendored[i].Name == name {
			return &p.Vendored[i]
		}
	}
	return nil
}

// publishedHostRoots returns the importers (relative to the feature root) that take a package the workspace builds from source as a published version.
func publishedHostRoots(plan Plan, manifests map[string]map[string]any) map[string]bool {
	roots := map[string]bool{}
	for dir, manifest := range manifests {
		for name := range plan.Targets {
			if spec := declaredSpecifier(manifest, name); spec != "" && registrySpec.MatchString(spec) {
				roots[relative(plan.Root, dir)] = true
			}
		}
	}
	return roots
}

// replacesHost reports whether the importer at dir (relative to the feature root) has its own copy, vendored or published, of a package that the
// workspace builds from source and puts in its place.
func (s sourceSet) replacesHost(dir string) bool {
	return s.publishedHost[dir] || slices.ContainsFunc(s.vendored, func(v VendoredTarball) bool { return v.Importer == dir && v.Host })
}

// A root with its own copy of host packages sets autoInstallPeers: false and lists the runtime's unused peers (the old UI library, the router) as missing
// on purpose, so that its own standalone install stays quiet about that runtime. The feature installs those packages from the workspace
// instead, so for that root the two settings have nothing left to do, and they are not carried into the feature: pnpm applies them to every
// importer, and autoInstallPeers: false changes the host's own tree (a host package can lose the peers that are installed for it).
// Any other shape (allowAny, allowedVersions, a pattern, another value) goes to the policy checks, which refuse it as before.
func (s sourceSet) settledByWorkspace(dir, key string, value any) bool {
	if !s.replacesHost(dir) {
		return false
	}
	switch key {
	case autoInstallPeers:
		return value == false
	case peerRules:
		rules := mapping(value)
		return len(rules) == 1 && exactPackageNames(rules["ignoreMissing"])
	}
	return false
}

func exactPackageNames(value any) bool {
	list, isList := value.([]any)
	if !isList {
		return false
	}
	for _, entry := range list {
		if name, isName := entry.(string); !isName || !packageName.MatchString(name) {
			return false
		}
	}
	return true
}

// sameTarball compares two file: specifiers by the path they name ("./vendor/x.tgz" is "vendor/x.tgz").
func sameTarball(a, b string) bool {
	left, ok := strings.CutPrefix(a, fileProtocol)
	right, other := strings.CutPrefix(b, fileProtocol)
	return ok && other && path.Clean(left) == path.Clean(right)
}

// vendoredRelative returns the path of a file: specifier below its importer, or why it cannot be one.
func vendoredRelative(specifier string) (string, bool) {
	rel, ok := strings.CutPrefix(specifier, fileProtocol)
	if !ok || !strings.HasSuffix(rel, ".tgz") {
		return "", false
	}
	for _, segment := range strings.Split(rel, "/") {
		if segment == ".." || !vendoredSegment.MatchString(segment) {
			return "", false
		}
	}
	return path.Clean(rel), true
}

// A ustar archive is a run of 512-byte blocks: a header, the file's bytes padded to a whole block, and zero blocks at its end. These are where the fields
// of the header that this reader looks at lie (POSIX.1-1988).
const (
	blockSize           = 512
	nameEnd             = 100
	sizeAt, sizeEnd     = 124, 136
	sumAt, sumEnd       = 148, 156
	typeAt              = 156
	magicAt, magicEnd   = 257, 265
	prefixAt, prefixEnd = 345, 500
	plainUstar          = "ustar\x0000" // the magic and the version of the headers that npm pack writes
	gnuUstar            = "ustar  \x00" // GNU tar's, which pnpm pack writes for a file name over 100 characters or a path over 255
	extendedTypes       = "xgLK"        // the headers that carry a PAX record or a GNU long name or link for the entry after them
	unreadable          = "is not a readable npm tarball"
	shorten             = "shorten the name and pack the archive again with npm pack or pnpm pack"
	repack              = "pack the archive again with npm pack or pnpm pack, which write plain files and directories"
)

// member is what a header says about an entry: its path (a directory's without the slash that ends it), whether it is a directory, and its size.
type member struct {
	path string
	dir  bool
	size int64
}

// scanTarball reads a vendored tarball and returns the name that its package.json gives it, or what is wrong with it.
//
// The archive must be the plain form that npm pack and pnpm pack write: one gzip member around a ustar archive of regular files and directories, with one
// package.json. pnpm and archive/tar read the other forms (PAX and GNU headers, sparse files, links, a ustar prefix of another version) differently from one
// another, and each difference is a way to show this scan one package.json and pnpm another (found with the real pnpm 12.14.0: two PAX path records, two PAX
// size records, a ustar prefix with another version, a GNU header with a prefix and a PAX sparse name each made pnpm read a manifest that was not the one that
// was scanned). So those forms are refused instead of read, and what pnpm resolved is checked again after the install (CheckInstalled).
func scanTarball(raw []byte) (string, string) {
	source := bytes.NewReader(raw)
	zr, zipErr := gzip.NewReader(source)
	if zipErr != nil {
		return "", "is not a gzip archive"
	}
	defer zr.Close()
	zr.Multistream(false)
	// One byte more than the limit: a stream that reaches it has more than the limit in it.
	stream := &io.LimitedReader{R: zr, N: maxVendoredBytes + 1}
	name, why := readArchive(stream)
	switch {
	case stream.N <= 0:
		return "", "expands to more than 64 MiB"
	case why == "" && source.Len() != 0:
		return "", "has bytes after its gzip stream"
	}
	return name, why
}

// readArchive walks the entries up to the end-of-archive block, takes the name from the one package.json, and checks that nothing but zeros follows.
func readArchive(stream io.Reader) (string, string) {
	var block [blockSize]byte
	name, manifests := "", 0
	for {
		m, end, why := nextHeader(stream, &block)
		switch {
		case why != "":
			return "", why
		case end:
			return endOfArchive(stream, &block, name, manifests)
		case !manifestEntry(m.path):
			why = skip(stream, m.size+padding(m.size))
		default:
			manifests++
			name, why = readManifestEntry(stream, m, manifests)
		}
		if why != "" {
			return "", why
		}
	}
}

// nextHeader reads the next block and says what it is: the end of the archive (a zero block), or the header of an entry, or what is wrong with it.
func nextHeader(stream io.Reader, block *[blockSize]byte) (*member, bool, string) {
	if _, readErr := io.ReadFull(stream, block[:]); readErr != nil {
		return nil, false, "ends before its end-of-archive block"
	}
	if *block == [blockSize]byte{} {
		return nil, true, ""
	}
	m, why := readHeader(block)
	return m, false, why
}

// readHeader checks a header against plain ustar and returns the entry it describes, or what is wrong with it, in words that say what to do. The magic is
// compared with its version because archive/tar takes any version for ustar, while pnpm reads the name prefix of a version 00 header only (found with the
// real pnpm). An extended header is looked for before the magic, since pnpm pack writes its long-name header in GNU's format.
func readHeader(block *[blockSize]byte) (*member, string) {
	if stated, ok := octal(block[sumAt:sumEnd]); !ok || stated != checksum(block) {
		return nil, "has an entry whose header is corrupt (its checksum is wrong)"
	}
	kind, format := block[typeAt], string(block[magicAt:magicEnd])
	switch {
	case strings.IndexByte(extendedTypes, kind) >= 0:
		return nil, fmt.Sprintf("has an extended header (type %q), which packers write for a file name over 100 characters or a path over 255: %s", string(kind), shorten)
	case format == gnuUstar:
		return nil, fmt.Sprintf("has an entry in the header format %q (GNU tar's), which pnpm pack writes for a file name over 100 characters or a path over 255: %s", format, shorten)
	case format != plainUstar:
		return nil, fmt.Sprintf("has an entry in the header format %q, not plain ustar (%q): %s", format, plainUstar, repack)
	case kind != tar.TypeReg && kind != tar.TypeDir:
		return nil, fmt.Sprintf("has an entry of the type %q, which is neither a regular file nor a directory: %s", string(kind), repack)
	}
	path, clean := entryPath(block)
	size, sized := octal(block[sizeAt:sizeEnd])
	dir := kind == tar.TypeDir
	if dir {
		path = strings.TrimSuffix(path, "/")
	}
	switch {
	case !clean:
		return nil, fmt.Sprintf("has an entry whose name or prefix has bytes after its first NUL (%q), which two readers take differently: %s", path, repack)
	case !plainPath(path):
		return nil, fmt.Sprintf("has an entry with the path %q, which is not a plain relative path (no '.', '..', empty or backslash segment, not absolute)", path)
	case !sized || size > maxVendoredBytes || dir && size != 0:
		return nil, fmt.Sprintf("has an entry %q with a size that is not an octal number of at most 64 MiB (a directory has none)", path)
	}
	return &member{path: path, dir: dir, size: size}, ""
}

// entryPath is the path a header gives: the prefix, a slash and the name. clean is whether each field holds its text and then only NULs, which a reader
// that stops at the first NUL and one that does not take differently.
func entryPath(block *[blockSize]byte) (string, bool) {
	name, nameClean := cString(block[:nameEnd])
	prefix, prefixClean := cString(block[prefixAt:prefixEnd])
	if prefix != "" {
		name = prefix + "/" + name
	}
	return name, nameClean && prefixClean
}

func cString(field []byte) (string, bool) {
	text, rest, _ := bytes.Cut(field, []byte{0})
	return string(text), len(bytes.Trim(rest, "\x00")) == 0
}

// octal reads a numeric field: octal digits, then the NULs or spaces that fill it. A sign, a leading space or any other character makes no number.
func octal(field []byte) (int64, bool) {
	digits := strings.TrimRight(string(field), "\x00 ")
	n, parseErr := strconv.ParseInt(digits, 8, 64)
	return n, parseErr == nil && digits[0] != '+' && digits[0] != '-'
}

// checksum is the sum of the header's bytes with its checksum field read as spaces.
func checksum(block *[blockSize]byte) int64 {
	var sum int64
	for i, c := range block {
		if i >= sumAt && i < sumEnd {
			c = ' '
		}
		sum += int64(c)
	}
	return sum
}

// plainPath is whether a path is spelled the one way every reader takes it: no empty, "." or ".." segment and no backslash (an absolute path has an
// empty first segment).
func plainPath(path string) bool {
	if strings.Contains(path, `\`) {
		return false
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

// manifestEntry is whether pnpm could take an entry for the package's manifest: a package.json (spelled in any case: a file system may not tell two
// spellings apart) at the root of the archive or one directory down.
func manifestEntry(name string) bool {
	segments := strings.Split(name, "/")
	return len(segments) <= 2 && strings.EqualFold(segments[len(segments)-1], manifestFile)
}

func padding(size int64) int64 { return (blockSize - size%blockSize) % blockSize }

// skip passes over n bytes of the stream.
func skip(stream io.Reader, n int64) string {
	if _, copyErr := io.CopyN(io.Discard, stream, n); copyErr != nil {
		return unreadable
	}
	return ""
}

// endOfArchive checks the package.json that was found and that nothing but zeros follows the end-of-archive block: entries after it are none to a reader
// that stops there, and entries to one that goes on.
func endOfArchive(stream io.Reader, block *[blockSize]byte, name string, manifests int) (string, string) {
	if manifests == 0 {
		return "", "has no package.json one directory down, where npm writes it"
	}
	for {
		n, readErr := stream.Read(block[:])
		if bytes.Count(block[:n], []byte{0}) != n {
			return "", "has data after its end-of-archive block"
		}
		if errors.Is(readErr, io.EOF) {
			return name, ""
		}
		if readErr != nil {
			return "", unreadable
		}
	}
}

func readManifestEntry(stream io.Reader, m *member, count int) (string, string) {
	segments := strings.Split(m.path, "/")
	switch {
	case count > 1:
		return "", fmt.Sprintf("has a second package.json entry (%q)", m.path)
	case m.dir || len(segments) != 2 || segments[1] != manifestFile:
		return "", fmt.Sprintf("has a package.json entry (%q) that is not a regular file one directory down, where npm writes it", m.path)
	case m.size > maxManifestBytes:
		return "", "has a package.json of more than 1 MiB"
	}
	data := make([]byte, m.size+padding(m.size))
	if _, readErr := io.ReadFull(stream, data); readErr != nil {
		return "", unreadable
	}
	return readTarballManifest(data[:m.size])
}

// readTarballManifest reads the fields of a package.json that pnpm reads, spelled the way pnpm reads them: a key is exact, and the last of two equal keys wins
// (found with the real pnpm 12.14.0: a Dependencies beside a dependencies was read, a DEPENDENCIES alone was not, and a link: in the last of two equal
// keys was followed). encoding/json would match a key in any case and merge the two maps, so the fields are read from the raw keys; a field spelled
// in another case is refused, since a reader that folds the case would read what this one does not.
func readTarballManifest(data []byte) (string, string) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return "", "has a package.json that cannot be read"
	}
	known := []string{"name", sectionDependencies, sectionOptional, sectionPeers}
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		for _, field := range known {
			if key != field && strings.EqualFold(key, field) {
				return "", fmt.Sprintf("has a package.json that spells %q in another case (%q): pnpm reads the exact key", field, key)
			}
		}
	}
	var name string
	if raw, present := fields["name"]; present && json.Unmarshal(raw, &name) != nil {
		return "", "has a package.json whose name cannot be read"
	}
	for _, group := range known[1:] {
		if why := vetDependencies(group, fields[group]); why != "" {
			return "", why
		}
	}
	return name, ""
}

// vetDependencies refuses what a vendored package asks pnpm for that is not a registry package.
func vetDependencies(group string, raw json.RawMessage) string {
	var specifiers map[string]string
	if raw != nil && json.Unmarshal(raw, &specifiers) != nil {
		return fmt.Sprintf("has a package.json whose %s cannot be read", group)
	}
	for _, dependency := range slices.Sorted(maps.Keys(specifiers)) {
		if !registrySpec.MatchString(specifiers[dependency]) {
			return fmt.Sprintf("asks pnpm for its %s %q as %q, which is not a registry version, range, tag or npm: alias; pnpm would resolve it from the importer's directory, "+
				"outside the rules for the importer's own package.json", group, dependency, specifiers[dependency])
		}
	}
	return ""
}

// vendoredTarballs finds the tarballs that selected importers vendor and refuses every one it cannot vouch for. It reads each tarball once,
// puts its fingerprint with the other inputs (so that CheckInputs and the installer see an edit of it) and marks the lock records that the
// aggregate must not take over: the lock holds paths relative to the importer, which mean nothing at the feature root, and pnpm resolves the
// tarball again from the importer's own specifier.
func vendoredTarballs(w devcontract.ResolvedWorkspace, s *sourceSet, plan *Plan) ([]VendoredTarball, error) {
	var found []VendoredTarball
	nearest := nearestLocks(plan, *s)
	for _, lockPath := range s.locks {
		fromLock, lockErr := vendoredOfLock(w, s, plan, lockPath, nearest)
		if lockErr != nil {
			return nil, lockErr
		}
		found = append(found, fromLock...)
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].Importer != found[j].Importer {
			return found[i].Importer < found[j].Importer
		}
		return found[i].Name < found[j].Name
	})
	for _, v := range found {
		if scopeErr := checkOverrideScope(w, s, plan, v); scopeErr != nil {
			return nil, scopeErr
		}
	}
	return found, nil
}

// vendoredOfLock checks the importers that the lock speaks for: a lock of an enclosing workspace that still lists an importer of a nested one does not.
func vendoredOfLock(w devcontract.ResolvedWorkspace, s *sourceSet, plan *Plan, lockPath string, nearest map[string]string) ([]VendoredTarball, error) {
	docs, docsErr := s.lockDocuments(w, lockPath)
	if docsErr != nil || len(docs) == 0 {
		return nil, docsErr
	}
	doc := docs[len(docs)-1]
	importers := mapping(doc["importers"])
	var found []VendoredTarball
	for _, key := range slices.Sorted(maps.Keys(importers)) {
		dir := filepath.Join(filepath.Dir(lockPath), filepath.FromSlash(key))
		manifest, selected := s.manifests[dir]
		if filepath.IsAbs(key) || !within(filepath.Dir(lockPath), dir) || !selected || nearest[dir] != lockPath {
			continue
		}
		inImporter, importerErr := vendoredOfImporter(w, s, plan, doc, filepath.Dir(lockPath), dir, mapping(importers[key]), manifest)
		if importerErr != nil {
			return nil, importerErr
		}
		found = append(found, inImporter...)
	}
	if len(found) != 0 {
		s.dropped[lockPath] = vendoredRecords(doc, found, filepath.Dir(lockPath), plan.Root)
	}
	return found, nil
}

func vendoredOfImporter(w devcontract.ResolvedWorkspace, s *sourceSet, plan *Plan, doc map[string]any, lockDir, dir string, importer, manifest map[string]any) ([]VendoredTarball, error) {
	var found []VendoredTarball
	for _, section := range dependencySections() {
		dependencies := mapping(importer[section])
		for _, name := range slices.Sorted(maps.Keys(dependencies)) {
			entry := mapping(dependencies[name])
			// A lock entry that package.json no longer declares is not vouched for: pnpm would drop it, and the lock's file: records keep being refused.
			if version, _ := entry["version"].(string); !strings.HasPrefix(version, fileProtocol) || declaredSpecifier(manifest, name) == "" {
				continue
			}
			v, tarballErr := vendoredTarball(w, s, plan, doc, lockDir, dir, name, entry, manifest)
			if tarballErr != nil {
				return nil, tarballErr
			}
			found = append(found, *v)
		}
	}
	return found, nil
}

// vendoredRecords lists the keys of the lock's packages and snapshots that belong to the tarballs: "name@file:path" and its peer-suffixed forms, where the path is
// the tarball's from the directory of the lock (the lock's directory is not the importer's for a member of its workspace).
func vendoredRecords(doc map[string]any, found []VendoredTarball, lockDir, root string) map[string]bool {
	keys := map[string]bool{}
	for _, section := range []string{lockPackages, lockSnapshots} {
		for key := range mapping(doc[section]) {
			for _, v := range found {
				if isRecordOf(key, v.Name+"@"+fileProtocol+relative(lockDir, filepath.Join(root, v.Tarball))) {
					keys[key] = true
				}
			}
		}
	}
	return keys
}

// isRecordOf is whether a lock key is the record of the package at base ("name@file:path"), or one of its forms with peers ("name@file:path(peer@1.0.0)").
func isRecordOf(key, base string) bool {
	return key == base || strings.HasPrefix(key, base+"(")
}

// seedDocument is a source lock as the seed takes it over: without the records of the tarballs that its importers vendor (the aggregate installs
// them from their own files), and, for a root whose copy of a host package is replaced where the feature does not set autoInstallPeers false itself,
// with the default for it (settledByWorkspace).
func seedDocument(doc map[string]any, dropped map[string]bool, settled bool) map[string]any {
	settings := mapping(doc[lockSettings])
	reopened := settled && settings[autoInstallPeers] == false
	if len(dropped) == 0 && !reopened {
		return doc
	}
	seed := maps.Clone(doc)
	if len(dropped) != 0 {
		for _, section := range []string{lockPackages, lockSnapshots} {
			seed[section] = withoutRecords(mapping(doc[section]), dropped)
		}
	}
	if reopened {
		kept := maps.Clone(settings)
		kept[autoInstallPeers] = true
		seed[lockSettings] = kept
	}
	return seed
}

// withoutRecords copies a section of a lock without the given keys.
func withoutRecords(records map[string]any, keys map[string]bool) map[string]any {
	kept := make(map[string]any, len(records))
	for key, record := range records {
		if !keys[key] {
			kept[key] = record
		}
	}
	return kept
}

func declaredSpecifier(manifest map[string]any, name string) string {
	for _, section := range dependencySections() {
		if value, ok := mapping(manifest[section])[name].(string); ok {
			return value
		}
	}
	return ""
}

// vendoredTarball checks one importer dependency whose lock pins a file: version and that package.json declares. The lock spells the dependency twice: the
// specifier as package.json does, from the importer's directory, and the version, which is the key of the package's record, from the directory of the lock. They
// are one path for the importer at the lock's root and two for a member of its workspace ("file:vendor/x.tgz" and "file:widgets/a/vendor/x.tgz": found with the
// real pnpm 12.14.0), so the tarball is taken from the specifier, and the version must be that same file seen from the lock's directory.
func vendoredTarball(w devcontract.ResolvedWorkspace, s *sourceSet, plan *Plan, doc map[string]any, lockDir, dir, name string, entry, manifest map[string]any) (*VendoredTarball, error) {
	declared := declaredSpecifier(manifest, name)
	source := relative(w.Root, filepath.Join(dir, manifestFile))
	specifier, _ := entry["specifier"].(string)
	version, _ := entry["version"].(string)
	record, _, _ := strings.Cut(version, "(")
	unusable := func(why string) error {
		return refusal("vendored tarball %q of %q in %q %s; a vendored tarball must be a regular file inside the importer's own directory (no symlink, no '..', no absolute path), "+
			"be the plain archive that npm pack and pnpm pack write (ustar, regular files and directories only: re-pack it if it is anything else), name its package, "+
			"carry the sha512 that the importer's pnpm-lock.yaml records, and ask pnpm for registry packages only", specifier, name, source, why)
	}
	rel, plain := vendoredRelative(specifier)
	if !plain {
		return nil, unusable("is not a plain relative path to a .tgz file")
	}
	file := filepath.Join(dir, filepath.FromSlash(rel))
	if !sameTarball(record, fileProtocol+relative(lockDir, file)) {
		return nil, unusable(fmt.Sprintf("is not the specifier its lock records for the dependency (its version is %q)", record))
	}
	raw, readErr := readTarball(w, s, file, unusable)
	if readErr != nil {
		return nil, readErr
	}
	got, why := s.scan(raw)
	if why != "" {
		return nil, unusable(why)
	}
	if got != name {
		return nil, unusable(fmt.Sprintf("is not an npm tarball of %q (its package.json names %q)", name, got))
	}
	integrity := lockIntegrity(raw)
	if why = lockMismatch(doc, name, record, integrity); why != "" {
		return nil, unusable(why)
	}
	v := VendoredTarball{Importer: relative(plan.Root, dir), Name: name, Specifier: specifier, Tarball: relative(plan.Root, file), Integrity: integrity, Override: "", Host: false}
	_, v.Host = plan.Targets[name]
	if !sameTarball(declared, specifier) {
		// package.json names a registry version; an override of the importer's own pnpm-workspace.yaml is what makes it this tarball.
		v.Override = overrideFor(mapping(s.configs[dir]["overrides"]), name, declared, specifier)
		if v.Override == "" {
			return nil, unusable(fmt.Sprintf("is not what package.json (%q) or an override of its pnpm-workspace.yaml says", declared))
		}
	}
	return &v, nil
}

// readTarball reads a tarball as an input of the composition, with the guards that every read of it has: a regular file with no symlink in or above
// it, outside repository metadata and output, and of a bounded size, which is judged on the bytes that are read (a file may grow after it was looked at).
// unusable words what is wrong with the file.
func readTarball(w devcontract.ResolvedWorkspace, s *sourceSet, file string, unusable func(string) error) ([]byte, error) {
	info, statErr := os.Lstat(file)
	switch {
	case statErr != nil:
		return nil, unusable("is missing")
	case info.Mode()&os.ModeSymlink != 0 || exactPath(file) != nil:
		return nil, unusable("is a symlink or lies behind one")
	case !info.Mode().IsRegular():
		return nil, unusable("is not a regular file")
	}
	if _, repoErr := repository(w, file); repoErr != nil {
		return nil, unusable("lies in repository metadata or in an output directory (.git, .local, node_modules)")
	}
	raw, readErr := readInputUpTo(w, s, file, maxVendoredBytes)
	if errors.Is(readErr, errTooLarge) {
		return nil, unusable("is larger than a vendored tarball may be")
	}
	return raw, readErr
}

// lockIntegrity is the sha512 of a file as a lock spells it.
func lockIntegrity(raw []byte) string {
	sum := sha512.Sum512(raw)
	return "sha512-" + base64.StdEncoding.EncodeToString(sum[:])
}

// lockMismatch says how the file differs from what the lock records for it, or returns "".
func lockMismatch(doc map[string]any, name, specifier, integrity string) string {
	resolution := mapping(mapping(mapping(doc[lockPackages])[name+"@"+specifier])["resolution"])
	if locked, _ := resolution["integrity"].(string); locked != integrity {
		return "does not match the integrity its lock records"
	}
	if tarball, named := resolution["tarball"].(string); named && !sameTarball(tarball, specifier) {
		return "is not the tarball its lock record names"
	}
	return ""
}

// overrideFor finds the override of an importer's pnpm-workspace.yaml that turns the declared version of a dependency into the tarball.
func overrideFor(overrides map[string]any, name, declared, specifier string) string {
	for _, selector := range slices.Sorted(maps.Keys(overrides)) {
		text, _ := overrides[selector].(string)
		if (selector == name || selector == name+"@"+declared) && sameTarball(text, specifier) {
			return selector
		}
	}
	return ""
}

// ownerOf is the directory of the workspace that owns a selected package: the nearest pnpm-workspace.yaml above it, else the selected root it lies in.
func ownerOf(s sourceSet, dir string) string {
	owner := workspaceOwner(dir, s.configs)
	if owner == "" {
		for _, root := range s.roots {
			if within(root.Path, dir) && len(root.Path) > len(owner) {
				owner = root.Path
			}
		}
	}
	return owner
}

// checkOverrideScope refuses an override that sends a package to a tarball when another workspace of the feature uses that package too: an
// override is the whole feature's, so it would replace the package there as well. Naming the tarball in the importer's own package.json is what
// only that importer sees.
func checkOverrideScope(w devcontract.ResolvedWorkspace, s *sourceSet, plan *Plan, v VendoredTarball) error {
	if v.Override == "" || v.Host {
		return nil
	}
	importer := filepath.Join(plan.Root, filepath.FromSlash(v.Importer))
	other, scopeErr := usedElsewhere(w, s, ownerOf(*s, importer), v.Name)
	if scopeErr != nil || other == "" {
		return scopeErr
	}
	return refusal("the override %q in %q sends %q to a tarball for the whole feature, and %q uses that package too; name the tarball in the importer's own package.json (%q) "+
		"so that only the importer sees it", v.Override, relative(w.Root, filepath.Join(importer, workspaceFile)), v.Name, other, v.Specifier)
}

// usedElsewhere names a place outside the workspace at owner that depends on a package, in a manifest or in the packages its lock records.
func usedElsewhere(w devcontract.ResolvedWorkspace, s *sourceSet, owner, name string) (string, error) {
	if place := declaredElsewhere(w, s, owner, name); place != "" {
		return place, nil
	}
	return lockedElsewhere(w, s, owner, name)
}

func declaredElsewhere(w devcontract.ResolvedWorkspace, s *sourceSet, owner, name string) string {
	for _, dir := range slices.Sorted(maps.Keys(s.manifests)) {
		if ownerOf(*s, dir) == owner {
			continue
		}
		for _, section := range append(dependencySections(), sectionPeers) {
			if _, declared := mapping(s.manifests[dir][section])[name]; declared {
				return relative(w.Root, filepath.Join(dir, manifestFile))
			}
		}
	}
	return ""
}

func lockedElsewhere(w devcontract.ResolvedWorkspace, s *sourceSet, owner, name string) (string, error) {
	for _, lockPath := range s.locks {
		if filepath.Dir(lockPath) == owner {
			continue
		}
		docs, docsErr := s.lockDocuments(w, lockPath)
		if docsErr != nil {
			return "", docsErr
		}
		if len(docs) == 0 {
			continue
		}
		for _, key := range slices.Sorted(maps.Keys(mapping(docs[len(docs)-1][lockPackages]))) {
			if lockedName(key) == name {
				return relative(w.Root, lockPath), nil
			}
		}
	}
	return "", nil
}

// lockedName is the package name in the key of a lock's packages ("@scope/name@1.2.3", "name@file:x.tgz").
func lockedName(key string) string {
	if key == "" {
		return ""
	}
	if at := strings.Index(key[1:], "@"); at >= 0 {
		return key[:at+1]
	}
	return ""
}

// takeVendoredOverrides separates from one pnpm-workspace.yaml's overrides the entries that name an accepted vendored tarball. The generated
// root resolves a file: override from the feature root, not from the importer, so the entry is returned with its path from there. What is
// not an accepted tarball stays in the first result, where the policy checks refuse it as before.
func takeVendoredOverrides(w devcontract.ResolvedWorkspace, vendored []VendoredTarball, dir string, overrides any) (any, map[string]any) {
	entries := mapping(overrides)
	if entries == nil {
		return overrides, nil
	}
	remaining := make(map[string]any, len(entries))
	var taken map[string]any
	for selector, value := range entries {
		remaining[selector] = value
		if text, _ := value.(string); !strings.HasPrefix(text, fileProtocol) {
			continue
		}
		for _, v := range vendored {
			if v.Importer != relative(w.Root, dir) || v.Override != selector {
				continue
			}
			delete(remaining, selector)
			// A host package's tarball is replaced by the workspace's own package for the whole feature (every target is mapped to workspace:*):
			// its override is dropped. Any other tarball is installed as it is, from the path the feature root sees.
			if !v.Host {
				if taken == nil {
					taken = map[string]any{}
				}
				taken[selector] = fileProtocol + v.Tarball
			}
		}
	}
	return remaining, taken
}

// dropHostPairs removes the overrides that point one host package's dependency on another host package at the importer's own copy
// ("@omniviewdev/vite-plugin>@omniviewdev/runtime": "$@omniviewdev/runtime"): both are the workspace's packages, and every target is mapped
// to workspace:* for the whole feature, so nothing is left for such an override to do.
func dropHostPairs(overrides map[string]any, targets map[string]string) {
	for selector, value := range overrides {
		parent, child, pair := strings.Cut(selector, ">")
		_, hostParent := targets[parent]
		_, hostChild := targets[child]
		if pair && hostParent && hostChild && value == "$"+child {
			delete(overrides, selector)
		}
	}
}

// CheckInstalled compares what pnpm wrote in the aggregate lock with what the composition checked. pnpm reads each vendored tarball again, so a file
// that changed after it was checked shows as a record with another integrity (or none); a host package's tarball must have no record at all, because
// the workspace's own package is what the importer links. The importer that the plan assigns a tarball to must resolve it, and no other importer may
// (checkPlaced). What pnpm resolved for a tarball that it installed as it is must be a registry package, a package the workspace builds or another
// vendored tarball (checkResolved): that does not depend on how the archive was read.
func CheckInstalled(p Plan, lock []byte) error {
	docs, decodeErr := decodeDocuments(lock)
	if decodeErr != nil || len(docs) == 0 {
		return refusal("the installed lock cannot be read to check the vendored tarballs")
	}
	doc := docs[len(docs)-1]
	records := mapping(doc[lockPackages])
	for _, v := range p.Vendored {
		record, installed := records[v.Name+"@"+fileProtocol+v.Tarball]
		integrity, _ := mapping(mapping(record)["resolution"])["integrity"].(string)
		switch {
		case v.Host && installed:
			return refusal("pnpm installed the vendored tarball %q of %q, although the workspace's own package replaces it", v.Tarball, v.Name)
		case !v.Host && !installed:
			return refusal("pnpm did not install %q from its vendored tarball %q", v.Name, v.Tarball)
		case !v.Host && integrity != v.Integrity:
			return refusal("pnpm installed the vendored tarball %q of %q with the integrity %q, not the %q that was checked", v.Tarball, v.Name, integrity, v.Integrity)
		}
	}
	if placedErr := checkPlaced(p, doc); placedErr != nil {
		return placedErr
	}
	return checkResolved(p, doc)
}

// checkPlaced confirms where pnpm put each tarball it installed as it is. A package record says what was installed, not for whom: the importer that the plan
// assigns the tarball to must resolve its dependency to that record, and no other importer may, or the tarball would reach a workspace that the rules did not
// vet it for (an override is the whole feature's) and the importer that was vetted could be running something else.
func checkPlaced(p Plan, doc map[string]any) error {
	importers := mapping(doc["importers"])
	for _, v := range p.Vendored {
		if v.Host {
			continue
		}
		record := fileProtocol + v.Tarball
		if !resolvesTo(mapping(importers[v.Importer]), record, v.Name) {
			return refusal("pnpm did not resolve %q for the importer %q to the vendored tarball %q that was checked; the install is not adopted", v.Name, v.Importer, v.Tarball)
		}
		for _, key := range slices.Sorted(maps.Keys(importers)) {
			if key != v.Importer && resolvesTo(mapping(importers[key]), record, "") {
				return refusal("pnpm resolved a dependency of the importer %q to the vendored tarball %q of the importer %q; the install is not adopted", key, v.Tarball, v.Importer)
			}
		}
	}
	return nil
}

// resolvesTo is whether a dependency of the importer (the one named, or any when name is empty) resolved to the package record at record, in any section.
func resolvesTo(importer map[string]any, record, name string) bool {
	for _, section := range dependencySections() {
		dependencies := mapping(importer[section])
		for _, dependency := range slices.Sorted(maps.Keys(dependencies)) {
			version, _ := mapping(dependencies[dependency])["version"].(string)
			if resolved, _, _ := strings.Cut(version, "("); resolved == record && (name == "" || dependency == name) {
				return true
			}
		}
	}
	return false
}

// checkResolved reads what pnpm resolved for the tarballs it installed as they are. What they ask for that is no registry package, no package the workspace
// builds and no other vendored tarball (a link: or file: path, a URL, a directory) reaches outside the tree, whatever the archive said to the scan. The
// oracle must have something to read: a tarball that pnpm installed has a snapshot, so a lock with none for it is refused, not passed.
func checkResolved(p Plan, doc map[string]any) error {
	snapshots := mapping(doc[lockSnapshots])
	for _, v := range p.Vendored {
		if v.Host {
			continue
		}
		keys := snapshotKeys(snapshots, v.Name+"@"+fileProtocol+v.Tarball)
		if len(keys) == 0 {
			return refusal("pnpm wrote no snapshot for the vendored tarball %q of %q, so what it resolved for it cannot be read; the install is not adopted", v.Tarball, v.Name)
		}
		for _, key := range keys {
			if dependency, value := unplanned(p, mapping(snapshots[key])); dependency != "" {
				return refusal("pnpm resolved the dependency %q of the vendored tarball %q as %q, which is no registry package and no package the workspace builds; "+
					"the install is not adopted (re-pack the tarball with npm pack or pnpm pack)", dependency, v.Tarball, value)
			}
		}
	}
	packages := mapping(doc[lockPackages])
	for _, key := range slices.Sorted(maps.Keys(packages)) {
		if _, directory := mapping(mapping(packages[key])["resolution"])["directory"]; directory {
			return refusal("pnpm installed %q from a directory, which no vendored tarball may ask for; the install is not adopted", key)
		}
	}
	return nil
}

// snapshotKeys lists the keys of the snapshots of the package at base: its own and its forms with peers.
func snapshotKeys(snapshots map[string]any, base string) []string {
	var keys []string
	for _, key := range slices.Sorted(maps.Keys(snapshots)) {
		if isRecordOf(key, base) {
			keys = append(keys, key)
		}
	}
	return keys
}

// unplanned finds the first dependency of a snapshot that pnpm resolved to something outside the rules.
func unplanned(p Plan, snapshot map[string]any) (string, string) {
	for _, group := range []string{sectionDependencies, sectionOptional} {
		resolved := mapping(snapshot[group])
		for _, dependency := range slices.Sorted(maps.Keys(resolved)) {
			if text, isText := resolved[dependency].(string); !isText || !resolvable(p, dependency, text) {
				return dependency, fmt.Sprint(resolved[dependency])
			}
		}
	}
	return "", ""
}

// resolvable is whether a tarball may depend on what pnpm recorded for it: a registry version (it has no ':', so it is no path, URL or link), the directory
// the plan builds under that name, or another vendored tarball of the plan. A peer suffix is not part of what was resolved.
func resolvable(p Plan, dependency, value string) bool {
	resolved, _, _ := strings.Cut(value, "(")
	if directory, linked := strings.CutPrefix(resolved, linkProtocol); linked {
		target, built := p.Targets[dependency]
		return built && directory == relative(p.Root, target)
	}
	if tarball, vendored := strings.CutPrefix(resolved, fileProtocol); vendored {
		return slices.ContainsFunc(p.Vendored, func(v VendoredTarball) bool { return !v.Host && v.Name == dependency && v.Tarball == tarball })
	}
	return !strings.Contains(resolved, ":")
}
