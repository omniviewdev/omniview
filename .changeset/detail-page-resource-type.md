---
'@omniviewdev/runtime': minor
---

Breaking: `DetailPageV1` (`@omniviewdev/runtime/ui/pages/v1`) has a required member `resourceType`, the `typeVisualKey(provider, type)` of the one resource type whose object the page shows. Admission, in the host and in `@omniviewdev/runtime/ui/testing`, refuses a bundle with a detail page that has none. The `resourceType` of a list page stays optional.

Breaking: admission refuses a plugin page id that begins `omniview.`. Those ids are the host's.

A plugin adds `resourceType` to every detail page. `docs/views/MIGRATING.md` ("A detail page names the type it shows") has the details.
