// Format rules: the preset that plugins can use too, plus this repository's exclusions.
// `pnpm format` writes, `pnpm format:check` checks (part of `pnpm lint`). See CONTRIBUTING.md.
import { defineConfig } from 'oxfmt';
import shared from './packages/omniviewdev-vite-plugin/oxfmt.json' with { type: 'json' };
import list from './oxfmt.pending.json' with { type: 'json' };

// Set by scripts/ci/format-check.mjs for the files that a change adds: a new file is formatted even in a folder that is
// still pending. Only a path the list names one by one stays out.
const listed = [...list.pending, ...list.notOnMain];
const notYet = process.env.OXFMT_NEW_FILES ? listed.filter((path) => !path.includes('*')) : listed;

export default defineConfig({
  ...shared,
  ignorePatterns: [
    // Go's side of the repository: not UI code, and its data files are embedded or compared byte for byte.
    'backend/**',
    'cmd/**',
    'internal/**',
    'telemetry/**',

    // Generated: the generator owns the bytes and CI fails when they differ.
    '**/*.gen.*',
    '**/src/generated/**',
    'packages/omniviewdev-runtime/src/bindings/**', // `task bindings`
    'packages/omniviewdev-runtime/src/ui/extensions/placements.ts', // gen-placements.mjs
    'packages/omniviewdev-vite-plugin/src/sharedSpecifiers.gen.ts', // contract:update
    'ui-next/plugins/loader/specifiers.ts', // contract:update
    'packages/kit/src/index.ts', // kit generate
    'packages/kit/src/signals/vocabulary.ts', // vocabgen
    'packages/kit/schema/**', // kit generate
    '**/api/*.api.md', // API Extractor reports

    // Data and records: written by a tool or compared as they are.
    '**/testdata/**',
    '**/fixtures/**',
    '**/probes/**/*.json', // measurements of the mock
    '**/*.cases.json',
    '**/*.corpus.json',
    '**/cell-corpus/**', // the cell contract's cases
    'bench/table/corpus/pods-table.golden.json', // its README records the SHA-256
    '**/fixture/**/*.json', // the seam's fixture plugins and theme packs
    'ui-next/shell/settings/model/testing.ts', // the Go host's test reads this hand-written copy line by line (internal/settings)
    '.github/release-notes/**', // published as written

    // Prose that no CI job checks: a pull request that changes only these skips the UI lint (scripts/ci/changes.mjs).
    'docs/**',
    '.changes/**',
    '/README.md',

    'patches/**',
    'pnpm-lock.yaml',

    // Not formatted yet (oxfmt.pending.json). `pending` only shrinks and each path in it must exist; `notOnMain` holds
    // the files that so far exist only on branches that are still open.
    ...notYet,
  ],
});
