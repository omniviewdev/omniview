import type { DataColor } from '../theme/dataColor';
import type { ChipTone } from '../components/Chip';

export type Tone = ChipTone | DataColor;

/** The tones from the worst to the least: the one order of every place where several things share a room. */
export const WORST_FIRST: readonly Tone[] = [
  'error',
  'warning',
  'info',
  'success',
  'blue',
  'green',
  'amber',
  'red',
  'purple',
  'cyan',
  'gray',
  'muted',
  'neutral',
];

/** A state's word in a name. A data hue says no state. */
const WORDS: ReadonlyArray<readonly [ChipTone, string]> = [
  ['error', 'failed'],
  ['warning', 'warning'],
  ['info', 'information'],
  ['success', 'passed'],
  ['muted', 'other'],
  ['neutral', 'other'],
];

/** How bad a tone is: less is worse. */
export const rankOf = (tone: Tone | undefined): number => WORST_FIRST.indexOf(tone ?? 'blue');

/** The items with the worst last, so that it is drawn over the others and is under the pointer. Those of one rank keep their order. */
export const worstLast = <TItem>(items: readonly TItem[], rank: (item: TItem) => number): TItem[] =>
  [...items].sort((a, b) => rank(b) - rank(a));

/** "2 failed, 5 passed": how many of the items are in each state, the worst first. Empty when none says a state. */
export function countsByState(tones: ReadonlyArray<Tone | undefined>): string {
  const counts = new Map<string, number>();
  for (const [tone, word] of WORDS) {
    const count = tones.reduce((total, held) => total + (held === tone ? 1 : 0), 0);
    if (count > 0) {
      counts.set(word, (counts.get(word) ?? 0) + count);
    }
  }

  return Array.from(counts, ([word, count]) => `${String(count)} ${word}`).join(', ');
}
