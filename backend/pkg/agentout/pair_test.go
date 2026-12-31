package agentout_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
)

func TestTheValueOfAnEntryNamedForASecretIsRedacted(t *testing.T) {
	for _, doc := range []string{
		`{"env":[{"name":"DB_PASSWORD","value":"hunter2"},{"name":"MODE","value":"fast"}]}`,
		`{"env":[{"value":"hunter2","key":"api-token"},{"name":"MODE","value":"fast"}]}`,
		`{"kind":"map","value":{"name":{"kind":"string","value":"DB_PASSWORD"},"value":{"kind":"string","value":"hunter2"}},"mode":"fast"}`,
		`{"Environment":[{"Name":"DB_PASSWORD","Value":"hunter2"},{"Name":"MODE","Value":"fast"}]}`,
		`{"Tags":[{"Value":"hunter2","Key":"api-token"},{"Key":"Owner","Value":"fast"}]}`,
		`{"KEY":"DB_PASSWORD","VALUE":"hunter2","mode":"fast"}`,
		`{"value":"hunter2","Name":"DB_PASSWORD","Value":"hunter2","mode":"fast"}`,
		`{"Name":"DB_PASSWORD","Value":["hunter2",{"a":"hunter2"}],"mode":"fast"}`,
		`{"kind":"map","value":{"Value":{"kind":"string","value":"hunter2"},"Name":{"kind":"string","value":"DB_PASSWORD"}},"mode":"fast"}`,
		`{"definition":"[{\"Value\":\"hunter2\",\"Name\":\"DB_PASSWORD\"},{\"Name\":\"MODE\",\"Value\":\"fast\"}]"}`,
		`{"log":"registered {\"Name\":\"DB_PASSWORD\",\"Value\":\"hunter2\"} as fast"}`,
	} {
		out := string(agentout.RedactJSON([]byte(doc)))
		if strings.Contains(out, "hunter2") || !strings.Contains(out, "fast") {
			t.Errorf("redacted %s to %s", doc, out)
		}
	}
}

func TestTheCredentialsThatOnlyTheirPlaceTellsAreRedacted(t *testing.T) {
	for _, doc := range []string{
		`{"args":["--token","hunter2","--mode","fast"]}`,
		`{"dsn":"app:hunter2@tcp(db:3306)/shop","mode":"fast"}`,
		`{"passphrase":"hunter2","pwd":"hunter2","mode":"fast"}`,
	} {
		out := string(agentout.RedactJSON([]byte(doc)))
		if strings.Contains(out, "hunter2") || !strings.Contains(out, "fast") {
			t.Errorf("redacted %s to %s", doc, out)
		}
	}
}

func TestTheItemAfterAFlagIsRedactedInTaggedValuesAndOnlyThePasswordOfAnAddress(t *testing.T) {
	tagged := `{"kind":"list","value":[{"kind":"string","value":"--token"},{"kind":"string","value":"hunter2"},{"kind":"string","value":"--mode"},{"kind":"string","value":"fast"}]}`
	if out := string(agentout.RedactJSON([]byte(tagged))); strings.Contains(out, "hunter2") || !strings.Contains(out, `"fast"`) || !strings.Contains(out, "--token") {
		t.Errorf("redacted to %s", out)
	}
	out := string(agentout.RedactJSON([]byte(`{"log":"dial app:hunter2@tcp(db:3306)/shop: refused"}`)))
	if strings.Contains(out, "hunter2") || !strings.Contains(out, "dial app:") || !strings.Contains(out, "@tcp(db:3306)/shop: refused") {
		t.Errorf("redacted to %s", out)
	}
}

func TestThePasswordOfADriversAddressIsRedactedInEveryText(t *testing.T) {
	for in, want := range map[string]string{
		`app:hun"ter2@tcp(db)/shop`:                        `app:[REDACTED]@tcp(db)/shop`,
		`app:two words@tcp(db)/shop`:                       `app:[REDACTED]@tcp(db)/shop`,
		`app:hunter@two@tcp(db)/shop`:                      `app:[REDACTED]@tcp(db)/shop`,
		`2026-12-25T10:59:08Z dial app:pw2@tcp(db): no`:    `2026-12-25T10:59:08Z dial app:[REDACTED]@tcp(db): no`,
		`dsn=app:hunter2@tcp(db) retry: 10:00 ok`:          `dsn=app:[REDACTED]@tcp(db) retry: 10:00 ok`,
		`error: cannot reach host@tcp(db), giving up now`:  `error: cannot reach host@tcp(db), giving up now`,
		`app:two w@rds@tcp(db)/shop`:                       `app:[REDACTED]@tcp(db)/shop`,
		`app:two wo:rds@tcp(db)/shop`:                      `app:[REDACTED]@tcp(db)/shop`,
		"listening on localhost:8080\nconnect app@tcp(db)": "listening on localhost:8080\nconnect app@tcp(db)",
	} {
		for name, redact := range map[string]func(string) string{"Redact": agentout.Redact, "RedactShown": agentout.RedactShown, "RedactText": agentout.RedactText} {
			if got := redact(in); got != want {
				t.Errorf("%s(%q) = %q, want %q", name, in, got, want)
			}
		}
	}
}

// A private key keeps its form under any name: in a text, and in a string of a document.
func TestAPrivateKeyUnderANameIsRedactedToItsEnd(t *testing.T) {
	for _, head := range []string{"signing_key:", "tls:\n  master_key: |", "- db_pass: >", "password:", "region:"} {
		const indent = "\n      "
		text := head + indent + "-----BEGIN PRIVATE KEY-----" + indent + "QAZXSWEDCVFR" + indent + "TGBNHYUJMKIO" + indent + "-----END PRIVATE KEY-----\nmode: kept"
		document, err := json.Marshal(map[string]string{"log": text})
		if err != nil {
			t.Fatal(err)
		}
		for _, got := range []string{agentout.RedactText(text), agentout.RedactShown(text), string(agentout.RedactJSON(document))} {
			if strings.Contains(got, "QAZ") || strings.Contains(got, "TGB") || strings.Contains(got, "END") || !strings.Contains(got, "mode: kept") {
				t.Errorf("redacted %q to %q", text, got)
			}
		}
	}
}
