# Status: CERT1 (the certificate viewer: certificates, registries and tokens held by Secrets and ConfigMaps, read in the new UI)

- Agent: CertViewerFinish, shipped by CertShipAndPin
- Goal: a person who opens a TLS Secret, a pull Secret, a service account token Secret or a ConfigMap that holds a CA bundle reads what it holds (who it is for, who issued it, when it ends, which chain it makes) without `kubectl get ... | base64 -d | openssl x509 -text`, and without a private key, a password or a token ever reaching the page.
- Worktrees: host (this file and the screenshots, docs only) `~/Repos/omniviewdev/worktrees/host-cert-viewer` (branch `docs/ui-next-cert1`); plugin `~/Repos/omniviewdev/worktrees/k8s-cert-viewer` (branch `ui-next/cert-viewer`, base `origin/feature/ui-next` at `1e4ef849`, after NO1 (#404), RBAC1 (#405) and UB1b (#406)).
- Plugin PR and merge SHA: omniview-plugin-kubernetes#407, merged into `feature/ui-next` as `676eeeb86020f91203fe44b02dd6c39bec6e6ac8`; host docs PR #1177 (`fb605ec682326126fbe66e9dd21631b7dad0f22c`). No host code changed, so no re-vendor; the pin bump is its own PR.

## What was built

| Part | Where (plugin repo) | What it does |
|---|---|---|
| `pkg/certinfo` | `pkg/certinfo/` | Reads PEM and DER (chains, bundles, mixed blocks, base64-wrapped data, OpenSSL `TRUSTED CERTIFICATE`) into a serialisable model: version, serial, names, validity instants, public key (algorithm, size, curve), SHA-1 and SHA-256 fingerprints, every extension the model names (SAN of all types, key usage, extended key usage, basic constraints, key identifiers, CRL distribution points, AIA, policies, SCTs) and unknown OIDs with their critical flag. Certificate requests and public keys are read; a private key is identified by format, size, curve and the digest of its PUBLIC key, never by its material. A bundle's chain order and the links between its certificates are checked without any claim of trust. DER goes through a bounds-checked reader with limits on blocks and values; the parser is fuzzed and tested against `crypto/x509`; leak scans cover the JSON of the model. |
| `pkg/safetext` | `pkg/safetext/` | Makes text from a certificate, a registry or a token drawable: a byte that is no UTF-8, a control character, and a character that is invisible or reorders text are written as an escape that shows what it is. |
| `pkg/secretinfo` | `pkg/secretinfo/` | A pull Secret's registries and the account of each, never a password, `auth`, email or token; a service account token's claims (subject, audience, issuer, namespace, service account, secret name, issue, not-before and end instants), never the token or its signature. |
| Action `kubernetes.data-inspect.v1` | `pkg/plugin/resource/editor_data_inspect.go` | Hidden, read-only, instance action on core Secrets and ConfigMaps. One point read of the object the person was shown (never the informer cache; the incarnation must match, another object's is `CONFLICT`), answered with the parsed certificates, requests, public keys and key identities of every key that holds any, plus the registries and the token claims. Every error has the fixed text of its class; the trail holds ids and an outcome, never a key name or a value. No confirmation: what it hands out is public material. |
| Viewer | `ui/src/certs/` | A strict decoder of the action's answer, held to the backend's goldens; validity against the page's clock (warning under 30 days; a token that states no end says Does not expire); the viewer in the kit's Sheet: chain selector (the order of a chain is shown), General (subject, issuer, validity, names, fingerprints), Details (every extension and OID), copy for every value, export of the public PEM. |
| Cards | `ui/src/kinds/secrets/sections.ts`, `ui/src/kinds/configmaps/sections.ts` | The Overview of a TLS Secret (certificate, chain, key match or mismatch), a pull Secret (registries), a service account token Secret (claims) and a ConfigMap with a CA bundle. They go through `KindDetail.useSections`; no kind branch in a generic file. |
| Data tab | `ui/src/kinds/data/` | A visible **View certificate** control on a key in which the backend found a certificate, a request or a key. |

Measured on the real host (browser server mode, kind cluster, Chromium 1440x900): a TLS Secret opened on its Overview, then rotated with `kubectl` (a new certificate under the same name); the card and an open viewer showed the new serial and end date 60 to 110 ms after the API server accepted the write. The page asks again when the object's record or incarnation changes; there is no timer.

Screenshots (1440x900): `CERT1-assets/before/` (the Overviews and the Data tab as they were: raw base64 keys and annotations) and `CERT1-assets/after/` (the cards on the Overviews, the viewer in General, issuer, Details, extensions, CA and ConfigMap views, the Data tab button, and the TLS card before and after a rotation).

## Dev tools

| Tool | What |
|---|---|
| `pkg/certinfo/testdata/generate.sh` | Regenerates the public certificate, request and key fixtures with `openssl`. No private key is kept in the repository. |
| `go test ./pkg/plugin/resource -run TestInspectionGoldens -update-certificate-goldens` | Rewrites the JSON in `ui/src/certs/fixtures/` from what the action answers. The page's tests read these files, so a change of the model shows in the page's tests as what no longer fits. |

## Backend catalog

| ID | Class | Where | What, with the evidence | Interim |
|---|---|---|---|---|
| CERT1-1 | WIRE (SDK gap, repeats UB1-8) | plugin SDK: unary action only, `pkg/plugin/resource/native_provider.go:360` (`registration.Action`) | No subscribable resource action or info getter: the SDK has the unary action only. A Secret's description is a model of its keys and changes when the object does. | The page asks `kubernetes.data-inspect.v1` again when the object's record or incarnation changes (`ui/src/certs/useInspection.ts:39`); proposed: a subscribable action whose stream is the description. |
| CERT1-2 | TANGENTIAL | plugin Go: `pkg/plugin/resource/editor_data_inspect.go:138` (`readDataObject`, the keys of one Secret or ConfigMap) | Certificates live in more places than keys of a Secret or a ConfigMap: a webhook configuration's `caBundle`, a kubeconfig held in a Secret, an Ingress's `tls` (a reference to a Secret), cert-manager `Certificate` and `CertificateRequest` objects (their `status` and the Secret they write). The action reads the keys of one Secret or ConfigMap only. | Not shown. Each needs an object-field action (name a path in the object, read it as the user) or a bytes-parse action (the page sends public bytes, the backend answers the model). |
| CERT1-3 | TANGENTIAL | host runtime: `docs/actions/README.md:42` (browser and server mode cannot approve a confirmation) | A browser in server mode cannot approve a confirmation, so an action that needs one cannot run there. The value reveal needs one; the description does not. | The action declares no confirmation and answers public material only; private keys, passwords and tokens are never in the answer, so nothing here needs approval. |

## Checks run

Plugin: `go test -race -count=1 ./pkg/plugin/resource/...` green after the baseline fix; `pnpm build` and `pnpm test:scripts` green in `ui/`. The action baseline (`action_baseline_test.go`) counted 53 distinct action ids and 61 instance descriptors; it now counts 54 and 63, the new descriptor on Secrets and ConfigMaps (a ConfigMap was an actionless control and now has one action; a Secret had two and now has three).

Exit test: the plugin's Go and UI checks above are green; the screens ran on the real host in browser server mode (the cluster check of the pin PR runs against the merged plugin).

## Not verified

The native window; Windows and Linux; a cluster with an RBAC denial on `get` of Secrets (the fixed-text errors are unit tested only); certificates beyond the goldens' set (RSA, RSA-PSS, Ed25519, EC, bundles, an expired pair and a mismatched pair are covered); a Secret near the 1 MiB limit; the host's cluster check against this plugin (the pin PR runs it).

## Log

- 2026-12-14: plugin code done and tested; baseline counts fixed; screenshots captured.
- 2026-12-14: host docs #1177 merged; plugin #407 merged as `676eeeb8` (Go checks, lint, race tests, UI checks green); the Pods cluster check is pinned to it (`pin.mjs` ok).
