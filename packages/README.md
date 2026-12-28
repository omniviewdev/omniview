# Omniview UI Packages

This directory contains the UI packages used by Omniview. pnpm manages the workspace; package scripts run Vite and the local pinned TypeScript compiler.

## Linting plugin views

Run `pnpm lint:native` at the workspace root for fast feedback. Build the workspace packages with `task packages` first so typed lint can resolve their declarations. Run `pnpm lint` for the full gate, which adds CSS and unused files and dependencies.

UI code is linted by Oxlint only. Silence a rule with `oxlint-disable-next-line`, name the rule and explain why it does not apply; an unused directive is an error. The React Compiler does not read these comments: a component that must not be compiled says `'use no memo'`.

### Linting a plugin

A plugin lints with the host's rules, which `@omniviewdev/vite-plugin` publishes. Install `oxlint` 1.98.0 or later and `oxlint-tsgolint` 7.1.2000 or later, add `.oxlintrc.json` beside the plugin's `tsconfig.json`, and set `"lint": "oxlint src"`:

```json
{
  "extends": ["./node_modules/@omniviewdev/vite-plugin/oxlint.json"],
  "categories": { "correctness": "off" }
}
```

`extends` takes a file path, not the package name. It merges the config's rules, overrides, JS plugins and type-aware options. It does not merge `categories` or `ignorePatterns`: without `categories` Oxlint adds its own default set, and build output is skipped only if `.gitignore` or your `ignorePatterns` names it.

The config holds type-aware TypeScript rules, the React hook and React Compiler rules, the view guards (native select controls, and background fetches that replace readable content) and a ban on the previous UI libraries and on deep imports of the kit. Tests and stories are left out of the React and view rules.

To set a rule off or change it, name it under `rules`. A rule named there replaces the published options: a plugin that adds its own `no-restricted-imports` repeats the two published bans. Turn a rule off for tests under `overrides`.
