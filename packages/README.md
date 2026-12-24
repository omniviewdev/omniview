# Omniview UI Packages

This directory contains the UI packages used by Omniview. pnpm manages the workspace; package scripts run Vite and the local pinned TypeScript compiler.

## Linting plugin views

Run `pnpm lint:native` at the workspace root for fast feedback. Build the workspace packages with `task packages` first so typed lint can resolve their declarations. Run `pnpm lint` for the full gate, including React compiler checks, architecture rules, UI policy and CSS. Only file-local checks use the content cache.

Use `oxlint-disable-next-line` for native rules and `eslint-disable-next-line` for compatibility rules. Name the rule and explain why it does not apply. Both tools reject unused directives.

Plugin projects can extend `./node_modules/@omniviewdev/vite-plugin/oxlint.json` in `.oxlintrc.json` for the shared correctness rules. These do not replace the view guards below.

Plugin authors can use the same ESLint flat config as `ui-next`. Import the tooling subpath from an `@omniviewdev/vite-plugin` release that includes it. Add the preset to the existing config that parses your view sources:

```js
import { viewGuards } from '@omniviewdev/vite-plugin/eslint';

export default [
  // Existing JavaScript/TypeScript parser configuration.
  viewGuards({
    files: ['src/**/*.{jsx,tsx}'],
    ignores: ['**/*.test.*', '**/*.stories.*'],
  }),
];
```

Choose the globs for your plugin. The preset checks native select controls and background fetches that replace readable content. It does not configure a parser, load Vite, or run browser probes. Keep component-specific continuity tests with the consuming UI.
