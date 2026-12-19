# Performance budgets

`perf/budgets.yaml` is the one file that says how slow is too slow, per machine tier. This is
plan 06 section 2.9 and experiment E7. The weekly digest, the nightly floor job, the Grafana
alert rules and the wkperf lab gates all read it, so they cannot disagree.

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

## Known gaps

- `omniview.display.refresh_class` is not in the registry and nothing records it. Until it
  exists, `refresh_interval` budgets resolve at 60 Hz. The bucket-bound check skips
  `refresh_interval` budgets, because the millisecond value depends on the class.
- There is no frame counter. `long-frames-per-1k` counts the observations of
  `omniview.ui.frame.duration`.
- `ovperf` and the Grafana rule sync are not in this repository, so the budgets are only
  checked against the registry here, not run against field data.
