# Pod phase snapshot facet

Goal: verify a provider-declared Phase facet on real Pods in one namespace. Preserve the existing live State view, which reports derived container and lifecycle status rather than raw `status.phase`.

The Kubernetes plugin contributes the Phase picker. Its provider schema declares the accepted values. The host evaluates checked CEL and returns exact counts plus a bounded, ordered row window from one namespace snapshot. Kubernetes still sends full Pods to the trusted provider; the host and renderer do not need full Pod bodies for this read.

- 2026-12-04: Confirmed the real Pod schema has reduced validation. Implement a separately authorized, narrow snapshot representation rather than claiming the live projection is exact. Verify global phase counts, checked predicate parity, source reuse, release, and the real UI using the existing kind load lab. No workload changes.
- 2026-12-10: Reconciled host `93a7d02f2`, Kubernetes `28dba42c`, and SDK v0.35.0. The newer display/history phase fact becomes `Terminating` on deletion; the API can still report `Running`. Preserve both meanings. Review gates: prevent broader held facts, labels, and visual metadata from leaking into narrower reads; verify current native interactions and resource costs before treating the rebased feature as measured. Track the broader query UI in host [#92](https://github.com/omniviewdev/omniview/issues/92), and the provider integration in Kubernetes [#344](https://github.com/omniviewdev/omniview-plugin-kubernetes/pull/344).
