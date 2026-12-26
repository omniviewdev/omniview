package window

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
)

// The notices of a window are texts of plugins and of the systems they reach, so what the host keeps of them has the credentials taken out that
// it can tell. The slots of a window are opaque to the service but for these.
const (
	// noticesSlot is the slot that holds the notices of a window, and noticesAsidePrefix begins the name of a slot with a text of it that the window could not use.
	noticesSlot        = "notices"
	noticesAsidePrefix = "notices.invalid."
	// storedDetails is the length, in UTF-16 units, at which the window cuts the details of a notice without a mark (LIMITS.storedDetails of ui-next/shell/core/notices/types.ts).
	storedDetails = 4096
	// leastNamedValue is the shortest value that is hidden for its name alone. "kubeconfig: no such file" is a sentence.
	leastNamedValue = 16
	ellipsis        = "…"
)

// savedNoticesPattern finds the notices in the text of a session file, whole or cut.
var savedNoticesPattern = regexp.MustCompile(`"(notices(?:\.invalid\.[^"\\]*)?)"\s*:\s*"(?:[^"\\]|\\.)*"?`)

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

// cleanNotices is a document of notices without its credentials: the document itself when it has none. It is false for a text that is no document.
func cleanNotices(text string) (string, bool) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var document any
	if !json.Valid([]byte(text)) || decoder.Decode(&document) != nil {
		return "", false
	}
	cleaned, changed := cleanValue("", document)
	if !changed {
		return text, true
	}
	out, err := encodeState(cleaned)
	return out, err == nil
}

// cleanAside cleans a text that the window put aside, with the reason it gave. Of one that is no document only the reason stays.
func cleanAside(state string) string {
	var quoted string
	var record map[string]any
	if json.Unmarshal([]byte(state), &quoted) != nil || json.Unmarshal([]byte(quoted), &record) != nil {
		return `""`
	}
	text, _ := record["text"].(string)
	detail, _ := record["detail"].(string)
	cleaned, ok := cleanNotices(text)
	if !ok {
		detail = "" // It can quote the text.
	}
	detail = cleanNoticeText("detail", detail)
	if cleaned == record["text"] && detail == record["detail"] {
		return state
	}
	record["text"], record["detail"] = cleaned, detail
	out, err := encodeState(record)
	if err != nil {
		return `""`
	}
	out, err = encodeState(out)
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

// cleanValue cleans every text in value, which is the member called name, and says whether that changed any.
func cleanValue(name string, value any) (any, bool) {
	switch v := value.(type) {
	case string:
		cleaned := cleanNoticeText(name, v)
		return cleaned, cleaned != v
	case []any:
		return cleanList(name, v)
	case map[string]any:
		return v, cleanObject(v)
	default:
		return value, false
	}
}

func cleanList(name string, list []any) ([]any, bool) {
	changed := false
	kept := list[:0]
	for _, entry := range list {
		does := targets(entry)
		cleaned, isChanged := cleanValue(name, entry)
		changed = changed || isChanged
		// A button that has lost what it does is worse than none.
		if name != "actions" || targets(cleaned) == does {
			kept = append(kept, cleaned)
		}
	}
	return kept, changed
}

// targets counts the members of a value that say what is opened or run.
func targets(value any) int {
	object, _ := value.(map[string]any)
	count := 0
	for name := range object {
		if isTarget(name) {
			count++
		}
	}
	return count
}

func isTarget(name string) bool { return name == "route" || name == "reveal" || name == "command" }

func cleanObject(object map[string]any) bool {
	changed := false
	for name, value := range object {
		cleaned, isChanged := cleanValue(name, value)
		if !isChanged {
			continue
		}
		changed = true
		if isTarget(name) {
			delete(object, name) // It is right or nothing.
		} else {
			object[name] = cleaned
		}
	}
	label, hasLabel := object["label"].(string)
	value, hasValue := object["value"].(string)
	if hasLabel && hasValue && value != "" && value != agentout.Redacted && agentout.SecretKey(strings.ReplaceAll(label, " ", "-")) {
		object["value"] = agentout.Redacted
		changed = true
	}
	return changed
}

// cleanNoticeText is a text of a notice without the credentials that the host can tell.
func cleanNoticeText(name, text string) string {
	if strings.Contains(text, "PRIVATE KEY-----") {
		// The lines of a key have no shape of their own.
		if name == "details" {
			return ""
		}
		return agentout.Redacted
	}
	return withoutNamedValues(agentout.Redact(withoutCutWords(name, text)))
}

// withoutCutWords drops each word that the window cut, unless it has letters only: a part of a credential has no shape to tell it by.
func withoutCutWords(name, text string) string {
	if name == "details" && !strings.HasSuffix(text, ellipsis) && len(text) >= storedDetails-1 && len(utf16.Encode([]rune(text))) >= storedDetails-1 {
		text += ellipsis
	}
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
// looks for fewer names, since a log has them in sentences: here a short value stays.
func withoutNamedValues(text string) string {
	var out strings.Builder
	copied := 0
	for i := range len(text) {
		if i < copied || text[i] != ':' && text[i] != '=' {
			continue
		}
		before := strings.TrimRight(text[:i], " \t\"'")
		name := before[strings.LastIndexFunc(before, func(r rune) bool { return !isNameRune(r) })+1:]
		if name == "" || !agentout.SecretKey(name) {
			continue
		}
		from := len(text) - len(strings.TrimLeft(text[i+1:], " \t\"'"))
		to := len(text)
		if end := strings.IndexAny(text[from:], " \t\r\n\"',;"); end >= 0 {
			to = from + end
		}
		if to-from < leastNamedValue {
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
	stopped, err := filepath.Glob(filepath.Join(filepath.Dir(path), filepath.Base(path)+".*.tmp"))
	failures = append(failures, err)
	for _, file := range stopped {
		failures = append(failures, os.Remove(file))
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
