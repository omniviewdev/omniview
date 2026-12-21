# settings K1: indentation tokens

- Tokens added to `packages/kit/tokens/manifest.ts` (`LAYOUT_TOKENS`): `--ov-indent-step` 20, `--ov-disclosure-size` 16, `--ov-indent-gap` 4, `--ov-row-inset` 8, `--ov-glyph-size` 16, `--ov-settings-label-col` 200, `--ov-settings-control-max` 420, `--ov-page-pad` 24. Generated files and API report regenerated.
- `stylelint.config.mjs` refuses `calc(… * <n>px)` / `calc(<n>px * …)` depth math in every stylesheet (`* 1px` unit casts and `--ov-text-scale` math are allowed). Exempt: `Tree`, `PathTree` internals. Temporary exemptions for `PipelineTree` and `ui-next/shell/Tree.module.css`, which still carry literal depth math: delete them in K10 / K11.
- README "Indentation" section documents the rule.
- No consumer uses the tokens yet.
