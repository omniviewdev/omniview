# Audit logs · paired preview

Audit logs are off on each connection until you configure a source. In the new desktop shell, open **Audit logs** in connection settings or **Evidence** on a readable resource. Choose one scope and approve the source. Reading evidence still requires a separate approval. Disconnect the source to stop reads.

A read returns bounded, projected audit metadata for the selected resource. It does not retain audit records or read them in the background. Coverage is incomplete; an empty result does not show that nothing happened.

## Preview qualification

The paired local macOS arm64 desktop and Kubernetes plugin were checked in the native shell with Minikube. The check installed the plugin from its archive, exercised cancellation, approved and denied reads for one resource identity, and disconnected the source. A synthetic replay regression exercises restore and continuity behavior; it does not contain live audit records.

Use the matching desktop and plugin in a fresh, dedicated preview profile. Never open that profile in an older desktop or use it for a downgrade. This check does not qualify other platforms, production rollout, or existing-profile upgrades.

SDK review: [plugin-sdk#118](https://github.com/omniviewdev/plugin-sdk/pull/118).
