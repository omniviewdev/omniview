# List selection independent of actions

Goal: select individual or all loaded matching rows in a desktop resource list, then choose an action. Selection must not require delete permission or resolve mutation targets during rendering. Header checkbox uses native unchecked, mixed, and checked states. Select all snapshots the currently loaded matching rows, including rows outside the viewport; later arrivals are not implicitly selected. The delete confirmation retains its own 50-target limit and Resource v2 admission.

Host worktree `../worktrees/ui-next-list-selection`; Kubernetes worktree `../worktrees/kubernetes-list-selection`. Branch `wip/ui-next-list-selection` in each.

- 2026-12-02: Existing kit `DataTableSelection.all` supports native mixed state. The list never supplied it. Existing host selection captured delete targets when a row was selected and scanned filtered data to resolve them on selection changes. Kubernetes `KindRow.key` comes from `HostRecord.key`, not the displayed name. Implement generic list actions and measure mount, live updates and selection near the tail against the merged checkout in native WKWebView.
