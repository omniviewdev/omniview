# Schema pages: a guide for plugin authors

The host can draw a list and a page for any type in your catalog, with no screen of your own. It reads the type's catalog facts and, if you declare one, its `Presentation` block (`resourcev2.ResourceType.Presentation`, in the plugin SDK). A block is data. The host runs none of your code for it, and it grants nothing.

## When the host draws a type

- The host draws the **list** of a type unless one of your pages claims it, or the type says `Presentation.List: "none"`. A `list` or `filter-list` page claims it with `resourceType`. So does a `detail` page that names it and whose `definition.list` names a page.
- The host draws the **page of one object** unless a `detail` page of yours names the type.
- A page claims only types of its own plugin's catalog. A list page that names no type claims nothing.
- Every `detail` page must name its type in `resourceType`.
- The two host pages are `omniview.schema` and `omniview.schema-object`. Page ids that begin `omniview.` are the host's. A leaf of your sidebar may open `{ page: 'omniview.schema', params: { type } }`.

## What a type needs

| For | Declare |
| --- | --- |
| Values on the page of one object | a query dimension with `SelectsID`, point reads, and a history that is not `sensitive` |
| Columns, age, status and conditions | the members of `Presentation` below, and a schema the host can read |
| Editing | all of those under "Editing" below |
| A preview by your server | `DryRun` on the capability, the `mutationDryRun` feature and a provider that implements `DryRunMutator` |
| Sending changed fields instead of the whole object | `Patch` on the capability, the `mutationPatch` feature and a provider that implements `PatchMutator` |

The SDK refuses a catalog that declares `DryRun` or `Patch` without both the feature and the method.

## The block

| Member | What the host does with it |
| --- | --- |
| `Columns` | Adds them to the list, after the name, the identity dimensions, the status and the age. `Cell` is `text`, `number`, `bool`, `age`, `time` or `status`. A column of priority 1 starts hidden in a window under 1440 px wide. |
| `CreatedField` | Draws the age in the list and in the header of the page. |
| `StatusField`, `StatusRoles` | Draws the status word. A role is `healthy`, `running`, `progress`, `attention`, `error`, `stopped` or `info`. A `status` column needs roles. |
| `ConditionsField` | Draws the conditions on the page of one object. `Type` and `Status` are required. |
| `StatusConditions` | Takes the status word from a named condition. See below. |
| `ReadOnlyPaths` | Refuses an edit of these paths, on the page and in the host's apply. |
| `Group` | Nothing. It is for your own sidebar. |
| `List` | `"none"` means the type has no list of its own. |

Columns can change while a list is open: the host adds them when it learns of them.

### Paths

A path is 1 to 16 plain keys, from the root of the record's body. Each key is literal: `a.b` is one key with a dot in it. A key may not hold `*`, `?`, `[` or `]`, be only digits, or be `__proto__`, `constructor` or `prototype`.

A list asks for less than the SDK allows. A path whose encoded pointer is over 512 bytes, or that does not fit in the 15 KiB a list's pointers may take together, is not read, and its cells show dashes.

### Status from a condition

`StatusConditions` needs `ConditionsField`. Each entry is a condition type and the word for `True` and for `False`. The first entry whose type the record has decides. If it gives no word, or the record has none of the types, `StatusField` is used.

```go
StatusConditions: []resourcev2.StatusCondition{
    {Type: "Ready", True: "Ready", False: "Not ready"},
    {Type: "Available", True: "Available", False: "Unavailable"},
},
```

## Bounds

| Item | Most |
| --- | --- |
| Columns | 32 |
| Status words | 64, of 128 bytes |
| Read-only paths | 64 |
| Status conditions | 4 |
| Column id and title | 64 bytes each |
| Column description | 256 bytes |
| Group | 64 bytes |
| Keys in a path | 16, of 256 bytes |

All text must be UTF-8 with no control or formatting characters.

The SDK refuses to serve a catalog with a block that breaks a rule. A host that receives such a block drops that one block and keeps the type.

A host that does not announce `typePresentation` is sent no block. `StatusConditions` goes only to a host that also announces `statusConditions`.

## The size of the catalog, and what to leave out first

The whole catalog travels in one frame: at most 32 MiB, 262,144 messages and 1,048,576 fields. A catalog over a bound is refused whole. The SDK does not shorten it for you. A plugin with many types must leave blocks out itself.

The Kubernetes plugin fills the space in three passes. Each pass stops at the first type that does not fit.

1. The read-only paths of every type that can be edited.
2. The grouping word of every custom resource that can be listed.
3. The whole block of each type: built-in types first, then custom resources by name. This pass runs only if the first two fitted every type.

So when the third pass runs out of room, the last custom resources lose their columns and status first. In the same plugin, a type with no room for its read-only paths is offered no update.

## What the host will not draw

The host judges every member that names a value (columns, `CreatedField`, `StatusField`, `StatusConditions`, `ConditionsField`) against the schema of the type:

- With no schema, none of them is drawn.
- A type with a `sensitive` history gets none.
- **One secret mark anywhere in the schema takes away all of them**, for every field of the type: `writeOnly`, `x-sensitive`, or a `password`, `binary` or `byte` format. So does a schema construct the host does not model, such as `if`, `not`, `contains`, `propertyNames`, `unevaluatedProperties` or `$dynamicRef`.
- A path that looks like a secret's by its names, or that names the payload at the root of the body, is refused on its own.
- Otherwise the path must be declared by the schema and end at a single value. A conditions path must be a list of objects.

`ReadOnlyPaths`, `StatusRoles`, `Group` and `List` are used as sent.

No list waits for a schema. Opening a list may start one schema read beside it, and the columns appear when the host has judged them.

## A view file: your own Overview

A plugin may lay out the Overview of a type of its own as a YAML file, with no code. Write it in the format `omniview.view/v1`, name it under `views.files` in `plugin.yaml` with `capabilities: [views]`, and check it with `ov view check` (the plugin SDK's `docs/ov.md`).

The host draws it on its page of one object, in place of the Overview it makes itself. It is not used:

- where a `detail` page of yours names the type. Your plugin's page on the Plugins page says so;
- for a type that is `sensitive` or is not read by its ID;
- where the file names `representations` and the page reads another one.

- `facts`, `meters`, `table` and `tags` are drawn from the values the page may show. A path with nothing there is a dash; a value of another form, or an amount that cannot be read, is a question mark, "Not known"; a value that may be secret is dots, and is revealed in the fields.
- `conditions` cannot be left out. Where your file does not place them, they stand after your sections.
- `identity` and `fields` are drawn only where your file places them. The fields are drawn after every other section, wherever the file names them. Where the host names no conditions of the type, the fields are drawn although your file leaves them out, so that what is wrong with an object is not lost. A covered value can be revealed only in the fields.
- All of the view stands in the first frame that shows the object. No section and no row of facts appears or goes with what the object holds; only the rows of a table and of the conditions, and the lines of tags, follow it. A long text is one line, cut in the middle, its whole in the tip; in a narrow card the label stands above its value.
- A file that uses a word of a later Omniview costs the section that has it, and your plugin's page says so ([the contract](../contract/views.md)).
- A file that changes is used the next time the page of an object is opened. While your plugin is linked to its source folder, Refresh on the page takes it too.
- A table shows its first 20 rows; the rest are shown on request.
- While your plugin is linked to its source folder, its page on the Plugins page also names a type that no open connection has, and a path that the type's schema does not have, after you open the page of an object of the type.

A plugin with a `ui/` may write a view in TypeScript instead, as `ui/src/views/<name>.view.ts`:

```ts
import { defineView } from '@omniviewdev/runtime/ui/extensions/v2';

export default defineView({ type: 'example:apps.example.com/pools', sections: [{ id: 'conditions', kind: 'conditions' }] });
```

The build (`omniviewBundleV1()`, also while `vite dev` runs) writes `views/<name>.yaml` from it, which is the file that `ov`, the packager and Omniview read: commit it and name it under `views.files`. The module is read as data and none of it runs. With `CI` or `OMNIVIEW_VIEWS=check` set, the build writes nothing and fails where the YAML is behind its source.

## Editing

The host's page offers Edit, as a form or as YAML. Review shows the change list. Continue asks the person in the consent window, and the write is `omniview/resource.apply.v1`.

A `mutationUpdate` capability is not enough. All of these must hold:

- Your provider implements `Getter`, for the point read, and `Mutator`.
- The type is read by ID and its history is not `sensitive`.
- The type has a default representation (or only one), and the record was read in it, complete.
- The record has a source revision and an incarnation.
- The host can list where the write-only values of the type are. An object that holds one also needs `Patch`.

Where one does not hold, the page offers no Edit and says why.

- A field your schema marks `readOnly` is refused by the page. A path in `ReadOnlyPaths` is refused by the page and by the host.
- Without `DryRun`, the review says the server has not checked the change.
- Without `Patch`, the host sends the whole object. With it, the host sends the changed fields, but an edit that a patch cannot carry is still sent as the whole object.

Your own editor page can use the same write: `runAction` with `omniview/resource.apply.v1` and `{"object": …, "expectedRevision": …}`. It runs only for the resource the page on screen shows, in the page's connection, with the incarnation the page read. A browser document and the stable build cannot apply. See [the conditions](MIGRATING.md#a-page-can-apply-an-edit-to-the-record-it-shows).

## Write-only values

The schema page does not draw a value your schema marks `writeOnly`: not in the overview, not in Raw, not in the form. An object that holds one is not edited as YAML, and saving it needs `Patch`. The host's apply refuses a write that would remove, replace or move a stored write-only value.

This is what the screens draw and what apply checks. It is not an access boundary. In particular, **an update sent through `Mutate` is not checked** against write-only places.

## Connections

A schema page on screen starts its connection if it is not started. If the start is refused, the page says why and offers Retry. A connection stopped while the page is up stays stopped until the person returns to the tab.

## Pages of your own

The host's generic pages are host code that reads a type's catalog facts. Your plugin page may still be code. The rule (R11, amended) is: "a plugin page may be code, a view document, or a view document with named parts replaced by code".
