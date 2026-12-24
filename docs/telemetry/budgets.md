# Performance budgets

`perf/budgets.yaml` is the one file that says how slow is too slow, per machine tier. This is
plan 06 section 2.9 and experiment E7. The weekly digest, the nightly floor job, the Grafana
alert rules and the wkperf lab gates all read it, so they cannot disagree.

## Local UI-next qualification

Use a private state directory with `OMNIVIEW_TELEMETRY=local`, `OMNIVIEW_UI=next`, the `production,ui_next` build tags and the `feature-ui-next` channel. Confirm `ui_interactive` before using frontend data. `ovperf coverage --store "$STATE/telemetry" --since 1h` checks producers and joins. At local level a delayed plugin server can inherit an exact sampled host client decision for one minute (up to 2,048 client IDs). This does not raise the root sample rate or enable uploads.

For a controlled backend comparison, build the trusted UI-next Kubernetes plugin (`GOWORK=off go build -o "$PRIVATE/plugin" ./pkg` in its checkout). Run from the host:

```sh
GOWORK=off OV_CAPTURE_PLUGIN="$PRIVATE/plugin" OV_CAPTURE_DIR="$PRIVATE/full" \
  go test -tags ui_next,latencycapture -count=1 -run '^TestKubernetesLatencyCapture$' ./backend/pkg/plugin/resource
```

Use a new absolute output path. Repeat with `OV_CAPTURE_SAMPLING=default` and another output path for normal sampling. `windows.json` identifies four 12-second intervals: baseline, 120 ms of injected discovery delay, recovery and a second clean repeat. The plugin talks only to a loopback API. No renderer or real cluster participates. Do not infer a field percentile from forced retention.

For a disposable kind cluster only, set `OV_CAPTURE_KIND_PROXY=127.0.0.1:PORT` to a temporary read-only `kubectl proxy` pinned to that cluster's isolated kubeconfig and context. Stop the proxy immediately after capture. The four windows are then `kind-1` through `kind-4`, without fault injection. Measurements include the proxy, not rendering or resource enumeration.

Slow bindings, repeated slow interactions and stalls can trigger a 30-second window, at least 15 minutes apart and at most four per day. Automatic windows record CPU, allocation, mutex and block intervals plus a final goroutine snapshot. `ovperf lint --store "$STATE/telemetry" --profile-windows` uses completed records. No profile upload is involved.

## The file

Each budget has:

- `id` and `owner`: both are required. `id` is unique. Issue bodies cite them.
- `sli`: the ovperf SLI id from plan 06 section 2.1.
- `metric`: a metric in `telemetry/registry.yaml`. A rate can use `event` (a registry event)
  instead.
- `match`: narrows the series. Keys are attributes of the metric. A value is a declared enum
  value, a declared span name (for `omniview.span.operation`) or a glob.
- `quantile`: for histogram budgets. Not allowed for rates.
- `unit`: the registry unit of the metric (`ms`, `By`, `%`), or one of two special units below.
- `tiers`: `low`, `mid` and `high`, each a threshold. `low` is required. Do not set one threshold
  for all tiers. The tier mix shifts between releases and hides regressions.
- `gate`: only the low tier gates. With `gate: true` a low-tier breach fails the check. The mid
  and high tiers only report.

Special units:

- `per1000`: a rate. `metric` (a counter) or `event` occurrences per 1000 of `per`. `per` is a
  counter, or a histogram (its observation count, for example frames).
- `refresh_interval`: a multiple of the display refresh interval, for frame budgets. The metric
  must be in `ms`. The consumer turns it into milliseconds per `omniview.display.refresh_class`
  (2 intervals is 33.4 ms at 60 Hz).

## What the test checks

`go test ./internal/telemetry/budgets` loads `perf/budgets.yaml` and the host registry (the
same parser the codegen uses). It fails when:

- a budget has no `id` or no `owner`, or two budgets share an `id`;
- the `metric`, `event`, `per` metric, a `match` attribute or a `match` value is not declared;
- the `unit` is not the unit of the metric (`refresh_interval` needs `ms`; `per1000` needs a
  counter or an event);
- a threshold is not a bucket bound of the metric, when the metric is an explicit-bucket
  histogram. Exponential histograms accept any threshold;
- the file has a key the schema does not know, or no `low` tier.

When a threshold is not a bucket bound, either move it to a bound or change the metric to
exponential in the registry. Do not widen the buckets only to fit a budget.

## Reading local measurements

UI-next labels frame durations and long frames with `omniview.display.refresh_class`.
This estimates visible callback cadence, not panel hardware. Keep `unknown` separate from
`r60`, `r90-120` and `r144+`. Calibration needs 24 stable gaps. The bucket-bound check skips
`refresh_interval` budgets because the millisecond value depends on the class.

Local metric segments contain minute deltas, including a final partial interval on shutdown.
Diagnostics snapshots remain cumulative. Scheduler delay and GC pause report lower bounds
for the longest observed wait per process sampling interval, not per-event distributions.

To compare `periodic`, `interactive` and `inventory` spans against a loopback API, set
`OV_CAPTURE_PLUGIN` to an absolute path to the instrumented Kubernetes plugin executable and
`OV_CAPTURE_DIR` to a fresh absolute path. Run the capture alone:

```sh
GOWORK=off GOMAXPROCS=3 GOPROXY=off go test -tags 'ui_next latencycapture' ./backend/pkg/plugin/resource -run '^TestKubernetesLatencyCapture$' -count=1
```

Use `windows.json` beside the local telemetry directory to split baseline, delay and recovery.
The capture uses a temporary home and synthetic kubeconfig.

A CPU sample covers a minute and carries the `omniview.app.state` that held for most of it. A sample
that touches the two minutes after a connection opens is `connecting`, whatever the window did, so
the first lists and watches never read as the cost of an idle or an active app.

## Known gaps
- macOS samples the host and the plugins only. WebKit runs the page's content, network and GPU
  processes under launchd, and the two ways to tell which ones belong to this app (WKWebView's
  `_webProcessIdentifier` and the responsible pid) are private API. A figure from macOS therefore
  leaves the page's own CPU and memory out. For one run, read the app's web content process in Activity
  Monitor beside it.
- There is no frame counter. `long-frames-per-1k` counts the observations of
  `omniview.ui.frame.duration`.
- `ovperf` and the Grafana rule sync are not in this repository, so the budgets are only
  checked against the registry here, not run against field data.
