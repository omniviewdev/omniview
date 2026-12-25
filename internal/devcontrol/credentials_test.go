package devcontrol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const materialCanary = "material-canary-3f9a61c2d8e7"

// The service's refusals are told by code, and the exit status of the client is made from the code alone, so that a code that the service
// gains and that this table does not know is a refusal that exits as a failure of a dependency, whatever it is. The scan of the service's
// own table of words finds every code it has, and a code without a row here fails the test.
func TestEveryRefusalOfTheCredentialServiceHasItsClassOfExit(t *testing.T) {
	want := map[string]int{
		"CREDENTIAL_TYPE_INVALID": 2, "CREDENTIAL_LABEL_INVALID": 2, "CREDENTIAL_TOO_MANY_FIELDS": 2, "CREDENTIAL_FIELD_UNKNOWN": 2,
		"CREDENTIAL_FIELD_MISSING": 2, "CREDENTIAL_FIELD_TOO_LARGE": 2, "CREDENTIAL_TOO_LARGE": 2, "CREDENTIAL_ARGUMENT_INVALID": 2,
		"CREDENTIAL_BINDING_CONNECTION_INVALID": 2, "CREDENTIAL_BINDING_SLOT_UNKNOWN": 2, "CREDENTIAL_BINDING_TYPE_MISMATCH": 2,
		"CREDENTIAL_BINDING_TOO_MANY_SLOTS": 2, "CREDENTIAL_BINDING_APPLY_INVALID": 2, "CREDENTIAL_RESET_NOT_CONFIRMED": 2,
		"CREDENTIAL_ISSUER_INVALID": 2, "CREDENTIAL_CANDIDATE_INVALID": 2, "CREDENTIAL_ISSUED_ARGUMENT_INVALID": 2, "CREDENTIAL_LEASE_CAP_INVALID": 2,
		"CREDENTIAL_ISSUER_PARAMETER_UNKNOWN": 2, "CREDENTIAL_ISSUER_PARAMETER_MISSING": 2, "CREDENTIAL_ISSUER_PARAMETER_INVALID": 2,
		"CREDENTIAL_ISSUER_INPUT_UNKNOWN": 2, "CREDENTIAL_ISSUER_INPUT_MISSING": 2, "CREDENTIAL_ISSUER_INPUT_CREDENTIAL_INVALID": 2,
		"CREDENTIAL_ISSUER_INPUT_TYPE_INVALID": 2, "CREDENTIAL_ISSUER_INPUT_DEPTH": 2,
		"CREDENTIAL_NOT_FOUND": 3, "CREDENTIAL_PLUGIN_NOT_BOUND": 3, "CREDENTIAL_ISSUER_NOT_RUNNING": 3, "credentials_unavailable": 3,
		"CREDENTIAL_SIGN_IN_UNAVAILABLE": 3, "CREDENTIAL_SIGN_IN_BUSY": 5, "CREDENTIAL_SIGN_IN_NOT_APPROVED": 5,
		"CREDENTIAL_TIMEOUT":    7,
		"CREDENTIAL_STORE_FULL": 5, "CREDENTIAL_KEYCHAIN_LOCKED": 5, "CREDENTIAL_NO_KEYCHAIN": 5, "CREDENTIAL_KEY_MISSING": 5,
		"CREDENTIAL_KEYCHAIN_MISMATCH": 5, "CREDENTIAL_STORE_DAMAGED": 5, "CREDENTIAL_STORE_UNSUPPORTED_VERSION": 5,
		"CREDENTIAL_STORE_LEGACY_RECORDS": 5,
		"CREDENTIAL_ERASURE_OWED":         5, "CREDENTIAL_ERASURE_LIST_UNREADABLE": 5, "CREDENTIAL_RECORD_UNREADABLE": 5,
		"CREDENTIAL_STORE_IO": 5, "CREDENTIAL_STORE_UNAVAILABLE": 5, "CREDENTIAL_OPERATION_FAILED": 5,
		"CREDENTIAL_ISSUER_FAILED": 5, "CREDENTIAL_ISSUER_ACCESS_REQUIRED": 5, "CREDENTIAL_ISSUER_ANSWER_INVALID": 5,
		"CREDENTIAL_GRANT_DENIED": 5, "CREDENTIAL_GRANT_NO_WINDOW": 5, "CREDENTIAL_GRANT_UNANSWERED": 7, "CREDENTIAL_GRANT_BUSY": 5,
		"CREDENTIAL_GRANT_REFUSED_RECENTLY": 5, "CREDENTIAL_GRANT_ISSUER_NOT_RUNNING": 3,
		"CREDENTIAL_GRANT_TARGET_UNKNOWN": 5, "CREDENTIAL_GRANT_TARGET_UNREAD": 5, "CREDENTIAL_GRANT_TARGET_CHANGED": 5,
		// The one code that the service takes from the error classes of the host (apperror.CodeCredentialRemovalListUnusable); and the one that
		// control gives when it has no service.
		"CREDENTIAL_REMOVAL_LIST_UNUSABLE": 5,
	}
	file, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "..", "backend", "pkg", "plugin", "credential_service_errors.go"), nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	ast.Inspect(file, func(node ast.Node) bool {
		if literal, ok := node.(*ast.BasicLit); ok && literal.Kind == token.STRING {
			if code, unquoteErr := strconv.Unquote(literal.Value); unquoteErr == nil && strings.HasPrefix(code, "CREDENTIAL_") {
				found[code] = true
			}
		}
		return true
	})
	if len(found) < 30 {
		t.Fatalf("the scan found %d codes: it no longer reads the service's table of words", len(found))
	}
	for code := range found {
		if _, known := want[code]; !known {
			t.Errorf("the credential service has a code that has no class of exit here: %s", code)
		}
	}
	for code, exit := range want {
		if code != "CREDENTIAL_REMOVAL_LIST_UNUSABLE" && code != "credentials_unavailable" && !found[code] {
			t.Errorf("the credential service no longer has the code %s", code)
		}
		if got := errorExit(code); got != exit {
			t.Errorf("%s exits %d, want %d", code, got, exit)
		}
	}
}

// logged is what a structured logger makes of a value that holds material and of the material itself. Its text handler, like fmt, renders
// a struct as fmt does; a JSON handler would marshal the struct, which is the wire form.
func logged(params CredentialCreateParams, material CredentialMaterial) string {
	var out bytes.Buffer
	slog.New(slog.NewTextHandler(&out, nil)).Info("request", "params", params, "material", material)
	return out.String()
}

// Material shows itself only in the JSON that is its wire form. Every other rendering, whatever holds it, is a fixed word.
func TestCredentialMaterialShowsItselfInNoRenderingButItsWireForm(t *testing.T) {
	material := CredentialMaterial{"token": materialCanary}
	params := CredentialCreateParams{Type: "t", Label: "l", Material: material}
	for _, shown := range []string{
		material.String(), material.GoString(), fmt.Sprintf("%v", material), fmt.Sprintf("%+v", params), fmt.Sprintf("%#v", params),
		fmt.Sprintf("%s", material), fmt.Sprintf("%q", material), fmt.Sprintf("%x", material), fmt.Sprint(params), fmt.Sprintln(&params),
		logged(params, material),
	} {
		if strings.Contains(shown, materialCanary) {
			t.Fatalf("a rendering shows the material: %s", shown)
		}
	}
	data, err := json.Marshal(params)
	if err != nil || !strings.Contains(string(data), materialCanary) {
		t.Fatalf("the wire form carries the material: %s %v", data, err)
	}
	var decoded CredentialCreateParams
	if err = json.Unmarshal(data, &decoded); err != nil || decoded.Material["token"] != materialCanary {
		t.Fatalf("the wire form is read back: %+v %v", decoded, err)
	}
}
