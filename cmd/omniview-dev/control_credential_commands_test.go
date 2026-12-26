package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devcontrol"
)

// canary is the material of every test here: a value that no output of any command may hold.
const canary = "canary-7c3e91d04b5a-material"

// credentialRoute is a fake of the credential operations of the control route. It answers as the host's does: a read at once, and a change
// as an accepted operation that the wait for it answers.
type credentialRoute struct {
	results  map[string]any
	failures map[string]*devcontract.Error
	finals   map[string]devcontract.Response
}

func newCredentialRoute() *credentialRoute {
	return &credentialRoute{results: map[string]any{}, failures: map[string]*devcontract.Error{}, finals: map[string]devcontract.Response{}}
}

func (r *credentialRoute) handle(request devcontract.Request, response *devcontract.Response) {
	switch {
	case strings.HasPrefix(request.Operation, "credentials."):
		final := *response
		final.Status, final.OperationID = "succeeded", ""
		if failure := r.failures[request.Operation]; failure != nil {
			final.Status, final.Error = "failed", failure
		} else {
			final.Result, _ = json.Marshal(r.results[request.Operation])
		}
		switch request.Operation {
		case "credentials.status", "credentials.declarations", "credentials.list", "credentials.types", "credentials.uses", "credentials.bindings",
			"credentials.issuers", "credentials.candidates":
			*response = final
		default:
			final.OperationID = "op-" + request.Operation
			r.finals[final.OperationID] = final
			response.Status, response.OperationID = "accepted", final.OperationID
		}
	case request.Operation == "operation.wait":
		var params devcontrol.OperationParams
		_ = json.Unmarshal(request.Params, &params)
		if final, ok := r.finals[params.OperationID]; ok {
			final.RequestID = request.RequestID
			*response = final
		}
	}
}

// credentialRequests are the credential operations that the route received, in order.
func credentialRequests(requests []devcontract.Request) []devcontract.Request {
	var found []devcontract.Request
	for _, request := range requests {
		if strings.HasPrefix(request.Operation, "credentials.") {
			found = append(found, request)
		}
	}
	return found
}

func runCredentialCommand(t *testing.T, root string, stdin string, args ...string) (string, string, int) {
	t.Helper()
	var out, diagnostics bytes.Buffer
	code := runWithInput(context.Background(), append(args, "--workspace", root), strings.NewReader(stdin), &out, &diagnostics)
	return out.String(), diagnostics.String(), code
}

func TestCredentialCommandParameters(t *testing.T) {
	material := `{"token":"` + canary + `"}`
	for _, tt := range []struct {
		args                     []string
		input, operation, params string
	}{
		{[]string{"credentials", "status"}, "", "credentials.status", `{}`},
		{[]string{"credentials", "declarations", "--plugin", "kubernetes"}, "", "credentials.declarations", `{"pluginID":"kubernetes"}`},
		{[]string{"credentials", "list"}, "", "credentials.list", `{}`},
		{[]string{"credentials", "revocations"}, "", "credentials.revocations", `{}`},
		{[]string{"credentials", "types"}, "", "credentials.types", `{}`},
		{[]string{"credentials", "uses", "--credential", "c1"}, "", "credentials.uses", `{"credentialID":"c1"}`},
		{[]string{"credentials", "create", "--type", "core.bearer/v1", "--label", "kind reader", "--material-file", "-"}, material,
			"credentials.create", `{"type":"core.bearer/v1","label":"kind reader","material":` + material + `}`},
		{[]string{"credentials", "replace", "--credential", "c1", "--material-file", "-"}, material,
			"credentials.replace", `{"credentialID":"c1","material":` + material + `}`},
		{[]string{"credentials", "rename", "--credential", "c1", "--label", "new"}, "",
			"credentials.rename", `{"credentialID":"c1","label":"new"}`},
		{[]string{"credentials", "delete", "--credential", "c1"}, "",
			"credentials.delete", `{"credentialID":"c1"}`},
		{[]string{"credentials", "bindings", "--plugin", "kubernetes"}, "", "credentials.bindings", `{"pluginID":"kubernetes","connectionID":""}`},
		{[]string{"credentials", "bindings", "--plugin", "kubernetes", "--connection", "file/a-b"}, "",
			"credentials.bindings", `{"pluginID":"kubernetes","connectionID":"file/a-b"}`},
		{[]string{"credentials", "bind", "--plugin", "kubernetes", "--connection", "kind-1", "--slot", "access", "--credential", "c1", "--apply", "now"}, "",
			"credentials.bind", `{"pluginID":"kubernetes","connectionID":"kind-1","slot":"access","credentialID":"c1","apply":"now"}`},
		{[]string{"credentials", "bind", "--plugin", "kubernetes", "--connection", "kind-1", "--slot", "access", "--credential", "c1", "--apply", "next-start"}, "",
			"credentials.bind", `{"pluginID":"kubernetes","connectionID":"kind-1","slot":"access","credentialID":"c1","apply":"next-start"}`},
		{[]string{"credentials", "unbind", "--plugin", "kubernetes", "--connection", "kind-1", "--slot", "access", "--apply", "now"}, "",
			"credentials.unbind", `{"pluginID":"kubernetes","connectionID":"kind-1","slot":"access","apply":"now"}`},
		{[]string{"credentials", "reset", "--yes", "--erase", devcontrol.CredentialEraseEverything}, "",
			"credentials.reset", `{"erase":"every-stored-credential-and-binding-of-every-plugin"}`},
		{[]string{"credentials", "reset", "--yes"}, "", "credentials.reset", `{"erase":""}`},
		{[]string{"credentials", "bind", "--plugin", "kubernetes", "--connection", "kind-1", "--slot", "access", "--credential", "c1"}, "",
			"credentials.bind", `{"pluginID":"kubernetes","connectionID":"kind-1","slot":"access","credentialID":"c1","apply":""}`},
	} {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			command, err := parseControlCommandForTest(tt.args, strings.NewReader(tt.input), &bytes.Buffer{})
			if err != nil {
				t.Fatal(err)
			}
			if command.operation != tt.operation {
				t.Fatalf("operation %q, want %q", command.operation, tt.operation)
			}
			got, _ := json.Marshal(command.params)
			if string(got) != tt.params {
				t.Fatalf("params %s, want %s", got, tt.params)
			}
		})
	}
}

func TestCredentialMutationsWaitByDefault(t *testing.T) {
	for _, args := range [][]string{
		{"credentials", "rename", "--credential", "c", "--label", "l"},
		{"credentials", "delete", "--credential", "c"},
		{"credentials", "reset", "--yes"},
	} {
		command, err := parseControlCommandForTest(args, strings.NewReader(""), &bytes.Buffer{})
		if err != nil || !command.wait {
			t.Fatalf("%v waits=%v err=%v", args, command.wait, err)
		}
		command, err = parseControlCommandForTest(append(args, "--wait=false"), strings.NewReader(""), &bytes.Buffer{})
		if err != nil || command.wait {
			t.Fatalf("%v with --wait=false waits=%v err=%v", args, command.wait, err)
		}
	}
}

func TestCredentialCommandsRejectInvalidInputBeforeTheHost(t *testing.T) {
	file := filepath.Join(t.TempDir(), "material.json")
	if err := os.WriteFile(file, []byte(`{"token":"`+canary+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		args  []string
		input string
	}{
		{[]string{"credentials", "list", "--plugin", "p"}, ""},
		{[]string{"credentials", "list", "extra"}, ""},
		{[]string{"credentials", "create", "--plugin", "p", "--type", "t", "--label", "l", "--material-file", file}, ""},
		{[]string{"credentials", "delete", "--plugin", "p", "--credential", "c"}, ""},
		{[]string{"credentials", "uses"}, ""},
		{[]string{"credentials", "uses", "--credential", "c", "--plugin", "p"}, ""},
		{[]string{"credentials", "status", "--plugin", "p"}, ""},
		{[]string{"credentials", "create", "--label", "l", "--material-file", file}, ""},
		{[]string{"credentials", "create", "--type", "t", "--material-file", file}, ""},
		{[]string{"credentials", "create", "--type", "t", "--label", "l"}, ""},
		{[]string{"credentials", "create", "--type", "t", "--label", "l", "--material-file", filepath.Join(t.TempDir(), "absent")}, ""},
		{[]string{"credentials", "replace", "--material-file", file}, ""},
		{[]string{"credentials", "rename", "--label", "l"}, ""},
		{[]string{"credentials", "delete"}, ""},
		{[]string{"credentials", "bind", "--plugin", "p", "--connection", "c", "--credential", "k", "--apply", "now"}, ""},
		{[]string{"credentials", "bind", "--plugin", "p", "--slot", "s", "--credential", "k", "--apply", "now"}, ""},
		{[]string{"credentials", "bind", "--plugin", "p", "--connection", "c", "--slot", "s", "--apply", "now"}, ""},
		{[]string{"credentials", "unbind", "--plugin", "p", "--slot", "s", "--apply", "now"}, ""},
		{[]string{"credentials", "reset"}, ""},
		{[]string{"credentials", "reset", "--erase", devcontrol.CredentialEraseEverything}, ""},
		// Material that is not one JSON object of text values.
		{[]string{"credentials", "create", "--type", "t", "--label", "l", "--material-file", "-"}, canary},
		{[]string{"credentials", "create", "--type", "t", "--label", "l", "--material-file", "-"}, `{"token":"` + canary + `"`},
		{[]string{"credentials", "create", "--type", "t", "--label", "l", "--material-file", "-"}, `{"token":"` + canary + `"} ` + canary},
		{[]string{"credentials", "create", "--type", "t", "--label", "l", "--material-file", "-"}, `{"token":"a"}{"token":"` + canary + `"}`},
		{[]string{"credentials", "create", "--type", "t", "--label", "l", "--material-file", "-"}, `{"token":["` + canary + `"]}`},
		{[]string{"credentials", "create", "--type", "t", "--label", "l", "--material-file", "-"}, `["` + canary + `"]`},
		{[]string{"credentials", "create", "--type", "t", "--label", "l", "--material-file", "-"}, `null`},
		{[]string{"credentials", "create", "--type", "t", "--label", "l", "--material-file", "-"}, ``},
		{[]string{"credentials", "create", "--type", "t", "--label", "l", "--material-file", "-"}, `{"token":null}`},
		{[]string{"credentials", "create", "--type", "t", "--label", "l", "--material-file", "-"}, `{"user":"` + canary + `","token":null}`},
		// The material is not a path either: a person who puts it where the path goes does not see it again.
		{[]string{"credentials", "replace", "--credential", "c", "--material-file", canary}, ""},
	} {
		t.Run(strings.Join(tt.args, " ")+"/"+tt.input[:min(len(tt.input), 24)], func(t *testing.T) {
			command, err := parseControlCommandForTest(tt.args, strings.NewReader(tt.input), &bytes.Buffer{})
			if devcontract.ExitCode(err) != 2 {
				t.Fatalf("not a usage error: %v %+v", err, command)
			}
			if strings.Contains(err.Error(), canary) {
				t.Fatal("the error shows the material")
			}
			var out, diagnostics bytes.Buffer
			if code := runWithInput(context.Background(), tt.args, strings.NewReader(tt.input), &out, &diagnostics); code != 2 {
				t.Fatalf("exit %d, want 2", code)
			}
			if strings.Contains(out.String()+diagnostics.String(), canary) {
				t.Fatal("an output shows the material")
			}
		})
	}
}

// A flag that tries to take material is a flag that does not exist, and a refusal never says what it was given. Every command here would
// otherwise be complete, with its material on standard input, so that the flag is the only reason that it is refused.
func TestNoFlagArgumentOrVariableTakesMaterial(t *testing.T) {
	t.Setenv("OMNIVIEW_CREDENTIAL_MATERIAL", `{"token":"`+canary+`"}`)
	t.Setenv("CREDENTIAL_MATERIAL", `{"token":"`+canary+`"}`)
	t.Setenv("MATERIAL", canary)
	t.Setenv("TOKEN", canary)
	const input = `{"token":"from-standard-input"}`
	base := []string{"credentials", "create", "--type", "t", "--label", "l", "--material-file", "-"}
	command, err := parseControlCommandForTest(base, strings.NewReader(input), &bytes.Buffer{})
	if params, ok := command.params.(devcontrol.CredentialCreateParams); err != nil || !ok || params.Material["token"] != "from-standard-input" || len(params.Material) != 1 {
		t.Fatalf("the control is a complete command whose material is what standard input holds: %+v %v", command, err)
	}
	for _, extra := range [][]string{
		{"--material", canary}, {"--material=" + canary}, {"--token", canary}, {"--token=" + canary}, {"--value", canary}, {"--password=" + canary},
		{"--secret", canary}, {"--material-value", canary}, {"--field", "token=" + canary}, {"--" + canary}, {canary},
	} {
		for _, withJSON := range []bool{false, true} {
			args := append(append([]string{}, base...), extra...)
			if withJSON {
				args = append(args, "--json")
			}
			var out, diagnostics bytes.Buffer
			if code := runWithInput(context.Background(), args, strings.NewReader(input), &out, &diagnostics); code != 2 {
				t.Fatalf("%q was accepted: exit %d", extra, code)
			}
			if strings.Contains(out.String()+diagnostics.String(), canary) {
				t.Fatalf("%q was echoed: %s %s", extra, &out, &diagnostics)
			}
		}
	}
}

func TestCredentialMaterialComesFromAFileOrStandardInput(t *testing.T) {
	file := filepath.Join(t.TempDir(), "material.json")
	body := `{"username":"reader","token":"` + canary + `"}`
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	base := []string{"credentials", "create", "--type", "t", "--label", "l", "--material-file"}
	fromFile, err := parseControlCommandForTest(append(base, file), strings.NewReader("ignored"), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	fromInput, err := parseControlCommandForTest(append(base, "-"), strings.NewReader(body), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	for name, command := range map[string]controlCommand{"file": fromFile, "standard input": fromInput} {
		params, ok := command.params.(devcontrol.CredentialCreateParams)
		if !ok || len(params.Material) != 2 || params.Material["token"] != canary || params.Material["username"] != "reader" {
			t.Fatalf("%s: wrong material", name)
		}
		if strings.Contains(params.Material.String(), canary) {
			t.Fatalf("%s: the material shows itself", name)
		}
	}
}

// The bound is the largest input that is read: one byte more is refused, and nothing of it is kept in the refusal.
func TestCredentialMaterialIsReadUpToItsLimitOnly(t *testing.T) {
	data, err := materialInput().readBytes("-", strings.NewReader(strings.Repeat("a", 16)), 16)
	if err != nil || len(data) != 16 {
		t.Fatalf("material at the limit: %d bytes, %v", len(data), err)
	}
	_, err = materialInput().readBytes("-", strings.NewReader(strings.Repeat("a", 17)), 16)
	if devcontract.ExitCode(err) != 2 || strings.Contains(err.Error(), "aaa") {
		t.Fatalf("material over the limit: %v", err)
	}
	if _, err = materialInput().readBytes("-", nil, 16); devcontract.ExitCode(err) != 2 {
		t.Fatalf("no standard input: %v", err)
	}
}

// credentialAnswers are the results that the fake route gives, by operation.
func credentialAnswers() map[string]any {
	info := devcontrol.CredentialInfo{ID: "c1", Type: "core.bearer/v1", Label: "kind reader", Revision: 1, Status: "ready"}
	replaced, renamed := info, info
	replaced.Revision = 2
	renamed.Revision, renamed.Label = 2, "renamed"
	return map[string]any{
		"credentials.status": devcontrol.CredentialStoreStatus{Usable: true, Reason: "", Recovery: "none"},
		"credentials.declarations": devcontrol.CredentialDeclarations{
			Plugin: "kubernetes", Reason: "", MaxLabelBytes: 256,
			Types: []devcontrol.CredentialTypeDeclaration{{ID: "core.bearer/v1", Fields: []devcontrol.CredentialFieldDeclaration{
				{Name: "token", Secret: true, Required: true, Format: "bearer-token", Multiline: false, MaxBytes: 8192},
			}}},
			Slots: []devcontrol.CredentialSlotDeclaration{{Name: "access", Accepts: []string{"core.bearer/v1"}}},
		},
		"credentials.list": []devcontrol.CredentialInfo{replaced},
		"credentials.types": []devcontrol.CredentialTypeDeclaration{{ID: "core.bearer/v1", Fields: []devcontrol.CredentialFieldDeclaration{
			{Name: "token", Secret: true, Required: true, Format: "bearer-token", Multiline: false, MaxBytes: 8192},
		}}},
		"credentials.uses": []devcontrol.CredentialUse{
			{Kind: "binding", Plugin: "kubernetes", Connection: "kind-1", Slot: "access", Recipe: "", Status: "needs-attention"},
			{Kind: "input", Plugin: "fakevault", Connection: "", Slot: "vault", Recipe: "issue-1", Status: "ready"},
		},
		"credentials.create":  info,
		"credentials.replace": replaced,
		"credentials.rename":  renamed,
		"credentials.bindings": []devcontrol.CredentialBinding{
			{Plugin: "kubernetes", Connection: "kind-1", Slot: "access", Credential: "c1", Exists: true, Status: "ready"},
			{Plugin: "kubernetes", Connection: "kind-2", Slot: "access", Credential: "gone", Exists: false},
			{Plugin: "kubernetes", Connection: "kind-3", Damaged: true},
		},
		"credentials.bind":   devcontrol.CredentialBindingResult{Result: "restarted"},
		"credentials.unbind": devcontrol.CredentialBindingResult{Result: "next-start", StoppedMeanwhile: true},
		"credentials.reset":  devcontrol.CredentialStoreStatus{Usable: true, Reason: "", Recovery: "none"},
	}
}

func checkCredentialAnswer(t *testing.T, root, input string, args, want []string) {
	t.Helper()
	stdout, stderr, code := runCredentialCommand(t, root, input, args...)
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	for _, text := range want {
		if !strings.Contains(stdout, text) {
			t.Errorf("stdout lacks %q:\n%s", text, stdout)
		}
	}
	if strings.Contains(stdout, canary) || strings.HasPrefix(strings.TrimSpace(stdout), "{") {
		t.Fatalf("the answer is not for a person, or shows the material:\n%s", stdout)
	}
}

func TestCredentialCommandsPrintTheAnswersOfTheService(t *testing.T) {
	route := newCredentialRoute()
	route.results = credentialAnswers()
	root, requests := controlFixture(t, nil, route.handle)
	material := `{"token":"` + canary + `"}`
	for _, tt := range []struct {
		args  []string
		input string
		want  []string
	}{
		{[]string{"credentials", "status"}, "", []string{"credential store: usable"}},
		{[]string{"credentials", "declarations", "--plugin", "kubernetes"}, "", []string{"core.bearer/v1", "token (secret, required, format bearer-token", "access  takes core.bearer/v1"}},
		{[]string{"credentials", "list"}, "", []string{"ID", "c1", "kind reader", "ready", "2"}},
		{[]string{"credentials", "types"}, "", []string{"core.bearer/v1", "token (secret, required, format bearer-token"}},
		{[]string{"credentials", "uses", "--credential", "c1"}, "", []string{"PLUGIN", "kubernetes", "binding", "kind-1", "access", "needs-attention",
			"fakevault", "input", "vault", "issue-1", "ready"}},
		{[]string{"credentials", "create", "--type", "core.bearer/v1", "--label", "kind reader", "--material-file", "-"}, material,
			[]string{"created credential c1", "label:    kind reader", "revision: 1"}},
		{[]string{"credentials", "replace", "--credential", "c1", "--material-file", "-"}, material,
			[]string{"replaced the material of credential c1", "revision: 2"}},
		{[]string{"credentials", "rename", "--credential", "c1", "--label", "renamed"}, "", []string{"renamed credential c1", "label:    renamed"}},
		{[]string{"credentials", "delete", "--credential", "c1"}, "", []string{"deleted credential c1", "is not revoked at the service that issued it", "revoked by the host"}},
		{[]string{"credentials", "bindings", "--plugin", "kubernetes"}, "",
			[]string{"kind-1", "ready", "dangling: the credential no longer exists", "damaged record"}},
		{[]string{"credentials", "bind", "--plugin", "kubernetes", "--connection", "kind-1", "--slot", "access", "--credential", "c1", "--apply", "now"}, "",
			[]string{"restarted: the binding of connection kind-1 slot access is changed"}},
		{[]string{"credentials", "unbind", "--plugin", "kubernetes", "--connection", "kind-1", "--slot", "access", "--apply", "next-start"}, "",
			[]string{"next-start: the binding of connection kind-1 slot access is cleared", "stopped before it could be started again"}},
		{[]string{"credentials", "reset", "--yes", "--erase", devcontrol.CredentialEraseEverything}, "",
			[]string{"credential store reset", "credential store: usable"}},
	} {
		t.Run(tt.args[1], func(t *testing.T) { checkCredentialAnswer(t, root, tt.input, tt.args, tt.want) })
	}
	sent := credentialRequests(*requests)
	if len(sent) != 13 {
		t.Fatalf("the route received %d credential operations, want 13", len(sent))
	}
	// The material reached the route in the two requests that carry it, and in no other.
	for _, request := range sent {
		carries := strings.Contains(string(request.Params), canary)
		if carries != (request.Operation == "credentials.create" || request.Operation == "credentials.replace") {
			t.Fatalf("%s: the material is carried: %v", request.Operation, carries)
		}
	}
}

func TestCredentialListsSayWhenThereIsNothingToList(t *testing.T) {
	route := newCredentialRoute()
	route.results = map[string]any{
		"credentials.list": []devcontrol.CredentialInfo{}, "credentials.bindings": []devcontrol.CredentialBinding{},
		"credentials.types": []devcontrol.CredentialTypeDeclaration{}, "credentials.uses": []devcontrol.CredentialUse{},
		"credentials.declarations": devcontrol.CredentialDeclarations{Plugin: "kubernetes", Reason: "not-loaded"},
		"credentials.status":       devcontrol.CredentialStoreStatus{Usable: false, Reason: "custody-locked", Recovery: "retry", Advice: "Unlock your keyring."},
	}
	root, _ := controlFixture(t, nil, route.handle)
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"credentials", "list"}, "no credentials, stored or issued"},
		{[]string{"credentials", "types"}, "no types: no plugin that runs with credential support takes a type that a credential can be stored of"},
		{[]string{"credentials", "uses", "--credential", "c1"}, "credential c1 is used by nothing"},
		{[]string{"credentials", "bindings", "--plugin", "kubernetes"}, "no bindings for plugin kubernetes"},
		{[]string{"credentials", "declarations", "--plugin", "kubernetes"}, "no declarations: the plugin is not running with credential support"},
		{[]string{"credentials", "status"}, "reason:   custody-locked"},
		{[]string{"credentials", "status"}, "Unlock your keyring."},
	} {
		stdout, _, code := runCredentialCommand(t, root, "", tt.args...)
		if code != 0 || !strings.Contains(stdout, tt.want) {
			t.Fatalf("%v: exit %d, stdout %q", tt.args, code, stdout)
		}
	}
}

func TestBindingResultsAreToldInTheWordsOfTheirOutcome(t *testing.T) {
	route := newCredentialRoute()
	root, _ := controlFixture(t, nil, route.handle)
	args := []string{"credentials", "bind", "--plugin", "kubernetes", "--connection", "kind-1", "--slot", "access", "--credential", "c1", "--apply", "now"}
	for _, tt := range []struct {
		result devcontrol.CredentialBindingResult
		want   []string
	}{
		{devcontrol.CredentialBindingResult{Result: "unchanged"}, []string{"unchanged: the binding of connection kind-1 slot access was as asked already"}},
		{devcontrol.CredentialBindingResult{Result: "next-start"}, []string{"next-start: ", "is saved, and the connection takes it when it is next started"}},
		{devcontrol.CredentialBindingResult{Result: "restarted", Restart: &devcontrol.CredentialRestartFailure{
			Type: "omniview:plugin/start", Title: "Start failed", Status: 500, Detail: "The connection could not be started.", Code: "CONNECTION_START_FAILED",
		}}, []string{"restarted: ", "the start failed, and the binding is saved all the same: CONNECTION_START_FAILED: The connection could not be started."}},
	} {
		route.results["credentials.bind"] = tt.result
		stdout, stderr, code := runCredentialCommand(t, root, "", args...)
		if code != 0 || stderr != "" {
			t.Fatalf("%+v: exit %d, stderr %q", tt.result, code, stderr)
		}
		for _, want := range tt.want {
			if !strings.Contains(stdout, want) {
				t.Errorf("%+v: stdout lacks %q:\n%s", tt.result, want, stdout)
			}
		}
	}
}

func TestCredentialJSONOutputIsTheResponseEnvelope(t *testing.T) {
	route := newCredentialRoute()
	route.results["credentials.create"] = devcontrol.CredentialInfo{ID: "c1", Type: "core.bearer/v1", Label: "kind reader", Revision: 1, Status: "ready"}
	route.results["credentials.list"] = []devcontrol.CredentialInfo{{ID: "c1", Type: "core.bearer/v1", Label: "kind reader", Revision: 1, Status: "ready"}}
	root, _ := controlFixture(t, nil, route.handle)
	stdout, stderr, code := runCredentialCommand(t, root, `{"token":"`+canary+`"}`,
		"credentials", "create", "--type", "core.bearer/v1", "--label", "kind reader", "--material-file", "-", "--json")
	var response devcontract.Response
	var info devcontrol.CredentialInfo
	if code != 0 || stderr != "" || json.Unmarshal([]byte(stdout), &response) != nil || response.Status != "succeeded" || json.Unmarshal(response.Result, &info) != nil || info.ID != "c1" {
		t.Fatalf("exit %d, stderr %q, stdout %s", code, stderr, stdout)
	}
	stdout, _, code = runCredentialCommand(t, root, "", "credentials", "list", "--json")
	var infos []devcontrol.CredentialInfo
	if code != 0 || json.Unmarshal([]byte(stdout), &response) != nil || json.Unmarshal(response.Result, &infos) != nil || len(infos) != 1 || strings.Contains(stdout, "material") {
		t.Fatalf("a list is metadata in an envelope: exit %d, stdout %s", code, stdout)
	}
}

func TestCredentialRefusalsPrintTheCodeAndTheSentenceOfTheService(t *testing.T) {
	for _, tt := range []struct {
		code     string
		sentence string
		exit     int
	}{
		{"CREDENTIAL_TYPE_INVALID", "No running plugin takes that kind of credential. Choose one of the types that Omniview lists.", 2},
		{"CREDENTIAL_NOT_FOUND", "That credential no longer exists. Reload the list.", 3},
		{"CREDENTIAL_PLUGIN_NOT_BOUND", "The plugin is not running with credential support, so its credentials cannot be created or replaced.", 3},
		{"CREDENTIAL_KEYCHAIN_LOCKED", "The system keychain is locked, so credentials cannot be read or saved. Unlock it, then try again.", 5},
		{"CREDENTIAL_RESET_NOT_CONFIRMED", "Resetting the credential store erases every stored credential and binding of every plugin, so it must be asked for by name. Nothing was erased.", 2},
		{"CREDENTIAL_TIMEOUT", "The credential operation took too long. Try again.", 7},
	} {
		t.Run(tt.code, func(t *testing.T) {
			route := newCredentialRoute()
			route.failures["credentials.reset"] = devcontract.Fail(tt.exit, tt.code, tt.sentence)
			route.failures["credentials.list"] = route.failures["credentials.reset"]
			root, _ := controlFixture(t, nil, route.handle)
			for _, args := range [][]string{{"credentials", "list"}, {"credentials", "reset", "--yes"}} {
				stdout, stderr, code := runCredentialCommand(t, root, "", args...)
				if code != tt.exit || stdout != "" || stderr != tt.code+": "+tt.sentence+"\n" {
					t.Fatalf("%v: exit %d (want %d), stdout %q, stderr %q", args, code, tt.exit, stdout, stderr)
				}
			}
			stdout, stderr, code := runCredentialCommand(t, root, "", "credentials", "reset", "--yes", "--json")
			var failed devcontract.Response
			if code != tt.exit || stderr != "" || json.Unmarshal([]byte(stdout), &failed) != nil || failed.Error == nil || failed.Error.Code != tt.code || failed.Error.Message != tt.sentence {
				t.Fatalf("--json: exit %d, stderr %q, stdout %s", code, stderr, stdout)
			}
		})
	}
}

func TestCredentialMutationsReportAnAcceptedOperationWhenNotWaited(t *testing.T) {
	route := newCredentialRoute()
	route.results["credentials.delete"] = nil
	root, _ := controlFixture(t, nil, route.handle)
	stdout, stderr, code := runCredentialCommand(t, root, "", "credentials", "delete", "--credential", "c", "--wait=false")
	if code != 0 || stderr != "" || !strings.Contains(stdout, "accepted: operation op-credentials.delete") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	stdout, _, code = runCredentialCommand(t, root, "", "credentials", "delete", "--credential", "c", "--wait=false", "--json")
	var accepted devcontract.Response
	if code != 0 || json.Unmarshal([]byte(stdout), &accepted) != nil || accepted.Status != "accepted" || accepted.OperationID == "" {
		t.Fatalf("exit %d, stdout %s", code, stdout)
	}
}

func TestCredentialWaitThatTimesOutNamesTheOperation(t *testing.T) {
	root, _ := controlFixture(t, nil)
	stdout, stderr, code := runCredentialCommand(t, root, "", "credentials", "delete", "--credential", "c", "--timeout", "10ms")
	if code != 7 || stdout != "" || !strings.Contains(stderr, "timeout: ") || !strings.Contains(stderr, "operation op-1 may still be running") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// The reset is asked for twice: by name, as the service requires, and by --yes, as the command requires. The service's refusal is its own
// answer for a name that is missing or wrong, and is told in its words.
func TestCredentialResetNeedsBothConfirmations(t *testing.T) {
	route := newCredentialRoute()
	route.results["credentials.reset"] = devcontrol.CredentialStoreStatus{Usable: true, Reason: "", Recovery: "none"}
	root, requests := controlFixture(t, nil, route.handle)
	_, stderr, code := runCredentialCommand(t, root, "", "credentials", "reset", "--erase", devcontrol.CredentialEraseEverything)
	if code != 2 || !strings.Contains(stderr, "--yes") || len(*requests) != 0 {
		t.Fatalf("without --yes: exit %d, stderr %q, requests %d", code, stderr, len(*requests))
	}
	route.failures["credentials.reset"] = devcontract.Fail(2, "CREDENTIAL_RESET_NOT_CONFIRMED", "Resetting the credential store erases every stored credential and binding of every plugin, so it must be asked for by name. Nothing was erased.")
	_, stderr, code = runCredentialCommand(t, root, "", "credentials", "reset", "--yes")
	if code != 2 || !strings.HasPrefix(stderr, "CREDENTIAL_RESET_NOT_CONFIRMED: ") {
		t.Fatalf("without the name: exit %d, stderr %q", code, stderr)
	}
	delete(route.failures, "credentials.reset")
	stdout, _, code := runCredentialCommand(t, root, "", "credentials", "reset", "--yes", "--erase", devcontrol.CredentialEraseEverything)
	if code != 0 || !strings.Contains(stdout, "credential store reset") {
		t.Fatalf("with both: exit %d, stdout %q", code, stdout)
	}
	sent := credentialRequests(*requests)
	if len(sent) != 2 || string(sent[0].Params) != `{"erase":""}` || string(sent[1].Params) != `{"erase":"every-stored-credential-and-binding-of-every-plugin"}` {
		t.Fatalf("the name is forwarded as given: %+v", sent)
	}
}

// A reset says what it could not revoke before it erased the journal that recorded it: how many leases of the issuers that revoke, and until
// when the last can be valid. Apart from them it says the leases that could never be revoked, which it does not count as lost, so that a reset
// that lost no revocation is not read as one that left nothing that can be valid. It says nothing when there was none of either.
func TestCredentialResetSaysWhatItCouldNotRevoke(t *testing.T) {
	until := time.Date(2031, time.April, 5, 6, 7, 8, 0, time.UTC)
	for name, tt := range map[string]struct {
		status devcontrol.CredentialStoreStatus
		said   string
	}{
		"nothing to say": {devcontrol.CredentialStoreStatus{Usable: true, Reason: "", Recovery: "none"}, ""},
		"one lease": {
			devcontrol.CredentialStoreStatus{Usable: true, Reason: "", Recovery: "none", Unrevoked: 1, UnrevokedUntil: &until},
			"1 lease of an issuer that revokes could not be confirmed revoked before the store was erased, and nothing records it any more; the last can be valid until 2031-04-05T06:07:08Z\n",
		},
		"two leases": {
			devcontrol.CredentialStoreStatus{Usable: true, Reason: "", Recovery: "none", Unrevoked: 2, UnrevokedUntil: &until},
			"2 leases of issuers that revoke could not be confirmed revoked before the store was erased, and nothing records them any more; the last can be valid until 2031-04-05T06:07:08Z\n",
		},
		"no instant known": {
			devcontrol.CredentialStoreStatus{Usable: true, Reason: "", Recovery: "none", Unrevoked: 3, UnrevokedUntil: nil},
			"3 leases of issuers that revoke could not be confirmed revoked before the store was erased, and nothing records them any more\n",
		},
		"one lease that could never be revoked, and none lost": {
			devcontrol.CredentialStoreStatus{Usable: true, Reason: "", Recovery: "none", Unrevocable: 1, UnrevocableUntil: &until},
			"1 lease that could never be revoked (the issuer cannot revoke it, or the host gave up on it) is not counted as lost, and can be valid until it expires; the last can be valid until 2031-04-05T06:07:08Z\n",
		},
		"leases that could never be revoked, and no instant known": {
			devcontrol.CredentialStoreStatus{Usable: true, Reason: "", Recovery: "none", Unrevocable: 2, UnrevocableUntil: nil},
			"2 leases that could never be revoked (the issuer cannot revoke them, or the host gave up on them) are not counted as lost, and can be valid until they expire\n",
		},
		"both": {
			devcontrol.CredentialStoreStatus{Usable: true, Reason: "", Recovery: "none", Unrevoked: 1, UnrevokedUntil: &until, Unrevocable: 2, UnrevocableUntil: &until},
			"1 lease of an issuer that revokes could not be confirmed revoked before the store was erased, and nothing records it any more; the last can be valid until 2031-04-05T06:07:08Z\n" +
				"2 leases that could never be revoked (the issuer cannot revoke them, or the host gave up on them) are not counted as lost, and can be valid until they expire; the last can be valid until 2031-04-05T06:07:08Z\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			route := newCredentialRoute()
			route.results["credentials.reset"] = tt.status
			root, _ := controlFixture(t, nil, route.handle)

			stdout, stderr, code := runCredentialCommand(t, root, "", "credentials", "reset", "--yes", "--erase", devcontrol.CredentialEraseEverything)

			if code != 0 || stderr != "" || !strings.Contains(stdout, "credential store reset: every stored credential and binding of every plugin was erased\n") {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
			if tt.said == "" && (strings.Contains(stdout, "could not be confirmed revoked") || strings.Contains(stdout, "could never be revoked")) {
				t.Fatalf("it says what there was not: %q", stdout)
			}
			if tt.said != "" && !strings.Contains(stdout, tt.said) {
				t.Fatalf("it does not say what it lost: %q", stdout)
			}
		})
	}
}

// Development control exists only in a development instance, and its descriptor says so. A command that finds anything else at the
// discovered endpoint sends nothing to it.
func TestCredentialCommandsRefuseAnInstanceThatIsNotADevelopmentInstance(t *testing.T) {
	route := newCredentialRoute()
	root, requests := controlFixture(t, func(d *devcontract.InstanceDescriptor) { d.Kind = "production" }, route.handle)
	for _, args := range [][]string{
		{"credentials", "status"},
		{"credentials", "list"},
		{"credentials", "create", "--type", "t", "--label", "l", "--material-file", "-"},
		{"credentials", "bind", "--plugin", "p", "--connection", "c", "--slot", "s", "--credential", "k", "--apply", "now"},
		{"credentials", "reset", "--yes", "--erase", devcontrol.CredentialEraseEverything},
	} {
		stdout, stderr, code := runCredentialCommand(t, root, `{"token":"`+canary+`"}`, args...)
		if code != 4 || stdout != "" || !strings.HasPrefix(stderr, "stale_target: ") || strings.Contains(stderr, canary) {
			t.Fatalf("%v: exit %d, stdout %q, stderr %q", args, code, stdout, stderr)
		}
	}
	if len(credentialRequests(*requests)) != 0 || len(*requests) != 5 {
		t.Fatalf("a credential operation reached an instance that is not a development instance: %+v", *requests)
	}
}

// Nothing a credentials command prints, in any mode and for any answer, holds the material that was given to it.
func TestNoCredentialCommandPrintsTheMaterial(t *testing.T) {
	material := `{"token":"` + canary + `"}`
	route := newCredentialRoute()
	route.results["credentials.create"] = devcontrol.CredentialInfo{ID: "c1", Type: "t", Label: "l", Revision: 1, Status: "ready"}
	route.results["credentials.replace"] = devcontrol.CredentialInfo{ID: "c1", Type: "t", Label: "l", Revision: 2, Status: "ready"}
	root, requests := controlFixture(t, nil, route.handle)
	for _, failing := range []bool{false, true} {
		if failing {
			failure := devcontract.Fail(2, "CREDENTIAL_FIELD_MISSING", `The field "token" is required. Enter a value for it.`)
			route.failures["credentials.create"], route.failures["credentials.replace"] = failure, failure
		}
		for _, mode := range [][]string{nil, {"--json"}, {"--wait=false"}, {"--wait=false", "--json"}} {
			for _, args := range [][]string{
				{"credentials", "create", "--type", "t", "--label", "l", "--material-file", "-"},
				{"credentials", "replace", "--credential", "c1", "--material-file", "-"},
			} {
				stdout, stderr, _ := runCredentialCommand(t, root, material, append(append([]string{}, args...), mode...)...)
				if strings.Contains(stdout+stderr, canary) {
					t.Fatalf("%v %v (failing %v) printed the material:\n%s\n%s", args, mode, failing, stdout, stderr)
				}
			}
		}
	}
	for _, request := range credentialRequests(*requests) {
		if strings.Count(string(request.Params), canary) != 1 {
			t.Fatalf("%s: the material is sent once and as it was given: %s", request.Operation, request.Params)
		}
	}
}

func TestPrintableShowsNoControlCharacter(t *testing.T) {
	if got := printable("a\x1b[31mred\x00\n\tb"); got != "a?[31mred???b" {
		t.Fatalf("printable %q", got)
	}
}

// A command that cannot write its answer does not exit as if it had. The host has handled the request by then, and the command says so.
func TestCredentialAnswerThatCannotBeWrittenIsAFailure(t *testing.T) {
	route := newCredentialRoute()
	route.results = credentialAnswers()
	root, _ := controlFixture(t, nil, route.handle)
	for _, args := range [][]string{
		{"credentials", "status"},
		{"credentials", "list"},
		{"credentials", "bindings", "--plugin", "kubernetes"},
		{"credentials", "delete", "--credential", "c1"},
		{"credentials", "delete", "--credential", "c1", "--wait=false"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var diagnostics bytes.Buffer
			code := runWithInput(context.Background(), append(args, "--workspace", root), strings.NewReader(""), fullOutput{}, &diagnostics)
			if code != 5 || !strings.Contains(diagnostics.String(), "output_failed") {
				t.Fatalf("exit %d, diagnostics %q", code, diagnostics.String())
			}
		})
	}
}

// fullOutput is a standard output that accepts nothing.
type fullOutput struct{}

func (fullOutput) Write([]byte) (int, error) { return 0, errors.New("no space left on device") }
