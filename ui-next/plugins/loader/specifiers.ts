// Generated from the table in packages/omniviewdev-runtime/scripts/contract-index.ts by
// `pnpm --filter @omniviewdev/runtime run contract:update`. Do not edit.
//
// The modules the host shares with a plugin's new-UI bundle under contribution contract v1. A bundle's build marks exactly these
// external, so the plugin renders with the host's one React and one kit (a copy of either breaks hooks and context), and the host
// refuses a bundle that imports anything else before it runs a line of it (`importBundle.ts`).
//
// This file imports nothing, on purpose: the build of a plugin bundle (and the fixture's) reads the list from here with Node, and
// `shared.ts` holds the loaders that serve each name and is typed against this list, so the two cannot drift.
//
// `react-dom` is internal to the host and its kit, not a plugin import. Also excluded: the old shell's names, and the runtime's
// whole barrel and its raw `/api`, `/runtime` and `/models` entries (strategy R3, R4; docs/ui-next/slices/n19-plugin-seam.md, 1.2).
export const SHARED_SPECIFIERS_V1 = [
  'react',
  'react/jsx-runtime',
  'react/compiler-runtime',
  'react/jsx-dev-runtime',
  '@omniviewdev/kit',
  '@omniviewdev/kit/cells',
  '@omniviewdev/runtime/ui/v2',
] as const;

export type SharedSpecifierV1 = (typeof SHARED_SPECIFIERS_V1)[number];

/** What the module of each role of a contributor may import: a view draws with React and the kit and may read its own plugin's data; a feature has nothing to draw. */
export const EXTENSION_ROLE_IMPORTS_V1 = {
  views: ['react', 'react/jsx-runtime', 'react/compiler-runtime', '@omniviewdev/kit', '@omniviewdev/runtime/ui/v2'],
  features: ['@omniviewdev/runtime/ui/v2'],
} as const;
