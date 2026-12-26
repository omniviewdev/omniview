// Generated from the table in packages/omniviewdev-runtime/scripts/contract-index.ts by
// `pnpm --filter @omniviewdev/runtime run contract:update`. Do not edit.
export const SHARED_SPECIFIERS_V1 = [
  'react',
  'react/jsx-runtime',
  'react/compiler-runtime',
  'react/jsx-dev-runtime',
  '@omniviewdev/kit',
  '@omniviewdev/kit/cells',
  '@omniviewdev/runtime/ui/v2',
] as const;

/** What the module of each role may import in every build. */
export const EXTENSION_ROLE_IMPORTS_V1 = {
  views: ['react', 'react/jsx-runtime', 'react/compiler-runtime', '@omniviewdev/kit', '@omniviewdev/runtime/ui/v2'],
  features: ['@omniviewdev/runtime/ui/v2'],
} as const;

/** What it may also import in a development build. */
export const EXTENSION_DEVELOPMENT_IMPORTS_V1 = {
  views: ['react/jsx-dev-runtime'],
  features: [],
} as const;
