---
'@omniviewdev/runtime': minor
---

Breaking: `DetailPageV1` (`@omniviewdev/runtime/ui/pages/v1`) has a required member `resourceType`, the `typeVisualKey(provider, type)` of the one resource type whose object the page shows. Admission, in the host and in `@omniviewdev/runtime/ui/testing`, refuses a bundle with a detail page that has none. The `resourceType` of a list page stays optional.

Breaking: admission refuses a plugin page id outside its grammar (ASCII letters and digits in parts joined by one of `.`, `_`, `-` or `/`, at most 128 characters) and one that begins `omniview.` in any case (those ids are the host's). `pages`, `home`, `landing` and each page and definition must be plain data, and `admit` answers with the host's copy of them.

A plugin adds `resourceType` to every detail page. `docs/views/MIGRATING.md` ("A detail page names the type it shows") has the details.
