# Pod phase snapshot facet

Goal: verify a provider-declared Phase facet on real Pods in one namespace. Preserve the existing live State view, which reports derived container and lifecycle status rather than raw `status.phase`.

Workspaces: `workspaces/pod-phase/omniview` (`feat/pod-phase-host`) and `workspaces/pod-phase/kubernetes` (`feat/pod-phase-host-ui`, based on Kubernetes `feature/ui-next`).

- 2026-12-04: Confirmed the real Pod schema has reduced validation. Implement a separately authorized, narrow snapshot representation rather than claiming the live projection is exact. Verify global phase counts, checked predicate parity, source reuse, release, and the real UI using the existing kind load lab. No workload changes.
