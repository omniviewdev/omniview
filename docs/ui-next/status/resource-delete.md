# Confirmed resource deletion

Goal: Restore plugin-neutral Resource v2 single and bulk deletion in the desktop IDE. Branch `wip/ui-next-resource-delete`; host worktree `../worktrees/ui-next-resource-delete`, Kubernetes worktree `../worktrees/kubernetes-resource-delete` (relative to the owner checkout).

- 2026-12-02: Both repositories pin SDK v0.28.0. `pkg/resource/v2/controller_admission.go` validates the mutation result against the request. Kubernetes `NativeMutate` returns the pre-delete record after acceptance, not proof of removal. Its registered error classifier maps Kubernetes HTTP 403 to `FORBIDDEN`; the host's `finishResource` supplies a sanitized `AppError` and request ID. The old UI only displayed `detail`. Next: wire confirmed commands and preserve per-target outcomes.

- 2026-12-02: Confirmed the feature on the real host in browser server mode using a private kind cluster. Cancel left the Pod intact. Confirm set its deletion timestamp; a finalizer kept it present until released. The detail page then reported removal. A limited service account could delete one of two ConfigMaps: the IDE displayed the sanitized denial and request ID for the other and retained its selection. No installed user plugin, context, or cluster was modified.

## Dev tools

Used `hack/vendor-host.sh` for the Kubernetes contract mirror, `scripts/ui-next-pods/host.sh` for isolated host startup, and the existing Playwright window, connection, and Pods helpers for the real desktop shell. Verified in Chromium server mode, not native WKWebView.
