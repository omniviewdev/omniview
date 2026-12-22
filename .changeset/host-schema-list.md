---
'@omniviewdev/runtime': minor
---

`BindingProjection.noBody` asks `useBinding` for records with an empty body. A leaf of a plugin's sidebar may open the host's list of a type, `{ page: 'omniview.schema', params: { type } }`. The host serves a list for each type of a plugin's catalog that no page of the plugin claims by `resourceType`, and `openResource` and links to a resource reach the host's page of an object where the plugin maps an address to no page. `docs/views/MIGRATING.md` ("The host lists a type that no page of its plugin claims") has the rule.
