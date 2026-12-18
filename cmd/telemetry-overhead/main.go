//nolint:exhaustruct,funlen,gocognit,mnd // A measurement tool: literals are experiment parameters, and the span mix is fixed data.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"

	"github.com/omniviewdev/omniview/internal/telemetry/hub"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: telemetry-overhead run|sweep [flags]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "run":
		err = runMain(os.Args[2:])
	case "sweep":
		err = sweepMain(os.Args[2:])
	default:
		err = fmt.Errorf("unknown mode %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "telemetry-overhead:", err)
		os.Exit(1)
	}
}

// result is one measurement: one JSON line from run mode.
type result struct {
	Level     string  `json:"level"`
	Rate      float64 `json:"rate_spans_per_s"`
	Rep       int     `json:"rep"`
	Procs     int     `json:"gomaxprocs"`
	WallS     float64 `json:"wall_s"`
	CPUS      float64 `json:"cpu_s"`
	CPUPct    float64 `json:"cpu_pct_of_one_core"`
	RSSStart  int64   `json:"rss_start_kib"`
	RSSEnd    int64   `json:"rss_end_kib"`
	RSSPeak   int64   `json:"rss_peak_kib"`
	Spans     int64   `json:"spans"`
	Errors    int64   `json:"error_spans"`
	Slow      int64   `json:"slow_spans"`
	UploadReq int64   `json:"upload_requests,omitempty"`
	UploadKiB float64 `json:"upload_kib,omitempty"`
	Status    any     `json:"hub_status,omitempty"`
}

func runMain(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	level := fs.String("level", "local", "consent level: off, local, error or all")
	rate := fs.Float64("rate", 50, "spans per second")
	dur := fs.Duration("duration", 65*time.Second, "measured time")
	warm := fs.Duration("warmup", 5*time.Second, "warm-up before the measured time")
	rep := fs.Int("rep", 1, "repetition number, echoed in the output")
	upload := fs.String("upload-url", "", "OTLP/HTTP traces URL of the local test server")
	cpuprof := fs.String("cpuprofile", "", "write a CPU profile of the measured time to this file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	lvl, err := privacy.ParseLevel(*level)
	if err != nil {
		return err
	}
	res, err := measure(lvl, *rate, *dur, *warm, *rep, *upload, *cpuprof)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(res)
}

func measure(lvl privacy.Level, rate float64, dur, warm time.Duration, rep int, uploadURL, cpuprof string) (*result, error) {
	dir, err := os.MkdirTemp("", "telemetry-overhead-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	ctx := context.Background()
	opts := hub.Options{
		Dir:       dir,
		Resource:  resource.Empty(),
		Level:     lvl,
		FreeSpace: func(string) (uint64, error) { return 100 << 30, nil },
		OnError:   func(err error) { log.Println("hub error:", err) },
	}
	if uploadURL != "" {
		exp, expErr := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(uploadURL), otlptracehttp.WithInsecure())
		if expErr != nil {
			return nil, expErr
		}
		opts.Upload = exp
	}
	h, err := hub.New(ctx, opts)
	if err != nil {
		return nil, err
	}
	defer func() { _ = h.Shutdown(context.WithoutCancel(ctx)) }()

	m := newMix(int64(rep)+1, h.TracerProvider().Tracer("telemetry-overhead"))
	tracesPerSec := rate / m.avgSpansPerTrace()
	paced := func(d time.Duration) { pace(m, tracesPerSec, d) }

	paced(warm)
	runtime.GC()
	spans0, errs0, slow0 := m.spans, m.errors, m.slow
	rssStart, _ := procStatusKiB()
	cpu0, wall0 := cpuTime(), time.Now()
	if cpuprof != "" {
		f, perr := os.Create(cpuprof)
		if perr != nil {
			return nil, perr
		}
		defer f.Close()
		if perr = pprof.StartCPUProfile(f); perr != nil {
			return nil, perr
		}
		defer pprof.StopCPUProfile()
	}
	paced(dur)
	cpu, wall := cpuTime()-cpu0, time.Since(wall0)
	rssEnd, rssPeak := procStatusKiB()

	return &result{
		Level: string(lvl), Rate: rate, Rep: rep, Procs: runtime.GOMAXPROCS(0),
		WallS: wall.Seconds(), CPUS: cpu.Seconds(), CPUPct: 100 * cpu.Seconds() / wall.Seconds(),
		RSSStart: rssStart, RSSEnd: rssEnd, RSSPeak: rssPeak,
		Spans: m.spans - spans0, Errors: m.errors - errs0, Slow: m.slow - slow0,
		Status: h.Status(),
	}, nil
}

// pace emits traces for d at tracesPerSec, in 5 ms steps, catching up when a step runs late.
func pace(m *mix, tracesPerSec float64, d time.Duration) {
	const step = 5 * time.Millisecond
	start := time.Now()
	var emitted float64
	for {
		el := time.Since(start)
		if el >= d {
			return
		}
		for emitted < tracesPerSec*el.Seconds() {
			m.oneTrace()
			emitted++
		}
		time.Sleep(step)
	}
}

func cpuTime() time.Duration {
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

// procStatusKiB returns VmRSS and VmHWM from /proc/self/status (zero where it is missing).
func procStatusKiB() (int64, int64) {
	var rss, hwm int64
	f, err := os.Open("/proc/self/status")
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		key, rest, _ := strings.Cut(sc.Text(), ":")
		if key != "VmRSS" && key != "VmHWM" {
			continue
		}
		v, _ := strconv.ParseInt(strings.Fields(rest)[0], 10, 64)
		if key == "VmRSS" {
			rss = v
		} else {
			hwm = v
		}
	}
	return rss, hwm
}

// sink is the local upload target: it counts requests and bytes and answers 200.
type sink struct{ reqs, bytes atomic.Int64 }

func (s *sink) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n, _ := io.Copy(io.Discard, r.Body)
	s.reqs.Add(1)
	s.bytes.Add(n)
	w.Header().Set("Content-Type", "application/x-protobuf")
	w.WriteHeader(http.StatusOK)
}

func sweepMain(args []string) error {
	fs := flag.NewFlagSet("sweep", flag.ExitOnError)
	levels := fs.String("levels", "off,local,error,all", "comma-separated levels; off must be included")
	rates := fs.String("rates", "50,200", "comma-separated span rates per second")
	reps := fs.Int("reps", 5, "repetitions")
	dur := fs.Duration("duration", 65*time.Second, "measured time per run (over one minute, so the minute loop runs)")
	warm := fs.Duration("warmup", 5*time.Second, "warm-up per run")
	raw := fs.String("raw", "", "write the raw JSON lines to this file")
	seed := fs.Int64("seed", time.Now().UnixNano(), "shuffle seed")
	if err := fs.Parse(args); err != nil {
		return err
	}
	lvls := strings.Split(*levels, ",")
	if !contains(lvls, "off") {
		return errors.New("-levels must include off: it is the baseline")
	}
	var rateList []float64
	for _, s := range strings.Split(*rates, ",") {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return err
		}
		rateList = append(rateList, v)
	}

	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	sk := &sink{}
	srv := &http.Server{Handler: sk, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	url := "http://" + ln.Addr().String() + "/v1/traces"

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	rawOut := io.Discard
	if *raw != "" {
		f, ferr := os.Create(*raw)
		if ferr != nil {
			return ferr
		}
		defer f.Close()
		rawOut = f
	}
	rng := rand.New(rand.NewSource(*seed)) //nolint:gosec // Shuffle order, not security.
	var results []*result
	for rep := 1; rep <= *reps; rep++ {
		for _, rate := range rateList {
			order := append([]string(nil), lvls...)
			rng.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
			for _, lvl := range order {
				sk.reqs.Store(0)
				sk.bytes.Store(0)
				cmd := exec.CommandContext(context.Background(), exe, "run", "-level", lvl, "-rate", fmt.Sprint(rate), "-rep", strconv.Itoa(rep),
					"-duration", dur.String(), "-warmup", warm.String(), "-upload-url", url)
				cmd.Stderr = os.Stderr
				out, runErr := cmd.Output()
				if runErr != nil {
					return fmt.Errorf("run level=%s rate=%v rep=%d: %w", lvl, rate, rep, runErr)
				}
				var r result
				if jsonErr := json.Unmarshal(out, &r); jsonErr != nil {
					return fmt.Errorf("parse run output %q: %w", out, jsonErr)
				}
				r.UploadReq, r.UploadKiB = sk.reqs.Load(), float64(sk.bytes.Load())/1024
				results = append(results, &r)
				line, _ := json.Marshal(&r)
				fmt.Fprintf(rawOut, "%s\n", line)
				fmt.Fprintf(os.Stderr, "rep %d rate %v %-5s cpu %.2f%% rss %d MiB\n", rep, rate, lvl, r.CPUPct, r.RSSEnd/1024)
			}
		}
	}
	printTable(os.Stdout, results, lvls, rateList)
	return nil
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
