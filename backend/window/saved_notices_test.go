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
		"GitLab":             "with glpat-" + hiddenValue + hiddenValue,
		"Slack":              "with xoxb-" + hiddenValue,
		"JWT":                "with eyJhbGciOi" + hiddenValue + ".eyJzdWIi" + hiddenValue + "." + hiddenValue,
		"AWS key id":         "for AKIA" + strings.ToUpper(hiddenValue)[:16],
		"basic header":       "sent Authorization: Basic " + hiddenValue,
		"bearer alone":       "sent bearer " + hiddenValue,
		"cookies":            "sent Cookie: lang=en; sid=" + hiddenValue,
		"URL query":          "GET https://registry.example/v2?sig=" + hiddenValue + " failed",
		"JSON":               `answer {"password":"` + hiddenValue + `"}`,
		"flag with equals":   "ran login --password=" + hiddenValue,
		"registry login":     "ran docker login -u me -p " + hiddenValue,
		"three in one text":  "token=" + hiddenValue + " ghp_" + hiddenValue + hiddenValue + " password: " + hiddenValue,
		"token that was cut": "it said ghp_" + hiddenValue[:6] + "…",
		"escaped JSON":       `answer {\"password\":\"` + hiddenValue + `\"}`,
		"cookie":             "sent Set-Cookie: session=" + hiddenValue,
		"short key":          "private_key=" + hiddenValue[:15],
		"flag":               "ran login --password " + hiddenValue[:12],
		"PGP key":            "-----BEGIN PGP PRIVATE KEY BLOCK----- " + hiddenValue,
		"temporary key id":   "for ASIA" + strings.ToUpper(hiddenValue)[:16],
	}
}

type notice = map[string]any

func noticeWith(change notice) notice {
	out := notice{
		"id": "n1", "title": "Could not read it", "doneTitle": "", "detail": "exit status 1", "kind": "message", "source": "acme", "initiator": "user", "severity": "error", "state": "succeeded",
		"count": 1, "fold": "", "attempt": 1, "createdAt": 5, "updatedAt": 5, "read": false,
		"fields": []any{notice{"label": "Zone", "value": "eu"}}, "target": notice{"label": "web", "kind": "service"}, "actions": []any{},
	}
	maps.Copy(out, change)
	return out
}

func noticesDoc(t *testing.T, notices ...notice) string {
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
	require.NotContains(t, strings.ToUpper(string(content)), strings.ToUpper(hiddenValue[:6]))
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
				doc := noticesDoc(t, noticeWith(with(text)))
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
	doc := noticesDoc(t, noticeWith(notice{
		"title": "Couldn't read kubeconfig: no such file", "doneTitle": "Loading…", "detail": "checkout-7f9c5…x2k9p is not ready",
		"fields":    []any{notice{"label": "Secret", "value": "checkout-payments-tls"}, notice{"label": "Signature", "value": "verified by two people"}},
		"startedAt": 1.5e12, "raised": "warning",
		"actions": []any{
			notice{"id": "retry", "kind": "retry", "label": "Retry", "disabled": "Not here", "primary": true},
			notice{"id": "open", "kind": "custom", "label": "Data sources", "route": notice{"plugin": "host", "contribution": "data-sources", "params": notice{}}},
		},
	}))
	h := newTestHarness(t, "", time.Second)
	require.NoError(t, h.service.SaveState(t.Context(), MainWindowName, noticesSlot, doc))
	states, err := h.service.GetState(t.Context(), MainWindowName)
	require.NoError(t, err)
	assert.JSONEq(t, doc, states[noticesSlot])
}

// What a producer gives in any shape is not kept: the diagnostics, and what a button opens or runs.
func TestASavedNoticeHasNothingOfFreeShape(t *testing.T) {
	route := func(plugin, page string, params any) notice {
		return notice{"plugin": plugin, "contribution": page, "params": params}
	}
	button := func(id string, does notice) notice {
		out := notice{"id": id, "kind": "custom", "label": id}
		maps.Copy(out, does)
		return out
	}
	doc := noticesDoc(t, noticeWith(notice{
		"details": "password: |\n  " + hiddenValue, "extra": hiddenValue,
		"fields": []any{notice{"label": "Access key", "value": hiddenValue}},
		"target": notice{"label": "web", "kind": "service", "route": route("acme", "service", notice{"password": hiddenValue})},
		"actions": []any{
			button("plugin page", notice{"route": route("acme", "service", notice{"name": "web"})}),
			button("parameter", notice{"route": route("host", "data-sources", notice{"q": hiddenValue})}),
			button("number", notice{"route": route("host", "data-sources", notice{"port": 8080})}),
			button("list", notice{"route": route("acme", "service", []any{hiddenValue})}),
			button("text", notice{"route": hiddenValue}),
			button("extra", notice{"route": notice{"plugin": "host", "contribution": "data-sources", "params": notice{}, "x": hiddenValue}}),
			button("reveal", notice{"route": route("host", "data-sources", notice{}), "reveal": notice{"apiKey": hiddenValue}}),
			button("command", notice{"command": notice{"id": "run", "arg": notice{"token": hiddenValue}}}),
			button("stays", nil),
		},
	}))
	h := newTestHarness(t, "", time.Second)
	require.NoError(t, h.service.SaveState(t.Context(), MainWindowName, noticesSlot, doc))
	require.NoError(t, h.service.ServiceShutdown())
	noSecret(t, h.sessionPath)
	notices := noticesOf(t, h, MainWindowName)
	require.Len(t, notices, 1)
	assert.Equal(t, "Could not read it", notices[0]["title"])
	assert.NotContains(t, notices[0], "details")
	assert.Equal(t, notice{"label": "web", "kind": "service"}, notices[0]["target"])
	assert.Equal(t, []any{
		notice{"id": "plugin page", "kind": "custom", "label": "plugin page", "route": notice{"plugin": "acme", "contribution": "service", "params": notice{"name": "web"}}},
		notice{"id": "extra", "kind": "custom", "label": "extra", "route": notice{"plugin": "host", "contribution": "data-sources", "params": notice{}}},
		notice{"id": "stays", "kind": "custom", "label": "stays"},
	}, notices[0]["actions"])
}

func TestEveryCopyOfSavedNoticesIsClean(t *testing.T) {
	secret := credentials()["token"]
	doc := noticesDoc(t, noticeWith(notice{"title": secret}))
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
		require.Contains(t, states[noticesAsidePrefix+"1"], "unreadable")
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
		path := filepath.Join(t.TempDir(), "[a", SessionFileName)
		require.NoError(t, os.Mkdir(filepath.Dir(path), 0o700))
		require.NoError(t, writeSessionFile(path, session))
		whole, err := os.ReadFile(path)
		require.NoError(t, err)
		for name, content := range map[string]string{
			"stray quote":      strings.Replace(string(whole), "ghp_", `"ghp_`, 1),
			"zeros":            strings.Repeat("\x00", strings.Index(string(whole), "notices")+9) + string(whole[strings.Index(string(whole), "notices")+9:]),
			"cut in a notice":  string(whole[:strings.Index(string(whole), hiddenValue)+len(hiddenValue)]),
			"window not valid": strings.Replace(string(whole), `"windows": []`, `"windows": [{"name":"main","kind":"workspace"}]`, 1),
		} {
			t.Run(name, func(t *testing.T) {
				require.NoError(t, os.WriteFile(path, []byte(content), sessionFileMode))
				require.NoError(t, os.WriteFile(path+".123.tmp", whole, sessionFileMode))
				require.NoError(t, os.MkdirAll(path+".456.tmp", 0o700))
				newTestHarness(t, path, time.Second)
				if name == "window not valid" {
					noSecret(t, path+corruptSessionSuffix)
				} else {
					require.NoFileExists(t, path+corruptSessionSuffix, "what cannot be read cannot be cleaned")
				}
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

func TestAnEmptySlotIsNoError(t *testing.T) {
	h := newTestHarness(t, "", time.Second)
	require.NoError(t, h.service.SaveState(t.Context(), MainWindowName, noticesSlot, "null"))
	states, err := h.service.GetState(t.Context(), MainWindowName)
	require.NoError(t, err)
	require.Equal(t, "null", states[noticesSlot])
}

// A page and the object that it shows are kept. What a person or a program can write freely is not, and its button goes with it: a page
// without its filter is another page.
func TestASavedLinkNamesAPageAndAnObject(t *testing.T) {
	kept := map[string]notice{
		"a page":                {},
		"an object":             {"connection": "prod-eu", "type": "k8s:apps/deployments", "namespace": "shop", "name": "checkout-7f9c5d-x2k"},
		"a dashboard":           {"connection": "metrics", "uid": "k8s-views"},
		"a UUID":                {"id": "0F8FAD5B-D9CB-469F-A165-70867728950E"},
		"a type of a program":   {"connection": "Prod_EU.1", "type": "core::v1::Pod"},
		"an object of a schema": {"type": "ec2::Instance", "id": "i-0abc", "scope.region": "=eu-west-1", "scope.zone": "="},
	}
	for name, params := range kept {
		raw, err := json.Marshal(notice{"plugin": "acme", "contribution": "service", "params": params})
		require.NoError(t, err)
		require.JSONEq(t, string(raw), string(keptRoute(raw)), name)
	}

	gone := map[string]any{
		"a filter":            notice{"name": "web", "filter": "web"},
		"a query":             notice{"q": "web"},
		"a statement":         notice{"id": "select secret from t"},
		"an address":          notice{"id": "https://me:pw@registry.example/a"},
		"an address's query":  notice{"id": "a?sig=abc"},
		"an equals sign":      notice{"name": "password=abc"},
		"a credential":        notice{"id": "ghp_" + hiddenValue + hiddenValue},
		"a scope that is not": notice{"scope.zone": "eu"},
		"a number":            notice{"id": 3},
		"an object":           notice{"id": notice{"token": "abc"}},
		"a long one":          notice{"name": strings.Repeat("a", 600)},
		"a list":              []any{"web"},
		"a login":             notice{"connection": "me:pw@db.example"},
		"a login in a path":   notice{"connection": "//me:pw"},
		"a name with an at":   notice{"name": "admin@prod"},
		"percent signs":       notice{"id": "https%3A%2F%2Fme%3Apw%40h"},
		"a path":              notice{"name": "a/b"},
		"a word of any shape": notice{"id": "Zq7xK2mPw9RtL4vBn8Yc"},
		"a scope of any name": notice{"scope.password": "=abc"},
		"another parameter":   notice{"source": "registry"},
	}
	for name, params := range gone {
		raw, err := json.Marshal(notice{"plugin": "acme", "contribution": "service", "params": params})
		require.NoError(t, err)
		require.Nil(t, keptRoute(raw), name)
	}
	require.Nil(t, keptRoute(json.RawMessage(`{"plugin":"acme","contribution":"a page?token=abc","params":{}}`)))
	require.Nil(t, keptRoute(json.RawMessage(`{"plugin":"acme","params":{}}`)))
	require.Nil(t, keptRoute(json.RawMessage(`{"plugin":"me:pw","contribution":"service","params":{}}`)))
}
