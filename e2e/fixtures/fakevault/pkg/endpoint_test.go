package main

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// startEndpoint serves the endpoint of a vault on a free port of the loopback interface, and returns a client that trusts the certificate that
// the endpoint wrote to the file, as a consumer is told to.
func startEndpoint(t *testing.T) (*vault, *clock, *endpoint, *http.Client) {
	t.Helper()
	v, moving, _ := newTestVault()
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	e, err := serveEndpoint(v, 0, caFile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	authority, err := os.ReadFile(caFile)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(authority) {
		t.Fatal("the file holds no certificate")
	}
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12, Time: moving.Now}}
	t.Cleanup(transport.CloseIdleConnections)
	return v, moving, e, &http.Client{Transport: transport, Timeout: 10 * time.Second}
}

// present makes a request to the endpoint that carries the token as a bearer, and returns the status and the body.
func present(t *testing.T, client *http.Client, origin, path, token string) (int, string) {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, origin+path, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, string(body)
}

func TestTheEndpointListensOnTheLoopbackAndNothingElse(t *testing.T) {
	v, _, _, _ := startEndpoint(t)
	address, err := url.Parse(v.origin)
	if err != nil || address.Scheme != "https" {
		t.Fatalf("origin %q: %v", v.origin, err)
	}
	host, _, err := net.SplitHostPort(address.Host)
	if err != nil || host != "127.0.0.1" || !net.ParseIP(host).IsLoopback() {
		t.Fatalf("the endpoint listens at %q", address.Host)
	}
}

// forms are the ways that a token could be written: as it is, without its prefix, and as the digest that the vault knows it by. No answer of the
// endpoint holds any of them.
func forms(token string) []string {
	digest := sha256.Sum256([]byte(token))
	return []string{token, strings.TrimPrefix(token, tokenPrefix), hex.EncodeToString(digest[:]), base64.StdEncoding.EncodeToString(digest[:])}
}

func echoesNone(t *testing.T, shown, token string) {
	t.Helper()
	for _, form := range forms(token) {
		if strings.Contains(shown, form) {
			t.Fatalf("an answer echoes the token, or what stands for it: %s", shown)
		}
	}
}

// Any path is a presentation: a consumer asks for what it asks of a server, and what it presented is what is told.
func TestTheEndpointSaysWhichTokenWasPresentedAndNeverEchoesIt(t *testing.T) {
	v, moving, _, client := startEndpoint(t)
	_, token := issued(t, v, "renewable", 0)
	code, body := present(t, client, v.origin, "/version", token)
	var told answer
	if err := json.Unmarshal([]byte(body), &told); err != nil || code != http.StatusOK || !told.Issued || told.Expired || told.ID == "" ||
		told.Candidate != "renewable" || !told.Renewable || told.Expires == nil || !told.Expires.Equal(moving.Now().Add(tokenLife)) {
		t.Fatalf("a token that the vault issued: %d %s %v", code, body, err)
	}
	echoesNone(t, body, token)
}

// A token that the vault did not issue, and no token, are told as they are: not issued, with nothing of any token.
func TestTheEndpointRefusesATokenItDidNotIssueAndOneThatNoOneGave(t *testing.T) {
	v, _, _, client := startEndpoint(t)
	for name, presented := range map[string]string{"another token": "fv.not-a-token-of-the-vault", "no token": ""} {
		code, body := present(t, client, v.origin, "/api", presented)
		if code != http.StatusUnauthorized || (presented != "" && strings.Contains(body, presented)) || !strings.Contains(body, `"issued":false`) || strings.Contains(body, `"id"`) {
			t.Fatalf("%s: %d %s", name, code, body)
		}
	}
}

// A token that expired is told as expired, with its ID and its expiry: it was issued, and it no longer authenticates.
func TestTheEndpointTellsATokenThatExpired(t *testing.T) {
	v, moving, _, client := startEndpoint(t)
	_, token := issued(t, v, "fixed", 0)
	id := v.verify([]byte(token), "/").ID
	moving.advance(tokenLife + time.Second)
	code, body := present(t, client, v.origin, "/apis", token)
	var told answer
	if err := json.Unmarshal([]byte(body), &told); err != nil || code != http.StatusUnauthorized || !told.Issued || !told.Expired || told.ID != id {
		t.Fatalf("a token that expired: %d %s %v", code, body, err)
	}
	echoesNone(t, body, token)
}

// The endpoint keeps what was presented, by ID and never by token, and says so on a path of its own.
func TestTheEndpointKeepsWhatWasPresentedByID(t *testing.T) {
	v, moving, _, client := startEndpoint(t)
	_, token := issued(t, v, "fixed", 0)
	id := v.verify([]byte(token), "/").ID
	present(t, client, v.origin, "/version", token)
	present(t, client, v.origin, "/api", "fv.not-a-token-of-the-vault")
	moving.advance(tokenLife + time.Second)
	present(t, client, v.origin, "/apis", token)
	code, body := present(t, client, v.origin, presentedPath, "")
	var kept struct {
		Presented []presentation `json:"presented"`
	}
	if err := json.Unmarshal([]byte(body), &kept); err != nil || code != http.StatusOK || len(kept.Presented) != 4 {
		t.Fatalf("what was presented: %d %s %v", code, body, err)
	}
	if first, last := kept.Presented[1], kept.Presented[3]; first.ID != id || first.Path != "/version" || !first.Issued || last.ID != id || !last.Expired || last.Path != "/apis" {
		t.Fatalf("what was presented: %+v", kept.Presented)
	}
	echoesNone(t, body, token)
}

// A client that is told to trust the certificate that the endpoint wrote to a file, which stays where it is when the endpoint starts again, trusts the
// endpoint, and a client that is not told refuses it: the certificate is nobody's but the endpoint's.
func TestTheCertificateIsTheEndpointsOwnAndIsWhatTheFileAndThePathServe(t *testing.T) {
	v, moving, _, client := startEndpoint(t)
	if code, body := present(t, client, v.origin, caPath, ""); code != http.StatusOK || !strings.HasPrefix(body, "-----BEGIN CERTIFICATE-----") ||
		strings.Contains(body, "PRIVATE KEY") {
		t.Fatalf("the certificate: %d %s", code, body)
	}
	untrusting := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, Time: moving.Now}}, Timeout: 10 * time.Second}
	t.Cleanup(untrusting.CloseIdleConnections)
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, v.origin+"/", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	response, err := untrusting.Do(request)
	if err == nil {
		_ = response.Body.Close()
		t.Fatal("a client that was not told to trust the certificate trusted it")
	}
	var unknown x509.UnknownAuthorityError
	if !errors.As(err, &unknown) {
		t.Fatalf("a client that was not told to trust the certificate refused it for another reason than that it is nobody's: %v", err)
	}
}

func TestListenPort(t *testing.T) {
	for text, want := range map[string]int{"": defaultPort, "0": 0, "18201": 18201, "65535": 65535} {
		if got, err := listenPort(text); err != nil || got != want {
			t.Errorf("%q: %d %v", text, got, err)
		}
	}
	for _, text := range []string{"-1", "65536", "abc", "1.5", "18200 ", "0x10"} {
		if _, err := listenPort(text); err == nil || strings.Contains(err.Error(), text) {
			t.Errorf("%q: %v", text, err)
		}
	}
}

func TestTheEndpointNamesTheSettingWhenItsPortIsTaken(t *testing.T) {
	var listen net.ListenConfig
	taken, err := listen.Listen(t.Context(), "tcp4", net.JoinHostPort(loopbackHost, "0"))
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	v, _, _ := newTestVault()
	_, portText, err := net.SplitHostPort(taken.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	_, err = serveEndpoint(v, port, "")
	if err == nil || !strings.Contains(err.Error(), portEnvironment) {
		t.Fatalf("%v", err)
	}
	if _, err = serveEndpoint(v, 0, filepath.Join(t.TempDir(), "absent", "ca.pem")); err == nil || !strings.Contains(err.Error(), caFileEnvironment) {
		t.Fatalf("%v", err)
	}
}

// A token that was revoked is told as revoked, with its ID, and no longer authenticates; the path of the endpoint that lists them says which
// were revoked, by ID and never by token.
func TestTheEndpointTellsATokenThatWasRevokedAndListsWhatWasRevoked(t *testing.T) {
	v, _, _, client := startEndpoint(t)
	result, err := v.issueExplicit(t.Context(), credential.IssueRequest{IssuerID: explicitIssuerID, CandidateKey: "fixed", MaxTTL: 0})
	if err != nil {
		t.Fatal(err)
	}
	lease := result.(credential.IssuedLease)
	token := string(lease.Material["token"])
	if code, _ := present(t, client, v.origin, "/api", token); code != http.StatusOK {
		t.Fatalf("a token that was not revoked authenticates: %d", code)
	}
	if _, err = v.revoke(t.Context(), credential.LeaseOperation{IssuerID: explicitIssuerID, IssuerPrivateState: lease.IssuerPrivateState}); err != nil {
		t.Fatal(err)
	}

	code, body := present(t, client, v.origin, "/api", token)
	var told answer
	if err = json.Unmarshal([]byte(body), &told); err != nil || code != http.StatusUnauthorized || !told.Issued || !told.Revoked || told.Expired {
		t.Fatalf("a token that was revoked: %d %s %v", code, body, err)
	}
	echoesNone(t, body, token)
	code, body = present(t, client, v.origin, revokedPath, "")
	if code != http.StatusOK || !strings.Contains(body, `"id":"`+string(lease.IssuerPrivateState)+`"`) || !strings.Contains(body, `"candidate":"fixed"`) {
		t.Fatalf("the list of what was revoked: %d %s", code, body)
	}
	echoesNone(t, body, token)
}
