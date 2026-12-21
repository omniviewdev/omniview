# Settings K10: indent-token migration of Menu, PathTree, PipelineTree

Status: done on `wip/settings-k10` (kit verify exit 0).

- `PathTree`, `PipelineTree`: depth math on `--ov-row-inset`, `--ov-indent-step`, `--ov-disclosure-size`, `--ov-indent-gap`. The `--_step: 16px` and the 12px arrow slot are gone. Both left the stylelint depth-math exemption (only `Tree` and the shell `Tree` keep it until K11). `PipelineTree` glyph is 16 (`--ov-glyph-size`).
- `Menu`: body inset 4 (pill inset), inset tracks `--ov-row-inset`, mark/icon/arrow slots `--ov-glyph-size + --ov-indent-gap`, separators inset 4 more, nested groups indent `--ov-indent-step`, submenu overlap 4. Border stays `--ov-border-popup` (plan said control: much brighter; not applied).
- `Select`: `SelectOption.group` draws runs of a shared group as `optgroup`; example `Grouped`.
