---
'@omniviewdev/runtime': minor
'@omniviewdev/vite-plugin': minor
---

A condition may test what its outlet is at, beside facts and links: `{ type }` (the type of the resource), `{ label, equals? }` (a label of it) and `{ serves }` (the types the connection of the page serves). `type` and `serves` take a selector `{ provider, type }`, where the type is exact, `<prefix>/*` or `*`, or a list of up to 16 of one provider; `types()` names one. `type` and `label` work at a point that is at a resource (the status bar and the top bar), `serves` at every point read in a connection, and the build refuses a test where it can never hold. The host answers `label` with yes or no and never with a value, and a label it may not record (a credential, or any of a sensitive type) is no. It answers `type` and `serves`: an entry appears when a type of the connection matches and goes when it is removed, with no reload, and stays as it is while the answer is not known.
