package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// The verification endpoint: a TLS server on 127.0.0.1, and nowhere else, that says whether the vault issued a token that is presented to it as a
// bearer, and which one. A consumer's connection can be pointed at it, and then every request that the consumer makes shows which credential
// it presented, by the ID and the expiry of the token and never by the token. It is TLS because the consumers that take a credential from
// the host refuse to send it over anything else: it makes a certificate for itself at every start, which it serves (caPath) and can
// write to a file that a client trusts (the environment's FAKEVAULT_CA_FILE).

const (
	// caPath serves the certificate of the endpoint, which is its own authority.
	caPath = "/fakevault/ca.pem"
	// presentedPath lists the tokens that were presented, oldest first, by ID and never by token.
	presentedPath = "/fakevault/presented"
	// revokedPath lists the tokens that the vault revoked, oldest first, by ID and never by token.
	revokedPath = "/fakevault/revoked"
	// certificateLife is how long the certificate of the endpoint is valid.
	certificateLife = 30 * 24 * time.Hour
	serialBits      = 127
	// loopbackHost is the one address that the endpoint listens on, and that its certificate is for.
	loopbackHost = "127.0.0.1"
	// endpointTimeout bounds each request: nothing here takes time.
	endpointTimeout = 10 * time.Second
	maxHeaderBytes  = 1 << 14
)

type endpoint struct {
	server *http.Server
	done   chan struct{}
	// authority is the certificate that a client trusts, as PEM.
	authority []byte
}

// serveEndpoint starts the endpoint of the vault on 127.0.0.1 at the port, which is any free port when it is 0, and says where it listens in
// the vault's origin. It writes the certificate to caFile when that names a file.
func serveEndpoint(v *vault, port int, caFile string) (*endpoint, error) {
	certificate, authority, err := selfSigned(v.now())
	if err != nil {
		return nil, err
	}
	var listen net.ListenConfig
	listener, err := listen.Listen(context.Background(), "tcp4", net.JoinHostPort(loopbackHost, strconv.Itoa(port)))
	if err != nil {
		return nil, fmt.Errorf("fakevault: the endpoint cannot listen on %s:%d (%s names another port): %w", loopbackHost, port, portEnvironment, err)
	}
	if caFile != "" {
		if err = os.WriteFile(caFile, authority, 0o644); err != nil { //nolint:gosec // G306: a certificate is public.
			_ = listener.Close()
			return nil, fmt.Errorf("fakevault: the certificate cannot be written to %s: %w", caFileEnvironment, err)
		}
	}
	v.origin = "https://" + listener.Addr().String()
	e := &endpoint{server: nil, done: make(chan struct{}), authority: authority}
	e.server = &http.Server{
		Handler:           v.handler(authority),
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12},
		ReadHeaderTimeout: endpointTimeout,
		ReadTimeout:       endpointTimeout,
		WriteTimeout:      endpointTimeout,
		IdleTimeout:       endpointTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	go func() {
		defer close(e.done)
		_ = e.server.ServeTLS(listener, "", "")
	}()
	return e, nil
}

// Close stops the endpoint and waits for it to have stopped.
func (e *endpoint) Close() {
	_ = e.server.Close()
	<-e.done
}

// handler is the endpoint: any path is a presentation of the bearer token of the request, which it answers and keeps, except the three paths that
// serve the certificate, the list of what was presented and the list of what was revoked. The status is 200 for a token that the vault issued
// and that has not expired or been revoked, and 401 for any other, with the same answer of what is known of it: it is the answer that a server that authenticates by token gives.
func (v *vault) handler(authority []byte) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		switch r.URL.Path {
		case caPath:
			w.Header().Set("Content-Type", "application/x-pem-file")
			_, _ = w.Write(authority)
		case presentedPath:
			respond(w, http.StatusOK, map[string][]presentation{"presented": v.listPresented()})
		case revokedPath:
			respond(w, http.StatusOK, map[string][]revocation{"revoked": v.listRevoked()})
		default:
			token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			told := v.verify([]byte(token), r.URL.Path)
			code := http.StatusUnauthorized
			if told.Issued && !told.Expired && !told.Revoked {
				code = http.StatusOK
			}
			respond(w, code, told)
		}
	})
}

func respond(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

// listenPort is the port that the endpoint listens on: the one that the text names, or defaultPort when it names none. Port 0 is any free port.
func listenPort(text string) (int, error) {
	if text == "" {
		return defaultPort, nil
	}
	port, err := strconv.Atoi(text)
	if err != nil || port < 0 || port > 1<<16-1 {
		return 0, errors.New("fakevault: " + portEnvironment + " must be a port number, or 0 for any free port")
	}
	return port, nil
}

// selfSigned makes the certificate of the endpoint: for the loopback addresses, and its own authority, so that a client that trusts it as
// an authority trusts the endpoint and nothing else. Its key is made here and never leaves the process.
func selfSigned(now time.Time) (tls.Certificate, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), serialBits))
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	template := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "fakevault (test only)"},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(certificateLife),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, IsCA: true,
		IPAddresses: []net.IP{net.ParseIP(loopbackHost), net.IPv6loopback}, DNSNames: []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), nil
}
