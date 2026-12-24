package telemetry

import (
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	collectortrace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"golang.org/x/net/netutil"
	"google.golang.org/protobuf/proto"

	"github.com/omniviewdev/omniview/internal/ownservers"
)

const (
	pluginTraceLimit          = 4 << 20
	pluginTraceSecretBytes    = 32
	pluginTraceMaxConnections = 16
	pluginTraceMaxHeaderBytes = 8192
	pluginTraceTimeout        = 10 * time.Second
	pluginTraceHeaderTimeout  = 5 * time.Second
	pluginTraceRequestTimeout = 15 * time.Second

	pluginTracesPath   = "/v1/traces"
	pluginProfilesPath = "/ingest"
)

// PluginReceiver is the one loopback endpoint a plugin process sends its telemetry to
// (plan 02 E6). It holds the plugin's traces and profiles; nothing it takes leaves the host
// from here: spans go to the hub, which applies consent and the upload policy, and profiles
// go to the local profiles directory.
type PluginReceiver struct {
	// TracesEndpoint is the OTLP/HTTP traces URL.
	TracesEndpoint string
	// ProfilesEndpoint is the Pyroscope server address; pyroscope-go appends /ingest.
	ProfilesEndpoint string
	// Token is the capability both routes check in the Authorization header, bare or as a
	// Bearer credential. It is unrelated to the collector credentials.
	Token string
	// Close stops the receiver.
	Close func()
}

// StartPluginReceiver creates a capability-protected receiver owned by one plugin process.
func (s *Service) StartPluginReceiver(pluginID string) (*PluginReceiver, error) {
	var secret [pluginTraceSecretBytes]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return nil, err
	}
	token := hex.EncodeToString(secret[:])
	listener, err := new(net.ListenConfig).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	listener = netutil.LimitListener(listener, pluginTraceMaxConnections)
	server := &http.Server{
		ReadHeaderTimeout: pluginTraceHeaderTimeout,
		ReadTimeout:       pluginTraceRequestTimeout,
		WriteTimeout:      pluginTraceRequestTimeout,
		MaxHeaderBytes:    pluginTraceMaxHeaderBytes,
	}
	mux := http.NewServeMux()
	mux.Handle(pluginTracesPath, s.pluginTraceHandler(pluginID, token))
	mux.Handle(pluginProfilesPath, s.pluginProfileHandler(pluginID, token))
	server.Handler = mux
	go func() { _ = server.Serve(listener) }()
	unregister := ownservers.Add(listener.Addr().String())
	cleanup := func() {
		// the address stays an own server while the server may still answer: it is removed once the server is shut down
		defer unregister()
		ctx, cancel := context.WithTimeout(context.Background(), pluginTraceTimeout)
		defer cancel()
		if shutdownErr := server.Shutdown(ctx); shutdownErr != nil {
			_ = server.Close()
		}
	}
	base := "http://" + listener.Addr().String()
	return &PluginReceiver{
		TracesEndpoint:   base + pluginTracesPath,
		ProfilesEndpoint: base,
		Token:            token,
		Close:            cleanup,
	}, nil
}

// authorized checks the plugin's capability, as the OTLP exporter sends it (bare) or as
// pyroscope-go's HTTPHeaders carry it (bare or Bearer).
func authorized(r *http.Request, token string) bool {
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	return subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1
}

var errPluginBodyTooLarge = errors.New("plugin telemetry body too large")

// readPluginBody reads a request body of at most limit bytes after decoding, which is
// identity or gzip.
func readPluginBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, int, error) {
	var src io.Reader = http.MaxBytesReader(w, r.Body, limit)
	switch r.Header.Get("Content-Encoding") {
	case "":
	case "gzip":
		zr, err := gzip.NewReader(src)
		if err != nil {
			return nil, http.StatusBadRequest, err
		}
		defer zr.Close()
		src = zr
	default:
		return nil, http.StatusUnsupportedMediaType, errors.New("unsupported content encoding")
	}
	body, err := io.ReadAll(io.LimitReader(src, limit+1))
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	if int64(len(body)) > limit {
		return nil, http.StatusBadRequest, errPluginBodyTooLarge
	}
	return body, 0, nil
}

func (s *Service) pluginTraceHandler(pluginID, token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !authorized(r, token) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Header.Get("Content-Type") != "application/x-protobuf" {
			http.Error(w, "unsupported content", http.StatusUnsupportedMediaType)
			return
		}
		body, status, err := readPluginBody(w, r, pluginTraceLimit)
		if err != nil {
			http.Error(w, "invalid body", status)
			return
		}
		var data collectortrace.ExportTraceServiceRequest
		if proto.Unmarshal(body, &data) != nil || !validPluginTraceIdentity(&data, pluginID) {
			http.Error(w, "invalid traces", http.StatusBadRequest)
			return
		}
		s.mu.RLock()
		h, clientID := s.hubs.hub, clientIDFromResource(s.resource)
		s.mu.RUnlock()
		if h != nil {
			for _, rs := range data.GetResourceSpans() {
				setTraceClientID(rs.GetResource(), clientID)
			}
			h.IngestSpans(otlpSpans(&data))
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(http.StatusOK)
	})
}

func validPluginTraceIdentity(data *collectortrace.ExportTraceServiceRequest, pluginID string) bool {
	if pluginID == "" || len(data.GetResourceSpans()) == 0 {
		return false
	}
	for _, rs := range data.GetResourceSpans() {
		if rs == nil || rs.GetResource() == nil ||
			!validPluginTraceAttributes(rs.GetResource().GetAttributes(), pluginID) {
			return false
		}
	}
	return true
}

func validPluginTraceAttributes(attributes []*commonpb.KeyValue, pluginID string) bool {
	name, id := 0, 0
	for _, a := range attributes {
		if a == nil || a.GetValue() == nil {
			return false
		}
		switch a.GetKey() {
		case "service.name":
			if a.GetValue().GetStringValue() != "omniview.plugin."+pluginID {
				return false
			}
			name++
		case "omniview.plugin.id":
			if a.GetValue().GetStringValue() != pluginID {
				return false
			}
			id++
		}
	}
	return name == 1 && id == 1
}

// setTraceClientID replaces untrusted client identity with the host identity.
func setTraceClientID(res *resourcepb.Resource, clientID string) {
	attributes := res.GetAttributes()[:0]
	for _, attr := range res.GetAttributes() {
		if attr.GetKey() != "omniview.client.id" {
			attributes = append(attributes, attr)
		}
	}
	if clientID != "" {
		attr := new(commonpb.KeyValue)
		attr.Key = "omniview.client.id"
		attr.Value = &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: clientID}}
		attributes = append(attributes, attr)
	}
	res.Attributes = attributes
}
