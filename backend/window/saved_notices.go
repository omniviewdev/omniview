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
	// leastFieldValue is the shortest value that is hidden for the label of its field alone. The name of a secret is no secret.
	leastFieldValue = 16
	ellipsis        = "…"
)

// savedNoticesPattern finds the notices in the text of a session file.
var savedNoticesPattern = regexp.MustCompile(`"(notices(?:\.invalid\.[^"\\]*)?)"\s*:\s*"(?:[^"\\]|\\.)*"`)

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
	Label   string          `json:"label"`
	Kind    string          `json:"kind"`
	Route   json.RawMessage `json:"route,omitempty"`
	Removed bool            `json:"removed,omitempty"`
}

type noticeField struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Unit  string `json:"unit,omitempty"`
}

type noticeAction struct {
	ID       string          `json:"id"`
	Kind     string          `json:"kind"`
	Label    string          `json:"label"`
	Route    json.RawMessage `json:"route,omitempty"`
	Primary  bool            `json:"primary,omitempty"`
	Danger   bool            `json:"danger,omitempty"`
	Icon     string          `json:"icon,omitempty"`
	Disabled string          `json:"disabled,omitempty"`
	Builtin  string          `json:"builtin,omitempty"`
	// Reveal and Command are what a producer gives, in any shape. They are read to drop the button and never kept.
	Reveal  json.RawMessage `json:"reveal,omitempty"`
	Command json.RawMessage `json:"command,omitempty"`
}

var (
	// pageID is the form of the id of a plugin and of one of its pages, and hostID that of a connection and of a type.
	pageID = regexp.MustCompile(`^[A-Za-z0-9]+(?:[._-]+[A-Za-z0-9]+)*$`)
	hostID = regexp.MustCompile(`^[A-Za-z0-9]+(?:(?:[._-]+|/|::?/?)[A-Za-z0-9]+)*$`)
	// objectName is the name of an object, as Kubernetes has them, or a UUID.
	objectName = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?|[0-9A-Fa-f]{8}(?:-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12})$`)
)

const mostRouteName = 253

// keptRoute is a route as it is kept, or nil. It says which page and which object to open again, and holds nothing else.
func keptRoute(raw json.RawMessage) json.RawMessage {
	var route struct {
		Plugin       string            `json:"plugin"`
		Contribution string            `json:"contribution"`
		Params       map[string]string `json:"params"`
	}
	if json.Unmarshal(raw, &route) != nil || !isNamed(pageID, route.Plugin) || !isNamed(pageID, route.Contribution) {
		return nil
	}
	for name, value := range route.Params {
		if !keepsParam(name, value) {
			return nil
		}
	}
	if route.Params == nil {
		route.Params = map[string]string{}
	}
	kept, err := json.Marshal(route)
	if err != nil {
		return nil
	}
	return kept
}

// keepsParam says whether a parameter names an object or where it is. A page of an object of a schema has a "scope.<dimension>" for each
// dimension, with a "=" before its value.
func keepsParam(name, value string) bool {
	switch name {
	case "connection", "type":
		return isNamed(hostID, value)
	case "cluster", "container", "id", "name", "namespace", "uid":
		return isNamed(objectName, value)
	case "scope.account", "scope.cluster", "scope.location", "scope.namespace", "scope.project", "scope.region", "scope.resource_group",
		"scope.subscription", "scope.zone":
		written, isValue := strings.CutPrefix(value, "=")
		return isValue && (written == "" || isNamed(objectName, written))
	}
	return false
}

func isNamed(form *regexp.Regexp, text string) bool {
	return len(text) <= mostRouteName && form.MatchString(text) && agentout.Redact(text) == text
}

// keptState is the state of a slot as the host keeps it. It is false when the state cannot be cleaned.
func keptState(slot, state string) (string, bool) {
	switch {
	case slot == noticesSlot && state == "null":
		return state, true // No notices.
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
		target.Route = keptRoute(target.Route)
	}
	for i := range n.Fields {
		field := &n.Fields[i]
		if len(field.Value) >= leastFieldValue && !strings.Contains(field.Value, " ") && !namesSecret(field) && agentout.SecretKey(strings.ReplaceAll(field.Label, " ", "-")) {
			field.Value, field.Unit = agentout.Redacted, ""
		}
		field.Label, field.Value, field.Unit = cleanNoticeText(field.Label), cleanNoticeText(field.Value), cleanNoticeText(field.Unit)
	}
	n.Actions = slices.DeleteFunc(n.Actions, func(action noticeAction) bool {
		return action.Reveal != nil || action.Command != nil || action.Route != nil && keptRoute(action.Route) == nil
	})
	for i := range n.Actions {
		action := &n.Actions[i]
		action.Route = keptRoute(action.Route)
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

// namesSecret says whether a field has the name of an object that is a secret, and not what is in it.
func namesSecret(field *noticeField) bool {
	return strings.EqualFold(field.Label, "secret") && strings.ContainsAny(field.Value, "-.") && strings.Trim(field.Value, "abcdefghijklmnopqrstuvwxyz0123456789-.") == ""
}

// cleanNoticeText is a text of a notice, which is one line, without the credentials that the host can tell.
func cleanNoticeText(text string) string {
	return agentout.Redact(withoutCutWord(text))
}

// withoutCutWord drops the last word of a text that the window cut, unless it has letters only: a part of a credential has no shape to tell it by.
func withoutCutWord(text string) string {
	kept, isCut := strings.CutSuffix(text, ellipsis)
	start := strings.LastIndexAny(kept, " \t") + 1
	if !isCut || !strings.ContainsFunc(kept[start:], func(r rune) bool { return !unicode.IsLetter(r) }) {
		return text
	}
	return kept[:start] + ellipsis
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
		if !entry.IsDir() && strings.HasPrefix(entry.Name(), filepath.Base(path)+".") && strings.HasSuffix(entry.Name(), ".tmp") {
			failures = append(failures, os.Remove(filepath.Join(filepath.Dir(path), entry.Name())))
		}
	}
	return errors.Join(failures...)
}

// cleanBackup takes the notices out of a session file that was put aside. One that is no JSON cannot be cleaned and is not kept.
func cleanBackup(path string) error {
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read window session copy: %w", err)
	}
	if !json.Valid(content) {
		return os.Remove(path)
	}
	cleaned := savedNoticesPattern.ReplaceAll(content, []byte(`"$1": ""`))
	if bytes.Equal(cleaned, content) {
		return nil
	}
	return writeFileAtomically(path, cleaned)
}
