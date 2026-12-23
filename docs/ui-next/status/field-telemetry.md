# UI Next installed field telemetry

Goal: deliver consented performance signals from packaged feature-ui-next installs, with bounded offline recovery and Grafana proof. Worktree `../worktrees/ui-next-field-telemetry`, branch `wip/ui-next-field-telemetry` from `fffcb5ed5`.

- 2026-12-21: Confirmed ownership with OVPERF. Its local collection, registry and profiling work stays separate. Checked the deployed gateway source contract and the feature build defaults. Next: connect the authenticated exporter and exercise a private test receiver. Production changes require separate authorization.
- 2026-12-21: Connected the feature desktop to the hosted fallback. Explicit collector settings and policy endpoints take precedence. The hosted reader sends deltas independently of local collection. Opt-out cancels requests, purges queued batches and retires the install token.
- 2026-12-21: Ran the macOS native bundle against a loopback gateway with a private activation namespace. Four launches (fresh, opted in, restart, opted out) passed. Observed one registration, two sets of traces, events and metrics, `ui_interactive`, session count and feature channel. Zero queued batches after each quit. Go race checks for field delivery, identity, bundle, settings and affected host tests passed. Five Grafana verifier tests passed. The installed actionlint rejects existing YAML aliases; expanding them before linting passed.
- 2026-12-21: Separate local changes in `../worktrees/field-ingest` and `../worktrees/field-observability` cover delta aggregation, metric labels, native histograms and queries. No deployment or live Grafana check. Roll out the relay first, then dashboards and the unmanaged Mimir TTI rules, then the desktop. Verify Cloud native histogram support. No Windows or Linux native launch tested.

## Resource load failures

When a list or detail view fails, copy its trace ID into Tempo. Look for `frontend.source_view.sync` even when `binding.call` succeeded: the source can report a failure after the call returns. Check `resource.source_snapshot` and `resource.provider.request` for the failing attempt. A cache hit or local refusal need not make an HTTP request. Trace availability depends on consent, delivery and retention. Provider messages, object names and request URLs are not diagnostic fields.

For `RESOURCE_LIMIT`, inspect `viewdata.open` → `reason`. `window_views` is a per-window slot limit; `global_views` and `global_interests` apply across windows, and the readers of the host itself have a `global_interests` of their own. The error's `class` tells a limit on what the host does at once (`busy`, which the runtime asks again by itself) from a request that is too large (`invalid`). A 429 on the page alone is not evidence of a remote HTTP response.

Providers may export `resourceTelemetryKinds` from their UI entry: a static map from exact native type keys to aliases declared in the `plugin.resource.kind` enum on their `telemetry.ui` span `source_view.sync`. The host never parses type keys or guesses aliases. Undeclared kinds collapse to `other` or are omitted. The relay separately reviews public aliases.

 A canceled read that fails a live page is an error, unlike closing a page. In `resource.source_snapshot`, check `stage`: `admission` and `catalog` precede stream setup, `open` is setup, `receive` is a stream read, `provider_failure` is an explicit failure frame, and `frame_budget`, `validate` and `apply` are host checks. The stage identifies where the failure surfaced, not who canceled it.

## Dev tools

- Build the UI Next assets as described in `AGENTS.md`. On macOS, `GOWORK=off GOTOOLCHAIN=local go test -tags fieldproof -count=1 -timeout=5m -v ./scripts/ui-next-telemetry/native` builds the production-tagged desktop with an isolated receiver and test profile. The overlay isolates Wails activation and lets the first opted-in window complete a page batch before quitting. The receiver must see a binding duration histogram with a positive observation count and the feature channel, not just host metrics.
- After rollout, `node scripts/ui-next-telemetry/verify.mjs VERSION SINCE` queries Grafana with `GRAFANA_URL`, `GRAFANA_TOKEN` and optional `GRAFANA_PROM_UID`. Compare the local sent ledger separately. Aggregate series cannot identify a single install.
