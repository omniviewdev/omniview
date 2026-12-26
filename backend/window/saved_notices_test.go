package window

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const hiddenValue = "Zk93hq72Lm5xWv81Rt46"

// credentials are texts that a plugin's error can carry. Each holds hiddenValue.
func credentials() map[string]string {
	return map[string]string{
		"token":              "failed with ghp_" + hiddenValue + hiddenValue,
		"bearer header":      "sent Authorization: Bearer " + hiddenValue,
		"kubeconfig":         "users: - name: admin user: client-key-data: " + hiddenValue,
		"URL with password":  "GET https://admin:" + hiddenValue + "@registry.example/v2 failed",
		"private key":        "-----BEGIN RSA PRIVATE KEY----- " + hiddenValue,
		"token that was cut": "it said ghp_" + hiddenValue[:6] + "…",
	}
}

type notice = map[string]any

func noticeWith(change notice) notice {
	out := notice{
		"id": "n1", "title": "Could not read it", "doneTitle": "", "detail": "exit status 1", "details": "line 1\nline 2", "count": 1,
		"fields": []any{notice{"label": "Zone", "value": "eu"}}, "target": notice{"label": "web", "kind": "service"}, "actions": []any{},
	}
	maps.Copy(out, change)
	return out
}

func savedNotices(t *testing.T, notices ...notice) string {
	t.Helper()
	doc, err := json.Marshal(map[string]any{"version": 1, "records": notices, "muted": map[string]any{"acme": 1.5e12}})
	require.NoError(t, err)
	return string(doc)
}

func noticesOf(t *testing.T, h *testHarness, window string) []notice {
	t.Helper()
	states, err := h.service.GetState(t.Context(), window)
	require.NoError(t, err)
	var doc struct {
		Records []notice `json:"records"`
	}
	require.NoError(t, json.Unmarshal([]byte(states[noticesSlot]), &doc))
	return doc.Records
}

func noSecret(t *testing.T, path string) {
	t.Helper()
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NotContains(t, string(content), hiddenValue[:6])
}

func TestASavedNoticeHoldsNoCredential(t *testing.T) {
	fields := map[string]func(text string) notice{
		"title":     func(text string) notice { return notice{"title": text} },
		"doneTitle": func(text string) notice { return notice{"doneTitle": text} },
		"detail":    func(text string) notice { return notice{"detail": text} },
		"details":   func(text string) notice { return notice{"details": "first\n" + text + "\nlast"} },
		"field":     func(text string) notice { return notice{"fields": []any{notice{"label": "Zone", "value": text}}} },
		"target":    func(text string) notice { return notice{"target": notice{"label": text, "kind": ""}} },
		"action":    func(text string) notice { return notice{"actions": []any{notice{"id": "a", "label": text}}} },
	}
	for field, with := range fields {
		for kind, text := range credentials() {
			t.Run(field+" "+kind, func(t *testing.T) {
				doc := savedNotices(t, noticeWith(with(text)))
				saved := newTestHarness(t, "", time.Second)
				require.NoError(t, saved.service.SaveState(t.Context(), MainWindowName, noticesSlot, doc))
				require.NoError(t, saved.service.ServiceShutdown())
				noSecret(t, saved.sessionPath)
				again := newTestHarness(t, saved.sessionPath, time.Second)
				require.Len(t, noticesOf(t, again, MainWindowName), 1, "the notice is kept")

				// A file of an earlier build is cleaned at the start, before anything is saved, and once.
				session := emptySession()
				session.States[MainWindowName] = map[string]string{noticesSlot: doc, "pages": `{}`}
				old := filepath.Join(t.TempDir(), SessionFileName)
				require.NoError(t, writeSessionFile(old, session))
				start := newTestHarness(t, old, time.Second)
				noSecret(t, old)
				notices := noticesOf(t, start, MainWindowName)
				require.Len(t, notices, 1)
				require.NotEmpty(t, notices[0]["title"])
				before, err := os.Stat(old)
				require.NoError(t, err)
				newTestHarness(t, old, time.Second)
				after, err := os.Stat(old)
				require.NoError(t, err)
				require.True(t, os.SameFile(before, after), "a clean file is not written again")
			})
		}
	}
}

func TestANoticeWithoutACredentialIsSavedAsItIs(t *testing.T) {
	doc := savedNotices(t, noticeWith(notice{
		"title": "Couldn't read kubeconfig: no such file", "doneTitle": "Loading…", "target": notice{"label": "db-secret", "route": notice{"params": notice{"secret": "db-secret"}}},
	}))
	h := newTestHarness(t, "", time.Second)
	require.NoError(t, h.service.SaveState(t.Context(), MainWindowName, noticesSlot, doc))
	states, err := h.service.GetState(t.Context(), MainWindowName)
	require.NoError(t, err)
	assert.Equal(t, doc, states[noticesSlot])
}

func TestTheRestOfANoticeWithACredential(t *testing.T) {
	link := "https://admin:" + hiddenValue + "@registry.example"
	doc := savedNotices(t, noticeWith(notice{
		"details": "-----BEGIN PRIVATE KEY-----\n" + hiddenValue,
		"fields":  []any{notice{"label": "Access key", "value": hiddenValue}},
		"target":  notice{"label": "web", "route": notice{"params": notice{"url": link}}},
		"actions": []any{notice{"id": "a", "label": "Open", "route": notice{"params": notice{"url": link}}}, notice{"id": "b", "label": "Sign in"}},
	}), noticeWith(notice{"id": "n2", "details": strings.Repeat("word ", (storedDetails-10)/5) + "abcdefg12345"[:storedDetails-((storedDetails-10)/5)*5]}))
	h := newTestHarness(t, "", time.Second)
	require.NoError(t, h.service.SaveState(t.Context(), MainWindowName, noticesSlot, doc))
	notices := noticesOf(t, h, MainWindowName)
	require.Len(t, notices, 2)
	assert.Empty(t, notices[0]["details"], "what cannot be cleaned is dropped")
	assert.Equal(t, "Could not read it", notices[0]["title"])
	assert.Equal(t, notice{"label": "web"}, notices[0]["target"])
	assert.Equal(t, []any{notice{"id": "b", "label": "Sign in"}}, notices[0]["actions"], "a button never opens what was changed")
	assert.NotContains(t, notices[1]["details"], "abc", "a word that the window cut can be a part of a credential")
	require.NoError(t, h.service.ServiceShutdown())
	noSecret(t, h.sessionPath)
}

func TestEveryCopyOfSavedNoticesIsClean(t *testing.T) {
	secret := credentials()["token"]
	doc := savedNotices(t, noticeWith(notice{"title": secret}))
	aside := func(text string) string {
		record, err := json.Marshal(map[string]any{"version": 1, "at": 5, "reason": "unreadable", "detail": secret, "text": text})
		require.NoError(t, err)
		quoted, err := json.Marshal(string(record))
		require.NoError(t, err)
		return string(quoted)
	}
	t.Run("put aside by the window", func(t *testing.T) {
		h := newTestHarness(t, "", time.Second)
		require.NoError(t, h.service.SaveState(t.Context(), MainWindowName, noticesAsidePrefix+"1", aside(doc)))
		require.NoError(t, h.service.SaveState(t.Context(), MainWindowName, noticesAsidePrefix+"2", aside(doc[:len(doc)-4])))
		require.NoError(t, h.service.ServiceShutdown())
		noSecret(t, h.sessionPath)
		states, err := h.service.GetState(t.Context(), MainWindowName)
		require.NoError(t, err)
		require.Contains(t, states[noticesAsidePrefix+"1"], "exit status 1")
		require.Contains(t, states[noticesAsidePrefix+"2"], "unreadable")
	})
	t.Run("given to a new window", func(t *testing.T) {
		h := newTestHarness(t, "", time.Second)
		name := h.open(t, KindWorkspace, map[string]string{noticesSlot: doc})
		require.Len(t, noticesOf(t, h, name), 1)
		require.NoError(t, h.service.ServiceShutdown())
		noSecret(t, h.sessionPath)
	})
	t.Run("slot that is no document", func(t *testing.T) {
		session := emptySession()
		session.States[MainWindowName] = map[string]string{noticesSlot: doc[:len(doc)-4], "pages": `{}`}
		path := filepath.Join(t.TempDir(), SessionFileName)
		require.NoError(t, writeSessionFile(path, session))
		h := newTestHarness(t, path, time.Second)
		noSecret(t, path)
		states, err := h.service.GetState(t.Context(), MainWindowName)
		require.NoError(t, err)
		require.Equal(t, map[string]string{"pages": `{}`}, states)
	})
	t.Run("backups and what a stopped write left", func(t *testing.T) {
		session := emptySession()
		session.States[MainWindowName] = map[string]string{noticesSlot: doc, noticesAsidePrefix + "1": aside(doc), "pages": `{"a":"b"}`}
		path := filepath.Join(t.TempDir(), SessionFileName)
		require.NoError(t, writeSessionFile(path, session))
		whole, err := os.ReadFile(path)
		require.NoError(t, err)
		for name, content := range map[string]string{
			"cut in a notice":  string(whole[:strings.Index(string(whole), hiddenValue)+len(hiddenValue)]),
			"window not valid": strings.Replace(string(whole), `"windows": []`, `"windows": [{"name":"main","kind":"workspace"}]`, 1),
		} {
			t.Run(name, func(t *testing.T) {
				require.NoError(t, os.WriteFile(path, []byte(content), sessionFileMode))
				require.NoError(t, os.WriteFile(path+".123.tmp", whole, sessionFileMode))
				newTestHarness(t, path, time.Second)
				noSecret(t, path+corruptSessionSuffix)
				require.NoFileExists(t, path+".123.tmp")
			})
		}
		// One that an earlier build left.
		require.NoError(t, os.WriteFile(path+corruptSessionSuffix, whole, sessionFileMode))
		newTestHarness(t, path, time.Second)
		noSecret(t, path+corruptSessionSuffix)
		backup, err := os.ReadFile(path + corruptSessionSuffix)
		require.NoError(t, err)
		require.Contains(t, string(backup), `\"b\"`)
	})
}

func BenchmarkCleanNotices(b *testing.B) {
	details := strings.Repeat("dial tcp 10.0.0.9:5432: connect: connection refused\n", 78)
	records := make([]notice, 500)
	for i := range records {
		records[i] = noticeWith(notice{"details": details})
	}
	doc, err := json.Marshal(map[string]any{"version": 1, "records": records})
	require.NoError(b, err)
	for b.Loop() {
		_, _ = cleanNotices(string(doc))
	}
}
