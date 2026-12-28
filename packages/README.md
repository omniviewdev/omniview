# Omniview UI Packages

This directory contains the UI packages used by Omniview. pnpm manages the workspace; package scripts run Vite and the local pinned TypeScript compiler.

## Linting plugin views

Run `pnpm lint:native` at the workspace root for fast feedback. Build the workspace packages with `task packages` first so typed lint can resolve their declarations. Run `pnpm lint` for the full gate, which adds CSS and unused files and dependencies.

UI code is linted by Oxlint only. Silence a rule with `oxlint-disable-next-line`, name the rule and explain why it does not apply; an unused directive is an error. The React Compiler does not read these comments: a component that must not be compiled says `'use no memo'`.

Plugin projects extend `./node_modules/@omniviewdev/vite-plugin/oxlint.json` in `.oxlintrc.json`, with `oxlint` 1.98.0 or later:

```json
{ "extends": ["./node_modules/@omniviewdev/vite-plugin/oxlint.json"] }
```

It holds the shared correctness rules and the view guards, which report native select controls and background fetches that replace readable content. Tests and stories are left out. The guards need no type information, run no browser probes and do not load Vite. Keep component-specific continuity tests with the consuming UI.
