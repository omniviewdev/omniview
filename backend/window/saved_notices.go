package window

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
)

// The notices of a window are texts of plugins and of the systems they reach. The host keeps the members of [savedNotice] and no others, and takes
// the credentials that it can tell out of their texts. The slots of a window are opaque to the service but for these.
const (
	// noticesSlot is the slot that holds the notices of a window, and noticesAsidePrefix begins the name of a slot with a text of it that the window could not use.
	noticesSlot        = "notices"
	noticesAsidePrefix = "notices.invalid."
	noticesVersion     = 1
	// leastWordValue is the shortest value that is hidden after a name that is also a plain word. "kubeconfig: no such file" is a sentence.
	leastWordValue = 16
	ellipsis       = "…"
)

// savedNoticesPattern finds the notices in the text of a session file, whole or cut.
var savedNoticesPattern = regexp.MustCompile(`"(notices(?:\.invalid\.[^"\\]*)?)"\s*:\s*"(?:[^"\\]|\\.)*"?`)

// savedNotices is the slot as the window writes it (ui-next/shell/core/notices/persist.ts). A record that does not fit is dropped alone.
type savedNotices struct {
	Version int                        `json:"version"`
	Records []json.RawMessage          `json:"records"`
	Muted   map[string]json.RawMessage `json:"muted"`
}

type savedNotice struct {
	ID         string         `json:"id"`
	Kind       string         `json:"kind"`
	Source     string         `json:"source"`
	Initiator  string         `json:"initiator"`
	Severity   string         `json:"severity"`
	State      string         `json:"state"`
	Title      string         `json:"title"`
	DoneTitle  string         `json:"doneTitle"`
	Detail     string         `json:"detail"`
	Target     *noticeTarget  `json:"target,omitempty"`
	Fields     []noticeField  `json:"fields"`
	Actions    []noticeAction `json:"actions"`
	Count      float64        `json:"count"`
	Fold       string         `json:"fold"`
	Attempt    float64        `json:"attempt"`
	CreatedAt  float64        `json:"createdAt"`
	StartedAt  *float64       `json:"startedAt,omitempty"`
	FinishedAt *float64       `json:"finishedAt,omitempty"`
	UpdatedAt  float64        `json:"updatedAt"`
	Read       bool           `json:"read"`
	Raised     string         `json:"raised,omitempty"`
}

type noticeTarget struct {
	Label   string       `json:"label"`
	Kind    string       `json:"kind"`
	Route   *noticeRoute `json:"route,omitempty"`
	Removed bool         `json:"removed,omitempty"`
}

type noticeField struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Unit  string `json:"unit,omitempty"`
}

type noticeAction struct {
	ID       string       `json:"id"`
	Kind     string       `json:"kind"`
	Label    string       `json:"label"`
	Route    *noticeRoute `json:"route,omitempty"`
	Primary  bool         `json:"primary,omitempty"`
	Danger   bool         `json:"danger,omitempty"`
	Icon     string       `json:"icon,omitempty"`
	Disabled string       `json:"disabled,omitempty"`
	Builtin  string       `json:"builtin,omitempty"`
	// Reveal and Command are what a producer gives, in any shape. They are read to drop the button and never kept.
	Reveal  json.RawMessage `json:"reveal,omitempty"`
	Command json.RawMessage `json:"command,omitempty"`
}

// noticeRoute is a page that a saved button opens. Params has the parameters that keptRoute knows, and is written also when it is empty.
type noticeRoute struct {
	Plugin       string            `json:"plugin"`
	Contribution string            `json:"contribution"`
	Params       map[string]string `json:"params"`
}

// keptRoute says whether a button may open a page again after a restart: only a page of the host that needs no parameter. One that needs some is
// added here with the names of those that are an id.
func keptRoute(route *noticeRoute) bool {
	return route.Plugin == "host" && route.Contribution == "data-sources" && len(route.Params) == 0
}

// keptState is the state of a slot as the host keeps it. It is false when the state cannot be cleaned.
func keptState(slot, state string) (string, bool) {
	switch {
	case slot == noticesSlot:
		return cleanNotices(state)
	case strings.HasPrefix(slot, noticesAsidePrefix):
		return cleanAside(state), true
	default:
		return state, true
	}
}

// keptStates cleans the slots of one window in place, and says whether that changed any.
func keptStates(states map[string]string) bool {
	changed := false
	for slot, state := range states {
		kept, ok := keptState(slot, state)
		if !ok {
			delete(states, slot)
			changed = true
		} else if kept != state {
			states[slot] = kept
			changed = true
		}
	}
	return changed
}

// cleanNotices is a document of notices as the host keeps it. It is false for a text that is no such document, or one of another version.
func cleanNotices(text string) (string, bool) {
	var saved savedNotices
	if json.Unmarshal([]byte(text), &saved) != nil || saved.Version != noticesVersion {
		return "", false
	}
	records := make([]savedNotice, 0, len(saved.Records))
	for _, raw := range saved.Records {
		var notice savedNotice
		if json.Unmarshal(raw, &notice) == nil {
			notice.clean()
			records = append(records, notice)
		}
	}
	muted := map[string]float64{}
	for source, raw := range saved.Muted {
		var until float64
		if json.Unmarshal(raw, &until) == nil && agentout.Redact(source) == source {
			muted[source] = until
		}
	}
	out, err := encodeState(struct {
		Version int                `json:"version"`
		Records []savedNotice      `json:"records"`
		Muted   map[string]float64 `json:"muted"`
	}{Version: noticesVersion, Records: records, Muted: muted})
	return out, err == nil
}

// cleanAside keeps when and why the window put a text aside, and not the text: it is what could not be read, so it cannot be cleaned.
func cleanAside(state string) string {
	var quoted string
	var record struct {
		Version int     `json:"version"`
		At      float64 `json:"at"`
		Reason  string  `json:"reason"`
	}
	if json.Unmarshal([]byte(state), &quoted) != nil || json.Unmarshal([]byte(quoted), &record) != nil {
		return `""`
	}
	record.Reason = cleanNoticeText(record.Reason)
	out, err := encodeState(record)
	if err == nil {
		out, err = encodeState(out)
	}
	if err != nil {
		return `""`
	}
	return out
}

func encodeState(value any) (string, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return "", fmt.Errorf("encode saved notices: %w", err)
	}
	return strings.TrimSuffix(out.String(), "\n"), nil
}

func (n *savedNotice) clean() {
	for _, text := range []*string{&n.ID, &n.Source, &n.Title, &n.DoneTitle, &n.Detail, &n.Kind, &n.Initiator, &n.Severity, &n.State, &n.Fold, &n.Raised} {
		*text = cleanNoticeText(*text)
	}
	if target := n.Target; target != nil {
		target.Label, target.Kind = cleanNoticeText(target.Label), cleanNoticeText(target.Kind)
		if target.Route != nil && !keptRoute(target.Route) {
			target.Route = nil
		}
	}
	for i := range n.Fields {
		field := &n.Fields[i]
		if field.Value != "" && agentout.SecretKey(strings.ReplaceAll(field.Label, " ", "-")) {
			field.Value, field.Unit = agentout.Redacted, ""
		}
		field.Label, field.Value, field.Unit = cleanNoticeText(field.Label), cleanNoticeText(field.Value), cleanNoticeText(field.Unit)
	}
	n.Actions = slices.DeleteFunc(n.Actions, func(action noticeAction) bool {
		return action.Reveal != nil || action.Command != nil || action.Route != nil && !keptRoute(action.Route)
	})
	for i := range n.Actions {
		action := &n.Actions[i]
		for _, text := range []*string{&action.ID, &action.Kind, &action.Label, &action.Icon, &action.Disabled, &action.Builtin} {
			*text = cleanNoticeText(*text)
		}
	}
	// The window reads a list in either form.
	if n.Fields == nil {
		n.Fields = []noticeField{}
	}
	if n.Actions == nil {
		n.Actions = []noticeAction{}
	}
}

// cleanNoticeText is a text of a notice, which is one line, without the credentials that the host can tell.
func cleanNoticeText(text string) string {
	if strings.Contains(text, "PRIVATE KEY") {
		return agentout.Redacted // A key has no shape of its own.
	}
	return withoutNamedValues(agentout.Redact(withoutCutWords(text)))
}

// withoutCutWords drops each word that the window cut, unless it has letters only: a part of a credential has no shape to tell it by.
func withoutCutWords(text string) string {
	parts := strings.Split(text, ellipsis)
	for i, part := range parts[:len(parts)-1] {
		start := strings.LastIndexAny(part, " \t\n") + 1
		if strings.ContainsFunc(part[start:], func(r rune) bool { return !unicode.IsLetter(r) }) {
			parts[i] = part[:start]
		}
	}
	return strings.Join(parts, ellipsis)
}

// withoutNamedValues hides the value after each name that the host takes for the name of a credential, as in a piece of a kubeconfig. [agentout.Redact]
// looks for fewer names, since a log has them in sentences: here a short value stays after one that is a plain word.
func withoutNamedValues(text string) string {
	var out strings.Builder
	copied := 0
	for i := range len(text) {
		if i < copied || text[i] != ':' && text[i] != '=' {
			continue
		}
		before := strings.TrimRight(text[:i], " \t\"'\\")
		name := before[strings.LastIndexFunc(before, func(r rune) bool { return !isNameRune(r) })+1:]
		if name == "" || !agentout.SecretKey(name) {
			continue
		}
		from := len(text) - len(strings.TrimLeft(text[i+1:], " \t\"'\\"))
		to := len(text)
		if end := strings.IndexAny(text[from:], " \t\r\n\"',;\\"); end >= 0 {
			to = from + end
		}
		isWord := !strings.ContainsFunc(name, func(r rune) bool { return r < 'a' || r > 'z' })
		if to == from || text[from:to] == agentout.Redacted || isWord && to-from < leastWordValue {
			continue
		}
		out.WriteString(text[copied:from])
		out.WriteString(agentout.Redacted)
		copied = to
	}
	if copied == 0 {
		return text
	}
	return out.String() + text[copied:]
}

func isNameRune(r rune) bool {
	return r == '_' || r == '-' || r == '.' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
}

// cleanSessionFiles cleans what earlier builds left of the notices: the session, which is written back when that changed it, the copy of
// one that could not be read, and files of writes that did not end.
func cleanSessionFiles(path string, session persistedSession) error {
	var failures []error
	changed := false
	for _, states := range session.States {
		changed = keptStates(states) || changed
	}
	if changed {
		failures = append(failures, writeSessionFile(path, session))
	}
	failures = append(failures, cleanBackup(path+corruptSessionSuffix))
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		failures = append(failures, err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), filepath.Base(path)+".") && strings.HasSuffix(entry.Name(), ".tmp") {
			failures = append(failures, os.Remove(filepath.Join(filepath.Dir(path), entry.Name())))
		}
	}
	return errors.Join(failures...)
}

// cleanBackup takes the notices out of a session file that was put aside. Nothing reads one again, and one that is cut cannot be cleaned.
func cleanBackup(path string) error {
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read window session copy: %w", err)
	}
	cleaned := savedNoticesPattern.ReplaceAll(content, []byte(`"$1": ""`))
	if bytes.Equal(cleaned, content) {
		return nil
	}
	return writeFileAtomically(path, cleaned)
}
