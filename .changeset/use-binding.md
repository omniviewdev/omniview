---
'@omniviewdev/runtime': minor
---

`@omniviewdev/runtime/ui/v2` gives a plugin `useBinding(binding, projection?)`, the hook that reads a binding (`omniview.binding/v1`, the plain value that the host's data plane opens) and answers `{ data, state, refresh }`, and the one state that every binding reports.

- `useBinding` reads a `resources` binding (the records of a collection) or an `object` binding (one record, or none). `undefined` reads nothing and says `idle`. The binding opens once its connection is ready and again when the connection is replaced. A plugin's own pages read the data of their own plugin, as `useResources` does, and a contribution reads the data of the contributor's plugin: its copy of the entry names it in every binding. An equal delivery renders nothing, and the views it opens are held with those of `useResources`: the same linger of 300 s and the same bounds.
- `DataState` (`phase`, `freshness`, `coverage`, `truncated`, `asOf`, `source`, `error`, with the words `DataPhase`, `DataFreshness`, `DataCoverage` and `DataTruncation`) says where a binding is, how it stands to its owner, whether it is all of what it names (`unknown` is never healthy), which bound cut it short, when the owner last confirmed it and, for a failure, a code and the host's own sentence. `listSourceStateOf(state, retry?)` and `detailStateOf(state, retry?)` map it onto the page contract's `ListSourceState` and `DetailState`, so that no plugin writes its own mapping.
- The types `Binding`, `ResourcesBinding`, `ObjectBinding`, `BindingProjection`, `BindingResult`, `BindingData`, `BindingListState` and `BindingDetailState` name what the functions take and give. The host refuses a field that the binding's source does not define, and `state` says which.

The store under `useResources` and `useBinding` is one: the store of a view and the registry that holds views for their linger moved to `src/viewdata/`, and `ViewDataEvent` gains the optional `state` that the host tells with an event that carries a status. The main entry still exports `useResources`, `openSourceView`, `SourceViewClient` and `SourceViewSnapshot`, and `SourceViewSnapshot` gains `state`.
