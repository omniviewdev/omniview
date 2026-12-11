# Contextual resource ranking

Workspace: `~/Repos/omniviewdev/worktrees/context-resource-ranking`, branch `feat/context-resource-ranking`, based on `499893cda`.
Pull request: [#1066](https://github.com/omniviewdev/omniview/pull/1066).

Goal: break equivalent resource-name matches using the current route and scope. Clearing palette chips broadens eligibility without erasing the current place. Explicit filters and stronger name matches take precedence. No new UI copy or SDK operation.

## Dev tools

`scripts/ui-next-pods/observed-search.check.mjs` exercises exact-name ties between two observed connections in the real host. The benchmark in `bench/resourcenamesearch` measures relevance separately from query costs.

## Verification

On 100,000 resources, the intended target ranked first for duplicate names, broad prefixes, and same-tier typos. Mean NDCG@10 across six judged queries rose from 0.853 to 0.985. Exact-over-typo order, strict filters, and no-context order held. With two Go processors and 64 rounds, overall p95 was 55.83 µs without context and 59.71 µs with context. Both profiles used the same index and averaged 5.5 candidates and 5.83 allocations per query.

With Kubernetes plugin `bb0996d`, Chromium in server mode searched a real cluster through two connections. Exact and transposed names selected the ClusterRole without arrow keys. Enter opened the plugin's own resource page and its Permissions tab. Clearing the palette chips exposed both connections without losing the active connection preference. Older plugins without a registered native detail destination cannot open that kind from search. Native WKWebView was not exercised.
