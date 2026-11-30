# KL-rest · Where can a plugin extend the UI?

Resume file for the extension half of tracker row KL-rest. Extension points v1 landed in #805 (`ed2f5b68c`) with a per-binding profile consent and a signed-registry requirement; the owner ruled on 2026-11-29 that they need neither (A28, A29, `../decisions.md`), and the EX track (#844 to #869) removed both and finished the system. **What they are** is in the [author guide](../slices/extension-api-v1.md) and the [host reference](../slices/extension-runtime-v1.md); **what each stage did, the open items and what was not verified** are in [`EX.md`](EX.md). Nothing is released.

## What #805 proved, and what replaced it

#805 was verified with signed, consent-gated installs: 172 runtime tests and nine packager conformance tests; a packed route-less plugin installed from the signed registry; two independently packed signed plugins in the production Wails server in WebKit and Chromium (a Linux server-mode check: a sidebar press drew the contributor inside the owner's frame without adding a tab, and Back, Forward and a middle-click background tab behaved); and a macOS WebKit run of the Deployment tab, the Service topology and a clicked terminal menu against a signed Kubernetes owner. That model is gone. The conformance pair (`fixture-x-owner`, `fixture-y-peer`) and the `extensions` seam phase now hold the same placements with no grant, pin or signature, in Chromium and WebKit (EX3); a real owner (the Kubernetes Pod points) exercised them on a real host (EX13, EX14). The native captures and the packed-consumer record of #805 were removed from the repository with the rest of this note's lab-era evidence; they are in the history of `ed2f5b68c`.

## Delivery gates

| Gate | State |
|---|---|
| 1 Freeze and publish contracts | Done in code: one public SDK entry (`@omniviewdev/runtime/ui/extensions/v1`), one decoder (`wire.ts`), owner contracts packed with package, version and named export, a clean-room consumer built from packed packages (the packager test). npm publication of the kit is gated on licensing (`status/EX.md`, open items). |
| 2 Admit and authorise | Done by A28 (EX1, EX2): no consent, no pins; generation fencing, exact protocol compatibility and the owner's declaration are the controls. |
| 3 Prove navigation | The mounted location, Back and Forward, restore and loss are held by unit tests and the seam, in Chromium and WebKit. Not run in the native window. |
| 4 Prove views and reads | Held by the fixture pair on the real host and, for the evidence budget, by EX12 on a kind cluster. Not run natively. |
| 5 Native, then release | **Not run.** Compare absent, installed-but-off, first-use and resident paths on equivalent objects, with owner readiness recorded separately from the contributor's, feature evaluations and foreground frame cadence; no PR job and no wall-clock unit assertion. The thresholds are in the host reference, "Release gate". Implementation alone is not release acceptance. |

The old registry (`packages/omniviewdev-runtime/src/extensions/`) is a different system and is still not shared with a new-UI bundle (`ui-next/plugins/loader/specifiers.ts`). Do not ship the sample integrations or a global service bus.
