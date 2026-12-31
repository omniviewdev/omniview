package plugin

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/mod/semver"
	"gopkg.in/yaml.v3"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/devsdk"
	"github.com/omniviewdev/omniview/internal/themepack"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/contract"
)

// A plugin.yaml with a key this host does not know is not thereby of a later Omniview: a release up to 0.36 read any
// key, typos too. It is called newer only with proof: its min_ide_version, or a contract.json of this very manifest
// that needs a newer app or was packed with a newer SDK (whose packager refuses a key that it does not know).

// plainKey is a key that a refusal repeats: it is the plugin's text.
var plainKey = regexp.MustCompile(`^[A-Za-z0-9_.\[\]-]{1,64}$`)

// minimumForm is a min_ide_version that neededHost reads.
var minimumForm = regexp.MustCompile(`^\d{1,6}\.\d{1,6}\.\d{1,6}$`)

// refusedLine finds the line in the manifest loader's refusal.
var refusedLine = regexp.MustCompile(`line \d+`)

// A min_ide_version that this release is older than needs no other proof, and is read before the manifest loader is
// asked: a later app may name a capability or a form that no loader here takes.

// unknownKeys is what a plugin.yaml that the loader refuses still says: the release that it needs, or, of an otherwise
// readable one, the keys that this host does not know. Nothing for any other fault, a key of an earlier format included.
type unknownKeys struct {
	meta config.PluginMeta
	// lacks are the keys that can be repeated, maxLacks at most, and more the number of the rest.
	lacks []plugintypes.Lack
	more  int
	// needed is the release that min_ide_version names, where this one is older.
	needed *plugintypes.HostVersion
}

func unknownKeysOf(raw []byte) (unknownKeys, bool) {
	var found, none unknownKeys
	var typed struct {
		ID      string `yaml:"id"`
		Name    string `yaml:"name"`
		Minimum string `yaml:"min_ide_version"`
	}
	if yaml.Unmarshal(raw, &typed) == nil && minimumForm.MatchString(typed.Minimum) {
		if found.needed = neededHost(typed.Minimum); found.needed != nil {
			// Nothing has validated this manifest: only an id that a plugin may have is repeated.
			if found.meta.Name = typed.Name; checkPluginID(typed.ID) == nil {
				found.meta.ID = typed.ID
			}
			return found, true
		}
	}
	ignored, err := found.meta.LoadRunning(bytes.NewReader(raw))
	if err != nil {
		return none, false
	}
	for _, path := range ignored {
		top, _, _ := strings.Cut(path, ".")
		if _, retired := config.RetiredKey(top); retired {
			return none, false
		}
		switch {
		case path == "min_ide_version":
		case !plainKey.MatchString(path) || len(found.lacks) == maxLacks:
			found.more++
		default:
			found.lacks = append(found.lacks, plugintypes.Lack{Surface: "plugin.yaml", Item: "key:" + path, Needs: 0, Has: 0})
		}
	}
	return found, len(found.lacks) != 0 || found.more != 0
}

// laterManifest is the refusal of the start of an installed plugin whose plugin.yaml cannot be read because it is of a
// later Omniview, or has keys that this host does not know: nil for any other.
func (pr *pluginRecords) laterManifest(id string) *plugintypes.IncompatibleError {
	root, err := pr.openPluginBundleRoot(id, "", false)
	if err != nil {
		return nil
	}
	defer root.Close()
	raw, err := themepack.ReadManifest(root)
	if err != nil {
		return nil
	}
	found, ok := unknownKeysOf(raw)
	if !ok {
		return nil
	}
	if found.needed != nil {
		return newerHostNeeded(found.needed)
	}
	fit := contract.FitMissing
	if pr.packedForLater(id, found.meta, raw) {
		fit = contract.FitTooNew
	}
	return unfitRefusal(&plugintypes.Unfit{Fit: string(fit), Lacks: found.lacks, More: found.more}, "")
}

// packedForLater says that the contract.json beside this manifest is its own and shows a later Omniview.
func (pr *pluginRecords) packedForLater(id string, meta config.PluginMeta, manifest []byte) bool {
	document, err := pr.readPackaged(id, archiveFactsFile, contract.MaxIndexBytes)
	if err != nil || document == nil {
		return false
	}
	facts, err := contract.ParseFacts(document)
	sum := sha256.Sum256(manifest)
	if err != nil || facts.Plugin.ID != meta.ID || facts.Plugin.Version != meta.Version ||
		facts.ManifestDigest != "sha256:"+hex.EncodeToString(sum[:]) {
		return false
	}
	if facts.Built != nil && semver.IsValid(facts.Built.SDK) && semver.Compare(facts.Built.SDK, devsdk.FloorVersion) > 0 {
		return true
	}
	unfit, _ := unfitPackage(&meta, document, manifest)
	return unfit != nil && unfit.Fit == string(contract.FitTooNew)
}

// unknownKeyError is the fault of a manifest that has a key this host does not know, with the first such key.
type unknownKeyError struct {
	cause error
	key   string
}

func (e *unknownKeyError) Error() string { return e.cause.Error() }

func (e *unknownKeyError) Unwrap() error { return e.cause }

// sentence is what a person is told, with the line where the refusal names one.
func (e *unknownKeyError) sentence() string {
	at := ""
	if line := refusedLine.FindString(e.cause.Error()); line != "" {
		at = " " + line
	}
	return fmt.Sprintf("plugin.yaml%s has %q, which this Omniview does not know.", at, e.key)
}
