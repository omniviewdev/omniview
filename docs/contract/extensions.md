# What a later version may add to `extensions.v2.json`

Omniview 0.37 is the first release that reads `extensions.v2.json`, and it keeps reading it as it does now for as long as it is installed. So this is fixed: **a host never refuses an installed plugin for what it does not know.**

## What a host does with what it does not know

| It does not know | It does |
| --- | --- |
| A member, a word or a test inside one point, offer or binding | Leaves out that one, and lists its place on the Extensions page as "Needs a newer Omniview". The rest of the plugin loads. |
| A member of the manifest itself | Ignores it, and lists it. |
| A plugin's offers and conditions read links of more than 64 types, or make more than 32 selections | Leaves out the offers, and then the conditions, over the bound, in the order they are written. |

The whole manifest is refused only for what no one part is to blame for: a document that is broken or over one of its own bounds (below), a control or format character in a member's name or in a text of a test of an outlet, one id for two points or for two offers (also when the host reads only one of the two), one contract export for two points, and an offer's id that is the export of another offer's command.

What depends on a part that is left out goes with it: the bindings of an offer, the offers at a point of the same plugin, and a menu or item that opens a view that is left out. An offer of another plugin at such a point waits, and says why. A condition that is not understood is never true: its binding is not there to hold. What is left out counts toward no bound.

A place is named by plain ids and positions, never by a value or by a name that is not a plain id.

The window decides what loads (`packages/omniviewdev-runtime/src/ui/extensions/newer.ts`). The host reads a manifest only for a command's question (`backend/pkg/plugin/extplace/newer.go`) and leaves out the same places for what it checks, held by `newer.cases.json`. It does not check labels, the form of an offer's id or whether a condition's field was requested, so it may keep more than the window, never less. The packager is strict: an author's typo fails the build.

## Additive, in `extensions.v2.json`

- A member of a point, an offer or a binding, or of anything inside one.
- A word of a closed set: a kind, a placement, a kind of action, a fact tag, a protocol of the host or a major of one, a test of a condition, a width or an alignment of a column.
- A source of a column's value (a new member of `value`), and a new point of the host: an older host leaves that offer out and keeps the rest.
- A higher bound on something inside one point, offer or binding (a longer label, more tests in a condition, more selectors).
- `facts`, the sets of facts of types that a plugin publishes, and `facts` on an offer at a point of the host that is at a resource, are such members: an older host ignores the first and leaves out each offer that has the second.
- A member of the manifest itself **only if it adds**. 0.37 ignores it and keeps everything else, so a member that takes away or narrows what another part does cannot be written there: it belongs in the part it changes.

## The role modules

The modules hold the code of every offer, also of the ones an older host leaves out. Such a host ignores the exports nobody asks for. It cannot ignore what a module does while it is read, so:

- **No new import path without a new document version.** A role module that imports a module 0.37 does not share is not run at all. An empty module in its place could make a guard or a consent look present, or absent, and is not put there.
- A name that a later version adds to a shared module is `undefined` on 0.37. A role module must not use it while it is evaluated, only inside the function that needs it, and must not take its absence for permission.
- A role module stays under 1 MiB.

## A new document, `extensions.v3.json`

What is proposed for it is in [`extensions-v3.md`](extensions-v3.md). A new document is needed for:

- A new import path of a role module, or a higher bound on its size.
- A member named `__proto__`, `constructor` or `prototype`, or a name with a control or format character.
- A member or a word that 0.37 reads now means something else.
- A bound is lower, or a member that was optional is required: a plugin that was taken would be left out.
- A bound of the whole document is higher: 256 KiB, 16 nested containers, 64 members in an object, 1024 items in a list. 0.37 refuses the whole of such a document.

## The gates of the contract

The install and load gates (`README.md`, K5 to K10) must not refuse a plugin because it needs a later revision of `host/extension-manifest@2`: the host leaves out the parts it does not know, as above. The same holds for `host/ui-extensions@2`, whose items are built into the plugin: an older host leaves its offers out. The index says so with the item `negotiated:additions` on both surfaces, and the check takes a later revision or a missing item of such a surface as a warning. Put it on a surface only where the host really leaves out what it does not know.
