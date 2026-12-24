package telemetryutil_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
)

func TestErrorTypeCarriesNoText(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{nil, ""},
		{fmt.Errorf("stop /home/me/kube: %w", context.Canceled), "canceled"},
		{fmt.Errorf("slow: %w", context.DeadlineExceeded), "deadline_exceeded"},
		{status.Error(codes.Unavailable, "dial prod-cluster.internal"), "grpc.Unavailable"},
		{fmt.Errorf("read: %w", &fs.PathError{Op: "open", Path: "/home/me/secret", Err: fs.ErrNotExist}), "*fs.PathError"},
		{errors.Join(errors.New("token=abc")), "*errors.errorString"},
		{errors.New("token=abc"), "*errors.errorString"},
	}
	for _, tc := range cases {
		if got := telemetryutil.ErrorType(tc.err); got != tc.want {
			t.Errorf("ErrorType(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

func TestLogErrorKeepsTextAtDebugOnly(t *testing.T) {
	sink := &logtest.RecordingSink{}
	logger := logging.New(logging.Config{
		Backend: logging.NewSinkBackend(sink), Level: logging.NewLevelController(logging.LevelDebug),
	})
	const secret = "dial prod-cluster.example.internal"
	telemetryutil.LogError(context.Background(), logger, logging.LevelWarn, "request failed", errors.New(secret), "pluginID", "p")

	records := sink.Records()
	if len(records) != 2 {
		t.Fatalf("records = %d, want 2", len(records))
	}
	for _, record := range records {
		blob := fmt.Sprint(record.Message, record.Fields)
		if record.Level == logging.LevelDebug {
			if !strings.Contains(blob, secret) || !telemetryutil.LocalOnlyLogKey(telemetryutil.LogKeyErrorText) {
				t.Fatalf("Debug record = %v, want the error text under a local-only key", record)
			}
			continue
		}
		if record.Level != logging.LevelWarn {
			t.Fatalf("unexpected level %v", record.Level)
		}
		if strings.Contains(blob, secret) {
			t.Fatalf("Warn record carries the error text: %v", record)
		}
		if !hasField(record.Fields, telemetryutil.LogKeyErrorType, "*errors.errorString") || !hasField(record.Fields, "pluginID", "p") {
			t.Fatalf("Warn record fields = %v", record.Fields)
		}
	}
}

func hasField(fields []logging.Field, key string, value any) bool {
	for _, f := range fields {
		if f.Key == key && f.Value == value {
			return true
		}
	}
	return false
}

func TestSpanIdentifierAttributes(t *testing.T) {
	if kv := telemetryutil.ConnectionID("arn:aws:eks:us-east-1:123:cluster/prod"); kv.Key != telemetryutil.AttrConnectionPresent || !kv.Value.AsBool() {
		t.Fatalf("ConnectionID = %v", kv)
	}
	if kv := telemetryutil.ConnectionID(""); kv.Value.AsBool() {
		t.Fatalf("ConnectionID(\"\") = %v", kv)
	}
	for key, want := range map[string]string{
		"core::v1::Pod":                           telemetryutil.KindClassCore,
		"apps::v1::Deployment":                    telemetryutil.KindClassApps,
		"batch::v1::Job":                          telemetryutil.KindClassBatch,
		"networking.k8s.io::v1::Ingress":          telemetryutil.KindClassK8s,
		"billing.acme.example::v1alpha1::Invoice": telemetryutil.KindClassCRD,
		"opaque":      telemetryutil.KindClassOther,
		"::v1::Thing": telemetryutil.KindClassOther,
	} {
		if got := telemetryutil.KindClass(key).Value.AsString(); got != want {
			t.Errorf("KindClass(%q) = %q, want %q", key, got, want)
		}
	}
}
