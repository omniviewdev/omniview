package apperror

import (
	"strings"
	"testing"

	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A start that fails because the credential store cannot be read has a class of its own, with a sentence of the class that no
// provider text replaces, and the failure of a plugin that wants a sign-in keeps the class that it had.
func TestAnUnreadableCredentialStoreIsItsOwnClassWithTheSentenceOfTheClass(t *testing.T) {
	got := ForResource(&resource.ResourceOperationError{
		Code: CodeCredentialStoreUnreadable, Title: "Provider title", Message: "Provider detail",
	}, "request-1")
	wire := got.Error()
	if got.Code != "CREDENTIAL_STORE_UNREADABLE" || got.Type != TypeCredentialStoreUnavailable || got.Status != 424 {
		t.Fatalf("wrong class for an unreadable store: %s", wire)
	}
	if strings.Contains(wire, "Provider") {
		t.Fatalf("a provider's text replaced the sentence of the class: %s", wire)
	}
	if got.Title != "Credentials unavailable" || !strings.Contains(got.Detail, "credential store cannot be read") {
		t.Fatalf("the sentence does not say what is wrong: %s", wire)
	}
	if got.RequestID != "request-1" {
		t.Fatalf("correlation is host-owned: %s", wire)
	}

	unauthorized := ForResource(&resource.ResourceOperationError{Code: "UNAUTHORIZED", Title: "Provider title", Message: "Provider detail"}, "request-1")
	if unauthorized.Code != "UNAUTHORIZED" || unauthorized.Status != 401 || unauthorized.Title != "Authentication required" {
		t.Fatalf("the class of a plugin that wants a sign-in changed: %s", unauthorized.Error())
	}
}

// A start that fails because a record that its credentials need is damaged has a class of its own too, told apart from the store that
// cannot be read and from the credential that is required, with a sentence of the class that no provider text replaces: it says what
// to do, which is to remove the damaged record, and it names no action that does not exist.
func TestADamagedCredentialRecordIsItsOwnClassWithTheSentenceOfTheClass(t *testing.T) {
	got := ForResource(&resource.ResourceOperationError{
		Code: CodeCredentialRecordDamaged, Title: "Provider title", Message: "Provider detail", Suggestions: []string{"Provider suggestion"},
	}, "request-1")
	wire := got.Error()
	if got.Code != "CREDENTIAL_RECORD_DAMAGED" || got.Type != TypeCredentialStoreUnavailable || got.Status != 424 {
		t.Fatalf("wrong class for a damaged record: %s", wire)
	}
	if strings.Contains(wire, "Provider") {
		t.Fatalf("a provider's text replaced the sentence of the class: %s", wire)
	}
	if got.Title != "Credential damaged" || !strings.Contains(got.Detail, "is damaged and cannot be read") ||
		!strings.Contains(got.Detail, "Delete the damaged credential, or clear the connection's credential") {
		t.Fatalf("the sentence does not say what is wrong and what to do: %s", wire)
	}
	unreadable := ForResource(&resource.ResourceOperationError{Code: CodeCredentialStoreUnreadable, Title: "t", Message: "m"}, "request-1")
	if got.Detail == unreadable.Detail || got.Code == unreadable.Code {
		t.Fatalf("a damaged record is told as a store that cannot be read: %s", wire)
	}
	if strings.Contains(strings.ToLower(got.Detail), "reset") {
		t.Fatalf("the sentence names an action that does not exist: %s", got.Detail)
	}
}

// A start that fails because the list of the removals of bindings that are owed cannot be used has a class of its own too, told apart
// from the store that cannot be read (which it can) and from a record that is damaged, with a sentence of the class that no provider
// text replaces: it says what is wrong, and names no action that does not exist.
func TestAnUnusableListOfRemovalsOwedIsItsOwnClassWithTheSentenceOfTheClass(t *testing.T) {
	got := ForResource(&resource.ResourceOperationError{
		Code: CodeCredentialRemovalListUnusable, Title: "Provider title", Message: "Provider detail", Suggestions: []string{"Provider suggestion"},
	}, "request-1")
	wire := got.Error()
	if got.Code != "CREDENTIAL_REMOVAL_LIST_UNUSABLE" || got.Type != TypeCredentialStoreUnavailable || got.Status != 424 {
		t.Fatalf("wrong class for a list of removals that cannot be used: %s", wire)
	}
	if strings.Contains(wire, "Provider") {
		t.Fatalf("a provider's text replaced the sentence of the class: %s", wire)
	}
	if got.Title != "Credential bindings unavailable" || !strings.Contains(got.Detail, "cannot use the list of removed connections") {
		t.Fatalf("the sentence does not say what is wrong: %s", wire)
	}
	unreadable := ForResource(&resource.ResourceOperationError{Code: CodeCredentialStoreUnreadable, Title: "t", Message: "m"}, "request-1")
	damaged := ForResource(&resource.ResourceOperationError{Code: CodeCredentialRecordDamaged, Title: "t", Message: "m"}, "request-1")
	if got.Detail == unreadable.Detail || got.Code == unreadable.Code || got.Detail == damaged.Detail || got.Code == damaged.Code {
		t.Fatalf("a list that cannot be used is told as a store that cannot be read or a record that is damaged: %s", wire)
	}
	if strings.Contains(got.Detail, "store cannot be read") {
		t.Fatalf("the sentence says that the store cannot be read, which it can: %s", got.Detail)
	}
	if strings.Contains(strings.ToLower(got.Detail), "reset") {
		t.Fatalf("the sentence names an action that does not exist: %s", got.Detail)
	}
}

// A start that fails because the plugin that issues a credential of the connection is not running has a class of its own too, told
// apart from the store that cannot be read, the record that is damaged and the list that cannot be used, with a sentence of the class
// that no provider text replaces: it says what is wrong and what to do, and the recovery is to connect again.
func TestAnUnavailableCredentialIssuerIsItsOwnClassWithTheSentenceOfTheClass(t *testing.T) {
	got := ForResource(&resource.ResourceOperationError{
		Code: CodeCredentialIssuerUnavailable, Title: "Provider title", Message: "Provider detail", Suggestions: []string{"Provider suggestion"},
	}, "request-1")
	wire := got.Error()
	if got.Code != "CREDENTIAL_ISSUER_UNAVAILABLE" || got.Type != TypeCredentialStoreUnavailable || got.Status != 424 || got.Recovery != "reconnect" {
		t.Fatalf("wrong class for an issuer that is not running: %s", wire)
	}
	if strings.Contains(wire, "Provider") {
		t.Fatalf("a provider's text replaced the sentence of the class: %s", wire)
	}
	if got.Title != "Credential issuer unavailable" || !strings.Contains(got.Detail, "is not running") || !strings.Contains(got.Detail, "connect again") {
		t.Fatalf("the sentence does not say what is wrong and what to do: %s", wire)
	}
	if got.RequestID != "request-1" {
		t.Fatalf("correlation is host-owned: %s", wire)
	}
	for _, other := range []string{CodeCredentialStoreUnreadable, CodeCredentialRecordDamaged, CodeCredentialRemovalListUnusable} {
		told := ForResource(&resource.ResourceOperationError{Code: other, Title: "t", Message: "m"}, "request-1")
		if got.Detail == told.Detail || got.Code == told.Code || got.Title == told.Title {
			t.Fatalf("an issuer that is not running is told as %s: %s", other, wire)
		}
	}
}

// A start that fails because the connection now points at another server than the one its credential was approved for has a class of
// its own, with a sentence of the class that no provider text replaces: it says what happened and that binding the credential again
// approves the new server.
func TestACredentialThatWasApprovedForAnotherServerIsItsOwnClassWithTheSentenceOfTheClass(t *testing.T) {
	got := ForResource(&resource.ResourceOperationError{
		Code: CodeCredentialTargetMismatch, Title: "Provider title", Message: "Provider detail", Suggestions: []string{"Provider suggestion"},
	}, "request-1")
	wire := got.Error()
	if got.Code != "CREDENTIAL_TARGET_MISMATCH" || got.Type != TypeCredentialStoreUnavailable || got.Status != 424 || got.Recovery != "none" {
		t.Fatalf("wrong class for a credential that was approved for another server: %s", wire)
	}
	if strings.Contains(wire, "Provider") {
		t.Fatalf("a provider's text replaced the sentence of the class: %s", wire)
	}
	if got.Title != "Credential not approved for this server" || !strings.Contains(got.Detail, "points at a different server") ||
		!strings.Contains(got.Detail, "bind the credential to the connection again") {
		t.Fatalf("the sentence does not say what happened and what to do: %s", wire)
	}
	for _, other := range []string{CodeCredentialStoreUnreadable, CodeCredentialRecordDamaged, CodeCredentialIssuerUnavailable} {
		told := ForResource(&resource.ResourceOperationError{Code: other, Title: "t", Message: "m"}, "request-1")
		if got.Detail == told.Detail || got.Code == told.Code || got.Title == told.Title {
			t.Fatalf("a credential that was approved for another server is told as %s: %s", other, wire)
		}
	}
}

// A start that fails because the issuer of the connection's credential did not attest the server that the connection points at has a
// class of its own, told apart from the one of a credential that was approved for another server: binding the credential again does not
// change what the issuer attested, so its sentence says that the credential is not valid for the server and never tells the person to
// bind it again.
func TestACredentialThatItsIssuerDidNotMakeForTheServerIsItsOwnClassAndNeverAdvisesBindingAgain(t *testing.T) {
	got := ForResource(&resource.ResourceOperationError{
		Code: CodeCredentialAudienceMismatch, Title: "Provider title", Message: "Provider detail", Suggestions: []string{"Provider suggestion"},
	}, "request-1")
	wire := got.Error()
	if got.Code != "CREDENTIAL_AUDIENCE_MISMATCH" || got.Type != TypeCredentialStoreUnavailable || got.Status != 424 || got.Recovery != "none" {
		t.Fatalf("wrong class for a credential that its issuer did not make for the server: %s", wire)
	}
	if strings.Contains(wire, "Provider") {
		t.Fatalf("a provider's text replaced the sentence of the class: %s", wire)
	}
	if got.Title != "Credential not valid for this server" || !strings.Contains(got.Detail, "is not valid for the server") ||
		!strings.Contains(got.Detail, "does not change that") {
		t.Fatalf("the sentence does not say what is wrong: %s", wire)
	}
	if strings.Contains(got.Detail, "approve") || strings.Contains(got.Detail, "bind the credential") {
		t.Fatalf("the sentence advises what cannot help: %s", wire)
	}
	pinned := ForResource(&resource.ResourceOperationError{Code: CodeCredentialTargetMismatch, Title: "t", Message: "m"}, "request-1")
	if got.Detail == pinned.Detail || got.Code == pinned.Code || got.Title == pinned.Title {
		t.Fatalf("a credential that its issuer did not make for the server is told as one that was approved for another: %s", wire)
	}
}

// A start that fails because a credential of the connection cannot be served as it is, and no start ends that, has a class of its own:
// told as the plugin's UNAUTHORIZED it asks a person to sign in to a connection whose cause is the credential. Its sentence names no
// cause and points at the Credentials page, which says which it is.
func TestACredentialThatCannotBeServedIsItsOwnClassAndAsksNobodyToSignIn(t *testing.T) {
	got := ForResource(&resource.ResourceOperationError{
		Code: CodeCredentialUnusable, Title: "Provider title", Message: "Provider detail", Suggestions: []string{"Provider suggestion"},
	}, "request-1")
	wire := got.Error()
	if got.Code != "CREDENTIAL_UNUSABLE" || got.Type != TypeCredentialStoreUnavailable || got.Status != 424 || got.Recovery != "none" {
		t.Fatalf("wrong class for a credential that cannot be served: %s", wire)
	}
	if strings.Contains(wire, "Provider") {
		t.Fatalf("a provider's text replaced the sentence of the class: %s", wire)
	}
	if got.Title != "Credential can't be used" || !strings.Contains(got.Detail, "Credentials page") || strings.Contains(strings.ToLower(got.Detail), "sign in") {
		t.Fatalf("the sentence does not say what is wrong, or asks for a sign-in: %s", wire)
	}
	unauthorized := ForResource(&resource.ResourceOperationError{Code: "UNAUTHORIZED", Title: "t", Message: "m"}, "request-1")
	if got.Code == unauthorized.Code || got.Detail == unauthorized.Detail || got.Status == unauthorized.Status {
		t.Fatalf("a credential that cannot be served is told as the plugin's sign-in: %s", wire)
	}
}
