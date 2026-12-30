package telemetry

import (
	"bytes"
	"context"
	"path"
	"strings"
	"time"

	"github.com/google/pprof/profile"
	"github.com/grafana/pyroscope-go"
	"github.com/grafana/pyroscope-go/upstream"
	"github.com/grafana/pyroscope-go/upstream/remote"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
)

const fieldServiceName = "omniview"

// Hosted profiling is explicit, not a cohort draw. The field session already
// gates the destination, consent level, policy and emulation. It owns the only
// install-authenticated client; no Cloud credentials enter the host.
type fieldProfiles struct {
	profiler *pyroscope.Session
	uploader *remote.Remote
	cancel   context.CancelFunc
}

func (s *Service) startFieldProfiles(dst *fieldSession) error {
	ctx, cancel := context.WithCancel(context.Background())
	log := profileLog{s.zapLogger, ctx}
	// Use the session API so we can scrub before multipart encoding and avoid
	// the high-level SDK's PYROSCOPE_ADHOC_SERVER_ADDRESS override.
	uploader, err := remote.NewRemote(remote.Config{ //nolint:exhaustruct // The gateway client owns authentication and timeouts.
		Address: s.field.base + "/v1/profiles", Threads: 1, Logger: log,
		HTTPClient: dst.client.ProfileClient(ctx), //nolint:bodyclose // This constructs a client; the SDK owns responses.
	})
	if err != nil {
		cancel()
		return err
	}
	machine := Machine()
	profiler, err := pyroscope.NewSession(pyroscope.SessionConfig{ //nolint:exhaustruct // Keep the SDK's sampling and reset defaults.
		AppName: fieldServiceName, Logger: log, Upstream: profileUpload{uploader, log},
		DisableGCRuns: true, UploadRate: time.Minute,
		ProfilingTypes: []pyroscope.ProfileType{pyroscope.ProfileCPU, pyroscope.ProfileAllocSpace, pyroscope.ProfileGoroutines},
		Tags: map[string]string{
			"service_version": s.version, "omniview_channel": "feature-ui-next", "omniview_process_role": "host",
			"os_type": machine.OS, "host_arch": machine.Arch, "omniview_machine_perf_tier": machine.PerfTier(),
			"omniview_machine_cpu_class": machine.CPUClass(), "omniview_machine_mem_class": machine.MemClass(),
		},
	})
	if err != nil {
		cancel()
		return err
	}
	uploader.Start()
	if err = profiler.Start(); err != nil {
		cancel()
		uploader.Stop()
		return err
	}
	s.field.profiles = fieldProfiles{profiler, uploader, cancel}
	s.hubs.hub.SetProfileLinks(true)
	return nil
}

func (s *Service) stopFieldProfiles() {
	p := s.field.profiles
	if p.profiler == nil {
		return
	}
	p.cancel()
	s.hubs.hub.SetProfileLinks(false)
	p.profiler.Stop()
	p.uploader.Stop()
	s.field.profiles = fieldProfiles{profiler: nil, uploader: nil, cancel: nil}
}

// SDK errors can contain response bodies and URLs. Keep only the failure class.
type profileLog struct {
	log *zap.Logger
	ctx context.Context
}

func (profileLog) Infof(string, ...any)  {}
func (profileLog) Debugf(string, ...any) {}
func (l profileLog) Errorf(string, ...any) {
	if l.ctx.Err() == nil {
		l.log.Warn("field profile collection or delivery failed")
	}
}

type profileUpload struct {
	upstream.Upstream
	log profileLog
}

func (u profileUpload) Upload(job *upstream.UploadJob) {
	if u.log.ctx.Err() != nil {
		return
	}
	p, err := profile.ParseData(job.Profile)
	if err != nil {
		u.log.Errorf("invalid profile")
		return
	}
	scrubFieldProfile(p)
	var out bytes.Buffer
	if err = p.Write(&out); err != nil {
		u.log.Errorf("profile encoding failed")
		return
	}
	job.Profile = out.Bytes()
	u.Upstream.Upload(job)
}

// pprof collects process-wide labels, including labels set by dependencies.
// Keep only paired, valid trace and span IDs. Paths may include home directories.
func scrubFieldProfile(p *profile.Profile) {
	p.Comments = nil
	for _, m := range p.Mapping {
		m.File = profileBase(m.File)
	}
	for _, f := range p.Function {
		f.Filename = profileBase(f.Filename)
	}
	for _, sample := range p.Sample {
		sample.NumLabel, sample.NumUnit = nil, nil
		ids, spans := sample.Label["trace_id"], sample.Label["span_id"]
		sample.Label = nil
		if len(ids) != 1 || len(spans) != 1 {
			continue
		}
		if _, err := trace.TraceIDFromHex(ids[0]); err != nil {
			continue
		}
		if _, err := trace.SpanIDFromHex(spans[0]); err == nil {
			sample.Label = map[string][]string{"trace_id": ids, "span_id": spans}
		}
	}
}

func profileBase(file string) string {
	if file == "" {
		return ""
	}
	return path.Base(strings.ReplaceAll(file, `\`, "/"))
}
