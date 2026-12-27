# Status: DQ4, PR 2 (a reader names the fields it takes, inside lists too)

- Goal: a list can name what it draws of each record and be sent only that. `DQ4.md` has the whole plan.
- Worktree: `../worktrees/dq4-fields`
- Branch: `perf/dq4-fields-app`

## Log

- 2026-12-23: a projection could cut a body to pointers, and no list of a plugin used it, for four reasons. A list could be named whole or by one index only, so the names of a Pod's containers cost their probes and environments. A parent whose named fields were all missing went with them, so a Deployment with no ready replica looked like one with no status. An action whose condition reads a missing field was not offered, because nothing said whether the field was cut or absent. And the whole body was decoded before it was cut.
- 2026-12-23: `*` in a pointer names each element of a list. The kinds of the Kubernetes plugin already write their filter paths so.
- 2026-12-23: the decoder steps over what the reader did not name, so the pass that pruned the decoded tree is gone. The maps and lists on the way to a named field stay.
- 2026-12-23: a cut record says which fields its reader named (`coverage.fields`). The conditions of actions read it, and the relationship menu's own way to fill in absent fields is gone.
- 2026-12-23: one module makes JSON pointers in the host's pages (`ui-next/plugins/host/pointer.ts`). There were six copies.
- 2026-12-27: what is covered (`conceal`) and what is lent to another plugin is judged by the whole record, so for these two readers the record is decoded whole and cut after (`sourceFieldMask.cut`). Every other reader's is cut as it is decoded. A field of every item (`*`) is judged in each.

## Measured

The host with no cluster, 300 and 5,000 Pods of 5.2 KB, with the 31 pointers that the Pods list needs: 1.65 MiB become 0.52 MiB, and 27.6 MiB become 8.7 MiB.

## NOT verified

- The desktop app on macOS.
- No list names its fields yet: the Kubernetes plugin's lists do in PR 3, and the numbers in the app come with it.
