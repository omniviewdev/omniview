# Configure background resource inventory

The new shell's palette finds resources in started connections without first opening their lists. By default, background inventory follows the types and scopes registered in each connection's catalog. A type must support both enumeration and exact Get. Omniview never starts a connection for this work, and the provider must authorize every read with the connection's own credentials.

Each window checks every 15 seconds which types the provider serves, so newly registered types can become searchable without reconnecting or adding rules. A check does not reach the cluster: a provider that watches its types, as Kubernetes does, serves a new one by itself. Every five minutes one window asks the provider to discover its types again, for a provider that does not watch them, or may not. Inventory rotates continuously through a connection's types and partitions when they do not fit in one batch. The next refresh is due two minutes after a pass ends. A type that Omniview already follows, for a list or for the resource graph, is read from what Omniview holds, and the provider is asked only for the others. Work is bounded, so results may take time to appear. An empty search result does not prove absence.

Each type is listed once for its whole scope, for example every namespace of a cluster at once. If the provider refuses that, the inventory reads the values of the scope and lists each one it may, and it remembers the refusal until the connection starts again. The first scan of a connection starts once a page has loaded through it, or after 10 seconds with no page. A scan pauses while a page loads, for at most 10 seconds for each page.

Windows in one Omniview instance can share matching provider reads while scanning the same connection. Each window checks its own access again for every page, keeps a private index and reports its own incomplete coverage. Windows with different provider grants or at different points in rotation may read separately. A window also reads separately when a page is too old, predates a change it observed, or did not fit in the instance's memory budget. Pages read while only one window is attached are not kept for later arrivals. Closing a window does not cancel a shared read while another window remains; closing the last window does.

The index stores resource identity, names and search context, not resource bodies. Enumeration may transport bodies from a provider; the index does not keep them. Typing a search does not call the provider. Choosing a result checks that exact resource again.

The private index lives in `resource-inventory.session/index.db` under the instance state root. Only the authenticated window attachment that acquired an entry can search or resolve it. Closing or replacing the attachment withdraws its results immediately and queues disk cleanup. Omniview removes the index at shutdown and discards any crash residue on the next start, including when inventory is disabled. Files are restricted to the local OS user, not encrypted by Omniview.

## Disable or restrict inventory

Restart Omniview with `OMNIVIEW_DISABLE_ESTATE_INVENTORY=1` to turn off all background inventory. Alternatively, create `resource-inventory.yaml` in the instance's state root (beside `windows.json`) with:

```yaml
disabled: true
```

The host reads the file on startup. Restart after each change. A missing file or a file with only tuning uses catalog defaults. A malformed file disables background inventory instead of falling back to defaults. Disabling inventory does not change results from resource views you already opened in that window.

If the file contains a `plugins:` mapping, it enables only the plugins listed with nonempty rules. An empty list denies that plugin; an omitted plugin is also denied. An empty mapping (`plugins: {}`) disables all background inventory. When upgrading with an explicit mapping, Omniview does not expand it to more types or plugins. With the old shipped defaults gone, unlisted plugins stop receiving background reads. Remove the mapping to use catalog defaults.

## Tune inventory limits

Set `tuning` in the same `resource-inventory.yaml` file. Tuning changes resource use, not which providers or scopes the host can read. Omit fields to use their defaults. These are the defaults:

```yaml
tuning:
  disk_budget_mib: 512
  owner_budget_mib: 0
  hot_cache_mib: 8
  workers: 3
  page_size: 128
  page_pace: 10ms
```

| Field | Range | Effect |
| --- | --- | --- |
| `disk_budget_mib` | 16–4096 MiB | Caps the instance's index file. A tight budget can limit which entries the inventory can keep. |
| `owner_budget_mib` | 0 for automatic; positive sizes clamp to the automatic limit | Caps charged index bytes across all routes and scopes of one host-issued window attachment. The automatic limit is three quarters of the disk budget available for ingestion after the cleanup reserve (360 MiB with the default disk budget). |
| `hot_cache_mib` | 0–32 MiB | Bounds the memory cache for decoded entries. Zero disables the cache. Eviction does not remove entries from search. |
| `workers` | 1–8 | Caps concurrent acquisition work across started connections. Each connection still runs one job at a time. |
| `page_size` | 1–256 | Caps the number of resources requested per page. Smaller pages reduce per-request work but may require more requests. |
| `page_pace` | 1ms–1s | Sets the minimum pause between successive acquisition jobs on one connection. |

The owner budget charges stored entries, including index keys and partition overhead. It does not reserve physical space. The file also contains spare and copy-on-write pages and can reach the instance cap first. One attachment reaching its own budget pauses its acquisition without pausing other attachments; the instance cap can still limit everyone. Budget-limited searches report incomplete coverage. Existing authorized results remain usable.

The scheduler also caps active acquisition at 128 route batches and 1,024 scope jobs per attachment, within instance caps of 256 batches and 2,048 jobs. A route batch is one attachment's work on one started connection. The scheduler rotates ready routes and limits each to one active operation. These limits reduce contention but do not reserve worker slots or guarantee completion time. Skipped work is reported as incomplete.

Nonnegative integers and nonnegative duration strings such as `40ms` clamp to the ranges above. Unknown fields, negative values and invalid types disable background inventory. For example, to reduce the index budget, turn off the hot cache and pace acquisition more slowly:

```yaml
tuning:
  disk_budget_mib: 128
  owner_budget_mib: 64
  hot_cache_mib: 0
  workers: 1
  page_size: 32
  page_pace: 40ms
```

## Restrict inventory to exact types and scopes

Rules are optional administrator restrictions, not setup for search. Use the provider's exact type, representation and query dimensions. This restricts inventory to Kubernetes Services in `default` and `checkout`:

```yaml
plugins:
  kubernetes:
    - type: k8s:/services
      representation: kubernetes.model.v1/v1
      partition_by: namespace
      scope:
        - {dimension: namespace, match: oneOf, values: [default, checkout]}
        - {dimension: name, match: any}
```

- `type` and `representation` are exact provider tokens, not patterns. An explicit restriction can list up to 32 distinct types per plugin. This limit does not apply to automatic discovery.
- `scope` names every query dimension other than a discovered partition. For a dimensionless type use `scope: []`. Explicitly use `any` for query-only dimensions, and use `oneOf` with exactly one value for each fixed identity dimension.
- `partition_by` names one identity dimension whose values the provider can discover on that connection. Omit its constraint to use the provider's available values, or constrain it with `oneOf` to use only matching values. An empty list discovers no resources. If the provider cannot supply values, the host does not scan that partitioned kind. To read a single namespace without discovery, omit `partition_by` and specify that namespace with `oneOf`.
- Rules apply only to started connections with matching enumeration and exact Get support. They never start a connection or broaden its scope.

## Native and browser ownership

A native window uses the ID supplied by Wails' native transport. A browser document must match its own registered Wails events socket; naming a window or receiving a fallback window does not grant an attachment. Browser reconnects replace the previous attachment. The host uses its own attachment identity for both grants and budget, never a tenant or owner label supplied in a request. A fresh attachment has a fresh budget and cannot reuse another attachment's coverage or handles. The audit gateway and external agent tools cannot start or query the inventory.

This boundary separates attachments in one running instance. It is not user or tenant authentication, does not group multiple attachments from the same person, and does not share budgets or revocations across instances. An application serving independent remote tenants would also need authenticated server-side identity, tenant-scoped provider credentials and policy, and distributed revocation and resource controls. Do not treat this index as production multi-tenant isolation.
