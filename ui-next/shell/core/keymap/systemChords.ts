import { resolveChord, type Platform } from '../chords';

// The chords that the operating system keeps for itself and the window never sees: a binding on one of them does nothing, and the Keyboard page says so instead of saving a shortcut that cannot run. Only the platform
// that has them lists them; the chord grammar is the SDK's (`../chords.ts`).

export type SystemChord = { readonly chord: string; readonly reason: string };

const MAC: readonly SystemChord[] = [
  { chord: 'Mod+Q', reason: 'Quit' },
  { chord: 'Mod+H', reason: 'Hide the app' },
  { chord: 'Mod+Alt+H', reason: 'Hide other apps' },
  { chord: 'Mod+M', reason: 'Minimize the window' },
  { chord: 'Mod+Tab', reason: 'Switch apps' },
  { chord: 'Mod+Space', reason: 'Spotlight' },
  { chord: 'Control+Meta+Q', reason: 'Lock the screen' },
  { chord: 'Mod+Shift+3', reason: 'Screenshot of the screen' },
  { chord: 'Mod+Shift+4', reason: 'Screenshot of a selection' },
  { chord: 'Mod+Shift+5', reason: 'Screenshot options' },
];

/** What the platform keeps for itself, in the chord grammar. */
export const systemChords = (platform: Platform): readonly SystemChord[] =>
  platform === 'mac' ? MAC : [];

/** Why the platform keeps this chord, or `undefined` when it does not. Two spellings of one physical chord are the same chord. */
export function systemConflict(chord: string, platform: Platform): string | undefined {
  const physical = resolveChord(chord, platform);
  return physical === undefined
    ? undefined
    : systemChords(platform).find((held) => resolveChord(held.chord, platform) === physical)
        ?.reason;
}
