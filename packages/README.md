# Omniview UI Packages

This directory contains the UI packages used by Omniview. pnpm manages the workspace; package scripts run Vite and the local pinned TypeScript compiler.

## Linting plugin views

Run `pnpm lint:native` at the workspace root for fast feedback. Build the workspace packages with `task packages` first so typed lint can resolve their declarations. Run `pnpm lint` for the full gate, which adds CSS and unused files and dependencies.

UI code is linted by Oxlint only. Silence a rule with `oxlint-disable-next-line`, name the rule and explain why it does not apply; an unused directive is an error. The React Compiler does not read these comments: a component that must not be compiled says `'use no memo'`.

### Linting a plugin

`@omniviewdev/vite-plugin` publishes two Oxlint configs. A plugin may look like the host; it need not.

| File                 | Holds                                                                                                                                                                                                                                                                           |
| -------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `oxlint.json`        | Rules that find bugs, for every plugin: type-aware TypeScript, React hooks and React Compiler, the view guards (native select controls, background fetches that replace readable content), and a ban on the retired `@omniviewdev` UI libraries and on deep imports of the kit. |
| `oxlint-strict.json` | The host's house style on top, if you want it: `curly`, `type` over `interface`, array, member and parameter style, naming and member order, exhaustive switches, and the like.                                                                                                 |

Both files come with `@omniviewdev/vite-plugin` 0.38.0 or later; an earlier one holds only a few correctness rules, and lint still passes with it. Install `oxlint` 1.98.0 or later and `oxlint-tsgolint` 7.1.2000 or later, add `.oxlintrc.json` beside the plugin's `tsconfig.json`, and set `"lint": "oxlint src"`:

```json
{
  "extends": ["./node_modules/@omniviewdev/vite-plugin/oxlint.json"],
  "categories": { "correctness": "error" }
}
```

For the house style, add `"./node_modules/@omniviewdev/vite-plugin/oxlint-strict.json"` as a second entry of `extends`.

`extends` takes a file path, not the package name. It merges rules, overrides, JS plugins and type-aware options; where two files name a rule, the later one wins. It does not merge `categories` or `ignorePatterns`: without `categories` Oxlint adds its own default set, and build output is skipped only if `.gitignore` or your `ignorePatterns` names it.

Naming a rule under your own `rules` replaces the whole published entry, options included, also when you give only `"warn"` or `"error"`: repeat the options. A plugin that adds its own `no-restricted-imports` repeats the two published bans.

Tests and stories are exempt from the React rules and the view guards: the published config turns them off in an override, which wins over your `rules`. To hold those files to a rule, name it under your own `overrides`:

```json
"overrides": [
  {
    "files": ["**/*.test.*", "**/*.spec.*", "**/*.stories.*", "**/test-setup.*", "**/__tests__/**"],
    "rules": { "react/rules-of-hooks": "error" }
  }
]
```

The host's layout, WebKit and kit guards are not published: they hold the host's own tree.

### Formatting a plugin

The same package holds the host's [Oxfmt](https://oxc.rs/docs/guide/usage/formatter.html) rules in `oxfmt.json`: 100 columns, single quotes, semicolons, trailing commas, one layout for objects. Using them is opt-in; nothing in the build asks for them. It comes with `@omniviewdev/vite-plugin` 0.37.1 or later.

Install `oxfmt` 0.84.0, the version the host pins (another version may lay out some code differently), and add `oxfmt.config.ts` beside the plugin's `tsconfig.json`. Oxfmt's JSON config cannot extend another file, so the file is imported:

```ts
import { defineConfig } from 'oxfmt';
import shared from './node_modules/@omniviewdev/vite-plugin/oxfmt.json' with { type: 'json' };

export default defineConfig(shared);
```

To change or add an option, spread the shared one: `defineConfig({ ...shared, ignorePatterns: ['generated/**'] })`. Set `"format": "oxfmt src"` and `"format:check": "oxfmt --check src"`.

Keep component-specific continuity tests with the consuming UI.
