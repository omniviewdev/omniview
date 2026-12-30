package updater

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"

	wails "github.com/wailsapp/wails/v3/pkg/updater"
)

const (
	maxChanges       = 100
	maxSubjectLength = 200
)

// Change is one commit listed by the signed manifest.
type Change struct {
	SHA     string `json:"sha"`
	Subject string `json:"subject"`
}

// ReleaseDetails is what the signed manifest says about a release beyond what Wails carries.
type ReleaseDetails struct {
	GitSHA     string
	ReleaseURL string
	// InstallerURL is the signed installer artifact for the platform (darwin dmg, windows setup), "" when none.
	InstallerURL string
	// Changes is newest first; invalid entries are dropped and the list is capped at 100.
	Changes []Change
}

// ReleaseDetailsKey is the wails.Release.Metadata key holding a ReleaseDetails value.
const ReleaseDetailsKey = "details"

// Details returns the details of a release, or the zero value when it has none.
func Details(r *wails.Release) ReleaseDetails {
	if r == nil {
		var none ReleaseDetails
		return none
	}
	details, _ := r.Metadata[ReleaseDetailsKey].(ReleaseDetails)
	return details
}

// ChangesSince returns the changes newer than the commit. The second result is
// false when the commit is not in the list, in which case all changes are returned.
func ChangesSince(changes []Change, commit string) ([]Change, bool) {
	for i, change := range changes {
		if change.SHA == commit {
			return changes[:i], true
		}
	}
	return changes, false
}

// CompareURL returns the GitHub comparison of two commits, or "" unless both are
// full lowercase hashes and differ.
func CompareURL(from, to string) string {
	if !validSHA(from) || !validSHA(to) || from == to {
		return ""
	}
	return "https://github.com/omniviewdev/omniview/compare/" + from + "..." + to
}

func validSHA(s string) bool {
	return len(s) == 40 && strings.Trim(s, "0123456789abcdef") == ""
}

// parseChanges never fails: the list is optional, so a malformed value or entry
// must not block the update that carries it.
func parseChanges(data json.RawMessage) []Change {
	var entries []json.RawMessage
	if json.Unmarshal(data, &entries) != nil {
		return nil
	}
	var changes []Change
	for _, entry := range entries {
		var change Change
		if json.Unmarshal(entry, &change) != nil || !validSHA(change.SHA) || !validSubject(change.Subject) {
			continue
		}
		if changes = append(changes, change); len(changes) == maxChanges {
			break
		}
	}
	return changes
}

func validSubject(s string) bool {
	return s != "" && utf8.RuneCountInString(s) <= maxSubjectLength && strings.IndexFunc(s, unicode.IsControl) < 0
}
