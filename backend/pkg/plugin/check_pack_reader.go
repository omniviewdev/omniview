package plugin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// Every check of a plugin judges every object of every connection the plugin has, and each can hold findings. A plugin
// may declare config.MaxCheckPacks packs of check.MaxChecksPerPack checks, which are 2,048 of them.
const maxChecksPerPlugin = 2 * check.MaxChecksPerPack

// What is kept of a plugin's check packs besides its checks: why some were not loaded, and the documents that explain
// the others.
const (
	maxCheckRefusals     = 100
	maxRefusalNameBytes  = 128
	maxRefusalBytes      = 256
	maxCheckDocBytes     = 64 << 10
	maxCheckDocsBytes    = 1 << 20
	checkPackDecodeWords = "the file is not a valid check pack"
)

// CheckRefusal is a check of a plugin, or a whole pack of it, that was not loaded.
type CheckRefusal struct {
	// Check is the id of the check, or its position when its id is not well formed. It is empty for a whole pack.
	Check string
	// Field is the field of the check, or the file of a pack that is refused whole.
	Field   string
	Message string
}

// CheckPackReport is what loading a plugin's check packs left besides the checks. It is read, never written to.
type CheckPackReport struct {
	Refusals []CheckRefusal
	// Docs is the Markdown that explains a check, by check id. A check whose document could not be read, or does not
	// fit the bounds, has none.
	Docs map[string]string
	// Steps is the Markdown of each manual fix, by check id and fix id, read within the same bounds as Docs.
	Steps map[string]map[string]string
}

func (r *CheckPackReport) refuse(check, field, message string) {
	if len(r.Refusals) < maxCheckRefusals {
		r.Refusals = append(r.Refusals, CheckRefusal{
			Check: refusalText(check, maxRefusalNameBytes), Field: refusalText(field, maxRefusalNameBytes),
			Message: refusalText(message, maxRefusalBytes),
		})
	}
}

// refusalText is boundedText with no format characters either, which reorder or hide what is drawn around them.
func refusalText(text string, limit int) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, boundedText(text, limit))
}

// boundedText is text of a plugin as it is kept: of at most limit bytes, whole runes, with no control characters but
// line breaks and tabs.
func boundedText(text string, limit int) string {
	if len(text) > limit {
		text = strings.ToValidUTF8(text[:limit], "")
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, text)
}

// checkDocs reads the documents of the checks of one plugin, each once.
type checkDocs struct {
	bundle *os.Root
	read   map[string]string // by path: empty for one that could not be kept
	used   int
}

// add keeps the document that explains each check of the pack in the report.
func (d *checkDocs) add(pack check.Pack, report *CheckPackReport) {
	for i := range pack.Checks {
		c := &pack.Checks[i]
		if c.Docs == "" || report.Docs[c.ID] != "" {
			continue
		}
		text := d.of(c.Docs)
		if text == "" {
			continue
		}
		if report.Docs == nil {
			report.Docs = make(map[string]string)
		}
		report.Docs[c.ID] = text
	}
}

// addSteps keeps the steps of the manual fixes of the pack's checks in the report. They take what the documents of all
// checks leave of the bound, so it is called once those are read.
func (d *checkDocs) addSteps(pack check.Pack, report *CheckPackReport) {
	for i := range pack.Checks {
		c := &pack.Checks[i]
		for j := range c.Fixes {
			fix := &c.Fixes[j]
			if fix.Steps == "" || report.Steps[c.ID][fix.ID] != "" {
				continue
			}
			text := d.of(fix.Steps)
			if text == "" {
				continue
			}
			if report.Steps == nil {
				report.Steps = make(map[string]map[string]string)
			}
			if report.Steps[c.ID] == nil {
				report.Steps[c.ID] = make(map[string]string)
			}
			report.Steps[c.ID][fix.ID] = text
		}
	}
}

func (d *checkDocs) of(file string) string {
	if text, read := d.read[file]; read {
		return text
	}
	left := min(maxCheckDocsBytes-d.used, maxCheckDocBytes)
	if left == 0 || !config.ValidCheckPackPath(file) || !strings.HasSuffix(file, ".md") {
		return ""
	}
	text := ""
	if data, err := readRegularFile(d.bundle, filepath.FromSlash(file), int64(left)); err == nil && utf8.Valid(data) {
		d.used += len(data)
		text = boundedText(string(data), len(data))
	}
	if d.read == nil {
		d.read = make(map[string]string)
	}
	d.read[file] = text
	return text
}

// checkPackDecodeError is why a file is not a pack in the words of the decoder, which may quote the file.
type checkPackDecodeError struct{ err error }

func (e checkPackDecodeError) Error() string { return e.err.Error() }
func (e checkPackDecodeError) Unwrap() error { return e.err }

// parseCheckPack reads one declared file from the pinned plugin bundle. A plugin
// can target another provider, but can never supply a user check. Engine.LoadPacks
// is the sole admission and compilation step: without a body need it refuses body
// reads in every expression, including evidence and message placeholders, and it
// refuses every binding.
func parseCheckPack(pluginID string, bundle *os.Root, file string) (check.Pack, error) {
	if !config.ValidCheckPackPath(file) {
		return check.Pack{}, errors.New("invalid check pack path")
	}
	data, err := readRegularFile(bundle, filepath.FromSlash(file), check.MaxPackBytes)
	if errors.Is(err, errExtensionTooLarge) {
		return check.Pack{}, fmt.Errorf("a check pack is at most %d bytes", check.MaxPackBytes)
	}
	if err != nil {
		return check.Pack{}, errors.New("the check pack could not be read")
	}
	pack, err := check.DecodePack(data)
	if err != nil {
		return check.Pack{}, checkPackDecodeError{err: err}
	}
	if pack.Schema != check.PackSchema {
		return check.Pack{}, fmt.Errorf("the check pack schema must be %s", check.PackSchema)
	}
	if len(pack.Checks) == 0 || len(pack.Checks) > check.MaxChecksPerPack {
		return check.Pack{}, fmt.Errorf("a pack must contain between 1 and %d checks", check.MaxChecksPerPack)
	}
	for i := range pack.Checks {
		c := &pack.Checks[i]
		owner, name, _ := strings.Cut(c.ID, "/")
		if owner == "" || owner == "user" || owner != pluginID || name == "" || strings.Contains(name, "/") {
			return check.Pack{}, fmt.Errorf("check %d must have an id of the form <plugin>/<name> owned by the declaring plugin", i+1)
		}
	}
	return pack, nil
}
