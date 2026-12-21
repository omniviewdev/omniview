# Agent reply budgets

The budgets that the relay's replies are held to, and the benchmarks that measure them. A row says what is measured and by which benchmark. It holds no number that was not measured in the container described below, and none is asserted in a test.

## Where the numbers come from

| | |
| --- | --- |
| Status | Not yet measured. A row is filled in a 2-CPU container, labelled "local approximation, 2-CPU container on Apple arm64", with the dataset, the backend and the commit named, as the median of five. |
| Run | The compiled benchmark binary with `-test.short -test.run=^$ -test.count=5 -test.benchtime=500ms -test.benchmem -test.cpu=2`, one benchmark at a time. |

## The reply path (AC1 PR 5)

`internal/mcprelay` `BenchmarkReply` makes the reply of three values at the least (8 KiB), the default (32 KiB) and the most (256 KiB) size that a person can set. It reports time, bytes and allocations for each, `result-B/op`, the bytes of the whole result as written (the quantity that the size bounds), and `text-B/op`, the bytes of the text block alone.

| Value | Sub-benchmark | Targets (from the plan) | Measured |
| --- | --- | --- | --- |
| The catalog of 500 tools, with a resource type named | `catalog of 500 tools/<size>` | At most 0.2 ms and 3 percent more bytes than the value alone | not yet |
| A list of 200 records of about 600 bytes | `list of 200 records/<size>` | The same | not yet |
| A read of 5,000 log lines | `read of 5000 log lines/<size>` | The same | not yet |

## Host family replies (AC1 PR 6)

`internal/mcprelay` `BenchmarkHostReply` makes the reply of a graph answer that the family has cut already, of about half of what each size holds, at the least, the default and the most size. It reports time, bytes and allocations, and `result-B/op`, the bytes of the whole result as written.

| Value | Sub-benchmark | Targets (from the plan) | Measured |
| --- | --- | --- | --- |
| A graph answer of nodes, about half of the size | `graph answer/<size>` | At most 0.2 ms | not yet |

The cost of what the family does before the relay frames its answer (the sizes of its entries, in `backend/pkg/agentout` `BodyCost`) is measured by the benchmarks of `backend/pkg/graphtools`.

The 3 percent target cannot be met for a whole reply: the body is written twice (text and structured content) and the envelope and the provenance are added. `MIGRATING.md` says what the smallest replies cost. The entries a reply keeps at each size are asserted by `TestReplyKeepsMoreAtALargerSize`, which does not assert a number of bytes.
