import type { ColorRole, CONTRACT_VERSION } from './manifest.ts';

export type ThemeScheme = 'dark' | 'light';

/** A built-in theme defines every role in the current contract. */
export type ThemeDefinition = {
  readonly schemaVersion: typeof CONTRACT_VERSION;
  readonly id: string;
  readonly name: string;
  readonly scheme: ThemeScheme;
  readonly colors: Readonly<Record<ColorRole, string>>;
};

