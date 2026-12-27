---
'@omniviewdev/runtime': minor
'@omniviewdev/vite-plugin': minor
---

Extensions v2: one builder and one `when`. **Breaking** for the source of `ui/src/extension.ts`; a packed `extensions.v2.json` means the same (the members of an offer may stand in another order), and installed plugins work as they did.

- `defineOffer(point, options)` is the only builder. `defineViewOffer`, `defineMenuOffer`, `defineItemOffer` and `defineCellOffer` are gone, and so is `targets`: the first argument is the point (not `point.protocol`), and an offer is for one point.
- `when` is one object, `{ type?, serves?, linked?, labels?, facts? }`, in place of a list of tests: `when: [{ field: 'kind', equals: 'Thing' }]` is `when: { facts: { kind: 'Thing' } }`, `{ label: key }` is `labels: { key: { exists: true } }`, and no `when` means everywhere.
- A menu item or a bar's item that opens a view of yours says `opens: 'offer-id'` instead of `action: { kind: 'openView', point, offer }`.
- `linked` is a list of types (or `{ types, relationships, includeWeak }`), and a column's is one type. A type of another plugin is named with `types({ owner, provider, type })`, not as text with `of`.
- `requests` may be left out where an offer asks for no facts.
