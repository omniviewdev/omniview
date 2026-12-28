import { createContext, useContext, type ReactNode } from 'react';
import type { Matcher } from '@omniviewdev/kit';
import type { SettingsControl } from './host';

// The control of Settings, handed down the shell's tree: the top row's gear and the chord read it through here, and the host's palette command calls the same one. What owns it is whoever mounts the shell.

const SettingsContext = createContext<SettingsControl | null>(null);

/** A native hide keeps Settings mounted, but a range gesture must not outlive its window. Sheets unmount on close. */
export const SettingsWindowShown = createContext(true);

export function SettingsProvider({
  settings,
  children,
}: {
  readonly settings: SettingsControl | null;
  readonly children: ReactNode;
}) {
  return <SettingsContext value={settings}>{children}</SettingsContext>;
}

/** The Settings control of the shell this component is in. */
export function useSettings(): SettingsControl {
  const settings = useContext(SettingsContext);
  if (settings === null) {
    throw new Error('A component of Settings was rendered outside a Shell that has it.');
  }

  return settings;
}

/** The Settings control of the shell this component is in, or `null` when the shell has none: the top row draws the gear only for a window that can open Settings. */
export function useMaybeSettings(): SettingsControl | null {
  return useContext(SettingsContext);
}

/** Where the person last went from a search result: the page, and the setting on it if the result was one. Each result is a new object, so a page can tell a new jump from the last. */
export type SettingsJump = {
  readonly page: string;
  readonly field: string | undefined;
  readonly matcher?: Matcher | undefined;
};

/** The jump the page on screen was opened for: a page that keeps rows folded away unfolds the one a result names, in the same render, so the row is there to take the focus. */
export const SettingsJumpContext = createContext<SettingsJump | undefined>(undefined);
