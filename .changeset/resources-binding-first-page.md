---
'@omniviewdev/runtime': minor
---

`ResourcesBinding.first` accepts `'page'` to show the first staged rows of a loading collection through `useBinding`, without another provider read. The page has partial coverage and is replaced in full when the snapshot finishes. Leave `first` out or set it to `'none'` to wait for the snapshot as before.
