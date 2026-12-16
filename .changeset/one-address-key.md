---
"@omniviewdev/runtime": minor
---

Add `addressKey(address)`, the one key of a resource's address: the bytes Go's `resourcev2.AddressKey` writes, or `undefined` for an address Go refuses (an empty provider, authority, type or id, an empty or repeated dimension, text that has no UTF-8 form). The same address has the same key whatever order its scope is in, and the key is the text `HostRecord.addressKey` and a hub resource's `addressKey` carry. It is exported from `@omniviewdev/runtime/ui/v2`, and from `@omniviewdev/runtime/api` with `addressOfKey(text)`, which reads back only the exact bytes `addressKey` writes.

Breaking: `resourceKeyOf` is removed from `@omniviewdev/runtime/ui/v2` and from the copy of that entry a contribution is given, which passes `addressKey` in its place. Its text had no version tag (`["omniview.address.v1", …]`) and was not Go's, so a plugin that stored a `resourceKeyOf` key holds text that `addressKey` no longer writes: take the key of a record from `record.addressKey`, or write it again with `addressKey`. `resourceDeleteAddressKey`, which the runtime kept for its own delete flow, is gone with it.

`sceneOf` and `membersOf` take the key of a resource from the hub's `addressKey` where they wrote a `resourceKeyOf` key, so the id of a node of a scene, and the members `membersOf` writes, are the hub's key now. A caller that keeps such an id (a saved selection, say) holds the old text, and finds no node by it.
