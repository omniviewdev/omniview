# EX11 · Tests of the extension track: the seam's controls audited, the unit tests held to their mutants, the dead code and the waits taken out

- Goal: the closing review of the extension track's tests. The owner's standing instruction: "thorough review after each stage, including cleanup of bloat, dead code and unnecessary code"; he has been burned by test bloat and slow CI. No behaviour changed: product code changed only where it was proved dead.
- Worktree: `~/Repos/omniviewdev/worktrees/ex11-tests`. Branch: `ext/ex11-tests`, cut from `origin/main` a2c4f4297. The other half of EX11 (the documents) is `status/EX11-docs.md`'s.
- Track file: `status/EX.md`. Rule 28 (a control can fail for the right reason) and the owner's test-size rule are what this holds the tests to.

## Step 1. Measured first (2026-11-30, macOS arm64, load average 3 to 7, other agents share the machine)

Lines are `wc -l` of the files. Product is the files that exist for the extension track alone (the mixed files, `PluginHost.tsx`, `sidebarMount.ts`, `palette.ts`, are not counted); tests are the files that test them.

| Area | Product lines | Test lines | Ratio | Tests | Test time (sum of tests) |
|---|---|---|---|---|---|
| Host authority (`extensionAuthority`, `Contract`, `Declarations`, `Diagnostics`, `Limit`, `Projection`, `Window`, `Words`, `Settings`, `Runtime`, `RoleLoader`, `Feature`, `Related`, `ExtensionView`) | 4,004 | 4,702 | 1.17 | 261 | 0.62 s |
| Host menus (`extensionMenu`, `MenuNavigation`, `pageMenus`, `detailMenuTarget`, `ListWithMenus`, `terminalExtensionMenu`, `TerminalMenuContent`, `DetailOutlets`, `OverviewOutlets`, `DetailScalar`) | 1,811 | 3,418 | 1.89 | 192 | 7.20 s |
| Host commands (`extensionCommand`, `ExtensionCommandQuestion`) | 510 | 1,004 | 1.97 | 104 | 0.33 s |
| Extensions page | 821 | 766 | 0.93 | 47 | 0.50 s |
| Slot overlay (`SlotOverlay`, `slotMarkers`, `slotBadges`, `slotLabels`, `slotSwitch`) | 881 | 795 | 0.90 | 50 | 1.26 s |
| **Host extension code** | **8,027** | **10,685** | **1.33** | **654** | **9.9 s** (10.1 s wall for the 30 files, cold transform cache) |
| Runtime UI (`ui/extensions`: `json`, `v1`, `wire`) | 745 | 474 | 0.64 | 212 | 1.1 s |
| Packager (`vite-plugin/src/extensions`; `extensions-v1` and `extensions-dev` tests; the pair fixture is not counted) | 1,965 | 921 | 0.47 | 41 | 20 s wall (real Vite builds and a type check each) |
| Go read broker (`extensionread` and the `extension_read*`, `extension_root`, `extension_shell_route` files of `resource`) | 2,184 | 2,132 | 0.98 | 49 | 0.3 s of tests, 0.6 s with the package |
| `internal/devcompose` | 3,226 | 2,783 | 0.86 | 73 | 1.0 s |

(`PluginHost.menuCommand.test.tsx` is the native window's menu commands, not the extension track's: it is out of the table.)

The three heavy files are the menus' integration tests: `PluginHost.pageMenus.test.tsx` 3.3 s, `PluginHost.detailOutlets.test.tsx` 2.2 s, `terminalExtensionMenu.test.tsx` 1.1 s. Everything else of the host runs in well under a second.

The seam (`SEAM_PHASES=extensions`, `bin/Omniview-server` of this tree, clean environment, one engine at a time): the phase takes 20.4 s in WebKit and 20.5 s in Chromium (host start excluded); `SEAM_CONTROL=extensions` takes 22.9 s and 23.5 s with all 73 controls detected in each. Three fixed sleeps are 3.6 s of each run (600 ms, 1,500 ms, 1,500 ms).
