---
'@omniviewdev/runtime': minor
---

`CustomPageV1` (`@omniviewdev/runtime/ui/pages/v1`) has a new optional member `definition`: the `kind`, `tile`, `identity` and `list` of the one object a custom page of a connection shows. The window then names the tab, the path and the current sidebar entry as it does for a detail page. A host that predates it uses the page's `title` and `icon`. `docs/views/MIGRATING.md` ("A custom page can name the object it shows") has the details.
