# What a later version may add to `extensions.v2.json`

Omniview 0.37 is the first release that reads `extensions.v2.json`, and it keeps reading it as it does now for as long as it is installed. So this is fixed: **a host never refuses an installed plugin for what it does not know.**

## What a host does with what it does not know

| It does not know | It does |
| --- | --- |
| A member, a word or a test inside one point, offer or binding | Leaves out that one, and lists its place on the Extensions page as "Needs a newer Omniview". The rest of the plugin loads. |
| A member of the manifest itself | Ignores it, and lists it. |
| Nothing, but the document is broken, over a bound of the whole document, or has a control or format character in a member's name or in a test of an outlet | Refuses the whole manifest, as before. |

What depends on a part that is left out goes with it: the bindings of an offer, the offers at a point of the same plugin, and a menu or item that opens a view that is left out. An offer of another plugin at such a point waits, and says why. A condition that is not understood is never true: its binding is not there to hold.

The window (`packages/omniviewdev-runtime/src/ui/extensions/newer.ts`) and the host (`backend/pkg/plugin/extplace/newer.go`) cut the same way, held by `newer.cases.json`. The packager is strict: an author's typo fails the build.

## Additive, in `extensions.v2.json`

- A member of a point, an offer or a binding, or of anything inside one.
- A word of a closed set: a kind, a placement, a kind of action, a fact tag, a protocol of the host or a major of one, a test of a condition.
- A higher bound on something inside one point, offer or binding (a longer label, more tests in a condition, more selectors).
- A member of the manifest itself **only if it adds**. 0.37 ignores it and keeps everything else, so a member that takes away or narrows what another part does cannot be written there: it belongs in the part it changes.

## A new document, `extensions.v3.json`

- A member or a word that 0.37 reads now means something else.
- A bound is lower, or a member that was optional is required: a plugin that was taken would be left out.
- A bound of the whole document is higher: 256 KiB, 16 nested containers, 64 members in an object, 1024 items in a list. 0.37 refuses the whole of such a document.

## The gates of the contract

The install and load gates (`README.md`, K5 to K10) must not refuse a plugin because it needs a later revision of `host/extension-manifest@2`: the host leaves out the parts it does not know, as above.
