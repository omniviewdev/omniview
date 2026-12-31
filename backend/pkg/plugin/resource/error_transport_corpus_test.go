package resource

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Optional artifact is consumed by the runtime parser transport acceptance test. The first cases are what a provider says, and the host
// tells back; the last are what the host itself refuses a start with (connection_life_credentials.go), which no provider can say: the corpus holds
// them so that the parser's reading of their words is held to what the host says.
func TestC02ErrorTransportCorpus(t *testing.T) {
	cases := []struct {
		code, uri string
		status    int
	}{{"FORBIDDEN", "omniview:resource/forbidden", 403}, {"UNAUTHORIZED", "omniview:resource/unauthorized", 401}, {"INVALID_REQUEST", "omniview:validation", 400}, {"UNSUPPORTED", "omniview:not-implemented", 501}, {"PARTIAL_RESULT", "omniview:resource/partial", 422}, {"RESOURCE_LIMIT", "omniview:resource/limit", 429}, {"RESET_REQUIRED", "omniview:resource/reset-required", 409}, {"PROVIDER_ERROR", "omniview:resource/provider-error", 502}, {"CANCELLED", "omniview:cancelled", 499}}
	var corpus []map[string]any
	for _, tc := range cases {
		t.Run(tc.code, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			provider := &mockProvider{}
			provider.setCatalog(func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
				return resource.Catalog{}, &resource.ResourceOperationError{Code: tc.code, Title: "secret-title", Message: "secret-detail"}
			})
			registerMockPlugin(ctrl, "neutral", setupGRPCProvider(t, provider))
			_, err := ctrl.Catalog(testInvocationContext(), "neutral", resource.CatalogRequest{Route: resource.AccessRoute{Connection: "route"}})
			app := requireAppError(t, err)
			if app.Code != tc.code || app.Type != tc.uri || app.Status != tc.status || app.RequestID == "" {
				t.Fatalf("lost actual transport error: %s", app.Error())
			}
			if (tc.code == "FORBIDDEN" || tc.code == "UNAUTHORIZED" || tc.code == "PROVIDER_ERROR") && strings.Contains(app.Error(), "secret") {
				t.Fatal("unsafe actual transport error")
			}
			corpus = append(corpus, map[string]any{"wire": app.Error(), "code": tc.code, "class": apperror.ClassOf(tc.code), "type": tc.uri, "status": tc.status})
		})
	}
	for _, host := range []struct {
		code    string
		refusal CredentialRefusalError
	}{
		{apperror.CodeCredentialStoreUnreadable, ErrCredentialStoreUnreadable},
		{apperror.CodeCredentialRecordDamaged, ErrCredentialRecordDamaged},
		{apperror.CodeCredentialRemovalListUnusable, ErrCredentialRemovalListUnusable},
		{apperror.CodeCredentialIssuerUnavailable, ErrCredentialIssuerUnavailable},
		{apperror.CodeCredentialUnusable, ErrCredentialUnusable},
	} {
		t.Run(host.code, func(t *testing.T) {
			app := apperror.ForResource(credentialRefusal(t.Context(), host.refusal), "host-request")
			if app.Code != host.code || app.Type != apperror.TypeCredentialStoreUnavailable || app.Status != 424 || app.RequestID == "" {
				t.Fatalf("lost the host's own refusal: %s", app.Error())
			}
			corpus = append(corpus, map[string]any{"wire": app.Error(), "code": host.code, "class": app.Class, "type": app.Type, "status": app.Status})
		})
	}
	if path := os.Getenv("C02_ERROR_CORPUS"); path != "" {
		encoded, err := json.Marshal(corpus)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, encoded, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
