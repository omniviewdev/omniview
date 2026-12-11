# Omniview UI Packages

This directory contains the UI packages used by Omniview. pnpm manages the workspace; package scripts run Vite and the local pinned TypeScript compiler.

## Linting plugin views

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
