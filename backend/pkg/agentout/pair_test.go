package agentout_test

import (
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
)

func TestTheValueOfAnEntryNamedForASecretIsRedacted(t *testing.T) {
	for _, doc := range []string{
		`{"env":[{"name":"DB_PASSWORD","value":"hunter2"},{"name":"MODE","value":"fast"}]}`,
		`{"env":[{"value":"hunter2","key":"api-token"},{"name":"MODE","value":"fast"}]}`,
		`{"kind":"map","value":{"name":{"kind":"string","value":"DB_PASSWORD"},"value":{"kind":"string","value":"hunter2"}},"mode":"fast"}`,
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
